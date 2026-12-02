package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTelegramPlainFallback(t *testing.T) {
	const token = "123:secret"
	calls := make(chan map[string]any, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		calls <- payload
		if _, formatted := payload["parse_mode"]; formatted {
			http.Error(w, token, http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	var logs bytes.Buffer
	n := TelegramNotifier{Token: token, ChatID: "123", BaseURL: srv.URL, HTTPClient: srv.Client(), Logger: slog.New(slog.NewTextHandler(&logs, nil))}
	if err := n.Send(t.Context(), time.Now(), "# <x> & [label](https://x)"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("got %d calls", len(calls))
	}
	first, retry := <-calls, <-calls
	if first["parse_mode"] != "HTML" || first["text"] != `<b>&lt;x&gt; &amp; <a href="https://x">label</a></b>` {
		t.Error("incorrect initial payload")
	}
	if _, hasMode := retry["parse_mode"]; hasMode || retry["text"] != "<x> & label" || !reflect.DeepEqual(retry["link_preview_options"], first["link_preview_options"]) {
		t.Error("incorrect fallback payload")
	}
	if strings.Contains(logs.String(), token) || strings.Contains(logs.String(), srv.URL) {
		t.Error("sensitive content in retry log")
	}
}

func TestLongHTMLLine(t *testing.T) {
	line := strings.Repeat("🪐&界", 1800)
	chunks := telegramChunks(MarkdownToHTML("# Before\n**[" + line + "](https://x)**\n# After"))
	if len(chunks) < 4 || chunks[0] != "<b>Before</b>" || chunks[len(chunks)-1] != "<b>After</b>" {
		t.Fatal("expected long line to split separately from adjacent formatted lines")
	}
	var b strings.Builder
	for _, s := range chunks[1 : len(chunks)-1] {
		if !utf8.ValidString(s) || utf8.RuneCountInString(s) > TelegramMaxRunes {
			t.Fatal("invalid chunk")
		}
		if !strings.HasPrefix(s, `<b><a href="https://x">`) || !strings.HasSuffix(s, "</a></b>") {
			t.Fatal("chunk lost its enclosing formatting or link")
		}
		b.WriteString(plainHTML(s))
	}
	if b.String() != line {
		t.Fatal("oversized formatted text changed")
	}
	// A link whose opening tag alone exceeds the limit still delivers its label.
	chunks = telegramChunks(MarkdownToHTML("[label](https://x/" + strings.Repeat("a", TelegramMaxRunes) + ")"))
	if !reflect.DeepEqual(chunks, []string{"label"}) {
		t.Fatal("expected visible label of oversized link")
	}
	chunks = telegramChunks(MarkdownToHTML(strings.Repeat("界", TelegramMaxRunes-1) + "**尾**"))
	if len(chunks) != 2 || chunks[1] != "<b>尾</b>" {
		t.Fatal("expected opening tag to move to next chunk")
	}
}

func TestDiscoverChats(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/bot123:test/getUpdates" {
			t.Errorf("unexpected discovery request")
		}
		io.WriteString(w, `{"ok":true,"result":[
			{"message":{"chat":{"id":17,"title":"title","username":"user","first_name":"first"}}},
			{"channel_post":{"chat":{"id":-1112223334445,"title":"channel"}}},
			{"message":{"chat":{"id":17}}},
			{"message":{"chat":{"id":3,"first_name":"friend"}}},{}
		]}`)
	}))
	defer srv.Close()
	got, err := DiscoverChats(t.Context(), "123:test", srv.URL+"/api/", srv.Client())
	want := []Chat{{-1112223334445, "channel"}, {3, "friend"}, {17, "user"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, %v, want %v", got, err, want)
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestRemoteErrorsRedacted(t *testing.T) {
	const secret = "123:confidential"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, r.URL.String()+secret, http.StatusForbidden)
	}))
	defer srv.Close()
	broken := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("private transport diagnostics: " + r.URL.String())
	})}
	for _, tc := range []struct {
		url    string
		client *http.Client
		want   string
	}{
		{srv.URL, srv.Client(), "403"},
		{"http://example.org", broken, "HTTPS"},
		{"https://example.org", broken, "request failed"},
		{"http://%zz", broken, "invalid destination"},
	} {
		hook := tc.url + "/private-hook"
		for _, n := range []Notifier{
			DiscordNotifier{hook, tc.client}, SlackNotifier{hook, tc.client},
			TelegramNotifier{Token: secret, ChatID: "id", BaseURL: tc.url, HTTPClient: tc.client},
		} {
			err := n.Send(t.Context(), time.Now(), "digest")
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), tc.url) || strings.Contains(err.Error(), "private-hook") {
				t.Errorf("%s failed error redaction or classification", n.Name())
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	n := TelegramNotifier{Token: secret, ChatID: "id", HTTPClient: broken}
	if err := n.Send(ctx, time.Now(), "digest"); !errors.Is(err, context.Canceled) {
		t.Errorf("expected cancellation")
	}
	n.ChatID = ""
	if err := n.Send(t.Context(), time.Time{}, "digest"); err == nil {
		t.Error("missing chat ID accepted")
	}
}

func TestDiscoveryErrors(t *testing.T) {
	for _, response := range []string{`{"ok":false,"description":"private"}`, "private", strings.Repeat("x", 4<<20) + "private"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, response)
		}))
		_, err := DiscoverChats(t.Context(), "secret", srv.URL, srv.Client())
		srv.Close()
		if err == nil || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "secret") {
			t.Error("expected sanitized discovery error")
		}
	}
	for _, tc := range []struct{ token, base string }{
		{"private/foo", ""}, {"private", "https://example.org/?private"},
	} {
		if _, err := DiscoverChats(t.Context(), tc.token, tc.base, nil); err == nil || strings.Contains(err.Error(), "private") {
			t.Error("accepted an invalid bot URL")
		}
	}
}

func TestWebhookRedirect(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("private webhook payload was redirected")
	}))
	defer target.Close()
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer src.Close()
	n := DiscordNotifier{WebhookURL: src.URL + "/token"}
	if err := n.Send(t.Context(), time.Now(), "private digest"); err == nil || !strings.Contains(err.Error(), "307") {
		t.Fatal("expected sanitized redirect error")
	}
}
