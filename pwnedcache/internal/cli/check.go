package cli

import (
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"

	"github.com/alecthomas/kong"

	"local.dev/pwnedcache/internal/database"
)

// checkCmd holds the arguments of the "check" command.
type checkCmd struct {
	Passwords []string `arg:"" help:"Passwords to check."`
}

// Run prints how many times each password appears in the local database.
func (c *checkCmd) Run(ctx context.Context, kctx *kong.Context, global *root) error {
	return runCheck(ctx, kctx.Stdout, global.Database, c.Passwords)
}

// runCheck prints a table reporting how many times each password appears in
// the local database.
func runCheck(ctx context.Context, out io.Writer, databasePath string, passwords []string) error {
	db, err := database.OpenReadOnly(ctx, databasePath)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return fmt.Errorf("%w - run 'pwnedcache update' first", err)
		}
		return err
	}
	defer db.Close(ctx)

	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "PASSWORD\tBREACHES")
	for _, password := range passwords {
		count, err := breaches(ctx, db, password)
		if err != nil {
			return fmt.Errorf("checking %q: %w", password, err)
		}
		fmt.Fprintf(tw, "%s\t%s\n", password, count)
	}
	return tw.Flush()
}

// breaches returns the breach count for password, or "not downloaded" if its hash list is missing.
func breaches(ctx context.Context, db *database.DB, password string) (string, error) {
	hash := sha1.Sum([]byte(password))
	count, downloaded, err := db.Breaches(ctx, hash[:])
	if err != nil {
		return "", err
	}
	if !downloaded {
		return "not downloaded", nil
	}
	return strconv.FormatInt(count, 10), nil
}
