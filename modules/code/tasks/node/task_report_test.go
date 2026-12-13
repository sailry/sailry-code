package tasksnode

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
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

func TestFeedbackDetailAuthorizesInboxAndLinkedTriage(t *testing.T) {
	p, q := protocol.ProjectID{2}, protocol.ProjectID{3}
	h, s, st := newWorkHost(t, map[protocol.ProjectID]string{p: "Visible"})
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), h, "")
	tri := func(project protocol.ProjectID, label string) assistant.TriageItem {
		t.Helper()
		rows, e := st.UpsertTriageItems(h.nodeID, project, "", []assistant.TriageItem{{Ref: protocol.ExternalRef{Provider: "github", Kind: "issue", ID: label}, Title: label, Summary: "complete source detail"}}, 100)
		if e != nil || len(rows) != 1 {
			t.Fatalf("seed triage: %v %v", rows, e)
		}
		return rows[0]
	}
	hidden := tri(q, "hidden")
	visible := tri(p, "visible")
	standalone := tri(p, "standalone")
	private := tri(q, "private")
	add := func(id uint64, project protocol.ProjectID) assistant.InboxItem {
		t.Helper()
		v, _, e := st.UpsertInboxItem(assistant.InboxItem{Project: project, Kind: assistant.InboxDecision, Title: "historical", Body: "full body", TriageID: id})
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	first := add(hidden.ID, p)
	second := add(visible.ID, p)
	if _, e := st.ResolveInboxItem(second.ID, assistant.InboxResolved); e != nil {
		t.Fatal(e)
	}
	call := func(id uint64) (*assistant.InboxItem, *assistant.TriageItem, error) {
		t.Helper()
		args, _ := json.Marshal(map[string]uint64{"id": id})
		o, events, e := s.CallWithEvents(ctx, h.nodeID, protocol.NewRequestID(), protocol.NativeModuleCall{Scope: protocol.NativeModuleScopeProfile, Action: "inbox_detail", ReadOnly: true, Input: args})
		if len(events) != 0 {
			t.Fatal(events)
		}
		if e != nil {
			return nil, nil, e
		}
		var d struct {
			Inbox  *assistant.InboxItem
			Triage *assistant.TriageItem
		}
		if e = json.Unmarshal(o, &d); e != nil {
			t.Fatal(e)
		}
		return d.Inbox, d.Triage, nil
	}
	if row, linked, e := call(first.ID); e != nil || row == nil || linked != nil {
		t.Fatalf("cross-project join: %v %v %v", row, linked, e)
	}
	if row, linked, e := call(second.ID); e != nil || row == nil || row.State != assistant.InboxResolved || row.Body != "full body" || linked == nil || linked.ID != visible.ID || linked.Summary != visible.Summary {
		t.Fatalf("closed detail: %v %v %v", row, linked, e)
	}
	if row, linked, e := call(standalone.ID); e != nil || row != nil || linked == nil || linked.ID != standalone.ID {
		t.Fatalf("direct triage: %v %v %v", row, linked, e)
	}
	if _, _, e := call(private.ID); !faultIs(e, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("unauthorized triage: %v", e)
	}
	other := add(visible.ID, q)
	if _, _, e := call(other.ID); !faultIs(e, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("unauthorized inbox: %v", e)
	}
	// Even in a shared project, feedback for a controller-private executor is not shared.
	remote := protocol.NodeID{77}
	session := protocol.SessionID{78}
	w := protocol.ProjectTaskWork{ID: protocol.NewRequestID(), Project: p, Session: &session, ExecutionNode: &remote, ModelExecutor: true, Title: "private", State: protocol.ProjectTaskWorkInProgress, Revision: 1}
	_, card, _, e := st.ImportNodeWorkDetailed(h.nodeID, w)
	if e != nil {
		t.Fatal(e)
	}
	row, _, e := st.UpsertInboxItem(assistant.InboxItem{Project: p, Item: card.ID, Kind: assistant.InboxDecision, Title: "controller only", Body: "private content"})
	if e != nil {
		t.Fatal(e)
	}
	h.user = protocol.User{ID: protocol.UserID{7}, State: "active"}
	if _, _, e := call(row.ID); !faultIs(e, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("shared project disclosed controller inbox: %v", e)
	}
	if _, _, e := call(9999); !faultIs(e, protocol.ErrorCodeNotFound) {
		t.Fatalf("missing detail: %v", e)
	}
}

func TestDismissLateDeliveryBoardContract(t *testing.T) {
	p := protocol.ProjectID{3}
	h, s, st := newWorkHost(t, map[protocol.ProjectID]string{p: "Visible"})
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), h, "")
	w := protocol.ProjectTaskWork{ID: protocol.NewRequestID(), Project: p, Session: new(protocol.SessionID{4}), Role: &protocol.RoleReference{ID: protocol.RoleID{5}, Revision: 1}, Title: "Inspect", Message: "Inspect", State: protocol.ProjectTaskWorkInProgress, Revision: 1, CreatedAt: 100, UpdatedAt: 110}
	_, item, _, e := st.ImportNodeWorkDetailed(h.nodeID, w)
	if e != nil {
		t.Fatal(e)
	}
	item, e = st.Edit(item.ID, item.Revision, assistant.Draft{Project: item.Project, ExecutionNode: item.ExecutionNode, Title: item.Title, Description: item.Description, Owner: item.Owner, AcceptanceCriteria: []string{"build passes", "retry tested"}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = st.Move(item.ID, item.Revision, assistant.Done); e != nil {
		t.Fatal(e)
	}
	w.Revision++
	w.State = protocol.ProjectTaskWorkSubmitted
	w.ReportTurn = new(protocol.TurnID{8})
	w.ReportTurnStartedAt = 200
	w.Detail = "late patch"
	_, late, effect, e := st.ImportNodeWorkDetailed(h.nodeID, w)
	if e != nil || !effect.AppliedLateDelivery {
		t.Fatalf("late: %+v %v", effect, e)
	}
	call := func(action string, rev uint64, read bool) (json.RawMessage, []protocol.Event, error) {
		args, _ := json.Marshal(map[string]uint64{"item": item.ID, "revision": rev})
		return s.CallWithEvents(ctx, h.nodeID, protocol.NewRequestID(), protocol.NativeModuleCall{Scope: protocol.NativeModuleScopeProfile, Action: action, ReadOnly: read, Input: args})
	}
	report, _, e := call("task_report", 0, true)
	var r struct {
		Criteria []string `json:"acceptance_criteria"`
		Pending  string   `json:"pending_delivery"`
		Needs    bool     `json:"needs_owner_review"`
	}
	if e != nil || json.Unmarshal(report, &r) != nil || !slices.Equal(r.Criteria, []string{"build passes", "retry tested"}) || r.Pending != w.Detail || !r.Needs {
		t.Fatalf("report %s %v", report, e)
	}
	const action = "card_dismiss_late_delivery"
	if _, _, e = call(action, late.Revision, true); !faultIs(e, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("read-only mutation: %v", e)
	}
	if _, _, e = call(action, late.Revision-1, false); !faultIs(e, protocol.ErrorCodeConflict) {
		t.Fatalf("stale: %v", e)
	}
	h.user = protocol.User{ID: protocol.UserID{3}, State: "active"}
	if _, _, e = call(action, late.Revision, false); !faultIs(e, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("foreign owner: %v", e)
	}
	h.user = protocol.User{Local: true, ID: protocol.UserID{1}}
	result, events, e := call(action, late.Revision, false)
	var done assistant.Item
	if e != nil || json.Unmarshal(result, &done) != nil || done.Status != assistant.Done || done.Delivery != "" || done.PendingDelivery != "" || done.NeedsOwnerReview() || len(events) != 1 {
		t.Fatalf("dismiss: %s %v %v", result, events, e)
	}
	if open, e := st.ListInbox(p, false); e != nil || len(open) != 0 {
		t.Fatalf("pending notice: %v %v", open, e)
	}
	if _, _, e = call(action, done.Revision, false); !faultIs(e, protocol.ErrorCodeConflict) {
		t.Fatalf("repeat dismissal: %v", e)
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

func TestTaskReportGatesAcceptanceOnDeliveryChecks(t *testing.T) {
	project := protocol.ProjectID{11}
	host, svc, store := newWorkHost(t, map[protocol.ProjectID]string{project: "Tests"})
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	item, err := store.Create(assistant.Draft{Node: host.nodeID, Project: project, Title: "Delivery", Owner: "self"})
	if err != nil {
		t.Fatal(err)
	}
	item, err = store.Move(item.ID, item.Revision, assistant.InProgress)
	if err != nil {
		t.Fatal(err)
	}
	item, err = store.Deliver(item.ID, item.Revision, "Ready")
	if err != nil {
		t.Fatal(err)
	}
	check := func(state string, canRecheck, canConfirm bool) {
		t.Helper()
		raw, _ := json.Marshal(map[string]uint64{"item": item.ID})
		out, events, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{
			Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, Action: "task_report", Input: raw, ReadOnly: true,
		})
		var report taskReport
		if err != nil || json.Unmarshal(out, &report) != nil || len(events) != 0 {
			t.Fatalf("report: %s %v", out, err)
		}
		if report.Acceptance.State != state || report.Acceptance.CanRecheck != canRecheck ||
			report.NeedsOwnerReview != canConfirm || (report.OwnerAction == assistant.OwnerActionConfirm) != canConfirm ||
			report.OwnerAsk != "" || report.Revision != item.Revision {
			t.Fatalf("state %q, retry %t, confirm %t: %s", state, canRecheck, canConfirm, out)
		}
	}
	check("", false, true)
	charter, err := store.SaveCharter(assistant.Charter{Project: project, AcceptanceCommands: "git diff --exit-code"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	check("pending", true, false)
	item, _, err = store.StartAcceptance(ctx, item, assistant.AcceptanceRuleHash(charter.AcceptanceCommands))
	if err != nil {
		t.Fatal(err)
	}
	check("running", false, false)
	failure := item.Acceptance
	failure.State, failure.Detail = "failed", "Delivery checks failed."
	item, _, err = store.FinishAcceptance(ctx, item, failure)
	if err != nil {
		t.Fatal(err)
	}
	check("failed", true, false)
	host.user = protocol.User{ID: protocol.UserID{2}, State: "active"}
	check("failed", false, false)
}

func TestTaskReportStaleProofDoesNotMutateDelivery(t *testing.T) {
	project := protocol.ProjectID{12}
	host, svc, store := newWorkHost(t, map[protocol.ProjectID]string{project: "Tests"})
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	if _, err := store.SaveCharter(assistant.Charter{Project: project, AcceptanceCommands: "git diff --exit-code"}, 0); err != nil {
		t.Fatal(err)
	}
	bc := boardCallCtx{s: svc, host: host, ctx: ctx, user: protocol.User{Local: true}, nodeID: host.nodeID}
	item := assistant.Item{
		Node: host.nodeID, Project: project, ID: 7, Revision: 2, Status: assistant.InReview, Owner: "self",
		Acceptance: assistant.AcceptanceResult{State: "passed", RuleHash: assistant.AcceptanceRuleHash("old command"), Commit: "old"},
	}
	report := bc.taskReport(item)
	if report.Acceptance.State != "blocked" || !report.Acceptance.CanRecheck || report.OwnerAction != "" || report.NeedsOwnerReview {
		t.Fatalf("stale check: %+v", report)
	}
	item.Acceptance.RuleHash = assistant.AcceptanceRuleHash("git diff --exit-code")
	if unverified := bc.taskReport(item); unverified.Acceptance.State != "blocked" || !unverified.Acceptance.CanRecheck || unverified.NeedsOwnerReview {
		t.Fatalf("missing local checkout: %+v", unverified)
	}
	item.PreReviewTurn = protocol.TurnID{9}
	if reviewing := bc.taskReport(item); reviewing.Acceptance.CanRecheck || reviewing.NeedsOwnerReview {
		t.Fatalf("active review: %+v", reviewing)
	}
	item.PreReviewTurn = protocol.TurnID{}
	item.ExecutionNode = protocol.NodeID{7}
	if remote := bc.taskReport(item); remote.Acceptance.CanRecheck || remote.NeedsOwnerReview {
		t.Fatalf("remote checkout: %+v", remote)
	}
}

func TestTaskReportMobileQuestion(t *testing.T) {
	project := protocol.ProjectID{11}
	host, svc, store := newWorkHost(t, map[protocol.ProjectID]string{project: "Test"})
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	item := importWaitingTask(t, store, host.nodeID, project, protocol.SessionID{7}, "Review", "Question")
	item, _, err := store.MarkNeedsInputWithOptionsDelta(item.ID, item.Revision, strings.Repeat("Question ", 50), []string{"One", "Two"})
	if err != nil {
		t.Fatal(err)
	}
	var report, got taskReport
	for _, include := range []bool{false, true} {
		key := map[string]any{"item": item.ID}
		if include {
			key["include_question"] = true
		}
		input, err := json.Marshal(key)
		if err != nil {
			t.Fatal(err)
		}
		raw, events, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, ReadOnly: true, Action: "task_report", Input: input})
		if err != nil || len(events) > 0 || json.Unmarshal(raw, &got) != nil {
			t.Fatalf("reading task question: %v", err)
		}
		if !include {
			if got.NeedsInput != "" || !got.NeedsInputOptions.IsZero() {
				t.Fatal("question unexpectedly included by default")
			}
			report = got
		} else if got.NeedsInput != item.NeedsInput || got.NeedsInputOptions != item.NeedsInputOptions {
			t.Fatalf("incomplete question: %+v", got)
		}
	}
	for _, readOnly := range []bool{true, false} {
		report.ReadOnly = readOnly
		if !readOnly {
			item.NeedsInput = strings.Repeat("x", protocol.NativeModuleJSONLimit)
		}
		raw, _, err := report.withQuestion(item)
		got = taskReport{}
		if err != nil || json.Unmarshal(raw, &got) != nil || got.NeedsInput != "" || !got.NeedsInputOptions.IsZero() || got.ID != item.ID || got.ReadOnly != readOnly {
			t.Fatalf("unavailable question: %v", err)
		}
	}
}
