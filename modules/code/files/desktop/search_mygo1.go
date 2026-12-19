//go:build mygo1

package desktop

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

type fileSearch struct {
	query      native.FileSearchQuery
	result     *native.FileSearchResult
	running    bool
	generation uint64
}

func (t *fileTree) resetSearch() {
	defer t.publish()
	t.search.generation++
	t.search.running, t.search.result = false, nil
	if t.project.Actions != nil && t.project.Actions.CancelSearch != nil {
		t.project.Actions.CancelSearch()
	}
}

func (t *fileTree) toggleSearch() {
	t.searchOpen = !t.searchOpen
	if t.searchOpen {
		t.publish()
	} else {
		t.resetSearch()
	}
}

func (t *fileTree) runSearch() {
	t.resetSearch()
	if strings.TrimSpace(t.search.query.Query) == "" || t.project.Actions == nil || t.project.Actions.Search == nil {
		return
	}
	generation := t.search.generation
	t.search.running = true
	t.publish()
	t.project.Actions.Search(t.search.query, func(result native.FileSearchResult) {
		if generation == t.search.generation {
			t.search.running, t.search.result = false, &result
			t.publish()
		}
	})
}

func (t *fileTree) renderSearch(c *ui.Context) {
	query := &t.search.query
	running := ui.NewSignal(t.search.running)
	results := ui.NewSignal(t.search.result)
	t.listen(func() { running.Set(t.search.running); results.Set(t.search.result) })
	ui.Column().Key("search-fields").Style(s.Padding(8), s.Gap(8)).Children(func() {
		for _, field := range []struct {
			key   string
			value *string
		}{{"file_search_query", &query.Query}, {"file_search_filter", &query.Filter}} {
			value := ui.NewSignal(*field.value)
			t.listen(func() { value.Set(*field.value) })
			label := func() string { return i18n.T(c, field.key) }
			ui.TextInput(value).Placeholder(label).OnChange(func() {
				*field.value = value.Peek()
				t.resetSearch()
			}).OnSubmit(t.runSearch).Key(field.key).Label(label).Style(s.Width(s.Fill))
		}
		ui.Row().Key("search-controls").Style(s.Gap(4)).Children(func() {
			for _, toggle := range []struct {
				key, text string
				value     *bool
			}{{"file_search_case", "Aa", &query.CaseSensitive}, {"file_search_regex", ".*", &query.Regex}} {
				selected := ui.NewSignal(*toggle.value)
				t.listen(func() { selected.Set(*toggle.value) })
				ui.DynamicOn(selected.Get, func(on bool) {
					tip := i18n.T(c, toggle.key)
					b := controls.Ghost(c, tip, on).Key(toggle.key).Style(s.Height(28), s.PaddingX(8)).Children(func() {
						ui.Text(toggle.text).Style(s.FontSize(controls.RowFont))
					}).OnClick(func() {
						*toggle.value = !*toggle.value
						t.resetSearch()
					})
					controls.Tooltip(c, b, tip)
				})
			}
			ui.Spacer()
			ui.DynamicOn(running.Get, func(busy bool) {
				icon, label, run := icons.FileSearch, "file_search", t.runSearch
				if busy {
					icon, label, run = icons.CloseFileSearch, "settings_cancel", t.resetSearch
				}
				controls.IconButton(c, icon, i18n.T(c, label), 28, false).Key("run").OnClick(run)
			})
		})
	})
	muted := s.TextColor(func() s.Color { return theme.MutedForeground(c) })
	ui.Show(running, func() {
		ui.Row().Key("running").Style(s.PaddingX(12), s.Gap(8), s.Align(s.Center)).Children(func() {
			controls.Loader(c, 12)
			ui.Text(func() string { return i18n.T(c, "file_search_running") }).Style(s.FontSize(controls.CaptionFont), muted)
		})
	}, func() {
		ui.Show(func() bool { r := results.Get(); return r != nil && r.Partial }, func() {
			ui.Text(func() string { return i18n.T(c, "file_search_partial") }).Style(s.FontSize(controls.CaptionFont), s.PaddingX(12), muted)
		})
	})
	ui.ScrollView().Key("search-results").Style(s.Grow(1), s.MinHeight(0), s.Padding(8)).Children(func() {
		ui.DynamicOn(results.Get, func(r *native.FileSearchResult) {
			switch {
			case r == nil:
				return
			case r.Failed:
				controls.Result(c, controls.ResultProps{Icon: icons.Close, Title: i18n.T(c, "activity_failed")}).Style(s.Grow(1), s.Justify(s.Center))
				return
			case len(r.Matches) == 0:
				controls.Result(c, controls.ResultProps{Icon: icons.FileSearch, Title: i18n.T(c, "file_search_empty")}).Style(s.Grow(1), s.Justify(s.Center))
				return
			}
			for index, match := range r.Matches {
				label := fmt.Sprintf("%s:%d", match.Path, match.Line)
				controls.Ghost(c, label, false).Key(index).Style(s.Width(s.Fill), s.Padding(6, 8), s.Justify(s.Start)).Children(func() {
					ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(controls.TitleGap)).Children(func() {
						ui.Text(label).Style(s.FontSize(controls.RowFont), s.FontFeatures("tnum"), s.SingleLine(true), s.Ellipsis("…"))
						ui.Text(match.Text).Style(s.FontSize(controls.CaptionFont), s.Font("monospace"), s.SingleLine(true), s.Ellipsis("…"), muted)
					})
				}).OnClick(func() {
					if a := t.project.Actions; a != nil && a.OpenManagedFile != nil {
						a.OpenManagedFile(match.Path, match.Line)
						t.publish()
					}
				})
			}
		})
	})
}
