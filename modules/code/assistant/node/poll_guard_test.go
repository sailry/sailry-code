package assistantnode

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"charm.land/fantasy"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type pollGuardTestHost struct {
	preReviewTestHost
}

func (h *pollGuardTestHost) ScopedTool(_ *native.AgentInvocation, cfg native.ScopedToolConfig) (native.Tool, error) {
	return native.Tool{
		Definition:      fantasy.FunctionTool{Name: cfg.Spec.Name},
		SchemaJSON:      cfg.Spec.Parameters,
		TurnInstruction: cfg.TurnInstruction,
	}, nil
}

func TestDispatchBlocksSameTurnTaskPollingAndHidesPreReviewToolsInChat(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	project := protocol.ProjectID{7}
	teamID := protocol.TeamID{3}
	leadID := protocol.RoleID{1}
	execSess := protocol.SessionID{42}
	dispatchTurn := protocol.TurnID{99}
	now := time.Now()

	host := &pollGuardTestHost{
		preReviewTestHost: preReviewTestHost{
			p2FakeHost: p2FakeHost{
				fakeCommandCenterHost: fakeCommandCenterHost{
					projects: map[protocol.ProjectID]string{project: "sailry-code"},
					roles:    []protocol.RoleProfile{{ID: leadID, Revision: 1, Key: "assistant", Name: "通用助手"}},
					teams:    []protocol.TeamProfile{{ID: teamID, Revision: 1, Name: "技术团队", Members: []protocol.RoleID{leadID}, Lead: &leadID}},
				},
			},
			transcripts: map[protocol.SessionID][]native.SessionTranscriptEntry{
				execSess: {{Sequence: 1, Author: "assistant", Text: "Running baseline checks"}},
			},
		},
	}
	svc := &BoardService{host: host, store: store}
	host.svc = svc

	// Interactive Squad Lead turn.
	chatInv := &native.AgentInvocation{
		Session: protocol.Session{
			ID: protocol.SessionID{10},
			Association: &protocol.ConversationAssociation{
				Namespace: "sailry-code",
				Kind:      assistant.SquadDeskAssociation,
				ID:        teamID.String(),
			},
		},
	}
	chatInv.Run.Turn = dispatchTurn
	chatInv.Turn.Roles.Team = &protocol.TeamReference{ID: teamID, Revision: 1}
	chatInv.Turn.Roles.SelectedRole = leadID
	chatInv.Turn.Roles.ReplySpeaker = "通用助手"

	tools, err := (module{}).ToolsForTurn(t.Context(), host, chatInv)
	if err != nil {
		t.Fatalf("ToolsForTurn(chatInv) failed: %v", err)
	}
	toolMap := make(map[string]native.Tool, len(tools))
	for _, tl := range tools {
		toolMap[tl.Definition.Name] = tl
	}
	for _, forbidden := range []string{"complete_task_pre_review", "complete_batch_synthesis", "request_task_input"} {
		if _, leaked := toolMap[forbidden]; leaked {
			t.Fatalf("interactive squad chat leaked background pre-review tool %q", forbidden)
		}
	}
	readTool, ok := toolMap["read_task_session"]
	if !ok {
		t.Fatal("read_task_session missing from squad chat tools")
	}
	listTool, ok := toolMap["list_project_tasks"]
	if !ok {
		t.Fatal("list_project_tasks missing from squad chat tools")
	}

	// Simulate task #1 dispatched in this exact turn (SourceTurn == dispatchTurn).
	rev := uint64(1)
	workID := protocol.RequestID{55}
	_, item, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID:          workID,
		Revision:    1,
		Project:     project,
		Title:       "Wire right panel browser and artifact preview",
		State:       protocol.ProjectTaskWorkInProgress,
		Team:        &protocol.TeamSelection{ID: teamID, Revision: &rev},
		SourceGroup: &teamID,
		SourceTurn:  &dispatchTurn,
		Session:     &execSess,
		CreatedAt:   now.UnixMilli(),
		UpdatedAt:   now.UnixMilli(),
	}, "team:"+teamID.String())
	if err != nil {
		t.Fatalf("ImportNodeWorkDetailedWithOwner failed: %v", err)
	}

	// Also verify wrapAsyncDispatchTool enriches dispatch output and records guard state.
	guard := newTurnTaskPollGuard(chatInv)
	fakeDispatch := wrapAsyncDispatchTool(native.Tool{
		Execute: func(context.Context, native.ToolRequest) native.ToolResult {
			return native.ToolResult{Value: map[string]any{
				"item":    item.ID,
				"session": execSess.String(),
				"project": project.String(),
				"status":  string(protocol.ConversationStatusQueued),
				"work":    map[string]any{"id": workID.String()},
			}}
		},
	}, guard)
	dRes := fakeDispatch.Execute(t.Context(), native.ToolRequest{ID: "d1", Name: "dispatch_project_task"})
	rawDispatch, _ := json.Marshal(dRes.Value)
	if !strings.Contains(string(rawDispatch), `"delivery_mode":"async_event_driven"`) || !strings.Contains(string(rawDispatch), "do NOT call list_project_tasks or read_task_session") {
		t.Fatalf("dispatch result missing async anti-polling guidance: %s", string(rawDispatch))
	}

	// 1st same-turn read_task_session call is immediately blocked without transcript entries.
	readArgs, _ := json.Marshal(map[string]any{"item": item.ID})
	r1 := readTool.Execute(t.Context(), native.ToolRequest{ID: "r1", Name: "read_task_session", Arguments: readArgs})
	if r1.Error {
		t.Fatalf("expected structured polling_blocked notice on 1st call, got error: %+v", r1)
	}
	rawR1, _ := json.Marshal(r1.Value)
	if !strings.Contains(string(rawR1), `"polling_blocked":true`) || strings.Contains(string(rawR1), "Running baseline checks") {
		t.Fatalf("same-turn read_task_session leaked transcript or missed polling_blocked: %s", string(rawR1))
	}
	// 2nd stubborn same-turn read_task_session call hard-errors to break any loop.
	r2 := readTool.Execute(t.Context(), native.ToolRequest{ID: "r2", Name: "read_task_session", Arguments: readArgs})
	if r2.Failure == nil {
		t.Fatalf("expected 2nd same-turn poll to return hard failure, got: %+v", r2)
	}

	// Later status-check turn: allows 1 snapshot read with guidance, blocks 2nd poll in same turn.
	laterInv := *chatInv
	laterInv.Run.Turn = protocol.TurnID{100}
	laterTools, err := (module{}).ToolsForTurn(t.Context(), host, &laterInv)
	if err != nil {
		t.Fatalf("ToolsForTurn(laterInv) failed: %v", err)
	}
	var laterRead native.Tool
	for _, tl := range laterTools {
		if tl.Definition.Name == "read_task_session" {
			laterRead = tl
		}
	}
	lr1 := laterRead.Execute(t.Context(), native.ToolRequest{ID: "lr1", Name: "read_task_session", Arguments: readArgs})
	rawLR1, _ := json.Marshal(lr1.Value)
	if lr1.Error || !strings.Contains(string(rawLR1), "Running baseline checks") || !strings.Contains(string(rawLR1), "do NOT call read_task_session again") {
		t.Fatalf("later-turn 1st snapshot read failed: %s", string(rawLR1))
	}
	lr2 := laterRead.Execute(t.Context(), native.ToolRequest{ID: "lr2", Name: "read_task_session", Arguments: readArgs})
	rawLR2, _ := json.Marshal(lr2.Value)
	if lr2.Error || !strings.Contains(string(rawLR2), `"polling_blocked":true`) {
		t.Fatalf("later-turn 2nd poll should be blocked: %s", string(rawLR2))
	}

	// Verify list_project_tasks post-dispatch polling is also blocked.
	_ = listTool
	listGuard := wrapBoardReadPollGuard(native.Tool{
		Execute: func(context.Context, native.ToolRequest) native.ToolResult {
			return native.ToolResult{Value: map[string]any{"ok": true}}
		},
	}, guard)
	lRes := listGuard.Execute(t.Context(), native.ToolRequest{ID: "l1", Name: "list_project_tasks", Arguments: json.RawMessage(`{}`)})
	rawL1, _ := json.Marshal(lRes.Value)
	if !strings.Contains(string(rawL1), `"polling_blocked":true`) {
		t.Fatalf("post-dispatch list_project_tasks poll was not blocked: %s", string(rawL1))
	}
}

func TestInterruptedExecutionSessionVisibleToBotAndNotReportedAsRunning(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	project := protocol.ProjectID{8}
	teamID := protocol.TeamID{4}
	leadID := protocol.RoleID{2}
	execSess := protocol.SessionID{43}
	now := time.Now()

	interruptedSession := protocol.Session{ID: execSess}
	interruptedSession.Activity.Run = &protocol.ConversationRun{
		Session: execSess,
		Status:  protocol.ConversationStatusInterrupted,
	}
	interruptedSession.Activity.QueuePaused = true

	host := &pollGuardTestHost{
		preReviewTestHost: preReviewTestHost{
			p2FakeHost: p2FakeHost{
				fakeCommandCenterHost: fakeCommandCenterHost{
					projects: map[protocol.ProjectID]string{project: "sailry-code"},
					roles:    []protocol.RoleProfile{{ID: leadID, Revision: 1, Key: "assistant", Name: "Coordinator"}},
					teams:    []protocol.TeamProfile{{ID: teamID, Revision: 1, Name: "Tech Squad", Members: []protocol.RoleID{leadID}, Lead: &leadID}},
				},
			},
			sessionsByID: map[protocol.SessionID]protocol.Session{
				execSess: interruptedSession,
			},
			transcripts: map[protocol.SessionID][]native.SessionTranscriptEntry{
				execSess: {{Sequence: 1, Author: "assistant", Text: "Adding cross-project isolation regression"}},
			},
		},
	}
	svc := &BoardService{host: host, store: store}
	host.svc = svc

	rev := uint64(1)
	workID := protocol.RequestID{56}
	_, item, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID:          workID,
		Revision:    1,
		Project:     project,
		Title:       "Wire right panel browser and artifact preview",
		State:       protocol.ProjectTaskWorkInProgress,
		Team:        &protocol.TeamSelection{ID: teamID, Revision: &rev},
		SourceGroup: &teamID,
		Session:     &execSess,
		CreatedAt:   now.UnixMilli(),
		UpdatedAt:   now.UnixMilli(),
	}, "team:"+teamID.String())
	if err != nil {
		t.Fatalf("ImportNodeWorkDetailedWithOwner failed: %v", err)
	}

	chatInv := &native.AgentInvocation{
		Session: protocol.Session{
			ID: protocol.SessionID{11},
			Association: &protocol.ConversationAssociation{
				Namespace: "sailry-code",
				Kind:      assistant.SquadDeskAssociation,
				ID:        teamID.String(),
			},
		},
	}
	chatInv.Run.Turn = protocol.TurnID{101}
	chatInv.Turn.Roles.Team = &protocol.TeamReference{ID: teamID, Revision: 1}
	chatInv.Turn.Roles.SelectedRole = leadID
	chatInv.Turn.Roles.ReplySpeaker = "Coordinator"

	tools, err := (module{}).ToolsForTurn(t.Context(), host, chatInv)
	if err != nil {
		t.Fatalf("ToolsForTurn failed: %v", err)
	}
	toolMap := make(map[string]native.Tool, len(tools))
	for _, tl := range tools {
		toolMap[tl.Definition.Name] = tl
	}

	// 1. list_project_tasks exposes live session_status="interrupted" and session_running=false.
	listRes := toolMap["list_project_tasks"].Execute(t.Context(), native.ToolRequest{ID: "l-int", Name: "list_project_tasks", Arguments: json.RawMessage(`{}`)})
	rawList, _ := json.Marshal(listRes.Value)
	if listRes.Error || !strings.Contains(string(rawList), `"session_status":"interrupted"`) || !strings.Contains(string(rawList), `"session_running":false`) {
		t.Fatalf("list_project_tasks missed live interrupted session status: %s", string(rawList))
	}

	// 2. read_task_session exposes session_status="interrupted", session_running=false,
	// and guides the Bot to resume with return_task_for_rework instead of claiming it is running.
	readArgs, _ := json.Marshal(map[string]any{"item": item.ID})
	readRes := toolMap["read_task_session"].Execute(t.Context(), native.ToolRequest{ID: "r-int", Name: "read_task_session", Arguments: readArgs})
	rawRead, _ := json.Marshal(readRes.Value)
	if readRes.Error || !strings.Contains(string(rawRead), `"session_status":"interrupted"`) || !strings.Contains(string(rawRead), `"session_running":false`) || !strings.Contains(string(rawRead), "NOT running") || !strings.Contains(string(rawRead), "return_task_for_rework") {
		t.Fatalf("read_task_session did not expose interrupted state and recovery guidance: %s", string(rawRead))
	}
}
