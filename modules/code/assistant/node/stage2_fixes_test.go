package assistantnode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/fantasy"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type stage2ToolHost struct {
	p2FakeHost
	scopedConfigs []native.ScopedToolConfig
}

func (h *stage2ToolHost) ScopedTool(_ *native.AgentInvocation, cfg native.ScopedToolConfig) (native.Tool, error) {
	h.scopedConfigs = append(h.scopedConfigs, cfg)
	return native.Tool{
		Definition:      fantasy.FunctionTool{Name: cfg.Spec.Name},
		TurnInstruction: cfg.TurnInstruction,
	}, nil
}

func TestStage2L1LeadDispatchProjectScoping(t *testing.T) {
	projA := protocol.ProjectID{1, 1}
	projB := protocol.ProjectID{2, 2}
	prepare := prepareLeadDispatchArgs(projA)

	// Missing project is rejected telling the lead to pass its project ID.
	for name, raw := range map[string]string{
		"fresh_missing_project": `{"title":"Fix bug","message":"Only message"}`,
		"item_missing_project":  `{"item":1,"revision":1}`,
		"task_missing_project":  `{"task":"00000000-0000-4000-8000-000000000099"}`,
		"blank_project":         `{"project":"  ","message":"Only message"}`,
	} {
		if _, err := prepare(context.Background(), json.RawMessage(raw)); err == nil || !strings.Contains(err.Error(), projA.String()) {
			t.Fatalf("%s: err = %v; want error naming project %s", name, err, projA.String())
		}
	}

	// Mismatched project B is rejected for fresh dispatch, item start, and task start.
	for name, raw := range map[string]string{
		"fresh_foreign": `{"project":"` + projB.String() + `","message":"Run tests"}`,
		"item_foreign":  `{"project":"` + projB.String() + `","item":1,"revision":1}`,
		"task_foreign":  `{"project":"` + projB.String() + `","task":"00000000-0000-4000-8000-000000000099"}`,
	} {
		if _, err := prepare(context.Background(), json.RawMessage(raw)); err == nil || !faultIs(err, protocol.ErrorCodePermissionDenied) {
			t.Fatalf("%s: err = %v; want permission_denied", name, err)
		}
	}

	// Matching project A returns exact raw bytes unchanged (preserving Harness approval-payload check).
	valid := json.RawMessage(`{ "project" : "` + projA.String() + `" , "message" : "Run tests" }`)
	out, err := prepare(context.Background(), valid)
	if err != nil || string(out) != string(valid) {
		t.Fatalf("matching project modified or rejected raw args: out=%q err=%v", string(out), err)
	}
}

func TestStage2L2AllowStandingApprovalGatingAndL8ToolAvailabilityTable(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	nodeID := protocol.NodeID{1}
	projAct := protocol.ProjectID{1, 1}
	projActReadOnlyRole := protocol.ProjectID{1, 9}
	projPropose := protocol.ProjectID{2, 2}
	projObserve := protocol.ProjectID{3, 3}
	roleID := protocol.RoleID{0x09}
	teamID := protocol.TeamID{0x08}

	actSess := protocol.SessionID{0x11}
	actRoleSess := protocol.SessionID{0x19}
	proposeSess := protocol.SessionID{0x12}
	observeSess := protocol.SessionID{0x13}
	retiredSess := protocol.SessionID{0x14}

	saveAndBind := func(proj protocol.ProjectID, lead string, aut assistant.Autonomy, sess protocol.SessionID) {
		t.Helper()
		if _, err := store.SaveCharter(assistant.Charter{Project: proj, Lead: lead, Autonomy: aut}, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := store.BindCharterSession(proj, sess); err != nil {
			t.Fatal(err)
		}
	}
	saveAndBind(projAct, assistant.LeadBot, assistant.AutonomyAct, actSess)
	saveAndBind(projActReadOnlyRole, "role:"+roleID.String(), assistant.AutonomyAct, actRoleSess)
	saveAndBind(projPropose, assistant.LeadBot, assistant.AutonomyPropose, proposeSess)
	saveAndBind(projObserve, assistant.LeadBot, assistant.AutonomyObserve, observeSess)

	// Verify tools.json metadata requirements (L8).
	catalog, err := loadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	specByName := make(map[string]native.ToolSpec, len(catalog.Tools))
	for _, s := range catalog.Tools {
		specByName[s.Name] = s
	}
	if specByName["triage_external_item"].ReadOnly {
		t.Fatal("tools.json: triage_external_item must have read_only=false")
	}
	if specByName["message_project_lead"].ReadOnly {
		t.Fatal("tools.json: message_project_lead must have read_only=false")
	}
	if !strings.Contains(strings.ToLower(specByName["list_project_tasks"].Description), "lead") {
		t.Fatalf("tools.json: list_project_tasks should state implicit project in lead sessions: %q", specByName["list_project_tasks"].Description)
	}
	if !strings.Contains(strings.ToLower(specByName["escalate_to_owner"].Description), "session") {
		t.Fatalf("tools.json: escalate_to_owner should describe per-project, per-session keys: %q", specByName["escalate_to_owner"].Description)
	}

	makeLeadInv := func(proj protocol.ProjectID, sess protocol.SessionID, mode protocol.WorkMode, endMeeting, readOnlyRole bool) *native.AgentInvocation {
		inv := &native.AgentInvocation{}
		inv.Session.ID = sess
		inv.Session.Association = &protocol.ConversationAssociation{
			Namespace: "sailry-code", Kind: protocol.ProjectLeadAssociationKind, ID: "project:" + proj.String(),
		}
		if readOnlyRole {
			inv.Session.Roles.Execution = protocol.ConversationExecutionTeam
			inv.Session.Roles.Profiles = []protocol.RoleProfile{{ID: roleID, Revision: 1, Key: "reviewer", Name: "Reviewer", ReadOnly: true}}
		} else {
			inv.Session.Roles.Execution = protocol.ConversationExecutionModel
		}
		inv.Turn.Config.Mode = mode
		if endMeeting {
			inv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: endMeetingOriginLabel}
		}
		return inv
	}

	makeAssocInv := func(kind, id string, members *protocol.GroupChatMembers, mode protocol.WorkMode, endMeeting bool, team *protocol.TeamID, role *protocol.RoleID) *native.AgentInvocation {
		inv := &native.AgentInvocation{}
		inv.Session.ID = protocol.SessionID{0x50}
		inv.Session.Association = &protocol.ConversationAssociation{
			Namespace: "sailry-code", Kind: kind, ID: id, Members: members,
		}
		switch {
		case team != nil:
			inv.Session.Roles.Execution = protocol.ConversationExecutionTeam
			inv.Session.Roles.Team = &protocol.TeamReference{ID: *team, Revision: 1}
		case role != nil:
			inv.Session.Roles.Execution = protocol.ConversationExecutionTeam
			inv.Session.Roles.Profiles = []protocol.RoleProfile{{ID: *role, Revision: 1, Key: "eng", Name: "Eng"}}
		default:
			inv.Session.Roles.Execution = protocol.ConversationExecutionModel
		}
		inv.Turn.Config.Mode = mode
		if endMeeting {
			inv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: endMeetingOriginLabel}
		}
		return inv
	}

	const groupKey = "group:0123456789abcdef0123456789abcdef"

	type tc struct {
		name              string
		inv               *native.AgentInvocation
		wantPresent       []string
		wantAbsent        []string
		wantAllowStanding bool
	}

	cases := []tc{
		{
			name:              "act lead code mode",
			inv:               makeLeadInv(projAct, actSess, protocol.WorkModeCode, false, false),
			wantPresent:       []string{"dispatch_project_task", "create_project_todo", "assign_task_owner", "list_project_tasks", "post_project_report", "escalate_to_owner", "resolve_escalation", "list_triage_items", "triage_external_item", "list_project_sessions", "answer_task_question"},
			wantAbsent:        []string{"list_project_reports", "message_project_lead", "propose_meeting_minutes"},
			wantAllowStanding: true,
		},
		{
			name:              "propose lead code mode",
			inv:               makeLeadInv(projPropose, proposeSess, protocol.WorkModeCode, false, false),
			wantPresent:       []string{"dispatch_project_task", "create_project_todo", "post_project_report", "escalate_to_owner", "resolve_escalation", "list_triage_items", "triage_external_item"},
			wantAbsent:        []string{"list_project_reports", "message_project_lead", "propose_meeting_minutes"},
			wantAllowStanding: false,
		},
		{
			name:              "observe lead code mode",
			inv:               makeLeadInv(projObserve, observeSess, protocol.WorkModeCode, false, false),
			wantPresent:       []string{"list_project_tasks", "post_project_report", "escalate_to_owner", "resolve_escalation", "list_triage_items", "list_project_sessions"},
			wantAbsent:        []string{"dispatch_project_task", "create_project_todo", "assign_task_owner", "triage_external_item", "list_project_reports", "message_project_lead", "answer_task_question"},
			wantAllowStanding: false,
		},
		{
			name:              "act lead read-only role withholds all write tools",
			inv:               makeLeadInv(projActReadOnlyRole, actRoleSess, protocol.WorkModeCode, false, true),
			wantPresent:       []string{"list_project_tasks", "post_project_report", "escalate_to_owner", "resolve_escalation", "list_triage_items"},
			wantAbsent:        []string{"dispatch_project_task", "create_project_todo", "assign_task_owner", "triage_external_item"},
			wantAllowStanding: false,
		},
		{
			name:              "act lead mismatched roster on bound session gets zero tools and zero standing approval",
			inv:               makeLeadInv(projAct, actSess, protocol.WorkModeCode, false, true),
			wantAbsent:        []string{"dispatch_project_task", "create_project_todo", "assign_task_owner", "list_project_tasks", "post_project_report", "escalate_to_owner", "resolve_escalation", "list_triage_items", "triage_external_item"},
			wantAllowStanding: false,
		},
		{
			name:              "act lead plan mode withholds all write tools",
			inv:               makeLeadInv(projAct, actSess, protocol.WorkModePlan, false, false),
			wantPresent:       []string{"list_project_tasks", "post_project_report", "list_triage_items", "list_project_sessions"},
			wantAbsent:        []string{"dispatch_project_task", "create_project_todo", "assign_task_owner", "triage_external_item", "answer_task_question"},
			wantAllowStanding: false,
		},
		{
			name:              "retired lead session gets zero tools",
			inv:               makeLeadInv(projAct, retiredSess, protocol.WorkModeCode, false, false),
			wantAbsent:        []string{"dispatch_project_task", "list_project_tasks", "post_project_report", "escalate_to_owner", "list_triage_items", "list_project_reports", "message_project_lead"},
			wantAllowStanding: false,
		},
		{
			name:              "Bot (group_chat/sailry) code mode",
			inv:               makeAssocInv("group_chat", "sailry", nil, protocol.WorkModeCode, false, nil, nil),
			wantPresent:       []string{"list_project_reports", "message_project_lead", "list_triage_items", "triage_external_item", "dispatch_project_task", "list_project_tasks", "list_project_sessions", "answer_task_question"},
			wantAbsent:        []string{"post_project_report", "escalate_to_owner", "resolve_escalation", "propose_meeting_minutes"},
			wantAllowStanding: false,
		},
		{
			name:              "Bot (group_chat/sailry) plan mode hides message_project_lead and write tools",
			inv:               makeAssocInv("group_chat", "sailry", nil, protocol.WorkModePlan, false, nil, nil),
			wantPresent:       []string{"list_project_reports", "list_triage_items", "list_project_tasks", "list_project_sessions"},
			wantAbsent:        []string{"message_project_lead", "triage_external_item", "dispatch_project_task", "create_project_todo", "propose_meeting_minutes", "answer_task_question"},
			wantAllowStanding: false,
		},
		{
			name:              "named group chat gets zero command-center tools",
			inv:               makeAssocInv("named_group_chat", groupKey, &protocol.GroupChatMembers{Teams: []protocol.TeamID{teamID}}, protocol.WorkModeCode, false, nil, nil),
			wantPresent:       []string{"propose_meeting_minutes", "list_project_tasks"},
			wantAbsent:        []string{"list_project_reports", "message_project_lead", "list_triage_items", "triage_external_item", "post_project_report", "escalate_to_owner", "resolve_escalation", "list_project_sessions", "answer_task_question"},
			wantAllowStanding: false,
		},
		{
			name:              "team DM gets zero command-center tools",
			inv:               makeAssocInv("assistant", "team:"+teamID.String(), nil, protocol.WorkModeCode, false, &teamID, nil),
			wantPresent:       []string{"list_project_tasks"},
			wantAbsent:        []string{"list_project_reports", "message_project_lead", "list_triage_items", "triage_external_item", "propose_meeting_minutes", "post_project_report", "escalate_to_owner"},
			wantAllowStanding: false,
		},
		{
			name:              "role DM gets zero command-center tools",
			inv:               makeAssocInv("assistant", "role:"+roleID.String(), nil, protocol.WorkModeCode, false, nil, &roleID),
			wantPresent:       []string{"list_project_tasks"},
			wantAbsent:        []string{"list_project_reports", "message_project_lead", "list_triage_items", "triage_external_item", "propose_meeting_minutes", "post_project_report", "escalate_to_owner"},
			wantAllowStanding: false,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			host := &stage2ToolHost{
				p2FakeHost: p2FakeHost{
					fakeCommandCenterHost: fakeCommandCenterHost{
						nodeID: nodeID,
						projects: map[protocol.ProjectID]string{
							projAct:             "ActProj",
							projActReadOnlyRole: "ActReadOnlyRoleProj",
							projPropose:         "ProposeProj",
							projObserve:         "ObserveProj",
						},
					},
				},
			}
			svc := &BoardService{host: host, store: store}
			host.svc = svc

			tools, err := (module{}).ToolsForTurn(context.Background(), host, c.inv)
			if err != nil {
				t.Fatalf("ToolsForTurn failed: %v", err)
			}
			names := make([]string, 0, len(tools))
			for _, tl := range tools {
				names = append(names, tl.Definition.Name)
			}
			for _, want := range c.wantPresent {
				if !slices.Contains(names, want) {
					t.Errorf("missing expected tool %q; got %v", want, names)
				}
			}
			for _, forbidden := range c.wantAbsent {
				if slices.Contains(names, forbidden) {
					t.Errorf("unexpected tool %q offered; got %v", forbidden, names)
				}
			}
			var gotAllowStanding bool
			for _, cfg := range host.scopedConfigs {
				if cfg.Spec.Operation == protocol.ToolOperationStartProjectTask {
					gotAllowStanding = cfg.AllowStandingApproval
				} else if cfg.AllowStandingApproval {
					t.Errorf("non-start operation %q unexpectedly set AllowStandingApproval", cfg.Spec.Operation)
				}
			}
			if gotAllowStanding != c.wantAllowStanding {
				t.Errorf("AllowStandingApproval = %v; want %v", gotAllowStanding, c.wantAllowStanding)
			}
		})
	}
}

func TestStage2L3L4ResolveEscalationRejectsReviewAndBriefAndNoticeDedup(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{4}
	sess := protocol.SessionID{40}
	host := &fakeCommandCenterHost{
		nodeID:   nodeID,
		now:      time.UnixMilli(1700000100000),
		projects: map[protocol.ProjectID]string{proj: "Alpha"},
	}
	svc := &BoardService{host: host, store: store}
	if _, err := store.SaveCharter(assistant.Charter{Project: proj, Lead: assistant.LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	card, err := store.Create(assistant.Draft{Node: nodeID, Project: proj, Title: "Build", Owner: "self"})
	if err != nil {
		t.Fatal(err)
	}
	card, _ = store.Move(card.ID, card.Revision, assistant.InProgress)
	card, _ = store.Deliver(card.ID, card.Revision, "Ready")
	_, _, briefInbox, err := store.PostReport(assistant.Report{
		Project: proj, Kind: assistant.ReportKindBrief, Health: assistant.HealthOnTrack, Summary: "Daily brief", Session: sess,
	}, true)
	if err != nil || briefInbox == nil {
		t.Fatalf("seed brief failed: %v", err)
	}
	open, _ := store.ListInbox(proj, false)
	var reviewItem assistant.InboxItem
	for _, it := range open {
		if it.Kind == assistant.InboxReview {
			reviewItem = it
		}
	}
	if reviewItem.ID == 0 {
		t.Fatal("missing review inbox item")
	}

	catalog, _ := loadCatalog()
	specByName := map[string]native.ToolSpec{}
	for _, s := range catalog.Tools {
		specByName[s.Name] = s
	}
	inv := &native.AgentInvocation{Session: protocol.Session{ID: sess}}
	escTool, _ := buildEscalateToOwnerTool(specByName["escalate_to_owner"], host, svc, inv, proj)
	resolveTool, _ := buildResolveEscalationTool(specByName["resolve_escalation"], host, svc, inv, proj)

	// Identical escalation publishes H3 notice ONCE (no spam on unchanged re-upsert).
	args := json.RawMessage(`{"kind":"decision","key":"ship","title":"Ship v2?","body":"Ready"}`)
	if res := escTool.Execute(context.Background(), native.ToolRequest{Arguments: args}); res.Failure != nil {
		t.Fatalf("first escalate failed: %+v", res.Failure)
	}
	// Lead turn context must include the FULL untruncated service-namespaced escalation key (including suffix).
	charter, _, _ := store.ReadCharter(proj)
	leadCtx := buildLeadTurnContext(context.Background(), host, svc, proj, "Alpha", charter, true)
	fullEscKey := assistant.EscalationInboxKey(proj, sess, "ship")
	if !strings.Contains(leadCtx.Text, "key="+fullEscKey) {
		t.Fatalf("lead turn context truncated or omitted full escalation key %q:\n%s", fullEscKey, leadCtx.Text)
	}
	// Updating the open escalation by passing back the full key from lead context updates in place without double-prefixing.
	fullKeyUpdate := json.RawMessage(`{"kind":"decision","key":"` + fullEscKey + `","title":"Ship v2.1?","body":"Updated"}`)
	if res := escTool.Execute(context.Background(), native.ToolRequest{Arguments: fullKeyUpdate}); res.Failure != nil {
		t.Fatalf("full-key update escalate failed: %+v", res.Failure)
	}
	openAfterUpdate, _ := store.ListInbox(proj, false)
	decCount := 0
	for _, it := range openAfterUpdate {
		if it.Kind == assistant.InboxDecision {
			decCount++
			if it.Key != fullEscKey || it.Title != "Ship v2.1?" {
				t.Fatalf("full-key update double-prefixed or failed: %+v", it)
			}
		}
	}
	if decCount != 1 {
		t.Fatalf("expected 1 open decision item after full-key update, got %d: %+v", decCount, openAfterUpdate)
	}
	pubCount := len(host.published)
	if res := escTool.Execute(context.Background(), native.ToolRequest{Arguments: fullKeyUpdate}); res.Failure != nil {
		t.Fatalf("second identical escalate failed: %+v", res.Failure)
	}
	if len(host.published) != pubCount {
		t.Fatalf("identical escalation republished H3 notice: %d -> %d", pubCount, len(host.published))
	}

	// resolve_escalation on review and brief items MUST fail with PermissionDenied (by ID and by key).
	for name, raw := range map[string]string{
		"review_by_id":  `{"id":` + jsonNumber(reviewItem.ID) + `}`,
		"review_by_key": `{"key":"` + reviewItem.Key + `"}`,
		"brief_by_id":   `{"id":` + jsonNumber(briefInbox.ID) + `}`,
		"brief_by_key":  `{"key":"` + briefInbox.Key + `"}`,
	} {
		res := resolveTool.Execute(context.Background(), native.ToolRequest{Arguments: json.RawMessage(raw)})
		if res.Failure == nil || res.Failure.Code != protocol.ErrorCodePermissionDenied {
			t.Fatalf("%s: expected PermissionDenied, got %+v", name, res)
		}
	}
}

func TestStage2L5OldLeadSessionAndMismatchedRosterCannotBind(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	proj := protocol.ProjectID{5}
	roleID := protocol.RoleID{0x51}
	oldSessID := protocol.SessionID{0x52}
	wrongRosterID := protocol.SessionID{0x53}
	newSessID := protocol.SessionID{0x54}

	mkLeadSess := func(id protocol.SessionID, order uint64, role *protocol.RoleID) protocol.Session {
		s := protocol.Session{
			ID:            id,
			CreationOrder: order,
			Association:   &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: protocol.ProjectLeadAssociationKind, ID: "project:" + proj.String()},
		}
		if role != nil {
			s.Roles.Execution = protocol.ConversationExecutionTeam
			s.Roles.Profiles = []protocol.RoleProfile{{ID: *role, Revision: 1}}
		} else {
			s.Roles.Execution = protocol.ConversationExecutionModel
		}
		return s
	}
	host := &p2FakeHost{
		fakeCommandCenterHost: fakeCommandCenterHost{
			nodeID:   protocol.NodeID{1},
			projects: map[protocol.ProjectID]string{proj: "Alpha"},
			storedSessions: map[protocol.SessionID]protocol.Session{
				oldSessID:     mkLeadSess(oldSessID, 1, nil),
				wrongRosterID: mkLeadSess(wrongRosterID, 5, &roleID),
				newSessID:     mkLeadSess(newSessID, 6, nil),
			},
			sessionWatermark: 2,
		},
	}
	svc := &BoardService{host: host, store: store}
	host.svc = svc

	// Charter created with LeadBot, bound to oldSessID, then lead changed to role and back to LeadBot with MinCreationOrder=3.
	c1, err := store.SaveCharter(assistant.Charter{Project: proj, Lead: assistant.LeadBot}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.BindCharterSession(proj, oldSessID); err != nil {
		t.Fatal(err)
	}
	c2, err := store.SaveCharter(assistant.Charter{Project: proj, Lead: "role:" + roleID.String(), LeadMinCreationOrder: 2}, c1.Revision)
	if err != nil {
		t.Fatal(err)
	}
	c3, err := store.SaveCharter(assistant.Charter{Project: proj, Lead: assistant.LeadBot, LeadMinCreationOrder: 3}, c2.Revision)
	if err != nil {
		t.Fatal(err)
	}

	// Old session (retired + CreationOrder <= LeadMinCreationOrder) is rejected.
	if err := sessionEligibleForCharterBind(host.storedSessions[oldSessID], c3); err == nil {
		t.Fatal("old lead session unexpectedly passed eligibility check")
	}
	// Mismatched roster session is rejected.
	if err := sessionEligibleForCharterBind(host.storedSessions[wrongRosterID], c3); err == nil {
		t.Fatal("mismatched roster session unexpectedly passed eligibility check")
	}
	// Fresh post-lead-change session with matching roster passes!
	if err := sessionEligibleForCharterBind(host.storedSessions[newSessID], c3); err != nil {
		t.Fatalf("valid post-lead-change session rejected: %v", err)
	}
}

func TestStage2L6L7BriefNoChangesBudgetFallbackAndRestartDedupe(t *testing.T) {
	profile := t.TempDir()
	store := assistant.NewStore(profile)
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{6, 7}
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

	host := &p2FakeHost{
		fakeCommandCenterHost: fakeCommandCenterHost{
			nodeID:   nodeID,
			now:      now,
			projects: map[protocol.ProjectID]string{proj: "Alpha"},
		},
	}
	svc := &BoardService{host: host, store: store}
	host.svc = svc

	if _, err := store.SaveCharter(assistant.Charter{
		Project: proj, Lead: assistant.LeadBot, Autonomy: assistant.AutonomyPropose,
		Heartbeat: 30, DailyWakeLimit: 1,
	}, 0); err != nil {
		t.Fatal(err)
	}
	// Seed 1 unowned todo and advance both brief & heartbeat cursors + open brief.
	if _, err := store.Create(assistant.Draft{Node: nodeID, Project: proj, Title: "Unowned todo"}); err != nil {
		t.Fatal(err)
	}
	_, ch, _, err := store.PostReport(assistant.Report{
		Project: proj, Kind: assistant.ReportKindBrief, Health: assistant.HealthOnTrack, Summary: "Seed brief", At: now.Add(-time.Hour).UnixMilli(),
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AdvanceCharterHeartbeatCursor(proj, ch.Cursor, ch.InboxCursor); err != nil {
		t.Fatal(err)
	}

	// L6: With 1 unowned todo + 1 open brief and NOTHING new ->
	// brief wake writes Go "no changes" brief (0 turns) AND heartbeat queues nothing (0 turns)!
	payload, _ := json.Marshal(briefWakePayload{Project: proj.String()})
	evNoChange := testEventID()
	if err := handleBriefWake(context.Background(), host, native.WakeEvent{
		ID: evNoChange, Topic: wakeTopicBrief, Payload: payload,
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.turns) != 0 {
		t.Fatalf("no-change brief queued %d turns; want 0", len(host.turns))
	}
	reps, _ := store.ListReports(proj, 10)
	if len(reps) != 2 || reps[0].Summary != noChangeBriefSummary {
		t.Fatalf("expected Go no-changes brief, got %+v", reps)
	}
	if err := handleHeartbeatWake(context.Background(), host, native.WakeEvent{
		ID: testEventID(), Topic: wakeTopicHeartbeat, Payload: payload,
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.turns) != 0 {
		t.Fatalf("no-change heartbeat queued %d turns; want 0", len(host.turns))
	}

	// L7 restart dedupe: simulate restart (new BoardService + Store) replaying evNoChange -> still 2 briefs (no duplicate)!
	restartedStore := assistant.NewStore(profile)
	host.svc = &BoardService{host: host, store: restartedStore}
	if err := handleBriefWake(context.Background(), host, native.WakeEvent{
		ID: evNoChange, Topic: wakeTopicBrief, Payload: payload,
	}); err != nil {
		t.Fatal(err)
	}
	if reps2, _ := restartedStore.ListReports(proj, 10); len(reps2) != 2 {
		t.Fatalf("replayed brief after restart created duplicate: %+v", reps2)
	}

	// L7 cursor rule: post_project_report advances Cursor/InboxCursor ONLY for kind=brief in a Daily brief wake turn!
	if _, err := restartedStore.Create(assistant.Draft{Node: nodeID, Project: proj, Title: "New change"}); err != nil {
		t.Fatal(err)
	}
	catalog, _ := loadCatalog()
	var postSpec native.ToolSpec
	for _, s := range catalog.Tools {
		if s.Name == "post_project_report" {
			postSpec = s
		}
	}
	beforeCursors, _, _ := restartedStore.ReadCharter(proj)
	// Ad-hoc update in manual chat -> does NOT advance Cursor.
	manualInv := &native.AgentInvocation{Session: protocol.Session{ID: protocol.SessionID{0x88}}}
	postManual, _ := buildPostProjectReportTool(postSpec, host, host.svc, manualInv, proj)
	if res := postManual.Execute(context.Background(), native.ToolRequest{
		Arguments: json.RawMessage(`{"kind":"update","health":"on_track","summary":"Ad-hoc update"}`),
	}); res.Failure != nil {
		t.Fatalf("manual update failed: %+v", res.Failure)
	}
	if res := postManual.Execute(context.Background(), native.ToolRequest{
		Arguments: json.RawMessage(`{"kind":"brief","health":"on_track","summary":"Manual brief"}`),
	}); res.Failure != nil {
		t.Fatalf("manual brief failed: %+v", res.Failure)
	}
	afterManual, _, _ := restartedStore.ReadCharter(proj)
	if afterManual.Cursor != beforeCursors.Cursor || afterManual.InboxCursor != beforeCursors.InboxCursor {
		t.Fatalf("non-wake report unexpectedly advanced cursors: before=(%d,%d) after=(%d,%d)",
			beforeCursors.Cursor, beforeCursors.InboxCursor, afterManual.Cursor, afterManual.InboxCursor)
	}

	// L7 budget rule: exhaust per-project DailyWakeLimit (1/1) via heartbeat -> scheduled brief is OUTSIDE per-project budget!
	if _, _, _, _, err := restartedStore.ReserveProjectWakeBudget(proj, now, "hb-exhaust"); err != nil {
		t.Fatal(err)
	}
	if err := handleBriefWake(context.Background(), host, native.WakeEvent{
		ID: testEventID(), Topic: wakeTopicBrief, Payload: payload,
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.turns) != 1 || host.turns[0].Origin.Label != dailyBriefOriginLabel {
		t.Fatalf("scheduled brief was blocked by per-project daily wake budget: turns=%+v", host.turns)
	}

	// When Harness daily turn budget is spent (ErrorCodeLimitExceeded), brief wake writes Go-generated digest brief!
	host.queueTurnErr = &protocol.Fault{Code: protocol.ErrorCodeLimitExceeded, Message: "daily module turn limit reached"}
	repsBeforeFallback, _ := restartedStore.ListReports(proj, 20)
	evFallback := testEventID()
	if err := handleBriefWake(context.Background(), host, native.WakeEvent{
		ID: evFallback, Topic: wakeTopicBrief, Payload: payload,
	}); err != nil {
		t.Fatalf("brief wake on budget spent returned error: %v", err)
	}
	repsAfterFallback, _ := restartedStore.ListReports(proj, 20)
	if len(repsAfterFallback) != len(repsBeforeFallback)+1 || !strings.Contains(repsAfterFallback[0].Summary, "Automated digest brief") {
		t.Fatalf("expected Go-generated digest brief when budget spent, got %+v", repsAfterFallback)
	}
	host.queueTurnErr = nil

	// Simulate restart + new board change + budget reset before Harness replays evFallback:
	// handleBriefWake MUST skip early via persisted WakeHandled and queue 0 extra turns / write 0 extra briefs!
	restartedStore2 := assistant.NewStore(profile)
	host.svc = &BoardService{host: host, store: restartedStore2}
	if _, err := restartedStore2.Create(assistant.Draft{Node: nodeID, Project: proj, Title: "After fallback"}); err != nil {
		t.Fatal(err)
	}
	turnsBeforeReplay := len(host.turns)
	repsBeforeReplay, _ := restartedStore2.ListReports(proj, 20)
	if err := handleBriefWake(context.Background(), host, native.WakeEvent{
		ID: evFallback, Topic: wakeTopicBrief, Payload: payload,
	}); err != nil {
		t.Fatalf("replayed fallback brief wake returned error: %v", err)
	}
	if len(host.turns) != turnsBeforeReplay {
		t.Fatalf("replayed evFallback after restart + new change queued extra turn: %d -> %d", turnsBeforeReplay, len(host.turns))
	}
	if repsAfterReplay, _ := restartedStore2.ListReports(proj, 20); len(repsAfterReplay) != len(repsBeforeReplay) {
		t.Fatalf("replayed evFallback wrote duplicate brief: %d -> %d", len(repsBeforeReplay), len(repsAfterReplay))
	}

	// Brief wake turn calling post_project_report(kind=brief) DOES advance Cursor & InboxCursor!
	restartedStore = restartedStore2
	wakeInv := &native.AgentInvocation{Session: protocol.Session{ID: protocol.SessionID{0x88}}}
	wakeInv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: dailyBriefOriginLabel}
	postWake, _ := buildPostProjectReportTool(postSpec, host, host.svc, wakeInv, proj)
	beforeWake, _, _ := restartedStore.ReadCharter(proj)
	if res := postWake.Execute(context.Background(), native.ToolRequest{
		Arguments: json.RawMessage(`{"kind":"brief","health":"on_track","summary":"Scheduled brief"}`),
	}); res.Failure != nil {
		t.Fatalf("wake brief failed: %+v", res.Failure)
	}
	afterWake, _, _ := restartedStore.ReadCharter(proj)
	if afterWake.Cursor <= beforeWake.Cursor {
		t.Fatalf("scheduled brief wake turn did not advance cursor: %d -> %d", beforeWake.Cursor, afterWake.Cursor)
	}
}

func TestStage2L9NeedsInput30MinTimerWithHeartbeatOff(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{9}
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	host := &p2FakeHost{
		fakeCommandCenterHost: fakeCommandCenterHost{
			nodeID:   nodeID,
			now:      now,
			projects: map[protocol.ProjectID]string{proj: "Alpha"},
		},
	}
	svc := &BoardService{host: host, store: store}
	host.svc = svc

	// Heartbeat is OFF (Heartbeat == 0), Autonomy == propose.
	if _, err := store.SaveCharter(assistant.Charter{
		Project: proj, Lead: assistant.LeadBot, Autonomy: assistant.AutonomyPropose, Heartbeat: 0,
	}, 0); err != nil {
		t.Fatal(err)
	}

	role := protocol.RoleReference{ID: [16]byte{9}, Revision: 1}
	child := protocol.SessionID{91}
	work1 := protocol.ProjectTaskWork{
		ID: protocol.RequestID{92}, Project: proj, Worktree: protocol.WorktreeID{93}, Role: &role,
		Session: &child, Title: "Needs timer", Message: "Do work", State: protocol.ProjectTaskWorkNeedsInput,
		Detail: "Which region?", Revision: 1, CreatedAt: now.UnixMilli(), UpdatedAt: now.UnixMilli(),
	}
	if !svc.OnProjectTaskWorkReported(context.Background(), work1) {
		t.Fatal("OnProjectTaskWorkReported failed")
	}
	schedKey := needsInputScheduleKey(1, 1)
	sched, ok := host.schedules[schedKey]
	if !ok || sched.Topic != wakeTopicNeedsInput || sched.Timing.Kind != "once" {
		t.Fatalf("expected one-off needs-input schedule %q, got %+v", schedKey, host.schedules)
	}
	onceData, ok := onceTimingData(sched.Timing)
	wantDue := now.Add(needsInputWaitThreshold).UnixMilli()
	if !ok || onceData.AtMs != wantDue {
		t.Fatalf("schedule due = %+v (ok=%v); want %d", onceData, ok, wantDue)
	}
	if inb, _ := store.ListInbox(proj, false); len(inb) != 0 {
		t.Fatalf("blocked item created prematurely before 30m: %+v", inb)
	}

	// Advancing fake clock past 30m and firing wake creates 1 blocked item and removes schedule.
	host.now = now.Add(31 * time.Minute)
	if err := handleNeedsInputWake(context.Background(), host, native.WakeEvent{
		ID: testEventID(), Topic: wakeTopicNeedsInput, Payload: sched.Payload,
	}); err != nil {
		t.Fatal(err)
	}
	inb, _ := store.ListInbox(proj, false)
	if len(inb) != 1 || inb[0].Kind != assistant.InboxBlocked || inb[0].Item != 1 {
		t.Fatalf("expected 1 blocked item after 30m wake, got %+v", inb)
	}
	if _, stillExists := host.schedules[schedKey]; stillExists {
		t.Fatalf("one-off schedule %q was not removed after firing", schedKey)
	}

	// Task #2 answered BEFORE 30m: schedule is removed and firing wake creates 0 blocked items!
	child2 := protocol.SessionID{94}
	work2 := protocol.ProjectTaskWork{
		ID: protocol.RequestID{95}, Project: proj, Worktree: protocol.WorktreeID{96}, Role: &role,
		Session: &child2, Title: "Answered early", Message: "Do work", State: protocol.ProjectTaskWorkNeedsInput,
		Detail: "Which port?", Revision: 1, CreatedAt: host.now.UnixMilli(), UpdatedAt: host.now.UnixMilli(),
	}
	if !svc.OnProjectTaskWorkReported(context.Background(), work2) {
		t.Fatal("OnProjectTaskWorkReported work2 failed")
	}
	sched2Key := needsInputScheduleKey(2, 1)
	sched2, ok := host.schedules[sched2Key]
	if !ok {
		t.Fatalf("missing schedule %q for work2", sched2Key)
	}
	// Answer arrives at +10m -> moves to in_progress -> removes schedule!
	host.now = host.now.Add(10 * time.Minute)
	work2Answered := work2
	work2Answered.State = protocol.ProjectTaskWorkInProgress
	work2Answered.Detail = "Using 8080"
	work2Answered.Revision = 2
	work2Answered.UpdatedAt = host.now.UnixMilli()
	svc.OnProjectTaskWorkReported(context.Background(), work2Answered)
	if _, stillExists := host.schedules[sched2Key]; stillExists {
		t.Fatalf("schedule %q not removed when needs_input cleared early", sched2Key)
	}
	// Even if a stale wake fires after 30m, 0 blocked items are created for task #2!
	host.now = host.now.Add(25 * time.Minute)
	if err := handleNeedsInputWake(context.Background(), host, native.WakeEvent{
		ID: testEventID(), Topic: wakeTopicNeedsInput, Payload: sched2.Payload,
	}); err != nil {
		t.Fatal(err)
	}
	inbAfter, _ := store.ListInbox(proj, false)
	for _, it := range inbAfter {
		if it.Item == 2 {
			t.Fatalf("answered task #2 unexpectedly created blocked item: %+v", it)
		}
	}
}

func TestStage2L10QueueLeadTurnErrorCodesOrphanSchedulesAndScheduleError(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	proj := protocol.ProjectID{10}
	orphanProj := protocol.ProjectID{10, 99}
	missingProj := protocol.ProjectID{10, 98}
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	host := &p2FakeHost{
		fakeCommandCenterHost: fakeCommandCenterHost{
			nodeID:   protocol.NodeID{1},
			now:      now,
			projects: map[protocol.ProjectID]string{proj: "Alpha"},
		},
	}
	svc := &BoardService{host: host, store: store}
	host.svc = svc

	// 1. A -> B -> A gives 3 distinct lead session idempotency keys & 3 distinct sessions.
	c1, _ := store.SaveCharter(assistant.Charter{Project: proj, Lead: assistant.LeadBot}, 0)
	s1, _, err := queueLeadTurn(context.Background(), host, svc, c1, "hi 1", botLeadOrigin(), "k1")
	if err != nil {
		t.Fatal(err)
	}
	c2, _ := store.SaveCharter(assistant.Charter{Project: proj, Lead: assistant.LeadBot, Goal: "temp"}, c1.Revision)
	_ = c2
	// Change lead to Bot -> team? Use LeadBot -> role? BuildLeadSessionStart checks ListRoles, so test leadSessionKey + SaveCharter directly and queueLeadTurn across generations.
	cGen2, _ := store.SaveCharter(assistant.Charter{Project: proj, Lead: "role:00000000-0000-4000-8000-000000000001"}, c2.Revision)
	cGen3, _ := store.SaveCharter(assistant.Charter{Project: proj, Lead: assistant.LeadBot}, cGen2.Revision)
	if leadSessionKey(c1) == leadSessionKey(cGen2) || leadSessionKey(c1) == leadSessionKey(cGen3) || leadSessionKey(cGen2) == leadSessionKey(cGen3) {
		t.Fatalf("expected 3 distinct lead session keys for A->B->A, got %q, %q, %q", leadSessionKey(c1), leadSessionKey(cGen2), leadSessionKey(cGen3))
	}
	s3, _, err := queueLeadTurn(context.Background(), host, svc, cGen3, "hi 3", botLeadOrigin(), "k3")
	if err != nil || s3 == s1 {
		t.Fatalf("expected fresh session for generation 3: s1=%s s3=%s err=%v", s1, s3, err)
	}

	// 2. queueLeadTurn treats session as gone ONLY on NotFound or Expired, NEVER Conflict or Busy.
	cBound, _, _ := store.ReadCharter(proj)
	for _, nonTerminal := range []protocol.ErrorCode{protocol.ErrorCodeConflict, protocol.ErrorCodeBusy} {
		sessionsBefore := len(host.sessions)
		host.queueTurnErr = &protocol.Fault{Code: nonTerminal, Message: "transient"}
		if _, _, err := queueLeadTurn(context.Background(), host, svc, cBound, "msg", botLeadOrigin(), "k-nt"); err == nil {
			t.Fatalf("expected error for %s", nonTerminal)
		}
		if len(host.sessions) != sessionsBefore {
			t.Fatalf("%s unexpectedly recreated lead session!", nonTerminal)
		}
	}
	for _, terminal := range []protocol.ErrorCode{protocol.ErrorCodeNotFound, protocol.ErrorCodeExpired} {
		cCur, _, _ := store.ReadCharter(proj)
		sessionsBefore := len(host.sessions)
		calls := 0
		host.queueTurnErr = nil
		// Wrap via one-shot failing host.
		var retryErr error = &protocol.Fault{Code: terminal, Message: "gone"}
		failingHost := &oneShotFailQueueHost{p2FakeHost: host, firstErr: retryErr, calls: &calls}
		newSess, _, err := queueLeadTurn(context.Background(), failingHost, svc, cCur, "msg", botLeadOrigin(), "k-term-"+string(terminal))
		if err != nil || newSess == cCur.Session || len(host.sessions) != sessionsBefore+1 {
			t.Fatalf("%s did not recreate lead session cleanly: old=%s new=%s sessions=%d->%d err=%v",
				terminal, cCur.Session, newSess, sessionsBefore, len(host.sessions), err)
		}
	}
	host.queueTurnErr = nil

	// 3. Reconcile on open removes schedules for projects with no charter OR where ProjectExists is false,
	// and persists/retries Charter.ScheduleError without bumping Revision!
	if _, err := store.SaveCharter(assistant.Charter{
		Project: missingProj, Lead: assistant.LeadBot, Heartbeat: 15,
	}, 0); err != nil {
		t.Fatal(err)
	}
	// Seed schedules for orphanProj (no charter) and missingProj (ProjectExists==false).
	host.schedules = map[string]native.WakeSchedule{
		briefScheduleKey(orphanProj):      {Key: briefScheduleKey(orphanProj), Revision: 1, Enabled: true},
		heartbeatScheduleKey(missingProj): {Key: heartbeatScheduleKey(missingProj), Revision: 1, Enabled: true},
		needsInputScheduleKey(99, 1): {
			Key: needsInputScheduleKey(99, 1), Revision: 1, Enabled: true,
			Payload: json.RawMessage(`{"project":"` + missingProj.String() + `","item":99,"work_revision":1}`),
		},
	}
	if err := reconcileAllAssistantSchedules(context.Background(), host, store); err != nil {
		t.Fatalf("reconcileAllAssistantSchedules failed: %v", err)
	}
	if _, ok := host.schedules[briefScheduleKey(orphanProj)]; ok {
		t.Fatal("orphan schedule without charter was not removed")
	}
	if _, ok := host.schedules[heartbeatScheduleKey(missingProj)]; ok {
		t.Fatal("schedule for non-existent project was not removed")
	}
	if _, ok := host.schedules[needsInputScheduleKey(99, 1)]; ok {
		t.Fatal("needs-input schedule for non-existent project was not removed")
	}

	// Schedule reconcile error is stored in Charter.ScheduleError without bumping Revision, and cleared on retry!
	cActive, _, _ := store.ReadCharter(proj)
	cActive.Heartbeat = 30
	cActive, err = store.SaveCharter(cActive, cActive.Revision)
	if err != nil {
		t.Fatal(err)
	}
	host.setScheduleErr = errors.New("dispatch calendar offline")
	withErr, err := reconcileCharterAndRecordError(context.Background(), host, store, cActive)
	if err == nil || withErr.ScheduleError == "" || withErr.Revision != cActive.Revision {
		t.Fatalf("expected ScheduleError recorded without bumping Revision: charter=%+v err=%v", withErr, err)
	}
	// Retry when dispatch recovers clears ScheduleError (without bumping Revision).
	host.setScheduleErr = nil
	cleared, err := reconcileCharterAndRecordError(context.Background(), host, store, withErr)
	if err != nil || cleared.ScheduleError != "" || cleared.Revision != cActive.Revision {
		t.Fatalf("expected ScheduleError cleared on retry: charter=%+v err=%v", cleared, err)
	}
}

type oneShotFailQueueHost struct {
	*p2FakeHost
	firstErr error
	calls    *int
}

func (h *oneShotFailQueueHost) QueueModuleTurn(ctx context.Context, req native.ModuleTurn) (protocol.TurnID, error) {
	*h.calls++
	if *h.calls == 1 {
		return protocol.TurnID{}, h.firstErr
	}
	return h.p2FakeHost.QueueModuleTurn(ctx, req)
}

func TestStage2L11OpenBoardServiceBackfillsReviewInboxAndNewBriefClosesPreviousNotice(t *testing.T) {
	preProfile := t.TempDir()
	preStore := assistant.NewStore(preProfile)
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{11}

	if _, err := preStore.SaveCharter(assistant.Charter{Project: proj, Lead: assistant.LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	preCard, err := preStore.Create(assistant.Draft{Node: nodeID, Project: proj, Title: "In review pre-upgrade", Owner: "self"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := preStore.Move(preCard.ID, preCard.Revision, assistant.InReview); err != nil {
		t.Fatal(err)
	}
	// Strip the "inbox" array on disk to simulate a pre-upgrade store with an InReview card and NO inbox items.
	storePath := filepath.Join(preProfile, "assistant-work-items.json")
	rawBytes, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(rawBytes, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc, "inbox")
	stripped, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(storePath, stripped, 0o600); err != nil {
		t.Fatal(err)
	}
	if openBefore, err := preStore.ListInbox(proj, false); err != nil || len(openBefore) != 0 {
		t.Fatalf("expected 0 inbox items after strip, got %+v (%v)", openBefore, err)
	}

	// Opening BoardService runs BackfillReviewInbox() and creates exactly 1 review inbox item.
	svc, err := openBoardService(context.Background(), preProfile)
	if err != nil {
		t.Fatal(err)
	}
	_ = svc.Close()
	openAfterOpen, err := preStore.ListInbox(proj, false)
	if err != nil || len(openAfterOpen) != 1 || openAfterOpen[0].Kind != assistant.InboxReview || openAfterOpen[0].Item != preCard.ID {
		t.Fatalf("openBoardService did not backfill review inbox: %+v (%v)", openAfterOpen, err)
	}

	// Verify posting a second brief via buildPostProjectReportTool resolves the previous brief's H3 notice!
	host := &fakeCommandCenterHost{
		nodeID:   nodeID,
		now:      time.UnixMilli(1700000100000),
		projects: map[protocol.ProjectID]string{proj: "Alpha"},
	}
	svc2 := &BoardService{host: host, store: preStore}
	catalog, _ := loadCatalog()
	var postSpec native.ToolSpec
	for _, s := range catalog.Tools {
		if s.Name == "post_project_report" {
			postSpec = s
		}
	}
	inv := &native.AgentInvocation{Session: protocol.Session{ID: protocol.SessionID{0x11}}}
	postTool, _ := buildPostProjectReportTool(postSpec, host, svc2, inv, proj)
	if res := postTool.Execute(context.Background(), native.ToolRequest{
		Arguments: json.RawMessage(`{"kind":"brief","health":"on_track","summary":"Brief #1"}`),
	}); res.Failure != nil {
		t.Fatalf("brief #1 failed: %+v", res.Failure)
	}
	openBriefs1, _ := preStore.ListInbox(proj, false)
	var b1Key string
	for _, it := range openBriefs1 {
		if it.Kind == assistant.InboxBrief {
			b1Key = it.Key
		}
	}
	if b1Key == "" {
		t.Fatal("missing brief #1 inbox item")
	}
	if res := postTool.Execute(context.Background(), native.ToolRequest{
		Arguments: json.RawMessage(`{"kind":"brief","health":"on_track","summary":"Brief #2"}`),
	}); res.Failure != nil {
		t.Fatalf("brief #2 failed: %+v", res.Failure)
	}
	if !slices.Contains(host.resolved, b1Key) {
		t.Fatalf("posting brief #2 did not resolve previous brief #1 H3 notice %q: resolved=%+v", b1Key, host.resolved)
	}
}
