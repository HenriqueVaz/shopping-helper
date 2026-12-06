// Command shopping is shopping-helper's single binary: the JSON API and web UI, and the scraper
// with its scheduler. Run it without arguments for usage; see package cli for the commands.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	_ "time/tzdata" // the scheduler needs Europe/Lisbon, even in images without tzdata

	"github.com/HenriqueVaz/shopping-helper/backend/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Run(ctx, os.Args[1:], cli.OSEnv())
	stop()
	os.Exit(code)
}
