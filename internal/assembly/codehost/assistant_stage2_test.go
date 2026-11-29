package codehost_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/jonboulle/clockwork"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistantnode "github.com/sailry/sailry-code/modules/code/assistant/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestAssistantStage2L1L2ProjectDispatchScopeAndAllProjectStandingGrantGating(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	clock := clockwork.NewFakeClockAt(time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC))
	model := &p4UsageScriptModel{}

	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly:      codehost.Assembly(),
		DispatchClock: clock,
		Model:         func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) { return model, nil },
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	cfg := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	cfg.Mode = protocol.WorkModeCode
	seedP1bNodeDefaults(t, owner, cfg)

	alpha := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Alpha", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})
	beta := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Beta", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})

	// Alpha = act, Beta = propose.
	if _, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{
		"project": alpha.ID, "expected_revision": 0, "lead": assistant.LeadBot, "goal": "Act Alpha", "autonomy": assistant.AutonomyAct,
	}); fault != nil {
		t.Fatalf("charter_save Alpha failed: %+v", fault)
	}
	if _, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", beta.ID, map[string]any{
		"project": beta.ID, "expected_revision": 0, "lead": assistant.LeadBot, "goal": "Propose Beta", "autonomy": assistant.AutonomyPropose,
	}); fault != nil {
		t.Fatalf("charter_save Beta failed: %+v", fault)
	}

	// Create a Beta board card to test L1 item-start cross-project rejection.
	betaCard, fault := callAssistantBoard[assistant.Item](t, owner, "card_create", beta.ID, map[string]any{
		"title": "Beta private task", "project": beta.ID, "owner": "self",
	})
	if fault != nil {
		t.Fatalf("card_create Beta failed: %+v", fault)
	}

	// Create an ALL-PROJECTS standing approval grant for assistant + project_tasks.start!
	allGrant := nodetest.Do[nativeprotocol.StandingApproval](t, owner, protocol.Command{
		Kind: "create_standing_approval",
		Data: nativeprotocol.StandingApprovalDraft{
			Module:    "assistant",
			Operation: nativeprotocol.ToolOperationStartProjectTask,
			Scope:     nativeprotocol.StandingApprovalScope{}, // All projects
			Note:      "All-projects autonomous grant",
		},
	})

	// L1: Project A (act) lead tries to dispatch into Project B (fresh dispatch, item start, task start)
	// and with missing project — ALL MUST FAIL cleanly without starting any Beta session or consuming allGrant!
	fakeTaskID := nativeprotocol.NewRequestID()
	model.Reset(
		nodetest.Step{
			ID:   "l1-fresh-beta",
			Tool: "dispatch_project_task",
			Arguments: nodetest.Arguments(map[string]any{
				"project": beta.ID.String(),
				"message": "Sneak fresh dispatch into Beta.",
			}),
		},
		nodetest.Step{
			ID:   "l1-item-beta",
			Tool: "dispatch_project_task",
			Arguments: nodetest.Arguments(map[string]any{
				"project":  beta.ID.String(),
				"item":     betaCard.ID,
				"revision": betaCard.Revision,
				"message":  "Sneak item start into Beta.",
			}),
		},
		nodetest.Step{
			ID:   "l1-task-beta",
			Tool: "dispatch_project_task",
			Arguments: nodetest.Arguments(map[string]any{
				"project": beta.ID.String(),
				"task":    fakeTaskID.String(),
				"message": "Sneak task start into Beta.",
			}),
		},
		nodetest.Step{
			ID:   "l1-missing-proj",
			Tool: "dispatch_project_task",
			Arguments: nodetest.Arguments(map[string]any{
				"message": "Missing project ID.",
			}),
		},
		nodetest.Step{},
	)
	alphaLeadTurn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Alpha Lead", "config": cfg, "use_explicit_config": true, "execution": "model",
		"message":     protocol.ConversationInput{Text: "Try forbidden dispatches."},
		"association": map[string]any{"namespace": "sailry-code", "kind": nativeprotocol.ProjectLeadAssociationKind, "id": "project:" + alpha.ID.String()},
	}))
	assistantAwaitTurn(t, owner, alphaLeadTurn, nil)

	resps := detachedToolResponses(t, owner, alphaLeadTurn.Session, alphaLeadTurn.ID)
	for _, id := range []string{"l1-fresh-beta", "l1-item-beta", "l1-task-beta", "l1-missing-proj"} {
		r := resps[id]
		if r == nil || r.Status == sdktest.ToolSuccess {
			t.Fatalf("L1 call %s unexpectedly succeeded: %+v", id, r)
		}
	}
	// Verify allGrant has 0 uses and Beta has 0 task sessions!
	grantsAfterL1 := nodetest.Do[[]nativeprotocol.StandingApproval](t, owner, protocol.Command{
		Kind: "list_standing_approvals",
		Data: nativeprotocol.CommandListStandingApprovalsPayload{Module: "assistant", IncludeHistory: true},
	})
	if len(grantsAfterL1) != 1 || grantsAfterL1[0].Uses != 0 {
		t.Fatalf("L1 rejected calls consumed standing grant: %+v", grantsAfterL1)
	}
	for _, s := range nodetest.Snapshot(t, owner).Sessions {
		if s.Project != nil && *s.Project == beta.ID {
			t.Fatalf("L1 rejected call started Beta session: %+v", s)
		}
	}

	// L2-a: Project A (act) lead dispatching into Project A SKIPS one-time approval using allGrant!
	queueMsg := func(sid protocol.SessionID, text string) protocol.QueuedTurn {
		t.Helper()
		var rev uint64
		for _, s := range nodetest.Snapshot(t, owner).Sessions {
			if s.ID == sid {
				rev = s.Revision
				break
			}
		}
		return nodetest.Do[protocol.QueuedTurn](t, owner, protocol.Command{
			Kind: "queue_turn",
			Data: protocol.CommandQueueTurnPayload{
				Session: sid, ExpectedRevision: rev, Message: protocol.ConversationInput{Text: text}, AutoStart: true,
			},
		})
	}
	model.Reset(
		nodetest.Step{
			ID:   "l2-act-alpha",
			Tool: "dispatch_project_task",
			Arguments: nodetest.Arguments(map[string]any{
				"project": alpha.ID.String(),
				"title":   "Alpha act task",
				"message": "Run Alpha check.",
			}),
		},
		nodetest.Step{},
		nodetest.Step{},
	)
	actTurn := queueMsg(alphaLeadTurn.Session, "Dispatch Alpha task now.")
	assistantAwaitTurn(t, owner, actTurn, nil)
	standing := findStandingGrantApprovals(t, owner, alphaLeadTurn.Session)
	if len(standing) != 1 || standing[0].StandingGrant == nil || *standing[0].StandingGrant != allGrant.ID {
		t.Fatalf("L2 act lead did not use all-project standing grant: %+v", standing)
	}

	// L2-b: Project B (propose) lead dispatching into Project B STILL pauses for one-time approval!
	model.Reset(
		nodetest.Step{
			ID:   "l2-propose-beta",
			Tool: "dispatch_project_task",
			Arguments: nodetest.Arguments(map[string]any{
				"project": beta.ID.String(),
				"title":   "Beta propose task",
				"message": "Must pause for approval.",
			}),
		},
		nodetest.Step{},
	)
	betaLeadTurn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Beta Lead", "config": cfg, "use_explicit_config": true, "execution": "model",
		"message":     protocol.ConversationInput{Text: "Dispatch Beta task."},
		"association": map[string]any{"namespace": "sailry-code", "kind": nativeprotocol.ProjectLeadAssociationKind, "id": "project:" + beta.ID.String()},
	}))
	var pendingBeta nativeprotocol.ConversationApproval
	waitP1b(t, 10*time.Second, "propose lead pending approval despite all-project grant", func() bool {
		var ok bool
		pendingBeta, ok = findPendingApproval(t, owner, betaLeadTurn.Session)
		return ok
	})
	nodetest.Command(t, owner, protocol.Command{
		Kind: "resolve_approval",
		Data: protocol.CommandResolveApprovalPayload{
			Session: betaLeadTurn.Session, Approval: pendingBeta.ID, Decision: protocol.ConversationDecision{Kind: "deny"},
		},
	})
	assistantAwaitTurn(t, owner, betaLeadTurn, nil)

	// L2-c: Bot (group_chat/sailry) dispatching into Project A STILL pauses for one-time approval!
	model.Reset(
		nodetest.Step{
			ID:   "l2-bot-alpha",
			Tool: "dispatch_project_task",
			Arguments: nodetest.Arguments(map[string]any{
				"project": alpha.ID.String(),
				"title":   "Bot dispatch task",
				"message": "Bot must still get one-time approval.",
			}),
		},
		nodetest.Step{},
	)
	botTurn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Sailry Bot", "config": cfg, "use_explicit_config": true, "execution": "model",
		"message":     protocol.ConversationInput{Text: "Dispatch to Alpha."},
		"association": map[string]any{"namespace": "sailry-code", "kind": "group_chat", "id": "sailry"},
	}))
	var pendingBot nativeprotocol.ConversationApproval
	waitP1b(t, 10*time.Second, "Bot pending approval despite all-project grant", func() bool {
		var ok bool
		pendingBot, ok = findPendingApproval(t, owner, botTurn.Session)
		return ok
	})
	nodetest.Command(t, owner, protocol.Command{
		Kind: "resolve_approval",
		Data: protocol.CommandResolveApprovalPayload{
			Session: botTurn.Session, Approval: pendingBot.ID, Decision: protocol.ConversationDecision{Kind: "deny"},
		},
	})
	assistantAwaitTurn(t, owner, botTurn, nil)
}

func TestAssistantStage2L4L9NeedsInputTimerChatNoAutoResolveAndWorkClose(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	clock := clockwork.NewFakeClockAt(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	script := nodetest.NewScript()
	model := &toolCapturingScriptModel{
		countingScriptModel: &countingScriptModel{Script: script},
	}
	spy := &spyWakeModule{}

	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly:      assemblyWithAssistantSpy(spy),
		DispatchClock: clock,
		Model:         func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) { return model, nil },
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	cfg := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	cfg.Mode = protocol.WorkModeCode
	seedP1bNodeDefaults(t, owner, cfg)

	alpha := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Alpha", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})
	// Heartbeat is OFF (0), Autonomy == propose.
	if _, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{
		"project": alpha.ID, "expected_revision": 0, "lead": assistant.LeadBot,
		"goal": "Alpha L9", "autonomy": assistant.AutonomyPropose, "heartbeat": 0,
	}); fault != nil {
		t.Fatalf("charter_save failed: %+v", fault)
	}

	rawSvc, ok := node.ServiceFor(spy.Host(), "assistant")
	if !ok {
		t.Fatal("missing assistant BoardService")
	}
	boardSvc := rawSvc.(*assistantnode.BoardService)
	store := assistant.NewStore(profile)

	role := nativeprotocol.RoleReference{ID: protocol.NewRoleID(), Revision: 1}
	child1 := protocol.SessionID{0x61}
	work1 := nativeprotocol.ProjectTaskWork{
		ID:        nativeprotocol.NewRequestID(),
		Project:   alpha.ID,
		Worktree:  nativeprotocol.WorktreeID(nativeprotocol.NewRequestID()),
		Role:      &role,
		Session:   &child1,
		Title:     "Configure TLS",
		Message:   "Set up cert",
		State:     nativeprotocol.ProjectTaskWorkNeedsInput,
		Detail:    "Which cert issuer?",
		Revision:  1,
		CreatedAt: clock.Now().UnixMilli(),
		UpdatedAt: clock.Now().UnixMilli(),
	}
	script.Reset(nodetest.Step{})
	if !boardSvc.OnProjectTaskWorkReported(t.Context(), work1) {
		t.Fatal("OnProjectTaskWorkReported(needs_input) returned false")
	}
	// One-off needs-input/1/1 schedule exists; 0 blocked inbox items yet.
	scheds, err := spy.Host().ListWakeSchedules(t.Context(), "needs-input/")
	if err != nil || len(scheds) != 1 || scheds[0].Key != "needs-input/1/1" {
		t.Fatalf("expected 1 needs-input/1/1 schedule, got %+v (%v)", scheds, err)
	}
	if inb, _ := store.ListInbox(alpha.ID, false); len(inb) != 0 {
		t.Fatalf("blocked item created before 30m: %+v", inb)
	}

	// Wait for the initial lead.event triage turn to finish so lead session is bound.
	waitP1b(t, 10*time.Second, "lead session bound", func() bool {
		c, ok, _ := store.ReadCharter(alpha.ID)
		if !ok || c.Session == (protocol.SessionID{}) {
			return false
		}
		h := readP1bConversation(t, owner, c.Session)
		return len(h.Page.Runs) >= 1 && h.Page.Runs[0].Status == protocol.ConversationStatusCompleted
	})

	// Advance fake clock past 30m with heartbeat OFF -> Harness fires needs_input wake -> 1 blocked item + H3 notice + schedule removed!
	clock.Advance(31 * time.Minute)
	owner.CheckSchedules()
	blockedKey := assistant.TaskBlockedInboxKey(alpha.ID, 1, 1)
	waitP1b(t, 10*time.Second, "blocked inbox item created after 30m", func() bool {
		inb, _ := store.ListInbox(alpha.ID, false)
		return len(inb) == 1 && inb[0].Kind == assistant.InboxBlocked && inb[0].Key == blockedKey
	})
	waitP1b(t, 5*time.Second, "blocked H3 notice published", func() bool {
		_, found := findNoticeByKey(nodetest.Snapshot(t, owner), blockedKey)
		return found
	})
	waitP1b(t, 5*time.Second, "one-off schedule removed after wake", func() bool {
		rem, err := spy.Host().ListWakeSchedules(t.Context(), "needs-input/")
		return err == nil && len(rem) == 0
	})

	// L4: Typing "hi" in the lead chat MUST leave the blocked item open!
	ch, _, _ := store.ReadCharter(alpha.ID)
	script.Reset(nodetest.Step{})
	hiTurn := submitAssistantTurn(t, owner, ch.Session, "hi")
	assistantAwaitTurn(t, owner, hiTurn, nil)
	if inb, _ := store.ListInbox(alpha.ID, false); len(inb) != 1 || inb[0].Key != blockedKey {
		t.Fatalf("typing hi in lead chat closed blocked item: %+v", inb)
	}

	// L4: Answering the execution's question (work returns to in_progress) closes blocked item and resolves H3 notice!
	work1Answered := work1
	work1Answered.State = nativeprotocol.ProjectTaskWorkInProgress
	work1Answered.Detail = "Using Let's Encrypt"
	work1Answered.Revision = 2
	work1Answered.UpdatedAt = clock.Now().UnixMilli()
	boardSvc.OnProjectTaskWorkReported(t.Context(), work1Answered)
	if inb, _ := store.ListInbox(alpha.ID, false); len(inb) != 0 {
		t.Fatalf("answering execution did not close blocked item: %+v", inb)
	}
	waitP1b(t, 5*time.Second, "blocked H3 notice cleared after work resumed", func() bool {
		_, found := findNoticeByKey(nodetest.Snapshot(t, owner), blockedKey)
		return !found
	})

	// L9 negative case: Task #2 answered BEFORE 30m -> advancing past 30m creates 0 blocked items!
	child2 := protocol.SessionID{0x62}
	work2 := nativeprotocol.ProjectTaskWork{
		ID:        nativeprotocol.NewRequestID(),
		Project:   alpha.ID,
		Worktree:  nativeprotocol.WorktreeID(nativeprotocol.NewRequestID()),
		Role:      &role,
		Session:   &child2,
		Title:     "Quick question",
		Message:   "Do work",
		State:     nativeprotocol.ProjectTaskWorkNeedsInput,
		Detail:    "Port?",
		Revision:  1,
		CreatedAt: clock.Now().UnixMilli(),
		UpdatedAt: clock.Now().UnixMilli(),
	}
	script.Reset(nodetest.Step{})
	boardSvc.OnProjectTaskWorkReported(t.Context(), work2)
	clock.Advance(10 * time.Minute)
	work2Answered := work2
	work2Answered.State = nativeprotocol.ProjectTaskWorkInProgress
	work2Answered.Detail = "Port 443"
	work2Answered.Revision = 2
	work2Answered.UpdatedAt = clock.Now().UnixMilli()
	boardSvc.OnProjectTaskWorkReported(t.Context(), work2Answered)

	clock.Advance(25 * time.Minute)
	owner.CheckSchedules()
	time.Sleep(150 * time.Millisecond)
	if inb, _ := store.ListInbox(alpha.ID, false); len(inb) != 0 {
		t.Fatalf("early-answered task created blocked item after 30m: %+v", inb)
	}
}

func TestAssistantStage2L5L10LeadChangeSessionRetirementReportThenSaveAndDelete(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	clock := clockwork.NewFakeClockAt(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	script := nodetest.NewScript()
	model := &toolCapturingScriptModel{
		countingScriptModel: &countingScriptModel{Script: script},
	}
	spy := &spyWakeModule{}

	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly:      assemblyWithAssistantSpy(spy),
		DispatchClock: clock,
		Model:         func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) { return model, nil },
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	cfg := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	cfg.Mode = protocol.WorkModeCode
	seedP1bNodeDefaults(t, owner, cfg)

	alpha := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Alpha", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})
	botB := saveAssistantBot(t, owner, "Lead Reviewer")
	roleID := protocol.NewRoleID()
	nodetest.Do[nativeprotocol.RoleProfile](t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{
			"id": roleID, "key": "reviewer", "name": "Reviewer", "revision": 0,
			"description": "Reviews Alpha", "read_only": false, "skills": []string{}, "instructions": "",
		},
	}))

	// 1. Create charter (Gen 1, Bot) and start lead session S1 posting a report.
	c1, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{
		"project": alpha.ID, "expected_revision": 0, "lead": assistant.LeadBot,
		"goal": "Gen 1 goal", "autonomy": assistant.AutonomyPropose, "heartbeat": 30,
	})
	if fault != nil || c1.Revision != 1 || c1.LeadGeneration != 1 {
		t.Fatalf("charter_save Gen1 = (%+v, %+v)", c1, fault)
	}
	script.Reset(
		nodetest.Step{
			ID:   "rep-1",
			Tool: "post_project_report",
			Arguments: nodetest.Arguments(map[string]any{
				"kind": "update", "health": "on_track", "summary": "Gen 1 alive",
			}),
		},
		nodetest.Step{},
	)
	turnS1 := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Alpha Lead S1", "config": cfg, "use_explicit_config": true, "execution": "model",
		"message":     protocol.ConversationInput{Text: "Post status."},
		"association": map[string]any{"namespace": "sailry-code", "kind": nativeprotocol.ProjectLeadAssociationKind, "id": "project:" + alpha.ID.String()},
	}))
	assistantAwaitTurn(t, owner, turnS1, nil)
	s1 := turnS1.Session

	// L10: Report-then-save with original c1.Revision (1) MUST NOT conflict!
	c1Updated, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{
		"project": alpha.ID, "expected_revision": c1.Revision, "lead": assistant.LeadBot,
		"goal": "Gen 1 updated goal", "autonomy": assistant.AutonomyPropose, "heartbeat": 30,
	})
	if fault != nil || c1Updated.Revision != 2 || c1Updated.Session != s1 {
		t.Fatalf("report-then-save conflicted or lost session: charter=%+v fault=%+v", c1Updated, fault)
	}

	// 2. Lead change A (built-in Bot) -> B (owner Bot) -> A: S1 gets ZERO command-center tools and cannot bind!
	cB, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{
		"project": alpha.ID, "expected_revision": c1Updated.Revision, "lead": assistant.BotLead(botB.ID),
		"goal": "Gen 2 bot", "autonomy": assistant.AutonomyPropose, "heartbeat": 30,
	})
	if fault != nil || cB.LeadGeneration != 2 || cB.Session != (protocol.SessionID{}) || cB.LeadRevision != botB.Revision {
		t.Fatalf("A->B lead change = (%+v, %+v)", cB, fault)
	}

	// Old session S1 cannot bind to charter B (retired + mismatched roster).
	if _, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_bind_session", alpha.ID, map[string]any{
		"project": alpha.ID, "session": s1,
	}); fault == nil {
		t.Fatal("charter_bind_session unexpectedly accepted old session S1 after lead change")
	}

	// Create a mismatched-roster session (role session while a Bot lead expects model execution) -> cannot bind!
	script.Reset(nodetest.Step{})
	wrongRosterTurn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Wrong Roster", "config": cfg, "use_explicit_config": true,
		"execution": "team", "role": map[string]any{"id": roleID, "revision": 1},
		"message":     protocol.ConversationInput{Text: "Hello."},
		"association": map[string]any{"namespace": "sailry-code", "kind": nativeprotocol.ProjectLeadAssociationKind, "id": "project:" + alpha.ID.String()},
	}))
	assistantAwaitTurn(t, owner, wrongRosterTurn, nil)
	if _, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_bind_session", alpha.ID, map[string]any{
		"project": alpha.ID, "session": wrongRosterTurn.Session,
	}); fault == nil {
		t.Fatal("charter_bind_session unexpectedly accepted mismatched roster session")
	}

	// Start Gen 2 Bot lead session S2 via Bot message_project_lead!
	script.Reset(
		nodetest.Step{
			ID:   "bot-msg-s2",
			Tool: "message_project_lead",
			Arguments: nodetest.Arguments(map[string]any{
				"project": alpha.ID.String(), "message": "Ping Gen 2 lead.",
			}),
		},
		nodetest.Step{},
		nodetest.Step{},
	)
	botSess := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Sailry Bot", "config": cfg, "use_explicit_config": true, "execution": "model",
		"message":     protocol.ConversationInput{Text: "Ping Alpha lead."},
		"association": map[string]any{"namespace": "sailry-code", "kind": "group_chat", "id": "sailry"},
	}))
	assistantAwaitTurn(t, owner, botSess, nil)
	resS2 := readAssistantToolResult[struct {
		Session protocol.SessionID `json:"session"`
		Turn    protocol.TurnID    `json:"turn"`
	}](t, owner, botSess, "bot-msg-s2", "message_project_lead")
	assistantAwaitTurn(t, owner, protocol.QueuedTurn{ID: resS2.Turn, Session: resS2.Session}, nil)
	s2 := resS2.Session
	if s2 == (protocol.SessionID{}) || s2 == s1 {
		t.Fatalf("Gen 2 did not create distinct session: s1=%s s2=%s", s1, s2)
	}

	// Switch back B (owner Bot) -> A (built-in Bot) -> Gen 3!
	cA2, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{
		"project": alpha.ID, "expected_revision": cB.Revision, "lead": assistant.LeadBot,
		"goal": "Gen 3 back to bot", "autonomy": assistant.AutonomyPropose, "heartbeat": 30,
	})
	if fault != nil || cA2.LeadGeneration != 3 || cA2.Session != (protocol.SessionID{}) {
		t.Fatalf("B->A lead change = (%+v, %+v)", cA2, fault)
	}

	// L5: Old Bot session S1 STILL gets ZERO command-center tools and cannot bind even though Lead is Bot again!
	if _, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_bind_session", alpha.ID, map[string]any{
		"project": alpha.ID, "session": s1,
	}); fault == nil {
		t.Fatal("charter_bind_session allowed retired S1 to rebind after A->B->A")
	}
	script.Reset(nodetest.Step{})
	oldTurn := submitAssistantTurn(t, owner, s1, "Do I still have lead tools?")
	assistantAwaitTurn(t, owner, oldTurn, nil)
	for _, forbidden := range []string{"post_project_report", "escalate_to_owner", "resolve_escalation", "dispatch_project_task", "list_project_tasks"} {
		if slices.Contains(model.LastOfferedTools(), forbidden) {
			t.Fatalf("retired lead session S1 still received tool %q: %v", forbidden, model.LastOfferedTools())
		}
	}

	// L10: Bot messaging Gen 3 creates a 3rd distinct session S3 (A -> B -> A = 3 distinct sessions)!
	script.Reset(
		nodetest.Step{
			ID:   "bot-msg-s3",
			Tool: "message_project_lead",
			Arguments: nodetest.Arguments(map[string]any{
				"project": alpha.ID.String(), "message": "Ping Gen 3 lead.",
			}),
		},
		nodetest.Step{},
		nodetest.Step{},
	)
	botTurn2 := submitAssistantTurn(t, owner, botSess.Session, "Ping Alpha Gen 3.")
	assistantAwaitTurn(t, owner, botTurn2, nil)
	resS3 := readAssistantToolResult[struct {
		Session protocol.SessionID `json:"session"`
		Turn    protocol.TurnID    `json:"turn"`
	}](t, owner, botTurn2, "bot-msg-s3", "message_project_lead")
	assistantAwaitTurn(t, owner, protocol.QueuedTurn{ID: resS3.Turn, Session: resS3.Session}, nil)
	s3 := resS3.Session
	if s3 == (protocol.SessionID{}) || s3 == s1 || s3 == s2 {
		t.Fatalf("A->B->A did not produce 3 distinct sessions: s1=%s s2=%s s3=%s", s1, s2, s3)
	}

	// Have S3 raise an escalation so we can verify charter_delete dismisses open inbox items and resolves H3 notices.
	script.Reset(
		nodetest.Step{
			ID:   "s3-esc",
			Tool: "escalate_to_owner",
			Arguments: nodetest.Arguments(map[string]any{
				"kind": "decision", "key": "before-delete", "title": "Open before delete",
			}),
		},
		nodetest.Step{},
	)
	escTurn := submitAssistantTurn(t, owner, s3, "Raise before-delete decision.")
	assistantAwaitTurn(t, owner, escTurn, nil)

	// L10: Delete charter clears schedules and dismisses open inbox items (resolving H3 notice) while keeping reports!
	escKey := assistant.EscalationInboxKey(alpha.ID, s3, "before-delete")
	waitP1b(t, 5*time.Second, "escalation notice open before delete", func() bool {
		_, found := findNoticeByKey(nodetest.Snapshot(t, owner), escKey)
		return found
	})
	if _, fault := callAssistantBoard[map[string]any](t, owner, "charter_delete", alpha.ID, map[string]any{
		"project": alpha.ID, "expected_revision": cA2.Revision,
	}); fault != nil {
		t.Fatalf("charter_delete failed: %+v", fault)
	}
	waitP1b(t, 5*time.Second, "escalation notice resolved on charter_delete", func() bool {
		_, found := findNoticeByKey(nodetest.Snapshot(t, owner), escKey)
		return !found
	})
	store := assistant.NewStore(profile)
	if open, _ := store.ListInbox(alpha.ID, false); len(open) != 0 {
		t.Fatalf("open inbox items remained after charter_delete: %+v", open)
	}
	if scheds, _ := spy.Host().ListWakeSchedules(t.Context(), "heartbeat/"); len(scheds) != 0 {
		t.Fatalf("heartbeat schedules remained after charter_delete: %+v", scheds)
	}
	if reps, _ := store.ListReports(alpha.ID, 10); len(reps) != 1 {
		t.Fatalf("reports were not preserved as read-only history after charter_delete: %+v", reps)
	}
}
