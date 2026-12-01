package assistantnode

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type fakeCommandCenterHost struct {
	native.Host
	nodeID            protocol.NodeID
	now               time.Time
	projects          map[protocol.ProjectID]string
	published         []protocol.NotificationDraft
	resolved          []string
	sessions          []native.ModuleSessionStart
	storedSessions    map[protocol.SessionID]protocol.Session
	sessionWatermark  uint64
	turns             []native.ModuleTurn
	nextSess          byte
	nextTurn          byte
	schedules         map[string]native.WakeSchedule
	setScheduleErr    error
	standingGrants    []protocol.StandingApproval
	standingGrantsErr error
	projectSessions   map[protocol.ProjectID][]native.ProjectSession
	listedProjects    []protocol.ProjectID
	teams             []protocol.TeamProfile
	roles             []protocol.RoleProfile
	directorySessions map[string]protocol.SessionID
	deliveries        []native.TaskDeliveryPost
}

func (h *fakeCommandCenterHost) ListProjectSessions(_ context.Context, project protocol.ProjectID, limit int) ([]native.ProjectSession, error) {
	if limit < 1 || limit > native.MaxProjectSessions {
		return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "limit"}
	}
	h.listedProjects = append(h.listedProjects, project)
	out := h.projectSessions[project]
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// AllowStandingApproval mirrors the Node seam: the binding names the grant
// operation and the one project it may match.
func (h *fakeCommandCenterHost) AllowStandingApproval(tool native.Tool, operation protocol.ToolOperation, project protocol.ProjectID) (native.Tool, error) {
	if tool.Binding == nil || !tool.Approval {
		return native.Tool{}, permissionDenied("not a custom write tool")
	}
	binding := *tool.Binding
	binding.Module, binding.AllowStandingApproval = assistantModuleID, true
	binding.StandingOperation, binding.StandingProject = &operation, &project
	tool.Binding = &binding
	return tool, nil
}

func (h *fakeCommandCenterHost) LocalNodeID() protocol.NodeID { return h.nodeID }
func (h *fakeCommandCenterHost) CurrentUser(_ context.Context) (protocol.User, error) {
	return protocol.User{ID: protocol.UserID{1}, Local: true}, nil
}
func (h *fakeCommandCenterHost) Now() time.Time {
	if h.now.IsZero() {
		return time.UnixMilli(1700000000000)
	}
	return h.now
}
func (h *fakeCommandCenterHost) ProjectExists(_ context.Context, project string) (bool, error) {
	id, err := protocol.ParseProjectID(project)
	if err != nil {
		return false, nil
	}
	_, ok := h.projects[id]
	return ok, nil
}
func (h *fakeCommandCenterHost) CheckProjectAccess(_ context.Context, project protocol.ProjectID, _ bool) error {
	if _, ok := h.projects[project]; !ok {
		return permissionDenied("project access is unavailable")
	}
	return nil
}
func (h *fakeCommandCenterHost) ReadSession(_ context.Context, session protocol.SessionID) (protocol.Session, error) {
	if s, ok := h.storedSessions[session]; ok {
		return s, nil
	}
	return protocol.Session{}, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "session not found"}
}
func (h *fakeCommandCenterHost) SessionCreationWatermark(_ context.Context) (uint64, error) {
	return h.sessionWatermark, nil
}
func (h *fakeCommandCenterHost) projectName(project protocol.ProjectID) string {
	return h.projects[project]
}
func (h *fakeCommandCenterHost) ListTeams(_ context.Context) ([]protocol.TeamProfile, error) {
	return slices.Clone(h.teams), nil
}
func (h *fakeCommandCenterHost) ListRoles(_ context.Context) ([]protocol.RoleProfile, error) {
	return slices.Clone(h.roles), nil
}
func (h *fakeCommandCenterHost) LatestDirectorySession(_ context.Context, _, _, identity string) (protocol.SessionID, error) {
	return h.directorySessions[identity], nil
}
func (h *fakeCommandCenterHost) PostTaskDelivery(_ context.Context, post native.TaskDeliveryPost) (bool, error) {
	for _, existing := range h.deliveries {
		if existing.Session == post.Session && existing.DedupKey == post.DedupKey {
			return false, nil
		}
	}
	h.deliveries = append(h.deliveries, post)
	return true, nil
}
func (h *fakeCommandCenterHost) PublishNotification(_ context.Context, draft protocol.NotificationDraft) (protocol.NotificationNotice, error) {
	h.published = append(h.published, draft)
	return protocol.NotificationNotice{Content: draft}, nil
}
func (h *fakeCommandCenterHost) ResolveNotification(_ context.Context, key string) error {
	h.resolved = append(h.resolved, key)
	return nil
}
func (h *fakeCommandCenterHost) StartModuleSession(_ context.Context, req native.ModuleSessionStart) (protocol.SessionID, error) {
	for _, a := range req.ReuseActiveAssociations {
		for id, session := range h.storedSessions {
			if session.Association != nil && session.Association.SameIdentity(a) && activeSailryDiscussion(session) {
				return id, nil
			}
		}
	}
	h.sessions = append(h.sessions, req)
	h.nextSess++
	id := protocol.SessionID{0x55, h.nextSess}
	if h.storedSessions == nil {
		h.storedSessions = map[protocol.SessionID]protocol.Session{}
	}
	session := protocol.Session{ID: id, CreationOrder: uint64(h.nextSess), Association: req.Start.Association}
	session.Roles.Execution = req.Start.Execution
	h.storedSessions[id] = session
	return id, nil
}
func (h *fakeCommandCenterHost) PublishWake(_ context.Context, _ string, _ json.RawMessage, _ string) (protocol.EventID, error) {
	return protocol.EventID{}, nil
}

func (h *fakeCommandCenterHost) QueueModuleTurn(_ context.Context, req native.ModuleTurn) (protocol.TurnID, error) {
	h.turns = append(h.turns, req)
	h.nextTurn++
	return protocol.TurnID{0x66, h.nextTurn}, nil
}
func (h *fakeCommandCenterHost) SetWakeSchedule(_ context.Context, s native.WakeSchedule) (native.WakeSchedule, error) {
	if h.setScheduleErr != nil {
		return native.WakeSchedule{}, h.setScheduleErr
	}
	if h.schedules == nil {
		h.schedules = make(map[string]native.WakeSchedule)
	}
	s.Revision++
	h.schedules[s.Key] = s
	return s, nil
}
func (h *fakeCommandCenterHost) RemoveWakeSchedule(_ context.Context, key string, _ uint64) error {
	delete(h.schedules, key)
	return nil
}
func (h *fakeCommandCenterHost) ListWakeSchedules(_ context.Context, prefix string) ([]native.WakeSchedule, error) {
	var out []native.WakeSchedule
	for k, v := range h.schedules {
		if strings.HasPrefix(k, prefix) {
			out = append(out, v)
		}
	}
	return out, nil
}
func (h *fakeCommandCenterHost) ListStandingApprovals(_ context.Context, project *protocol.ProjectID) ([]protocol.StandingApproval, error) {
	if h.standingGrantsErr != nil {
		return nil, h.standingGrantsErr
	}
	nowMs := h.Now().UnixMilli()
	var out []protocol.StandingApproval
	for _, g := range h.standingGrants {
		if !g.Active(nowMs) {
			continue
		}
		if project != nil && g.Scope.Project != nil && *g.Scope.Project != *project {
			continue
		}
		out = append(out, g)
	}
	return out, nil
}

func TestBotConversationProjectLeadAssociations(t *testing.T) {
	const (
		projID = "00000000-0000-4000-8000-0000000000aa"
		roleID = "00000000-0000-4000-8000-000000000001"
		teamID = "00000000-0000-4000-8000-000000000002"
		model  = `{"execution":"model","profiles":[],"providers":[]}`
		role   = `{"execution":"team","profiles":[{"id":"` + roleID + `","revision":1,"key":"reviewer","name":"Reviewer","description":"","read_only":true,"skills":[],"instructions":""}],"providers":[]}`
		team   = `{"execution":"team","team":{"id":"` + teamID + `","revision":1},"profiles":[],"providers":[]}`
		badMod = `{"execution":"model","team":{"id":"` + teamID + `","revision":1},"profiles":[],"providers":[]}`
		badTm  = `{"execution":"team","profiles":[],"providers":[]}`
	)
	leadAssoc := func(id string, members bool) string {
		if members {
			return `{"namespace":"sailry-code","kind":"project_lead","id":"` + id + `","members":{"teams":["` + teamID + `"]}}`
		}
		return `{"namespace":"sailry-code","kind":"project_lead","id":"` + id + `"}`
	}
	for _, tc := range []struct {
		name, association, roster string
		projectBound, want        bool
		wantOwner                 string
	}{
		{"model lead", leadAssoc("project:"+projID, false), model, false, true, "bot"},
		{"team lead", leadAssoc("project:"+projID, false), team, false, false, ""},
		{"role lead", leadAssoc("project:"+projID, false), role, false, false, ""},
		{"invalid project id", leadAssoc("project:not-a-uuid", false), model, false, false, ""},
		{"lead with members rejected", leadAssoc("project:"+projID, true), model, false, false, ""},
		{"project-bound lead rejected", leadAssoc("project:"+projID, false), team, true, false, ""},
		{"model lead with team roster rejected", leadAssoc("project:"+projID, false), badMod, false, false, ""},
		{"team lead without team or role rejected", leadAssoc("project:"+projID, false), badTm, false, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var inv native.AgentInvocation
			if err := json.Unmarshal([]byte(tc.association), &inv.Session.Association); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tc.roster), &inv.Session.Roles); err != nil {
				t.Fatal(err)
			}
			if tc.projectBound {
				inv.Session.Project = new(protocol.ProjectID{1})
			}
			if got := botConversation(&inv); got != tc.want {
				t.Fatalf("botConversation() = %v, want %v", got, tc.want)
			}
			if tc.want {
				pid, ok := leadProjectID(&inv)
				if !ok || pid.String() != projID {
					t.Fatalf("leadProjectID() = (%s, %v), want %s", pid, ok, projID)
				}

			}
		})
	}
}

func TestPrepareLeadBoardArgsAndOptionalSchema(t *testing.T) {
	leadProj := protocol.ProjectID{1, 2, 3, 4}
	otherProj := protocol.ProjectID{9, 8, 7, 6}

	prepareWrite := prepareLeadBoardArgs(leadProj, false)
	out, err := prepareWrite(context.Background(), json.RawMessage(`{"title":"Ship","message":"Details"}`))
	if err != nil {
		t.Fatalf("prepareWrite omitted project: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(out, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["project"] != leadProj.String() {
		t.Fatalf("injected project = %v, want %s", obj["project"], leadProj)
	}
	if _, err := prepareWrite(context.Background(), json.RawMessage(`{"project":"`+otherProj.String()+`","title":"Bad","message":"Cross"}`)); err == nil {
		t.Fatal("expected foreign project to be rejected")
	}

	prepareRead := prepareLeadBoardArgs(leadProj, true)
	out, err = prepareRead(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("prepareRead empty args: %v", err)
	}
	obj = nil
	if err := json.Unmarshal(out, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["project"] != leadProj.String() {
		t.Fatalf("read injected project = %v, want %s", obj["project"], leadProj)
	}
	// Execution receipt query (work=true) must NOT inject project (would violate validProjectTaskRead).
	out, err = prepareRead(context.Background(), json.RawMessage(`{"work":true}`))
	if err != nil {
		t.Fatalf("prepareRead work=true: %v", err)
	}
	obj = nil
	if err := json.Unmarshal(out, &obj); err != nil {
		t.Fatal(err)
	}
	if _, hasProj := obj["project"]; hasProj {
		t.Fatalf("work=true read unexpectedly injected project: %v", obj)
	}

	catalog, err := loadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range catalog.Tools {
		if spec.Name != "create_project_todo" && spec.Name != "assign_task_owner" {
			continue
		}
		adj := leadOptionalProjectSpec(spec)
		var schema map[string]any
		if err := json.Unmarshal(adj.Parameters, &schema); err != nil {
			t.Fatalf("unmarshal %s schema: %v", spec.Name, err)
		}
		for _, req := range schema["required"].([]any) {
			if req == "project" {
				t.Fatalf("%s schema still requires project in lead session", spec.Name)
			}
		}
	}
}

func TestCommandCenterCustomToolsDirect(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	nodeID := protocol.NodeID{7}
	projA := protocol.ProjectID{1, 1}
	projB := protocol.ProjectID{2, 2}
	projSecret := protocol.ProjectID{3, 3}
	leadSessionA := protocol.SessionID{10}

	host := &fakeCommandCenterHost{
		nodeID: nodeID,
		now:    time.UnixMilli(1700000100000),
		projects: map[protocol.ProjectID]string{
			projA: "Alpha",
			projB: "Beta",
		},
	}
	svc := &BoardService{host: host, store: store}

	if _, err := store.SaveCharter(assistant.Charter{
		Project:  projA,
		Lead:     assistant.LeadBot,
		Goal:     "Keep Alpha green",
		Autonomy: assistant.AutonomyPropose,
	}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveCharter(assistant.Charter{
		Project:  projB,
		Lead:     assistant.LeadBot,
		Goal:     "Keep Beta green",
		Autonomy: assistant.AutonomyPropose,
	}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveCharter(assistant.Charter{
		Project:  projSecret,
		Lead:     assistant.LeadBot,
		Goal:     "Unauthorized project",
		Autonomy: assistant.AutonomyPropose,
	}, 0); err != nil {
		t.Fatal(err)
	}
	taskA, err := store.Create(assistant.Draft{Node: nodeID, Project: projA, Title: "Audit latency"})
	if err != nil {
		t.Fatal(err)
	}

	catalog, err := loadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	specByName := make(map[string]native.ToolSpec, len(catalog.Tools))
	for _, s := range catalog.Tools {
		specByName[s.Name] = s
	}

	invA := &native.AgentInvocation{Session: protocol.Session{ID: leadSessionA}}

	// 1. post_project_report (brief) updates Charter health/status and creates brief inbox item.
	postTool, err := buildPostProjectReportTool(specByName["post_project_report"], host, svc, invA, projA)
	if err != nil {
		t.Fatal(err)
	}
	if !postTool.ReadOnly || postTool.Binding == nil || !postTool.Binding.DiscussionAllowed {
		t.Fatalf("post_project_report must be ReadOnly + DiscussionAllowed: %+v", postTool.Binding)
	}
	res := postTool.Execute(context.Background(), native.ToolRequest{
		ID:        "r1",
		Name:      "post_project_report",
		Arguments: json.RawMessage(`{"kind":"brief","health":"at_risk","summary":"Latency spike under load","done":["Added profiling"],"doing":["Fixing hot loop"],"risks":["P99 above SLO"],"next":["Ship patch"],"items":[1]}`),
	})
	if res.Failure != nil {
		t.Fatalf("post_project_report failed: %+v", res.Failure)
	}
	charterA, ok, err := store.ReadCharter(projA)
	if err != nil || !ok || charterA.Health != assistant.HealthAtRisk || charterA.Status != "Latency spike under load" {
		t.Fatalf("charter not updated by report: %+v, ok=%v, err=%v", charterA, ok, err)
	}
	reportsA, err := store.ListReports(projA, 10)
	if err != nil || len(reportsA) != 1 || len(reportsA[0].Items) != 1 || reportsA[0].Items[0] != taskA.ID {
		t.Fatalf("unexpected reports: %+v, err=%v", reportsA, err)
	}

	// 2. escalate_to_owner creates decision item linked to leadSessionA.
	escTool, err := buildEscalateToOwnerTool(specByName["escalate_to_owner"], host, svc, invA, projA)
	if err != nil {
		t.Fatal(err)
	}
	res = escTool.Execute(context.Background(), native.ToolRequest{
		ID:        "e1",
		Name:      "escalate_to_owner",
		Arguments: json.RawMessage(`{"kind":"decision","key":"alpha-rollout","title":"Ship hotfix tonight?","body":"Tests pass locally.","options":["Ship now","Wait for morning"],"item":1}`),
	})
	if res.Failure != nil {
		t.Fatalf("escalate_to_owner failed: %+v", res.Failure)
	}
	inboxA, err := store.ListInbox(projA, false)
	if err != nil || len(inboxA) != 2 { // 1 brief + 1 decision
		t.Fatalf("expected 2 open inbox items for Alpha, got %+v (%v)", inboxA, err)
	}
	var decisionID uint64
	for _, it := range inboxA {
		if it.Kind == assistant.InboxDecision {
			decisionID = it.ID
		}
	}
	if decisionID == 0 {
		t.Fatal("missing decision inbox item")
	}

	// 3. Cross-project resolve_escalation from Project B MUST be rejected by ID AND by full key,
	// while a bare key suffix is isolated to Project B (NotFound, never touches Project A).
	invB := &native.AgentInvocation{Session: protocol.Session{ID: protocol.SessionID{11}}}
	resolveToolB, err := buildResolveEscalationTool(specByName["resolve_escalation"], host, svc, invB, projB)
	if err != nil {
		t.Fatal(err)
	}
	byID := resolveToolB.Execute(context.Background(), native.ToolRequest{
		ID:        "x1",
		Name:      "resolve_escalation",
		Arguments: json.RawMessage(`{"id":` + jsonNumber(decisionID) + `}`),
	})
	if byID.Failure == nil || byID.Failure.Code != protocol.ErrorCodePermissionDenied {
		t.Fatalf("expected cross-project resolve by ID to fail with PermissionDenied, got %+v", byID)
	}
	fullKeyA := assistant.EscalationInboxKey(projA, leadSessionA, "alpha-rollout")
	byFullKey := resolveToolB.Execute(context.Background(), native.ToolRequest{
		ID:        "x2",
		Name:      "resolve_escalation",
		Arguments: json.RawMessage(`{"key":"` + fullKeyA + `"}`),
	})
	if byFullKey.Failure == nil || byFullKey.Failure.Code != protocol.ErrorCodePermissionDenied {
		t.Fatalf("expected cross-project resolve by full key to fail with PermissionDenied, got %+v", byFullKey)
	}
	byShortKey := resolveToolB.Execute(context.Background(), native.ToolRequest{
		ID:        "x2b",
		Name:      "resolve_escalation",
		Arguments: json.RawMessage(`{"key":"alpha-rollout"}`),
	})
	if byShortKey.Failure != nil {
		t.Fatalf("expected isolated short key in Project B to succeed with empty resolved list, got %+v", byShortKey)
	}
	if rawShort, _ := json.Marshal(byShortKey.Value); !strings.Contains(string(rawShort), `"resolved":[]`) {
		t.Fatalf("expected empty resolved list for isolated short key in Project B, got %s", rawShort)
	}
	// Verify Alpha's decision item is STILL open after Project B's attempts.
	stillOpenA, err := store.ListInbox(projA, false)
	if err != nil || !slices.ContainsFunc(stillOpenA, func(it assistant.InboxItem) bool { return it.ID == decisionID }) {
		t.Fatalf("Project B resolve_escalation touched Alpha's decision item: %+v (%v)", stillOpenA, err)
	}

	// Same-project resolve_escalation succeeds.
	resolveToolA, err := buildResolveEscalationTool(specByName["resolve_escalation"], host, svc, invA, projA)
	if err != nil {
		t.Fatal(err)
	}
	okRes := resolveToolA.Execute(context.Background(), native.ToolRequest{
		ID:        "x3",
		Name:      "resolve_escalation",
		Arguments: json.RawMessage(`{"id":` + jsonNumber(decisionID) + `}`),
	})
	if okRes.Failure != nil {
		t.Fatalf("same-project resolve_escalation failed: %+v", okRes.Failure)
	}

	// 4. list_project_reports returns ONLY authorized projects (Alpha, Beta) and never projSecret.
	listTool, err := buildListProjectReportsTool(specByName["list_project_reports"], host, svc)
	if err != nil {
		t.Fatal(err)
	}
	if !listTool.ReadOnly || listTool.Binding == nil || !listTool.Binding.DiscussionAllowed {
		t.Fatalf("list_project_reports must be ReadOnly + DiscussionAllowed: %+v", listTool.Binding)
	}
	listRes := readProjectReportsFor(svc, host.projects, host.Now(), "", 5)
	if listRes.Failure != nil {
		t.Fatalf("list_project_reports failed: %+v", listRes.Failure)
	}
	raw, err := json.Marshal(listRes.Value)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), projSecret.String()) || strings.Contains(string(raw), "Unauthorized project") {
		t.Fatalf("list_project_reports leaked unauthorized project: %s", raw)
	}
	if !strings.Contains(string(raw), "Latency spike under load") || !strings.Contains(string(raw), "Alpha") {
		t.Fatalf("list_project_reports missing expected Alpha report: %s", raw)
	}
	// Requesting unauthorized project directly fails with PermissionDenied.
	unauthRes := readProjectReportsFor(svc, host.projects, host.Now(), projSecret.String(), 5)
	if unauthRes.Failure == nil || unauthRes.Failure.Code != protocol.ErrorCodePermissionDenied {
		t.Fatalf("expected unauthorized project request to fail with PermissionDenied, got %+v", unauthRes)
	}

	// 5. buildLeadTurnContext stays within 8 KiB and includes project ID, goal, and autonomy.
	ctxPart := buildLeadTurnContext(context.Background(), host, svc, projA, "Alpha", charterA, true)
	if !strings.Contains(ctxPart.Text, projA.String()) || !strings.Contains(ctxPart.Text, "Keep Alpha green") || !strings.Contains(ctxPart.Text, "propose") {
		t.Fatalf("lead context missing key fields: %s", ctxPart.Text)
	}
	if len(ctxPart.Text) > assistant.DefaultDigestMaxBytes {
		t.Fatalf("lead context exceeded 8 KiB: %d bytes", len(ctxPart.Text))
	}

	// 6. Verify H3 notices were published for brief + escalation and resolved on resolve_escalation.
	if len(host.published) < 2 {
		t.Fatalf("expected >= 2 H3 notices published, got %+v", host.published)
	}
	for _, notice := range host.published {
		if notice.Target == nil || notice.Target.Page != assistantNoticePage || notice.Key == "" {
			t.Fatalf("published notice missing Target or Key: %+v", notice)
		}
	}
	if len(host.resolved) != 1 || host.resolved[0] != fullKeyA {
		t.Fatalf("expected %s notice resolved, got %+v", fullKeyA, host.resolved)
	}

	// 8. Reconciling brief schedules creates, updates, and removes schedules cleanly.
	charterWithBrief := assistant.Charter{
		Project:  projA,
		Lead:     assistant.LeadBot,
		Autonomy: assistant.AutonomyPropose,
		Brief:    assistant.BriefSchedule{Enabled: true, Weekdays: []int{1, 2, 3, 4, 5}, Hour: 9, Minute: 0, Timezone: "UTC"},
	}
	if err := reconcileCharterBriefSchedule(context.Background(), host, charterWithBrief); err != nil {
		t.Fatalf("reconcileCharterBriefSchedule create: %v", err)
	}
	if sched, ok := host.schedules[briefScheduleKey(projA)]; !ok || !sched.Enabled || sched.Topic != wakeTopicBrief || sched.Missed != native.WakeMissedCoalesce {
		t.Fatalf("unexpected reconciled schedule: %+v", host.schedules)
	}
	// Idempotent second reconcile does not bump revision.
	rev1 := host.schedules[briefScheduleKey(projA)].Revision
	if err := reconcileCharterBriefSchedule(context.Background(), host, charterWithBrief); err != nil {
		t.Fatalf("reconcileCharterBriefSchedule no-op: %v", err)
	}
	if host.schedules[briefScheduleKey(projA)].Revision != rev1 {
		t.Fatalf("no-op reconcile unexpectedly bumped revision from %d to %d", rev1, host.schedules[briefScheduleKey(projA)].Revision)
	}
	// Disabling removes the schedule.
	charterWithBrief.Brief.Enabled = false
	if err := reconcileCharterBriefSchedule(context.Background(), host, charterWithBrief); err != nil {
		t.Fatalf("reconcileCharterBriefSchedule disable: %v", err)
	}
	if _, exists := host.schedules[briefScheduleKey(projA)]; exists {
		t.Fatalf("disabled brief schedule was not removed: %+v", host.schedules)
	}
}

func jsonNumber(n uint64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
