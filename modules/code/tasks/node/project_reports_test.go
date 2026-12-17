package tasksnode

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestProjectReportLifecycle(t *testing.T) {
	ctx := t.Context()
	host := &p2FakeHost{}
	host.now = time.Now()
	host.nodeID = protocol.NodeID{1}
	project := protocol.ProjectID{1}
	host.projects = map[protocol.ProjectID]string{project: "Shop", {2}: "Private"}
	role := protocol.RoleID{3}
	host.roles = []protocol.RoleProfile{{ID: role, Name: "Luna"}}
	host.svc = &BoardService{host: host, store: assistant.NewStore(t.TempDir())}
	for id, name := range host.projects {
		if _, err := host.svc.store.Create(assistant.Draft{Node: host.nodeID, Project: id, Title: name + " task"}); err != nil {
			t.Fatal(err)
		}
	}
	bc := boardCallCtx{ctx: ctx, host: host, user: protocol.User{Local: true}, allowed: host.projects, s: host.svc}
	p := assistant.ReportPlan{Bot: "role:" + role.String(), Name: "Daily report", Instructions: "Summarize recent tasks", Frequency: "daily", Hour: 9, Timezone: "UTC", Project: project}
	call := func(action string, plan assistant.ReportPlan, dest any) error {
		raw, _ := json.Marshal(plan)
		bc.call = protocol.NativeModuleCall{Action: action, Input: raw}
		out, _, err := bc.projectReports()
		if err != nil || dest == nil {
			return err
		}
		return json.Unmarshal(out, dest)
	}
	const save = "project_report_save"
	invalid := p
	invalid.Bot = "team:default"
	if call(save, invalid, nil) == nil {
		t.Fatal("allowed a team")
	}
	bc.user.Local = false
	if call(save, p, nil) == nil || call("project_reports", p, nil) == nil {
		t.Fatal("allowed a remote user")
	}
	bc.user.Local = true
	if err := call(save, p, &p); err != nil {
		t.Fatal(err)
	}
	schedule := host.schedules[projectReportPrefix+p.ID]
	ev := native.WakeEvent{ID: testEventID(), Topic: schedule.Topic, Payload: schedule.Payload}
	wake := func() {
		t.Helper()
		if err := (module{}).OnWake(ctx, host, ev); err != nil {
			t.Fatal(err)
		}
	}
	wake()
	wake()
	if len(host.turns) != 1 || len(host.sessions) != 1 || len(host.published) != 0 {
		t.Fatalf("unexpected dispatch %v", host.turns)
	}
	turn := host.turns[0]
	prompt, err := host.svc.projectReportPrompt(ctx, host, p)
	if err != nil || !strings.Contains(prompt, "Shop task") || strings.Contains(prompt, "Private") || turn.Origin.Label != projectReportOrigin || turn.Message.ExternalSender == nil || turn.Message.ExternalSender.ExternalID != projectReportSender+project.String() || turn.Message.Text != p.Instructions {
		t.Fatal(turn)
	}
	history := func(state string) {
		t.Helper()
		var reports assistant.ProjectReports
		if err := call("project_reports", p, &reports); err != nil {
			t.Fatal(err)
		}
		if len(reports.Deliveries) != 1 || reports.Deliveries[0].State != state || reports.Deliveries[0].Session != turn.Session {
			t.Fatalf("unexpected delivery: %+v", reports)
		}
	}
	history("pending")
	done := native.TurnCompletionEvent{OriginModule: assistantModuleID, OriginLabel: projectReportOrigin, Session: turn.Session, Turn: protocol.TurnID{0x66, 1}, Status: protocol.ConversationStatusCompleted, ReplyText: "Ready for review"}
	onBotTurnCompleted(ctx, host, done)
	history("pending")
	(module{}).OnTurnCompleted(ctx, host, done)
	history("sent")
	prev := p
	p.Paused = true
	if err := call(save, p, &p); err != nil {
		t.Fatal(err)
	}
	if call(save, prev, nil) == nil {
		t.Fatal("accepted stale edit")
	}
	ev.ID = testEventID()
	wake()
	p.Paused = false
	p.Frequency = "interval"
	p.Hours = 2
	if err := call(save, p, &p); err != nil {
		t.Fatal(err)
	}
	wake()
	if err := call("project_report_delete", p, nil); err != nil {
		t.Fatal(err)
	}
	wake()
	if len(host.turns) != 1 || len(host.schedules) != 0 {
		t.Fatal("stale wake was admitted")
	}
	history("sent")
}

func TestProjectReportTaskLinksAndHistory(t *testing.T) {
	host := &p2FakeHost{}
	host.nodeID = protocol.NodeID{1}
	project := protocol.ProjectID{1}
	host.projects = map[protocol.ProjectID]string{project: "Shop"}
	store := assistant.NewStore(t.TempDir())
	host.svc = &BoardService{host: host, store: store}
	create := func(node protocol.NodeID, name string) assistant.Item {
		t.Helper()
		it, err := store.Create(assistant.Draft{Project: project, Node: node, Title: name, Owner: "self"})
		if err != nil {
			t.Fatal(err)
		}
		return it
	}
	it := create(host.nodeID, "Invoice layout")
	create(protocol.NodeID{2}, "Remote secret")
	it, err := store.Move(it.ID, it.Revision, assistant.InProgress)
	if err != nil {
		t.Fatal(err)
	}
	it, err = store.Deliver(it.ID, it.Revision, "Ready for review")
	if err != nil {
		t.Fatal(err)
	}
	inv := &native.AgentInvocation{Message: protocol.ConversationInput{Text: "Summarize work", ExternalSender: &protocol.ConversationExternalSender{Name: "Brief", ExternalID: projectReportSender + project.String() + "|Asia/Shanghai"}}}
	prompt := func(now time.Time) string {
		t.Helper()
		host.now = now
		parts, err := reportTurnContext(t.Context(), host, inv)
		if err != nil || len(parts) != 1 {
			t.Fatalf("context: %v %v", parts, err)
		}
		return parts[0]
	}
	at := time.UnixMilli(it.UpdatedAt)
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	text := prompt(at)
	if !strings.Contains(text, "[#T-1](sailry-task://1)") || strings.Contains(text, "Remote secret") || strings.Contains(text, "sailry-task://2") || !strings.Contains(text, "delivered="+at.In(zone).Format(time.RFC3339)) || strings.Contains(text, "accepted=") {
		t.Fatal(text)
	}
	it, err = store.Accept(it.ID, it.Revision, "Verified")
	if err != nil {
		t.Fatal(err)
	}
	at = time.UnixMilli(it.UpdatedAt).In(zone)
	if text := prompt(at); !strings.Contains(text, "accepted="+at.Format(time.RFC3339)) {
		t.Fatal(text)
	}
	boundary := time.Date(at.Year(), at.Month(), at.Day()+7, 0, 0, 0, 0, zone)
	if text := prompt(boundary.Add(-time.Millisecond)); !strings.Contains(text, "accepted=") {
		t.Fatal(text)
	}
	if text := prompt(boundary); strings.Contains(text, "accepted=") || !strings.Contains(text, "updated=") {
		t.Fatal(text)
	}
}

func TestPrivateBotReportTools(t *testing.T) {
	h, inv, key := privateBotFixture(t)
	// Bot and task modules have independent wake namespaces.
	taskHost := &p2FakeHost{fakeCommandCenterHost: h.fakeCommandCenterHost, svc: h.svc}
	h.svc.host = taskHost
	tools := privateBotTools(t, h, inv)
	list, manage := tools["list_project_reports"], tools["manage_project_report"]
	if list.Execute == nil || manage.Execute == nil || !list.ReadOnly || list.Approval || manage.ReadOnly || !manage.Approval {
		t.Fatal("expected a report reader and an approval-gated editor")
	}
	project := protocol.ProjectID{1}
	args := `{"action":"create","name":"Morning","project":"` + project.String() + `","instructions":"Summarize work","frequency":"daily","hour":9,"timezone":"UTC"}`
	for _, bad := range []string{
		strings.Replace(args, project.String(), "", 1),
		strings.Replace(args, project.String(), (protocol.ProjectID{5}).String(), 1),
		`{"action":"create","name":"Invalid","project":"all","instructions":"Test","frequency":"interval","hours":1,"timezone":"Not/AZone"}`,
		strings.Replace(args, `"action"`, `"bot":"role:other","action"`, 1),
		`{"action":"delete"}`,
	} {
		if runTool(t, manage, bad).Failure == nil {
			t.Fatalf("accepted invalid request: %s", bad)
		}
	}
	plan := decodeToolValue[assistant.ReportPlan](t, runTool(t, manage, args))
	if plan.Bot != key || plan.Project != project || len(taskHost.schedules) != 1 || len(h.schedules) != 0 {
		t.Fatal("wrong schedule namespace or recipient")
	}
	schedule := taskHost.schedules[projectReportPrefix+plan.ID]
	ev := native.WakeEvent{ID: testEventID(), Topic: schedule.Topic, Payload: schedule.Payload}
	for range 2 {
		if err := (module{}).OnWake(t.Context(), taskHost, ev); err != nil {
			t.Fatal(err)
		}
	}
	if len(taskHost.turns) != 1 {
		t.Fatal("duplicate or missing delivery")
	}
	turn := taskHost.turns[0]
	onBotTurnCompleted(t.Context(), h, native.TurnCompletionEvent{OriginModule: "bot", OriginLabel: projectReportOrigin, Session: turn.Session, Turn: protocol.TurnID{0x66, 1}, Status: protocol.ConversationStatusCompleted, ReplyText: "Summary"})
	foreign := plan
	foreign.ID = strings.Repeat("a", 32)
	foreign.Bot = "role:" + protocol.NewRoleID().String()
	raw, _ := json.Marshal(foreign)
	taskHost.schedules[projectReportPrefix+foreign.ID] = native.WakeSchedule{Key: projectReportPrefix + foreign.ID, Topic: projectReportTopic, Payload: raw, Revision: 1, Enabled: true}
	if err := h.svc.store.RecordReportDelivery(assistant.ReportDelivery{Event: "other", Bot: foreign.Bot, Project: project, Body: "private"}); err != nil {
		t.Fatal(err)
	}
	page := decodeToolValue[assistant.ProjectReports](t, runTool(t, list, `{"limit":1}`))
	if len(page.Plans) != 1 || page.Plans[0].ID != plan.ID || len(page.Deliveries) != 1 || page.Deliveries[0].Body != "Summary" {
		t.Fatalf("wrong scoped reports: %+v", page)
	}
	change := func(action string, p assistant.ReportPlan) native.ToolResult {
		raw, _ := json.Marshal(map[string]any{"action": action, "id": p.ID, "revision": p.Revision})
		return runTool(t, manage, string(raw))
	}
	if change("delete", foreign).Failure == nil {
		t.Fatal("deleted another Bot's plan")
	}
	paused := decodeToolValue[assistant.ReportPlan](t, change("pause", plan))
	if !paused.Paused || change("delete", plan).Failure == nil {
		t.Fatal("stale revision accepted or pause failed")
	}
	edit, _ := json.Marshal(map[string]any{"id": paused.ID, "revision": paused.Revision, "action": "update", "name": "Afternoon", "instructions": "Summarize work", "project": project.String(), "frequency": "daily", "hour": 15, "timezone": "UTC"})
	paused = decodeToolValue[assistant.ReportPlan](t, runTool(t, manage, string(edit)))
	if !paused.Paused || paused.Hour != 15 {
		t.Fatal("edit should preserve paused state")
	}
	resumed := decodeToolValue[assistant.ReportPlan](t, change("resume", paused))
	if resumed.Paused || change("delete", resumed).Failure != nil {
		t.Fatal("resume/delete failed")
	}
	page = decodeToolValue[assistant.ProjectReports](t, runTool(t, list, "{}"))
	if len(page.Plans) != 0 || len(page.Deliveries) != 1 {
		t.Fatal("history must survive plan deletion")
	}
	delete(h.projects, project)
	page = decodeToolValue[assistant.ProjectReports](t, runTool(t, list, "{}"))
	if len(page.Deliveries) != 0 {
		t.Fatal("revoked project still visible")
	}
	inv.Turn.Config.Mode = protocol.WorkModePlan
	tools = privateBotTools(t, h, inv)
	if tools["manage_project_report"].Execute != nil || tools["list_project_reports"].Execute == nil || runTool(t, manage, args).Failure == nil {
		t.Fatal("plan mode should only read reports")
	}
	inv.Turn.Config.Mode = protocol.WorkModeCode
	inv.Run.TurnOrigin = &protocol.TurnOrigin{Module: "bot", Label: projectReportOrigin}
	if got, err := (taskToolContributor{}).ToolsForContact(t.Context(), h, inv, bot.ContactInfo{Key: key}); err != nil || len(got) > 0 {
		t.Fatal("report wake received task tools")
	}
	inv.Run.TurnOrigin.Module = assistantModuleID
	if len(privateBotTools(t, h, inv)) != 0 {
		t.Fatal("fallback report wake received task tools")
	}
	inv.Run.TurnOrigin = nil
	inv.Session.Archived = true
	if runTool(t, list, "{}").Failure == nil {
		t.Fatal("stale private chat received reports")
	}
}
