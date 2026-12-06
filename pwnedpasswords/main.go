// Command pwnedpasswords builds breach-frequency password denylists from word lists.
package main

import (
	"context"
	"os"
	"os/signal"

	"local.dev/pwnedpasswords/internal/cli"
)

func main() {
	// Cancel the run cleanly on Ctrl-C; state is safe in the database
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := cli.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
