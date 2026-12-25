// Command name14-adapter-dori-dock connects dori-dock to the daemon through the chat@1 contract.
//
// The daemon runs it and talks to it over stdin and stdout; diagnostics go to stderr.
// DORI_DOCK_BIN selects the dori-dock command, and dori-dock itself reads DORI_DOCK_HOME.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/sleepycroc/name14/adapters/dori-dock/internal/adapter"
	"github.com/sleepycroc/name14/adapters/dori-dock/internal/dock"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("adapter stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	// SIGPIPE means the daemon is gone; handling it lets the watches be stopped instead of orphaned.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGPIPE)
	defer stop()
	binary, err := dock.FindBinary()
	if err != nil {
		return err
	}
	return adapter.Run(ctx, os.Stdin, os.Stdout, dock.NewClient(binary), adapter.DefaultTiming, log)
}
