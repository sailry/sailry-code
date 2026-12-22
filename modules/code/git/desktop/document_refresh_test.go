package desktop

import (
	"context"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/codecmd"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestSingleDiffRetainedAcrossInspection(t *testing.T) {
	const path = "a.go"
	p := repositoryFor(t, &native.WorkspaceData{})
	t.Cleanup(p.release)
	p.Git.Show(path)
	status := protocol.GitStatus{Kind: protocol.RepositoryKindReady, Entries: []protocol.GitEntry{{Path: path}, {Path: "b.go"}}}
	p.projectStatus(status)
	p.host.PublishStatus = func(protocol.GitStatus, bool) {}
	type reply = func(*ui.Context, protocol.Output, error)
	reads := map[string]reply{}
	p.host.Read = func(_ context.Context, command protocol.Command, done reply) {
		_, op, _ := codecmd.ActionOf(command)
		reads[op] = done
	}
	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Apply(c, "", theme.Light)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { p.document(c, p.Git.Change, func() bool { return false }) })
	}, 1024, 620)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	finish := func(op string, out any) {
		t.Helper()
		callback := reads[op]
		if callback == nil {
			t.Fatalf("missing %s read", op)
		}
		delete(reads, op)
		callback(nil, reviewResult(t, out), nil)
		tt.Frame()
	}
	diff := protocol.GitDiff{Path: path, Scope: protocol.GitDiffScopeAll, Text: "@@ -1 +1 @@\n-before\n+after\n"}
	finish("read_git_diff", diff)
	tt.Frame()
	before := p.bindings().patches[path]
	if before == nil {
		t.Fatal("missing patch subscription")
	}
	same := func(stage string, made int) {
		t.Helper()
		if delta := int(tt.Stats().Made) - made; delta != 0 || p.bindings().patches[path] != before {
			t.Errorf("%s remounted the unchanged diff: %d new nodes", stage, delta)
		}
	}
	made := func() int { return int(tt.Stats().Made) }
	n := made()
	p.GitSelectionChanged()
	tt.Frame()
	same("reselection", n)
	n = made()
	p.readGit()
	tt.Frame()
	same("inspection", n)
	status.Entries[1].Diff.Additions = 42
	n = made()
	finish("inspect_git", status)
	same("sibling status", n)
	n = made()
	finish("read_git_diff", diff)
	same("same patch", n)
	p.readGit()
	tt.Frame()
	diff.Text = "@@ -1 +1 @@\n-before\n+other\n"
	n = made()
	finish("read_git_diff", diff)
	if made() == n {
		t.Error("new patch text did not reach the editor")
	}
	finish("inspect_git", status)
	p.readGit()
	tt.Frame()
	diff.Text, diff.Binary = "", true
	finish("read_git_diff", diff)
	binary := i18n.In("en", "git_diff_binary")
	if !tt.HasText(binary) {
		t.Fatalf("binary patch was not shown: %v", tt.Texts())
	}
	finish("inspect_git", status)
	n = made()
	p.readGit()
	tt.Frame()
	finish("inspect_git", status)
	same("binary status awaiting patch", n)
	if !tt.HasText(binary) {
		t.Fatal("binary patch disappeared while waiting for the next read")
	}
	finish("read_git_diff", diff)
	p.Git.SetScope("staged")
	p.GitSelectionChanged()
	tt.Frame()
	if tt.HasText(binary) || !p.loading["diff/staged/"+path] {
		t.Fatal("switching scope retained the previous binary diff")
	}
	p.Git.Show("b.go")
	p.GitSelectionChanged()
	tt.Frame()
	if patches := p.bindings().patches; len(patches) != 1 || patches["b.go"] == nil {
		t.Fatalf("wrong patch subscriptions after switching files: %v", patches)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Fatalf("signal writes during construction: %v", writes)
	}
}
