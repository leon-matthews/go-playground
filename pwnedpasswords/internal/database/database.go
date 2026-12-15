// Package database owns the two SQLite stores this tool reads and writes.
//
// A [Cache] reads the SHA-1 hashes in the `hashes` table of the database built
// by our sibling tool `pwnedcache`, which we open read-only.
//
// A [DB] holds the `passwords` table of breached passwords that this tool
// maintains in its own SQLite file, keyed by their SHA-1 hashes. Breach counts
// live only in the pwnedcache, which [OpenReadOnly] attaches to look them up.
package database

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"iter"
	"net/url"
	"slices"
	"strings"
	"sync"

	// Registers the "sqlite" driver with database/sql.
	_ "modernc.org/sqlite"

	"local.dev/pwnedpasswords/internal/database/internal/sqlite"
)

//go:embed schema.sql
var schema string

// ErrOutdatedSchema reports a database built with a different schema, which must be migrated.
var ErrOutdatedSchema = errors.New("outdated schema")

// errReadOnly reports a write to a database opened with [OpenReadOnly].
var errReadOnly = errors.New("database is read-only")

// errNoCache reports a breach-count query on a database opened without the pwnedcache.
var errNoCache = errors.New("breach counts need the pwnedcache, which only OpenReadOnly attaches")

// readPragmas tune a read-only database for its scan-and-point-lookup workload.
var readPragmas = []string{
	"cache_size(-65536)",      // 64MiB page cache
	"locking_mode(exclusive)", // static single-process file: skip per-query lock syscalls
}

// writePragmas tune the writable database for its single-connection workload.
var writePragmas = []string{
	"cache_size(-65536)",      // 64MiB disk cache
	"locking_mode(EXCLUSIVE)", // Must precede WAL: keeps the wal-index in heap (no -shm file)
	"journal_mode(WAL)",       // WAL keeps the file crash-consistent
	"synchronous(NORMAL)",     // Drop the per-commit fsync
	"temp_store(MEMORY)",      // Keep temp tables etc. in RAM
}

// pragmaValues builds the modernc DSN options that run each pragma once on open.
func pragmaValues(pragmas ...string) url.Values {
	values := url.Values{}
	for _, pragma := range pragmas {
		values.Add("_pragma", pragma)
	}
	return values
}

// fileURI builds the SQLite URI addressing path with the given query options.
// The file: form is what lets an option such as mode=ro take effect, and it in
// turn means escaping any character a URI would otherwise read as syntax.
func fileURI(path string, query url.Values) string {
	return "file:" + (&url.URL{Path: path}).EscapedPath() + "?" + query.Encode()
}

// openReadOnly opens the database file optimised for read-only access, capping
// the connection pool at maxConns.
func openReadOnly(ctx context.Context, path string, maxConns int) (*sql.DB, error) {
	query := pragmaValues(readPragmas...)
	query.Set("mode", "ro")
	db, err := sql.Open("sqlite", fileURI(path, query))
	if err != nil {
		return nil, fmt.Errorf("opening database read-only %q: %w", path, err)
	}

	// Readers share the file via SHARED locks, so the pool can match the caller's concurrency
	db.SetMaxOpenConns(maxConns)

	// sql.Open is lazy, so ping now to fail early on a missing or bad file
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("opening database read-only %q: %w", path, err)
	}
	return db, nil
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
		return fmt.Errorf("database %q has an %w; migrate it with a CSV export from the previous version, "+
			"merged into a new database", path, ErrOutdatedSchema)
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

// A Cache is a read-only handle on a pwnedcache database.
// It is safe for concurrent use.
type Cache struct {
	db      *sql.DB
	queries *sqlite.Queries
}

// OpenCache opens a pwnedcache database read-only, for up to maxConns
// concurrent queries.
func OpenCache(ctx context.Context, path string, maxConns int) (*Cache, error) {
	db, err := openReadOnly(ctx, path, maxConns)
	if err != nil {
		return nil, err
	}
	return &Cache{db: db, queries: sqlite.New(db)}, nil
}

// Close closes the database.
func (c *Cache) Close() error {
	return c.db.Close()
}

// Count returns how many breaches the SHA-1 hash appeared in.
// It reports found as false if the hash is absent from the cache.
func (c *Cache) Count(ctx context.Context, sha1 []byte) (count int64, found bool, err error) {
	count, err = c.queries.GetHashCount(ctx, sha1)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return count, true, nil
}

// Hashes iterates over every SHA-1 hash in the cache, in ascending order.
//
// Each hash is valid only until the next iteration, so copy it to keep it.
// An error ends the iteration, and is yielded with a nil hash.
func (c *Cache) Hashes(ctx context.Context) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		// Streamed by hand, as sqlc would gather the whole table into one slice.
		// The primary key already holds this order, so the sort costs nothing.
		rows, err := c.db.QueryContext(ctx, "SELECT hash FROM hashes ORDER BY hash")
		if err != nil {
			yield(nil, err)
			return
		}
		defer rows.Close()

		// Aliases the driver's row buffer, sparing a copy per hash
		var hash sql.RawBytes
		for rows.Next() {
			if err := rows.Scan(&hash); err != nil {
				yield(nil, err)
				return
			}
			if !yield(hash, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(nil, err)
		}
	}
}

// A Password is one breached password and the number of breaches it appeared in.
type Password struct {
	Password string
	Count    int64
}

// A DB is a handle on a pwnedpasswords database.
type DB struct {
	db      *sql.DB
	queries *sqlite.Queries

	// writable selects the WAL teardown on Close
	writable bool

	// conn is the read-only handle's sole connection, with the pwnedcache
	// attached as "cache"; nil when writable
	conn *sql.Conn
}

// Open opens the writable pwnedpasswords database, creating it if needed.
// It returns [ErrOutdatedSchema] for a database built with a different schema.
func Open(ctx context.Context, path string) (*DB, error) {
	db, err := sql.Open("sqlite", fileURI(path, pragmaValues(writePragmas...)))
	if err != nil {
		return nil, fmt.Errorf("opening database %q: %w", path, err)
	}

	// One connection is the lone writer, so no lock contention arises
	db.SetMaxOpenConns(1)

	// Applied on every open, so a fresh file is ready to use
	if _, err := db.ExecContext(ctx, schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("applying schema: %w", err)
	}
	// CREATE TABLE IF NOT EXISTS leaves an older table in place, so check what is there
	if err := checkSchema(ctx, db, path); err != nil {
		db.Close()
		return nil, err
	}
	return &DB{db: db, queries: sqlite.New(db), writable: true}, nil
}

// OpenReadOnly opens an existing pwnedpasswords database for reading only,
// attaching the pwnedcache database at cachePath for its breach counts.
// It returns [ErrOutdatedSchema] for a database built with a different schema.
func OpenReadOnly(ctx context.Context, path, cachePath string) (_ *DB, err error) {
	db, err := openReadOnly(ctx, path, 1)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			db.Close()
		}
	}()

	if err := checkSchema(ctx, db, path); err != nil {
		return nil, err
	}

	// ATTACH applies to one connection only, so hold the pool's sole connection
	// for the handle's whole life rather than trust the pool to keep it
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	cacheURI := fileURI(cachePath, url.Values{"mode": {"ro"}})
	if _, err := conn.ExecContext(ctx, "ATTACH DATABASE ? AS cache", cacheURI); err != nil {
		conn.Close()
		return nil, fmt.Errorf("attaching pwnedcache %q: %w", cachePath, err)
	}
	return &DB{db: db, queries: sqlite.New(conn), conn: conn}, nil
}

// Close closes the database.
// Close any batch writer first, as its open batch would block the close.
func (d *DB) Close() error {
	if !d.writable {
		return errors.Join(d.conn.Close(), d.db.Close())
	}

	// Leaving WAL mode checkpoints and deletes the -wal file, so a later
	// read-only connection has no wal-index to rebuild and leaves no files of
	// its own behind. Run even after an interrupt, so no context is taken.
	err := leaveWALMode(context.Background(), d.db)
	if closeErr := d.db.Close(); closeErr != nil {
		err = errors.Join(err, fmt.Errorf("closing database: %w", closeErr))
	}
	return err
}

// leaveWALMode switches the database back to a rollback journal.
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

// Top returns up to n of the most-breached passwords, most-breached first.
// The database must have been opened with [OpenReadOnly].
func (d *DB) Top(ctx context.Context, n int) ([]Password, error) {
	// CROSS JOIN fixes passwords as the outer loop, which SQLite never reorders.
	// Scanning it in hash order sweeps forward through the far larger hashes.
	const query = `
		SELECT p.password, h.count
		FROM passwords AS p CROSS JOIN cache.hashes AS h USING (hash)
		ORDER BY h.count DESC LIMIT ?`

	// Not nil, so an empty result still encodes as an empty JSON array
	passwords := []Password{}
	for p, err := range d.passwordRows(ctx, query, n) {
		if err != nil {
			return nil, err
		}
		passwords = append(passwords, p)
	}
	return passwords, nil
}

// Passwords iterates over every stored password with its breach count, in no
// particular order. A password whose hash has left the pwnedcache counts zero.
// The database must have been opened with [OpenReadOnly].
// An error ends the iteration, and is yielded with a zero Password.
func (d *DB) Passwords(ctx context.Context) iter.Seq2[Password, error] {
	// LEFT JOIN keeps passwords as the outer loop, as CROSS JOIN does in Top
	const query = `
		SELECT p.password, coalesce(h.count, 0)
		FROM passwords AS p LEFT JOIN cache.hashes AS h USING (hash)`
	return d.passwordRows(ctx, query)
}

// passwordRows streams the password and count rows a query selects against the attached pwnedcache.
func (d *DB) passwordRows(ctx context.Context, query string, args ...any) iter.Seq2[Password, error] {
	return func(yield func(Password, error) bool) {
		if d.conn == nil {
			yield(Password{}, errNoCache)
			return
		}

		// Hand-written, as sqlc cannot see the attached cache's tables
		rows, err := d.conn.QueryContext(ctx, query, args...)
		if err != nil {
			yield(Password{}, err)
			return
		}
		defer rows.Close()

		for rows.Next() {
			var p Password
			if err := rows.Scan(&p.Password, &p.Count); err != nil {
				yield(Password{}, err)
				return
			}
			if !yield(p, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(Password{}, err)
		}
	}
}
