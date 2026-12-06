package mirror

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/dustin/go-humanize"

	"local.dev/pwnedcache/internal/pwned"
)

// counters accumulates totals over a whole update run
type counters struct {
	processed  int   // Prefixes handled, one way or another
	fetched    int   // Fresh hash lists downloaded and stored
	unchanged  int   // Hash lists skipped thanks to a matching ETag
	failed     int   // Fetches that failed and were skipped
	downloaded int64 // Bytes of hash list data received
}

// reportCacheLoaded announces how much of the database is already cached, both
// as a sign of life and as a completeness figure before the update begins.
func (u *Updater) reportCacheLoaded(ctx context.Context, cached, workers int) {
	percent := 100 * float64(cached) / pwned.PrefixCount
	u.fileLogger().LogAttrs(
		ctx, slog.LevelInfo, "cache loaded",
		slog.Int("cached", cached),
		slog.Int("total", pwned.PrefixCount),
		slog.Float64("percent", math.Round(percent*10)/10),
		slog.Int("workers", workers),
	)
	u.consoleLogger().Info(fmt.Sprintf(
		"%s of %s prefixes already cached (%.1f%%) - starting update with %d workers",
		humanize.Comma(int64(cached)), humanize.Comma(int64(pwned.PrefixCount)), percent, workers,
	))
}

// report writes a friendly line to the console and the matching structured
// record to the file, as either "progress" or a final "summary". rate is the
// per-second rate over the reporting window; elapsed is the whole run so far.
func (u *Updater) report(ctx context.Context, c counters, rate float64, elapsed time.Duration, final bool) {
	percent := 100 * float64(c.processed) / pwned.PrefixCount
	remaining, etaKnown := eta(c.processed, u.Limit, rate)

	// Structured record for the log file
	attrs := []slog.Attr{
		slog.Float64("percent", math.Round(percent*10)/10),
		slog.Int("processed", c.processed),
		slog.Int("fetched", c.fetched),
		slog.Int("unchanged", c.unchanged),
		slog.Int("failed", c.failed),
		slog.String("downloaded", humanize.Bytes(uint64(c.downloaded))),
		slog.Float64("per_second", math.Round(rate*10)/10),
		slog.Duration("elapsed", elapsed.Round(time.Second)),
	}
	kind := "summary"
	if !final {
		kind = "progress"
		// A stalled window has no estimate, so omit eta rather than log a false 0
		if etaKnown {
			attrs = append(attrs, slog.Duration("eta", remaining))
		}
	}
	u.fileLogger().LogAttrs(ctx, slog.LevelInfo, kind, attrs...)

	// Friendly one-line version for the console
	u.consoleLogger().Info(humanReport(c, rate, percent, elapsed, remaining, etaKnown, final))
}

// humanReport renders a friendly one-line progress or summary message.
func humanReport(c counters, rate, percent float64, elapsed, remaining time.Duration, etaKnown, final bool) string {
	counts := fmt.Sprintf(
		"%s fetched, %s unchanged, %s failed",
		humanize.Comma(int64(c.fetched)),
		humanize.Comma(int64(c.unchanged)),
		humanize.Comma(int64(c.failed)),
	)
	size := humanize.Bytes(uint64(c.downloaded))
	perSecond := humanize.Comma(int64(math.Round(rate)))

	if final {
		return fmt.Sprintf(
			"Finished %s of %s prefixes: %s - %s at %s/s in %s",
			humanize.Comma(int64(c.processed)), humanize.Comma(int64(pwned.PrefixCount)),
			counts, size, perSecond, elapsed.Round(time.Second),
		)
	}
	etaText := "unknown"
	if etaKnown {
		etaText = remaining.String()
	}
	return fmt.Sprintf(
		"Processed %s prefixes (%.1f%%): %s - %s at %s/s, ETA %s",
		humanize.Comma(int64(c.processed)),
		percent, counts, size, perSecond, etaText,
	)
}

// consoleLogger returns the friendly console logger, or the default if unset.
func (u *Updater) consoleLogger() *slog.Logger {
	if u.ConsoleLog != nil {
		return u.ConsoleLog
	}
	return slog.Default()
}

// fileLogger returns the structured file logger, or the default if unset.
func (u *Updater) fileLogger() *slog.Logger {
	if u.FileLog != nil {
		return u.FileLog
	}
	return slog.Default()
}

// ratePerSecond is processed items per second over window, guarding a zero window.
func ratePerSecond(processed int, window time.Duration) float64 {
	if window <= 0 {
		return 0
	}
	return float64(processed) / window.Seconds()
}

// eta estimates the time remaining to finish the run at the given rate. ok is
// false when the rate is too low to estimate, i.e. the run has stalled.
func eta(processed, limit int, rate float64) (remaining time.Duration, ok bool) {
	target := pwned.PrefixCount
	if limit > 0 && limit < pwned.PrefixCount {
		target = limit
	}
	left := target - processed
	if left <= 0 {
		return 0, true // essentially done, so zero is honest
	}
	if rate <= 0 {
		return 0, false // stalled: no basis for an estimate
	}
	return time.Duration(float64(left) / rate * float64(time.Second)).Round(time.Second), true
}
