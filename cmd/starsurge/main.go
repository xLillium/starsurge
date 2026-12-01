package main

import (
	"fmt"
	"io"
	"os"
)

// Build metadata injected at link time via -ldflags.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && (args[0] == "version" || args[0] == "--version" || args[0] == "-v") {
		if _, err := fmt.Fprintf(stdout, "starsurge %s (commit %s, built %s)\n", version, commit, date); err != nil {
			return 1
		}
		return 0
	}
	if _, err := fmt.Fprintf(stderr, "starsurge %s: CLI commands are being initialized (try `starsurge version`)\n", version); err != nil {
		return 1
	}
	return 0
}
