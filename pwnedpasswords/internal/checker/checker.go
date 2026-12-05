// Package checker runs candidate passwords through the membership filter and
// the breach-hash table, recording any match in the output database.
package checker

import (
	"bytes"
	"context"
	"crypto/sha1"

	"local.dev/pwnedpasswords/internal/database"
	"local.dev/pwnedpasswords/internal/filter"
	"local.dev/pwnedpasswords/internal/progress"
)

// Checker runs candidate passwords through the membership filter and, on a
// filter hit, looks them up in the hashes table, recording any breach match.
// A nil Filter means every candidate is looked up in the hashes table directly.
type Checker struct {
	Writer *database.BatchWriter
	Cache  *database.Cache
	Filter *filter.Filter
}

// Check processes one candidate: hash it, consult the filter, and on a hit look
// the hash up in the hashes table, recording any match under its hash.
// Counts land in t, which the caller folds into the shared progress.
func (c *Checker) Check(ctx context.Context, t *progress.Tally, candidate []byte) error {
	sum := sha1.Sum(candidate)
	if c.Filter != nil {
		t.FilterQueries++
		if !c.Filter.Contains(sum) {
			return nil
		}
	}

	t.HashQueries++
	// Clone only on the rare filter hit; passing sum[:] would escape sum every call.
	hash := bytes.Clone(sum[:])
	_, found, err := c.Cache.Count(ctx, hash)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}

	password := string(candidate)
	added, err := c.Writer.Insert(ctx, hash, password)
	if err != nil {
		return err
	}
	t.Found++
	t.Sample = password
	if added > 0 {
		t.Added++
	}
	return nil
}
