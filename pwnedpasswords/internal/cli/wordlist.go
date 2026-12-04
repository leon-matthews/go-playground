package cli

import (
	"time"

	"github.com/spf13/cobra"

	"local.dev/pwnedpasswords/internal/logging"
	"local.dev/pwnedpasswords/internal/wordlist"
)

// newWordlistCmd builds the "wordlist" sub-command.
func newWordlistCmd(r *root) *cobra.Command {
	var filterPath string
	var progressInterval time.Duration
	cmd := &cobra.Command{
		Use:   "wordlist <file>...",
		Short: "Read candidates from given word-list",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			logs, err := logging.Setup(cmd.ErrOrStderr(), r.verbose)
			if err != nil {
				return err
			}
			defer logs.LogFile.Close()
			return wordlist.Run(cmd.Context(), logs, wordlist.Options{
				DBPath:     r.databasePath,
				CachePath:  r.pwnedcachePath,
				FilterPath: filterPath,
				Progress:   progressInterval,
				Files:      args,
				Stdin:      cmd.InOrStdin(),
			})
		},
	}
	cmd.Flags().StringVar(&filterPath, "filter", "pwnedpasswords.filter",
		"membership filter used to skip database lookups")
	cmd.Flags().DurationVarP(&progressInterval, "progress", "p", 10*time.Second,
		"interval between progress reports")
	return cmd
}
