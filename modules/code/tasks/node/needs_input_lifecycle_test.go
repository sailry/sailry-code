package tasksnode

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestNeedsInputAnswerClearsStatusResetsExecutionStateAndAllowsNextDelivery(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	project := protocol.ProjectID{0x12, 0x01}
	teamID := protocol.TeamID{0x22, 0x01}
	leadID := protocol.RoleID{0x32, 0x01}
	deskSess := protocol.SessionID{0x42, 0x01}
	execSess := protocol.SessionID{0x42, 0x02}
	teamKey := "team:" + teamID.String()
	now := time.Date(2026, 12, 3, 13, 0, 0, 0, time.UTC)

	deskSession := protocol.Session{
		ID: deskSess,
		Association: &protocol.ConversationAssociation{
			Namespace: "sailry-code",
			Kind:      assistant.SquadDeskAssociation,
			ID:        teamID.String(),
		},
	}
	deskSession.Roles.Team = &protocol.TeamReference{ID: teamID, Revision: 1}
	deskSession.Roles.SelectedRole = leadID

	base := &preReviewTestHost{
		p2FakeHost: p2FakeHost{
			fakeCommandCenterHost: fakeCommandCenterHost{
				projects: map[protocol.ProjectID]string{project: "sailry-code"},
				roles: []protocol.RoleProfile{
					{ID: leadID, Revision: 1, Name: "Lead Bot", Key: "lead"},
				},
				teams: []protocol.TeamProfile{
					{ID: teamID, Revision: 1, Name: "Tech Squad", Lead: &leadID, Members: []protocol.RoleID{leadID}},
				},
			},
		},
		sessionsByID: map[protocol.SessionID]protocol.Session{deskSess: deskSession, execSess: {ID: execSess, Config: protocol.SessionConfig{Permission: protocol.PermissionSmart}}},
		latestDesk:   map[string]protocol.SessionID{assistant.SquadDeskAssociation + ":" + teamID.String(): deskSess},
	}
	host := newIsolatedPreReviewHost(t, base)
	host.now = now
	svc := &BoardService{store: store, host: host}
	host.svc = svc

	workID := protocol.NewRequestID()
	startTurn := protocol.TurnID{0x62, 0x01}
	submitTurn := protocol.TurnID{0x62, 0x02}
	workStart := protocol.ProjectTaskWork{
		ID: workID, Revision: 1, Project: project, Title: "Right panel Browser & Artifact",
		Message: "Wire Browser and Artifact", State: protocol.ProjectTaskWorkInProgress,
		Source: &deskSess, Session: &execSess, Turn: &startTurn,
		Team: &protocol.TeamSelection{ID: teamID}, SourceGroup: &teamID,
		CreatedAt: now.UnixMilli(), UpdatedAt: now.UnixMilli(),
	}
	svc.OnProjectTaskWorkReported(t.Context(), workStart)

	// Executor submits round-1 report blocked on upstream Harness SDK -> ExecutionState becomes ExecutionDelivered.
	workSubmit1 := workStart
	workSubmit1.Revision = 2
	workSubmit1.State = protocol.ProjectTaskWorkSubmitted
	workSubmit1.Detail = "Blocked on upstream Harness SDK; awaiting owner authorization."
	workSubmit1.ReportTurn = &submitTurn
	workSubmit1.ReportTurnStartedAt = now.Add(time.Minute).UnixMilli()
	workSubmit1.UpdatedAt = now.Add(2 * time.Minute).UnixMilli()
	svc.OnProjectTaskWorkReported(t.Context(), workSubmit1)

	item, found, err := store.ItemByAssignment(execSess)
	if err != nil || !found || item.ExecutionState != assistant.ExecutionDelivered || item.Status != assistant.InReview {
		t.Fatalf("after first submit = (%+v, %v, %v)", item, found, err)
	}

	// Verify ownerPreReviewPrompt frames the Bot as a delivery coordinator (not a
	// subjective code reviewer), avoids re-asking already-granted authorizations,
	// guides request_task_input with structured options on ungranted blockers,
	// and forbids bouncing ungranted authorization blockers back with return_task_for_rework.
	prompt := ownerPreReviewPrompt("sailry-code", item, true, ownerPreReviewPayload{Item: item.ID, ReplyText: workSubmit1.Detail})
	if !strings.Contains(prompt, "NOT a code reviewer") ||
		!strings.Contains(prompt, "re-ask authorization the owner already granted") ||
		!strings.Contains(prompt, "ungranted authorization") ||
		!strings.Contains(prompt, "never for ungranted authorization blockers") ||
		!strings.Contains(prompt, "2-4 concise `options`") {
		t.Fatalf("pre-review prompt missing expected guidance: %q", prompt)
	}

	// Pre-review calls request_task_input -> Status=InProgress, NeedsInput set, ExecutionState reset from ExecutionDelivered, RecordNeedsInput written.
	hiddenInv := &native.AgentInvocation{
		Session: protocol.Session{
			ID: host.hiddenReviewID,
			Association: &protocol.ConversationAssociation{
				Namespace: "sailry-code",
				Kind:      ownerPreReviewAssociationKind,
				ID:        teamKey,
			},
		},
	}
	hiddenInv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: ownerPreReviewOriginLabel}
	hiddenInv.Turn.Roles.Team = &protocol.TeamReference{ID: teamID, Revision: 1}
	hiddenInv.Turn.Roles.SelectedRole = leadID
	hiddenTools, err := (module{}).ToolsForTurn(t.Context(), host, hiddenInv)
	if err != nil {
		t.Fatalf("hidden ToolsForTurn: %v", err)
	}
	var inputTool native.Tool
	for _, tl := range hiddenTools {
		if tl.Definition.Name == "request_task_input" {
			inputTool = tl
		}
	}
	// Reject >6 structured options cleanly.
	tooManyArgs, _ := json.Marshal(map[string]any{
		"item":     item.ID,
		"question": "Too many options?",
		"options":  []string{"1", "2", "3", "4", "5", "6", "7"},
	})
	if res := inputTool.Execute(t.Context(), native.ToolRequest{ID: "req-input-bad", Name: "request_task_input", Arguments: tooManyArgs}); !res.Error && res.Failure == nil {
		t.Fatalf("expected error for >6 options, got %+v", res)
	}

	wantOpts := []string{"A (推荐) 本地提交", "B 提上游评审", "C 暂停"}
	qArgs, _ := json.Marshal(map[string]any{
		"item":     item.ID,
		"question": "授权在本地 Harness 分支实现共享接口吗？",
		"options":  wantOpts,
	})
	if res := inputTool.Execute(t.Context(), native.ToolRequest{ID: "req-input-1", Name: "request_task_input", Arguments: qArgs}); res.Error {
		t.Fatalf("request_task_input failed: %+v", res)
	}
	waiting, _, _ := store.Item(item.ID)
	if waiting.Status != assistant.InProgress || waiting.NeedsInput == "" || waiting.ExecutionState != assistant.ExecutionStarted {
		t.Fatalf("after request_task_input = %+v", waiting)
	}
	if gotOpts := waiting.NeedsInputOptions.Slice(); len(gotOpts) != len(wantOpts) || gotOpts[0] != wantOpts[0] || gotOpts[2] != wantOpts[2] {
		t.Fatalf("NeedsInputOptions = %v, want %v", gotOpts, wantOpts)
	}
	if openInboxes, _ := store.ListInbox(project, false); len(openInboxes) != 1 {
		t.Fatalf("expected 1 open blocked inbox item, got %+v", openInboxes)
	}

	// Owner replies in group chat -> coordinator calls answer_task_question -> NeedsInput clears IMMEDIATELY, blocked inbox closes, RecordInputAnswered written.
	chatInv := &native.AgentInvocation{Session: deskSession}
	chatInv.Run.Turn = protocol.TurnID{0x62, 0x03}
	chatInv.Turn.Roles.Team = &protocol.TeamReference{ID: teamID, Revision: 1}
	chatInv.Turn.Roles.SelectedRole = leadID
	answerTool, err := buildAnswerTaskQuestionTool(catalogSpec(t, "answer_task_question"), host, svc, chatInv, protocol.ProjectID{}, false)
	if err != nil {
		t.Fatalf("buildAnswerTaskQuestionTool: %v", err)
	}
	aArgs, _ := json.Marshal(map[string]any{"session": execSess.String(), "answer": "授权在本地 Harness 联调并完成接入。"})
	if res := answerTool.Execute(t.Context(), native.ToolRequest{ID: "ans-1", Name: "answer_task_question", Arguments: aArgs}); res.Error || res.Failure != nil {
		t.Fatalf("answer_task_question failed: %+v", res)
	}

	resumed, _, _ := store.Item(item.ID)
	if resumed.Status != assistant.InProgress || resumed.NeedsInput != "" || resumed.NeedsInputOptions.Len() != 0 || resumed.ExecutionState != assistant.ExecutionStarted {
		t.Fatalf("after answer_task_question expected cleared NeedsInput/NeedsInputOptions and ExecutionStarted, got %+v", resumed)
	}
	if openInboxes, _ := store.ListInbox(project, false); len(openInboxes) != 0 {
		t.Fatalf("expected blocked inbox item closed after answer_task_question, got %+v", openInboxes)
	}
	firstKey := host.turns[len(host.turns)-1].IdempotencyKey
	if _, _, err := store.MarkNeedsInputWithDelta(item.ID, resumed.Revision, "What about the second change?"); err != nil {
		t.Fatal(err)
	}
	if res := answerTool.Execute(t.Context(), native.ToolRequest{ID: "ans-1", Name: "answer_task_question", Arguments: aArgs}); res.Failure != nil {
		t.Fatal(res.Failure)
	}
	if last := host.turns[len(host.turns)-1]; firstKey == "" || last.IdempotencyKey == firstKey {
		t.Fatal("an old receipt can acknowledge the reply to a newer question")
	}

	// Subsequent progress & submitted delivery from the resumed execution turn must NOT be dropped.
	resumedTurn := protocol.TurnID{0x62, 0x04}
	workProg := workStart
	workProg.Revision = 3
	workProg.State = protocol.ProjectTaskWorkInProgress
	workProg.Detail = "Implementing Harness shared opener"
	workProg.ReportTurn = &resumedTurn
	workProg.ReportTurnStartedAt = now.Add(3 * time.Minute).UnixMilli()
	workProg.UpdatedAt = now.Add(4 * time.Minute).UnixMilli()
	svc.OnProjectTaskWorkReported(t.Context(), workProg)

	afterProg, _, _ := store.Item(item.ID)
	if afterProg.Progress != "Implementing Harness shared opener" {
		t.Fatalf("progress update after answer was ignored: %+v", afterProg)
	}

	workSubmit2 := workProg
	workSubmit2.Revision = 4
	workSubmit2.State = protocol.ProjectTaskWorkSubmitted
	workSubmit2.Detail = "Implemented Harness & Code Browser/Artifact panel binding."
	workSubmit2.UpdatedAt = now.Add(5 * time.Minute).UnixMilli()
	svc.OnProjectTaskWorkReported(t.Context(), workSubmit2)

	afterSubmit2, _, _ := store.Item(item.ID)
	if afterSubmit2.Status != assistant.InReview || afterSubmit2.Delivery != workSubmit2.Detail || afterSubmit2.ExecutionState != assistant.ExecutionDelivered {
		t.Fatalf("second delivery after answer was not applied: %+v", afterSubmit2)
	}

	history, err := store.History(item.ID)
	if err != nil {
		t.Fatalf("store.History: %v", err)
	}
	var sawNeedsInput, sawAnswered bool
	for _, rec := range history {
		if rec.Kind == assistant.RecordNeedsInput {
			sawNeedsInput = true
		}
		if rec.Kind == assistant.RecordInputAnswered {
			sawAnswered = true
		}
	}
	if !sawNeedsInput || !sawAnswered {
		t.Fatalf("expected RecordNeedsInput and RecordInputAnswered in history, got %+v", history)
	}
}
