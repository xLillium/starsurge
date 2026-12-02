package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xLillium/starsurge/internal/config"
)

func TestChatCompletion(t *testing.T) {
	t.Setenv("STARSURGE_TEST_KEY", "fixture-key")
	for _, model := range []string{"", "custom"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-key" || r.Header.Get("Content-Type") != "application/json" {
				t.Error("wrong request")
			}
			var payload struct {
				Model    string
				Messages []chatMessage
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			want := model
			if want == "" {
				want = "gpt-4o-mini"
			}
			if payload.Model != want || len(payload.Messages) != 1 || payload.Messages[0] != (chatMessage{"user", "prompt"}) {
				t.Error(payload)
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"digest"}}]}`)
		}))
		ps, err := NewProviders(config.LLMConfig{Providers: []string{"openai"}, OpenAIBaseURL: srv.URL + "/v1/", OpenAIAPIKeyEnv: "STARSURGE_TEST_KEY", OpenAIModel: model})
		if err != nil {
			t.Fatal(err)
		}
		result, name, err := Generate(t.Context(), "prompt", ps)
		srv.Close()
		if err != nil || result != "digest" || name != "openai" {
			t.Fatal(result, name, err)
		}
	}
}

func TestRedirect(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "fixture-key")
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("credential on redirected request")
		}
		if r.URL.Path == "/second" {
			http.Redirect(w, r, "/third", http.StatusTemporaryRedirect)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer dest.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("missing original credential")
		}
		http.Redirect(w, r, dest.URL+"/second", http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	client := origin.Client()
	var calls int
	client.CheckRedirect = func(*http.Request, []*http.Request) error { calls++; return nil }
	p := OpenAIProvider{BaseURL: origin.URL, HTTPClient: client}
	result, err := p.Generate(t.Context(), "hi")
	if err != nil || result != "ok" || calls != 2 {
		t.Fatal(result, err, calls)
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (fn transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestChatErrors(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "  ")
	p := OpenAIProvider{}
	if _, err := p.Generate(t.Context(), "hi"); err == nil || !strings.Contains(err.Error(), "OPENAI_API_KEY") {
		t.Fatal("missing credential")
	}
	const secret = "fixture-secret"
	t.Setenv("OPENAI_API_KEY", secret)
	check := func(want string) {
		t.Helper()
		_, err := p.Generate(t.Context(), "hi")
		if err == nil || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), want) {
			t.Errorf("missing or unsafe error (%s)", want)
		}
	}
	p.BaseURL = "https://" + secret + "@example.invalid"
	check("base URL")
	p.BaseURL = "http://api.example.com/v1"
	check("loopback")
	p.BaseURL = ""
	p.APIKeyEnv = "sk-pasted-secret"
	if _, err := p.Generate(t.Context(), "hi"); err == nil || strings.Contains(err.Error(), "sk-pasted-secret") {
		t.Fatalf("invalid env var name leaked or accepted: %v", err)
	}
	p.APIKeyEnv = ""
	p.HTTPClient = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://api.openai.com/v1/chat/completions" {
			t.Error(r.URL.Path)
		}
		return nil, errors.New(secret)
	})}
	check("request failed")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.Generate(ctx, "hi"); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	p.HTTPClient = nil
	for _, tc := range []struct {
		code       int
		body, want string
	}{
		{401, secret, "401"}, {200, "{" + secret, "JSON"}, {200, `{"choices":[]}`, "empty"}, {200, strings.Repeat("x", (2<<20)+1), "limit"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tc.code); fmt.Fprint(w, tc.body) }))
		p.BaseURL = srv.URL
		check(tc.want)
		srv.Close()
	}
}
