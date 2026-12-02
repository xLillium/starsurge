// Package llm generates StarSurge digests using local CLIs or a chat completions endpoint.
package llm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/xLillium/starsurge/internal/config"
)

// Provider generates a digest from a framed analyst prompt.
type Provider interface {
	Name() string
	Generate(context.Context, string) (string, error)
}

// NewProviders preserves the configured failover order. Binaries and credentials
// are resolved at generation time so a missing provider can be skipped.
func NewProviders(cfg config.LLMConfig) ([]Provider, error) {
	providers := make([]Provider, 0, len(cfg.Providers))
	for _, name := range cfg.Providers {
		p := cliProvider{name: name, timeout: timeout(cfg.TimeoutSeconds)}
		switch name {
		case "claude":
			p.path, p.model = cfg.ClaudePath, cfg.ClaudeModel
		case "codex":
			p.path, p.model = cfg.CodexPath, cfg.CodexModel
		case "gemini":
			p.path, p.model = cfg.GeminiPath, cfg.GeminiModel
		case "openai":
			providers = append(providers, &OpenAIProvider{BaseURL: cfg.OpenAIBaseURL, Model: cfg.OpenAIModel, APIKeyEnv: cfg.OpenAIAPIKeyEnv, Timeout: p.timeout})
			continue
		default:
			return nil, fmt.Errorf("unknown LLM provider %q", name)
		}
		providers = append(providers, p)
	}
	return providers, nil
}

func timeout(seconds int) time.Duration {
	if seconds <= 0 {
		return 10 * time.Minute
	}
	return time.Duration(seconds) * time.Second
}

// ResolveBinary locates a configured executable, or searches PATH and ~/.local/bin.
func ResolveBinary(name, configuredPath string) (string, error) {
	path := configuredPath
	if path == "" {
		path = name
	}
	found, err := exec.LookPath(path)
	if err == nil {
		return filepath.Abs(found)
	}
	if path == name && filepath.Base(name) == name {
		if home, e := os.UserHomeDir(); e == nil && filepath.IsAbs(home) {
			local := filepath.Join(home, ".local", "bin", name)
			if found, e = exec.LookPath(local); e == nil {
				return found, nil
			}
		}
	}
	return "", fmt.Errorf("%s executable unavailable", name)
}

// StripFence removes a single Markdown code fence surrounding the entire result.
func StripFence(s string) string {
	s = strings.TrimSpace(s)
	first, body, ok := strings.Cut(s, "\n")
	if !ok {
		return s
	}
	first = strings.TrimSpace(first)
	if len(first) < 3 || (first[0] != '`' && first[0] != '~') {
		return s
	}
	n := len(first) - len(strings.TrimLeft(first, first[:1]))
	if n < 3 || strings.ContainsAny(strings.TrimSpace(first[n:]), " `~\t") {
		return s
	}
	content := body
	for {
		line, rest, more := strings.Cut(content, "\n")
		line = strings.TrimSpace(line)
		if len(line) >= n && strings.Trim(line, first[:1]) == "" {
			if more {
				return s
			}
			return strings.TrimSpace(body[:len(body)-len(content)])
		}
		if !more {
			return s
		}
		content = rest
	}
}

// Generate tries each provider until one returns a nonempty digest.
func Generate(ctx context.Context, prompt string, providers []Provider) (text, providerName string, err error) {
	if len(providers) == 0 {
		return "", "", errors.New("no LLM providers configured")
	}
	var failures []error
	for _, p := range providers {
		if err := ctx.Err(); err != nil {
			return "", "", errors.Join(append(failures, err)...)
		}
		result, err := p.Generate(ctx, prompt)
		if err == nil {
			if result = StripFence(result); result != "" {
				return result, p.Name(), nil
			}
			err = errors.New("empty digest")
		}
		if strings.HasPrefix(err.Error(), p.Name()+":") || strings.HasPrefix(err.Error(), p.Name()+" ") {
			failures = append(failures, err)
		} else {
			failures = append(failures, fmt.Errorf("%s: %w", p.Name(), err))
		}
	}
	return "", "", errors.Join(failures...)
}
