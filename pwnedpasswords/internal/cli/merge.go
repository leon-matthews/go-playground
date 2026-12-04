package cli

import (
	"errors"
	"log/slog"
	"time"

	"github.com/spf13/cobra"

	"local.dev/pwnedpasswords/internal/database"
	"local.dev/pwnedpasswords/internal/export"
	"local.dev/pwnedpasswords/internal/progress"
)

// newMergeCmd builds the "merge" sub-command.
func newMergeCmd(r *root) *cobra.Command {
	var progressInterval time.Duration
	cmd := &cobra.Command{
		Use:   "merge <file.csv>...",
		Short: "Merge CSVs of passwords and counts, skipping any already present",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			logs, err := setupLogging(cmd.ErrOrStderr(), r.verbose)
			if err != nil {
				return err
			}
			defer logs.close()

			db, err := database.Open(cmd.Context(), r.databasePath)
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, db.Close()) }()
			slog.Info("using database", "path", r.databasePath)

			return export.Merge(cmd.Context(), db, export.MergeOptions{
				Files:      args,
				Stdin:      cmd.InOrStdin(),
				Progress:   progressInterval,
				ConsoleLog: logs.console,
				FileLog:    logs.file,
			})
		},
	}
	cmd.Flags().DurationVarP(&progressInterval, "progress", "p", progress.DefaultInterval,
		"interval between progress reports")
	return cmd
}
