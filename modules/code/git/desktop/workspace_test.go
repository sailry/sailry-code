package desktop

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/codecmd"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	fixtures "github.com/sailry/sailry-harness/sdk/desktop/testing"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestGitWorkspaceScopesReleaseAndIgnoreLateReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		type read struct {
			ctx     context.Context
			command protocol.Command
			done    func(*ui.Context, protocol.Output, error)
		}
		main, linked := protocol.WorktreeID{1}, protocol.WorktreeID{2}
		var reads []read
		observers := map[protocol.WorktreeID]func(){}
		posts := make(chan func(*ui.Context), 4)
		open := func(id protocol.WorktreeID) *repository {
			project := fixtures.NewProject(id.String(), &fixtures.Workspace{}, &fixtures.Actions{})
			return mount(project, native.GitWorkspaceHost{
				Context: t.Context(), Worktree: id,
				Read: func(ctx context.Context, command protocol.Command, done func(*ui.Context, protocol.Output, error)) {
					reads = append(reads, read{ctx, command, done})
				},
				Observe: func(ctx context.Context, changed func()) (func(), error) {
					if ctx.Err() != nil || observers[id] != nil {
						t.Fatalf("invalid observer for %s", id)
					}
					observers[id] = changed
					return func() { delete(observers, id) }, nil
				},
				Post:          func(fn func(*ui.Context)) { posts <- fn },
				PublishStatus: func(protocol.GitStatus, bool) {},
				TurnReview:    func() bool { return false },
			}).State.(*repository)
		}
		first, second := open(main), open(linked)
		commandWorktree := func(r read) protocol.WorktreeID {
			module, action, ok := codecmd.ActionOf(r.command)
			if !ok || module != "git" || action != "inspect_git" {
				t.Fatalf("unexpected request: %v", r.command)
			}
			call := r.command.Data.(*protocol.NativeModuleCall)
			var payload protocol.CommandInspectGitPayload
			if err := json.Unmarshal(call.Input, &payload); err != nil {
				t.Fatalf("decode inspect_git input: %v", err)
			}
			return payload.Worktree
		}
		status := func(path string) protocol.Output {
			raw, _ := json.Marshal(protocol.GitStatus{Kind: protocol.RepositoryKindReady, Entries: []protocol.GitEntry{{Path: path, Untracked: true}}})
			return protocol.Output{Kind: "native_module_result", Data: &protocol.NativeModuleResult{Output: raw}}
		}
		for range 3 {
			before := len(reads)
			previousChanges := len(second.Data.Changes)
			first.frame(false)
			if len(reads) != before+1 || commandWorktree(reads[before]) != main || len(observers) != 1 {
				t.Fatalf("main scope mounted incorrectly: reads=%d, watchers=%v", len(reads)-before, len(observers))
			}
			old := reads[before]
			first.release()
			if old.ctx.Err() == nil || len(observers) != 0 {
				t.Fatal("main checkout still owns reads or observation")
			}
			second.frame(false)
			if len(reads) != before+2 || commandWorktree(reads[before+1]) != linked || len(observers) != 1 {
				t.Fatal("linked checkout read or observation was misrouted")
			}
			old.done(nil, status("retired.txt"), nil)
			if len(first.Data.Changes) != 0 || len(second.Data.Changes) != previousChanges {
				t.Fatal("late status restored a retired checkout")
			}
			linkedRead := reads[before+1]
			linkedRead.done(nil, status("linked.txt"), nil)
			if second.Git.Change() != "linked.txt" || len(first.Data.Changes) != 0 {
				t.Fatal("linked status did not stay scoped to the linked checkout")
			}
			for _, pending := range reads[before+2:] {
				pending.done(nil, protocol.Output{}, nil)
			}
			observers[linked]()
			second.frame(false)
			if second.gitRefreshTimer == nil {
				t.Fatal("the watch pulse did not hit its quiet refresh floor")
			}
			second.release()
			time.Sleep(time.Second)
			synctest.Wait()
			if len(posts) != 0 || len(observers) != 0 || second.gitRefreshTimer != nil || linkedRead.ctx.Err() == nil {
				t.Fatal("a repository observation, timer or read survived release")
			}
		}
	})
}

func TestGitIndexMutationAndBusyBelongToTheWorkbench(t *testing.T) {
	p := repositoryFor(t, &native.WorkspaceData{})
	id := protocol.WorktreeID{2}
	p.host.Worktree = id
	p.status = protocol.GitStatus{Kind: protocol.RepositoryKindReady, IndexRevision: new("index"), Head: new("head"), Entries: []protocol.GitEntry{{Path: "conflicted", Conflicted: true}, {Path: "untracked", Untracked: true}}}
	var request protocol.Command
	var complete func(*ui.Context, protocol.Output, error)
	p.host.Mutate = func(command protocol.Command, done func(*ui.Context, protocol.Output, error)) {
		request, complete = command, done
	}
	p.gitAction(nil, native.GitAction{Kind: "git_stage_all"})
	module, action, ok := codecmd.ActionOf(request)
	var input protocol.CommandUpdateGitIndexPayload
	if ok && module == "git" && action == "update_git_index" {
		_ = json.Unmarshal(request.Data.(*protocol.NativeModuleCall).Input, &input)
	}
	if !ok || module != "git" || action != "update_git_index" || input.Worktree != id || input.ExpectedIndex != "index" || input.ExpectedHead == nil || *input.ExpectedHead != "head" || len(input.Paths) != 1 || input.Paths[0] != "untracked" {
		t.Fatalf("stage all lost its checkout, index or conflict scope: %#v", request)
	}
	if p.running != 0 {
		t.Fatal("index staging changed the run-action spinner contract")
	}
	p.gitAction(nil, native.GitAction{Kind: "git_fetch"})
	if _, fetchAction, _ := codecmd.ActionOf(request); !p.gitBusy() || fetchAction != "run_git_action" {
		t.Fatal("admitted Git action did not own the busy state")
	}
	var c *ui.Context
	window := ui.NewTester(func() {
		c = ui.Current()
		theme.Apply(c, "", theme.Light)
	}, 640, 360)
	defer window.Close()
	if complete == nil {
		t.Fatal("fetch did not provide a completion callback")
	}
	done := complete
	complete = nil
	done(c, protocol.Output{Kind: "git_action"}, nil)
	window.Frame()
	if writes := window.OwnedWrites(); len(writes) != 0 {
		t.Errorf("Git completion wrote during construction: %v", writes)
	}
	if p.gitBusy() || complete != nil {
		t.Fatal("settled Git action retained the busy state")
	}
}

func TestGitWorkspaceSharesStatusWithOverview(t *testing.T) {
	project := fixtures.NewProject("test", &fixtures.Workspace{}, &fixtures.Actions{})
	var inspect func(*ui.Context, protocol.Output, error)
	binding := mount(project, native.GitWorkspaceHost{
		Context: t.Context(),
		Read: func(_ context.Context, cmd protocol.Command, done func(*ui.Context, protocol.Output, error)) {
			if _, action, ok := codecmd.ActionOf(cmd); ok && action == "inspect_git" {
				inspect = done
			}
		},
		PublishStatus: func(protocol.GitStatus, bool) {},
		TurnReview:    func() bool { return true },
	})
	defer binding.Release()
	if binding.Changes == nil || binding.Changes() != nil {
		t.Fatal("expected an empty worktree summary before inspection")
	}
	update := func(status protocol.GitStatus) {
		t.Helper()
		binding.Inspect()
		raw, err := json.Marshal(status)
		if err != nil {
			t.Fatal(err)
		}
		inspect(nil, protocol.Output{Kind: "native_module_result", Data: &protocol.NativeModuleResult{Output: raw}}, nil)
	}
	update(protocol.GitStatus{Kind: protocol.RepositoryKindReady, Entries: []protocol.GitEntry{{Path: "app.go", Diff: protocol.GitLineStats{Additions: 402, Deletions: 115}}}})
	if got := binding.Changes(); got == nil || got.Added != 402 || got.Removed != 115 || len(got.Recent) != 1 || got.Recent[0].Path != "app.go" {
		t.Fatalf("missing live changes during turn review: %+v", got)
	}
	update(protocol.GitStatus{Kind: protocol.RepositoryKindReady})
	if got := binding.Changes(); got == nil || got.Added != 0 || got.Removed != 0 || len(got.Recent) != 0 {
		t.Fatalf("stale worktree summary: %+v", got)
	}
	update(protocol.GitStatus{Kind: protocol.RepositoryKindDirectory})
	if binding.Changes() != nil {
		t.Fatal("non-Git folder retained worktree counts")
	}
}

func TestGitSummaryIsASnapshotOutsideBindings(t *testing.T) {
	p := &repository{summary: &native.WorkspaceChanges{Added: 1}}
	var added int
	tt := ui.NewTester(func() {
		added = int(p.changeSummary().Added)
	}, 300, 100)
	defer tt.Close()
	tt.Frame()
	if reads := tt.Untracked(); len(reads) != 0 || added != 1 {
		t.Fatalf("summary=%d, untracked reads=%v", added, reads)
	}
}
