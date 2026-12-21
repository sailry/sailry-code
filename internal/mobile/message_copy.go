package mobile

import (
	"slices"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Keep the mounted bubble and the source at press time, not a list index.
// History can move the row and the reply may continue streaming. A partial
// selection uses the displayed words; Select All retains the original Markdown.
type messageSelection struct {
	body          ui.Element
	text          string
	parts         []messagePart
	start, end    int
	all, outgoing bool
}

type messagePart struct {
	bounds func() ui.Rect
	style  s.Attr
	text   string
	spans  []ui.Span
	layout *ui.TextLayout
	r      ui.Rect
	at     int
}

func (th *thread) clearMessageSelection() bool {
	if th.selection == nil {
		return false
	}
	th.selection = nil
	return true
}

func (m *messageSelection) selected() string {
	if m.all {
		return m.text
	}
	var lines []string
	for _, p := range m.parts {
		runes := p.layout.Runes
		lo, hi := max(0, m.start-p.at), min(len(runes), m.end-p.at)
		if lo < hi {
			lines = append(lines, string(runes[lo:hi]))
		}
	}
	return strings.Join(lines, "\n\n")
}

// Only the held message needs glyph geometry. Reuse it while scrolling;
// rotation can change the wrapping without changing the selected runes.
func (m *messageSelection) layout(c *ui.Context) bool {
	changed, at := false, 0
	for i := range m.parts {
		p := &m.parts[i]
		r := p.bounds()
		if r.W <= 0 && p.layout != nil {
			// A streamed block can be replaced or hidden between frames.
			// Keep the snapshot but never rewrap the entire paragraph at 1 DIP.
			changed = changed || !p.r.Empty()
			p.r = ui.Rect{}
			at += len(p.layout.Runes) + 1
			continue
		}
		if p.layout == nil || p.r.W != r.W {
			if len(p.spans) > 0 {
				p.layout = c.ShapeRichText(p.spans, p.style, max(1, r.W))
			} else {
				p.layout = c.ShapeText(p.text, p.style, max(1, r.W))
			}
		}
		r.H = p.layout.Height
		changed = changed || r != p.r
		p.r, p.at = r, at
		at += len(p.layout.Runes) + 1
	}
	return changed
}

func (m *messageSelection) length() int {
	p := &m.parts[len(m.parts)-1]
	return p.at + len(p.layout.Runes)
}

func (m *messageSelection) nearest(at ui.Point) *messagePart {
	best := &m.parts[0]
	distance := func(p *messagePart) float32 { return max(p.r.Y-at.Y, at.Y-p.r.Y-p.r.H, 0) }
	for i := 1; i < len(m.parts); i++ {
		if p := &m.parts[i]; distance(p) < distance(best) {
			best = p
		}
	}
	return best
}

func (p *messagePart) index(at ui.Point) int {
	return p.layout.IndexAt(at.X-p.r.X, at.Y-p.r.Y)
}

// Use MyGo's own word boundaries for RichText. A custom renderer or a
// table cell may have no paragraph anchor; its selected text still gives
// us the exact mounted element, without replacing the renderer.
func (m *messageSelection) nativeWord(c *ui.Context, selected ui.SelectedText) {
	r := selected.Element.Bounds()
	if len(m.parts) > 0 {
		p := m.nearest(r.Center())
		if !p.r.Intersect(r).Empty() {
			// A long code fence renders in chunks. Keep the full block for
			// dragging across the chunk boundary instead of adding it twice.
			wordBlock, runes := []rune(selected.Text), p.layout.Runes
			off := 0
			if p.text != "" && len(wordBlock) < len(runes) {
				line := p.layout.LineAt(p.index(ui.Point{X: r.X, Y: r.Y + 1}))
				off = p.layout.Lines[line].Start
			}
			if off+len(wordBlock) <= len(runes) && slices.Equal(runes[off:off+len(wordBlock)], wordBlock) {
				m.start, m.end = p.at+off+selected.Start, p.at+off+selected.End
				return
			}
			if len(p.spans) > 0 {
				// Inline objects and HTML can change the rendered text. Replace
				// the approximation rather than duplicating it on a cross-block drag.
				*p = messagePart{bounds: selected.Element.Bounds, text: selected.Text, style: p.style}
				m.layout(c)
				m.start, m.end = p.at+selected.Start, p.at+selected.End
				return
			}
		}
	}
	part := messagePart{bounds: selected.Element.Bounds, text: selected.Text, style: messageTextStyle()}
	i := 0
	for i < len(m.parts) && m.parts[i].r.Y < r.Y {
		i++
	}
	m.parts = slices.Insert(m.parts, i, part)
	m.layout(c)
	m.start, m.end = m.parts[i].at+selected.Start, m.parts[i].at+selected.End
}

func (m *messageSelection) word(at ui.Point) {
	p := m.nearest(at)
	l := p.layout
	if len(l.Runes) == 0 {
		return
	}
	i := p.index(at)
	// IndexAt is a caret, not a character. A press on the right half of
	// a grapheme (including an emoji) belongs to that grapheme.
	x, _, _ := l.Caret(i)
	if i == len(l.Runes) || i > 0 && (at.X-p.r.X < x || unicode.IsSpace(l.Runes[i])) {
		i = l.PreviousBoundary(i)
	}
	lo, hi := i, l.NextBoundary(i)
	word := func(r rune) bool {
		return r == '_' || unicode.IsDigit(r) || unicode.IsLetter(r) && !unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai)
	}
	if word(l.Runes[i]) {
		for lo > 0 && word(l.Runes[l.PreviousBoundary(lo)]) {
			lo = l.PreviousBoundary(lo)
		}
		for hi < len(l.Runes) && word(l.Runes[hi]) {
			hi = l.NextBoundary(hi)
		}
	}
	m.start, m.end = p.at+lo, p.at+hi
}

func (m *messageSelection) drag(at ui.Point, start bool) {
	p := m.nearest(at)
	i := p.at + p.index(at)
	if start {
		if i >= m.end {
			return
		}
		m.start = i
	} else {
		if i <= m.start {
			return
		}
		m.end = i
	}
	m.all = false
}

func (m *messageSelection) caret(index int, end bool) ui.Rect {
	for _, p := range m.parts {
		if i := index - p.at; i >= 0 && i <= len(p.layout.Runes) {
			pos := ui.TextCaretPosition{Index: i}
			if end {
				pos.Affinity = ui.TextUpstream
			}
			x, y, h := p.layout.CaretAt(pos)
			return ui.Rect{X: p.r.X + x, Y: p.r.Y + y, W: 2, H: h}
		}
	}
	return ui.Rect{}
}
