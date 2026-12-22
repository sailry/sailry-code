package resources

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func TestGitChangeProjections(t *testing.T) {
	entry := object{
		"path": "pkg/test.go", "staged": "added", "unstaged": "modified",
		"diff":          object{"additions": 25, "deletions": 1},
		"staged_diff":   object{"additions": json.Number("23"), "deletions": 0},
		"unstaged_diff": object{"additions": 2, "deletions": json.Number("1")},
	}
	v := &View{}
	v.setStatus(object{"entries": []any{entry}})
	if len(v.unstaged) != 1 || len(v.staged) != 1 {
		t.Fatal("partially staged file missing from one side")
	}
	if plus, minus := gitChangeStats(v.unstaged[0], "unstaged"); plus != 2 || minus != 1 {
		t.Fatalf("unstaged %d %d", plus, minus)
	}
	if plus, minus := gitChangeStats(v.staged[0], "staged"); plus != 23 || minus != 0 {
		t.Fatalf("staged %d %d", plus, minus)
	}
	delete(entry, "staged_diff")
	if plus, minus := gitChangeStats(entry, "staged"); plus != 0 || minus != 0 {
		t.Fatal("aggregate counts attributed to one side")
	}
	delete(entry, "unstaged")
	if plus, minus := gitChangeStats(entry, "staged"); plus != 25 || minus != 1 {
		t.Fatal("lost single-side aggregate counts")
	}
	entry["diff"].(object)["truncated"] = true
	if plus, minus := gitChangeStats(entry, "staged"); plus != 0 || minus != 0 {
		t.Fatal("partial counts treated as complete")
	}
}

func TestGitPatchProjection(t *testing.T) {
	const hunk = "@@ -1 +1 @@\n-old file\n+new file\n"
	header := "diff --git a/example b/example\nindex e69de29..b6fc4c6 100644\n--- a/example\n+++ b/example\n"
	if patchBody(header+hunk) != hunk {
		t.Fatal("diff header leaked into ordinary hunk")
	}
	mode := "diff --git a/example b/example\nold mode 100644\nnew mode 100755\n"
	if patchBody(mode+hunk) != mode+hunk {
		t.Fatal("semantic metadata removed")
	}
	const line = "  read  data  from  v2"
	var out strings.Builder
	highlighted := 0
	for _, span := range changedWords(line, "  read  data  from  v1", ui.LightTheme().Accent) {
		out.WriteString(span.Text)
		if highlightedSpan(span) {
			highlighted++
		}
	}
	if out.String() != line || highlighted != 1 {
		t.Fatalf("substitution changed source or marked wrong words: %q, %d", out.String(), highlighted)
	}
}

func TestGitPreviewLifecycle(t *testing.T) {
	scope := object{"id": "atlas", "sample": object{}}
	openPage := func() *View {
		view := New(t.Context(), nil, scope, "git", nil, func() {})
		t.Cleanup(view.Close)
		return view
	}
	v := openPage()
	if len(v.unstaged) != 2 || len(v.staged) != 1 {
		t.Fatal("invalid initial change groups")
	}
	v.change("README.md", "unstaged")
	v.stage()
	v.Back()
	if v.diff == nil || len(v.staged) != 1 {
		t.Fatal("cancelled stage changed status")
	}
	v.stage()
	accept(t, v)
	if len(v.staged) != 2 || v.diff != nil {
		t.Fatal("staging lost status")
	}
	v.message = "Updated tests"
	v.reviewCommit()
	if v.menu != "gitCommit" || v.review == nil {
		t.Fatal("no staged-file review")
	}
	v.Back()
	if v.message == "" || len(v.staged) != 2 || v.review != nil {
		t.Fatal("cancel discarded pending changes")
	}
	v.commitStaged()
	accept(t, v)
	v2 := openPage()
	if len(v2.unstaged) != 1 || len(v2.staged) != 0 {
		t.Fatal("commit included unstaged files or failed to persist")
	}
	v2.selectTab(1)
	v2.openCommit(wire.Objects(v2.history, "entries")[0])
	if files := wire.Objects(v2.commit, "files"); len(files) != 2 || len(v2.lines) == 0 {
		t.Fatal("missing committed file patches")
	}
	v2.Back()
	v2.selectTab(3)
	v2.message = "Unfinished draft"
	v2.switchTree("login")
	if v2.tab != 3 || v2.branchName() != "fix/login" || len(v2.unstaged) > 0 || v2.message != "" {
		t.Fatal("tree selection leaked changes or reset the active tab")
	}
	v2.newBranch = "fix/keyboard"
	v2.createWorktree()
	accept(t, v2)
	if len(v2.trees) != 3 || v2.tree != "login" {
		t.Fatal("managed worktree was not registered")
	}
	v2.switchTree("root")
	if len(v2.unstaged) != 1 || v2.message != "Unfinished draft" {
		t.Fatal("changing worktrees discarded changes or the draft")
	}
}

func gitTap(t *testing.T, screen *resourceTester) func(testRole, string) {
	return func(role testRole, label string) {
		t.Helper()
		control, ok := screen.AccessByRole(role, label)
		if !ok || control.Disabled {
			t.Fatalf("missing %s in %v", label, screen.Texts())
		}
		b := control.Bounds
		screen.ClickAt(b.X+b.W/2, b.Y+b.H/2)
		screen.Frame()
		screen.Advance(300 * time.Millisecond)
		screen.Frame()
	}
}

func TestGitMobileDrawerAndKeyboard(t *testing.T) {
	v := New(t.Context(), nil, object{"id": "atlas", "sample": object{}}, "git", nil, func() {})
	defer v.Close()
	screen := newTester(t, v, 390, 844)
	screen.SetInsets(48, 0, 34, 0)
	settle := func() { screen.Frame(); screen.Advance(300 * time.Millisecond); screen.Frame() }
	settle()
	if a, ok := screen.AccessByRole(ui.RoleTab, "Changes"); !ok || !a.Selected || a.Bounds.H < 44 {
		t.Fatalf("selected Git tab target: %+v", a)
	}
	if a, ok := screen.AccessByRole(ui.RoleButton, v.branchName()); !ok || a.Offscreen || a.Bounds.H < 44 {
		t.Fatalf("branch target: %+v", a)
	}
	tap := gitTap(t, screen)
	tap(ui.RoleTextField, "Commit message")
	screen.Type("fix")
	screen.SetInsets(48, 0, 316, 0)
	settle()
	editor, ok := screen.AccessByRole(ui.RoleTextField, "Commit message")
	if !ok || editor.Bounds.Y+editor.Bounds.H > 844-316 {
		t.Fatalf("keyboard covered editor: %v", editor)
	}
	screen.Compose("zu", 2)
	settle()
	tap(ui.RoleButton, "Commit staged changes")
	if v.review != nil || v.ask != nil {
		t.Fatal("uncommitted IME composition submitted")
	}
	screen.Compose("", 0)
	screen.Advance(5 * time.Second)
	screen.SetInsets(32, 0, 20, 0)
	screen.SetSize(320, 600)
	screen.SetDark(true)
	v.change("README.md", "unstaged")
	v.publish()
	settle()
	for _, label := range []string{"Stage file", "View source"} {
		button, ok := screen.AccessByRole(ui.RoleButton, label)
		b := button.Bounds
		if !ok || b.X < 0 || b.X+b.W > 320 || b.Y+b.H > 580 || b.H < 44 {
			t.Fatalf("unreachable %s: %v", label, b)
		}
	}
	// In landscape both the end of the patch and the next-file control
	// must remain reachable above the fixed actions.
	screen.SetSize(640, 320)
	screen.SetInsets(20, 0, 20, 0)
	settle()
	screen.Scroll(290, 182, 0, 440)
	settle()
	next, ok := screen.AccessByRole(ui.RoleButton, "internal/auth/login.go")
	if !ok || next.Bounds.Y < 100 || next.Bounds.Y+next.Bounds.H > 240 {
		t.Fatalf("landscape diff cannot reach next file: %v", next)
	}
	tap(ui.RoleButton, "View source")
	if v.file == nil || v.canEdit() || !v.Back() || v.diff == nil {
		t.Fatalf("source should be read-only and return to the diff, file=%v diff=%v editable=%t texts=%v", v.file != nil, v.diff != nil, v.canEdit(), screen.Texts())
	}
	if !v.Back() || v.detailOpen() || v.message == "" {
		t.Fatal("closing a diff lost the commit draft")
	}
}

func TestGitMobileCommitFilesAndBranches(t *testing.T) {
	v := New(t.Context(), nil, object{"id": "atlas", "sample": object{}}, "git", nil, func() {})
	defer v.Close()
	v.change("README.md", "unstaged")
	v.stage()
	accept(t, v)
	v.message = "Add tests and instructions"
	screen := newTester(t, v, 390, 844)
	screen.SetInsets(48, 0, 34, 0)
	screen.Frame()
	tap := gitTap(t, screen)
	tap(ui.RoleButton, "Commit staged changes")
	tap(ui.RoleButton, "Confirm commit")
	tap(ui.RoleTab, "History")
	tap(ui.RoleButton, "Add tests and instructions")
	tap(ui.RoleButton, "Changed files")
	tap(ui.RoleButton, "internal/auth/login_test.go")
	if v.commit == nil || v.diff["path"] != "internal/auth/login_test.go" || v.additions != strings.Count(loginTest, "\n") {
		t.Fatal("selected patch did not replace the first commit preview")
	}
	tap(ui.RoleButton, "Close")
	tap(ui.RoleButton, "Close")
	tap(ui.RoleTab, "Branches")
	tap(ui.RoleButton, "origin/main")
	tap(ui.RoleButton, "Refresh")
	tap(ui.RoleButton, "Create branch")
	tap(ui.RoleTextField, "Branch name")
	screen.Type("fix/tests")
	screen.Frame()
	tap(ui.RoleButton, "Create branch")
	tap(ui.RoleButton, "Confirm")
	tap(ui.RoleButton, "fix/tests")
	tap(ui.RoleButton, "Switch branch")
	tap(ui.RoleButton, "Switch branch")
	if v.branchName() != "fix/tests" || v.detailOpen() || v.tab != 2 {
		t.Fatal("switching a new local branch lost the active tab")
	}
}

func TestGitActionSheetsKeepLastRowAboveSafeInset(t *testing.T) {
	for _, size := range [][3]float32{{390, 844, 34}, {320, 615, 22}, {430, 920, 34}} {
		v := New(t.Context(), nil, object{"id": "atlas", "sample": object{}}, "git", nil, func() {})
		t.Cleanup(v.Close)
		tt := newTester(t, v, int(size[0]), int(size[1]))
		tt.SetInsets(48, 0, size[2], 0)
		tt.Frame()
		tap := gitTap(t, tt)
		visible := func(label string) {
			t.Helper()
			el, ok := tt.AccessByRole(ui.RoleButton, label)
			b := el.Bounds
			if !ok || b.H < 55 || b.Y+b.H > size[1]-size[2] {
				t.Fatalf("clipped %s at %v: %v", label, size, b)
			}
		}
		tap(ui.RoleButton, "More")
		visible("Push")
		tap(ui.RoleButton, "Close")
		tap(ui.RoleTab, "Branches")
		tap(ui.RoleButton, "fix/login")
		visible("Delete branch")
	}
}

func TestGitWorktreesRetainListOnReselection(t *testing.T) {
	v := New(t.Context(), nil, object{"id": "atlas", "sample": object{}}, "git", nil, func() {})
	defer v.Close()
	for i := range 32 {
		id := fmt.Sprintf("branch-%02d", i)
		v.trees = append(v.trees, object{"id": "tree-" + id, "path": "/fixture/" + id, "project": v.project})
	}
	screen := newTester(t, v, 390, 650)
	screen.SetReduceMotion(true)
	screen.Frame()
	tap := gitTap(t, screen)
	tab := i18n.T("git_trees")
	tap(ui.RoleTab, tab)
	position := v.list.scroll()
	position.ScrollTo(0, 640)
	screen.Frame()
	screen.Advance(time.Second)
	screen.Frame()
	anchor, ok := screen.Find("branch-10")
	if !ok || anchor.Y > 650 || anchor.Y < 0 {
		t.Fatalf("missing scrolled worktree: %v %v", anchor, screen.Texts())
	}
	before := screen.Stats().Made
	for range 3 {
		v.publish()
		screen.Frame()
	}
	if screen.Stats().Made != before {
		t.Fatal("unrelated publication remounted worktrees")
	}
	tap(ui.RoleTab, tab)
	if next, ok := screen.Find("branch-10"); !ok || next != anchor || v.list.position != position || screen.Stats().Made != before {
		t.Fatalf("active worktree tab recreated %d nodes and moved %v to %v", screen.Stats().Made-before, anchor, next)
	}
	tap(ui.RoleTab, i18n.T("git_changes"))
	if !screen.HasText("README.md") {
		t.Fatal("tab switch did not show changes")
	}
	checkBindings(t, screen.Tester)
}
