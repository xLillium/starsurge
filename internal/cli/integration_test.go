package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xLillium/starsurge/internal/config"
	"github.com/xLillium/starsurge/internal/github"
	"github.com/xLillium/starsurge/internal/notify"
)

type fixture struct {
	deps      Deps
	dir, path string
}

func setup(t *testing.T, server *httptest.Server) *fixture {
	t.Helper()
	t.Chdir(t.TempDir())
	dir := t.TempDir()
	return &fixture{dir: dir, path: filepath.Join(dir, "config.toml"), deps: Deps{
		Build:        BuildInfo{"v1.2.3", "abc", "today"},
		Now:          func() time.Time { return time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC) },
		ResolveToken: func(context.Context) (string, string) { return "", "" },
		NewGitHub: func(token, agent string) *github.Client {
			return github.NewClient(token, github.WithUserAgent(agent), github.WithBaseURL(server.URL),
				github.WithTrendingURL(server.URL+"/trending"), github.WithHTTPClient(server.Client()))
		},
		DiscoverChats: func(ctx context.Context, token string) ([]notify.Chat, error) {
			return notify.DiscoverChats(ctx, token, server.URL, server.Client())
		},
	}}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (f *fixture) exec(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	var out, diag bytes.Buffer
	d := f.deps
	d.Stdout, d.Stderr = &out, &diag
	cmd := NewRootCommand(d)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(t.Context())
	return out.String(), diag.String(), err
}

func (f *fixture) success(t *testing.T, args ...string) (string, string) {
	t.Helper()
	out, diag, err := f.exec(t, args...)
	if err != nil {
		t.Fatalf("%s failed: %v", args[0], err)
	}
	return out, diag
}

func has(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("missing expected output %q", part)
		}
	}
}

func TestInitAndVersion(t *testing.T) {
	f := setup(t, nil)
	version, diag := f.success(t, "version")
	if version != "starsurge v1.2.3 (commit abc, built today)\n" || diag != "" {
		t.Fatal("unexpected build metadata or stderr output")
	}
	t.Setenv("XDG_CONFIG_HOME", f.dir)
	path, err := config.DefaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	out, _ := f.success(t, "init", "--preset", "rust")
	has(t, out, path, "doctor", "--dry-run")
	rust, _ := config.PresetTOML("rust")
	if read(t, path) != string(rust) {
		t.Fatal("rust preset differs")
	}
	if _, _, err := f.exec(t, "init"); err == nil || !strings.Contains(err.Error(), "--force") || read(t, path) != string(rust) {
		t.Fatal("existing preset was not protected")
	}
	f.success(t, "init", "--force")
	defaultPreset, _ := config.PresetTOML("ai-agents")
	if read(t, path) != string(defaultPreset) {
		t.Fatal("default preset differs")
	}
	if _, _, err := f.exec(t, "--config", f.path, "init", "--preset", "unknown"); err == nil || !strings.Contains(err.Error(), "unknown preset") {
		t.Fatal("expected unknown preset error")
	}
	f.success(t, "init", "--config", f.path)
}

func TestDailyDelivery(t *testing.T) {
	var sends, generations atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/project/tool/releases", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "starsurge/v1.2.3" {
			t.Error("unexpected GitHub user agent")
		}
		io.WriteString(w, `[{"tag_name":"v3","name":"Tool v3","published_at":"2026-12-02T09:00:00Z"}]`)
	})
	mux.HandleFunc("POST /chat/completions", func(w http.ResponseWriter, r *http.Request) {
		generations.Add(1)
		if r.Header.Get("Authorization") != "Bearer test-api-credential" {
			t.Error("expected configured OpenAI credential")
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"# Fixture release digest"}}]}`)
	})
	mux.HandleFunc("POST /delivery", func(w http.ResponseWriter, r *http.Request) {
		var payload struct{ Content string }
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || !strings.Contains(payload.Content, "# Fixture release digest") {
			t.Error("unexpected delivery body")
		}
		sends.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	f := setup(t, srv)
	t.Setenv("STARSURGE_TEST_HOOK", srv.URL+"/delivery")
	t.Setenv("STARSURGE_TEST_OPENAI", "test-api-credential")
	write(t, f.path, fmt.Sprintf(`
[releases]
watchlist = ["project/tool"]
[llm]
providers = ["openai"]
openai_api_key_env = "STARSURGE_TEST_OPENAI"
openai_base_url = %q
[notify.discord]
enabled = true
webhook_url_env = "STARSURGE_TEST_HOOK"
`, srv.URL))
	report := filepath.Join(f.dir, "reports", "2026-12-02.md")
	digest, summary := f.success(t, "run", "--dry-run", "--no-llm", "--stdout", "--config", f.path)
	has(t, digest, "v3", "anonymous mode")
	has(t, summary, "1 releases", "daily digest dry run")
	if read(t, report) != digest || sends.Load() != 0 || generations.Load() != 0 {
		t.Fatal("dry run wrote unexpected output or contacted a remote destination/provider")
	}
	digest, summary = f.success(t, "run", "--config", f.path, "--stdout")
	has(t, digest, "# Fixture release digest", "Analyzed by: openai")
	has(t, summary, "daily digest delivered")
	if read(t, report) != digest || sends.Load() != 1 || generations.Load() != 1 {
		t.Fatal("expected identical file and stdout, one generation, and one delivery")
	}
	out, _ := f.success(t, "--config", f.path, "run")
	if out != "skipped: already reported for 2026-12-02\n" || sends.Load() != 1 {
		t.Fatal("same-day delivery was not skipped")
	}
	// With file delivery disabled, a forced preview writes only to stdout.
	t.Setenv("STARSURGE_TEST_UNCONFIGURED", "")
	write(t, f.path, "[notify.markdown]\nenabled=false\n[notify.telegram]\nenabled=true\nbot_token_env='STARSURGE_TEST_UNCONFIGURED'\n")
	out, _ = f.success(t, "run", "--dry-run", "--force", "--stdout", "--config", f.path)
	if out == "" || read(t, report) != digest || sends.Load() != 1 {
		t.Fatal("stdout-only preview modified delivery state")
	}
}

func TestDoctor(t *testing.T) {
	const secret = "private-fixture-value"
	var probes atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rate_limit" {
			t.Error("unexpected GitHub route")
		}
		if probes.Add(1) == 1 {
			if r.Header.Get("Authorization") != "Bearer "+secret {
				t.Error("missing auth header")
			}
			io.WriteString(w, `{"resources":{"core":{"remaining":9,"limit":10},"search":{"remaining":2,"limit":3}}}`)
		} else {
			http.Error(w, secret, http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	f := setup(t, srv)
	f.deps.ResolveToken = func(context.Context) (string, string) { return secret, "GH_TOKEN" }
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.path, fmt.Sprintf(`
[llm]
providers=["openai","claude","codex","gemini"]
openai_api_key_env = "STARSURGE_TEST_KEY"
claude_path = %q
codex_path = "unavailable-cli-binary"
gemini_path = "unavailable-cli-binary"
[notify.telegram]
enabled = true
bot_token_env = "STARSURGE_TEST_TOKEN"
chat_id_env = "STARSURGE_TEST_ID"
[notify.discord]
enabled = true
webhook_url_env = "STARSURGE_TEST_WEBHOOK"
[notify.slack]
enabled = true
webhook_url_env = %q
`, exe, srv.URL+"/private"))
	for _, name := range []string{"STARSURGE_TEST_KEY", "STARSURGE_TEST_ID", "STARSURGE_TEST_WEBHOOK"} {
		t.Setenv(name, "")
	}
	t.Setenv("STARSURGE_TEST_TOKEN", secret)
	out, diag := f.success(t, "doctor", "--config", f.path)
	has(t, out, "OK   Config", f.path, "GH_TOKEN", "core 9/10", "search 2/3", filepath.Join(f.dir, "starsurge.db"),
		"schema 1", exe, "codex executable unavailable", "gemini executable unavailable", "STARSURGE_TEST_KEY missing",
		"STARSURGE_TEST_TOKEN set", "STARSURGE_TEST_ID missing", "STARSURGE_TEST_WEBHOOK missing", "WARN Slack",
		filepath.Join(f.dir, "reports"))
	if strings.Contains(out+diag, secret) || strings.Contains(out+diag, srv.URL) {
		t.Fatal("diagnostics exposed credentials")
	}
	f.deps.ResolveToken = func(context.Context) (string, string) { return "", "" }
	write(t, f.path, "[notify.markdown]\nenabled=false")
	out, _ = f.success(t, "doctor", "--config", f.path)
	has(t, out, "WARN GitHub auth: anonymous", "WARN GitHub rate limit", "LLM providers: none", "Markdown file output disabled")
	if strings.Contains(out, secret) {
		t.Fatal("diagnostics exposed the HTTP response")
	}
	write(t, f.path, "[general]\ndb_path='config.toml/nested.db'")
	out, _, err = f.exec(t, "doctor", "--config", f.path)
	if err == nil {
		t.Fatal("expected SQLite failure")
	}
	has(t, out, "FAIL SQLite")
	write(t, f.path, "[llm]\nproviders=['"+secret+"']")
	out, diag, err = f.exec(t, "doctor", "--config", f.path)
	if err == nil || strings.Contains(out+diag+err.Error(), secret) {
		t.Fatal("invalid configuration must fail without disclosing the bad value")
	}
	has(t, out, "FAIL Config")
}

func TestNotificationTest(t *testing.T) {
	var posts atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]string
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || !strings.Contains(payload["text"], "notifier configuration is working.") {
			t.Error("missing notification test payload")
		}
		posts.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	f := setup(t, srv)
	t.Setenv("STARSURGE_TEST_SLACK", srv.URL+"/private")
	conf := "[notify.slack]\nenabled=true\nwebhook_url_env='STARSURGE_TEST_SLACK'\n"
	write(t, f.path, conf)
	report := filepath.Join(f.dir, "reports", "test", "2026-12-02.md")
	if err := os.MkdirAll(filepath.Join(f.dir, "reports"), 0o700); err != nil {
		t.Fatal(err)
	}
	dailyReport := filepath.Join(f.dir, "reports", "2026-12-02.md")
	write(t, dailyReport, "# Daily report")
	out, _ := f.success(t, "notify", "test", "--config", f.path)
	has(t, out, "OK   markdown", "OK   slack")
	if posts.Load() != 1 || read(t, report) != testDigest || read(t, dailyReport) != "# Daily report" {
		t.Fatal("expected local and remote test digests")
	}
	t.Setenv("STARSURGE_TEST_MISSING", "")
	write(t, f.path, conf+"[notify.discord]\nenabled=true\nwebhook_url_env='STARSURGE_TEST_MISSING'\n")
	out, _, err := f.exec(t, "notify", "test", "--config", f.path)
	if err == nil || posts.Load() != 2 || strings.Contains(out+err.Error(), srv.URL) {
		t.Fatal("expected independent notifier diagnostics and deliveries")
	}
	has(t, out, "FAIL discord", "OK   slack")
	write(t, f.path, "[notify.markdown]\nenabled=false\nstdout=true\n"+conf)
	t.Setenv("STARSURGE_TEST_SLACK", "invalid://private-fixture")
	out, diag, err := f.exec(t, "notify", "test", "--config", f.path)
	if err == nil || out != testDigest || strings.Contains(diag+err.Error(), "private-fixture") {
		t.Fatal("expected a clean test digest and safe delivery failure")
	}
	has(t, diag, "FAIL slack")
}

func TestTelegramDiscovery(t *testing.T) {
	const key = "test_bot_credential"
	var updates atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/bot"+key+"/getUpdates" {
			t.Error("unexpected Telegram request")
		}
		if updates.Add(1) <= 2 {
			io.WriteString(w, `{"ok":true,"result":[{"message":{"chat":{"id":-123,"title":"Test\u001b[31m room"}}}]}`)
		} else {
			io.WriteString(w, `{"ok":true,"result":[]}`)
		}
	}))
	defer srv.Close()
	f := setup(t, srv)
	t.Setenv("TELEGRAM_BOT_TOKEN", key)
	out, _ := f.success(t, "telegram", "discover", "--config", f.path)
	if out != "TELEGRAM_CHAT_ID=-123  (Test [31m room)\n" {
		t.Fatalf("unexpected discovery output: %q", out)
	}
	const custom = "STARSURGE_TEST_TG"
	const untrusted = "STARSURGE_UNTRUSTED_CWD"
	t.Setenv(custom, "")
	t.Setenv(untrusted, "")
	if err := os.Unsetenv(custom); err != nil {
		t.Fatal(err)
	}
	if err := os.Unsetenv(untrusted); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TELEGRAM_BOT_TOKEN", "")
	write(t, f.path, "[notify.telegram]\nbot_token_env='"+custom+"'\n")
	write(t, filepath.Join(f.dir, ".env"), custom+"="+key)
	write(t, ".env", untrusted+"=should-never-load")
	out, _ = f.success(t, "telegram", "discover", "--config", f.path)
	has(t, out, "TELEGRAM_CHAT_ID=-123")
	if os.Getenv(untrusted) != "" {
		t.Fatal("loaded untrusted CWD .env file")
	}
	if _, _, err := f.exec(t, "telegram", "discover", "--config", f.path); err == nil || !strings.Contains(err.Error(), "message the bot first") {
		t.Fatal("expected instructions for empty chat list")
	}
	f.deps.DiscoverChats = func(context.Context, string) ([]notify.Chat, error) { return nil, errors.New(key) }
	out, diag, err := f.exec(t, "telegram", "discover", "--config", f.path)
	if err == nil || strings.Contains(out+diag+err.Error(), key) {
		t.Fatal("expected safe discovery failure")
	}
	t.Setenv(custom, "")
	if _, _, err := f.exec(t, "telegram", "discover", "--config", f.path); err == nil || !strings.Contains(err.Error(), "set "+custom) {
		t.Fatal("expected missing-token instructions")
	}
	write(t, filepath.Join(f.dir, ".env"), key)
	if _, _, err := f.exec(t, "telegram", "discover", "--config", f.path); err == nil || strings.Contains(err.Error(), key) {
		t.Fatal("expected a safe dotenv syntax error")
	}
}
