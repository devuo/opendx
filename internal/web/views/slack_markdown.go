package views

import (
	"net/url"
	"regexp"
	"strings"
)

type slackMarkdownPart struct{ kind, text, href string }

var slackMarkdownToken = regexp.MustCompile("`[^`\n]+`|\\*[^*\n]+\\*|_[^_\n]+_|~[^~\n]+~|<https?://[^<>|\\s]+(?:\\|[^<>\n]+)?>")

// slackMarkdown recognizes the inline formats supported by the message editor.
// Templ escapes every token, including text that resembles HTML.
func slackMarkdown(text string) []slackMarkdownPart {
	var parts []slackMarkdownPart
	pos := 0
	for _, span := range slackMarkdownToken.FindAllStringIndex(text, -1) {
		parts = append(parts, slackMarkdownPart{text: text[pos:span[0]]})
		token := text[span[0]:span[1]]
		value := token[1 : len(token)-1]
		switch token[0] {
		case '*':
			parts = append(parts, slackMarkdownPart{kind: "bold", text: value})
		case '_':
			parts = append(parts, slackMarkdownPart{kind: "italic", text: value})
		case '~':
			parts = append(parts, slackMarkdownPart{kind: "strike", text: value})
		case '`':
			parts = append(parts, slackMarkdownPart{kind: "code", text: value})
		case '<':
			href, label, hasLabel := strings.Cut(value, "|")
			link, err := url.Parse(href)
			if err != nil || link.Hostname() == "" {
				parts = append(parts, slackMarkdownPart{text: token})
				break
			}
			if !hasLabel {
				label = href
			}
			parts = append(parts, slackMarkdownPart{kind: "link", text: label, href: href})
		}
		pos = span[1]
	}
	return append(parts, slackMarkdownPart{text: text[pos:]})
}
