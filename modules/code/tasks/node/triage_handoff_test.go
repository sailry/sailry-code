package tasksnode

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

func TestInboxFeedbackHandoffAndBulkDismiss(t *testing.T) {
	project, group := protocol.ProjectID{1}, protocol.TeamID{2}
	lead := protocol.RoleProfile{ID: protocol.RoleID{3}, Name: "Lin", Revision: 1}
	groupChat := protocol.SessionID{0x44}
	store := assistant.NewStore(t.TempDir())
	svc := &BoardService{store: store}
	if _, err := store.SaveCharter(assistant.Charter{Project: project, Lead: "team:" + group.String()}, 0); err != nil {
		t.Fatal(err)
	}
	host := &idempotentSessionFakeHost{roles: []protocol.RoleProfile{lead}, p2FakeHost: p2FakeHost{svc: svc, fakeCommandCenterHost: fakeCommandCenterHost{
		nodeID:            protocol.NodeID{1},
		projects:          map[protocol.ProjectID]string{project: "Atlas"},
		roles:             []protocol.RoleProfile{lead},
		teams:             []protocol.TeamProfile{{ID: group, Name: "Core", Revision: 1, Members: []protocol.RoleID{lead.ID}, Lead: &lead.ID}},
		directorySessions: map[string]protocol.SessionID{group.String(): groupChat},
	}}}
	svc.host = host
	items, err := store.UpsertTriageItems(host.nodeID, project, "src-1", []assistant.TriageItem{
		{Ref: protocol.ExternalRef{Provider: "sentry", Kind: "issue", ID: "9", Key: "ATLAS-9", Revision: "r1"}, Title: "Crash on save"},
		{Ref: protocol.ExternalRef{Provider: "sentry", Kind: "issue", ID: "10", Key: "ATLAS-10", Revision: "r1"}, Title: "Old warning"},
		{Ref: protocol.ExternalRef{Provider: "sentry", Kind: "issue", ID: "11", Key: "ATLAS-11", Revision: "r1"}, Title: "Older warning"},
	}, 1700000000000)
	if err != nil || len(items) != 3 {
		t.Fatalf("seed triage: %+v (%v)", items, err)
	}
	slices.SortFunc(items, func(a, b assistant.TriageItem) int { return strings.Compare(a.Ref.ID, b.Ref.ID) })
	crash := items[2]
	if crash.Title != "Crash on save" {
		t.Fatalf("unexpected seed order: %+v", items)
	}
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	call := func(action string, input any) (json.RawMessage, error) {
		t.Helper()
		raw, _ := json.Marshal(input)
		out, _, err := svc.CallWithEvents(ctx, host.nodeID, protocol.NewRequestID(), protocol.NativeModuleCall{
			Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, ProjectID: project, Action: action, Input: raw,
		})
		return out, err
	}

	out, err := call("triage_handoff", map[string]any{"project": project, "id": crash.ID, "locale": "zh-CN"})
	if err != nil || len(host.turns) != 1 {
		t.Fatalf("hand-off: %v, turns %+v", err, host.turns)
	}
	queued := host.turns[0]
	if queued.Session != groupChat {
		t.Fatalf("hand-off queued into session %v, want visible group chat %v", queued.Session, groupChat)
	}
	if queued.Origin.Label != triageHandoffOriginLabel || queued.Origin.Locales["zh-CN"] != "收件箱" || queued.Origin.Locales["ru"] == "" {
		t.Fatalf("hand-off missing localized Inbox origin, got %+v", queued.Origin)
	}
	if queued.Message.ExternalSender == nil || !strings.HasPrefix(queued.Message.ExternalSender.ExternalID, triageHandoffSenderPrefix) || queued.Message.ExternalSender.Channel != "Sentry" {
		t.Fatalf("hand-off missing system:inbox ExternalSender: %+v", queued.Message.ExternalSender)
	}
	if !strings.Contains(queued.Message.Text, " @Atlas ") || !strings.Contains(queued.Message.Text, " @ATLAS-9 ") || !strings.Contains(queued.Message.Text, "Crash on save") {
		t.Fatalf("hand-off text not normalized with spaced @project and @triage mentions: %q", queued.Message.Text)
	}
	if len(queued.Message.References) != 2 || queued.Message.References[0].Target.Kind != "project_ref" {
		t.Fatalf("hand-off missing project_ref + triage references: %+v", queued.Message.References)
	}
	// English locale also keeps spaces around @<project> and @<triage> and handles @-prefixed names cleanly.
	if enMsg := triageHandoffMessage("@acme/web", crash, "en"); !strings.Contains(enMsg, " @acme/web ") || !strings.Contains(enMsg, " @"+triageEntityLabel(crash)+" ") || strings.Contains(enMsg, "@@") {
		t.Fatalf("en hand-off text = %q", enMsg)
	}
	// Queued hand-off message carries a structured triage entity reference so follow-up turns preserve exact ID & project.
	foundTriageRef := false
	for _, ref := range queued.Message.References {
		if ref.Target.Kind == "entity" {
			if payload, ok := protocol.DataAs[protocol.ConversationReferenceTargetEntityPayload](ref.Target.Data); ok &&
				payload.Type == "triage" && payload.ID == strconv.FormatUint(crash.ID, 10) && payload.Project == project.String() && ref.Label == triageEntityLabel(crash) {
				foundTriageRef = true
			}
		}
	}
	if !foundTriageRef {
		t.Fatalf("hand-off message missing triage entity reference: %+v", queued.Message.References)
	}
	var res struct {
		Turn protocol.TurnID `json:"turn"`
	}
	if err := json.Unmarshal(out, &res); err != nil || res.Turn == (protocol.TurnID{}) {
		t.Fatalf("hand-off result %s (%v)", out, err)
	}

	// Re-clicking hand-off on a still-open item uses a fresh request key so a
	// failed earlier turn does not permanently wedge retries.
	if _, err := call("triage_handoff", map[string]any{"project": project, "id": crash.ID}); err != nil {
		t.Fatalf("second hand-off: %v", err)
	}
	if len(host.turns) != 2 || host.turns[1].IdempotencyKey == host.turns[0].IdempotencyKey {
		t.Fatalf("expected distinct retry turn, got %+v", host.turns)
	}

	// The visible squad-desk hand-off turn receives read_triage_detail and
	// unapproved triage_external_item for projects led by the group (even in propose mode).
	teamSel := protocol.TeamReference{ID: group}
	inv := &native.AgentInvocation{}
	inv.Session.ID = groupChat
	inv.Session.Association = &protocol.ConversationAssociation{
		Namespace: "sailry-code", Kind: assistant.SquadDeskAssociation, ID: group.String(),
	}
	inv.Turn.Roles.Execution = protocol.ConversationExecutionTeam
	inv.Turn.Roles.Team = &teamSel
	inv.Turn.Roles.Profiles = []protocol.RoleProfile{lead}
	inv.Turn.Roles.SelectedRole = lead.ID
	inv.Turn.Roles.ReplySpeaker = lead.Name
	inv.Message = queued.Message
	// Spoofed system:inbox ExternalSender without trusted TurnOrigin must NOT be treated as a hand-off.
	if isTriageHandoffTurn(inv) {
		t.Fatal("spoofed system:inbox ExternalSender without TurnOrigin was accepted as triage hand-off")
	}
	inv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: triageHandoffOriginLabel}
	toolHost := &stage2ToolHost{p2FakeHost: host.p2FakeHost}
	tools, err := (module{}).ToolsForTurn(t.Context(), toolHost, inv)
	if err != nil {
		t.Fatalf("ToolsForTurn on squad hand-off: %v", err)
	}
	var readTool, triageTool *native.Tool
	for i := range tools {
		switch tools[i].Definition.Name {
		case "read_triage_detail":
			readTool = &tools[i]
		case "triage_external_item":
			triageTool = &tools[i]
		}
	}
	if readTool == nil || triageTool == nil {
		t.Fatalf("expected read_triage_detail and triage_external_item on squad hand-off, got %d tools", len(tools))
	}
	if readTool.TurnInstruction.Text != "" {
		t.Fatalf("expected transient triage hand-off instruction out of persisted TurnInstruction, got %q", readTool.TurnInstruction.Text)
	}
	ephemeralCtx, err := (module{}).ModelContextForTurn(t.Context(), toolHost, inv)
	if err != nil {
		t.Fatalf("ModelContextForTurn on squad hand-off: %v", err)
	}
	joinedCtx := strings.Join(ephemeralCtx, "\n")
	if !strings.Contains(joinedCtx, project.String()) || !strings.Contains(joinedCtx, "role:"+lead.ID.String()) {
		t.Fatalf("expected triage hand-off ModelContextForTurn with project UUID and valid owner ID, got %q", joinedCtx)
	}
	if triageTool.Approval {
		t.Fatalf("expected direct triage_external_item (Approval=false) for led project hand-off")
	}
	// Verify read_triage_detail accepts project name and rejects bare "@".
	readArgs, _ := json.Marshal(map[string]any{"project": "Atlas", "id": crash.ID})
	readRes := readTool.Execute(t.Context(), native.ToolRequest{Arguments: readArgs})
	if readRes.Failure != nil {
		t.Fatalf("read_triage_detail with project name failed: %+v", readRes.Failure)
	}
	atArgs, _ := json.Marshal(map[string]any{"project": "@", "id": crash.ID})
	if atRes := readTool.Execute(t.Context(), native.ToolRequest{Arguments: atArgs}); atRes.Failure == nil {
		t.Fatal("read_triage_detail accepted bare @ project wildcard")
	}
	// Handoff turn cannot touch a different triage item on the same project.
	otherArgs, _ := json.Marshal(map[string]any{"project": "Atlas", "id": items[0].ID, "action": "dismiss"})
	if otherRes := triageTool.Execute(t.Context(), native.ToolRequest{Arguments: otherArgs}); otherRes.Failure == nil {
		t.Fatal("hand-off turn was allowed to dismiss a different triage item")
	}

	// Bulk dismiss the two non-crash items while crash is still open.
	if _, err := call("triage_dismiss_open", map[string]any{"project": project, "ids": []uint64{items[0].ID, items[1].ID, 999}}); err != nil {
		t.Fatal(err)
	}
	open, err := store.ListTriageItems(project, false)
	if err != nil || len(open) != 1 || open[0].ID != crash.ID {
		t.Fatalf("bulk dismiss left %+v (%v)", open, err)
	}
	if _, err := call("triage_handoff", map[string]any{"project": project, "id": items[0].ID}); err == nil {
		t.Fatal("handed off feedback that was already dismissed")
	}

	// Promote crash in a group desk while passing a specialist member role ID as owner;
	// verify card.Owner is pinned to the group lead and SourceGroup is stamped.
	worker := protocol.RoleProfile{ID: protocol.NewRoleID(), Revision: 1, Key: "worker", Name: "Worker"}
	toolHost.roles = append(toolHost.roles, worker)
	toolHost.teams[0].Members = append(toolHost.teams[0].Members, worker.ID)
	promArgs, _ := json.Marshal(map[string]any{"project": "Atlas", "id": crash.ID, "action": "promote", "owner": "role:" + worker.ID.String()})
	promRes := triageTool.Execute(t.Context(), native.ToolRequest{Arguments: promArgs})
	if promRes.Failure != nil {
		t.Fatalf("triage_external_item with project name + owner name failed: %+v", promRes.Failure)
	}
	promotedPayload, _ := json.Marshal(promRes.Value)
	var promoted struct {
		Item assistant.Item `json:"item"`
	}
	if err := json.Unmarshal(promotedPayload, &promoted); err != nil || promoted.Item.Owner != "role:"+lead.ID.String() || promoted.Item.SourceGroup != "team:"+group.String() {
		t.Fatalf("promoted card = %+v (err=%v), want owner role:%s and source_group team:%s", promoted.Item, err, lead.ID, group)
	}

	// Verify "self" remains canonical human owner even in a squad desk.
	if resolved, err := resolveOwnerCatalog(t.Context(), toolHost, inv, "self"); err != nil || resolved != "self" {
		t.Fatalf("resolveOwnerCatalog(self) = %q (%v), want self", resolved, err)
	}

	// Verify set_contact_permission rejects project-scoped calls, normalizes "sailry" <-> LeadBot ("bot"),
	// and ProjectWorkDefaults reads the persisted permissions.
	if _, err := call("set_contact_permission", map[string]any{"target": "team:" + group.String(), "permission": protocol.PermissionFull}); err == nil {
		t.Fatal("project-scoped set_contact_permission succeeded, want permission_denied")
	}
	callProfile := func(action string, input any) (json.RawMessage, error) {
		t.Helper()
		raw, _ := json.Marshal(input)
		out, _, err := svc.CallWithEvents(ctx, host.nodeID, protocol.NewRequestID(), protocol.NativeModuleCall{
			Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, Action: action, Input: raw,
		})
		return out, err
	}
	if perm, err := store.ContactPermission("team:" + group.String()); err != nil || perm != protocol.PermissionSmart {
		t.Fatalf("default contact permission = %q (%v), want smart", perm, err)
	}
	if _, err := callProfile("set_contact_permission", map[string]any{"target": "team:" + group.String(), "permission": protocol.PermissionFull}); !faultIs(err, protocol.ErrorCodeInvalidRequest) {
		t.Fatalf("legacy squad permission change must reject: %v", err)
	}
	if _, err := callProfile("set_contact_permission", map[string]any{"target": "sailry", "permission": protocol.PermissionAsk}); !faultIs(err, protocol.ErrorCodeInvalidRequest) {
		t.Fatalf("legacy Sailry permission change must reject: %v", err)
	}
	if perm, err := store.ContactPermission(assistant.LeadBot); err != nil || perm != protocol.PermissionSmart {
		t.Fatalf("LeadBot contact permission after refused change = %q (%v), want smart", perm, err)
	}
	if _, perm := (module{}).ProjectWorkDefaults(t.Context(), toolHost, protocol.StartProjectTaskInput{Project: project, SourceGroup: &group}); perm == nil || *perm != protocol.PermissionAsk {
		t.Fatalf("ProjectWorkDefaults squad permission without authority = %v, want ask", perm)
	}
	if _, perm := (module{}).ProjectWorkDefaults(t.Context(), toolHost, protocol.StartProjectTaskInput{Project: protocol.ProjectID{99}}); perm == nil || *perm != protocol.PermissionAsk {
		t.Fatalf("ProjectWorkDefaults Sailry fallback permission without authority = %v, want ask", perm)
	}

	// The owner's chats dispatch directly unless the charter explicitly restricts
	// the project to read-only observe mode.
	if direct, err := svc.directProjectTasks(protocol.ProjectID{88}); err != nil || !direct {
		t.Fatalf("directProjectTasks(unconfigured) = %v, %v; want true, nil", direct, err)
	}
	if _, err := store.SaveCharter(assistant.Charter{Project: protocol.ProjectID{87}, Lead: assistant.LeadBot, Autonomy: assistant.AutonomyPropose}, 0); err != nil {
		t.Fatal(err)
	}
	if direct, err := svc.directProjectTasks(protocol.ProjectID{87}); err != nil || direct {
		t.Fatalf("directProjectTasks(propose) = %v, %v; want false, nil", direct, err)
	}
	if _, err := store.SaveCharter(assistant.Charter{Project: protocol.ProjectID{86}, Lead: assistant.LeadBot, Autonomy: assistant.AutonomyObserve}, 0); err != nil {
		t.Fatal(err)
	}
	if direct, err := svc.directProjectTasks(protocol.ProjectID{86}); err != nil || direct {
		t.Fatalf("directProjectTasks(observe) = %v, %v; want false, nil", direct, err)
	}

	// Verify prompts and tool descriptions do not mention removed concepts (fenced tasks/card blocks or pre-execution confirm)
	// and that group coordinator instructions include the group member role catalog.
	for _, forbidden := range []string{"```tasks", "```card", "card JSON"} {
		if strings.Contains(coordinatorRules, forbidden) {
			t.Fatalf("coordinatorRules still references removed concept %q", forbidden)
		}
	}
	if !strings.Contains(coordinatorRules, "sailry-task://") || !strings.Contains(coordinatorRules, "sailry-inbox://") || !strings.Contains(coordinatorRules, "sailry-bot://") {
		t.Fatalf("coordinatorRules missing unified inline link rules: %q", coordinatorRules)
	}
	catalog, err := loadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range catalog.Tools {
		if strings.Contains(spec.Description, "must confirm first") || strings.Contains(spec.Description, "plan card") {
			t.Fatalf("tools.json %q still has stale description: %s", spec.Name, spec.Description)
		}
	}
	var listTool *native.Tool
	for i := range tools {
		if tools[i].Definition.Name == "list_project_tasks" {
			listTool = &tools[i]
			break
		}
	}
	if listTool == nil || !strings.Contains(listTool.TurnInstruction.Text, "role:"+lead.ID.String()) {
		t.Fatalf("group lead contact_discussion missing member role catalog: %+v", listTool)
	}
}

type contactQueueHost struct {
	*p2FakeHost
	directory native.ModuleService
}

func (h *contactQueueHost) ModuleService(name string) (native.ModuleService, bool) {
	return h.directory, name == bot.ModuleID
}

func TestFeedbackAndMemberDiscussionUseRegisteredBotHost(t *testing.T) {
	ctx := t.Context()
	group, project, session := protocol.TeamID{1}, protocol.ProjectID{2}, protocol.SessionID{3}
	directory := &routingHost{stage2ToolHost: &stage2ToolHost{}, first: session}
	directory.teams = []protocol.TeamProfile{{ID: group, Name: "Core", Revision: 1}}
	provider := bot.Module(BotOptions()...).(native.ModuleServiceProvider)
	botService, err := provider.OpenModuleService(sdktest.WithModuleCallEnvironment(ctx, directory, ""), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer botService.Close()
	host := &contactQueueHost{p2FakeHost: &p2FakeHost{}, directory: botService}
	host.nodeID = protocol.NodeID{4}
	host.projects = map[protocol.ProjectID]string{project: "App"}
	store := assistant.NewStore(t.TempDir())
	svc := &BoardService{host: host, store: store}
	if _, err = store.SaveCharter(assistant.Charter{Project: project, Lead: "team:" + group.String()}, 0); err != nil {
		t.Fatal(err)
	}
	items, err := store.UpsertTriageItems(host.nodeID, project, "source", []assistant.TriageItem{{Ref: protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "42", Key: "app#42", Revision: "1"}, Title: "Fix save"}}, 1700000000000)
	if err != nil || len(items) != 1 {
		t.Fatalf("triage: %v, %v", items, err)
	}
	if _, err = svc.handoffTriage(ctx, host, project, items[0].ID, "en", protocol.NewRequestID()); err != nil {
		t.Fatal(err)
	}
	next := protocol.SessionID{99}
	directory.first = next
	payload, err := json.Marshal(memberOpinionsPayload{Group: "team:" + group.String(), Session: session, Topic: "Review", Lead: protocol.RoleReference{ID: protocol.RoleID{5}, Revision: 1}, Members: []protocol.RoleReference{{ID: protocol.RoleID{6}, Revision: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := handleMemberOpinionsWake(ctx, host, native.WakeEvent{ID: testEventID(), Payload: payload}); err != nil {
		t.Fatal(err)
	}
	if len(host.turns) != 0 || len(directory.turns) != 2 {
		t.Fatalf("task host queued %d, Bot host queued %d", len(host.turns), len(directory.turns))
	}
	for i, req := range directory.turns {
		inv := &native.AgentInvocation{}
		inv.Session.Association = &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.SquadDeskAssociation, ID: group.String()}
		inv.Message = req.Message
		inv.Run.TurnOrigin = &protocol.TurnOrigin{Module: bot.ModuleID, Label: req.Origin.Label}
		if req.Session != []protocol.SessionID{session, next}[i] || (i == 0 && !isTriageHandoffTurn(inv)) || (i == 1 && !isMemberOpinionsTurn(inv)) {
			t.Fatalf("unrecognized contact turn %d", i)
		}
		inv.Run.TurnOrigin.Module = "unrelated"
		if isTriageHandoffTurn(inv) || isMemberOpinionsTurn(inv) {
			t.Fatal("unrelated module trusted")
		}
	}
}
