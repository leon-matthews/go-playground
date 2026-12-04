package cli

import (
	"time"

	"github.com/spf13/cobra"

	"local.dev/pwnedpasswords/internal/buildfilter"
	"local.dev/pwnedpasswords/internal/database"
)

// newBuildFilterCmd builds the "buildfilter" sub-command.
func newBuildFilterCmd(r *root) *cobra.Command {
	var use4GB, use8GB, use16GB bool
	var filterPath string
	var progressInterval time.Duration
	cmd := &cobra.Command{
		Use:   "buildfilter",
		Short: "Build the membership filter from the pwnedcache hashes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var preset buildfilter.Preset
			switch {
			case use4GB:
				preset = buildfilter.Preset4GB
			case use8GB:
				preset = buildfilter.Preset8GB
			case use16GB:
				preset = buildfilter.Preset16GB
			}
			logs, err := setupLogging(cmd.ErrOrStderr(), r.verbose)
			if err != nil {
				return err
			}
			defer logs.close()

			cache, err := database.OpenCache(cmd.Context(), r.pwnedcachePath, 1)
			if err != nil {
				return err
			}
			defer cache.Close()

			return buildfilter.Run(cmd.Context(), cache, buildfilter.Options{
				CachePath:  r.pwnedcachePath,
				FilterPath: filterPath,
				Preset:     preset,
				Progress:   progressInterval,
				ConsoleLog: logs.console,
				FileLog:    logs.file,
			})
		},
	}
	cmd.Flags().BoolVar(&use4GB, "4GB", false, "4 GiB filter (false positives ~1 in 1,500)")
	cmd.Flags().BoolVar(&use8GB, "8GB", false, "8 GiB filter, suggested (false positives ~1 in 250,000)")
	cmd.Flags().BoolVar(&use16GB, "16GB", false, "16 GiB filter (false positives ~1 in 150 million)")
	cmd.MarkFlagsMutuallyExclusive("4GB", "8GB", "16GB")
	cmd.MarkFlagsOneRequired("4GB", "8GB", "16GB")
	cmd.Flags().StringVar(&filterPath, "filter", "pwnedpasswords.filter", "output filter file path")
	cmd.Flags().DurationVarP(&progressInterval, "progress", "p", 10*time.Second,
		"interval between progress reports")
	return cmd
}
