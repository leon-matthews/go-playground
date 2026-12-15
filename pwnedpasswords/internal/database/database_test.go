package database

import (
	"bytes"
	"context"
	"crypto/sha1"
	"database/sql"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sum returns the SHA-1 hash of password.
func sum(password string) []byte {
	hash := sha1.Sum([]byte(password))
	return hash[:]
}

// openTemp builds a fresh writable database in a per-test temporary folder.
func openTemp(t *testing.T) *DB {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	return db
}

// openReader opens the database at path read-only with the cache attached, closing it after the test.
func openReader(t *testing.T, path, cachePath string) *DB {
	t.Helper()
	db, err := OpenReadOnly(context.Background(), path, cachePath)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	return db
}

// store writes the given passwords through a batch writer, committing them.
func store(t *testing.T, db *DB, passwords ...string) {
	t.Helper()
	writer := db.NewBatchWriter()
	for _, password := range passwords {
		_, err := writer.Insert(context.Background(), sum(password), password)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
}

// writeDB builds a pwnedpasswords database at path holding the given passwords.
func writeDB(t *testing.T, path string, passwords ...string) {
	t.Helper()
	db, err := Open(context.Background(), path)
	require.NoError(t, err)
	store(t, db, passwords...)
	require.NoError(t, db.Close())
}

// writeCache stores each hash with its count in the pwnedcache database at
// path, creating the file if needed and replacing any count already there.
// The map is keyed by the raw hash bytes.
func writeCache(t *testing.T, path string, counts map[string]int64) {
	t.Helper()
	ctx := context.Background()

	// Built by hand, as this tool never creates a pwnedcache database itself
	db, err := sql.Open("sqlite", fileURI(path, url.Values{}))
	require.NoError(t, err)
	defer db.Close()
	_, err = db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS hashes (hash BLOB PRIMARY KEY, count INTEGER NOT NULL) WITHOUT ROWID")
	require.NoError(t, err)
	for hash, count := range counts {
		_, err = db.ExecContext(ctx, `INSERT INTO hashes (hash, count) VALUES (?, ?)
			ON CONFLICT(hash) DO UPDATE SET count = excluded.count`, []byte(hash), count)
		require.NoError(t, err)
	}
}

// passwordCounts keys each password's breach count by the raw bytes of its hash, for writeCache.
func passwordCounts(counts map[string]int64) map[string]int64 {
	byHash := make(map[string]int64, len(counts))
	for password, count := range counts {
		byHash[string(sum(password))] = count
	}
	return byHash
}

// openTempCache builds a pwnedcache database holding hashes, each counted once.
func openTempCache(t *testing.T, hashes ...[]byte) *Cache {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cache.db")
	counts := make(map[string]int64, len(hashes))
	for _, hash := range hashes {
		counts[string(hash)] = 1
	}
	writeCache(t, path, counts)

	cache, err := OpenCache(context.Background(), path, 1)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, cache.Close()) })
	return cache
}

func TestCache(t *testing.T) {
	ctx := context.Background()
	first := bytes.Repeat([]byte{0x11}, 20)
	second := bytes.Repeat([]byte{0x22}, 20)
	// Stored out of order, so the ordering test means something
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
	dir := t.TempDir()
	path, cachePath := filepath.Join(dir, "test.db"), filepath.Join(dir, "cache.db")
	writeCache(t, cachePath, passwordCounts(map[string]int64{
		"hunter2": 65_763, "password123": 2_266_677, "letmein": 7,
	}))
	// "retired" was found once, but its hash has since left the cache
	writeDB(t, path, "hunter2", "password123", "letmein", "retired")
	db := openReader(t, path, cachePath)

	t.Run("top is most-breached first", func(t *testing.T) {
		top, err := db.Top(ctx, 2)
		require.NoError(t, err)
		assert.Equal(t, []Password{{"password123", 2_266_677}, {"hunter2", 65_763}}, top)
	})

	t.Run("top leaves out passwords missing from the cache", func(t *testing.T) {
		top, err := db.Top(ctx, 10)
		require.NoError(t, err)
		assert.Len(t, top, 3)
	})

	t.Run("top of nothing is empty rather than nil", func(t *testing.T) {
		top, err := db.Top(ctx, 0)
		require.NoError(t, err)
		assert.NotNil(t, top)
		assert.Empty(t, top)
	})

	t.Run("passwords yields every row, a retired hash counting zero", func(t *testing.T) {
		var got []Password
		for p, err := range db.Passwords(ctx) {
			require.NoError(t, err)
			got = append(got, p)
		}
		want := []Password{{"hunter2", 65_763}, {"password123", 2_266_677}, {"letmein", 7}, {"retired", 0}}
		assert.ElementsMatch(t, want, got)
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

	t.Run("counts are read from the cache each time", func(t *testing.T) {
		dir := t.TempDir()
		path, cachePath := filepath.Join(dir, "test.db"), filepath.Join(dir, "cache.db")
		writeCache(t, cachePath, passwordCounts(map[string]int64{"hunter2": 10}))
		writeDB(t, path, "hunter2")

		db, err := OpenReadOnly(ctx, path, cachePath)
		require.NoError(t, err)
		top, err := db.Top(ctx, 1)
		require.NoError(t, err)
		assert.Equal(t, []Password{{"hunter2", 10}}, top)
		require.NoError(t, db.Close())

		// A refreshed pwnedcache raises the count without touching this database
		writeCache(t, cachePath, passwordCounts(map[string]int64{"hunter2": 20}))
		top, err = openReader(t, path, cachePath).Top(ctx, 1)
		require.NoError(t, err)
		assert.Equal(t, []Password{{"hunter2", 20}}, top)
	})

	t.Run("a writable handle has no breach counts", func(t *testing.T) {
		_, err := openTemp(t).Top(ctx, 1)
		assert.ErrorIs(t, err, errNoCache)
	})
}

func TestOpenReadOnly(t *testing.T) {
	ctx := context.Background()

	t.Run("missing file is not created", func(t *testing.T) {
		dir := t.TempDir()
		path, cachePath := filepath.Join(dir, "missing.db"), filepath.Join(dir, "cache.db")
		writeCache(t, cachePath, nil)
		_, err := OpenReadOnly(ctx, path, cachePath)
		assert.Error(t, err)
		assert.NoFileExists(t, path)
	})

	t.Run("missing pwnedcache is not created", func(t *testing.T) {
		dir := t.TempDir()
		path, cachePath := filepath.Join(dir, "test.db"), filepath.Join(dir, "missing.db")
		writeDB(t, path)
		_, err := OpenReadOnly(ctx, path, cachePath)
		assert.ErrorContains(t, err, "attaching pwnedcache")
		assert.NoFileExists(t, cachePath)
	})

	t.Run("neither database is writable", func(t *testing.T) {
		dir := t.TempDir()
		path, cachePath := filepath.Join(dir, "test.db"), filepath.Join(dir, "cache.db")
		writeCache(t, cachePath, passwordCounts(map[string]int64{"hunter2": 42}))
		writeDB(t, path, "hunter2")
		db := openReader(t, path, cachePath)

		writer := db.NewBatchWriter()
		_, err := writer.Insert(ctx, sum("letmein"), "letmein")
		assert.ErrorIs(t, err, errReadOnly)
		assert.ErrorIs(t, writer.Close(), errReadOnly)

		_, err = db.conn.ExecContext(ctx, "DELETE FROM passwords")
		assert.ErrorContains(t, err, "readonly")
		_, err = db.conn.ExecContext(ctx, "UPDATE cache.hashes SET count = 1")
		assert.ErrorContains(t, err, "readonly")
	})

	// Each of these would be read as URI syntax if the paths were not escaped
	t.Run("paths needing escaping", func(t *testing.T) {
		dir := t.TempDir()
		path, cachePath := filepath.Join(dir, "a b?c#d.db"), filepath.Join(dir, "e f?g#h.db")
		writeCache(t, cachePath, passwordCounts(map[string]int64{"hunter2": 42}))
		writeDB(t, path, "hunter2")

		top, err := openReader(t, path, cachePath).Top(ctx, 1)
		require.NoError(t, err)
		assert.Equal(t, []Password{{"hunter2", 42}}, top)
	})
}

func TestSchema(t *testing.T) {
	ctx := context.Background()

	t.Run("outdated database is refused", func(t *testing.T) {
		dir := t.TempDir()
		path, cachePath := filepath.Join(dir, "old.db"), filepath.Join(dir, "cache.db")
		writeCache(t, cachePath, nil)
		old, err := sql.Open("sqlite", path)
		require.NoError(t, err)
		_, err = old.ExecContext(ctx, "CREATE TABLE passwords (password TEXT PRIMARY KEY, count INTEGER NOT NULL) WITHOUT ROWID")
		require.NoError(t, err)
		require.NoError(t, old.Close())

		_, err = Open(ctx, path)
		assert.ErrorIs(t, err, ErrOutdatedSchema)
		assert.ErrorContains(t, err, path)
		_, err = OpenReadOnly(ctx, path, cachePath)
		assert.ErrorIs(t, err, ErrOutdatedSchema)
	})

	t.Run("statistics tables are ignored", func(t *testing.T) {
		dir := t.TempDir()
		path, cachePath := filepath.Join(dir, "test.db"), filepath.Join(dir, "cache.db")
		writeCache(t, cachePath, nil)
		db, err := Open(ctx, path)
		require.NoError(t, err)
		require.NoError(t, db.Close())

		// ANALYZE creates sqlite_stat1, as PRAGMA optimize may
		raw, err := sql.Open("sqlite", path)
		require.NoError(t, err)
		_, err = raw.ExecContext(ctx, "ANALYZE")
		require.NoError(t, err)
		require.NoError(t, raw.Close())

		db, err = Open(ctx, path)
		require.NoError(t, err)
		require.NoError(t, db.Close())
		openReader(t, path, cachePath)
	})

	t.Run("constraints reject malformed rows", func(t *testing.T) {
		db := openTemp(t)
		for _, tc := range []struct {
			name, want string
			hash, text any
		}{
			{"short hash", "length(hash) = 20", make([]byte, 19), "hunter2"},
			{"hash as text", "TEXT value in BLOB", strings.Repeat("a", 20), "hunter2"},
			{"missing password", "NOT NULL", make([]byte, 20), nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := db.db.ExecContext(ctx, "INSERT INTO passwords VALUES (?, ?)", tc.hash, tc.text)
				assert.ErrorContains(t, err, tc.want)
			})
		}
	})
}

func TestClose(t *testing.T) {
	ctx := context.Background()

	// journalMode reports the journal mode the open database is in
	journalMode := func(t *testing.T, db *DB) string {
		t.Helper()
		// A read-only handle holds its sole connection, so the pool has none to lend
		queryRow := db.db.QueryRowContext
		if db.conn != nil {
			queryRow = db.conn.QueryRowContext
		}
		var mode string
		require.NoError(t, queryRow(ctx, "PRAGMA journal_mode").Scan(&mode))
		return mode
	}

	t.Run("no WAL files are left behind", func(t *testing.T) {
		dir := t.TempDir()
		path, cachePath := filepath.Join(dir, "test.db"), filepath.Join(dir, "cache.db")
		writeCache(t, cachePath, passwordCounts(map[string]int64{"hunter2": 42}))

		db, err := Open(ctx, path)
		require.NoError(t, err)
		assert.Equal(t, "wal", journalMode(t, db))
		store(t, db, "hunter2")
		require.NoError(t, db.Close())
		assert.NoFileExists(t, path+"-wal")
		assert.NoFileExists(t, path+"-shm")

		// The committed row survived the checkpoint the mode switch performs
		db, err = OpenReadOnly(ctx, path, cachePath)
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
		writeDB(t, path)

		db, err := Open(ctx, path)
		require.NoError(t, err)
		defer db.Close()
		assert.Equal(t, "wal", journalMode(t, db))
	})

	t.Run("switches mode after an interrupted write", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "test.db")
		db, err := Open(ctx, path)
		require.NoError(t, err)

		writer := db.NewBatchWriter()
		_, err = writer.Insert(ctx, sum("keepme"), "keepme")
		require.NoError(t, err)
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		_, err = writer.Insert(cancelled, sum("dropme"), "dropme")
		require.ErrorIs(t, err, context.Canceled)
		require.NoError(t, writer.Close())

		require.NoError(t, db.Close())
		assert.NoFileExists(t, path+"-wal")
		assert.NoFileExists(t, path+"-shm")
	})
}
