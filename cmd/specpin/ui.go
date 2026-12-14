package main

import (
	"context"
	"flag"
	"io"
	"os/signal"
	"syscall"

	"specpin.dev/specpin/internal/ui"
)

// cmdUI starts the local dashboard and blocks until Ctrl-C.
func cmdUI(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	port := fs.Int("port", 0, "port to listen on (default: pick a free one)")
	noOpen := fs.Bool("no-open", false, "don't open a browser automatically")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return usageError("ui takes no positional arguments")
	}
	st, err := open()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	return ui.Serve(ctx, st, ui.Options{Port: *port, NoOpen: *noOpen}, out)
}
