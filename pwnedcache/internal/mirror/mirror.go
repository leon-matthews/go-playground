// Package mirror keeps a local database in step with the Pwned Passwords service.
//
// Downloading the entire corpus is free, and does not require an access key,
// so please use good manners. Over a million HTTP requests are required!
//
// Each prefix's ETag is stored alongside its hashes, so a later run downloads
// only the hash lists that have changed since the one before.
package mirror

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"local.dev/pwnedcache/internal/database"
	"local.dev/pwnedcache/internal/pwned"
)

// Report progress at this interval unless [Updater.Progress] is set
const defaultProgressInterval = 10 * time.Second

// Run this many fetch workers unless [Updater.Concurrency] is set
const defaultConcurrency = 100

// Small channel buffers decouple the pipeline stages a little
const channelBuffer = 64

// An Updater fetches every hash list and stores it in the database.
// Stored ETags let repeat runs skip lists that have not changed, so an
// interrupted update resumes where it left off.
type Updater struct {
	client *pwned.Client
	db     *database.DB

	// Concurrency is the number of parallel fetch workers
	Concurrency int

	// Limit stops the run after attempting this many prefixes, if greater than zero
	Limit int

	// Progress is the interval between progress reports
	Progress time.Duration

	// ConsoleLog receives friendly one-line progress; FileLog receives the
	// matching structured record. Both fall back to slog.Default() when nil.
	ConsoleLog *slog.Logger
	FileLog    *slog.Logger
}

// A result carries one prefix's fetch outcome from a worker to the collector
type result struct {
	prefix pwned.Prefix
	resp   *pwned.HashResponse
	hashes []pwned.Hash // Parsed and ready to store; nil if unchanged
	bytes  int          // Size of the fetched hash list body
	err    error
}

// NewUpdater builds an Updater that fetches with client into the given database.
func NewUpdater(client *pwned.Client, db *database.DB) *Updater {
	return &Updater{client: client, db: db}
}

// Run fetches every prefix using parallel workers, returning early if ctx
// is cancelled. Individual fetch or parse failures are logged and skipped.
func (u *Updater) Run(ctx context.Context) error {
	interval := u.Progress
	if interval <= 0 {
		interval = defaultProgressInterval
	}
	workers := u.Concurrency
	if workers <= 0 {
		workers = defaultConcurrency
	}

	etags, cached, err := u.db.Etags(ctx)
	if err != nil {
		return err
	}
	u.reportCacheLoaded(ctx, cached, workers)

	// Cancelling shuts down the generator and workers if storing fails
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	prefixes := u.generate(ctx)
	results := fetchWorkers(ctx, u.client, workers, etags, prefixes)

	// Run's own goroutine collects results, and is the sole database writer,
	// so the counters need no locks and SQLite sees no write contention.
	start := time.Now()
	since, sinceProcessed := start, 0
	next := start.Add(interval)
	var c counters
	for res := range results {
		// Drain remaining results without processing once cancelled
		if ctx.Err() != nil {
			continue
		}
		if res.err != nil {
			slog.Error("prefix failed", "prefix", res.prefix, "error", res.err)
			c.failed++
			continue
		}

		if !res.resp.Changed {
			c.unchanged++
		} else {
			if err := u.db.StoreHashList(ctx, res.prefix, res.resp.Etag, res.hashes); err != nil {
				// Cancellation mid-store is not a failure either
				if ctx.Err() != nil {
					continue
				}
				return fmt.Errorf("storing prefix %q: %w", res.prefix, err)
			}
			c.fetched++
			c.downloaded += int64(res.bytes)
		}

		c.processed++
		if now := time.Now(); now.After(next) {
			rate := ratePerSecond(c.processed-sinceProcessed, now.Sub(since))
			u.report(ctx, c, rate, now.Sub(start), false)
			since, sinceProcessed = now, c.processed
			next = now.Add(interval)
		}
	}

	// The summary covers the whole run, so its rate is the overall average
	end := time.Now()
	u.report(ctx, c, ratePerSecond(c.processed, end.Sub(start)), end.Sub(start), true)
	return ctx.Err()
}

// etagFor returns the stored ETag for a prefix, or "" when it is not cached.
func etagFor(etags []string, prefix pwned.Prefix) string {
	index, err := prefix.Index()
	if err != nil {
		return ""
	}
	return etags[index]
}

// generate feeds prefixes into a channel until done, limited, or cancelled.
func (u *Updater) generate(ctx context.Context) <-chan pwned.Prefix {
	out := make(chan pwned.Prefix, channelBuffer)
	go func() {
		defer close(out)
		count := 0
		for prefix := range pwned.Prefixes() {
			if u.Limit > 0 && count >= u.Limit {
				return
			}
			select {
			case out <- prefix:
				count++
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

// fetchWorkers starts parallel workers that fetch and parse hash lists, returning their results.
// The results channel closes once the last worker has finished.
func fetchWorkers(
	ctx context.Context,
	client *pwned.Client,
	workers int,
	etags []string,
	prefixes <-chan pwned.Prefix,
) <-chan result {
	out := make(chan result, channelBuffer)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			// One buffer per worker, reused for every body that worker reads
			buf := new(bytes.Buffer)
			for prefix := range prefixes {
				res := result{prefix: prefix}
				res.resp, res.err = client.Fetch(ctx, prefix, etagFor(etags, prefix), buf)
				// Parsing here keeps the single database writer free for database work
				if res.err == nil && res.resp.Changed {
					res.bytes = len(res.resp.Hashes)
					res.hashes, res.err = pwned.ParseHashList(prefix, res.resp.Hashes)
					if res.err != nil {
						res.err = fmt.Errorf("parsing hash list: %w", res.err)
					}
					// The raw body is dead weight once parsed
					res.resp.Hashes = nil
				}
				select {
				case out <- res:
				case <-ctx.Done():
					return
				}
			}
		})
	}
	go func() {
		wg.Wait()
		close(out)
	}()
	return out
}
