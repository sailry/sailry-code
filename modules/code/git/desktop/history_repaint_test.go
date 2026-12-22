package desktop

import (
	"fmt"
	"image/color"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func TestHistoryKeepsRowsAcrossStatusUpdates(t *testing.T) {
	commits := make([]native.WorkspaceCommit, 100)
	for i := range commits {
		commits[i] = native.WorkspaceCommit{ID: fmt.Sprintf("%010d", i), Message: fmt.Sprintf("subject %d", i), Parents: []string{}}
	}
	pr := viewOf(&native.Project{ID: "test", Data: &native.WorkspaceData{Repo: native.WorkspaceRepository{Commits: commits}}})
	pr.Actions = &Actions{}
	pr.view.side = 700
	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Apply(c, "", theme.Light)
		commits[0].Time = c.Now().Add(-70 * time.Minute)
		ui.Column().Style(s.Size(s.Fill)).Children(func() { pr.history(c, true) })
	}, 700, 320)
	defer tt.Close()
	tt.Frame()
	tt.Frame()
	age := pr.view.historyCache.commits[0].Author
	before := len(tt.Remakes())
	for range 4 {
		pr.changed(gitLog | gitRefs)
		tt.Frame()
	}
	tt.Advance(time.Minute)
	tt.Frame()
	for _, r := range tt.Remakes()[before:] {
		if r.Remade() && strings.Contains(r.At, "/git/desktop/history_view.go:") {
			t.Fatalf("unchanged history replaced: %+v", r)
		}
	}
	before = len(tt.Remakes())
	pr.view.log.Loading = true
	pr.changed(gitLog)
	tt.Frame()
	for _, r := range tt.Remakes()[before:] {
		if r.Remade() && r.Retired >= len(commits) {
			t.Fatalf("loading the next page replaced history: %+v", r)
		}
	}
	tt.Advance(49 * time.Minute)
	tt.Frame()
	if got := pr.view.historyCache.commits[0].Author; got == age {
		t.Fatalf("commit age did not advance at two hours: %q", got)
	}
	commits[0].Message = "edited"
	pr.changed(gitLog)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleListItem, "edited"); !ok {
		t.Fatal("changed commit was not shown")
	}
}

func TestHistoryGraphUsesItsOwnViewport(t *testing.T) {
	pr := viewOf(&native.Project{ID: "test", Data: &native.WorkspaceData{Repo: native.WorkspaceRepository{
		Commits: []native.WorkspaceCommit{{ID: "0123456789", Message: "first", Parents: []string{}}},
	}}})
	pr.view.side = 230
	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Apply(c, "", theme.Light)
		ui.Column().Style(s.Size(s.Fill)).Children(func() { pr.history(c, true) })
	}, 260, 320)
	defer tt.Close()
	tt.Frame()
	tt.Frame()
	if pr.view.historyCache.wide {
		t.Fatal("narrow history shows wide metadata")
	}
	tt.Resize(960, 320)
	tt.Frame()
	tt.Frame()
	if !pr.view.historyCache.wide || pr.view.side != 230 {
		t.Fatal("independent history did not respond to its viewport")
	}
}

func TestGitGraphRepaintsBothRowsOnSelectionChange(t *testing.T) {
	commits := []native.WorkspaceCommit{
		{ID: "0123456789", Message: "first", Parents: []string{"abcdef0123"}},
		{ID: "abcdef0123", Message: "second", Parents: []string{}},
	}
	pr := viewOf(&native.Project{ID: "test", Data: &native.WorkspaceData{Repo: native.WorkspaceRepository{Commits: commits}}})
	pr.view.side = 420
	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Apply(c, "", theme.System)
		ui.Column().Style(s.Size(s.Fill)).Children(func() { pr.history(c, true) })
	}, 420, 320)
	t.Cleanup(tt.Close)
	tt.Frame()
	var rows [2]ui.Rect
	for i, commit := range commits {
		n, ok := tt.AccessByRole(ui.RoleListItem, commit.Message)
		if !ok || n.Bounds.W <= 0 || n.Bounds.H <= 0 {
			t.Fatalf("missing row %q: %+v", commit.Message, n)
		}
		rows[i] = n.Bounds
	}
	// Sample empty space between the short subjects and their hashes. Move
	// away before sampling: neither row should be drawing its hover fill.
	pixels := func() [2]color.RGBA {
		tt.MoveTo(ui.Point{X: 200, Y: 300})
		tt.Frame()
		img := tt.Image()
		var colors [2]color.RGBA
		for i, r := range rows {
			colors[i] = img.RGBAAt(int(r.X+r.W/2), int(r.Y+r.H/2))
		}
		return colors
	}
	before := pixels()
	click := func(r ui.Rect) {
		tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		tt.Frame()
	}
	click(rows[0])
	first := pixels()
	click(rows[1])
	second := pixels()
	if first[0] == before[0] || first[1] != before[1] || second[0] != before[0] || second[1] == before[1] {
		t.Fatalf("selection fill did not move: before=%v first=%v second=%v", before, first, second)
	}
	tt.SetDark(true)
	dark := pixels()
	tt.SetDark(false)
	light := pixels()
	if dark[1] == second[1] || dark[1] == dark[0] || light != second {
		t.Fatalf("selection did not track theme: light=%v dark=%v restored=%v", second, dark, light)
	}
}
