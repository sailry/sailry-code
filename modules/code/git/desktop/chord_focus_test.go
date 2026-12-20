package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

func TestGitChordStopsAtFocusBoundary(t *testing.T) {
	pr := viewOf(&native.Project{ID: "test", Data: &native.WorkspaceData{}})
	var actions []string
	pr.Actions = &Actions{Git: func(_ *ui.Context, action GitAction) { actions = append(actions, action.Kind) }}
	pr.SetGitState(GitState{Known: true, Kind: "repository", Head: true})
	tt := ui.NewTester(func() {
		scope := ui.Column()
		pr.GitKeys(ui.Current(), scope)
		scope.Children(func() { ui.Button("Git action") })
		ui.TextInput(ui.NewSignal("")).Label("Outside Git")
	}, 400, 240)
	t.Cleanup(tt.Close)
	tt.Frame()
	focus := func(name string) {
		t.Helper()
		if err := tt.Focus(name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	focus("Git action")
	tt.Key(ui.Ctrl, ui.KeyG)
	if !pr.view.chord {
		t.Fatal("prefix was not armed")
	}
	focus("Outside Git")
	tt.Key(0, ui.KeyLeft)
	focus("Git action")
	tt.Key(ui.Shift, ui.KeyDown)
	if len(actions) != 0 {
		t.Fatalf("unrelated Shift+Down dispatched %v", actions)
	}
	tt.Key(ui.Ctrl, ui.KeyG)
	tt.Key(ui.Shift, ui.KeyDown)
	if len(actions) != 1 || actions[0] != "git_pull_rebase" {
		t.Fatalf("in-scope chord dispatched %v", actions)
	}
}
