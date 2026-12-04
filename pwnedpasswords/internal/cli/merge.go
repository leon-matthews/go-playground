package cli

import (
	"time"

	"github.com/spf13/cobra"

	"local.dev/pwnedpasswords/internal/export"
	"local.dev/pwnedpasswords/internal/logging"
	"local.dev/pwnedpasswords/internal/progress"
)

// newMergeCmd builds the "merge" sub-command.
func newMergeCmd(r *root) *cobra.Command {
	var progressInterval time.Duration
	cmd := &cobra.Command{
		Use:   "merge <file.csv>...",
		Short: "Merge CSVs of passwords and counts, skipping any already present",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			logs, err := logging.Setup(cmd.ErrOrStderr(), r.verbose)
			if err != nil {
				return err
			}
			defer logs.LogFile.Close()
			return export.Merge(cmd.Context(), logs, r.databasePath, args, cmd.InOrStdin(), progressInterval)
		},
	}
	cmd.Flags().DurationVarP(&progressInterval, "progress", "p", progress.DefaultInterval,
		"interval between progress reports")
	return cmd
}
