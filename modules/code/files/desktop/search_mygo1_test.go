//go:build mygo1

package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	fixtures "github.com/sailry/sailry-harness/sdk/desktop/testing"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func TestSearchRetainsInputAndRejectsLateResults(t *testing.T) {
	var requests []native.FileSearchQuery
	var replies []func(native.FileSearchResult)
	var canceled int
	project := fixtures.NewProject("fixture", exampleTree(), &fixtures.Actions{
		Search: func(q native.FileSearchQuery, reply func(native.FileSearchResult)) {
			requests = append(requests, q)
			replies = append(replies, reply)
		},
		CancelSearch: func() { canceled++ },
	})
	tree := treeFor(project)
	shown := ui.NewSignal(false)
	var c *ui.Context
	window := ui.NewTester(func() {
		c = ui.Current()
		theme.Apply(c, "", theme.Light)
		ui.Show(shown, func() { renderTree(project, c, true, project.Files.Show) })
	}, 480, 680)
	defer window.Close()
	window.SetLocale("en")
	shown.Set(true)
	window.Frame()
	click := func(role ui.AccessRole, key string) {
		t.Helper()
		control, ok := window.AccessByRole(role, i18n.In("en", key))
		if !ok {
			t.Fatalf("no %s: %q", key, window.Texts())
		}
		window.ClickAt(control.Bounds.Center())
	}
	click(ui.RoleButton, "file_search")
	click(ui.RoleTextField, "file_search_query")
	window.Type("one")
	window.Key(0, ui.KeyEnter)
	if len(replies) != 1 || requests[0].Query != "one" || !tree.search.running {
		t.Fatalf("first search: %+v", requests)
	}
	window.Type("2")
	window.Key(0, ui.KeyEnter)
	if len(replies) != 2 || requests[1].Query != "one2" {
		t.Fatalf("input lost focus or text after submit: %+v", requests)
	}
	c.Post(func() { replies[0](native.FileSearchResult{Failed: true}) })
	window.Frame()
	if !tree.search.running || tree.search.result != nil {
		t.Fatal("an obsolete result replaced the running search")
	}
	c.Post(func() { replies[1](native.FileSearchResult{Partial: true}) })
	window.Frame()
	if tree.search.running || !window.HasText(i18n.In("en", "file_search_partial")) {
		t.Fatal("the current search did not publish its result")
	}
	window.Key(0, ui.KeyEnter)
	if len(replies) != 3 {
		t.Fatal("a search result replaced the focused input")
	}
	before := canceled
	shown.Set(false)
	window.Frame()
	if len(tree.listeners) != 0 || tree.mounts != 0 || canceled != before+1 {
		t.Fatalf("closed search retained listeners=%d, mounts=%d, cancels=%d", len(tree.listeners), tree.mounts, canceled-before)
	}
	c.Post(func() { replies[2](native.FileSearchResult{Partial: true}) })
	window.Frame()
	if tree.search.running || tree.search.result != nil {
		t.Fatal("an unmounted search accepted its result")
	}
}
