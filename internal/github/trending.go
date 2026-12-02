package github

import (
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var gainText = regexp.MustCompile(`^([0-9]+(?:,[0-9]{3})*) stars? (today|this week|this month)$`)

// ParseTrending extracts repository rows from a GitHub trending HTML document.
func ParseTrending(r io.Reader) ([]TrendingRepo, error) {
	doc, err := html.Parse(r)
	if err != nil {
		return nil, err
	}
	var repos []TrendingRepo
	for node := range doc.Descendants() {
		if node.DataAtom == atom.Article && slices.Contains(strings.Fields(attribute(node, "class")), "Box-row") {
			var repo TrendingRepo
			parseRow(node, &repo)
			if repo.FullName != "" {
				repos = append(repos, repo)
			}
		}
	}
	return repos, nil
}

func attribute(node *html.Node, key string) string {
	for _, attr := range node.Attr {
		if attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

func normalizedText(node *html.Node) string {
	var b strings.Builder
	for child := range node.Descendants() {
		if child.Type == html.TextNode {
			b.WriteString(child.Data)
		} else if child.DataAtom == atom.Br {
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func headingRepo(node *html.Node) string {
	for link := range node.Descendants() {
		if link.DataAtom == atom.A {
			name, ok := strings.CutPrefix(strings.TrimSpace(attribute(link, "href")), "/")
			if ok && validFullName(name) {
				return name
			}
		}
	}
	return ""
}

func parseRow(node *html.Node, repo *TrendingRepo) {
	for child := range node.ChildNodes() {
		switch child.DataAtom {
		case atom.Article, atom.Script, atom.Style, atom.Svg:
			continue
		case atom.H2:
			if repo.FullName == "" {
				repo.FullName = headingRepo(child)
			}
		case atom.P:
			if repo.Description == "" {
				repo.Description = normalizedText(child)
			}
		default:
			if repo.Period == "" {
				var value string
				switch {
				case child.DataAtom == atom.Span:
					value = normalizedText(child)
				case child.Type == html.TextNode:
					value = strings.Join(strings.Fields(child.Data), " ")
				}
				if match := gainText.FindStringSubmatch(value); match != nil {
					if gain, err := strconv.Atoi(strings.ReplaceAll(match[1], ",", "")); err == nil {
						repo.Gain, repo.Period = gain, match[2]
					}
				}
			}
			parseRow(child, repo)
		}
	}
}
