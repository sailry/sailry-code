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
	onBotTurnCompleted(ctx, host, native.TurnCompletionEvent{OriginModule: "bot", OriginLabel: projectReportOrigin, Session: turn.Session, Turn: protocol.TurnID{0x66, 1}, Status: protocol.ConversationStatusCompleted, ReplyText: "Ready for review"})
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
