package attention

import (
	"cmp"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/sailry/sailry-code/internal/mobile/document"
)

type taskSection struct {
	title, description, body string
}

// Use the description if present. For growing reports, work backwards
// from the latest non-empty lines. Never parse the entire log for a card.
func (p taskSection) preview() string {
	const limit = 768
	raw := strings.TrimSpace(p.description)
	recent := raw == ""
	if recent {
		raw = strings.TrimSpace(p.body)
	}
	long := len(raw) > limit
	if long {
		if recent {
			start := len(raw) - limit
			for !utf8.RuneStart(raw[start]) {
				start++
			}
			raw = raw[start:]
		} else {
			end := limit
			for !utf8.RuneStart(raw[end]) {
				end--
			}
			raw = raw[:end]
		}
	}
	if recent {
		start := len(raw)
		for i := 0; i < 3 && start > 0; i++ {
			line := strings.TrimSpace(raw[:start])
			start = strings.LastIndexByte(line, '\n') + 1
		}
		if start > 0 {
			raw = raw[start:]
			long = true
		}
	}
	doc := parser.Parse(raw)
	var parts []string
	for i := 0; i < doc.Len(); i++ {
		line := parser.PlainText(doc.Inlines(i))
		if doc.Block(i).Kind == parser.CodeBlock {
			line = doc.Lines(i)
		}
		if line = strings.TrimSpace(line); line != "" {
			parts = append(parts, strings.Join(strings.Fields(line), " "))
			if len(parts) == 3 && i+1 < doc.Len() {
				long = true
				break
			}
		}
	}
	text := strings.Join(parts, "\n")
	if long && text != "" {
		if recent {
			return "…" + text
		}
		return text + "…"
	}
	return text
}

func (v *View) documentLinks() document.Links {
	var links document.Links
	if v.Links != nil {
		session := cmp.Or(str(v.report, "session"), str(v.scope, "session"))
		links = v.Links(v.ctx, session, str(v.report, "worktree"))
	}
	return links
}
