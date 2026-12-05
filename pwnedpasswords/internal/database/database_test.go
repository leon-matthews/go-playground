package database

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// openTemp builds a fresh writable database in a per-test temporary folder.
func openTemp(t *testing.T) *DB {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	return db
}

// store writes the given passwords through a batch writer, committing them.
func store(t *testing.T, db *DB, passwords ...Password) {
	t.Helper()
	writer := db.NewBatchWriter()
	for _, p := range passwords {
		_, err := writer.Upsert(context.Background(), p.Password, p.Count)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
}

// openTempCache builds a pwnedcache database holding hashes, each counted once.
func openTempCache(t *testing.T, hashes ...[]byte) *Cache {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cache.db")

	// Built by hand, as this tool never creates a pwnedcache database itself
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "CREATE TABLE hashes (hash BLOB PRIMARY KEY, count INTEGER NOT NULL) WITHOUT ROWID")
	require.NoError(t, err)
	for _, hash := range hashes {
		_, err = db.ExecContext(ctx, "INSERT INTO hashes (hash, count) VALUES (?, 1)", hash)
		require.NoError(t, err)
	}
	require.NoError(t, db.Close())

	cache, err := OpenCache(ctx, path, 1)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, cache.Close()) })
	return cache
}

func TestCache(t *testing.T) {
	ctx := context.Background()
	first := bytes.Repeat([]byte{0x11}, 20)
	second := bytes.Repeat([]byte{0x22}, 20)
	// Inserted out of order, so the ordering test means something
	cache := openTempCache(t, second, first)

	t.Run("missing file is an error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "missing.db")
		_, err := OpenCache(ctx, path, 1)
		assert.Error(t, err)
		assert.NoFileExists(t, path)
	})

	t.Run("count of a stored hash", func(t *testing.T) {
		count, found, err := cache.Count(ctx, first)
		require.NoError(t, err)
		assert.True(t, found)
		assert.Equal(t, int64(1), count)
	})

	t.Run("count of an absent hash", func(t *testing.T) {
		count, found, err := cache.Count(ctx, bytes.Repeat([]byte{0x33}, 20))
		require.NoError(t, err)
		assert.False(t, found)
		assert.Zero(t, count)
	})

	t.Run("hashes yields every hash in ascending order", func(t *testing.T) {
		var got [][]byte
		for hash, err := range cache.Hashes(ctx) {
			require.NoError(t, err)
			got = append(got, bytes.Clone(hash))
		}
		assert.Equal(t, [][]byte{first, second}, got)
	})

	t.Run("hashes stops when the loop breaks", func(t *testing.T) {
		for _, err := range cache.Hashes(ctx) {
			require.NoError(t, err)
			break
		}
		// The rows were released, so the lone connection is free again
		_, _, err := cache.Count(ctx, first)
		assert.NoError(t, err)
	})

	t.Run("hashes yields the error of a cancelled context", func(t *testing.T) {
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		var errs []error
		for hash, err := range cache.Hashes(cancelled) {
			assert.Nil(t, hash)
			errs = append(errs, err)
		}
		require.Len(t, errs, 1)
		assert.ErrorIs(t, errs[0], context.Canceled)
	})
}

func TestDB(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	stored := []Password{{"hunter2", 65_763}, {"password123", 2_266_677}, {"letmein", 7}}
	store(t, db, stored...)

	t.Run("top is most-breached first", func(t *testing.T) {
		top, err := db.Top(ctx, 2)
		require.NoError(t, err)
		assert.Equal(t, []Password{{"password123", 2_266_677}, {"hunter2", 65_763}}, top)
	})

	t.Run("top of more than stored returns them all", func(t *testing.T) {
		top, err := db.Top(ctx, 10)
		require.NoError(t, err)
		assert.Len(t, top, len(stored))
	})

	t.Run("passwords yields every row", func(t *testing.T) {
		var got []Password
		for p, err := range db.Passwords(ctx) {
			require.NoError(t, err)
			got = append(got, p)
		}
		assert.ElementsMatch(t, stored, got)
	})

	t.Run("passwords stops when the loop breaks", func(t *testing.T) {
		for _, err := range db.Passwords(ctx) {
			require.NoError(t, err)
			break
		}
		// The rows were released, so the lone connection is free again
		_, err := db.Top(ctx, 1)
		assert.NoError(t, err)
	})

	t.Run("passwords yields the error of a cancelled context", func(t *testing.T) {
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		var errs []error
		for p, err := range db.Passwords(cancelled) {
			assert.Zero(t, p)
			errs = append(errs, err)
		}
		require.Len(t, errs, 1)
		assert.ErrorIs(t, errs[0], context.Canceled)
	})
}

func TestOpenReadOnly(t *testing.T) {
	ctx := context.Background()

	t.Run("missing file is not created", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "missing.db")
		_, err := OpenReadOnly(ctx, path)
		assert.Error(t, err)
		assert.NoFileExists(t, path)
	})

	t.Run("existing file is readable but not writable", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "test.db")
		db, err := Open(ctx, path)
		require.NoError(t, err)
		store(t, db, Password{"hunter2", 42})
		require.NoError(t, db.Close())

		db, err = OpenReadOnly(ctx, path)
		require.NoError(t, err)
		defer db.Close()
		top, err := db.Top(ctx, 1)
		require.NoError(t, err)
		assert.Equal(t, []Password{{"hunter2", 42}}, top)

		writer := db.NewBatchWriter()
		_, err = writer.Upsert(ctx, "letmein", 7)
		assert.Error(t, err)
		assert.Error(t, writer.Close())
	})
}

func TestClose(t *testing.T) {
	ctx := context.Background()

	// journalMode reports the journal mode the open database is in
	journalMode := func(t *testing.T, db *DB) string {
		t.Helper()
		var mode string
		require.NoError(t, db.db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode))
		return mode
	}

	t.Run("no WAL files are left behind", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "test.db")
		db, err := Open(ctx, path)
		require.NoError(t, err)
		assert.Equal(t, "wal", journalMode(t, db))
		store(t, db, Password{"hunter2", 42})
		require.NoError(t, db.Close())
		assert.NoFileExists(t, path+"-wal")
		assert.NoFileExists(t, path+"-shm")

		// The committed row survived the checkpoint the mode switch performs
		db, err = OpenReadOnly(ctx, path)
		require.NoError(t, err)
		assert.Equal(t, "delete", journalMode(t, db))
		top, err := db.Top(ctx, 1)
		require.NoError(t, err)
		assert.Equal(t, []Password{{"hunter2", 42}}, top)
		require.NoError(t, db.Close())

		// A read-only connection to a rollback-journal database creates neither
		assert.NoFileExists(t, path+"-wal")
		assert.NoFileExists(t, path+"-shm")
	})

	t.Run("reopening to write returns to WAL mode", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "test.db")
		db, err := Open(ctx, path)
		require.NoError(t, err)
		require.NoError(t, db.Close())

		db, err = Open(ctx, path)
		require.NoError(t, err)
		defer db.Close()
		assert.Equal(t, "wal", journalMode(t, db))
	})

	t.Run("switches mode after an interrupted write", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "test.db")
		db, err := Open(ctx, path)
		require.NoError(t, err)

		writer := db.NewBatchWriter()
		_, err = writer.Upsert(ctx, "keepme", 5)
		require.NoError(t, err)
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		_, err = writer.Upsert(cancelled, "dropme", 9)
		require.ErrorIs(t, err, context.Canceled)
		require.NoError(t, writer.Close())

		require.NoError(t, db.Close())
		assert.NoFileExists(t, path+"-wal")
		assert.NoFileExists(t, path+"-shm")
	})
}
