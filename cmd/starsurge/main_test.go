package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"version"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d (stderr=%q)", code, stderr.String())
	}
	got := stdout.String()
	if !strings.Contains(got, "starsurge") || !strings.Contains(got, version) {
		t.Fatalf("unexpected version output: %q", got)
	}
}

func TestRunDefault(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run(nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d", code)
	}
	if !strings.Contains(stderr.String(), "starsurge") {
		t.Fatalf("unexpected default output: %q", stderr.String())
	}
}
