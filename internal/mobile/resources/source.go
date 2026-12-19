package resources

import (
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// Carry lexer state between lines, but only shape the visible rows. A long
// physical line can occupy several chunks and has just one gutter label.
type sourceRows struct {
	number  []int
	lexer   editor.Tokenizer
	states  []uint64
	scratch []editor.Token
	// A search hit spans every chunk of the same physical line.
	hitStart, hitEnd int
}

func (s *sourceRows) locate(line int64) bool {
	if line <= 0 || line > int64(len(s.number)) {
		return false
	}
	for i := int(line) - 1; i < len(s.number); i++ {
		if s.number[i] != int(line) {
			continue
		}
		s.hitStart, s.hitEnd = i, i+1
		for s.hitEnd < len(s.number) && s.number[s.hitEnd] == 0 {
			s.hitEnd++
		}
		return true
	}
	return false
}

func (s *sourceRows) prepare(name string, chunks []string) {
	if lang := editor.LanguageFor(name); lang != nil && lang.Tokenizer != nil {
		s.lexer = lang.Tokenizer
		s.states = make([]uint64, 1, min(len(chunks)+1, 256))
	}
}

func (s *sourceRows) spans(t *ui.Theme, i int, lines []string) []ui.Span {
	line := lines[i]
	if s.lexer == nil || i > len(s.states)+96 {
		return []ui.Span{{Text: line, Color: t.Text}}
	}
	for len(s.states) <= i {
		index := len(s.states) - 1
		var state uint64
		s.scratch, state = s.lexer.Tokenize(lines[index], s.states[index], s.scratch[:0])
		s.states = append(s.states, state)
	}
	var state uint64
	s.scratch, state = s.lexer.Tokenize(line, s.states[i], s.scratch[:0])
	if len(s.states) == i+1 {
		s.states = append(s.states, state)
	}
	out := make([]ui.Span, 0, len(s.scratch)+1)
	start := 0
	for _, token := range s.scratch {
		ink := t.Text
		switch token.Kind {
		case editor.TokenKeyword, editor.TokenMeta, editor.TokenTag:
			ink = t.Accent.Mix(t.Danger, .32)
		case editor.TokenNumber, editor.TokenType, editor.TokenConstant:
			ink = t.Accent
		case editor.TokenString, editor.TokenRegexp, editor.TokenInserted:
			ink = t.Success
		case editor.TokenComment:
			ink = t.TextMuted
		case editor.TokenInvalid, editor.TokenDeleted:
			ink = t.Danger
		}
		if token.End <= start || token.End > len(line) {
			continue
		}
		out = append(out, ui.Span{Text: line[start:token.End], Color: ink})
		start = token.End
	}
	if start < len(line) {
		out = append(out, ui.Span{Text: line[start:], Color: t.Text})
	}
	return out
}

func (s *sourceRows) draw(c *ui.Context, i int, lines []string) {
	t := c.Theme()
	label := ""
	if s.number[i] > 0 {
		label = strconv.Itoa(s.number[i])
	}
	width := float32(max(2, len(strconv.Itoa(len(lines))))*8 + 4)
	row := ui.Row(c).FillWidth().Gap(10).MinHeight(24).AlignItems(ui.Start)
	if i >= s.hitStart && i < s.hitEnd {
		row.Background(t.Accent.Alpha(.14))
	}
	row.Children(func() {
		text(c, label, 14, t.TextMuted).Width(width).Shrink(0).TextAlign(ui.End).Font("monospace").FixedLineHeight(24)
		if lines[i] != "" {
			ui.RichText(c, s.spans(t, i, lines)...).Grow(1).Basis(0).Font("monospace").FontSize(14).FixedLineHeight(24).Selectable()
		}
	})
}
