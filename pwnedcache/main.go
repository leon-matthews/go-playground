// Command pwnedcache maintains and queries a local mirror of the Have I Been Pwned password database.
package main

import (
	"context"
	"os"
	"os/signal"

	"local.dev/pwnedcache/internal/cli"
)

func main() {
	// Cancel the run cleanly on Ctrl-C; state is safe in the database
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
