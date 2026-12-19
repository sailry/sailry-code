package document

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

func (f Format) LimitMessage() string {
	return i18n.With("file_preview_limit", "limit", strconv.FormatInt(f.Limit()>>10, 10))
}

func toggleTitle(source bool) string {
	if source {
		return i18n.T("file_preview")
	}
	return i18n.T("file_source")
}

// SplitSource bounds shaping cost for long lines (including minified HTML).
// Continuations have no line number. Editing and export use the original text.
func SplitSource(s string) ([]string, []int) {
	var lines []string
	var numbers []int
	n := 0
	for line := range strings.SplitSeq(s, "\n") {
		n++
		label := n
		for len(line) > 1024 {
			i := 1024
			for i > 0 && !utf8.RuneStart(line[i]) {
				i--
			}
			if i == 0 {
				i = 1024
			}
			lines = append(lines, line[:i])
			numbers = append(numbers, label)
			label = 0
			line = line[i:]
		}
		lines = append(lines, line)
		numbers = append(numbers, label)
	}
	return lines, numbers
}
