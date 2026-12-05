// Package database owns the two SQLite stores this tool reads and writes.
//
// A [Cache] reads the SHA-1 hashes in the `hashes` table of the database built
// by our sibling tool `pwnedcache`, which we open read-only.
//
// A [DB] holds the `passwords` table of breached passwords that this tool
// maintains in its own SQLite file.
package database

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"iter"
	"net/url"
	"strings"

	// Registers the "sqlite" driver with database/sql.
	_ "modernc.org/sqlite"

	"local.dev/pwnedpasswords/internal/database/internal/sqlite"
)

//go:embed schema.sql
var schema string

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

// pragmaQuery builds the modernc DSN query that runs each pragma once on open.
func pragmaQuery(pragmas ...string) string {
	values := url.Values{}
	for _, pragma := range pragmas {
		values.Add("_pragma", pragma)
	}
	return "?" + values.Encode()
}

// openReadOnly opens the database file optimised for read-only access, capping
// the connection pool at maxConns.
func openReadOnly(ctx context.Context, path string, maxConns int) (*sql.DB, error) {
	// The file: scheme is required for modernc to honour the mode=ro URI param
	db, err := sql.Open("sqlite", "file:"+path+pragmaQuery(readPragmas...)+"&mode=ro")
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
	db       *sql.DB
	queries  *sqlite.Queries
	writable bool
}

// Open opens the writable pwnedpasswords database, creating it if needed.
func Open(ctx context.Context, path string) (*DB, error) {
	db, err := sql.Open("sqlite", path+pragmaQuery(writePragmas...))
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
	return &DB{db: db, queries: sqlite.New(db), writable: true}, nil
}

// OpenReadOnly opens an existing pwnedpasswords database for reading only.
func OpenReadOnly(ctx context.Context, path string) (*DB, error) {
	db, err := openReadOnly(ctx, path, 1)
	if err != nil {
		return nil, err
	}
	return &DB{db: db, queries: sqlite.New(db)}, nil
}

// Close closes the database.
// Close any batch writer first, as its open batch would block the close.
func (d *DB) Close() error {
	if !d.writable {
		return d.db.Close()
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
func (d *DB) Top(ctx context.Context, n int) ([]Password, error) {
	rows, err := d.queries.TopPasswords(ctx, int64(n))
	if err != nil {
		return nil, err
	}
	passwords := make([]Password, len(rows))
	for i, row := range rows {
		passwords[i] = Password(row)
	}
	return passwords, nil
}

// Passwords iterates over every stored password, in no particular order.
// An error ends the iteration, and is yielded with a zero Password.
func (d *DB) Passwords(ctx context.Context) iter.Seq2[Password, error] {
	return func(yield func(Password, error) bool) {
		// Streamed by hand, as sqlc would gather the whole table into one slice
		rows, err := d.db.QueryContext(ctx, "SELECT password, count FROM passwords")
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
