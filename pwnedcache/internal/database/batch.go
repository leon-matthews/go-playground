package database

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"local.dev/pwnedcache/internal/pwned"
)

// insertChunkSize is the number of rows bound to the reusable INSERT statement.
// Larger chunks amortise per-statement overhead, but past about 100 rows the
// gain is negligible; see BenchmarkChunkSizes.
const insertChunkSize = 100

// A hashInserter writes hash rows in bulk using multi-row INSERT statements.
//
// Full chunks of rows run through a statement prepared once at construction;
// any remainder runs through an exact-size statement built per call. sqlc
// cannot generate multi-row inserts for SQLite, hence this hand-written type.
type hashInserter struct {
	chunkSize      int
	chunkStatement *sql.Stmt
}

// newHashInserter prepares a chunk statement of chunkSize rows against db.
func newHashInserter(ctx context.Context, db *sql.DB, chunkSize int) (*hashInserter, error) {
	statement, err := db.PrepareContext(ctx, insertHashesSQL(chunkSize))
	if err != nil {
		return nil, fmt.Errorf("preparing bulk insert: %w", err)
	}
	return &hashInserter{chunkSize: chunkSize, chunkStatement: statement}, nil
}

// close releases the prepared chunk statement.
func (h *hashInserter) close() error {
	return h.chunkStatement.Close()
}

// insert writes every hash inside the given transaction.
// Hashes are not deduplicated: one that already exists in the table, or
// appears twice in hashes, fails the whole call with a constraint error.
func (h *hashInserter) insert(ctx context.Context, tx *sql.Tx, hashes []pwned.Hash) error {
	arguments := make([]any, 0, 2*min(len(hashes), h.chunkSize))

	if len(hashes) >= h.chunkSize {
		// One transaction-scoped statement serves every full chunk
		statement := tx.StmtContext(ctx, h.chunkStatement)
		for len(hashes) >= h.chunkSize {
			arguments = bindHashes(arguments, hashes[:h.chunkSize])
			hashes = hashes[h.chunkSize:]
			if _, err := statement.ExecContext(ctx, arguments...); err != nil {
				return fmt.Errorf("inserting hashes: %w", err)
			}
		}
	}

	if len(hashes) == 0 {
		return nil
	}
	arguments = bindHashes(arguments, hashes)
	if _, err := tx.ExecContext(ctx, insertHashesSQL(len(hashes)), arguments...); err != nil {
		return fmt.Errorf("inserting hashes: %w", err)
	}
	return nil
}

// bindHashes flattens hashes into bind arguments, reusing the given backing slice.
func bindHashes(arguments []any, hashes []pwned.Hash) []any {
	arguments = arguments[:0]
	for _, hash := range hashes {
		arguments = append(arguments, hash.SHA1, hash.Count)
	}
	return arguments
}

// insertHashesSQL builds a multi-row INSERT statement for the given row count.
func insertHashesSQL(rows int) string {
	var builder strings.Builder
	builder.Grow(48 + 6*rows)
	builder.WriteString("INSERT INTO hashes (hash, count) VALUES ")
	for i := range rows {
		if i > 0 {
			builder.WriteByte(',')
		}
		builder.WriteString("(?,?)")
	}
	return builder.String()
}
