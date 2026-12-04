// Package wordlist imports candidate passwords from word-list files, recording
// any that match the breach corpus.
package wordlist

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"local.dev/pwnedpasswords/internal/checker"
	"local.dev/pwnedpasswords/internal/progress"
)

// Options carries the resolved command-line settings.
type Options struct {
	Progress time.Duration
	Files    []string
	Stdin    io.Reader // Read in place of a file named "-"

	ConsoleLog *slog.Logger // Friendly progress lines
	FileLog    *slog.Logger // Matching structured progress records
}

// Run checks every password in the word lists, recording those found in the
// breach corpus along with their breach counts.
func Run(ctx context.Context, chk *checker.Checker, opts Options) error {
	prog := &progress.Progress{}
	rep := progress.StartReporter(opts.Progress, prog.ReportTo(opts.ConsoleLog, opts.FileLog, chk.Filter != nil))
	defer rep.StopAndReport()

	for _, file := range opts.Files {
		if ctx.Err() != nil {
			break
		}
		before := prog.Snapshot()
		if err := importFile(ctx, chk, prog, opts.Stdin, file); err != nil {
			return fmt.Errorf("importing %q: %w", file, err)
		}
		after := prog.Snapshot()
		slog.Info("imported word list", "file", file,
			"filter_queries", after.FilterQueries-before.FilterQueries,
			"hash_queries", after.HashQueries-before.HashQueries,
			"found", after.Found-before.Found,
			"changed", after.Changed-before.Changed)
	}
	return nil
}

// Cap each line at 1 KiB; a word list holds one short word per line, so anything larger is malformed.
const maxLineBytes = 1024

// Quote this many leading bytes of an over-long line to help identify the malformed input.
const snippetBytes = 64

// importFile streams one word list, running every non-empty line through the
// checker and folding its counts into the shared progress.
// Over-long lines are skipped with a warning rather than aborting the import.
func importFile(ctx context.Context, chk *checker.Checker, prog *progress.Progress, stdin io.Reader, path string) error {
	// A path of "-" reads the word list from stdin, which we must not close.
	file := stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		file = f
	}

	var t progress.Tally
	defer prog.Add(&t)

	// The buffer size doubles as the over-long threshold: a line that fills it
	// without a newline comes back with isPrefix set.
	reader := bufio.NewReaderSize(file, maxLineBytes)
	lineNum := 0
	sinceFlush := 0
	for {
		line, isPrefix, err := reader.ReadLine()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return err
		}
		lineNum++
		if ctx.Err() != nil {
			return nil
		}

		if isPrefix {
			// line holds only the first chunk; snapshot a snippet, then drain the
			// rest without buffering it. string() copies, so it survives drainLine.
			snippet := string(line[:min(len(line), snippetBytes)])
			if err := drainLine(reader); err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			slog.Warn("skipping over-long line",
				"line", lineNum, "limit", maxLineBytes, "starts_with", snippet)
			continue
		}

		if len(line) == 0 {
			continue
		}
		if err := chk.Check(ctx, &t, line); err != nil {
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		}
		if sinceFlush++; sinceFlush >= progress.FlushEvery {
			prog.Add(&t)
			sinceFlush = 0
		}
	}
	return nil
}

// drainLine consumes the remainder of an over-long line, up to and including its
// newline, without retaining any of it.
// Call only after ReadLine has reported isPrefix.
func drainLine(reader *bufio.Reader) error {
	for {
		_, isPrefix, err := reader.ReadLine()
		if err != nil {
			return err
		}
		if !isPrefix {
			return nil
		}
	}
}
