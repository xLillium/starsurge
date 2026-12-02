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
const geminiSystemSettings = "gemini_system_settings.json"

var validModelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)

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
		args = []string{
			"exec", "--skip-git-repo-check", "--ephemeral", "-s", "read-only",
			"--disable", "shell_tool", "--disable", "hooks", "--disable", "plugins", "--disable", "apps",
			"-c", `web_search="disabled"`,
			"-C", dir, "-o", filepath.Join(dir, codexMessage),
		}
	case "gemini":
		args = []string{"-p", "", "--output-format", "text", "--approval-mode", "default", "--extensions", "none"}
	}
	if p.model != "" {
		args = append(args, modelFlag, p.model)
	}
	if p.name == "codex" {
		args = append(args, "-")
	}
	return args
}

// sanitizedEnv strips StarSurge/GitHub/notifier and cross-provider secrets from
// the inherited environment while keeping OS and the active CLI's own auth vars.
func sanitizedEnv(provider string, base []string, extra ...string) []string {
	out := make([]string, 0, len(base)+len(extra))
	for _, kv := range base {
		key, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(key)
		if isBlockedEnv(provider, upper) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, extra...)
}

func isBlockedEnv(provider, upperKey string) bool {
	switch upperKey {
	case "GITHUB_TOKEN", "GH_TOKEN", "GH_ENTERPRISE_TOKEN", "TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID",
		"DISCORD_WEBHOOK_URL", "SLACK_WEBHOOK_URL", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY",
		"AWS_SESSION_TOKEN", "GOOGLE_APPLICATION_CREDENTIALS":
		return true
	}
	for _, prefix := range []string{"TELEGRAM_", "DISCORD_", "SLACK_", "AWS_"} {
		if strings.HasPrefix(upperKey, prefix) {
			return true
		}
	}
	if strings.Contains(upperKey, "WEBHOOK") || strings.Contains(upperKey, "BOT_TOKEN") || strings.Contains(upperKey, "_SECRET") {
		return true
	}
	// Prevent cross-provider API key exposure.
	if provider != "claude" && strings.HasPrefix(upperKey, "ANTHROPIC_") {
		return true
	}
	if provider != "codex" && upperKey == "OPENAI_API_KEY" {
		return true
	}
	if provider != "gemini" && (upperKey == "GEMINI_API_KEY" || upperKey == "GOOGLE_API_KEY") {
		return true
	}
	return false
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
	if p.model != "" && !validModelName.MatchString(p.model) {
		return "", fmt.Errorf("%s: invalid model name", p.name)
	}
	bin, err := ResolveBinary(p.name, p.path)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "starsurge-llm-*")
	if err != nil {
		return "", fmt.Errorf("%s: cannot create temporary directory", p.name)
	}
	if resolved, evalErr := filepath.EvalSymlinks(dir); evalErr == nil {
		dir = resolved
	}
	defer func() {
		// Best-effort cleanup so a transient AV/handle lock never discards a valid digest.
		_ = os.RemoveAll(dir) //nolint:errcheck // best-effort temp cleanup
	}()
	var extraEnv []string
	if p.name == "gemini" {
		sf, sfErr := os.CreateTemp("", "starsurge-"+geminiSystemSettings+"-*")
		if sfErr != nil {
			return "", fmt.Errorf("%s: cannot create sandbox settings", p.name)
		}
		settingsPath := sf.Name()
		defer func() { _ = os.Remove(settingsPath) }() //nolint:errcheck // best-effort temp cleanup
		_, writeErr := sf.WriteString(`{"tools":{"core":[]},"mcpServers":{}}`)
		closeErr := sf.Close()
		if writeErr != nil || closeErr != nil {
			return "", fmt.Errorf("%s: cannot write sandbox settings", p.name)
		}
		extraEnv = append(extraEnv, "GEMINI_CLI_SYSTEM_SETTINGS_PATH="+settingsPath)
	}
	runCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	// #nosec G204 -- executable explicitly selected by configuration, prompt only on stdin.
	cmd := exec.CommandContext(runCtx, bin, p.args(dir)...)
	cmd.Dir = dir
	cmd.Env = sanitizedEnv(p.name, os.Environ(), extraEnv...)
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
