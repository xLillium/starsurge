package notify

import (
	"cmp"
	"context"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// TelegramNotifier sends a digest to a Telegram chat using the Bot API.
type TelegramNotifier struct {
	Token, ChatID, BaseURL string
	HTTPClient             *http.Client
	Logger                 *slog.Logger
}

// Name identifies this destination.
func (TelegramNotifier) Name() string { return "telegram" }

var (
	tokenChars = regexp.MustCompile(`^[A-Za-z0-9:_-]+$`)
	htmlTags   = regexp.MustCompile(`<[^>]+>`)
)

func telegramEndpoint(base, token, method string) (string, error) {
	if !tokenChars.MatchString(token) {
		return "", errors.New("telegram: invalid bot token")
	}
	if base == "" {
		base = "https://api.telegram.org"
	}
	u, err := endpoint(base)
	if err != nil {
		return "", err
	}
	if u.RawQuery != "" || u.ForceQuery {
		return "", errors.New("telegram: invalid base URL")
	}
	return u.JoinPath("bot"+token, method).String(), nil
}

func plainHTML(line string) string {
	return html.UnescapeString(htmlTags.ReplaceAllString(line, ""))
}

// Group whole lines wherever possible. Only oversized HTML needs balancing
// at chunk boundaries.
func telegramChunks(lines []string) []string {
	var out []string
	start := 0
	for i, line := range lines {
		if utf8.RuneCountInString(line) <= TelegramMaxRunes || !strings.ContainsAny(line, "<&") {
			continue
		}
		out = append(out, ChunkLines(lines[start:i], TelegramMaxRunes)...)
		out = append(out, splitHTMLLine(line)...)
		start = i + 1
	}
	return append(out, ChunkLines(lines[start:], TelegramMaxRunes)...)
}

// splitHTMLLine consumes only the balanced tags and escaped entities produced
// by MarkdownToHTML. Reserve space to close every active tag in each chunk.
func splitHTMLLine(line string) []string {
	type tag struct {
		open, close string
		cost        int
	}
	var chunks []string
	var tags []tag
	var part strings.Builder
	used, wrapperCost := 0, 0
	hasText := false
	flush := func() {
		if hasText {
			for i := len(tags) - 1; i >= 0; i-- {
				part.WriteString(tags[i].close)
			}
			chunks = append(chunks, part.String())
		}
		part.Reset()
		for _, t := range tags {
			part.WriteString(t.open)
		}
		used, hasText = wrapperCost, false
	}
	for len(line) > 0 {
		_, end := utf8.DecodeRuneInString(line)
		switch line[0] {
		case '<':
			end = strings.IndexByte(line, '>') + 1
		case '&':
			end = strings.IndexByte(line, ';') + 1
		}
		token := line[:end]
		line = line[end:]
		if strings.HasPrefix(token, "</") {
			top := tags[len(tags)-1]
			part.WriteString(top.close)
			tags = tags[:len(tags)-1]
			wrapperCost -= top.cost
			continue
		}
		width := utf8.RuneCountInString(token)
		if token[0] == '<' {
			name, _, _ := strings.Cut(token[1:len(token)-1], " ")
			t := tag{open: token, close: "</" + name + ">"}
			t.cost = width + len(t.close)
			// A huge link target may leave no room for even one escaped
			// character. Keep the label and omit that wrapper only.
			if wrapperCost+t.cost+6 > TelegramMaxRunes {
				t = tag{}
			}
			if used+t.cost > TelegramMaxRunes {
				flush()
			}
			part.WriteString(t.open)
			tags = append(tags, t)
			wrapperCost += t.cost
			used += t.cost
			continue
		}
		if used+width > TelegramMaxRunes {
			flush()
		}
		part.WriteString(token)
		used += width
		hasText = true
	}
	flush()
	return chunks
}

// Send delivers the report in order and retries rejected HTML once as plain text.
func (n TelegramNotifier) Send(ctx context.Context, _ time.Time, markdown string) error {
	target, err := telegramEndpoint(n.BaseURL, n.Token, "sendMessage")
	if err != nil {
		return err
	}
	if strings.TrimSpace(n.ChatID) == "" {
		return errors.New("telegram: missing chat ID")
	}
	for _, chunk := range telegramChunks(MarkdownToHTML(markdown)) {
		message := struct {
			ChatID  string          `json:"chat_id"`
			Text    string          `json:"text"`
			Mode    string          `json:"parse_mode,omitempty"`
			Preview map[string]bool `json:"link_preview_options"`
		}{n.ChatID, chunk, "HTML", map[string]bool{"is_disabled": true}}
		status, sendErr := requestJSON(ctx, n.HTTPClient, http.MethodPost, target, message, nil)
		if status == http.StatusBadRequest {
			if n.Logger != nil {
				n.Logger.WarnContext(ctx, "Telegram rejected HTML, retrying chunk as plain text")
			}
			message.Mode, message.Text = "", plainHTML(chunk)
			_, sendErr = requestJSON(ctx, n.HTTPClient, http.MethodPost, target, message, nil)
		}
		if sendErr != nil {
			return sendErr
		}
	}
	return nil
}

// Chat identifies a Telegram chat observed in bot updates.
type Chat struct {
	ID    int64
	Label string
}

type updateMessage struct {
	Chat struct {
		ID        int64  `json:"id"`
		Username  string `json:"username"`
		Title     string `json:"title"`
		FirstName string `json:"first_name"`
	} `json:"chat"`
}

// DiscoverChats returns distinct chats from pending messages and channel posts, sorted by ID.
func DiscoverChats(ctx context.Context, token, baseURL string, client *http.Client) ([]Chat, error) {
	target, err := telegramEndpoint(baseURL, token, "getUpdates")
	if err != nil {
		return nil, err
	}
	var updates struct {
		OK     bool `json:"ok"`
		Result []struct {
			Message     updateMessage `json:"message"`
			ChannelPost updateMessage `json:"channel_post"`
		} `json:"result"`
	}
	if _, err := requestJSON(ctx, client, http.MethodGet, target, nil, &updates); err != nil {
		return nil, err
	}
	if !updates.OK {
		return nil, errors.New("telegram: getUpdates failed")
	}
	labels := make(map[int64]string)
	for _, update := range updates.Result {
		for _, msg := range [...]updateMessage{update.Message, update.ChannelPost} {
			c := msg.Chat
			if c.ID == 0 {
				continue
			}
			label := cmp.Or(c.Username, c.Title, c.FirstName)
			if _, seen := labels[c.ID]; !seen || label != "" {
				labels[c.ID] = label
			}
		}
	}
	chats := make([]Chat, 0, len(labels))
	for id, label := range labels {
		chats = append(chats, Chat{ID: id, Label: label})
	}
	sort.Slice(chats, func(i, j int) bool { return chats[i].ID < chats[j].ID })
	return chats, nil
}
