package resources

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type patchLine struct {
	text        string
	left, right int
	mark        byte
}

func hunkStart(line string) (int, int, bool) {
	if !strings.HasPrefix(line, "@@ -") {
		return 0, 0, false
	}
	old, tail, ok := strings.Cut(line[4:], " +")
	if !ok {
		return 0, 0, false
	}
	next, _, ok := strings.Cut(tail, " @@")
	old, _, _ = strings.Cut(old, ",")
	next, _, _ = strings.Cut(next, ",")
	l, e := strconv.Atoi(old)
	r, f := strconv.Atoi(next)
	return l, r, ok && e == nil && f == nil && l >= 0 && r >= 0
}

// Number physical source lines, not wrapped display chunks or file headers.
func parsePatch(patch string) (lines []patchLine, added, removed int) {
	var l, r int
	active := false
	if patch == "" {
		return
	}
	for s := range strings.SplitSeq(strings.TrimSuffix(patch, "\n"), "\n") {
		row := patchLine{}
		switch {
		case strings.HasPrefix(s, "@@"):
			l, r, active = hunkStart(s)
		case active && len(s) > 0:
			switch s[0] {
			case '+':
				row.mark = '+'
				row.right = r
				r++
				added++
			case '-':
				row.mark = '-'
				row.left = l
				l++
				removed++
			case ' ':
				row.mark = ' '
				row.left, row.right = l, r
				l++
				r++
			case '\\':
			default:
				active = false
			}
		}
		if len(s) <= 1024 {
			row.text = s
			lines = append(lines, row)
			continue
		}
		for _, part := range displayLines(s) {
			row.text = part
			lines = append(lines, row)
			row.left, row.right = 0, 0
		}
	}
	return
}

// The card already identifies the file. Omit redundant paths and blob
// hashes from ordinary patches, but preserve mode, rename and binary changes.
func patchBody(raw string) string {
	if !strings.HasPrefix(raw, "diff --git ") {
		return raw
	}
	header, _, ok := strings.Cut(raw, "\n@@ ")
	if !ok {
		return raw
	}
	for line := range strings.SplitSeq(header, "\n") {
		if !strings.HasPrefix(line, "diff --git ") && !strings.HasPrefix(line, "index ") &&
			!strings.HasPrefix(line, "--- ") && !strings.HasPrefix(line, "+++ ") {
			return raw
		}
	}
	return raw[len(header)+1:]
}

func (v *View) preparePatch(data object) {
	v.lines, v.additions, v.deletions = parsePatch(patchBody(wire.String(data, "text")))
	v.diffList = listState{}
	highest := 0
	for _, line := range v.lines {
		highest = max(highest, line.left, line.right)
	}
	v.gutter = max(16, float32(len(strconv.Itoa(highest)))*9)
}

// Highlight substitutions in adjacent replacement lines. Bound the number
// of spans for minified code and preserve the source's whitespace exactly.
func changedWords(line, other string, color s.Color) []ui.Span {
	if len(line) == 0 || strings.Count(line, " ") > 64 {
		return nil
	}
	here, there := strings.Split(line, " "), strings.Split(other, " ")
	if len(here) != len(there) || len(here) < 2 {
		return nil
	}
	var spans []ui.Span
	start, pos := 0, 0
	for i, word := range here {
		if word != "" && word != there[i] {
			if start < pos {
				spans = append(spans, ui.Span{Text: line[start:pos]})
			}
			spans = append(spans, highlightSpan(word, color))
			start = pos + len(word)
		}
		pos += len(word) + 1
	}
	if len(spans) > 0 && start < len(line) {
		spans = append(spans, ui.Span{Text: line[start:]})
	}
	return spans
}
