package desktop_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	files "github.com/sailry/sailry-code/modules/code/files/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	fixtures "github.com/sailry/sailry-harness/sdk/desktop/testing"
)

func TestPendingMenuKeepsDisplayedOperation(t *testing.T) {
	target := fixtures.ResourceTarget{Node: "remote", Project: "project", Worktree: "linked-worktree"}
	data := &fixtures.Data{Projects: []*fixtures.Project{{ID: target.Project, Host: target.Node, Name: "Scoped project"}}, Workspace: &fixtures.Workspace{}}
	project := fixtures.NewProject(target.Worktree, &fixtures.Workspace{Files: &fixtures.FileNode{Name: "Worktree"}}, nil)
	var called string
	pending := []native.WorkspaceOperation{
		{Label: "First.txt", Run: func(*ui.Context) { called = "A" }},
		{Label: "Second.txt", Run: func(*ui.Context) { called = "B" }},
	}
	project.Actions = &fixtures.Actions{Pending: func() []native.WorkspaceOperation { return pending }}
	app := fixtures.NewLive(data, native.Assemble(files.Register))
	app.Hooks.ResourceWorkspace = func(fixtures.ResourceTarget) *native.Project { return project }
	app.Navigate(native.FilesPage)
	app.SetResourceTarget(target)
	tt := ui.NewTester(func() { app.View(ui.Current()) }, 1280, 820)
	defer tt.Close()
	tt.SetLocale("en")
	click := func(label string) {
		t.Helper()
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		row, ok := tt.AccessNamed(label)
		if !ok {
			t.Fatalf("no %q: %v", label, tt.Texts())
		}
		tt.ClickAt(row.Bounds.Center())
		tt.Frame()
	}
	click("Create")
	pending = slices.Delete(pending, 0, 1)
	click("Check result · First.txt")
	if called != "A" {
		t.Fatalf("menu invoked %q instead of the operation it displayed", called)
	}
	click("Create")
	click("Check result · Second.txt")
	if called != "B" {
		t.Fatal("reopened menu retained an obsolete snapshot")
	}
}

func TestFilesPageUsesScopedWorkspaceAndRetainsDraft(t *testing.T) {
	const path = "scoped-note.txt"
	target := fixtures.ResourceTarget{Node: "remote", Project: "project", Worktree: "linked-worktree"}
	data := &fixtures.Data{
		Projects:  []*fixtures.Project{{ID: target.Project, Host: target.Node, Name: "Scoped project"}},
		Workspace: &fixtures.Workspace{},
	}
	workspace := &fixtures.Workspace{Files: &fixtures.FileNode{Name: "Worktree", Children: []*fixtures.FileNode{{Name: path, Path: path}}}}
	project := fixtures.NewProject(target.Worktree, workspace, nil)
	var read string
	project.Actions = &fixtures.Actions{
		OpenManagedFile: func(path string, _ int) { project.FileOpen(path) },
		ReadFile: func(path string) {
			read = path
			if !project.FileLoaded(path) {
				project.SetFile(path, "Saved text\n")
				project.SetFileWritable(path, true)
			}
		},
	}
	assembly := native.Assemble(files.Register)
	if pages := assembly.WorkspacePages; len(pages) != 1 || pages[0].Page != native.FilesPage || pages[0].Resource != native.Files || pages[0].RenderDetails == nil {
		t.Fatalf("the Files module did not declare its own workspace resource: %+v", pages)
	}
	app := fixtures.NewLive(data, assembly)
	app.Hooks.ResourceWorkspace = func(got fixtures.ResourceTarget) *native.Project {
		if got == target {
			return project
		}
		return nil
	}
	app.Navigate(native.FilesPage)
	app.SetResourceTarget(target)
	tester := ui.NewTesterWith(func() { app.View(ui.Current()) }, 1280, 820, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	defer tester.Close()
	tester.SetLocale("en")
	tester.Frame()
	tester.Advance(time.Second)
	tester.Frame()
	row, ok := tester.AccessByRole(ui.RoleTreeItem, path)
	if !ok {
		t.Fatalf("the selected worktree's file is missing: %q", tester.Texts())
	}
	tester.ClickAt(row.Bounds.Center())
	tester.Frame()
	tester.Frame()
	if read != path || project.Files.File() != path || !project.FileLoaded(path) {
		t.Fatalf("opening a file selected %q and read %q", project.Files.File(), read)
	}
	editor, ok := tester.AccessNamed("Code editor")
	if !ok {
		t.Fatalf("the file editor is missing: %q", tester.Texts())
	}
	tester.ClickAt(ui.Point{X: editor.Bounds.X + 120, Y: editor.Bounds.Y + 8})
	tester.Frame()
	tester.Frame()
	tester.Type("X")
	tester.Frame()
	tester.Frame()
	before, dirty := project.FileDraft(path)
	if !dirty || before == "Saved text\n" {
		t.Fatalf("typing left the draft %q, dirty = %v", before, dirty)
	}
	idle := len(tester.Remakes())
	for range 3 {
		app.Notify()
		tester.Frame()
	}
	for _, r := range tester.Remakes()[idle:] {
		if r.Remade() && strings.Contains(r.At, "/files/desktop/") {
			t.Fatalf("unchanged workspace replaced UI: %+v", r)
		}
	}
	app.Navigate(native.ConversationPage)
	app.Notify()
	tester.Frame()
	app.Navigate(native.FilesPage)
	app.Notify()
	tester.Frame()
	if draft, dirty := project.FileDraft(path); !dirty || draft != before || !slices.Equal(project.Unsaved(), []string{path}) {
		t.Fatalf("draft after reopening Files = %q, dirty = %v, unsaved = %v", draft, dirty, project.Unsaved())
	}
	if reads := tester.Untracked(); len(reads) != 0 {
		t.Errorf("untracked reads while editing and reopening Files: %v", reads)
	}
	if sites := tester.StaticEffects(); len(sites) != 0 {
		t.Errorf("static effects while editing and reopening Files: %v", sites)
	}
}
