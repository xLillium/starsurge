package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xLillium/starsurge/internal/config"
)

// Re-enter the actual test executable so empty argv elements, cwd, exit status,
// stdin, and the Codex output file are exercised identically on every OS.
func TestMain(m *testing.M) {
	if trace := os.Getenv("STARSURGE_TEST_LLM_TRACE"); trace != "" {
		os.Exit(helperProcess(trace))
	}
	os.Exit(m.Run())
}

type invocation struct {
	Args              []string
	Prompt, Dir       string
	Empty             bool
	HasGitHubToken    bool
	HasTelegramToken  bool
	GeminiSettingsSet bool
}

func helperProcess(trace string) int {
	args := os.Args[1:]
	if slices.Equal(args, []string{"hold-pipes"}) {
		// Hold the inherited descriptors until the fixture is removed. A hard
		// deadline also lets a regression fail without hanging the test suite.
		for until := time.Now().Add(12 * time.Second); time.Now().Before(until); {
			if _, err := os.Stat(trace); err != nil {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		return 0
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return 11
	}
	dir, err := os.Getwd()
	if err != nil {
		return 12
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 13
	}
	f, err := os.OpenFile(trace, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return 14
	}
	err = json.NewEncoder(f).Encode(invocation{
		Args:              args,
		Prompt:            string(data),
		Dir:               dir,
		Empty:             len(entries) == 0,
		HasGitHubToken:    os.Getenv("GITHUB_TOKEN") != "",
		HasTelegramToken:  os.Getenv("TELEGRAM_BOT_TOKEN") != "",
		GeminiSettingsSet: os.Getenv("GEMINI_CLI_SYSTEM_SETTINGS_PATH") != "",
	})
	if f.Close() != nil || err != nil {
		return 15
	}
	switch os.Getenv("STARSURGE_TEST_LLM_MODE") {
	case "inherited-pipes":
		child := exec.CommandContext(context.Background(), os.Args[0], "hold-pipes")
		child.Dir = os.TempDir()
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			return 18
		}
		if err := child.Process.Release(); err != nil {
			return 20
		}
		return 0
	case "sleep":
		time.Sleep(time.Minute)
	case "fail", "chain":
		if slices.Contains(args, "--tools") || os.Getenv("STARSURGE_TEST_LLM_MODE") == "fail" {
			fmt.Fprint(os.Stderr, strings.Repeat("x", maxCLIOutput+50)+"\x00 unauthorized test-private-value")
			return 41
		}
	case "empty":
		fmt.Fprint(os.Stdout, " ")
		return 0
	case "fenced-empty":
		fmt.Fprint(os.Stdout, "```md\n\n```")
		return 0
	case "long":
		fmt.Fprint(os.Stdout, strings.Repeat("x", maxCLIOutput+1))
		return 0
	}
	const result = "```markdown\n# Digest\n```"
	if pos := slices.Index(args, "-o"); pos >= 0 {
		switch os.Getenv("STARSURGE_TEST_LLM_MODE") {
		case "missing":
			return 0
		case "large-file":
			if os.WriteFile(args[pos+1], []byte(strings.Repeat("!", maxCLIOutput+1)), 0600) != nil {
				return 16
			}
		default:
			if os.WriteFile(args[pos+1], []byte(result), 0600) != nil {
				return 17
			}
		}
		fmt.Fprint(os.Stdout, "CLI progress")
	} else {
		fmt.Fprint(os.Stdout, result)
	}
	return 0
}

func fixture(t *testing.T) (config.LLMConfig, string) {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	trace := filepath.Join(t.TempDir(), "trace.jsonl")
	t.Setenv("STARSURGE_TEST_LLM_TRACE", trace)
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	return config.LLMConfig{Providers: []string{"claude", "codex", "gemini"}, ClaudePath: bin, CodexPath: bin, GeminiPath: bin, ClaudeModel: "opus", CodexModel: "gpt", GeminiModel: "flash"}, trace
}

func TestHelperProcess(t *testing.T) {
	cfg, trace := fixture(t)
	t.Setenv("GITHUB_TOKEN", "ghp_should_not_leak")
	t.Setenv("TELEGRAM_BOT_TOKEN", "123:should_not_leak")
	providers, err := NewProviders(cfg)
	if err != nil {
		t.Fatal(err)
	}
	prompt := "read this\n--model bogus <data>🏔</data>"
	for i, p := range providers {
		result, name, genErr := Generate(t.Context(), prompt, []Provider{p})
		if genErr != nil || result != "# Digest" || name != cfg.Providers[i] {
			t.Fatalf("provider %s: %q, %q, %v", p.Name(), result, name, genErr)
		}
	}
	f, err := os.Open(trace)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	for _, p := range providers {
		var call invocation
		if e := dec.Decode(&call); e != nil {
			t.Fatal(e)
		}
		if !call.Empty || call.Prompt != prompt || !strings.HasPrefix(filepath.Base(call.Dir), "starsurge-llm-") || call.HasGitHubToken || call.HasTelegramToken {
			t.Fatalf("%+v", call)
		}
		if _, e := os.Stat(call.Dir); !errors.Is(e, os.ErrNotExist) {
			t.Fatalf("temp directory cleanup: %v", e)
		}
		var want []string
		switch p.Name() {
		case "claude":
			want = []string{"-p", "--tools", "", "--setting-sources", "", "--strict-mcp-config", "--no-session-persistence", "--output-format", "text", "--model", "opus"}
		case "codex":
			want = []string{
				"exec", "--skip-git-repo-check", "--ephemeral", "-s", "read-only",
				"--disable", "shell_tool", "--disable", "hooks", "--disable", "plugins", "--disable", "apps",
				"-c", `web_search="disabled"`,
				"-C", call.Dir, "-o", filepath.Join(call.Dir, "codex_last_message.txt"), "-m", "gpt", "-",
			}
		case "gemini":
			want = []string{"-p", "", "--output-format", "text", "--approval-mode", "default", "--extensions", "none", "-m", "flash"}
			if !call.GeminiSettingsSet {
				t.Fatalf("gemini missing GEMINI_CLI_SYSTEM_SETTINGS_PATH")
			}
		}
		if !slices.Equal(call.Args, want) {
			t.Fatalf("%s argv: %#v; want %#v", p.Name(), call.Args, want)
		}
	}
}

func TestChainAndLimits(t *testing.T) {
	cfg, _ := fixture(t)
	ps, err := NewProviders(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("STARSURGE_TEST_LLM_MODE", "chain")
	result, name, err := Generate(t.Context(), "input", ps)
	if err != nil || result != "# Digest" || name != "codex" {
		t.Fatal(result, name, err)
	}
	for _, tc := range []struct {
		mode string
		idx  int
		msg  string
	}{
		{"fail", 0, "exit 41"}, {"empty", 0, "empty output"}, {"fenced-empty", 0, "empty digest"}, {"long", 2, "exceeds limit"}, {"missing", 1, "missing"}, {"large-file", 1, "exceeds limit"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("STARSURGE_TEST_LLM_MODE", tc.mode)
			_, _, e := Generate(t.Context(), "x", ps[tc.idx:tc.idx+1])
			if e == nil || !strings.Contains(e.Error(), tc.msg) {
				t.Fatal(e)
			}
			if tc.mode == "fail" && (!strings.Contains(e.Error(), "unauthorized") || strings.ContainsAny(e.Error(), "\x00\x1b") || strings.Contains(e.Error(), "test-private-value") || len(e.Error()) > 600) {
				t.Fatalf("unsafe or incomplete diagnostic")
			}
		})
	}
	t.Setenv("STARSURGE_TEST_LLM_MODE", "fail")
	_, _, err = Generate(t.Context(), "x", ps)
	for _, p := range ps {
		if err == nil || !strings.Contains(err.Error(), p.Name()) {
			t.Fatal(err)
		}
	}
}

func TestCancellation(t *testing.T) {
	cfg, trace := fixture(t)
	cfg.TimeoutSeconds = 1
	ps, err := NewProviders(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("STARSURGE_TEST_LLM_MODE", "sleep")
	start := time.Now()
	_, _, err = Generate(t.Context(), "x", ps[:1])
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
		t.Fatal("timeout", err, time.Since(start))
	}
	data, e := os.ReadFile(trace)
	var call invocation
	if e != nil || json.Unmarshal(data, &call) != nil {
		t.Fatal("helper did not start", e)
	}
	if _, e = os.Stat(call.Dir); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("timeout cleanup", e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err = Generate(ctx, "", ps)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestInheritedPipes(t *testing.T) {
	cfg, _ := fixture(t)
	t.Setenv("STARSURGE_TEST_LLM_MODE", "inherited-pipes")
	ps, err := NewProviders(cfg)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, _, genErr := Generate(t.Context(), "prompt", ps[:1])
	elapsed := time.Since(start)
	if genErr == nil || !strings.Contains(genErr.Error(), "exit 0") || elapsed < 2*time.Second || elapsed >= 9*time.Second {
		t.Fatalf("inherited pipe wait took %v: %v", elapsed, genErr)
	}
}

func TestConfiguration(t *testing.T) {
	if _, err := NewProviders(config.LLMConfig{Providers: []string{"no-such-provider"}}); err == nil {
		t.Fatal("accepted unknown provider")
	}
	if _, _, err := Generate(t.Context(), "", nil); err == nil {
		t.Fatal("expected no providers")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0700); err != nil {
		t.Fatal(err)
	}
	name := "starsurge-test-provider"
	file := filepath.Join(binDir, name)
	if runtime.GOOS == "windows" {
		file += ".exe"
	}
	if err := os.WriteFile(file, nil, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", name, file} {
		got, err := ResolveBinary(name, path)
		if err != nil || got != file {
			t.Fatal(got, err)
		}
	}
	missing := filepath.Join(home, "unknown")
	if _, err := ResolveBinary(name, missing); err == nil {
		t.Fatal("ignored explicit path")
	}
	if _, err := (cliProvider{name: name, path: missing}).Generate(t.Context(), "x"); err == nil {
		t.Fatal("missing binary")
	}
	if _, err := (cliProvider{name: "claude", path: file, model: "--evil"}).Generate(t.Context(), "x"); err == nil {
		t.Fatal("accepted flag-like model")
	}
	t.Setenv("PATH", binDir)
	if got, err := ResolveBinary(name, ""); err != nil || got != file {
		t.Fatal(got, err)
	}
	env := sanitizedEnv("claude", []string{"PATH=/bin", "OPENAI_API_KEY=sk", "GEMINI_API_KEY=gk", "ANTHROPIC_API_KEY=ak", "DISCORD_WEBHOOK_URL=u", "CUSTOM_SECRET=s"})
	if slices.Contains(env, "OPENAI_API_KEY=sk") || slices.Contains(env, "GEMINI_API_KEY=gk") || slices.Contains(env, "DISCORD_WEBHOOK_URL=u") || slices.Contains(env, "CUSTOM_SECRET=s") || !slices.Contains(env, "ANTHROPIC_API_KEY=ak") {
		t.Fatalf("unexpected sanitized env: %v", env)
	}
}

func TestStripFence(t *testing.T) {
	for in, want := range map[string]string{
		"plain\ntext": "plain\ntext", "  hi ": "hi", "~~~md\r\nhi\r\n~~~": "hi",
		"```\n```": "", "```md\nunclosed": "```md\nunclosed", "~a\nx": "~a\nx",
		"```bad info\nx\n```": "```bad info\nx\n```", "~~~\nx\n~~": "~~~\nx\n~~",
	} {
		if got := StripFence(in); got != want {
			t.Errorf("%q => %q; want %q", in, got, want)
		}
	}
}
