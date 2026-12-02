package github

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"
)

var ghTokenArgs = []string{"auth", "token", "--hostname", "github.com"}

// ResolveToken returns the first available token and its source ("GITHUB_TOKEN",
// "GH_TOKEN", or "gh auth token"). Both strings are empty when discovery fails.
func ResolveToken(ctx context.Context) (token, source string) {
	return resolveToken(ctx, os.Getenv, func(ctx context.Context) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "gh", ghTokenArgs...) // #nosec G204 -- constant argv
		cmd.WaitDelay = 2 * time.Second
		return cmd.Output()
	})
}

func resolveToken(ctx context.Context, getenv func(string) string, ghToken func(context.Context) ([]byte, error)) (string, string) {
	for _, name := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if token := strings.TrimSpace(getenv(name)); token != "" {
			return token, name
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if out, err := ghToken(ctx); err == nil && ctx.Err() == nil {
		if token := strings.TrimSpace(string(out)); token != "" {
			return token, "gh auth token"
		}
	}
	return "", ""
}
