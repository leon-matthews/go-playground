package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"time"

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

const (
	// filterWarnLag is how long the pwnedcache may change after a filter build before a warning.
	filterWarnLag = 14 * 24 * time.Hour

	// filterMaxLag is how long the pwnedcache may change after a filter build before it is refused.
	filterMaxLag = 60 * 24 * time.Hour
)

// openFilter opens the membership filter built from the pwnedcache at cachePath.
// It returns a nil filter, with a warning, if none has been built.
// It warns if the filter lags the pwnedcache by filterWarnLag, and fails beyond filterMaxLag.
func openFilter(path, cachePath string) (*filter.Filter, error) {
	found, err := filter.Open(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		slog.Warn("no filter found; every candidate will hit the hashes table - build one with 'buildfilter'",
			"path", path)
		return nil, nil
	case err != nil:
		return nil, err
	}

	cache, err := os.Stat(cachePath)
	if err != nil {
		found.Close()
		return nil, fmt.Errorf("stat pwnedcache %q: %w", cachePath, err)
	}
	// Hashes added since the build are missing from the filter, so matching candidates are skipped
	lag := cache.ModTime().Sub(found.SourceModTime)
	days := int(lag / (24 * time.Hour))
	switch {
	case lag > filterMaxLag:
		found.Close()
		return nil, fmt.Errorf("filter %q is %d days behind the pwnedcache; rebuild it with 'buildfilter'", path, days)
	case lag >= filterWarnLag:
		slog.Warn("filter is behind the pwnedcache, so newer hashes are missed - rebuild it with 'buildfilter'",
			"path", path, "days_behind", days)
	}
	slog.Info("using filter", "path", path, "elements", found.NumEntries, "blocks", found.NumBlocks)
	return found, nil
}
