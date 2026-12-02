// Package notify delivers Markdown digests to local and remote destinations.
package notify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/xLillium/starsurge/internal/config"
)

// Notifier delivers one day's digest.
type Notifier interface {
	Name() string
	Send(ctx context.Context, day time.Time, markdown string) error
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func credential(name string) (string, error) {
	if !envName.MatchString(name) {
		return "", errors.New("notify: expected a credential environment variable name")
	}
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return "", fmt.Errorf("notify: missing credential in %s", name)
	}
	return value, nil
}

// BuildFromConfig builds the enabled destinations in delivery order.
func BuildFromConfig(cfg config.Config, stdout io.Writer) ([]Notifier, error) {
	var out []Notifier
	if m := cfg.Notify.Markdown; m.IsEnabled() || m.Stdout {
		n := &MarkdownNotifier{ReportDir: cfg.General.ReportDir, WriteFile: m.IsEnabled()}
		if m.Stdout {
			n.Stdout = stdout
		}
		out = append(out, n)
	}
	if t := cfg.Notify.Telegram; t.Enabled {
		token, err := credential(t.BotTokenEnv)
		if err != nil {
			return nil, err
		}
		chat, err := credential(t.ChatIDEnv)
		if err != nil {
			return nil, err
		}
		out = append(out, &TelegramNotifier{Token: token, ChatID: chat})
	}
	if d := cfg.Notify.Discord; d.Enabled {
		hook, err := credential(d.WebhookURLEnv)
		if err != nil {
			return nil, err
		}
		out = append(out, &DiscordNotifier{WebhookURL: hook})
	}
	if s := cfg.Notify.Slack; s.Enabled {
		hook, err := credential(s.WebhookURLEnv)
		if err != nil {
			return nil, err
		}
		out = append(out, &SlackNotifier{WebhookURL: hook})
	}
	return out, nil
}
