// Package cli implements the pwnedcache command line.
package cli

import (
	"context"
	"errors"
	"io"
	"log/slog"

	"github.com/alecthomas/kong"
)

// Exit codes: 1 for a failed command, 2 for a bad command line
const (
	exitFailure = 1
	exitUsage   = 2
)

// root is the whole command line: global flags, then one field per command.
type root struct {
	Database string `short:"d" default:"pwnedcache.db" help:"Path to the SQLite database."`
	Verbose  bool   `short:"v" help:"Debug-level logging."`

	Update updateCmd `cmd:"" help:"Download or refresh the local password hash database."`
	Check  checkCmd  `cmd:"" help:"Check one or more passwords against the local database."`
}

// exitCode carries the status Kong asks to exit with, eg. after --help.
type exitCode int

// Run parses args, builds what the chosen command needs, and runs it.
//
// Command output goes to stdout; usage, errors, and logs go to stderr.
// Returns the exit code for the process.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) (code int) {
	// Kong's exit unwinds to here, so --help returns rather than ending the process
	defer func() {
		if r := recover(); r != nil {
			exit, ok := r.(exitCode)
			if !ok {
				panic(r)
			}
			code = int(exit)
		}
	}()

	// Phase 1: parse only; --help prints and exits here
	var cli root
	parser := kong.Must(&cli,
		kong.Name("pwnedcache"),
		kong.Description("Maintain and query a local mirror of the Have I Been Pwned password database."),
		kong.Writers(stdout, stderr),
		kong.Exit(func(code int) { panic(exitCode(code)) }),
	)
	kctx, err := parser.Parse(args)
	if err != nil {
		if parseErr, ok := errors.AsType[*kong.ParseError](err); ok {
			_ = parseErr.Context.PrintUsage(false)
		}
		parser.Errorf("%s", err)
		return exitUsage
	}

	// Phase 2: dependencies, now that the command and flags are known
	console := newConsoleHandler(stderr, cli.Verbose)
	failures := slog.New(console)
	kctx.BindTo(ctx, (*context.Context)(nil))
	kctx.Bind(&cli)
	if kctx.Selected().Name == "update" {
		logs, err := setupLogging(console, cli.Verbose)
		if err != nil {
			failures.Error("logging setup", "error", err)
			return exitFailure
		}
		defer logs.Close()
		kctx.Bind(logs)
		failures = logs.all
	}

	// Phase 3: run; a failure is logged before the deferred close above
	if err := kctx.Run(); err != nil {
		failures.Error("command failed", "error", err)
		return exitFailure
	}
	return 0
}
