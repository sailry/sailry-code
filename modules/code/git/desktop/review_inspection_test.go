package desktop

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/codecmd"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	fixtures "github.com/sailry/sailry-harness/sdk/desktop/testing"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func reviewResult(t *testing.T, value any) protocol.Output {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}
}

func TestInspectionFailureEndsBothLoaders(t *testing.T) {
	for _, tc := range []struct {
		name, label string
		err         error
	}{
		{"permission", "git_index_denied", &protocol.Fault{Code: protocol.ErrorCodePermissionDenied, Message: "denied"}},
		{"missing status", "git_inspection_failed", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var finish func(*ui.Context, protocol.Output, error)
			var known bool
			project := fixtures.NewProject("repo", &fixtures.Workspace{}, &fixtures.Actions{})
			binding := mount(project, native.GitWorkspaceHost{
				Context: t.Context(), TurnReview: func() bool { return false },
				Read: func(_ context.Context, command protocol.Command, done func(*ui.Context, protocol.Output, error)) {
					if _, action, _ := codecmd.ActionOf(command); action == "inspect_git" {
						finish = done
					}
				},
				PublishStatus: func(_ protocol.GitStatus, ok bool) { known = ok },
				Fault: func(err error) (protocol.ErrorCode, string) {
					if f, ok := err.(*protocol.Fault); ok {
						return f.Code, f.Message
					}
					return protocol.ErrorCodeUnavailable, err.Error()
				},
			})
			defer binding.Release()
			p := binding.State.(*repository)
			project.Git.Show("app/Service/Function/ExampleCatalogFunctionService.php")
			binding.Inspect()
			var c *ui.Context
			tt := ui.NewTester(func() {
				c = ui.Current()
				theme.Apply(c, "", theme.Light)
				pageView(c, Changes, p)
			}, 1100, 760)
			t.Cleanup(tt.Close)
			tt.SetLocale("en")
			tt.Frame()
			if finish == nil {
				t.Fatal("inspection did not start")
			}
			done := finish
			finish = nil
			done(c, protocol.Output{}, tc.err)
			tt.Advance(time.Minute) // The toast is transient; the inspection result is not.
			tt.Frame()
			tt.Frame()
			count := 0
			for _, text := range tt.Texts() {
				if text == en(tc.label) {
					count++
				}
			}
			if count != 2 || known || p.gitWritable() {
				t.Errorf("expected both panes to settle with %s, got %q", tc.label, tt.Texts())
			}
			p.readGit()
			tt.Frame()
			if finish == nil || !tt.HasText(en(tc.label)) {
				t.Fatalf("a background recheck hid the existing failure: %q", tt.Texts())
			}
			finish(c, protocol.Output{}, tc.err)
			finish = nil
			tt.Frame()
			binding.ResetChanges()
			if p.gitWritable() {
				t.Error("leaving a review resurrected an unavailable repository")
			}
			binding.Refresh()
			if finish == nil {
				t.Fatal("explicit refresh did not retry inspection")
			}
			finish(nil, reviewResult(t, protocol.GitStatus{Kind: protocol.RepositoryKindDirectory}), nil)
			finish = nil
			tt.Frame()
			if !known || !tt.HasText(en("git_directory_title")) || tt.HasText(en(tc.label)) {
				t.Fatalf("successful retry did not replace the failure: %q", tt.Texts())
			}
			if writes := tt.OwnedWrites(); len(writes) != 0 {
				t.Errorf("inspection wrote during construction: %v", writes)
			}
		})
	}
}

func TestRefreshSupersedesInFlightGitReads(t *testing.T) {
	const path = "sample-nested-project/app/Service/Function/ExampleCatalogFunctionService.php"
	p := repositoryFor(t, &native.WorkspaceData{})
	defer p.release()
	p.host.PublishStatus = func(protocol.GitStatus, bool) {}
	p.Git.Show(path)
	type callback = func(*ui.Context, protocol.Output, error)
	reads := map[string][]callback{}
	p.host.Read = func(_ context.Context, cmd protocol.Command, done callback) {
		_, op, _ := codecmd.ActionOf(cmd)
		reads[op] = append(reads[op], done)
	}
	p.inspectGit()
	p.readDiff(path, "all")
	p.refreshExplicit()
	p.readDiff(path, "all")
	status, diff := reads["inspect_git"], reads["read_git_diff"]
	if len(status) != 2 || len(diff) != 2 {
		t.Fatalf("refresh suppressed by obsolete requests: status=%d diff=%d", len(status), len(diff))
	}
	status[0](nil, protocol.Output{}, context.Canceled)
	diff[0](nil, protocol.Output{}, context.Canceled)
	if !p.loading["git-status"] || !p.loading["diff/all/"+path] || len(p.failedReads) != 0 {
		t.Fatal("late errors settled the replacement reads")
	}
	status[1](nil, reviewResult(t, protocol.GitStatus{Kind: protocol.RepositoryKindReady, Entries: []protocol.GitEntry{{Path: path}}}), nil)
	diff[1](nil, reviewResult(t, protocol.GitDiff{Path: path, Scope: protocol.GitDiffScopeAll, Text: "@@ -1 +1 @@\n-before\n+after\n"}), nil)
	if !p.gitWritable() || len(p.Data.Changes) != 1 || len(p.Data.Changes[0].Hunks) != 1 {
		t.Fatalf("replacement reads lost the selected patch: %+v", p.Data.Changes)
	}
}

func TestOpenPanelSwitchesToTurnReviewWhileInspecting(t *testing.T) {
	const file = "app/Service/Function/ExampleCatalogFunctionService.php"
	const nested = "sample-nested-project/" + file
	project := fixtures.NewProject("session", &fixtures.Workspace{}, &fixtures.Actions{})
	var review bool
	var inspect, diff func(*ui.Context, protocol.Output, error)
	var requested string
	binding := mount(project, native.GitWorkspaceHost{
		Context: t.Context(), TurnReview: func() bool { return review },
		PublishStatus:       func(protocol.GitStatus, bool) {},
		ReadFile:            func(string) {},
		ReadCheckpointHunks: func(path string) { requested = path },
		Read: func(_ context.Context, command protocol.Command, done func(*ui.Context, protocol.Output, error)) {
			_, op, _ := codecmd.ActionOf(command)
			switch op {
			case "inspect_git":
				inspect = done
			case "read_git_diff":
				if review {
					t.Fatal("saved review was read as a working-tree diff")
				}
				diff = done
			}
		},
	})
	defer binding.Release()
	project.SetGitWorkspace(binding)
	var panel native.PanelState
	panel.BindProject(project)
	tab := native.PanelTab{Kind: native.Changes, ID: file}
	project.DiffOpen(file, "all")
	panel.Show(tab)
	binding.Inspect()
	target := ui.NewSignal(tab)
	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Apply(c, "", theme.Light)
		ui.DynamicOn(target.Get, func(tab native.PanelTab) { renderPanel(c, &panel, tab) })
	}, 610, 910)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	if inspect == nil || diff == nil || !tt.HasText(en("activity_running")) {
		t.Fatal("fixture did not start with an open, loading Git panel")
	}
	review = true
	for _, path := range []string{file, nested} {
		project.Data.Changes = []native.WorkspaceChange{{Path: path, Added: 1, Removed: 7, Hunks: native.ParseDiff("@@ -1 +1 @@\n-old\n+saved\n")}}
		tab.ID = path
		project.DiffOpen(path, "all")
		panel.Show(tab)
		target.Set(tab)
		binding.State.(*repository).GitReviewChanged()
		if path == file {
			diff(nil, reviewResult(t, protocol.GitDiff{Path: file, Scope: protocol.GitDiffScopeAll, Text: "@@ -1 +1 @@\n-old\n+working\n"}), nil)
		} else {
			inspect(nil, reviewResult(t, protocol.GitStatus{Kind: protocol.RepositoryKindDirectory, Repositories: []string{"sample-nested-project"}}), nil)
		}
		tt.Frame()
		tt.Frame()
		if requested != path || !tt.HasText(path) || !tt.HasText("ExampleCatalogFunctionService.php") || tt.HasText(en("activity_running")) || project.Data.Changes[0].Hunks[0].Lines[1].Text != "saved" {
			t.Fatalf("review of %q lost its path, patch or change list: requested=%q, texts=%q", path, requested, tt.Texts())
		}
	}
}
