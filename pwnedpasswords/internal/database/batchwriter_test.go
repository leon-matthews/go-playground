package database

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBatchWriter(t *testing.T) {
	ctx := context.Background()

	// storedPassword reads back the password committed under hash
	storedPassword := func(t *testing.T, db *DB, hash []byte) (string, error) {
		t.Helper()
		var password string
		err := db.db.QueryRowContext(ctx, "SELECT password FROM passwords WHERE hash = ?", hash).Scan(&password)
		return password, err
	}

	t.Run("reports whether each insert added a row", func(t *testing.T) {
		db := openTemp(t)
		bw := db.NewBatchWriter()

		added, err := bw.Insert(ctx, sum("hunter2"), "hunter2")
		require.NoError(t, err)
		assert.Equal(t, int64(1), added, "new row")

		added, err = bw.Insert(ctx, sum("hunter2"), "hunter2")
		require.NoError(t, err)
		assert.Equal(t, int64(0), added, "already present")

		// A fresh query only sees the rows once close commits the open batch.
		require.NoError(t, bw.Close())
		password, err := storedPassword(t, db, sum("hunter2"))
		require.NoError(t, err)
		assert.Equal(t, "hunter2", password)
		var rows int64
		require.NoError(t, db.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM passwords").Scan(&rows))
		assert.Equal(t, int64(1), rows)
	})

	t.Run("cancellation is not fatal and close still commits", func(t *testing.T) {
		db := openTemp(t)
		bw := db.NewBatchWriter()

		_, err := bw.Insert(ctx, sum("keepme"), "keepme")
		require.NoError(t, err)

		cctx, cancel := context.WithCancel(ctx)
		cancel()
		_, err = bw.Insert(cctx, sum("dropme"), "dropme")
		assert.ErrorIs(t, err, context.Canceled)

		require.NoError(t, bw.Close())
		_, err = storedPassword(t, db, sum("keepme"))
		assert.NoError(t, err, "pre-cancellation row survives")
		_, err = storedPassword(t, db, sum("dropme"))
		assert.ErrorIs(t, err, sql.ErrNoRows, "cancelled insert did not persist")
	})

	t.Run("is safe under concurrent writers", func(t *testing.T) {
		db := openTemp(t)
		bw := db.NewBatchWriter()

		// workers*each exceeds batchMaxRows, so a count-triggered commit fires
		// mid-run while other goroutines are inserting - the path -race must clear.
		const workers, each = 8, 2000
		var wg sync.WaitGroup
		for w := range workers {
			wg.Go(func() {
				for i := range each {
					password := fmt.Sprintf("w%d-%d", w, i)
					if _, err := bw.Insert(ctx, sum(password), password); err != nil {
						t.Errorf("insert: %v", err)
						return
					}
				}
			})
		}
		wg.Wait()
		require.NoError(t, bw.Close())

		var rows int64
		require.NoError(t, db.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM passwords").Scan(&rows))
		assert.Equal(t, int64(workers*each), rows)
	})
}
