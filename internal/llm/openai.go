package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

var validEnvVar = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func isLoopbackHost(host string) bool {
	h := host
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		h = parsed
	}
	h = strings.Trim(strings.ToLower(h), "[]")
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// OpenAIProvider calls an OpenAI-compatible chat completions endpoint. An
// optional HTTPClient supplies the transport without mutating a shared client.
type OpenAIProvider struct {
	BaseURL, Model, APIKeyEnv string
	HTTPClient                *http.Client
	Timeout                   time.Duration
}

// Name identifies this provider in the failover chain.
func (*OpenAIProvider) Name() string { return "openai" }

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Generate submits the prompt and returns the first assistant message.
func (p *OpenAIProvider) Generate(ctx context.Context, prompt string) (string, error) {
	keyEnv := p.APIKeyEnv
	if keyEnv == "" {
		keyEnv = "OPENAI_API_KEY"
	}
	if !validEnvVar.MatchString(keyEnv) {
		return "", errors.New("openai: invalid API key environment variable name")
	}
	key := strings.TrimSpace(os.Getenv(keyEnv))
	if key == "" {
		return "", fmt.Errorf("openai: missing credential in %s", keyEnv)
	}
	base := p.BaseURL
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	endpoint, err := url.Parse(base)
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return "", errors.New("openai: invalid base URL")
	}
	if endpoint.Scheme == "http" && !isLoopbackHost(endpoint.Host) {
		return "", errors.New("openai: plain HTTP base URL is allowed only for loopback hosts")
	}
	model := p.Model
	if model == "" {
		model = "gpt-4o-mini"
	}
	payload := struct {
		Model    string        `json:"model"`
		Messages []chatMessage `json:"messages"`
	}{model, []chatMessage{{"user", prompt}}}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", errors.New("openai: cannot encode request")
	}
	duration := p.Timeout
	if duration <= 0 {
		duration = timeout(0)
	}
	runCtx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	req, err := http.NewRequestWithContext(runCtx, http.MethodPost, endpoint.JoinPath("chat/completions").String(), bytes.NewReader(body))
	if err != nil {
		return "", errors.New("openai: invalid request")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{}
	if p.HTTPClient != nil {
		client = *p.HTTPClient
	}
	originalCheck := client.CheckRedirect
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		// Check all hops: net/http can re-copy original headers on later redirects.
		for _, prev := range via {
			if !strings.EqualFold(prev.URL.Host, r.URL.Host) || prev.URL.Scheme != r.URL.Scheme {
				r.Header.Del("Authorization")
				break
			}
		}
		if originalCheck != nil {
			return originalCheck(r, via)
		}
		return nil
	}
	resp, err := client.Do(req) // #nosec G704 -- endpoint explicitly configured by the operator.
	if err != nil {
		if runCtx.Err() != nil {
			return "", runCtx.Err()
		}
		return "", errors.New("openai: HTTP request failed")
	}
	defer resp.Body.Close() //nolint:errcheck // read-only response
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("openai: HTTP status %d", resp.StatusCode)
	}
	const limit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		if runCtx.Err() != nil {
			return "", runCtx.Err()
		}
		return "", errors.New("openai: cannot read response")
	}
	if len(data) > limit {
		return "", errors.New("openai: response exceeds limit")
	}
	var result struct {
		Choices []struct {
			Message chatMessage `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(data, &result) != nil {
		return "", errors.New("openai: invalid response JSON")
	}
	if len(result.Choices) == 0 || strings.TrimSpace(result.Choices[0].Message.Content) == "" {
		return "", errors.New("openai: empty response")
	}
	return result.Choices[0].Message.Content, nil
}
