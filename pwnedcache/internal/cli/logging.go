package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	charminglog "github.com/charmbracelet/log"
)

// Structured NDJSON run log, truncated on each update run
const logPath = "pwnedcache.log"

// logging holds the loggers built by setupLogging.
type logging struct {
	all     *slog.Logger // Both handlers; also installed as the slog default
	console *slog.Logger // Friendly, human-readable console output
	file    *slog.Logger // Structured NDJSON records
	logFile *os.File     // Backing file, closed by Close
}

// newConsoleHandler builds the colourised, human-readable handler writing to w.
// The -v flag raises its level to debug.
func newConsoleHandler(w io.Writer, verbose bool) slog.Handler {
	level := charminglog.InfoLevel
	if verbose {
		level = charminglog.DebugLevel
	}
	return charminglog.NewWithOptions(w, charminglog.Options{
		Level:           level,
		ReportTimestamp: true,
		TimeFormat:      time.Kitchen,
	})
}

// setupLogging installs a fan-out slog default that writes every log to both
// the given console handler and an NDJSON file handler on pwnedcache.log,
// truncated each time it is called.
// Progress reporting uses the returned loggers to send friendly text to the
// console and the matching structured record to the file. The -v flag raises
// the file's level to debug. Only long-running commands set up logging;
// interactive ones leave the log file alone.
func setupLogging(console slog.Handler, verbose bool) (logging, error) {
	fileLevel := slog.LevelInfo
	if verbose {
		fileLevel = slog.LevelDebug
	}

	logFile, err := os.Create(logPath)
	if err != nil {
		return logging{}, fmt.Errorf("creating %s: %w", logPath, err)
	}
	file := slog.NewJSONHandler(logFile, &slog.HandlerOptions{Level: fileLevel})

	// Incidental logs go to both; progress is routed explicitly by the reporter
	all := slog.New(fanout{console, file})
	slog.SetDefault(all)

	return logging{
		all:     all,
		console: slog.New(console),
		file:    slog.New(file),
		logFile: logFile,
	}, nil
}

// Close closes the run log file.
func (l logging) Close() error {
	return l.logFile.Close()
}

// fanout is an slog.Handler that dispatches each record to every child handler.
type fanout []slog.Handler

func (f fanout) Enabled(ctx context.Context, level slog.Level) bool {
	for _, h := range f {
		if h.Enabled(ctx, level) {
			return true
		}
	}
	return false
}

func (f fanout) Handle(ctx context.Context, r slog.Record) error {
	var errs []error
	for _, h := range f {
		if h.Enabled(ctx, r.Level) {
			// Clone so a handler that retains the record cannot disturb the others
			errs = append(errs, h.Handle(ctx, r.Clone()))
		}
	}
	return errors.Join(errs...)
}

func (f fanout) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := make(fanout, len(f))
	for i, h := range f {
		next[i] = h.WithAttrs(attrs)
	}
	return next
}

func (f fanout) WithGroup(name string) slog.Handler {
	next := make(fanout, len(f))
	for i, h := range f {
		next[i] = h.WithGroup(name)
	}
	return next
}
