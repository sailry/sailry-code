package mobile

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// Leave every block to MyGo, including the streaming case. The zero-height
// anchors follow its actual paragraph positions (lists, headings, images,
// code fences), so selection never needs to replace or reflow the message.
func messageBlocks(md *markdown.Options) func() []messagePart {
	anchors := make(map[int]ui.Element)
	var doc *parser.Document
	previous := md.Block
	md.Block = func(d *parser.Document, i int) bool {
		if previous != nil && previous(d, i) {
			return true
		}
		switch d.Block(i).Kind {
		case parser.Paragraph, parser.Heading, parser.CodeBlock, parser.HTMLBlock, parser.MathBlock:
			doc = d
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
		for i := 1; i < doc.Len(); i++ {
			if !anchors[i].Valid() {
				continue
			}
			b := doc.Block(i)
			p := messagePart{style: s.Of(s.Font(th.Font), s.FontSize(th.FontSize), s.LineHeight(th.LineHeight))}
			var x, y float32
			switch b.Kind {
			case parser.CodeBlock, parser.HTMLBlock, parser.MathBlock:
				p.text = strings.TrimSuffix(doc.Lines(i), "\n")
				p.style = s.Of(s.Font(th.CodeFont), s.FontSize(th.FontSize*th.CodeSize), s.LineHeight(th.CodeLineHeight))
				if b.Kind == parser.CodeBlock {
					// viewport's fence header, border and CodeBlockView.Body padding.
					x, y = 1+th.FontSize*th.CodeBlockPadding, 1+44+th.FontSize*.25
				}
			default:
				size := th.FontSize
				if b.Kind == parser.Heading {
					size *= th.Headings[b.Level-1].Size
					p.style = s.Of(p.style, s.FontSize(size))
				}
				for _, in := range doc.Inlines(i) {
					span := ui.Span{Text: in.Text}
					switch in.Kind {
					case parser.SoftBreak:
						span.Text = " "
						if md.PreserveLineBreaks {
							span.Text = "\n"
						}
					case parser.LineBreak:
						span.Text = "\n"
					case parser.Code, parser.Math:
						scale := th.InlineCodeSize
						if scale == 0 {
							scale = th.CodeSize
						}
						span.Style = s.Of(s.Font(th.CodeFont), s.FontSize(size*scale))
					case parser.HTML:
						continue
					}
					if span.Text != "" {
						p.spans = append(p.spans, span)
					}
				}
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
