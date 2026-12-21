package desktop

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	fixtures "github.com/sailry/sailry-harness/sdk/desktop/testing"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func TestChangeTreeCursor(t *testing.T) {
	const path = "internal/middleware/ratelimit.go"
	pr := viewOf(fixtures.PreviewProject(false))
	pr.Data.Changes = []native.WorkspaceChange{{Path: path, Unstaged: "M", Added: 13, Removed: 3}}
	pr.Git.Show(path)
	var actions []GitAction
	pr.Actions = &Actions{Git: func(_ *ui.Context, a GitAction) { actions = append(actions, a) }}
	pr.SetGitState(GitState{Known: true, Kind: "repository", Head: true})
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		theme.Apply(c, "", theme.System)
		ui.Column().Style(s.Size(s.Fill), s.Background(func() s.Color { return theme.Of(c).Background })).Children(func() {
			// Composite reference fills over the same surface as the tree.
			ui.Row().Style(s.Height(10)).Children(func() {
				ui.Box().Style(s.Size(10), s.Background(func() s.Color { return theme.Of(c).SidebarItem(true, false) }))
				ui.Box().Style(s.Size(10), s.Background(func() s.Color { return theme.Of(c).SidebarItem(false, true) }))
			})
			pr.GitRepository(c, true, true, pr.Git.Show, nil)
		})
	}, 386, 480, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceTransparency: true}})
	defer tt.Close()
	tt.SetScale(2)
	tt.SetLocale("en")
	tt.Frame()
	row := func(name string) ui.Rect {
		t.Helper()
		r, ok := tt.AccessByRole(ui.RoleTreeItem, name)
		if !ok {
			t.Fatalf("missing %s: %q", name, tt.Texts())
		}
		return r.Bounds
	}
	// Centers of the two swatches and the bare surface at 2x scale.
	const openX, neutralX, bareX = 10, 30, 50
	for _, dark := range []bool{true, false} {
		tt.SetDark(dark)
		tt.Frame()
		folder := row("middleware")
		check := func(state string, name string, x int) {
			t.Helper()
			b := row(name)
			img := tt.Image()
			got, want := img.RGBAAt(int(2*(b.X+5)), int(2*b.Center().Y)), img.RGBAAt(x, 10)
			if got != want {
				t.Errorf("dark=%t %s %s: fill %v, want %v", dark, state, name, got, want)
			}
		}
		tt.MoveTo(folder.Center())
		tt.Frame()
		check("hover", "middleware", neutralX)
		clickRole(t, tt, ui.RoleTreeItem, "middleware", 0)
		if _, ok := tt.AccessByRole(ui.RoleTreeItem, "ratelimit.go"); ok {
			t.Fatal("folder did not collapse")
		}
		clickRole(t, tt, ui.RoleTreeItem, "middleware", 0)
		tt.MoveTo(ui.Point{X: 100, Y: 5})
		tt.Frame()
		if r, ok := tt.AccessByRole(ui.RoleTreeItem, "middleware"); !ok || !r.Selected || !r.Expanded || pr.Git.Change() != path {
			t.Fatalf("cursor did not stay on the expanded folder with %s open: %+v", path, r)
		}
		check("folder cursor", "middleware", neutralX)
		check("open file", "ratelimit.go", openX)
		if dark {
			shot(t, tt, "git-tree-cursor")
		} else {
			shot(t, tt, "git-tree-cursor-light")
		}
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		check("file cursor", "ratelimit.go", openX)
		check("after move", "middleware", bareX)
		tt.Key(0, ui.KeyUp)
		tt.Frame()
		check("keyboard", "middleware", neutralX)
		tt.Key(0, ui.KeyUp)
		tt.Key(0, ui.KeyUp)
		tt.Frame()
		check("group cursor", en("git_tracked"), neutralX)
		tt.Key(0, ui.KeyDown)
		tt.Key(0, ui.KeyDown)
		tt.Key(0, ui.KeyDown)
		tt.Frame()
	}
	folder := row("middleware")
	tt.ClickAt(ui.Point{X: folder.X + folder.W - gitRowInset - 8, Y: folder.Center().Y})
	tt.Frame()
	if len(actions) != 1 || actions[0].Kind != "git_stage" || len(actions[0].Paths) != 1 || actions[0].Paths[0] != path || row("ratelimit.go").H == 0 {
		t.Fatalf("folder checkbox did not stage just the visible change: %v", actions)
	}
	if reads := tt.Untracked(); len(reads) > 0 {
		t.Errorf("untracked reads: %v", reads)
	}
}
