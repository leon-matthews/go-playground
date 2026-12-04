package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	charmlog "github.com/charmbracelet/log"
)

// Structured NDJSON run log, truncated on each run.
const logPath = "pwnedpasswords.log"

// logging holds the loggers built by setupLogging.
type logging struct {
	console *slog.Logger // Friendly, human-readable console output
	file    *slog.Logger // Structured NDJSON records
	logFile *os.File     // Backing file, closed by close
}

// close closes the run log.
func (l logging) close() error {
	return l.logFile.Close()
}

// newConsoleHandler builds the colourised charm handler on w, at debug level
// when verbose.
func newConsoleHandler(w io.Writer, verbose bool) *charmlog.Logger {
	level := charmlog.InfoLevel
	if verbose {
		level = charmlog.DebugLevel
	}
	return charmlog.NewWithOptions(w, charmlog.Options{
		Level:           level,
		ReportTimestamp: true,
		TimeFormat:      time.Kitchen,
	})
}

// newConsoleLogger returns a console-only logger on w.
//
// Read-only commands such as export report progress through it, so they never
// open or truncate the run log the way a write command does.
func newConsoleLogger(w io.Writer, verbose bool) *slog.Logger {
	return slog.New(newConsoleHandler(w, verbose))
}

// setupLogging installs a fan-out slog default that writes every log to both a
// colourised console handler on console and an NDJSON file handler on
// pwnedpasswords.log, truncated each run.
//
// Progress reporting uses the returned loggers to send friendly text to the
// console and the matching structured record to the file. The -v flag raises
// the level to debug.
func setupLogging(console io.Writer, verbose bool) (logging, error) {
	fileLevel := slog.LevelInfo
	if verbose {
		fileLevel = slog.LevelDebug
	}

	logFile, err := os.Create(logPath)
	if err != nil {
		return logging{}, fmt.Errorf("creating %s: %w", logPath, err)
	}

	consoleHandler := newConsoleHandler(console, verbose)
	file := slog.NewJSONHandler(logFile, &slog.HandlerOptions{Level: fileLevel})

	// Incidental logs go to both; progress is routed explicitly by the reporter
	slog.SetDefault(slog.New(fanout{consoleHandler, file}))

	return logging{
		console: slog.New(consoleHandler),
		file:    slog.New(file),
		logFile: logFile,
	}, nil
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
