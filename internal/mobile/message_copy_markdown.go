package mobile

import (
	"html"
	"regexp"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

// Zero-height anchors follow MyGo's paragraphs, including streamed updates.
// A structured report is different: observe its actual labels, not the JSON
// source that is only visible while the fence is incomplete.
func messageBlocks(md *markdown.Options) func() []messagePart {
	anchors := make(map[int]ui.Element)
	reports := make(map[int]*[]messagePart)
	var doc *parser.Document
	previous := md.Block
	md.Block = func(d *parser.Document, i int) bool {
		if previous != nil && previous(d, i) {
			return true
		}
		doc = d
		b := d.Block(i)
		if b.Kind == parser.CodeBlock && b.Language() == "report" {
			var labels []messagePart
			if viewport.RenderReport(d.Lines(i), func(el ui.Element, text string, style s.Attr) {
				labels = append(labels, messagePart{bounds: el.Bounds, text: text, style: s.Of(s.Font(md.Theme.Font), s.LineHeight(md.Theme.LineHeight), style)})
			}) {
				reports[i] = &labels
				ui.OnCleanup(func() {
					// A streamed replacement can mount before its predecessor leaves.
					if reports[i] == &labels {
						delete(reports, i)
					}
				})
				return true
			}
		}
		switch b.Kind {
		case parser.Paragraph, parser.Heading, parser.CodeBlock, parser.HTMLBlock, parser.MathBlock:
			anchor := ui.Box().Style(s.Height(0), s.AlignSelf(s.Stretch)).PassThrough(true)
			anchors[i] = anchor
			ui.OnCleanup(func() {
				if anchors[i] == anchor {
					delete(anchors, i)
				}
			})
		}
		return false
	}
	return func() []messagePart {
		var parts []messagePart
		if doc == nil {
			return nil
		}
		th := md.Theme
		// MyGo numbers footnotes in definition order, not reference order.
		notes := map[string]int{}
		for i := 1; i < doc.Len(); i++ {
			if b := doc.Block(i); b.Kind == parser.FootnoteDefinition {
				key := parser.NormalizeLabel(b.Label())
				if notes[key] == 0 {
					notes[key] = len(notes) + 1
				}
			}
		}
		for i := 1; i < doc.Len(); i++ {
			if labels := reports[i]; labels != nil {
				parts = append(parts, (*labels)...)
				continue
			}
			if !anchors[i].Valid() {
				continue
			}
			b := doc.Block(i)
			p := messagePart{style: s.Of(s.Font(th.Font), s.FontSize(th.FontSize), s.LineHeight(th.LineHeight))}
			var x, y float32
			switch b.Kind {
			case parser.CodeBlock, parser.HTMLBlock, parser.MathBlock:
				p.text = strings.TrimSuffix(doc.Lines(i), "\n")
				p.style = s.Of(p.style, s.Font(th.CodeFont), s.FontSize(th.FontSize*th.CodeSize))
				if b.Kind == parser.CodeBlock {
					p.code = true
					p.style = s.Of(p.style, s.LineHeight(th.CodeLineHeight))
					// viewport's fence header, border and CodeBlockView.Body padding.
					x, y = 1+th.FontSize*th.CodeBlockPadding, 1+44+th.FontSize*.25
				}
			default:
				size := th.FontSize
				if b.Kind == parser.Heading {
					size *= th.Headings[b.Level-1].Size
					p.style = s.Of(p.style, s.FontSize(size))
				}
				p.spans = messageSpans(doc.Inlines(i), md, size, notes)
			}
			if p.text != "" || len(p.spans) > 0 {
				p.bounds = func() ui.Rect {
					r := anchors[i].LayoutBounds()
					r.X, r.Y, r.W = r.X+x, r.Y+y, r.W-2*x
					return r
				}
				parts = append(parts, p)
			}
		}
		return parts
	}
}

// Match the displayed text even when selection starts in another paragraph
// and MyGo has no SelectedText for this one. Image children are the alt
// text, not another copy of the image's description.
func messageSpans(in []parser.Inline, md *markdown.Options, size float32, notes map[string]int) []ui.Span {
	th := md.Theme
	var spans []ui.Span
	for k := 0; k < len(in); k++ {
		n := in[k]
		span := ui.Span{Text: n.Text}
		switch n.Kind {
		case parser.Image:
			span.Text = messageImageAlt(parser.PlainText(in[k+1 : n.Next]))
			k = n.Next - 1
		case parser.FootnoteRef:
			if number := notes[parser.NormalizeLabel(n.Text)]; number > 0 {
				span.Text = strconv.Itoa(number)
			}
			span.Text = "[" + span.Text + "]"
			span.Style = s.Of(s.FontSize(size * .75))
		case parser.SoftBreak:
			span.Text = " "
			if md.PreserveLineBreaks {
				span.Text = "\n"
			}
		case parser.LineBreak:
			span.Text = "\n"
		case parser.Code, parser.Math:
			scale := th.InlineCodeSize
			if n.Kind == parser.Math || scale == 0 {
				scale = th.CodeSize
			}
			span.Style = s.Of(s.Font(th.CodeFont), s.FontSize(size*scale))
		case parser.HTML:
			span.Text = messageInlineHTML(n.Text)
		}
		if span.Text != "" {
			spans = append(spans, span)
		}
	}
	return spans
}

func messageImageAlt(alt string) string {
	if alt == "" {
		return "[image]"
	}
	return "[" + alt + "]"
}

// MyGo consumes a small set of formatting tags. Everything else, including
// arbitrary tags used in examples, is visible literal text.
func messageInlineHTML(raw string) string {
	name := strings.Trim(raw, "<>/ \t\n")
	if i := strings.IndexAny(name, " \t\n"); i >= 0 {
		name = name[:i]
	}
	switch strings.ToLower(name) {
	case "br":
		return "\n"
	case "img":
		if strings.HasPrefix(raw, "</") {
			return ""
		}
		for _, attr := range imageAttributes.FindAllStringSubmatch(raw, -1) {
			if strings.EqualFold(attr[1], "alt") {
				return messageImageAlt(html.UnescapeString(attr[2] + attr[3] + attr[4]))
			}
		}
		return messageImageAlt("")
	case "picture", "source", "b", "strong", "i", "em", "u", "ins", "s", "del", "strike", "code", "kbd", "samp", "mark", "sub", "sup", "small":
		return ""
	}
	return raw
}

// Read whole attributes so a quoted title containing "alt=" is not an alt.
var imageAttributes = regexp.MustCompile(`\s+([^\s=/>]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
