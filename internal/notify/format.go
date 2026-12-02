package notify

import (
	"html"
	"regexp"
	"strings"
	"unicode/utf8"
)

// TelegramMaxRunes leaves room below Telegram's message length limit.
const TelegramMaxRunes = 4000

// ChunkLines groups complete lines, splitting oversized lines at rune boundaries.
func ChunkLines(lines []string, maxRunes int) []string {
	if maxRunes <= 0 {
		maxRunes = TelegramMaxRunes
	}
	var chunks []string
	var pending strings.Builder
	size := 0
	hasLine := false
	for _, line := range lines {
		n := utf8.RuneCountInString(line)
		if hasLine && n+1 > maxRunes-size {
			chunks = append(chunks, pending.String())
			pending.Reset()
			size, hasLine = 0, false
		}
		if n > maxRunes {
			runes := []rune(line)
			for len(runes) > maxRunes {
				chunks = append(chunks, string(runes[:maxRunes]))
				runes = runes[maxRunes:]
			}
			line, n = string(runes), len(runes)
		}
		if hasLine {
			pending.WriteByte('\n')
			size++
		}
		pending.WriteString(line)
		size += n
		hasLine = true
	}
	if hasLine {
		chunks = append(chunks, pending.String())
	}
	for len(chunks) > 0 && strings.TrimSpace(chunks[len(chunks)-1]) == "" {
		chunks = chunks[:len(chunks)-1]
	}
	return chunks
}

var (
	heading = regexp.MustCompile(`^#{1,6}\s+`)
	bullet  = regexp.MustCompile(`^(\s*)[-*]\s+`)
)

const (
	linkPattern = `\[([^\]\n]+)\]\((?:<(https?://[^<>\n]+)>|(https?://[^()\s<>]+))\)`
	boldPattern = `\*\*(.+?)\*\*`
)

var (
	inlineToken = regexp.MustCompile(linkPattern + "|" + boldPattern)
	linkToken   = regexp.MustCompile(linkPattern)
	boldToken   = regexp.MustCompile(boldPattern)
	slackEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
)

type markup struct {
	escape func(string) string
	link   func(dest, label string) string
	bold   string // replacement template for a single bold span
}

var telegramMarkup = markup{
	escape: html.EscapeString,
	link: func(dest, label string) string {
		return `<a href="` + html.EscapeString(strings.ReplaceAll(dest, `"`, "%22")) + `">` + label + "</a>"
	},
	bold: "<b>${1}</b>",
}

var slackMarkup = markup{
	escape: slackEscape.Replace,
	link: func(dest, label string) string {
		return "<" + slackEscape.Replace(strings.ReplaceAll(dest, "|", "%7C")) + "|" + label + ">"
	},
	bold: "*${1}*",
}

// inline formats tokens independently so markup in a URL cannot become a tag.
// Each level permits just the other token type inside its visible text.
func (m markup) inline(s string, tokens *regexp.Regexp) string {
	var out strings.Builder
	last := 0
	for _, match := range tokens.FindAllStringIndex(s, -1) {
		out.WriteString(m.escape(s[last:match[0]]))
		token := s[match[0]:match[1]]
		if strings.HasPrefix(token, "[") {
			parts := linkToken.FindStringSubmatch(token)
			label := boldToken.ReplaceAllString(m.escape(parts[1]), m.bold)
			out.WriteString(m.link(parts[2]+parts[3], label))
		} else {
			content := m.inline(token[2:len(token)-2], linkToken)
			out.WriteString(strings.Replace(m.bold, "${1}", content, 1))
		}
		last = match[1]
	}
	out.WriteString(m.escape(s[last:]))
	return out.String()
}

// MarkdownToHTML renders each line independently for Telegram's HTML parser.
func MarkdownToHTML(markdown string) []string {
	lines := strings.Split(markdown, "\n")
	for i, line := range lines {
		isHeading := heading.MatchString(line)
		if isHeading {
			line = heading.ReplaceAllString(line, "")
		} else {
			line = bullet.ReplaceAllString(line, "${1}• ")
		}
		spans := strings.Split(line, "`")
		for j, span := range spans {
			switch {
			case j%2 != 0:
				spans[j] = "<code>" + html.EscapeString(span) + "</code>"
			case isHeading:
				spans[j] = telegramMarkup.inline(strings.ReplaceAll(span, "**", ""), linkToken)
			default:
				spans[j] = telegramMarkup.inline(span, inlineToken)
			}
		}
		lines[i] = strings.Join(spans, "")
		if isHeading {
			lines[i] = "<b>" + lines[i] + "</b>"
		}
	}
	return lines
}

// MarkdownToSlack renders digest headings, links and bold spans in mrkdwn.
func MarkdownToSlack(markdown string) string {
	lines := strings.Split(markdown, "\n")
	for i, line := range lines {
		if heading.MatchString(line) {
			line = strings.ReplaceAll(heading.ReplaceAllString(line, ""), "**", "")
			lines[i] = "*" + slackMarkup.inline(line, linkToken) + "*"
		} else {
			lines[i] = slackMarkup.inline(line, inlineToken)
		}
	}
	return strings.Join(lines, "\n")
}
