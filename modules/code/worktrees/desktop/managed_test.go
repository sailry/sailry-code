//go:build !mygo1

package worktreesdesktop

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/codecmd"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	fixtures "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestManagedForkReusesCreatedCheckoutAfterFailedFork(t *testing.T) {
	project := fixtures.ProjectID{1}
	source := protocol.Worktree{ID: protocol.WorktreeID{1}, Project: &project}
	target := protocol.Worktree{ID: protocol.WorktreeID{2}, Project: &project, Path: "/fixture/linked"}
	session := protocol.Session{ID: protocol.SessionID{1}, Revision: 7}
	forked := protocol.Session{ID: protocol.SessionID{2}}
	var sent []string
	var submitted func([]string, func(bool))
	var opened protocol.SessionID
	var locked, admitted, refreshed, reported bool
	var completed []bool
	started := false
	ui.NewTester(func(c *ui.Context) {
		if started {
			return
		}
		started = true
		workspace := native.WorkflowWorkspace{
			Worktree:          source,
			Current:           func() bool { return true },
			CanSelectLocation: func() bool { return true },
			Read: func(_ string, command protocol.Command, done func(*ui.Context, protocol.Output)) {
				mod, act, isMod := codecmd.ActionOf(command)
				var input protocol.CommandInspectGitPayload
				if isMod && mod == "git" && act == "inspect_git" {
					_ = json.Unmarshal(command.Data.(*protocol.NativeModuleCall).Input, &input)
				}
				if !isMod || mod != "git" || act != "inspect_git" || input.Worktree != source.ID {
					t.Fatalf("workspace inspection = %+v", command)
				}
				raw, _ := json.Marshal(protocol.GitStatus{Kind: protocol.RepositoryKindReady, Head: new("head"), IndexRevision: new("index")})
				done(c, protocol.Output{Kind: "native_module_result", Data: &protocol.NativeModuleResult{Output: raw}})
			},
			Prompt: func(title string, labels, values []string, submit func([]string, func(bool)), toggles ...native.WorkspacePromptToggle) {
				if title != "location_fork" || !slices.Equal(labels, []string{"git_new_branch"}) || len(values) != 1 || !strings.HasPrefix(values[0], "sailry/task-") ||
					len(toggles) != 1 || toggles[0].Label != "location_copy_changes" || !*toggles[0].Value {
					t.Fatal("the managed fork prompt lost its defaults")
				}
				submitted = submit
			},
			LockPrompt:         func(value bool) { locked = value },
			SetPromptUncertain: func(bool) {},
			Admit:              func(tree protocol.Worktree) { admitted = tree.ID == target.ID },
			UseLocation:        func(protocol.Worktree) { t.Fatal("fork moved the original conversation") },
			OpenSession:        func(id protocol.SessionID) { opened = id },
			Refresh:            func() { refreshed = true },
		}
		conversation := native.WorkflowConversation{
			Session: &session, OpenWorkspace: func() (native.WorkflowWorkspace, bool) { return workspace, true },
			Report: func(_ *ui.Context, err error, _, conflict, _ string) {
				reported = err != nil && conflict == "workspace_changed"
			},
			Execute: func(_ string, command protocol.Command, done func(*ui.Context, protocol.Output, error)) {
				sent = append(sent, command.Kind)
				switch command.Kind {
				case "create_managed_worktree":
					input := command.Data.(protocol.CommandCreateManagedWorktreePayload)
					if input.Project != project || input.Source != source.ID || input.ExpectedHead != "head" || input.ExpectedIndex != "index" || input.Branch != "feature" || !input.IncludeChanges {
						t.Fatalf("managed checkout = %+v", input)
					}
					done(c, protocol.Output{Data: target}, nil)
				case "fork_conversation_at":
					input := command.Data.(protocol.CommandForkConversationAtPayload)
					if input.Session != session.ID || input.Worktree != target.ID || input.ExpectedRevision != session.Revision {
						t.Fatalf("session fork = %+v", input)
					}
					if len(sent) == 2 {
						done(c, protocol.Output{}, protocol.Fault{Code: protocol.ErrorCodeRevisionConflict})
					} else {
						done(c, protocol.Output{Data: forked}, nil)
					}
				default:
					t.Fatalf("unexpected command %q", command.Kind)
				}
			},
		}
		openManaged(conversation, true)
		if submitted == nil {
			t.Fatal("no managed checkout prompt")
		}
		done := func(ok bool) { completed = append(completed, ok) }
		submitted([]string{"feature"}, done)
		if !locked || !admitted || !reported || refreshed || opened != (protocol.SessionID{}) {
			t.Fatalf("failed fork: requests %v, locked %t, admitted %t, reported %t, refreshed %t, opened %v", sent, locked, admitted, reported, refreshed, opened)
		}
		submitted([]string{"feature"}, done)
	}, 400, 300).Frame()
	if !slices.Equal(sent, []string{"create_managed_worktree", "fork_conversation_at", "fork_conversation_at"}) ||
		!slices.Equal(completed, []bool{false, true}) || !refreshed || opened != forked.ID {
		t.Fatalf("retry: requests %v, completion %v, refreshed %t, opened %v", sent, completed, refreshed, opened)
	}
}

func TestForkFromBranchRetainsUncertainRequests(t *testing.T) {
	const base = "0123456789abcdef0123456789abcdef01234567"
	project := protocol.ProjectID{1}
	source := protocol.Worktree{ID: protocol.WorktreeID{1}, Project: &project}
	target := protocol.Worktree{ID: protocol.WorktreeID{2}, Project: &project}
	session := protocol.Session{ID: protocol.SessionID{1}, Project: &project, Worktree: source.ID, Revision: 8}
	forked := protocol.Session{ID: protocol.SessionID{2}, Project: &project, Worktree: target.ID}
	managerFrame(t, func(c *ui.Context) {
		var submit func([]string, func(bool))
		var sent, effects []string
		var opened []protocol.SessionID
		var finished []bool
		var detail string
		locked := false
		requests := make(map[string]protocol.Command)
		workspace := native.WorkflowWorkspace{
			Worktree: source, Session: &session, Current: func() bool { return true }, CanSelectLocation: func() bool { return true },
			Prompt: func(title string, labels, values []string, action func([]string, func(bool)), toggles ...native.WorkspacePromptToggle) {
				if title != "location_fork" || !slices.Equal(labels, []string{"git_new_branch"}) || len(values) != 1 || !strings.HasPrefix(values[0], "sailry/task-") || len(toggles) != 0 {
					t.Fatalf("unexpected branch fork prompt %q %q %q %+v", title, labels, values, toggles)
				}
				submit = action
			},
			SetPromptDetail: func(_, branch string) { detail = branch }, SetPromptAction: func(string) {},
			SetPromptUncertain: func(value bool) { locked = value }, LockPrompt: func(value bool) { locked = value },
			Admit: func(value protocol.Worktree) {
				if value.ID != target.ID {
					t.Fatalf("admitted worktree %s, want %s", value.ID, target.ID)
				}
			},
			UseLocation: func(protocol.Worktree) { t.Fatal("fork moved the existing session") },
			OpenSession: func(id protocol.SessionID) { opened = append(opened, id) },
			Refresh:     func() {}, Report: func(*ui.Context, error, string, string, string) {},
			Execute: func(scope string, command protocol.Command, done func(*ui.Context, protocol.Output, error)) {
				sent = append(sent, command.Kind)
				var result any
				switch input := command.Data.(type) {
				case protocol.CommandCreateManagedWorktreePayload:
					if input.Base == nil || *input.Base != base || input.Branch != "forked-branch" || input.Source != source.ID || input.Project != project || input.IncludeChanges || input.ExpectedHead != "" || input.ExpectedIndex != "" {
						t.Fatalf("wrong base command: %+v", input)
					}
					result = target
				case protocol.CommandForkConversationAtPayload:
					if input.Session != session.ID || input.Worktree != target.ID || input.ExpectedRevision != session.Revision {
						t.Fatalf("wrong conversation fork: %+v", input)
					}
					result = forked
				default:
					t.Fatalf("unexpected command: %+v", command)
				}
				if stored, ok := requests[scope]; !ok {
					requests[scope] = command
					effects = append(effects, command.Kind)
					done(c, protocol.Output{}, protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown})
				} else {
					if stored.Kind != command.Kind {
						t.Fatalf("changed request scope %q: %s to %s", scope, stored.Kind, command.Kind)
					}
					done(c, protocol.Output{Data: result}, nil)
				}
			},
		}
		forkFromBranch(c, workspace, "release", base)
		if submit == nil || detail != "release" || len(sent) != 0 {
			t.Fatalf("the branch must be shown without writing: detail=%q requests=%q", detail, sent)
		}
		done := func(ok bool) { finished = append(finished, ok) }
		submit([]string{"forked-branch"}, done)
		if !locked {
			t.Fatal("an uncertain creation allowed changes to the request")
		}
		submit([]string{"ignored-while-locked"}, done)
		submit([]string{"ignored-while-locked"}, done)
		submit([]string{"ignored-after-completion"}, done)
		if !slices.Equal(sent, []string{"create_managed_worktree", "create_managed_worktree", "fork_conversation_at", "fork_conversation_at"}) ||
			!slices.Equal(effects, []string{"create_managed_worktree", "fork_conversation_at"}) || !slices.Equal(finished, []bool{false, false, true, false}) ||
			!slices.Equal(opened, []protocol.SessionID{forked.ID}) {
			t.Fatalf("confirmation replayed a side effect: requests=%q effects=%q finished=%v opened=%v", sent, effects, finished, opened)
		}
	})
}

func TestManagedCheckoutForwardsThroughAndRefreshesLiveRevisionOnConflict(t *testing.T) {
	project := protocol.ProjectID{9}
	source := protocol.Worktree{ID: protocol.WorktreeID{9}, Project: &project}
	target := protocol.Worktree{ID: protocol.WorktreeID{10}, Project: &project}
	session := protocol.Session{ID: protocol.SessionID{9}, Project: &project, Worktree: source.ID, Revision: 1}
	liveSession := session
	liveSession.Revision = 2
	forked := protocol.Session{ID: protocol.SessionID{10}, Project: &project, Worktree: target.ID}
	through := protocol.TurnID{7}
	head, index := "head", "index"

	var forkRevs []uint64
	var gotThrough []*protocol.TurnID
	refreshedAfterFirstFail := false
	ran := false
	managerFrame(t, func(c *ui.Context) {
		if ran {
			return
		}
		ran = true
		var submitted func([]string, func(bool))
		refreshed := false
		workspace := native.WorkflowWorkspace{
			Worktree: source, Session: &session, Current: func() bool { return true }, CanSelectLocation: func() bool { return true },
			Read: func(_ string, _ protocol.Command, done func(*ui.Context, protocol.Output)) {
				raw, _ := json.Marshal(protocol.GitStatus{Kind: protocol.RepositoryKindReady, Head: &head, IndexRevision: &index})
				done(c, protocol.Output{Kind: "native_module_result", Data: &protocol.NativeModuleResult{Output: raw}})
			},
			Prompt: func(_ string, _, _ []string, action func([]string, func(bool)), _ ...native.WorkspacePromptToggle) {
				submitted = action
			},
			Locations: func() ([]protocol.Worktree, []protocol.Session) {
				return []protocol.Worktree{source, target}, []protocol.Session{liveSession}
			},
			SetPromptUncertain: func(bool) {}, LockPrompt: func(bool) {}, Admit: func(protocol.Worktree) {},
			UseLocation: func(protocol.Worktree) {}, OpenSession: func(protocol.SessionID) {},
			Refresh: func() { refreshed = true },
		}
		conversation := native.WorkflowConversation{
			Session:       &session,
			Through:       &through,
			OpenWorkspace: func() (native.WorkflowWorkspace, bool) { return workspace, true },
			Report:        func(*ui.Context, error, string, string, string) {},
			Execute: func(_ string, command protocol.Command, done func(*ui.Context, protocol.Output, error)) {
				switch command.Kind {
				case "create_managed_worktree":
					done(c, protocol.Output{Data: target}, nil)
				case "fork_conversation_at":
					input := command.Data.(protocol.CommandForkConversationAtPayload)
					forkRevs = append(forkRevs, input.ExpectedRevision)
					gotThrough = append(gotThrough, input.Through)
					if len(forkRevs) == 1 {
						done(c, protocol.Output{}, protocol.Fault{Code: protocol.ErrorCodeRevisionConflict})
					} else {
						done(c, protocol.Output{Data: forked}, nil)
					}
				}
			},
		}
		openManaged(conversation, true)
		submitted([]string{"feature-through"}, func(bool) {})
		refreshedAfterFirstFail = refreshed
		submitted([]string{"feature-through"}, func(bool) {})
	})

	if refreshedAfterFirstFail {
		t.Fatal("failed fork must not call workspace.Refresh()")
	}
	if !slices.Equal(forkRevs, []uint64{1, 2}) {
		t.Fatalf("fork expected revisions = %v, want [1 2]", forkRevs)
	}
	if len(gotThrough) != 2 || gotThrough[0] == nil || *gotThrough[0] != through || gotThrough[1] == nil || *gotThrough[1] != through {
		t.Fatalf("fork Through = %+v, want %v on both attempts", gotThrough, through)
	}
}
