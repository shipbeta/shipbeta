// Command shipbeta uploads builds and creates install links from a terminal or
// a build server.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/shipbeta/shipbeta/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Run(ctx, cli.System(), os.Args[1:])
	stop()
	os.Exit(code)
}
