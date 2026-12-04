package export

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/dustin/go-humanize"

	"local.dev/pwnedpasswords/internal/database"
	"local.dev/pwnedpasswords/internal/progress"
)

// mergeCounters tallies a merge run. Its fields are atomic because the reporter
// goroutine reads them while the merge loop updates them.
type mergeCounters struct {
	read      atomic.Int64           // valid rows parsed (merged + skipped)
	merged    atomic.Int64           // rows inserted
	skipped   atomic.Int64           // rows whose password was already present
	malformed atomic.Int64           // rows dropped with a warning
	sample    atomic.Pointer[string] // most recent valid row, for display
}

// recordMerged counts one freshly inserted password.
func (m *mergeCounters) recordMerged(password string) {
	m.read.Add(1)
	m.merged.Add(1)
	m.sample.Store(&password)
}

// recordSkipped counts one password that was already present.
func (m *mergeCounters) recordSkipped(password string) {
	m.read.Add(1)
	m.skipped.Add(1)
	m.sample.Store(&password)
}

// recordMalformed counts one dropped row.
func (m *mergeCounters) recordMalformed() {
	m.malformed.Add(1)
}

// mergeSnapshot is a point-in-time read of the counters, used for per-file deltas.
type mergeSnapshot struct {
	read, merged, skipped, malformed int64
}

// snapshot reads the four tallies together.
func (m *mergeCounters) snapshot() mergeSnapshot {
	return mergeSnapshot{
		read:      m.read.Load(),
		merged:    m.merged.Load(),
		skipped:   m.skipped.Load(),
		malformed: m.malformed.Load(),
	}
}

// reportTo returns a report function that logs the tallies as a friendly console
// line and the matching structured record to the file.
func (m *mergeCounters) reportTo(console, file *slog.Logger) func(kind string) {
	return func(kind string) {
		read, merged := m.read.Load(), m.merged.Load()
		skipped, malformed := m.skipped.Load(), m.malformed.Load()
		sample := ""
		if s := m.sample.Load(); s != nil {
			sample = *s
		}
		file.Info(
			kind,
			"read", read,
			"merged", merged,
			"skipped_existing", skipped,
			"skipped_malformed", malformed,
		)
		console.Info(humanMergeProgress(kind, read, merged, skipped, malformed, sample))
	}
}

// humanMergeProgress renders a friendly one-line progress or summary message.
func humanMergeProgress(kind string, read, merged, skipped, malformed int64, sample string) string {
	line := fmt.Sprintf(
		"%s read > %s merged > %s existing > %s malformed",
		humanize.Comma(read),
		humanize.Comma(merged),
		humanize.Comma(skipped),
		humanize.Comma(malformed),
	)
	if sample != "" {
		line += " > current: " + sample
	}
	if kind == "summary" {
		return "Finished: " + line
	}
	return line
}

// MergeOptions carries the resolved command-line settings for [Merge].
type MergeOptions struct {
	DBPath   string
	Files    []string
	Stdin    io.Reader // Read in place of a file named "-"
	Progress time.Duration

	ConsoleLog *slog.Logger // Friendly progress lines
	FileLog    *slog.Logger // Matching structured progress records
}

// Merge streams one or more CSVs of "password,count" rows into the output
// database, inserting each password that is not already present and leaving
// existing counts untouched. Every input is opened up front so a bad path fails
// before any heavy work begins. A path of "-" reads from stdin. Malformed rows are
// skipped with a warning rather than aborting the run, so one bad line cannot
// spoil a long restore.
func Merge(ctx context.Context, opts MergeOptions) (err error) {
	db, err := database.Open(ctx, opts.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()

	writer := db.NewBatchWriter()
	defer func() {
		if cerr := writer.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	inputs, closeInputs, err := openMergeInputs(opts.Files, opts.Stdin)
	if err != nil {
		return err
	}
	defer closeInputs()

	var counters mergeCounters
	rep := progress.StartReporter(opts.Progress, counters.reportTo(opts.ConsoleLog, opts.FileLog))
	defer rep.StopAndReport()

	// Writes use a cancellation-free context so the row in flight at an interrupt
	// lands cleanly; the loops below honour ctx themselves, and closing the writer
	// commits every row read so far. Merge is additive, so a rerun skips them.
	dbCtx := context.WithoutCancel(ctx)

	for _, in := range inputs {
		if ctx.Err() != nil {
			break
		}
		slog.Info("merging CSV into database", "csv", in.name, "database", opts.DBPath)
		before := counters.snapshot()
		if err := mergeFile(ctx, dbCtx, writer, &counters, in.reader); err != nil {
			return fmt.Errorf("merging %q: %w", in.name, err)
		}
		after := counters.snapshot()
		slog.Info("merged CSV", "csv", in.name,
			"read", after.read-before.read,
			"merged", after.merged-before.merged,
			"skipped_existing", after.skipped-before.skipped,
			"skipped_malformed", after.malformed-before.malformed)
	}
	return nil
}

// mergeInput pairs an opened reader with a display name for logging and errors.
type mergeInput struct {
	name   string
	reader io.Reader
}

// openMergeInputs opens every path before the merge begins so a missing or
// unreadable file fails in seconds rather than hours into a large run.
// A path of "-" reads from stdin. The returned closer closes every real file,
// leaving stdin alone; it also runs if a later open fails.
func openMergeInputs(paths []string, stdin io.Reader) (inputs []mergeInput, closeAll func(), err error) {
	var files []*os.File
	closeAll = func() {
		for _, f := range files {
			_ = f.Close()
		}
	}
	for _, path := range paths {
		if path == "-" {
			inputs = append(inputs, mergeInput{name: "stdin", reader: stdin})
			continue
		}
		f, oerr := os.Open(path)
		if oerr != nil {
			closeAll()
			return nil, nil, oerr
		}
		files = append(files, f)
		inputs = append(inputs, mergeInput{name: path, reader: f})
	}
	return inputs, closeAll, nil
}

// mergeFile streams one CSV reader into the writer, inserting each password not
// already present and folding its tallies into the shared counters.
// Malformed rows are skipped with a warning rather than aborting.
func mergeFile(ctx, dbCtx context.Context, writer *database.BatchWriter, counters *mergeCounters, input io.Reader) error {
	reader := csv.NewReader(input)
	reader.FieldsPerRecord = -1 // check the field count ourselves for a clearer message
	reader.ReuseRecord = true

	rowNum := 0
	for {
		record, rerr := reader.Read()
		if errors.Is(rerr, io.EOF) {
			break
		}
		rowNum++
		if ctx.Err() != nil {
			break
		}
		if rerr != nil {
			slog.Warn("skipping malformed CSV row", "row", rowNum, "error", rerr)
			counters.recordMalformed()
			continue
		}

		password, count, ok := parseMergeRow(record)
		if !ok {
			slog.Warn("skipping malformed CSV row", "row", rowNum, "record", record)
			counters.recordMalformed()
			continue
		}

		changed, err := writer.Insert(dbCtx, password, count)
		if err != nil {
			return err
		}
		if changed > 0 {
			counters.recordMerged(password)
		} else {
			counters.recordSkipped(password)
		}
	}
	return nil
}

// parseMergeRow validates one CSV record and returns its password and count.
// It reports ok=false for a wrong field count, a password that is not valid
// UTF-8, or an unparseable, negative count.
func parseMergeRow(record []string) (password string, count int64, ok bool) {
	if len(record) != 2 {
		return "", 0, false
	}
	if !utf8.ValidString(record[0]) {
		return "", 0, false
	}
	count, err := strconv.ParseInt(record[1], 10, 64)
	if err != nil || count < 0 {
		return "", 0, false
	}
	return record[0], count, true
}
