package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"

	"local.dev/pwnedpasswords/internal/checker"
	"local.dev/pwnedpasswords/internal/database"
	"local.dev/pwnedpasswords/internal/filter"
)

// openChecker opens everything a candidate-checking command needs: the output
// database and its batch writer, the pwnedcache for up to cacheConns concurrent
// lookups, and the filter if one exists.
//
// The returned function closes them all, reporting any error from the final commit.
func openChecker(ctx context.Context, dbPath, cachePath, filterPath string, cacheConns int) (_ *checker.Checker, _ func() error, err error) {
	// Each resource adds its closer here as it opens, to be closed in reverse
	var closers []func() error
	closeAll := func() error {
		var errs []error
		for _, closer := range slices.Backward(closers) {
			errs = append(errs, closer())
		}
		return errors.Join(errs...)
	}
	// Release whatever did open if a later step fails
	defer func() {
		if err != nil {
			_ = closeAll()
		}
	}()

	db, err := database.Open(ctx, dbPath)
	if err != nil {
		return nil, nil, err
	}
	closers = append(closers, db.Close)

	cache, err := database.OpenCache(ctx, cachePath, cacheConns)
	if err != nil {
		return nil, nil, err
	}
	closers = append(closers, cache.Close)
	slog.Info("using databases", "output", dbPath, "pwnedcache", cachePath)

	found, err := openFilter(filterPath, cachePath)
	if err != nil {
		return nil, nil, err
	}
	if found != nil {
		closers = append(closers, found.Close)
	}

	writer := db.NewBatchWriter()
	closers = append(closers, writer.Close)

	return &checker.Checker{Writer: writer, Cache: cache, Filter: found}, closeAll, nil
}

// openFilter opens the membership filter built from the pwnedcache at cachePath.
// It returns a nil filter, with a warning, if none has been built.
func openFilter(path, cachePath string) (*filter.Filter, error) {
	found, err := filter.Open(path, cachePath)
	switch {
	case errors.Is(err, os.ErrNotExist):
		slog.Warn("no filter found; every candidate will hit the hashes table - build one with 'buildfilter'",
			"path", path)
		return nil, nil
	case errors.Is(err, filter.ErrStale):
		return nil, fmt.Errorf("filter %q is stale; rebuild it with 'buildfilter'", path)
	case err != nil:
		return nil, err
	}
	slog.Info("using filter", "path", path, "elements", found.NumEntries, "blocks", found.NumBlocks)
	return found, nil
}
