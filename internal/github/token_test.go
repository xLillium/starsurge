package github

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestTokenPriority(t *testing.T) {
	for _, tc := range []struct{ first, second, want, source string }{
		{" first ", "second", "first", "GITHUB_TOKEN"},
		{" \t", "second\n", "second", "GH_TOKEN"},
		{"", "", "third", "gh auth token"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			env := map[string]string{"GITHUB_TOKEN": tc.first, "GH_TOKEN": tc.second}
			token, source := resolveToken(t.Context(), func(k string) string { return env[k] }, func(ctx context.Context) ([]byte, error) {
				d, ok := ctx.Deadline()
				if tc.source != "gh auth token" || !ok || time.Until(d) <= 0 || time.Until(d) > 15*time.Second {
					t.Error("unexpected CLI invocation or deadline")
				}
				return []byte("third\n"), nil
			})
			if token != tc.want || source != tc.source {
				t.Error("incorrect token or source")
			}
		})
	}
}

func TestUnavailableToken(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	for _, tc := range []struct {
		output string
		err    error
	}{{" \n", nil}, {fakeToken, errors.New("CLI failure")}} {
		token, source := resolveToken(ctx, func(string) string { return "" }, func(child context.Context) ([]byte, error) {
			parentDeadline, _ := ctx.Deadline()
			deadline, _ := child.Deadline()
			if !parentDeadline.Equal(deadline) {
				t.Error("lost shorter caller deadline")
			}
			return []byte(tc.output), tc.err
		})
		if token != "" || source != "" {
			t.Error("unexpected credential from unsuccessful lookup")
		}
	}
}

func TestResolveTokenOffline(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	t.Setenv("PATH", t.TempDir())
	if token, source := ResolveToken(t.Context()); token != "" || source != "" {
		t.Error("expected empty result without gh")
	}
	wantArgs := []string{"auth", "token", "--hostname", "github.com"}
	if len(ghTokenArgs) != len(wantArgs) {
		t.Fatalf("ghTokenArgs = %v, want %v", ghTokenArgs, wantArgs)
	}
	for i := range wantArgs {
		if ghTokenArgs[i] != wantArgs[i] {
			t.Fatalf("ghTokenArgs[%d] = %q, want %q", i, ghTokenArgs[i], wantArgs[i])
		}
	}
}
