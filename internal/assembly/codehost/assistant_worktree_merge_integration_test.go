//go:build integration

package codehost_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	testprotocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func taskTestGit(t *testing.T) func(string, ...string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git executable is required")
	}
	return func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s, %v", args, output, err)
		}
		return strings.TrimSpace(string(output))
	}
}

func TestTaskMergeRecoversRealGitAdmission(t *testing.T) {
	for _, name := range []string{"approve from card", "never admitted", "reply lost after a merge commit"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			git := taskTestGit(t)
			profile := filepath.Join(t.TempDir(), "profile")
			owner := nodetest.Start(t, profile, nil, node.Options{Assembly: codehost.Assembly()})
			t.Cleanup(func() { _ = owner.Stop(context.Background()) })
			root, _ := nodetest.GitProject(t, map[string]string{"file": "base"})
			git(root, "config", "user.name", "Fixture")
			git(root, "config", "user.email", "fixture@example.test")
			source := filepath.Join(t.TempDir(), "checkout")
			const branch = "task/reviewed"
			git(root, "worktree", "add", "-b", branch, source, "HEAD")
			git(source, "commit", "--allow-empty", "-m", "Reviewed commit")
			reviewed := git(source, "rev-parse", "HEAD")
			git(root, "commit", "--allow-empty", "-m", "Independent target commit")
			project := nodetest.Do[testprotocol.Project](t, owner, nodetest.DecodeCommand(t, "register_project", map[string]string{"name": "Fixture", "path": root}))
			main := nodetest.MainWorktree(t, owner, project.ID)
			checkout := nodetest.Do[testprotocol.Worktree](t, owner, nodetest.DecodeCommand(t, "register_worktree", map[string]any{"project": project.ID, "path": source}))
			target := nodetest.Do[protocol.GitStatus](t, owner, protocol.Command{Kind: "inspect_git", Data: &protocol.CommandInspectGitPayload{Worktree: main}})
			if target.Head == nil || target.IndexRevision == nil {
				t.Fatalf("missing Git target: %+v", target)
			}
			board := assistant.NewStore(profile)
			work := protocol.ProjectTaskWork{
				ID: protocol.NewRequestID(), Revision: 1, Project: project.ID, Worktree: checkout.ID,
				ManagedWorktree: true, Branch: branch, Title: "Review", State: protocol.ProjectTaskWorkSubmitted,
				Session: new(protocol.SessionID{7}), Turn: new(protocol.TurnID{8}), Detail: "Ready", CreatedAt: 100, UpdatedAt: 100,
			}
			ownerKey := "role:lead"
			if name == "approve from card" {
				work.State, ownerKey = protocol.ProjectTaskWorkInProgress, "self"
			}
			_, card, _, err := board.ImportNodeWorkDetailedWithOwner(owner.ID(), work, ownerKey)
			if err != nil {
				t.Fatal(err)
			}
			if name == "approve from card" {
				delivery := map[string]any{"item": card.ID, "revision": card.Revision, "text": "Ready"}
				draft := filepath.Join(source, "uncommitted.txt")
				if err := os.WriteFile(draft, []byte("unfinished"), 0o600); err != nil {
					t.Fatal(err)
				}
				if _, failure := callAssistantBoard[assistant.Item](t, owner, "card_deliver", project.ID, delivery); failure == nil || failure.Code != protocol.ErrorCodeConflict {
					t.Fatalf("dirty checkout was submitted: %v", failure)
				}
				if err := os.Remove(draft); err != nil {
					t.Fatal(err)
				}
				card, failure := callAssistantBoard[assistant.Item](t, owner, "card_deliver", project.ID, delivery)
				if failure != nil || card.Status != assistant.InReview || card.ReviewCommit != reviewed {
					t.Fatalf("manual delivery = %+v, %v", card, failure)
				}
				accepted, failure := callAssistantBoard[assistant.Item](t, owner, "card_accept", project.ID, map[string]uint64{"item": card.ID, "revision": card.Revision})
				if failure != nil || accepted.Status != assistant.Done {
					t.Fatalf("card acceptance = %+v, %v", accepted, failure)
				}
				if got := git(root, "rev-parse", "HEAD^2"); got != reviewed {
					t.Fatalf("merged second parent = %s, want reviewed commit %s", got, reviewed)
				}
				receipt, err := board.TaskMerge(card.ID)
				if err != nil || !receipt.Accepted || receipt.RequestID == (protocol.RequestID{}) || receipt.Commit != reviewed {
					t.Fatalf("missing confirmed Git request: %+v, %v", receipt, err)
				}
				return
			}
			if card.Status != assistant.InReview || card.ReviewCommit != "" {
				t.Fatalf("legacy pending card = %+v", card)
			}
			if _, failure := callAssistantBoard[any](t, owner, "task_merge_worktree", project.ID, map[string]uint64{"item": card.ID, "revision": card.Revision}); failure == nil ||
				failure.Code != protocol.ErrorCodeConflict || !strings.Contains(failure.Message, "Return the task") {
				t.Fatalf("legacy delivery without a merge receipt did not require a new review: %v", failure)
			}
			admitted := name == "reply lost after a merge commit"
			merge := protocol.CommandMergeGitBranchPayload{
				Worktree: main, Name: branch, Commit: reviewed, ExpectedBranch: "main",
				ExpectedHead: *target.Head, ExpectedIndex: *target.IndexRevision,
			}
			request := protocol.NewRequest(owner.ID(), protocol.Command{Kind: "merge_git_branch", Data: &merge})
			guard, release, err := board.GuardTask(ctx, card.ID)
			if err != nil {
				t.Fatal(err)
			}
			err = board.SetTaskMerge(guard, card.ID, assistant.TaskMerge{
				Revision: card.Revision, Source: checkout.ID, Target: main, Branch: branch, Commit: reviewed, TargetBranch: "main",
				ExpectedHead: merge.ExpectedHead, ExpectedIndex: merge.ExpectedIndex, RequestID: request.ID, RequestVersion: request.Version,
			})
			release()
			if err != nil {
				t.Fatal(err)
			}
			if admitted {
				response := nodetest.Dispatch(t, owner, owner.ID(), request)
				if response.Fault != nil || response.Output.Kind != "git_merged" {
					t.Fatalf("merge = %+v", response)
				}
				if parents := strings.Fields(git(root, "rev-list", "-1", "--parents", "HEAD")); len(parents) != 3 || parents[2] != reviewed {
					t.Fatalf("reviewed commit is not the second merge parent: %v", parents)
				}
				git(root, "commit", "--allow-empty", "-m", "Later target commit")
			}
			git(source, "commit", "--allow-empty", "-m", "Later source commit")
			sourceHead, targetHead := git(source, "rev-parse", "HEAD"), git(root, "rev-parse", "HEAD")
			type result struct {
				Merged  bool           `json:"merged"`
				Removed bool           `json:"worktree_removed"`
				Item    assistant.Item `json:"item"`
			}
			resultData, failure := callAssistantBoard[result](t, owner, "task_merge_worktree", project.ID, map[string]uint64{"item": card.ID, "revision": card.Revision})
			if admitted {
				if failure != nil || !resultData.Merged || resultData.Removed || resultData.Item.Status != assistant.Done {
					t.Fatalf("recovery = %+v, %v", resultData, failure)
				}
			} else {
				if failure == nil || failure.Code != protocol.ErrorCodeConflict {
					t.Fatalf("unadmitted request = %+v, %v", resultData, failure)
				}
				if _, err := board.Return(card.ID, card.Revision, "Review latest work"); err != nil {
					t.Fatalf("card is still locked: %v", err)
				}
			}
			if git(source, "rev-parse", "HEAD") != sourceHead || git(root, "rev-parse", "HEAD") != targetHead {
				t.Fatal("recovery modified the later commits")
			}
		})
	}
}

type reportTaskModule struct{}

func (reportTaskModule) ID() string                { return "report-task-test" }
func (reportTaskModule) ReplacesPlugins() []string { return nil }
func (reportTaskModule) Catalog() []node.ToolMeta  { return nil }
func (reportTaskModule) ToolsForTurn(_ context.Context, host node.Host, inv *node.AgentInvocation) ([]node.Tool, error) {
	if inv.ProjectTask == nil {
		return nil, nil
	}
	tool, err := host.ScopedTool(inv, node.ScopedToolConfig{Spec: node.ToolSpec{
		Name: "report_project_task", Description: "Submit this task for review.", Operation: protocol.ToolOperationReportProjectTask, Initial: true,
	}})
	return []node.Tool{tool}, err
}

func TestTaskDeliveryPinsExecutorCommitBeforeFirstApproval(t *testing.T) {
	git := taskTestGit(t)
	profile := filepath.Join(t.TempDir(), "profile")
	ready := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(ready) })
	defer unblock()
	const revisedReport = "Rechecked the revised work"
	script := nodetest.NewScript(
		nodetest.Step{Text: "Ready for review"},
		nodetest.Step{ID: "revised", Tool: "report_project_task", Arguments: nodetest.Arguments(map[string]string{"state": "submitted", "detail": revisedReport})},
		nodetest.Step{Text: "I submitted the revised work."},
	)
	assembly := codehost.Assembly()
	assembly.Modules = append(assembly.Modules, reportTaskModule{})
	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly: assembly,
		Model: func(ctx context.Context, _ sdktest.Binding) (fantasy.LanguageModel, error) {
			select {
			case <-ready:
				return script, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	nodetest.SeedDefaults(t, owner, nodetest.SessionConfig(t, owner, 32000, testprotocol.PermissionAsk))
	root, _ := nodetest.GitProject(t, map[string]string{"file": "base"})
	git(root, "config", "user.name", "Fixture")
	git(root, "config", "user.email", "fixture@example.test")
	project := nodetest.Do[testprotocol.Project](t, owner, nodetest.DecodeCommand(t, "register_project", map[string]string{"name": "Review", "path": root}))
	task := protocol.NewRequestID()
	work := nodetest.Do[protocol.ProjectTaskWork](t, owner, protocol.Command{Kind: "start_project_task", Data: &protocol.StartProjectTaskInput{
		Task: &task, Project: project.ID, Isolation: "worktree", Title: "Review changes", Message: "Review the work in the isolated checkout",
	}})
	if work.Session == nil || !work.ManagedWorktree || work.Branch == "" {
		t.Fatalf("unexpected task binding: %+v", work)
	}
	var checkout string
	for _, tree := range nodetest.Snapshot(t, owner).Worktrees {
		if tree.ID == work.Worktree {
			checkout = tree.Path
		}
	}
	if checkout == "" {
		t.Fatal("the task's checkout was not registered")
	}
	git(checkout, "commit", "--allow-empty", "-m", "Original delivery")
	reviewed := git(checkout, "rev-parse", "HEAD")
	git(root, "commit", "--allow-empty", "-m", "Parallel target change")
	target := git(root, "rev-parse", "HEAD")
	unblock()

	board := assistant.NewStore(profile)
	delivered := func(version uint64, want string) assistant.Item {
		t.Helper()
		var item assistant.Item
		waitP1b(t, 15*time.Second, "submitted executor work", func() bool {
			var found bool
			var err error
			item, found, err = board.ItemByAssignment(*work.Session)
			return err == nil && found && item.DeliveryVersion >= version && item.Status == assistant.InReview
		})
		page := nodetest.Do[protocol.ProjectTaskWorkPage](t, owner, protocol.Command{Kind: "list_project_task_work", Data: &protocol.ListProjectTaskWorkInput{Task: &task}})
		if len(page.Tasks) != 1 || page.Tasks[0].DeliveryCommit != want || item.ReviewCommit != want {
			t.Fatalf("executor receipt or board lost clean commit %s: %+v, %+v", want, page.Tasks, item)
		}
		return item
	}
	card := delivered(1, reviewed)
	git(checkout, "commit", "--allow-empty", "-m", "Later change")
	later := git(checkout, "rev-parse", "HEAD")
	if _, failure := callAssistantBoard[assistant.Item](t, owner, "card_accept", project.ID, map[string]uint64{"item": card.ID, "revision": card.Revision}); failure == nil ||
		failure.Code != protocol.ErrorCodeConflict || !strings.Contains(failure.Message, "reviewed checkout changed") {
		t.Fatalf("first approval after the source advanced = %v", failure)
	}
	receipt, err := board.TaskMerge(card.ID)
	if err != nil || receipt != (assistant.TaskMerge{}) || git(root, "rev-parse", "HEAD") != target ||
		git(checkout, "rev-parse", "HEAD") != later || git(root, "rev-parse", "refs/heads/"+work.Branch) != later {
		t.Fatalf("refused approval changed the checkout, branch or target: %+v, %v", receipt, err)
	}
	returned, failure := callAssistantBoard[assistant.Item](t, owner, "card_return", project.ID, map[string]any{"item": card.ID, "revision": card.Revision, "note": "Review the later change"})
	if failure != nil || returned.Status != assistant.InProgress || returned.ReviewCommit != "" {
		t.Fatalf("rework after the refused merge = %+v, %v", returned, failure)
	}
	card = delivered(2, later)
	waitP1b(t, 15*time.Second, "executor saw its explicit submission receipt", func() bool {
		result, _ := script.Observation("revised")
		return result != ""
	})
	result, _ := script.Observation("revised")
	var revision protocol.ProjectTaskWork
	if err := json.Unmarshal([]byte(result), &revision); err != nil || revision.DeliveryCommit != later || card.Delivery != revisedReport {
		t.Fatalf("explicit report did not capture the revised commit: %s, delivery %q", result, card.Delivery)
	}
	accepted, failure := callAssistantBoard[assistant.Item](t, owner, "card_accept", project.ID, map[string]uint64{"item": card.ID, "revision": card.Revision})
	if failure != nil || accepted.Status != assistant.Done || git(root, "rev-parse", "HEAD^2") != later {
		t.Fatalf("approval of the revised delivery = %+v, %v", accepted, failure)
	}
}

func TestRoutedTaskKeepsCommitDeliveredWhileDesktopIsOffline(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	git := taskTestGit(t)
	network := sdktest.NetworkScope{Bind: "127.0.0.1:0"}
	deskProfile := filepath.Join(t.TempDir(), "desktop")
	reviewer := nodetest.NewScript(nodetest.Step{ID: "review", Tool: "complete_task_pre_review", Arguments: nodetest.Arguments(map[string]any{
		"item": 1, "outcome": "merge", "summary": "Reviewed the change", "owner_ask": "Merge this delivery?",
	})}, nodetest.Step{})
	startDesk := func() *node.Node {
		desk := nodetest.Start(t, deskProfile, reviewer, node.Options{Assembly: codehost.Assembly(), Network: &network})
		t.Cleanup(func() { _ = desk.Stop(context.Background()) })
		return desk
	}
	desk := startDesk()
	cfg := nodetest.SessionConfig(t, desk, 32000, testprotocol.PermissionAsk)
	nodetest.SeedDefaults(t, desk, cfg)
	role := protocol.DefaultRoleProfile()
	role.ID, role.Key, role.Name = protocol.NewRoleID(), "reviewer", "Reviewer"
	role.Model = &protocol.RoleModel{Provider: cfg.Provider, Model: cfg.Model}
	role = nodetest.Do[protocol.RoleProfile](t, desk, nodetest.DecodeCommand(t, "put_role", map[string]any{"role": role, "expected_revision": 0}))

	ready := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(ready) })
	defer unblock()
	executor := nodetest.Start(t, filepath.Join(t.TempDir(), "executor"), nil, node.Options{
		Headless: true, Network: &network, Assembly: codehost.Assembly(),
		Model: func(ctx context.Context, _ sdktest.Binding) (fantasy.LanguageModel, error) {
			select {
			case <-ready:
				return nodetest.NewScript(nodetest.Step{Text: "Ready for review"}), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	})
	t.Cleanup(func() { _ = executor.Stop(context.Background()) })
	root, base := nodetest.GitProject(t, map[string]string{"file": "base"})
	git(root, "config", "user.name", "Fixture")
	git(root, "config", "user.email", "fixture@example.test")
	project := nodetest.Do[testprotocol.Project](t, executor, nodetest.DecodeCommand(t, "register_project", map[string]string{"name": "Remote", "path": root}))
	pairContactExecutor(t, ctx, desk, executor, project.ID, role.Key)
	id, peer := protocol.NewRequestID(), executor.ID()
	work := nodetest.Do[protocol.ProjectTaskWork](t, desk, protocol.Command{Kind: "start_project_task", Data: &protocol.StartProjectTaskInput{
		Task: &id, ExecutionNode: &peer, Project: project.ID, Isolation: "worktree", Role: &protocol.RoleReference{ID: role.ID, Revision: role.Revision},
		Title: "Remote change", Message: "Submit the isolated change",
	}})
	if work.Session == nil || !work.ManagedWorktree {
		t.Fatalf("unexpected remote admission: %+v", work)
	}
	if err := desk.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	var checkout string
	db := sdktest.Inspect(executor).Store().Node
	if err := db.Read(ctx, func(c *sql.Conn) error {
		return c.QueryRowContext(ctx, "SELECT path FROM worktrees WHERE id=?", work.Worktree.String()).Scan(&checkout)
	}); err != nil {
		t.Fatal(err)
	}
	git(checkout, "commit", "--allow-empty", "-m", "Offline delivery")
	reviewed := git(checkout, "rev-parse", "HEAD")
	unblock()
	waitP1b(t, 15*time.Second, "executor recorded its offline submission", func() bool {
		var state, commit string
		if err := db.Read(ctx, func(c *sql.Conn) error {
			return c.QueryRowContext(ctx, "SELECT json_extract(body,'$.state'), coalesce(json_extract(body,'$.delivery_commit'),'') FROM project_task_work WHERE id=?", id.String()).Scan(&state, &commit)
		}); err != nil {
			t.Fatal(err)
		}
		if state == "submitted" && commit != reviewed {
			t.Fatalf("executor recorded %q for reviewed commit %s", commit, reviewed)
		}
		return state == "submitted"
	})
	git(checkout, "commit", "--allow-empty", "-m", "Unreviewed while offline")
	later := git(checkout, "rev-parse", "HEAD")

	desk = startDesk()
	board := assistant.NewStore(deskProfile)
	var card assistant.Item
	waitP1b(t, 20*time.Second, "desktop pre-reviewed the recovered delivery", func() bool {
		var found bool
		var err error
		card, found, err = board.ItemByAssignment(*work.Session)
		return err == nil && found && card.PreReviewStatus == assistant.PreReviewPassed
	})
	page := nodetest.Do[protocol.ProjectTaskWorkPage](t, desk, protocol.Command{Kind: "list_project_task_work", Data: &protocol.ListProjectTaskWorkInput{Task: &id}})
	if len(page.Tasks) != 1 || page.Tasks[0].DeliveryCommit != reviewed || card.ReviewCommit != reviewed || card.RequestedReviewAction() != assistant.OwnerActionMerge {
		t.Fatalf("reconnected delivery = %+v, review commit %s, action %s", page.Tasks, card.ReviewCommit, card.RequestedReviewAction())
	}
	_, failure := callAssistantBoard[any](t, desk, "task_merge_worktree", protocol.ProjectID{}, map[string]uint64{"item": card.ID, "revision": card.Revision})
	if failure == nil || failure.Code != protocol.ErrorCodeConflict || !strings.Contains(failure.Message, "reviewed checkout changed") || git(root, "rev-parse", "HEAD") != base ||
		git(checkout, "rev-parse", "HEAD") != later || git(root, "rev-parse", "refs/heads/"+work.Branch) != later {
		t.Fatalf("offline delivery accepted or discarded later work: %v", failure)
	}
}
