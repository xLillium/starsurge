package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	original := os.Args
	t.Cleanup(func() { os.Args = original })
	for _, arg := range []string{"version", "--version", "-v"} {
		os.Args = []string{"starsurge", arg}
		var stdout, stderr bytes.Buffer
		want := fmt.Sprintf("starsurge %s (commit %s, built %s)\n", version, commit, date)
		if code := run(&stdout, &stderr); code != 0 || stdout.String() != want || stderr.Len() != 0 {
			t.Fatalf("%s: exit %d, stdout %q, stderr %q", arg, code, stdout.String(), stderr.String())
		}
	}
	os.Args = []string{"starsurge", "unknown-command"}
	var stdout, stderr bytes.Buffer
	if code := run(&stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "unknown command") || stdout.Len() != 0 {
		t.Fatalf("unknown command: exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}
