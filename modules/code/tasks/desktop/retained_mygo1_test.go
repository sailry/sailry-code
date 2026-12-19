//go:build mygo1

package desktop

import (
	"github.com/egoist/mygo/ui"
	"testing"
)

func TestTaskProjectionIsolationAndCleanup(t *testing.T) {
	b := newBoardView()
	var window *ui.Context
	mounted := ui.NewSignal(true)
	var roots, snapshots, history, artifacts, other int
	tt := ui.NewTester(func() {
		roots++
		window = ui.Current()
		ui.Show(mounted, func() {
			projection := b.observe(window)
			detail := projection.detail(7)
			second := projection.detail(8)
			ui.Dynamic(func() { projection.data.read(); snapshots++ })
			ui.Dynamic(func() { detail.history.read(); history++ })
			ui.Dynamic(func() { detail.artifacts.read(); artifacts++ })
			ui.Dynamic(func() { second.history.read(); other++ })
		})
	}, 320, 300)
	defer tt.Close()
	tt.Frame()
	b.changed(boardChange{kind: "history", item: 7})
	tt.Frame()
	if roots != 1 || snapshots != 1 || history != 2 || artifacts != 1 || other != 1 {
		t.Fatalf("unrelated projections reran: roots=%d data=%d history=%d artifacts=%d other=%d", roots, snapshots, history, artifacts, other)
	}
	mounted.Set(false)
	tt.Frame()
	if len(b.updates) != 0 || taskWindows[window] != nil {
		t.Fatal("unmounted projection retained dispatcher or dialog state")
	}
	b.invalidate()
	tt.Frame()
	if snapshots != 1 || history != 2 {
		t.Fatal("unmounted listeners ran")
	}
}
