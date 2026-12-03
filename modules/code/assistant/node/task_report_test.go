package assistantnode

import (
	"encoding/json"
	"errors"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

func TestTaskReportResolvesItsDesktopCardAndEnforcesControllerOwnership(t *testing.T) {
	host, svc, store := newWorkHost(t, nil)
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	executor, project := protocol.NodeID{7}, protocol.ProjectID{11}
	session, turn := protocol.SessionID{3}, protocol.TurnID{9}
	work := protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Project: project, Session: &session, Turn: &turn, ExecutionNode: &executor,
		Title: "Delivery", Message: "Check the changes", Detail: "Eight checks passed", ModelExecutor: true,
		State: protocol.ProjectTaskWorkSubmitted, Revision: 2, CreatedAt: 1, UpdatedAt: 2,
	}
	if err := store.ImportNodeWork(host.nodeID, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatal(err)
	}
	card, found, err := store.ItemByAssignment(session)
	if err != nil || !found {
		t.Fatalf("missing desktop card: %v", err)
	}
	card, _, err = store.CompletePreReviewOutcomeWithDelta(card.ID, card.Revision, work.Detail, assistant.OwnerActionReply, "Which changes should ship?")
	if err != nil {
		t.Fatal(err)
	}
	call := func(key map[string]any) (taskReport, error) {
		t.Helper()
		input, err := json.Marshal(key)
		if err != nil {
			t.Fatal(err)
		}
		output, events, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{
			Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, ReadOnly: true, Action: "task_report", Input: input,
		})
		if err != nil {
			return taskReport{}, err
		}
		if len(events) > 0 {
			t.Fatal("a report read emitted an event")
		}
		var report taskReport
		err = json.Unmarshal(output, &report)
		return report, err
	}
	for _, key := range []map[string]any{{"item": card.ID}, {"work": work.ID}, {"session": session}} {
		report, err := call(key)
		if err != nil || report.ID != card.ID || report.ExecutionNode != executor || report.Session != session || report.Delivery != work.Detail ||
			report.Revision != card.Revision || !report.NeedsOwnerReview || report.OwnerAction != assistant.OwnerActionReply || report.OwnerAsk != card.OwnerAsk {
			t.Fatalf("read report %v: %+v, %v", key, report, err)
		}
	}
	card, err = store.Accept(card.ID, card.Revision, "Ship the reviewed scope")
	if err != nil {
		t.Fatal(err)
	}
	report, err := call(map[string]any{"item": card.ID})
	if err != nil || report.Revision != card.Revision || report.NeedsOwnerReview || report.OwnerAction != "" {
		t.Fatalf("finished report retained the owner's previous decision: %+v, %v", report, err)
	}
	host.user = protocol.User{ID: protocol.UserID{3}, State: "active"}
	var fault *protocol.Fault
	if _, err := call(map[string]any{"session": session}); !errors.As(err, &fault) || fault.Code != protocol.ErrorCodePermissionDenied {
		t.Fatalf("independent user read a desktop report: %v", err)
	}
	if _, err := call(map[string]any{"item": card.ID, "session": session}); !errors.As(err, &fault) || fault.Code != protocol.ErrorCodeInvalidRequest {
		t.Fatalf("ambiguous report lookup: %v", err)
	}
}

func TestTaskReportResolvesOlderDeliveryActions(t *testing.T) {
	item := assistant.Item{ID: 8, Revision: 4, Status: assistant.InReview, ManagedWorktree: true, Branch: "task/review"}
	if report := taskReportFor(item); !report.NeedsOwnerReview || report.OwnerAction != assistant.OwnerActionMerge {
		t.Fatalf("legacy branch delivery: %+v", report)
	}
	item.OwnerAsk = "Auto pre-review did not complete; please review before merging."
	if report := taskReportFor(item); report.OwnerAction != assistant.OwnerActionReply {
		t.Fatalf("legacy failed pre-review: %+v", report)
	}
	item.OwnerAsk, item.Branch, item.ManagedWorktree = "", "", false
	if report := taskReportFor(item); !report.NeedsOwnerReview || report.OwnerAction != assistant.OwnerActionConfirm {
		t.Fatalf("ordinary review: %+v", report)
	}
	item.PreReviewStatus = assistant.PreReviewPending
	if report := taskReportFor(item); report.NeedsOwnerReview || report.OwnerAction != "" {
		t.Fatalf("pending pre-review exposed an owner action: %+v", report)
	}
}
