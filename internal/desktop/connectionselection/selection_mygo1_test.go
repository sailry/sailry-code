//go:build mygo1

package connectionselection

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSelectionTracksIndividualRowsAfterClear(t *testing.T) {
	var selection Selection[string]
	order := []string{"a", "b"}
	var changes int
	tester := ui.NewTester(func() {
		ui.Watch(func() bool { return selection.Has("a") }, func(bool, bool) { changes++ })
	}, 200, 100)
	defer tester.Close()
	tester.Frame()
	selection.Click("b", order, 0)
	tester.Frame()
	if changes != 1 {
		t.Fatalf("selecting b notified the reader of a: %d runs", changes)
	}
	selection.Click("a", order, ui.Cmd)
	tester.Frame()
	selection.Clear()
	tester.Frame()
	selection.Click("a", order, 0)
	tester.Frame()
	if changes != 4 {
		t.Fatalf("reader of a lost updates across Clear: %d runs", changes)
	}
}
