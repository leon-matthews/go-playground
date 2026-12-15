// Package database stores the local mirror of Pwned Passwords hash lists in SQLite.
//
// It owns all of the mirror's SQL: callers work with [pwned] types, never with
// rows or statements.
package database

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	// Registers the "sqlite" driver with database/sql
	_ "modernc.org/sqlite"

	"local.dev/pwnedcache/internal/database/internal/sqlite"
	"local.dev/pwnedcache/internal/pwned"
)

//go:embed schema.sql
var schema string

// ErrNotFound reports that no database exists at the requested path.
var ErrNotFound = errors.New("database not found")

// ErrOutdatedSchema reports a database built with a different schema, which must be rebuilt.
var ErrOutdatedSchema = errors.New("outdated schema")

// errReadOnly reports a write to a database opened with [OpenReadOnly].
var errReadOnly = errors.New("database is read-only")

// bulkLoadPragmas tunes SQLite for a single-writer bulk load.
// Every open re-applies them, so writing always happens in WAL mode whatever
// journal mode [DB.Close] left on the file.
var bulkLoadPragmas = []string{
	"journal_mode(WAL)",       // WAL keeps the file crash-consistent
	"synchronous(NORMAL)",     // Drop the per-commit fsync
	"locking_mode(EXCLUSIVE)", // Keep the wal-index in heap (no -shm file)
	"cache_size(-65536)",      // 64MiB disk cache
	"temp_store(MEMORY)",      // Keep temp tables etc. in RAM
}

// readOnlyPragmas tunes SQLite for the point lookups a check performs.
// The write-side pragmas are left out: journal_mode writes to the file header,
// synchronous affects commits only, and EXCLUSIVE locking fails on a read-only
// connection.
var readOnlyPragmas = []string{
	"query_only(ON)",     // Refuse writes at the connection, not just the file
	"cache_size(-65536)", // 64MiB disk cache
	"temp_store(MEMORY)", // Keep temp tables etc. in RAM
}

// A DB is an open pwnedcache database.
type DB struct {
	db       *sql.DB
	queries  *sqlite.Queries
	inserter *hashInserter // Nil when opened read-only
}

// pragmaOptions builds the modernc-sqlite DSN options that run each pragma once
// on connection open.
func pragmaOptions(pragmas ...string) url.Values {
	options := url.Values{}
	for _, pragma := range pragmas {
		options.Add("_pragma", pragma)
	}
	return options
}

// buildDSN builds the modernc-sqlite DSN addressing path with the given options.
// The file: form is what lets an option such as mode=ro take effect, and it in
// turn means escaping any character a URI would otherwise read as syntax.
func buildDSN(path string, options url.Values) string {
	return "file:" + (&url.URL{Path: path}).EscapedPath() + "?" + options.Encode()
}

// Open connects to the SQLite database at path for writing, creating it if needed.
// The schema is applied on every open, so a fresh file is ready to use.
// It returns [ErrOutdatedSchema] for a database built with a different schema.
func Open(ctx context.Context, path string) (*DB, error) {
	options := pragmaOptions(bulkLoadPragmas...)

	db, err := sql.Open("sqlite", buildDSN(path, options))
	if err != nil {
		return nil, fmt.Errorf("opening database %q: %w", path, err)
	}

	// A single connection is both the lone writer and mandatory under
	// EXCLUSIVE locking, which lets only one connection touch the file
	db.SetMaxOpenConns(1)

	if _, err := db.ExecContext(ctx, schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("applying schema: %w", err)
	}
	// CREATE TABLE IF NOT EXISTS leaves an older table in place, so check what is there
	if err := checkSchema(ctx, db, path); err != nil {
		db.Close()
		return nil, err
	}

	// Prepare every query once; closing db later also closes the statements
	queries, err := sqlite.Prepare(ctx, db)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("preparing queries: %w", err)
	}
	inserter, err := newHashInserter(ctx, db, insertChunkSize)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &DB{db: db, queries: queries, inserter: inserter}, nil
}

// OpenReadOnly connects to an existing SQLite database at path.
// Unlike [Open] it neither creates the file nor applies the schema, so a
// missing database reports ErrNotFound instead of querying as empty.
// It returns [ErrOutdatedSchema] for a database built with a different schema.
func OpenReadOnly(ctx context.Context, path string) (*DB, error) {
	// Checked up front so a missing file gets a clearer error than SQLite gives
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %q", ErrNotFound, path)
		}
		return nil, fmt.Errorf("opening database %q: %w", path, err)
	}

	options := pragmaOptions(readOnlyPragmas...)
	options.Set("mode", "ro") // Not a pragma, so it is not one of the above

	db, err := sql.Open("sqlite", buildDSN(path, options))
	if err != nil {
		return nil, fmt.Errorf("opening database %q: %w", path, err)
	}

	// Queries run one at a time, so further connections would earn nothing
	db.SetMaxOpenConns(1)

	if err := checkSchema(ctx, db, path); err != nil {
		db.Close()
		return nil, err
	}
	queries, err := sqlite.Prepare(ctx, db)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("preparing queries: %w", err)
	}
	return &DB{db: db, queries: queries}, nil
}

// checkSchema returns ErrOutdatedSchema unless db holds exactly what schema.sql creates.
func checkSchema(ctx context.Context, db *sql.DB, path string) error {
	want, err := expectedSchema()
	if err != nil {
		return err
	}
	got, err := schemaOf(ctx, db)
	if err != nil {
		return fmt.Errorf("reading schema of %q: %w", path, err)
	}
	if !slices.Equal(got, want) {
		return fmt.Errorf("database %q has an %w; delete it and run 'update' to rebuild", path, ErrOutdatedSchema)
	}
	return nil
}

// expectedSchema returns what schema.sql creates, in the form schemaOf reports.
var expectedSchema = sync.OnceValues(func() ([]string, error) {
	// Built rather than written out, so the comparison never depends on how
	// SQLite rewrites the statements it stores, such as dropping IF NOT EXISTS.
	// Each connection to :memory: is a separate database, so allow only one.
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, fmt.Errorf("building reference schema: %w", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	ctx := context.Background()
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return nil, fmt.Errorf("building reference schema: %w", err)
	}
	return schemaOf(ctx, db)
})

// schemaOf lists every table and index in db, except SQLite's own, as its type, name, and SQL text.
func schemaOf(ctx context.Context, db *sql.DB) ([]string, error) {
	// The sqlite_ prefix is reserved, so this skips only internal objects such as sqlite_stat1
	rows, err := db.QueryContext(ctx, `SELECT type, name, coalesce(sql, '') FROM sqlite_schema
		WHERE name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY type, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []string
	for rows.Next() {
		var kind, name, text string
		if err := rows.Scan(&kind, &name, &text); err != nil {
			return nil, err
		}
		entries = append(entries, kind+" "+name+": "+text)
	}
	return entries, rows.Err()
}

// Close closes the database.
// A database from [Open] is first returned to its default rollback journal, so
// no -wal file is left behind, even when ctx is already done.
func (d *DB) Close(ctx context.Context) error {
	if d.inserter == nil {
		return d.db.Close()
	}

	// Leaving WAL mode checkpoints and deletes the -wal file, so a later
	// read-only connection has no wal-index to rebuild and leaves no files of
	// its own behind. Tidying up matters most on the interrupt path, where ctx
	// is already done.
	err := errors.Join(d.inserter.close(), leaveWALMode(context.WithoutCancel(ctx), d.db))
	if closeErr := d.db.Close(); closeErr != nil {
		err = errors.Join(err, fmt.Errorf("closing database: %w", closeErr))
	}
	return err
}

// leaveWALMode switches the database from WAL to its default rollback journal.
func leaveWALMode(ctx context.Context, db *sql.DB) error {
	var mode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode=DELETE").Scan(&mode); err != nil {
		return fmt.Errorf("leaving WAL mode: %w", err)
	}

	// A switch another connection blocks reports the mode kept, without erroring
	if !strings.EqualFold(mode, "delete") {
		return fmt.Errorf("leaving WAL mode: journal_mode is %q", mode)
	}
	return nil
}

// Etags returns every stored ETag, indexed by [pwned.Prefix.Index].
// A prefix never stored has an empty ETag; cached counts the prefixes that have one.
func (d *DB) Etags(ctx context.Context) (etags []string, cached int, err error) {
	rows, err := d.queries.GetEtags(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("loading etags: %w", err)
	}

	// The dense prefix keyspace makes a slice cheaper than a map: the index is
	// the key, so no keys are stored
	etags = make([]string, pwned.PrefixCount)
	for _, row := range rows {
		if !row.Etag.Valid {
			continue
		}
		index, err := pwned.Prefix(row.Prefix).Index()
		if err != nil {
			// An unplaceable prefix is skipped; it simply gets re-fetched
			slog.Warn("skipping malformed cached prefix", "prefix", row.Prefix, "error", err)
			continue
		}
		etags[index] = row.Etag.String
		cached++
	}
	return etags, cached, nil
}

// StoreHashList replaces the hashes stored under prefix, and records its ETag.
// Every hash must fall under prefix and appear only once. Either all of the
// changes are made, or none are.
func (d *DB) StoreHashList(ctx context.Context, prefix pwned.Prefix, etag string, hashes []pwned.Hash) error {
	if d.inserter == nil {
		return errReadOnly
	}
	lower, upper, err := prefix.HashRange()
	if err != nil {
		return err
	}

	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	// A no-op after commit, but unwinds cleanly on any error return
	defer tx.Rollback()

	qtx := d.queries.WithTx(tx)
	bounds := sqlite.DeleteHashRangeParams{Lower: lower, Upper: upper}
	if err := qtx.DeleteHashRange(ctx, bounds); err != nil {
		return fmt.Errorf("deleting old hashes: %w", err)
	}
	if err := d.inserter.insert(ctx, tx, hashes); err != nil {
		return err
	}

	err = qtx.UpsertPrefix(ctx, sqlite.UpsertPrefixParams{
		Prefix:  string(prefix),
		Updated: time.Now().Unix(),
		Etag:    sql.NullString{String: etag, Valid: etag != ""},
	})
	if err != nil {
		return fmt.Errorf("updating metadata: %w", err)
	}
	return tx.Commit()
}

// Breaches returns the breach count of the password with the given 20-byte SHA-1 hash.
// downloaded is false if the hash list that would hold it has not been stored,
// in which case the count of zero says nothing about the password.
func (d *DB) Breaches(ctx context.Context, sha1 []byte) (count int64, downloaded bool, err error) {
	count, err = d.queries.GetHashCount(ctx, sha1)
	if err == nil {
		return count, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}

	// An absent hash only means zero breaches if its prefix's list was stored
	downloaded, err = d.queries.PrefixStored(ctx, string(pwned.PrefixOf(sha1)))
	if err != nil {
		return 0, false, err
	}
	return 0, downloaded, nil
}
