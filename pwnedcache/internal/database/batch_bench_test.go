package database

import (
	"context"
	"fmt"
	"testing"
)

// BenchmarkChunkSizes measures insert throughput across chunk sizes.
// It shows where larger chunks stop paying for themselves.
func BenchmarkChunkSizes(b *testing.B) {
	const rowsPerPrefix = 1_750
	ctx := context.Background()

	for _, chunkSize := range []int{1, 10, 25, 50, 100, 250, 500, 1000} {
		b.Run(fmt.Sprintf("chunk-%d", chunkSize), func(b *testing.B) {
			db := openTemp(b)
			inserter, err := newHashInserter(ctx, db.db, chunkSize)
			if err != nil {
				b.Fatal(err)
			}
			defer inserter.close()

			next := 0
			for b.Loop() {
				if err := insertAll(b, db, inserter, syntheticHashes(next, rowsPerPrefix)); err != nil {
					b.Fatal(err)
				}
				next += rowsPerPrefix
			}
		})
	}
}
