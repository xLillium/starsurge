package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/xLillium/starsurge/internal/cli"
)

// Build metadata injected at link time via -ldflags.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	os.Exit(run(os.Stdout, os.Stderr))
}

func run(stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	build := cli.BuildInfo{Version: version, Commit: commit, Date: date}
	if err := cli.Execute(ctx, build, stdout, stderr); err != nil {
		fmt.Fprintln(stderr, "starsurge:", err) //nolint:errcheck // Already returning failure if stderr is unavailable.
		return 1
	}
	return 0
}
