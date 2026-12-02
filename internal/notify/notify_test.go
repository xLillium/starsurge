package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/xLillium/starsurge/internal/config"
)

func TestConfiguredDelivery(t *testing.T) {
	type delivery struct {
		path string
		body map[string]any
	}
	calls := make(chan delivery, 12)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected request %s %s", r.Method, r.Header.Get("Content-Type"))
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		calls <- delivery{r.URL.Path, payload}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	cfg, err := config.Parse([]byte(`
[notify.markdown]
stdout = true
[notify.telegram]
enabled = true
[notify.discord]
enabled = true
[notify.slack]
enabled = true`))
	if err != nil {
		t.Fatal(err)
	}
	cfg.General.ReportDir = filepath.Join(t.TempDir(), "reports")
	t.Setenv("TELEGRAM_BOT_TOKEN", "123:test")
	t.Setenv("TELEGRAM_CHAT_ID", "-456")
	t.Setenv("DISCORD_WEBHOOK_URL", srv.URL+"/discord")
	t.Setenv("SLACK_WEBHOOK_URL", srv.URL+"/slack")
	var stdout bytes.Buffer
	ns, err := BuildFromConfig(*cfg, &stdout)
	if err != nil || len(ns) != 4 {
		t.Fatalf("built %d destinations, err %v", len(ns), err)
	}
	tg := ns[1].(*TelegramNotifier)
	tg.BaseURL = srv.URL
	day := time.Date(2026, 8, 2, 1, 0, 0, 0, time.FixedZone("east", 7200))
	line := strings.Repeat("界", 4100)
	report := "# Digest\n- [repo](<https://example.org/r(v1)>) @everyone\n" + line
	for i, name := range []string{"markdown", "telegram", "discord", "slack"} {
		if ns[i].Name() != name {
			t.Fatalf("destination %d = %s", i, ns[i].Name())
		}
		if err = ns[i].Send(t.Context(), day, report); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(cfg.General.ReportDir, "2026-08-01.md")
	data, err := os.ReadFile(path)
	if err != nil || string(data) != report || stdout.String() != report {
		t.Fatalf("incorrect local delivery, err %v", err)
	}
	if runtime.GOOS != "windows" {
		for p, perm := range map[string]os.FileMode{cfg.General.ReportDir: 0o750, path: 0o600} {
			info, statErr := os.Stat(p)
			if statErr != nil || info.Mode().Perm() != perm {
				t.Errorf("incorrect permissions for %s", p)
			}
		}
	}

	var want []delivery
	for _, s := range []string{`<b>Digest</b>` + "\n" + `• <a href="https://example.org/r(v1)">repo</a> @everyone`, strings.Repeat("界", 4000), strings.Repeat("界", 100)} {
		want = append(want, delivery{"/bot123:test/sendMessage", map[string]any{
			"chat_id": "-456", "text": s, "parse_mode": "HTML", "link_preview_options": map[string]any{"is_disabled": true},
		}})
	}
	for _, s := range []string{strings.Split(report, "\n"+line)[0], strings.Repeat("界", 1900), strings.Repeat("界", 1900), strings.Repeat("界", 300)} {
		want = append(want, delivery{"/discord", map[string]any{"content": s, "allowed_mentions": map[string]any{"parse": []any{}}}})
	}
	for _, s := range []string{"*Digest*\n- <https://example.org/r(v1)|repo> @everyone", strings.Repeat("界", 3000), strings.Repeat("界", 1100)} {
		want = append(want, delivery{"/slack", map[string]any{"text": s}})
	}
	if len(calls) != len(want) {
		t.Fatalf("got %d requests, want %d", len(calls), len(want))
	}
	for i, expected := range want {
		if got := <-calls; !reflect.DeepEqual(got, expected) {
			t.Errorf("incorrect payload or path for request %d (%s)", i, got.path)
		}
	}
}

func TestConfigCredentialsAndSelection(t *testing.T) {
	cfg, err := config.Parse(nil)
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	ns, err := BuildFromConfig(*cfg, &stdout)
	if err != nil || len(ns) != 1 || ns[0].(*MarkdownNotifier).Stdout != nil {
		t.Fatal("expected only Markdown file output by default")
	}
	*cfg.Notify.Markdown.Enabled = false
	ns, err = BuildFromConfig(*cfg, &stdout)
	if err != nil || len(ns) != 0 {
		t.Fatal("expected no destinations")
	}
	cfg.Notify.Markdown.Stdout = true
	ns, err = BuildFromConfig(*cfg, &stdout)
	if err != nil || len(ns) != 1 || ns[0].(*MarkdownNotifier).WriteFile || ns[0].(*MarkdownNotifier).Stdout != &stdout {
		t.Fatal("expected stdout only")
	}

	cfg.Notify.Telegram.Enabled, cfg.Notify.Slack.Enabled, cfg.Notify.Discord.Enabled = true, true, true
	names := []string{"TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID", "DISCORD_WEBHOOK_URL", "SLACK_WEBHOOK_URL"}
	for _, name := range names {
		t.Setenv(name, "")
	}
	for _, name := range names {
		ns, err = BuildFromConfig(*cfg, &stdout)
		if ns != nil || err == nil || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "private-value") {
			t.Errorf("expected a safe missing-env error naming %s", name)
		}
		t.Setenv(name, "private-value")
	}
	cfg.Notify.Telegram.BotTokenEnv = "private-value/typo"
	if _, err = BuildFromConfig(*cfg, nil); err == nil || strings.Contains(err.Error(), "private-value") {
		t.Fatal("invalid environment variable name should be safely rejected")
	}
}

func TestMarkdownErrorsAndReplacement(t *testing.T) {
	n := MarkdownNotifier{ReportDir: t.TempDir(), WriteFile: true}
	day := time.Now()
	for _, report := range []string{"first long report", "short"} {
		if err := n.Send(t.Context(), day, report); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(n.ReportPath(day))
		if err != nil || string(data) != report {
			t.Fatal("incorrect file contents")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := n.Send(ctx, day, "cancelled"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	n.ReportDir = n.ReportPath(day)
	if err := n.Send(t.Context(), day, "invalid"); err == nil {
		t.Error("expected directory creation error")
	}
	n.ReportDir = t.TempDir()
	if err := os.Mkdir(n.ReportPath(day), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := n.Send(t.Context(), day, "invalid"); err == nil {
		t.Error("expected rename error")
	}
	entries, err := os.ReadDir(n.ReportDir)
	if err != nil || len(entries) != 1 {
		t.Fatal("temporary report leaked after rename failure")
	}
	r, w := io.Pipe()
	r.Close()
	defer w.Close()
	n.Stdout, n.ReportDir = w, ""
	if err := n.Send(t.Context(), day, "invalid"); !errors.Is(err, io.ErrClosedPipe) {
		t.Error(err)
	}
}

func TestFormatting(t *testing.T) {
	input := "# **Digest** `<code>`\n  * **bold** & [**link**](<https://x/a(b)?q=\"&v=1>)\n" +
		"- `[x](https://x) **bold** &` [bad](ftp://x)\n**[repo](https://x/repo)** <script>\n`unclosed\nnext"
	html := []string{
		"<b>Digest <code>&lt;code&gt;</code></b>",
		`  • <b>bold</b> &amp; <a href="https://x/a(b)?q=%22&amp;v=1"><b>link</b></a>`,
		"• <code>[x](https://x) **bold** &amp;</code> [bad](ftp://x)",
		`<b><a href="https://x/repo">repo</a></b> &lt;script&gt;`, "`unclosed", "next",
	}
	if got := MarkdownToHTML(input); !reflect.DeepEqual(got, html) {
		t.Errorf("got %q, want %q", got, html)
	}
	if got := MarkdownToSlack("## **Title**\n**[go](https://x)** [link](<https://x/y(v)>) `**code**` <!channel>"); got != "*Title*\n*<https://x|go>* <https://x/y(v)|link> `**code**` &lt;!channel&gt;" {
		t.Error(got)
	}
	// FallbackDigest escaped links and entities must not break links or double-escape.
	fallback := "- [org/my\\_repo v1 — \\[beta\\] A &amp; B](<https://github.com/org/repo>) — Use \\`go\\` &amp; &lt;v2&gt;"
	gotHTML := MarkdownToHTML(fallback)[0]
	wantHTML := `• <a href="https://github.com/org/repo">org/my_repo v1 — [beta] A &amp; B</a> — Use ` + "`go`" + ` &amp; &lt;v2&gt;`
	if gotHTML != wantHTML {
		t.Errorf("fallback HTML = %q, want %q", gotHTML, wantHTML)
	}
	gotSlack := MarkdownToSlack(fallback)
	wantSlack := "- <https://github.com/org/repo|org/my_repo v1 — [beta] A &amp; B> — Use `go` &amp; &lt;v2&gt;"
	if gotSlack != wantSlack {
		t.Errorf("fallback Slack = %q, want %q", gotSlack, wantSlack)
	}
}

func TestChunkLines(t *testing.T) {
	for _, tc := range []struct {
		lines []string
		limit int
		want  []string
	}{
		{[]string{"a", "", "b"}, 4, []string{"a\n\nb"}},
		{[]string{"", "a", "", "b"}, 4, []string{"a\n\nb"}},
		{[]string{"aa", "", "bb"}, 2, []string{"aa", "bb"}},
		{[]string{"", "xxxxx"}, 3, []string{"xxx", "xx"}},
		{[]string{"", "", "a"}, 2, []string{"a"}},
		{[]string{"界🪐界🪐界", "a", "     "}, 2, []string{"界🪐", "界🪐", "界", "a"}},
		{[]string{"ab", "c"}, 0, []string{"ab\nc"}},
		{nil, 2, nil},
	} {
		got := ChunkLines(tc.lines, tc.limit)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("ChunkLines(%q, %d) = %q, want %q", tc.lines, tc.limit, got, tc.want)
		}
		for _, chunk := range got {
			if !utf8.ValidString(chunk) || tc.limit > 0 && utf8.RuneCountInString(chunk) > tc.limit {
				t.Errorf("invalid chunk %q", chunk)
			}
		}
	}
}
