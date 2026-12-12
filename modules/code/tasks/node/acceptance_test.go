package tasksnode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	git "github.com/sailry/sailry-code/modules/code/git/service"
	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

// Seed a recorded pass for merge protocol tests with simulated Git commands.
func checkedMergeDelivery(t *testing.T, store *assistant.Store, item assistant.Item) assistant.Item {
	t.Helper()
	return recordCheckedCommit(t, store, item, item.ReviewCommit)
}

func recordCheckedCommit(t *testing.T, store *assistant.Store, item assistant.Item, commit string) assistant.Item {
	t.Helper()
	charter, found, err := store.ReadCharter(item.Project)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		charter, err = store.SaveCharter(assistant.Charter{Project: item.Project, AcceptanceCommands: "git diff --exit-code"}, 0)
		if err != nil {
			t.Fatal(err)
		}
	}
	running, _, err := store.StartAcceptance(t.Context(), item, assistant.AcceptanceRuleHash(charter.AcceptanceCommands))
	if err != nil {
		t.Fatal(err)
	}
	result := running.Acceptance
	result.State, result.Commit = "passed", commit
	passed, _, err := store.FinishAcceptance(t.Context(), running, result)
	if err != nil {
		t.Fatal(err)
	}
	return passed
}

func TestAutomaticMergeChecksProofWhenPinningRequest(t *testing.T) {
	_, _, store, card, _ := seedAutoMergePreReviewFixture(t)
	card = checkedMergeDelivery(t, store, card)
	ctx, release, err := store.GuardTask(t.Context(), card.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	request := assistant.TaskMerge{
		Revision: card.Revision, Automatic: true, Commit: "other",
		Source: card.Worktree, Branch: card.Branch, RequestID: protocol.NewRequestID(),
	}
	if err := store.SetTaskMerge(ctx, card.ID, request); !errors.Is(err, assistant.ErrAcceptanceRequired) {
		t.Fatalf("different commit admitted: %v", err)
	}
	// Project settings can change while the task is guarded.
	request.Commit = card.ReviewCommit
	charter, _, err := store.ReadCharter(card.Project)
	if err != nil {
		t.Fatal(err)
	}
	charter.AcceptanceCommands = ""
	if _, err := store.SaveCharter(charter, charter.Revision); err != nil {
		t.Fatal(err)
	}
	if err := store.SetTaskMerge(ctx, card.ID, request); !errors.Is(err, assistant.ErrAcceptanceRequired) {
		t.Fatalf("automatic merge admitted after removing checks: %v", err)
	}
	if receipt, err := store.TaskMerge(card.ID); err != nil || receipt != (assistant.TaskMerge{}) {
		t.Fatalf("unexpected receipt: %+v %v", receipt, err)
	}
	request.Automatic = false
	if err := store.SetTaskMerge(ctx, card.ID, request); err != nil {
		t.Fatalf("manual merge without project checks: %v", err)
	}
}

func newDeliveryGitHost(t *testing.T) (*cardGitHost, *BoardService, *assistant.Store, func(string, ...string) string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git required")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, source := filepath.Join(root, "main"), filepath.Join(root, "task")
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "USERPROFILE=" + root, "SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "LC_ALL=C"}
	run := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir, cmd.Env = dir, env
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	run(root, "init", "-b", "main", main)
	run(main, "config", "user.name", "Task Test")
	run(main, "config", "user.email", "task@example.invalid")
	run(main, "commit", "--allow-empty", "-m", "base")
	run(main, "worktree", "add", "-b", "task/check", source)
	run(source, "commit", "--allow-empty", "-m", "delivery")
	head := run(source, "rev-parse", "HEAD")
	project := protocol.ProjectID{8}
	base, svc, store := newWorktreeTestHost(t, project, protocol.WorktreeID{2}, protocol.WorktreeID{3})
	host := &cardGitHost{mergePermissionHost: &mergePermissionHost{fakeWorktreeCommandHost: base}, repo: git.New(git.Options{Environment: env}), main: main, source: source, reviewed: head}
	svc.host = host
	t.Cleanup(svc.checks.stop)
	return host, svc, store, run
}

func TestDeliveryCheckRealGitAndRetry(t *testing.T) {
	host, svc, store, run := newDeliveryGitHost(t)
	project, head, main, source := host.project, host.reviewed, host.main, host.source
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	_, card, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Revision: 1, Project: project, Worktree: host.taskWT, Branch: "task/check", ManagedWorktree: true, Title: "Deliver",
		State: protocol.ProjectTaskWorkSubmitted, Session: new(protocol.SessionID{5}), Turn: new(protocol.TurnID{6}), Detail: "Ready", DeliveryCommit: head,
	}, "self")
	if err != nil {
		t.Fatal(err)
	}
	ch, err := store.SaveCharter(assistant.Charter{Project: project, AcceptanceCommands: "git rev-parse --verify refs/heads/missing-test"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.mergeTaskWorktree(ctx, host, card, card.Revision); err == nil {
		t.Fatal("merge before check")
	}
	check := func(before assistant.Item, want string) assistant.Item {
		t.Helper()
		raw, _ := json.Marshal(map[string]uint64{"item": before.ID, "revision": before.Revision})
		out, err := svc.Call(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, Action: "card_recheck", Input: raw})
		if err != nil {
			t.Fatal(err)
		}
		var started assistant.Item
		if err := json.Unmarshal(out, &started); err != nil || started.Acceptance.State != "running" {
			t.Fatalf("start: %s %v", out, err)
		}
		svc.checks.wg.Wait()
		got, ok, err := store.Item(before.ID)
		if err != nil || !ok || got.Acceptance.State != want || got.Delivery != before.Delivery {
			t.Fatalf("result: %+v %v", got.Acceptance, err)
		}
		return got
	}
	// Deliver a desk task while settings are enabled. Replaying its wake
	// must neither rerun a failed command nor launch a review turn.
	_, desk, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Revision: 1, Project: project, Worktree: host.taskWT, Branch: "task/check", ManagedWorktree: true, Title: "Review",
		State: protocol.ProjectTaskWorkSubmitted, Session: new(protocol.SessionID{9}), Turn: new(protocol.TurnID{7}), Detail: "Ready", DeliveryCommit: head,
	}, "role:lead")
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(ownerPreReviewPayload{Item: desk.ID, DeliveryVersion: desk.DeliveryVersion})
	wake := native.WakeEvent{Payload: payload}
	for i := range 2 {
		if err := handleOwnerPreReviewWake(ctx, host, wake); err != nil {
			t.Fatal(err)
		}
		svc.checks.wg.Wait()
		got, found, err := store.Item(desk.ID)
		if err != nil || !found || got.Acceptance.State != "failed" || got.Acceptance.Commit != head || got.PreReviewTurn != (protocol.TurnID{}) || got.Revision != desk.Revision+2 {
			t.Fatalf("wake %d: check=%+v, revision=%d, err=%v", i, got.Acceptance, got.Revision, err)
		}
	}
	card = check(card, "failed")
	if card.Status != assistant.InReview || strings.Contains(card.Acceptance.Detail, "missing-test") {
		t.Fatal("failure must pause and redact arguments")
	}
	if _, err := svc.mergeTaskWorktree(ctx, host, card, card.Revision); err == nil {
		t.Fatal("merge after failure")
	}
	ch.AcceptanceCommands = "git diff --exit-code\ngit rev-parse --verify HEAD"
	if _, err := store.SaveCharter(ch, ch.Revision); err != nil {
		t.Fatal(err)
	}
	card = check(card, "passed")
	if card.Acceptance.Commit != head || svc.checkAcceptanceCurrent(ctx, host, card) != nil {
		t.Fatal("missing proof")
	}
	run(source, "commit", "--allow-empty", "-m", "advance")
	if svc.checkAcceptanceCurrent(ctx, host, card) == nil {
		t.Fatal("new commit accepted")
	}
	bc := boardCallCtx{s: svc, host: host, ctx: ctx, user: protocol.User{Local: true}, nodeID: host.LocalNodeID()}
	if report := bc.taskReport(card); report.Acceptance.State != "blocked" || !report.Acceptance.CanRecheck || report.NeedsOwnerReview {
		t.Fatalf("stale mobile report: %+v", report.Acceptance)
	}
	if stored, found, err := store.Item(card.ID); err != nil || !found || stored.Revision != card.Revision || stored.Acceptance != card.Acceptance {
		t.Fatalf("reading a report changed the task: %+v, %v", stored.Acceptance, err)
	}
	if _, err := svc.mergeTaskWorktree(ctx, host, card, card.Revision); err == nil {
		t.Fatal("accepted a changed checkout")
	}
	stale, _, err := store.Item(card.ID)
	if err != nil || stale.Acceptance.State != "blocked" || !stale.NeedsDeliveryCheck(assistant.AcceptanceRuleHash(ch.AcceptanceCommands)) || stale.Revision != card.Revision+1 {
		t.Fatalf("stale proof not marked for retry: %+v, %v", stale.Acceptance, err)
	}
	check(stale, "blocked")
	if run(main, "rev-parse", "HEAD") == head {
		t.Fatal("unexpected merge")
	}
}

func importSelfDelivery(t *testing.T, host *cardGitHost, store *assistant.Store, commands string) (assistant.Item, protocol.ProjectTaskWork) {
	t.Helper()
	if _, err := store.SaveCharter(assistant.Charter{Project: host.project, AcceptanceCommands: commands}, 0); err != nil {
		t.Fatal(err)
	}
	work := protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Revision: 1, Project: host.project, Worktree: host.mainWT, Branch: "main", Title: "Deliver",
		State: protocol.ProjectTaskWorkSubmitted, Session: new(protocol.SessionID{5}), Turn: new(protocol.TurnID{6}), Detail: "Ready",
	}
	_, item, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), work, "self")
	if err != nil || item.PreReviewStatus != "" || item.Acceptance.State != "pending" || item.Acceptance.DeliveryVersion != item.DeliveryVersion {
		t.Fatalf("missing durable check reservation: %+v, %v", item.Acceptance, err)
	}
	return item, work
}

func TestRecoverSelfDeliveryChecks(t *testing.T) {
	for _, scenario := range []string{"restart", "replay", "running", "changed rules", "removed rules"} {
		t.Run(scenario, func(t *testing.T) {
			host, svc, store, run := newDeliveryGitHost(t)
			const command = "git diff --exit-code"
			card, work := importSelfDelivery(t, host, store, command)
			hash := assistant.AcceptanceRuleHash(command)
			ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
			if scenario == "running" {
				if _, _, err := store.StartAcceptance(ctx, card, hash); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "changed rules" || scenario == "removed rules" {
				ch, _, err := store.ReadCharter(card.Project)
				if err != nil {
					t.Fatal(err)
				}
				ch.AcceptanceCommands = "git status"
				if scenario == "removed rules" {
					ch.AcceptanceCommands = ""
				}
				if _, err := store.SaveCharter(ch, ch.Revision); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "replay" {
				svc.OnProjectTaskWorkReported(ctx, work)
			} else {
				svc.recoverPendingPreReviews(ctx)
			}
			svc.checks.wg.Wait()
			got, _, err := store.Item(card.ID)
			if err != nil || got.Status != assistant.InReview || got.Delivery != card.Delivery {
				t.Fatalf("unexpected delivery: %s %v", got.Status, err)
			}
			if scenario == "changed rules" || scenario == "removed rules" {
				if got.Acceptance.State != "blocked" || len(host.commands) != 0 {
					t.Fatalf("ran replacement commands on restart: %+v, %v", got.Acceptance, host.commands)
				}
				if scenario == "removed rules" && (!got.NeedsOwnerReview() || got.RequestedReviewAction() != assistant.OwnerActionConfirm || got.OwnerAsk != "") {
					t.Fatalf("missing manual confirmation after removing checks: %q, %q", got.OwnerAction, got.OwnerAsk)
				}
			} else if !got.HasDeliveryProof(hash) || got.Acceptance.Commit != run(host.main, "rev-parse", "HEAD") {
				t.Fatalf("missing result after recovery: %+v", got.Acceptance)
			}
			svc.recoverPendingPreReviews(ctx)
			svc.OnProjectTaskWorkReported(ctx, work)
			svc.checks.wg.Wait()
			if again, _, err := store.Item(card.ID); err != nil || again.Revision != got.Revision || again.Acceptance != got.Acceptance {
				t.Fatalf("duplicated a finished check: %+v, %v", again.Acceptance, err)
			}
		})
	}
}

type checkCancellationHost struct{ *cardGitHost }

func (h *checkCancellationHost) StopSession(context.Context, protocol.SessionID) error { return nil }

func TestCancelCardStopsRunningDeliveryChecks(t *testing.T) {
	base, svc, store, _ := newDeliveryGitHost(t)
	host := &checkCancellationHost{base}
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	helper := fmt.Sprintf(`"%s" "-test.run=^TestAcceptanceHelper$" -- `, binary)
	commands := helper + `checkpoint "` + root + `"` + "\n" + helper + `mark "` + root + `"`
	card, _ := importSelfDelivery(t, base, store, commands)
	call := func(action string, item assistant.Item) {
		t.Helper()
		raw, _ := json.Marshal(map[string]uint64{"item": item.ID, "revision": item.Revision})
		if _, err := svc.Call(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, Action: action, Input: raw}); err != nil {
			t.Fatal(err)
		}
	}
	call("card_recheck", card)
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(root, "started")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("delivery check did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	running, _, err := store.Item(card.ID)
	if err != nil || running.Acceptance.State != "running" {
		t.Fatalf("check not running: %+v %v", running.Acceptance, err)
	}
	svc.checks.mu.Lock()
	job := svc.checks.active[card.ID]
	svc.checks.mu.Unlock()
	if job == nil {
		t.Fatal("no active process")
	}
	call("card_cancel", running)
	select {
	case <-job.stopped:
	default:
		t.Fatal("cancel returned while a check still owned the worktree")
	}
	svc.checks.wg.Wait()
	after, _, err := store.Item(card.ID)
	if err != nil || after.Status != assistant.Cancelled || after.Acceptance.State != "" {
		t.Fatalf("unexpected final state: %s %+v %v", after.Status, after.Acceptance, err)
	}
	if _, err := os.Stat(filepath.Join(root, "finished")); !os.IsNotExist(err) {
		t.Fatalf("check ran past cancellation: %v", err)
	}
}
