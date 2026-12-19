package resources

import (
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
		return []ui.Span{colorSpan(line, t.Text)}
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
		out = append(out, colorSpan(line[start:token.End], ink))
		start = token.End
	}
	if start < len(line) {
		out = append(out, colorSpan(line[start:], t.Text))
	}
	return out
}
