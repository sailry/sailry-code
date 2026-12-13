package viewport

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

var SearchIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"><circle cx="10" cy="10" r="7"/><path d="m15 15 6 6"/></svg>`))

func ClearSearch(c *ui.Context, disabled bool, clear func()) {
	ui.Box(c.Key("clear-search")).Size(44, 44).Shrink(0).Center().Role(ui.RoleButton).Label(i18n.T("common_clear_search")).Disabled(disabled).KeepFocus().OnClick(clear).Children(func() {
		ui.Icon(c, closeMark).Size(18, 18).TextColor(c.Theme().TextMuted)
	})
}

// TextSearch retains normalized text for the lifetime of the open search. Reuse
// unchanged rows across keystrokes and frames, including while a reply grows.
type TextSearch struct {
	query string
	rows  []searchRow
	bytes int
}

type searchRow struct {
	title, body, folded, query string
	hit                        bool
}

func SearchFor(owner ui.Element, query string, count int) *TextSearch {
	cache := ui.Local(owner, "search", func() TextSearch { return TextSearch{} })
	cache.Prepare(query, count)
	return cache
}

func (s *TextSearch) Query() string { return s.query }

func (s *TextSearch) Prepare(query string, count int) {
	s.query = strings.ToLower(strings.TrimSpace(query))
	if s.query == "" {
		*s = TextSearch{}
		return
	}
	if count < len(s.rows) {
		for _, row := range s.rows[count:] {
			s.bytes -= len(row.folded)
		}
		s.rows = slices.Delete(s.rows, count, len(s.rows))
	}
	s.rows = slices.Grow(s.rows, count-len(s.rows))[:count]
}

func (s *TextSearch) Matches(i int, title, body string) bool {
	if s == nil || s.query == "" {
		return true
	}
	row := &s.rows[i]
	if row.title != title || row.body != body {
		s.bytes -= len(row.folded)
		*row = searchRow{title: title, body: body}
	}
	if row.query != s.query {
		folded := row.folded
		if folded == "" {
			folded = body
			if title != "" {
				folded = title + " " + body
			}
			folded = strings.ToLower(folded)
			if s.bytes+len(folded) <= 4<<20 {
				row.folded = folded
				s.bytes += len(folded)
			}
		}
		row.query, row.hit = s.query, strings.Contains(folded, s.query)
	}
	return row.hit
}

type filteredSnapshot[T any] struct {
	first   *T
	size    int
	query   string
	matches []T
}

// FilterSnapshot avoids walking the catalog on scroll and animation frames.
// Use only with immutable snapshots replaced as a whole on refresh. Live
// messages and editable rows must keep using TextSearch.Matches directly.
func FilterSnapshot[T any](owner ui.Element, filter *TextSearch, all []T, matches func(int, T) bool) []T {
	result := ui.Local(owner, "filtered", func() filteredSnapshot[T] { return filteredSnapshot[T]{} })
	if len(all) == 0 || filter.Query() == "" {
		*result = filteredSnapshot[T]{}
		return all
	}
	if result.first != &all[0] || result.size != len(all) || result.query != filter.Query() {
		result.first, result.size, result.query = &all[0], len(all), filter.Query()
		clear(result.matches)
		result.matches = result.matches[:0]
		for i, item := range all {
			if matches(i, item) {
				result.matches = append(result.matches, item)
			}
		}
	}
	return result.matches
}
