package notify

import (
	"html"
	"regexp"
	"strings"
	"unicode/utf8"
)

// TelegramMaxRunes leaves room below Telegram's message length limit.
const TelegramMaxRunes = 4000

// ChunkLines groups complete lines, splitting oversized lines at rune boundaries,
// and never emits empty or whitespace-only chunks.
func ChunkLines(lines []string, maxRunes int) []string {
	if maxRunes <= 0 {
		maxRunes = TelegramMaxRunes
	}
	var chunks []string
	var pending strings.Builder
	size := 0
	hasLine := false
	flush := func() {
		if hasLine && strings.TrimSpace(pending.String()) != "" {
			chunks = append(chunks, pending.String())
		}
		pending.Reset()
		size, hasLine = 0, false
	}
	for _, line := range lines {
		if !hasLine && strings.TrimSpace(line) == "" {
			continue
		}
		n := utf8.RuneCountInString(line)
		if hasLine && n+1 > maxRunes-size {
			flush()
			if strings.TrimSpace(line) == "" {
				continue
			}
		}
		if n > maxRunes {
			runes := []rune(line)
			for len(runes) > maxRunes {
				part := string(runes[:maxRunes])
				if strings.TrimSpace(part) != "" {
					chunks = append(chunks, part)
				}
				runes = runes[maxRunes:]
			}
			line, n = string(runes), len(runes)
			if strings.TrimSpace(line) == "" {
				continue
			}
		}
		if hasLine {
			pending.WriteByte('\n')
			size++
		}
		pending.WriteString(line)
		size += n
		hasLine = true
	}
	flush()
	return chunks
}

var (
	heading = regexp.MustCompile(`^#{1,6}\s+`)
	bullet  = regexp.MustCompile(`^(\s*)[-*]\s+`)
)

const (
	linkPattern = `\[((?:\\.|[^\]\\\n])+)\]\((?:<(https?://[^<>\n]+)>|(https?://[^()\s<>]+))\)`
	boldPattern = `\*\*(.+?)\*\*`
)

var (
	inlineToken = regexp.MustCompile(linkPattern + "|" + boldPattern)
	linkToken   = regexp.MustCompile(linkPattern)
	boldToken   = regexp.MustCompile(boldPattern)
	slackEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	unescapeMD  = strings.NewReplacer(
		`\\`, `\`, `\[`, `[`, `\]`, `]`, `\*`, `*`, `\_`, `_`, "\\`", "`", `\~`, `~`, `\|`, `|`,
	)
	unescapeEntities = strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">")
)

func unescapeText(s string) string {
	return unescapeEntities.Replace(unescapeMD.Replace(s))
}

// splitCodeSpans splits a line on unescaped backticks so escaped \` stays literal.
func splitCodeSpans(line string) []string {
	var spans []string
	var cur strings.Builder
	inCode := false
	for i := 0; i < len(line); i++ {
		if !inCode && line[i] == '\\' && i+1 < len(line) && line[i+1] == '`' {
			cur.WriteString("\\`")
			i++
			continue
		}
		if line[i] == '`' {
			spans = append(spans, cur.String())
			cur.Reset()
			inCode = !inCode
			continue
		}
		cur.WriteByte(line[i])
	}
	spans = append(spans, cur.String())
	if inCode && len(spans) >= 2 {
		// Unclosed backtick: merge back as literal text.
		last := spans[len(spans)-1]
		spans = spans[:len(spans)-1]
		spans[len(spans)-1] += "`" + last
	}
	return spans
}

type markup struct {
	escape func(string) string
	link   func(dest, label string) string
	bold   string // replacement template for a single bold span
}

var telegramMarkup = markup{
	escape: func(s string) string { return html.EscapeString(unescapeText(s)) },
	link: func(dest, label string) string {
		return `<a href="` + html.EscapeString(strings.ReplaceAll(dest, `"`, "%22")) + `">` + label + "</a>"
	},
	bold: "<b>${1}</b>",
}

var slackMarkup = markup{
	escape: func(s string) string { return slackEscape.Replace(unescapeText(s)) },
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
		line = strings.TrimSuffix(line, "\r")
		isHeading := heading.MatchString(line)
		if isHeading {
			line = heading.ReplaceAllString(line, "")
		} else {
			line = bullet.ReplaceAllString(line, "${1}• ")
		}
		spans := splitCodeSpans(line)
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
		line = strings.TrimSuffix(line, "\r")
		isHeading := heading.MatchString(line)
		if isHeading {
			line = heading.ReplaceAllString(line, "")
		}
		spans := splitCodeSpans(line)
		for j, span := range spans {
			switch {
			case j%2 != 0:
				spans[j] = "`" + slackEscape.Replace(span) + "`"
			case isHeading:
				spans[j] = slackMarkup.inline(strings.ReplaceAll(span, "**", ""), linkToken)
			default:
				spans[j] = slackMarkup.inline(span, inlineToken)
			}
		}
		lines[i] = strings.Join(spans, "")
		if isHeading {
			lines[i] = "*" + lines[i] + "*"
		}
	}
	return strings.Join(lines, "\n")
}
