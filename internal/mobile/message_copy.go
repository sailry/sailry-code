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
	code   bool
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
		if p.layout == nil {
			continue
		}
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
		// Offsets count only text. Paragraph breaks are inserted on copy,
		// never a standalone range between the start and end handles.
		p.at = at
		if r.W <= 0 {
			// A streamed block can disappear between frames. Keep its text
			// snapshot, but not stale coordinates or a 1 DIP layout.
			changed = changed || !p.r.Empty()
			p.r = ui.Rect{}
			if p.layout != nil {
				at += len(p.layout.Runes)
			}
			continue
		}
		if p.layout == nil || p.r.W != r.W {
			switch {
			case len(p.spans) > 0:
				p.layout = c.ShapeRichText(p.spans, p.style, max(1, r.W))
			case p.code:
				// MyGo beta.14's ShapeText drops TabSize. Copy the resolved
				// font parameters, never mutate a shared text layout.
				params := c.ShapeText("", p.style, 0).Params
				params.Text, params.Width, params.Style.TabSize = p.text, max(1, r.W), 4
				c.TextSystem().UseTabSize()
				p.layout = c.TextSystem().Layout(params)
			default:
				p.layout = c.ShapeText(p.text, p.style, max(1, r.W))
			}
		}
		r.H = p.layout.Height
		changed = changed || r != p.r
		p.r = r
		at += len(p.layout.Runes)
	}
	return changed
}

func (m *messageSelection) length() int {
	for i := len(m.parts) - 1; i >= 0; i-- {
		if p := &m.parts[i]; p.layout != nil {
			return p.at + len(p.layout.Runes)
		}
	}
	return 0
}

func (m *messageSelection) nearest(at ui.Point) *messagePart {
	var best *messagePart
	var distance float32
	for i := range m.parts {
		p := &m.parts[i]
		if p.r.Empty() || p.layout == nil || len(p.layout.Runes) == 0 {
			continue
		}
		// The project name and status in a report share a line.
		dx, dy := max(p.r.X-at.X, at.X-p.r.X-p.r.W, 0), max(p.r.Y-at.Y, at.Y-p.r.Y-p.r.H, 0)
		if d := dx*dx + dy*dy; best == nil || d < distance {
			best, distance = p, d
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
	if r.Empty() {
		return
	}
	if p := m.nearest(r.Center()); p != nil && !p.r.Intersect(r).Empty() {
		// A long code fence renders in chunks. Keep the full block for
		// dragging across the chunk boundary instead of adding it twice.
		wordBlock, runes := []rune(selected.Text), p.layout.Runes
		off := 0
		if p.code && len(wordBlock) < len(runes) {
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
	if p == nil {
		return
	}
	l := p.layout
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
	if p == nil {
		return
	}
	lo, hi := m.start, m.end
	if start {
		lo = p.at + p.index(at)
	} else {
		hi = p.at + p.index(at)
	}
	// A removed block may still have runes in the frozen snapshot. Don't
	// replace a visible selection with a range containing only hidden text.
	for _, part := range m.parts {
		if !part.r.Empty() && max(lo, part.at) < min(hi, part.at+len(part.layout.Runes)) {
			m.start, m.end, m.all = lo, hi, false
			return
		}
	}
}

func (m *messageSelection) caret(index int, end bool) ui.Rect {
	for _, p := range m.parts {
		if p.r.Empty() || p.layout == nil {
			continue
		}
		// At a shared paragraph boundary the start belongs to the next
		// line, while the end belongs to the previous line.
		i, n := index-p.at, len(p.layout.Runes)
		if end && i > 0 && i <= n || !end && i >= 0 && i < n {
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
