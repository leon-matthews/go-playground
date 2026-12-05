package cli

import (
	"time"

	"github.com/spf13/cobra"

	"local.dev/pwnedpasswords/internal/database"
	"local.dev/pwnedpasswords/internal/export"
	"local.dev/pwnedpasswords/internal/progress"
)

// newExportCmd builds the "export" sub-command.
func newExportCmd(r *root) *cobra.Command {
	var top int
	var format string
	var progressInterval time.Duration
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write the most-breached passwords as a denylist",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			db, err := database.OpenReadOnly(cmd.Context(), r.databasePath, r.pwnedcachePath)
			if err != nil {
				return err
			}
			defer db.Close()

			return export.Run(cmd.Context(), cmd.OutOrStdout(), db, export.Options{
				Top:        top,
				Format:     format,
				Progress:   progressInterval,
				ConsoleLog: newConsoleLogger(cmd.ErrOrStderr(), r.verbose),
			})
		},
	}
	cmd.Flags().IntVarP(&top, "top", "n", 1000, "number of passwords to write (ignored by csv)")
	cmd.Flags().StringVarP(&format, "format", "f", "text", "output format: text, json, or csv (csv is a full dump for 'merge')")
	cmd.Flags().DurationVarP(&progressInterval, "progress", "p", progress.DefaultInterval,
		"interval between progress reports (csv only)")
	return cmd
}
