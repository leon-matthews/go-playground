// Package buildfilter scans the pwnedcache hashes into a split-block Bloom
// filter and writes it to disk.
package buildfilter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/dustin/go-humanize"

	"local.dev/pwnedpasswords/internal/database"
	"local.dev/pwnedpasswords/internal/filter"
	"local.dev/pwnedpasswords/internal/progress"
)

// Preset pairs a filter size with the probe count that minimises its
// false-positive rate for the ~2 billion hash pwnedcache corpus. If that corpus
// grows substantially, retune using the sizing table in the [filter] package docs.
type Preset struct {
	Blocks uint64
	Probes int
}

// The presets offered to the command, tuned to the model optima for the corpus.
var (
	Preset4GB  = Preset{filter.BlocksForBytes(4 << 30), 8}
	Preset8GB  = Preset{filter.BlocksForBytes(8 << 30), 16}
	Preset16GB = Preset{filter.BlocksForBytes(16 << 30), 24}
)

// Options carries the resolved command-line settings.
type Options struct {
	CachePath  string // Fingerprinted into the filter, so a later change marks it stale
	FilterPath string
	Preset     Preset
	Progress   time.Duration

	ConsoleLog *slog.Logger // Friendly progress lines
	FileLog    *slog.Logger // Matching structured progress records
}

// Run scans every hash in the cache into a split-block Bloom filter sized by
// the preset and writes it to disk.
// It refuses to overwrite an existing filter file.
func Run(ctx context.Context, cache *database.Cache, opts Options) error {
	if _, err := os.Stat(opts.FilterPath); err == nil {
		return fmt.Errorf("filter %q already exists; remove it to rebuild", opts.FilterPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	built, err := filter.New(opts.Preset.Blocks, opts.Preset.Probes)
	if err != nil {
		return err
	}
	// Keep the GC goal near the huge live filter, rather than the default 2x
	debug.SetGCPercent(10)

	slog.Info("building filter",
		"blocks", opts.Preset.Blocks,
		"probes", opts.Preset.Probes,
		"size_gib", float64(opts.Preset.Blocks*64)/(1<<30))

	count, err := scanIntoFilter(ctx, opts, cache, built)
	if err != nil {
		return err
	}

	slog.Info("writing filter",
		"elements", count,
		"bits_per_element", float64(opts.Preset.Blocks*512)/float64(count),
		"path", opts.FilterPath)
	if err := built.Write(opts.FilterPath, opts.CachePath); err != nil {
		return err
	}
	slog.Info("filter complete", "elements", count, "path", opts.FilterPath)
	return nil
}

// scanIntoFilter streams every hash from the cache into the filter, reporting
// progress on interval and a scan summary when done. It returns the hash count.
func scanIntoFilter(ctx context.Context, opts Options, cache *database.Cache, built *filter.Builder) (int64, error) {
	prog := &buildProgress{start: time.Now()}
	rep := progress.StartReporter(opts.Progress, prog.reportTo(opts.ConsoleLog, opts.FileLog))
	defer rep.StopAndReport()

	// Hashes arrive sorted, so the filter fills its blocks in one sweep
	var count int64
	for hash, err := range cache.Hashes(ctx) {
		if err != nil {
			return count, err
		}
		built.Add(filter.SHA1Hash(hash))
		count++
		if count%progress.FlushEvery == 0 {
			prog.added.Store(count)
		}
	}
	prog.added.Store(count)
	return count, nil
}

// buildProgress tracks the hashes scanned into the filter so the reporter can
// read the running total without contending on the scan loop.
type buildProgress struct {
	added atomic.Int64
	start time.Time
}

// reportTo returns a report function that logs scan progress as a friendly
// console line and the matching structured record to the file.
func (b *buildProgress) reportTo(console, file *slog.Logger) func(kind string) {
	return func(kind string) {
		added := b.added.Load()
		elapsed := time.Since(b.start)
		var rate int64
		if elapsed > 0 {
			rate = int64(float64(added) / elapsed.Seconds())
		}
		file.Info(kind, "added", added, "rate_per_sec", rate, "elapsed_sec", int64(elapsed.Seconds()))
		if kind == "summary" {
			console.Info(fmt.Sprintf("scanned %s hashes in %s (%s/s)",
				humanize.Comma(added), elapsed.Round(time.Second), humanize.Comma(rate)))
			return
		}
		console.Info(fmt.Sprintf("scanned %s hashes (%s/s)",
			humanize.Comma(added), humanize.Comma(rate)))
	}
}
