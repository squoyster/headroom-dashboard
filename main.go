// Command headroom-dashboard is a dense, colourful terminal dashboard for the
// Headroom proxy (https://github.com/squoyster/headroom-dashboard). It polls the proxy's control
// endpoints and renders live savings, cost, request, latency, compression,
// prefix-cache and health panels.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/squoyster/headroom-dashboard/internal/dash"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "headroom-dashboard: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("headroom-dashboard", flag.ContinueOnError)
	fs.Usage = func() {
		out := fs.Output()
		fmt.Fprintf(out, "headroom-dashboard — live TUI for the Headroom proxy\n\n")
		fmt.Fprintf(out, "Usage: %s [flags]\n\n", fs.Name())
		fs.PrintDefaults()
		fmt.Fprintf(out, "\nDefault endpoint is the local proxy at %s.\n", dash.DefaultEndpoint)
	}

	endpoint := fs.String("endpoint", dash.DefaultEndpoint, "Headroom proxy base URL")
	interval := fs.Duration("interval", dash.DefaultInterval, "Poll interval (e.g. 1s, 2s, 500ms)")
	timeout := fs.Duration("timeout", dash.DefaultTimeout, "Per-request HTTP timeout")
	version := fs.Bool("version", false, "Print version and exit")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if *version {
		fmt.Println("headroom-dashboard", appVersion)
		return nil
	}

	app := dash.New(*endpoint, *interval, *timeout)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return app.Run(ctx)
}

// appVersion is set at build time via -ldflags "-X main.appVersion=…".
var appVersion = "dev"
