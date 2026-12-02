package notify

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// DiscordNotifier delivers Markdown through a Discord webhook.
type DiscordNotifier struct {
	WebhookURL string
	HTTPClient *http.Client
}

// Name identifies this destination.
func (DiscordNotifier) Name() string { return "discord" }

// Send posts each chunk with all automatic mention parsing disabled.
func (n DiscordNotifier) Send(ctx context.Context, _ time.Time, markdown string) error {
	u, err := endpoint(n.WebhookURL)
	if err != nil {
		return err
	}
	for _, chunk := range ChunkLines(strings.Split(markdown, "\n"), 1900) {
		payload := struct {
			Content  string              `json:"content"`
			Mentions map[string][]string `json:"allowed_mentions"`
		}{chunk, map[string][]string{"parse": {}}}
		if _, err := requestJSON(ctx, n.HTTPClient, http.MethodPost, u.String(), payload, nil); err != nil {
			return err
		}
	}
	return nil
}

// SlackNotifier delivers mrkdwn through a Slack incoming webhook.
type SlackNotifier struct {
	WebhookURL string
	HTTPClient *http.Client
}

// Name identifies this destination.
func (SlackNotifier) Name() string { return "slack" }

// Send posts each formatted chunk to the configured webhook.
func (n SlackNotifier) Send(ctx context.Context, _ time.Time, markdown string) error {
	u, err := endpoint(n.WebhookURL)
	if err != nil {
		return err
	}
	for _, chunk := range ChunkLines(strings.Split(MarkdownToSlack(markdown), "\n"), 3000) {
		payload := map[string]string{"text": chunk}
		if _, err := requestJSON(ctx, n.HTTPClient, http.MethodPost, u.String(), payload, nil); err != nil {
			return err
		}
	}
	return nil
}
