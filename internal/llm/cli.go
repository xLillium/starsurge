package llm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const maxCLIOutput = 512 << 10
const codexMessage = "codex_last_message.txt"

type cliProvider struct {
	name, path, model string
	timeout           time.Duration
}

func (p cliProvider) Name() string { return p.name }

func (p cliProvider) args(dir string) []string {
	var args []string
	modelFlag := "-m"
	switch p.name {
	case "claude":
		args = []string{"-p", "--tools", "", "--setting-sources", "", "--strict-mcp-config", "--no-session-persistence", "--output-format", "text"}
		modelFlag = "--model"
	case "codex":
		args = []string{"exec", "--skip-git-repo-check", "--ephemeral", "-s", "read-only", "-C", dir, "-o", filepath.Join(dir, codexMessage)}
	case "gemini":
		args = []string{"-p", "", "--output-format", "text", "--approval-mode", "plan"}
	}
	if p.model != "" {
		args = append(args, modelFlag, p.model)
	}
	if p.name == "codex" {
		args = append(args, "-")
	}
	return args
}

// capture retains the first limit bytes for successful results and a separate
// rolling tail for diagnostics. Always consume the full write to drain the pipe.
type capture struct {
	data     bytes.Buffer
	tail     []byte
	limit    int
	exceeded bool
}

func (c *capture) Write(p []byte) (int, error) {
	n := min(len(p), c.limit-c.data.Len())
	c.data.Write(p[:n])
	c.exceeded = c.exceeded || n < len(p)
	const tailBytes = 500 * 4
	keep := min(len(c.tail), max(0, tailBytes-len(p)))
	copy(c.tail, c.tail[len(c.tail)-keep:])
	c.tail = append(c.tail[:keep], p[max(0, len(p)-tailBytes):]...)
	return len(p), nil
}

var diagnosticToken = regexp.MustCompile(`\S+`)
var diagnosticWords = regexp.MustCompile(`(?i)^(an?|the|is|was|could|can|not|found|error|failed|failure|fatal|invalid|missing|empty|authentication|authorization|unauthorized|forbidden|credentials?|api|key|token|access|denied|permission|rate|limit|exceeded|request|bad|model|unsupported|unknown|server|internal|unavailable|connection|network|timeout|timed|out|quota|usage|retry|please|again|later|too|many|requests|cli|process|exited|with|status|code|unexpected|argument|option|file|no|such|or|directory|stdout|stderr)[.,:!]?$`)

// A CLI can echo prompts, credentials, or raw HTTP headers on either stream.
// Keep common diagnostic words and suppress arbitrary values, including keys
// without recognizable prefixes. Sanitize before cutting the diagnostic tail.
func diagnostic(c capture) string {
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, string(c.tail))
	s = diagnosticToken.ReplaceAllStringFunc(s, func(word string) string {
		if diagnosticWords.MatchString(word) {
			return word
		}
		return "[redacted]"
	})
	runes := []rune(strings.Join(strings.Fields(s), " "))
	return string(runes[max(0, len(runes)-500):])
}

func (p cliProvider) Generate(ctx context.Context, prompt string) (out string, err error) {
	bin, err := ResolveBinary(p.name, p.path)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "starsurge-llm-*")
	if err != nil {
		return "", fmt.Errorf("%s: cannot create temporary directory", p.name)
	}
	defer func() {
		if e := os.RemoveAll(dir); e != nil && err == nil {
			out = ""
			err = fmt.Errorf("%s: cannot remove temporary directory", p.name)
		}
	}()
	runCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	// #nosec G204 -- executable explicitly selected by configuration, prompt only on stdin.
	cmd := exec.CommandContext(runCtx, bin, p.args(dir)...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(prompt)
	cmd.WaitDelay = 2 * time.Second
	applyProcAttr(cmd)
	stdout := capture{limit: maxCLIOutput}
	stderr := capture{}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	code := -1
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	if runCtx.Err() != nil {
		return "", fmt.Errorf("%s (exit %d): %w", p.name, code, runCtx.Err())
	}
	if runErr == nil {
		if p.name == "codex" {
			out, err = readMessage(dir)
			if err != nil {
				return "", fmt.Errorf("%s (exit %d): %w", p.name, code, err)
			}
		} else {
			if stdout.exceeded {
				return "", fmt.Errorf("%s (exit %d): output exceeds limit", p.name, code)
			}
			out = stdout.data.String()
		}
		if strings.TrimSpace(out) != "" {
			return out, nil
		}
	}
	tail := diagnostic(stderr)
	if tail == "" {
		tail = diagnostic(stdout)
	}
	reason := "command failed"
	switch {
	case errors.Is(runErr, exec.ErrWaitDelay):
		reason = "output pipes remained open after exit"
	case runErr == nil:
		reason = "empty output"
	}
	if tail != "" {
		reason += ": " + tail
	}
	return "", fmt.Errorf("%s (exit %d): %s", p.name, code, reason)
}

func readMessage(dir string) (string, error) {
	info, err := os.Lstat(filepath.Join(dir, codexMessage))
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("missing or invalid final message file")
	}
	f, err := os.OpenInRoot(dir, codexMessage)
	if err != nil {
		return "", errors.New("cannot open final message file")
	}
	defer f.Close() //nolint:errcheck // read-only descriptor
	data, err := io.ReadAll(io.LimitReader(f, maxCLIOutput+1))
	if err != nil {
		return "", errors.New("cannot read final message file")
	}
	if len(data) > maxCLIOutput {
		return "", errors.New("final message exceeds limit")
	}
	return string(data), nil
}
