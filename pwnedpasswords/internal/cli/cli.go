// Package cli implements the pwnedpasswords command line.
package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime/pprof"

	"github.com/spf13/cobra"
)

// Exit codes returned by Run.
//
// Unlike pwnedcache, usage errors share exitFailure rather than getting a code of
// their own. Kong reports every usage error from one parse step, but Cobra raises
// them from flag parsing, argument checks, flag groups, and command lookup alike,
// so telling them apart would take more code than the distinction is worth.
const (
	exitSuccess = 0
	exitFailure = 1
)

const profilePath = "cpu.pprof"

// root holds the persistent flags shared by every command.
type root struct {
	databasePath   string
	pwnedcachePath string
	profile        bool
	verbose        bool

	// stopProfile stops the run's CPU profile, if one was started; nil otherwise
	stopProfile func()
}

// Run executes the command line in args, returning the process exit code.
//
// Commands read from stdin and write their output to stdout, while logs,
// progress, and errors go to stderr.
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var r root
	cmd := newRootCmd(&r)
	// Cobra falls back to os.Args when given nil, so always pass a slice
	if args == nil {
		args = []string{}
	}
	cmd.SetArgs(args)
	cmd.SetIn(stdin)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)

	err := cmd.ExecuteContext(ctx)
	// Stopped here, not in a PersistentPostRunE, so the profile still flushes
	// if RunE returns an error, which skips persistent post-run hooks.
	if r.stopProfile != nil {
		r.stopProfile()
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return exitFailure
	}
	return exitSuccess
}

// newRootCmd builds the pwnedpasswords command tree, binding its flags into r.
func newRootCmd(r *root) *cobra.Command {
	cmd := &cobra.Command{
		Use:               "pwnedpasswords",
		Short:             "Build breach-frequency password denylists from word lists",
		SilenceUsage:      true,
		SilenceErrors:     true,
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if !r.profile {
				return nil
			}
			stop, err := startProfile(cmd.ErrOrStderr(), profilePath)
			if err != nil {
				return fmt.Errorf("creating profile: %w", err)
			}
			r.stopProfile = stop
			return nil
		},
	}

	cmd.PersistentFlags().StringVarP(&r.databasePath, "database", "d", "pwnedpasswords.db", "path to the output SQLite database")
	cmd.PersistentFlags().StringVarP(&r.pwnedcachePath, "pwnedcache", "c", "pwnedcache.db", "path to the read-only pwnedcache database")
	cmd.PersistentFlags().BoolVar(&r.profile, "profile", false, "write a CPU profile of the run to "+profilePath)
	cmd.PersistentFlags().BoolVarP(&r.verbose, "verbose", "v", false, "debug-level logging")

	// Replace 'help` built-in command with an unnamed stub to remove it from the command list
	cmd.SetHelpCommand(&cobra.Command{Hidden: true})

	cmd.AddCommand(newWordlistCmd(r))
	cmd.AddCommand(newBruteforceCmd(r))
	cmd.AddCommand(newBuildFilterCmd(r))
	cmd.AddCommand(newExportCmd(r))
	cmd.AddCommand(newMergeCmd(r))
	return cmd
}

// startProfile begins writing a CPU profile to the given path.
//
// Returns the stop function that ends profiling, closes the file, and reports
// on stderr where the profile went.
func startProfile(stderr io.Writer, path string) (func(), error) {
	// A plain create suffices, as a spoiled profile is simply overwritten next run
	file, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	if err := pprof.StartCPUProfile(file); err != nil {
		file.Close()
		return nil, err
	}
	return func() {
		pprof.StopCPUProfile()
		file.Close()
		fmt.Fprintf(stderr, "CPU profile written to %s\n", path)
	}, nil
}
