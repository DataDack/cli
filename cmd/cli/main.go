// Command cli is the DataDack Cloud command line (see internal/brand for the
// name it is built under).
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/DataDack/ddack-cli/internal/cli"
)

// version is set by the release build.
var version = "0.1.0-dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.New(version).Run(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}
