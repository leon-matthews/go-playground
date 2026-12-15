package database_test

import (
	"context"
	"database/sql"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"local.dev/pwnedcache/internal/database"
	"local.dev/pwnedcache/internal/pwned"
)

// open builds a fresh database in a per-test temporary folder.
func open(t testing.TB) *database.DB {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close(ctx)) })
	return db
}

// pragma reads one pragma's value from the given connection.
func pragma(t *testing.T, db *sql.DB, name string) string {
	t.Helper()
	var got string
	require.NoError(t, db.QueryRowContext(context.Background(), "PRAGMA "+name).Scan(&got))
	return got
}

// fromHex decodes a hexadecimal string, failing the test on error.
func fromHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

// assertBreaches checks the count and downloaded flag Breaches reports for hash.
func assertBreaches(t *testing.T, db *database.DB, hash []byte, wantCount int64, wantDownloaded bool) {
	t.Helper()
	count, downloaded, err := db.Breaches(context.Background(), hash)
	require.NoError(t, err)
	assert.Equal(t, wantCount, count)
	assert.Equal(t, wantDownloaded, downloaded)
}

func TestPragmas(t *testing.T) {
	ctx := context.Background()

	// assertPragmas checks each pragma is live on the connection under test
	assertPragmas := func(t *testing.T, db *sql.DB, cases [][2]string) {
		for _, tc := range cases {
			t.Run(tc[0], func(t *testing.T) {
				assert.Equal(t, tc[1], pragma(t, db, tc[0]))
			})
		}
	}

	t.Run("bulk load", func(t *testing.T) {
		db := open(t)
		assertPragmas(t, db.SQL(), [][2]string{
			{"journal_mode", "wal"},
			{"locking_mode", "exclusive"},
			{"synchronous", "1"}, // NORMAL
			{"cache_size", "-65536"},
			{"temp_store", "2"}, // MEMORY
		})
	})

	t.Run("read only", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "test.db")
		db, err := database.Open(ctx, path)
		require.NoError(t, err)
		require.NoError(t, db.Close(ctx))

		db, err = database.OpenReadOnly(ctx, path)
		require.NoError(t, err)
		defer db.Close(ctx)

		assertPragmas(t, db.SQL(), [][2]string{
			{"query_only", "1"},
			{"cache_size", "-65536"},
			{"temp_store", "2"}, // MEMORY
			// Opening to read leaves the journal mode Close settled on
			{"journal_mode", "delete"},
			{"locking_mode", "normal"},
		})
	})
}

func TestOpenReadOnly(t *testing.T) {
	ctx := context.Background()

	t.Run("missing database is not created", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "missing.db")
		_, err := database.OpenReadOnly(ctx, path)
		assert.ErrorIs(t, err, database.ErrNotFound)
		assert.NoFileExists(t, path)
	})

	t.Run("existing database is queryable", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "test.db")
		db, err := database.Open(ctx, path)
		require.NoError(t, err)
		hash := pwned.Hash{SHA1: fromHex(t, "cafe5"+strings.Repeat("0", 35)), Count: 7}
		require.NoError(t, db.StoreHashList(ctx, "cafe5", "etag", []pwned.Hash{hash}))
		require.NoError(t, db.Close(ctx))

		db, err = database.OpenReadOnly(ctx, path)
		require.NoError(t, err)
		defer db.Close(ctx)
		assertBreaches(t, db, hash.SHA1, 7, true)

		// Writes are refused by the handle, and by the connection beneath it
		assert.Error(t, db.StoreHashList(ctx, "cafe5", "etag", nil))
		_, err = db.SQL().ExecContext(ctx, "DELETE FROM hashes")
		assert.Error(t, err)
	})

	// Each of these would be read as URI syntax if the path were not escaped
	t.Run("path needing escaping", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "a b?c#d.db")
		db, err := database.Open(ctx, path)
		require.NoError(t, err)
		require.NoError(t, db.Close(ctx))

		// Open wrote to the exact path asked for, not a truncated one
		assert.FileExists(t, path)

		db, err = database.OpenReadOnly(ctx, path)
		require.NoError(t, err)
		defer db.Close(ctx)
		assert.NoError(t, db.SQL().PingContext(ctx))
	})
}

func TestClose(t *testing.T) {
	ctx := context.Background()

	// journalMode reports the mode recorded in the database file itself
	journalMode := func(t *testing.T, path string) string {
		t.Helper()
		db, err := database.OpenReadOnly(ctx, path)
		require.NoError(t, err)
		defer db.Close(ctx)
		return pragma(t, db.SQL(), "journal_mode")
	}

	t.Run("no WAL files are left behind", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "test.db")
		db, err := database.Open(ctx, path)
		require.NoError(t, err)

		hash := pwned.Hash{SHA1: fromHex(t, "cafe5"+strings.Repeat("0", 35)), Count: 7}
		require.NoError(t, db.StoreHashList(ctx, "cafe5", "etag", []pwned.Hash{hash}))
		require.NoError(t, db.Close(ctx))
		assert.NoFileExists(t, path+"-wal")
		assert.NoFileExists(t, path+"-shm")

		// The committed row survived the checkpoint the mode switch performs
		db, err = database.OpenReadOnly(ctx, path)
		require.NoError(t, err)
		assertBreaches(t, db, hash.SHA1, 7, true)
		require.NoError(t, db.Close(ctx))

		// A read-only connection to a rollback-journal database creates neither
		assert.NoFileExists(t, path+"-wal")
		assert.NoFileExists(t, path+"-shm")
	})

	t.Run("switches mode despite a cancelled context", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "test.db")
		cancelled, cancel := context.WithCancel(ctx)
		db, err := database.Open(cancelled, path)
		require.NoError(t, err)

		cancel()
		require.NoError(t, db.Close(cancelled))
		assert.Equal(t, "delete", journalMode(t, path))
	})
}

func TestStoreHashList(t *testing.T) {
	ctx := context.Background()
	db := open(t)

	// Two hashes inside the "cafe5" prefix range, one in its neighbour
	inside1 := pwned.Hash{SHA1: fromHex(t, "cafe5"+"003d68eb55068c33ace09247ee4c639306b"), Count: 1}
	inside2 := pwned.Hash{SHA1: fromHex(t, "cafe5"+strings.Repeat("f", 35)), Count: 2}
	outside := pwned.Hash{SHA1: fromHex(t, "cafe6"+strings.Repeat("0", 35)), Count: 3}
	require.NoError(t, db.StoreHashList(ctx, "cafe5", "etag-1", []pwned.Hash{inside1, inside2}))
	require.NoError(t, db.StoreHashList(ctx, "cafe6", "etag-2", []pwned.Hash{outside}))
	assertBreaches(t, db, inside1.SHA1, 1, true)
	assertBreaches(t, db, inside2.SHA1, 2, true)

	// Storing again replaces the whole list, including its upper bound
	replacement := pwned.Hash{SHA1: fromHex(t, "cafe5"+strings.Repeat("0", 35)), Count: 9}
	require.NoError(t, db.StoreHashList(ctx, "cafe5", "etag-3", []pwned.Hash{replacement}))
	assertBreaches(t, db, replacement.SHA1, 9, true)
	assertBreaches(t, db, inside1.SHA1, 0, true)
	assertBreaches(t, db, inside2.SHA1, 0, true)

	// The neighbouring prefix is untouched
	assertBreaches(t, db, outside.SHA1, 3, true)

	// The ETag was updated in place rather than added alongside
	etags, cached, err := db.Etags(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, cached)
	index, err := pwned.Prefix("cafe5").Index()
	require.NoError(t, err)
	assert.Equal(t, "etag-3", etags[index])

	// A failed store changes nothing
	duplicate := []pwned.Hash{replacement, replacement}
	require.ErrorContains(t, db.StoreHashList(ctx, "cafe5", "etag-4", duplicate), "UNIQUE constraint")
	assertBreaches(t, db, replacement.SHA1, 9, true)
	etags, _, err = db.Etags(ctx)
	require.NoError(t, err)
	assert.Equal(t, "etag-3", etags[index])
}

func TestEtags(t *testing.T) {
	ctx := context.Background()

	t.Run("empty database", func(t *testing.T) {
		etags, cached, err := open(t).Etags(ctx)
		require.NoError(t, err)
		assert.Equal(t, 0, cached)
		assert.Len(t, etags, pwned.PrefixCount)
	})

	t.Run("indexed by prefix", func(t *testing.T) {
		db := open(t)
		require.NoError(t, db.StoreHashList(ctx, "00001", "etag-a", nil))
		require.NoError(t, db.StoreHashList(ctx, "fffff", "etag-b", nil))
		require.NoError(t, db.StoreHashList(ctx, "cafe5", "", nil)) // Stored without an ETag

		etags, cached, err := db.Etags(ctx)
		require.NoError(t, err)
		assert.Equal(t, 2, cached)
		assert.Equal(t, "", etags[0])
		assert.Equal(t, "etag-a", etags[1])
		assert.Equal(t, "etag-b", etags[pwned.PrefixCount-1])
	})
}

func TestBreaches(t *testing.T) {
	ctx := context.Background()
	db := open(t)
	stored := pwned.Hash{SHA1: fromHex(t, "cafe5"+strings.Repeat("1", 35)), Count: 42}
	require.NoError(t, db.StoreHashList(ctx, "cafe5", "etag", []pwned.Hash{stored}))

	t.Run("stored hash has its count", func(t *testing.T) {
		assertBreaches(t, db, stored.SHA1, 42, true)
	})

	t.Run("absent from a stored list is zero", func(t *testing.T) {
		assertBreaches(t, db, fromHex(t, "cafe5"+strings.Repeat("2", 35)), 0, true)
	})

	t.Run("list never stored is not downloaded", func(t *testing.T) {
		assertBreaches(t, db, fromHex(t, "cafe6"+strings.Repeat("2", 35)), 0, false)
	})
}

func TestSchema(t *testing.T) {
	ctx := context.Background()

	t.Run("outdated database is refused", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "old.db")
		old, err := sql.Open("sqlite", path)
		require.NoError(t, err)
		_, err = old.ExecContext(ctx, `
			CREATE TABLE prefixes (id INTEGER PRIMARY KEY, prefix TEXT NOT NULL UNIQUE, updated INTEGER, etag TEXT);
			CREATE TABLE hashes (hash BLOB PRIMARY KEY, count INTEGER NOT NULL) WITHOUT ROWID;`)
		require.NoError(t, err)
		require.NoError(t, old.Close())

		_, err = database.Open(ctx, path)
		assert.ErrorIs(t, err, database.ErrOutdatedSchema)
		assert.ErrorContains(t, err, path)
		_, err = database.OpenReadOnly(ctx, path)
		assert.ErrorIs(t, err, database.ErrOutdatedSchema)
	})

	t.Run("statistics tables are ignored", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "test.db")
		db, err := database.Open(ctx, path)
		require.NoError(t, err)
		require.NoError(t, db.Close(ctx))

		// ANALYZE creates sqlite_stat1, as PRAGMA optimize may
		raw, err := sql.Open("sqlite", path)
		require.NoError(t, err)
		_, err = raw.ExecContext(ctx, "ANALYZE")
		require.NoError(t, err)
		require.NoError(t, raw.Close())

		db, err = database.Open(ctx, path)
		require.NoError(t, err)
		require.NoError(t, db.Close(ctx))
		db, err = database.OpenReadOnly(ctx, path)
		require.NoError(t, err)
		require.NoError(t, db.Close(ctx))
	})

	t.Run("constraints reject malformed rows", func(t *testing.T) {
		db := open(t).SQL()
		const (
			prefixCheck  = "CHECK constraint failed: length(prefix)"
			insertPrefix = "INSERT INTO prefixes VALUES (?, 1, NULL)"
		)
		for _, tc := range []struct {
			name, query, want string
			arg               any
		}{
			{"uppercase prefix", insertPrefix, prefixCheck, "CAFE5"},
			{"non-hex prefix", insertPrefix, prefixCheck, "cafeg"},
			{"short prefix", insertPrefix, prefixCheck, "cafe"},
			{"missing updated", "INSERT INTO prefixes VALUES (?, NULL, NULL)", "NOT NULL", "cafe5"},
			{"short hash", "INSERT INTO hashes VALUES (?, 1)", "length(hash) = 20", make([]byte, 19)},
			{"hash as text", "INSERT INTO hashes VALUES (?, 1)", "TEXT value in BLOB", strings.Repeat("a", 20)},
			{"zero count", "INSERT INTO hashes VALUES (?, 0)", "count > 0", make([]byte, 20)},
			{"count as text", "INSERT INTO hashes VALUES (?, 'seven')", "TEXT value in INTEGER", make([]byte, 20)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := db.ExecContext(ctx, tc.query, tc.arg)
				assert.ErrorContains(t, err, tc.want)
			})
		}
	})
}
