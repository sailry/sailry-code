package attention

import (
	"cmp"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type taskSection struct {
	title, description, body string
}

func (v *View) reportSection(c *ui.Context, title, body string, mark *ui.SVG) {
	if strings.TrimSpace(body) == "" {
		return
	}
	panel(c.Key(title), func() {
		v.sectionRow(c, taskSection{title: title, body: body}, mark)
	})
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

func (v *View) sectionRow(c *ui.Context, part taskSection, mark *ui.SVG) {
	t := c.Theme()
	row := ui.Column(c).FillWidth().MinHeight(44).Gap(8).Role(ui.RoleButton).Label(part.title).OnClick(func() {
		detail := part
		if detail.description != "" && detail.description != detail.body {
			detail.body = detail.description + "\n\n" + detail.body
		}
		v.reader = document.Reader{}
		v.section = &detail
	})
	type preview struct{ body, description, text string }
	p := ui.Local(row, "preview", func() preview { return preview{} })
	if p.body != part.body || p.description != part.description {
		p.body, p.description, p.text = part.body, part.description, part.preview()
	}
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			if mark != nil {
				ink := t.Success
				if mark == errorIcon {
					ink = t.Danger
				}
				icon(c, mark, 18, ink)
			}
			ui.Text(c, part.title).FontSize(16).Grow(1).Basis(0).MinWidth(0).SingleLine().Ellipsis("…").TextColor(t.Text)
			arrow(c)
		})
		if p.text != "" {
			ui.Text(c, p.text).FillWidth().FontSize(15).LineHeight(1.45).MaxLines(3).Ellipsis("…").TextColor(t.TextMuted)
		}
	})
}

func (v *View) sectionDrawer(c *ui.Context) {
	part := v.section
	dismiss := func() { v.section = nil }
	viewport.Drawer(c.Key(part), part.title, .76, dismiss, func() {
		viewport.DrawerHeader(c, part.title, "", dismiss)
		v.reader.View(c, nil, document.Content{Format: document.Markdown, Text: part.body}, v.documentLinks())
	})
}

func (v *View) documentLinks() document.Links {
	var links document.Links
	if v.Links != nil {
		session := cmp.Or(str(v.report, "session"), str(v.scope, "session"))
		links = v.Links(v.ctx, session, str(v.report, "worktree"))
	}
	return links
}
