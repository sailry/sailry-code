package tasksnode

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	git "github.com/sailry/sailry-code/modules/code/git/service"
	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

// The host supplies Node IDs and admission plumbing; checkout status, branch
// listing and proof of containment all come from the production Git service.
type cardGitHost struct {
	*mergePermissionHost
	repo                   *git.Service
	main, source, reviewed string
	beforeResolve          func()
	beforeMerge            func()
}

func (h *cardGitHost) ReadProjectCatalog(ctx context.Context) (protocol.ProjectsCatalog, error) {
	h.commands = append(h.commands, "read_project_catalog")
	trees, err := h.repo.ListWorktrees(ctx, h.main)
	page := protocol.ProjectsCatalog{Projects: []protocol.Project{{ID: h.project, Name: "Test", Path: h.main}}}
	for _, tree := range trees.Entries {
		entry := protocol.Worktree{Project: &h.project, Path: tree.Path}
		switch filepath.Clean(tree.Path) {
		case h.main:
			entry.ID, entry.Main = h.mainWT, true
		case h.source:
			entry.ID = h.taskWT
		default:
			return page, fmt.Errorf("unexpected checkout %q", tree.Path)
		}
		page.Worktrees = append(page.Worktrees, entry)
	}
	return page, err
}

func (h *cardGitHost) RunWorkspaceRequest(ctx context.Context, req protocol.Request) (protocol.Output, error) {
	h.commands = append(h.commands, req.Command.Kind)
	if h.beforeMerge != nil {
		h.beforeMerge()
		value, err := h.repo.MergeBranch(ctx, h.main, *req.Command.Data.(*protocol.CommandMergeGitBranchPayload))
		return protocol.Output{Kind: "git_merged", Data: value}, err
	}
	return protocol.Output{}, fmt.Errorf("manual merge must not submit %q", req.Command.Kind)
}

func (h *cardGitHost) RunLocalWorkspaceCommand(ctx context.Context, cmd protocol.Command) (protocol.Output, error) {
	h.commands = append(h.commands, cmd.Kind)
	switch p := cmd.Data.(type) {
	case *protocol.CommandRunGitActionPayload:
		return protocol.Output{Kind: "git_action_completed"}, h.repo.Action(ctx, h.main, *p)
	case *protocol.CommandInspectGitPayload:
		root := h.main
		if p.Worktree == h.taskWT {
			root = h.source
		} else if p.Worktree != h.mainWT {
			break
		}
		status, err := h.repo.FreshStatus(ctx, root)
		return protocol.Output{Kind: "git_status", Data: status}, err
	case *protocol.CommandResolveGitRevisionPayload:
		if p.Worktree != h.mainWT || p.Revision != "refs/heads/main" || p.Contains != h.reviewed {
			break
		}
		if h.beforeResolve != nil {
			h.beforeResolve()
			h.beforeResolve = nil
		}
		proof, err := h.repo.InspectRevision(ctx, h.main, *p)
		return protocol.Output{Kind: "git_revision", Data: proof}, err
	case *protocol.CommandRemoveWorktreePayload:
		// External cleanup already removed this checkout. A live checkout in
		// any of the refusal cases must never receive a removal command.
		if _, err := os.Stat(h.source); p.Worktree == h.taskWT && os.IsNotExist(err) {
			return protocol.Output{}, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "checkout gone"}
		}
	case *protocol.CommandDeleteGitBranchPayload:
		if p.Worktree == h.mainWT {
			return protocol.Output{Kind: "git_branch_deleted"}, h.repo.DeleteBranch(ctx, h.main, *p)
		}
	case *protocol.CommandListGitBranchesPayload:
		if p.Worktree == h.mainWT {
			branches, err := h.repo.Branches(ctx, h.main)
			return protocol.Output{Kind: "git_branches", Data: branches}, err
		}
	}
	return protocol.Output{}, fmt.Errorf("unexpected workspace command: %s %+v", cmd.Kind, cmd.Data)
}

func TestCardAcceptManualMergeRealGit(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git executable required")
	}
	for _, scenario := range []string{"merged second parent", "source deleted unmerged", "same tree different commit", "dirty source", "source advanced", "dirty target", "target staged during proof", "target changed during proof", "stale card revision", "existing user merge", "concurrent user merge"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			main, source := filepath.Join(root, "main"), filepath.Join(root, "source")
			env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "USERPROFILE=" + root, "SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "XDG_CONFIG_HOME=" + root, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "LC_ALL=C"}
			run := func(dir string, args ...string) string {
				t.Helper()
				cmd := exec.CommandContext(t.Context(), "git", args...)
				cmd.Dir, cmd.Env = dir, env
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("git %v: %v: %s", args, err, out)
				}
				return strings.TrimSpace(string(out))
			}
			write := func(path, text string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			run(root, "init", "-b", "main", main)
			run(main, "config", "user.name", "Task Test")
			run(main, "config", "user.email", "task@example.invalid")
			run(main, "commit", "--allow-empty", "-m", "base")
			const branch = "task/delivery"
			run(main, "worktree", "add", "-b", branch, source)
			write(filepath.Join(source, "delivery"), "reviewed\n")
			run(source, "add", "delivery")
			run(source, "commit", "-m", "delivery")
			reviewed := run(source, "rev-parse", "HEAD")
			run(main, "commit", "--allow-empty", "-m", "parallel main commit")

			project := protocol.ProjectID{7}
			base, svc, store := newWorktreeTestHost(t, project, protocol.WorktreeID{2}, protocol.WorktreeID{3})
			h := &cardGitHost{mergePermissionHost: &mergePermissionHost{fakeWorktreeCommandHost: base}, repo: git.New(git.Options{Environment: env}), main: main, source: source, reviewed: reviewed}
			role := protocol.RoleReference{ID: protocol.RoleID{8}, Revision: 1}
			owner := "role:" + role.ID.String()
			prior := func() assistant.Item {
				t.Helper()
				item, err := store.Create(assistant.Draft{Node: h.LocalNodeID(), Project: project, Owner: owner, Title: "Check delivery"})
				if err != nil {
					t.Fatal(err)
				}
				return item
			}
			linked, reassigned := prior(), prior()
			_, card, _, err := store.ImportNodeWorkDetailedWithOwner(h.LocalNodeID(), protocol.ProjectTaskWork{
				ID: protocol.NewRequestID(), Revision: 1, Project: project, Worktree: h.taskWT, Branch: branch, ManagedWorktree: true, Title: "Check delivery",
				State: protocol.ProjectTaskWorkSubmitted, Session: new(protocol.SessionID{5}), Role: &role, Turn: new(protocol.TurnID{6}), Detail: "Ready", DeliveryCommit: reviewed,
			}, owner)
			if err != nil {
				t.Fatal(err)
			}
			card, err = store.AttachResolves(card.ID, []uint64{linked.ID, reassigned.ID})
			if err != nil {
				t.Fatal(err)
			}
			reassigned, err = store.Reassign(reassigned.ID, reassigned.Revision, "role:another")
			if err != nil {
				t.Fatal(err)
			}
			card, _, err = store.CompletePreReviewOutcomeWithDelta(card.ID, card.Revision, "Ready", assistant.OwnerActionMerge, "Merge the delivery?")
			if err != nil {
				t.Fatal(err)
			}
			if card.ReviewCommit != reviewed {
				t.Fatalf("review commit = %q, want %q", card.ReviewCommit, reviewed)
			}
			// A new card with the same owner, project and title is not a link.
			unrelated := prior()
			revision := card.Revision
			switch scenario {
			case "merged second parent", "stale card revision", "dirty target", "target staged during proof", "target changed during proof":
				run(main, "merge", "--no-ff", "-m", "manual merge", branch)
				run(main, "commit", "--allow-empty", "-m", "after merge")
				if parent := run(main, "rev-parse", "HEAD~1^2"); parent != reviewed {
					t.Fatalf("merge second parent = %s", parent)
				}
				if scenario == "target changed during proof" {
					h.beforeResolve = func() { run(main, "commit", "--allow-empty", "-m", "advance during proof") }
				}
				if scenario == "stale card revision" {
					revision--
				}
			case "existing user merge", "concurrent user merge":
				h.authority = openTaskBotAuthority(t)
				h.setPermission(t, owner, protocol.PermissionFull)
				h.storedSessions = map[protocol.SessionID]protocol.Session{
					card.Assignment: {ID: card.Assignment, Config: protocol.SessionConfig{Permission: protocol.PermissionFull}},
				}
				run(main, "switch", "-c", "user-branch")
				if scenario == "concurrent user merge" {
					write(filepath.Join(main, "personal"), "branch text")
					run(main, "add", "personal")
				}
				run(main, "commit", "--allow-empty", "-m", "user commit")
				userHead := run(main, "rev-parse", "HEAD")
				run(main, "switch", "main")
				startMerge := func() {
					run(main, "merge", "--no-commit", "--no-ff", "user-branch")
					if scenario == "concurrent user merge" {
						write(filepath.Join(main, "personal"), "new manually resolved text")
						run(main, "add", "personal")
					}
				}
				if scenario == "existing user merge" {
					startMerge()
					h.beforeMerge = func() {}
				} else {
					h.beforeMerge = startMerge
				}
				card = checkedMergeDelivery(t, store, card)
				if _, err := svc.mergeTaskWorktreeWithOptions(t.Context(), h, card, card.Revision, false, true); err == nil || !slices.Contains(h.commands, "merge_git_branch") || slices.Contains(h.commands, "run_git_action") {
					t.Fatalf("unexpected merge result: %v calls=%v", err, h.commands)
				}
				if got := run(main, "rev-parse", "MERGE_HEAD"); got != userHead {
					t.Fatalf("user's merge changed: %v", got)
				}
				if scenario == "concurrent user merge" && run(main, "show", ":personal") != "new manually resolved text" {
					t.Fatal("user's index changed")
				}
				return
			case "same tree different commit":
				run(main, "cherry-pick", reviewed)
				if run(main, "rev-parse", "HEAD") == reviewed || run(main, "rev-parse", "HEAD^{tree}") != run(source, "rev-parse", "HEAD^{tree}") {
					t.Fatal("expected identical content at a different SHA")
				}
			case "dirty source":
				write(filepath.Join(source, "delivery"), "unreviewed\n")
			case "source advanced":
				run(source, "commit", "--allow-empty", "-m", "changed after review")
			}
			if scenario != "dirty source" && scenario != "source advanced" {
				run(main, "worktree", "remove", source)
				run(main, "branch", "-D", branch)
			}
			var protectedHead, expectedIndexBlob string
			const localEdit = "local edit to preserve\n"
			if scenario == "dirty target" || scenario == "target staged during proof" {
				protectedHead = run(main, "rev-parse", "HEAD")
				expectedIndexBlob = run(main, "rev-parse", ":delivery")
				dirtyTarget := func() { write(filepath.Join(main, "delivery"), localEdit) }
				if scenario == "dirty target" {
					dirtyTarget()
				} else {
					h.beforeResolve = func() {
						dirtyTarget()
						run(main, "add", "delivery")
						expectedIndexBlob = run(main, "rev-parse", ":delivery")
					}
				}
			}
			ctx := sdktest.WithModuleCallEnvironment(t.Context(), h, "")
			input, err := json.Marshal(map[string]uint64{"item": card.ID, "revision": revision})
			if err != nil {
				t.Fatal(err)
			}
			out, callErr := svc.Call(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, Action: "card_accept", Input: input})
			read := func(id uint64) assistant.Item {
				t.Helper()
				got, found, err := store.Item(id)
				if !found || err != nil {
					t.Fatalf("item %d: found %v, err %v", id, found, err)
				}
				return got
			}
			if got := read(unrelated.ID); got != unrelated {
				t.Fatalf("unlinked sibling changed: %+v", got)
			}
			if got := read(reassigned.ID); got != reassigned {
				t.Fatalf("linked card with replaced owner changed: %+v", got)
			}
			if slices.Contains(h.commands, "merge_git_branch") {
				t.Fatalf("manual acceptance sent another merge: %v", h.commands)
			}
			switch scenario {
			case "merged second parent", "source deleted unmerged", "same tree different commit":
				if !slices.Contains(h.commands, "resolve_git_revision") {
					t.Fatalf("did not check target history: %v", h.commands)
				}
			}
			if scenario == "merged second parent" {
				var accepted assistant.Item
				if callErr != nil {
					t.Fatal(callErr)
				}
				if err := json.Unmarshal(out, &accepted); err != nil {
					t.Fatal(err)
				}
				if accepted != read(card.ID) || accepted.Status != assistant.Done || accepted.ManagedWorktree || accepted.OwnerAsk != "" || read(linked.ID).Status != assistant.Done {
					t.Fatalf("manual acceptance: %+v, linked: %+v", accepted, read(linked.ID))
				}
				return
			}
			if protectedHead != "" {
				if got := run(main, "rev-parse", "HEAD"); got != protectedHead {
					t.Fatalf("target HEAD changed: %s, want %s", got, protectedHead)
				}
				if got := run(main, "rev-parse", ":delivery"); got != expectedIndexBlob {
					t.Fatalf("index entry changed: %s, want %s", got, expectedIndexBlob)
				}
				if got, err := os.ReadFile(filepath.Join(main, "delivery")); err != nil || string(got) != localEdit {
					t.Fatalf("target file after refusal = %q, %v", got, err)
				}
				if receipt, err := store.TaskMerge(card.ID); err != nil || receipt != (assistant.TaskMerge{}) {
					t.Fatalf("merge receipt after refusal = %+v, %v", receipt, err)
				}
			}
			if h.beforeResolve != nil {
				t.Fatal("never reached target history read")
			}
			if scenario == "stale card revision" && len(h.commands) != 0 {
				t.Fatalf("stale revision reached Git: %v", h.commands)
			}
			if !faultIs(callErr, protocol.ErrorCodeConflict) {
				t.Fatalf("expected review conflict, got %v; commands %v", callErr, h.commands)
			}
			if read(card.ID) != card || read(linked.ID) != linked || slices.Contains(h.commands, "remove_worktree") || slices.Contains(h.commands, "delete_git_branch") {
				t.Fatalf("refusal changed cards or attempted cleanup: %v", h.commands)
			}
		})
	}
}
