package database

import (
	"context"
	"encoding/binary"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"local.dev/pwnedcache/internal/database/internal/sqlite"
	"local.dev/pwnedcache/internal/pwned"
)

// syntheticHashes builds distinct 20-byte hashes with predictable counts.
// Hashes are numbered from offset so successive calls never collide.
func syntheticHashes(offset, count int) []pwned.Hash {
	hashes := make([]pwned.Hash, count)
	for i := range count {
		sha1 := make([]byte, 20)
		binary.BigEndian.PutUint64(sha1[12:], uint64(offset+i))
		hashes[i] = pwned.Hash{SHA1: sha1, Count: int64(offset + i + 1)}
	}
	return hashes
}

// openTemp builds a fresh database in a per-test temporary folder.
func openTemp(t testing.TB) *DB {
	t.Helper()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close(ctx)) })
	return db
}

// insertAll runs one insert call inside a committed transaction.
func insertAll(t testing.TB, db *DB, inserter *hashInserter, hashes []pwned.Hash) error {
	t.Helper()
	ctx := context.Background()
	tx, err := db.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	if err := inserter.insert(ctx, tx, hashes); err != nil {
		require.NoError(t, tx.Rollback())
		return err
	}
	return tx.Commit()
}

// countHashes returns how many rows the hashes table holds.
func countHashes(t *testing.T, db *DB) int {
	t.Helper()
	var count int
	err := db.db.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM hashes").Scan(&count)
	require.NoError(t, err)
	return count
}

func TestHashInserter(t *testing.T) {
	ctx := context.Background()

	// Sizes chosen around the 100-row chunk inside hashInserter
	cases := []struct {
		name string
		rows int
	}{
		{"empty", 0},
		{"single row", 1},
		{"partial chunk", 70},
		{"exact chunk", 100},
		{"chunks plus tail", 2_317},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := openTemp(t)
			hashes := syntheticHashes(0, tc.rows)
			require.NoError(t, insertAll(t, db, db.inserter, hashes))
			assert.Equal(t, tc.rows, countHashes(t, db))

			// Every row landed with its own count, not a neighbour's
			for _, hash := range hashes {
				count, err := db.queries.GetHashCount(ctx, hash.SHA1)
				require.NoError(t, err)
				assert.Equal(t, hash.Count, count)
			}
		})
	}

	t.Run("duplicate hash fails whole call", func(t *testing.T) {
		db := openTemp(t)
		hashes := syntheticHashes(0, 10)
		hashes[9] = hashes[0]
		require.ErrorContains(t, insertAll(t, db, db.inserter, hashes), "UNIQUE constraint")
		assert.Equal(t, 0, countHashes(t, db))
	})
}

// BenchmarkInsertHashes compares one prefix's worth of single-row inserts
// against the batched equivalent, each iteration in its own transaction.
func BenchmarkInsertHashes(b *testing.B) {
	const rowsPerPrefix = 1_750
	ctx := context.Background()

	b.Run("single row", func(b *testing.B) {
		db := openTemp(b)
		next := 0
		for b.Loop() {
			tx, err := db.db.BeginTx(ctx, nil)
			if err != nil {
				b.Fatal(err)
			}
			qtx := db.queries.WithTx(tx)
			for _, hash := range syntheticHashes(next, rowsPerPrefix) {
				row := sqlite.InsertHashParams{Hash: hash.SHA1, Count: hash.Count}
				if err := qtx.InsertHash(ctx, row); err != nil {
					b.Fatal(err)
				}
			}
			if err := tx.Commit(); err != nil {
				b.Fatal(err)
			}
			next += rowsPerPrefix
		}
	})

	b.Run("batched", func(b *testing.B) {
		db := openTemp(b)
		next := 0
		for b.Loop() {
			if err := insertAll(b, db, db.inserter, syntheticHashes(next, rowsPerPrefix)); err != nil {
				b.Fatal(err)
			}
			next += rowsPerPrefix
		}
	})
}
