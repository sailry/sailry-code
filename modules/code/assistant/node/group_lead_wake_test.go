package assistantnode

import (
	"slices"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestGroupLeadWakeTools(t *testing.T) {
	project, group := protocol.ProjectID{1}, protocol.TeamID{2}
	member := protocol.RoleProfile{ID: protocol.RoleID{3}, Name: "Member", Revision: 1}
	store := assistant.NewStore(t.TempDir())
	svc := &BoardService{store: store}
	charter, err := store.SaveCharter(assistant.Charter{Project: project, Lead: "team:" + group.String(), Autonomy: assistant.AutonomyPropose}, 0)
	if err != nil {
		t.Fatal(err)
	}
	host := &idempotentSessionFakeHost{p2FakeHost: p2FakeHost{svc: svc, fakeCommandCenterHost: fakeCommandCenterHost{projects: map[protocol.ProjectID]string{project: "Demo"}, teams: []protocol.TeamProfile{{ID: group, Revision: 1, Members: []protocol.RoleID{member.ID}, Lead: &member.ID}}}}}
	ok, err := queueProjectWakeTurn(t.Context(), host, svc, charter, "Review the project", heartbeatOrigin(), "heartbeat-1", host.Now())
	if err != nil || !ok || len(host.sessions) != 1 || len(host.turns) != 1 {
		t.Fatalf("wake admitted %v: %v, sessions %d turns %d", ok, err, len(host.sessions), len(host.turns))
	}
	start, queued := host.sessions[0].Start, host.turns[0]
	if start.Team == nil || start.Team.ID != group || !queued.AutoStart || queued.IdempotencyKey != "heartbeat-1" || start.Association.Kind != protocol.ProjectLeadAssociationKind {
		t.Fatalf("start %+v, queued %+v", start, queued)
	}
	toolHost := &stage2ToolHost{p2FakeHost: host.p2FakeHost}
	session := host.storedSessions[queued.Session]
	session.Roles.Profiles = []protocol.RoleProfile{member}
	inv := native.AgentInvocation{Session: session, Message: queued.Message}
	inv.Turn.Roles = session.Roles
	inv.Turn.Config.Mode = protocol.WorkModeCode
	origin := queued.Origin
	origin.Module = assistantModuleID
	inv.Run.TurnOrigin = &origin
	getTools := func(inv native.AgentInvocation) []string {
		t.Helper()
		toolHost.scopedConfigs = nil
		tools, err := (module{}).ToolsForTurn(t.Context(), toolHost, &inv)
		if err != nil {
			t.Fatal(err)
		}
		names := make([]string, 0, len(tools))
		for _, tool := range tools {
			names = append(names, tool.Definition.Name)
		}
		return names
	}
	names := getTools(inv)
	for _, name := range []string{"list_project_tasks", "list_triage_items", "read_triage_detail", "triage_external_item", "post_project_report", "dispatch_project_task"} {
		if !slices.Contains(names, name) {
			t.Fatalf("missing group wake tool %s: %v", name, names)
		}
	}
	for _, cfg := range toolHost.scopedConfigs {
		if cfg.AllowStandingApproval {
			t.Fatal("propose autonomy received standing approval")
		}
	}
	for _, change := range []func(*native.AgentInvocation){
		func(i *native.AgentInvocation) { i.Turn.Roles.ReplySpeaker = member.Name },
		func(i *native.AgentInvocation) { i.Turn.Roles.SelectedRole = member.ID },
		func(i *native.AgentInvocation) { i.Turn.Roles.Team = &protocol.TeamReference{ID: protocol.TeamID{9}} },
		func(i *native.AgentInvocation) { i.Turn.Roles.Team = &protocol.TeamReference{ID: group, Revision: 2} },
		func(i *native.AgentInvocation) { i.Session.ID = protocol.SessionID{0x99} },
	} {
		bad := inv
		change(&bad)
		if names := getTools(bad); len(names) != 0 {
			t.Fatalf("unmatched session or speaker received %v", names)
		}
	}
}
