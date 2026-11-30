package assistantnode

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestLeadReportCombinesBriefsInTheGroupChat(t *testing.T) {
	ctx := context.Background()
	store := assistant.NewStore(t.TempDir())
	team, leadRole := protocol.TeamID{9}, protocol.RoleID{7}
	alpha, beta, gamma := protocol.ProjectID{1}, protocol.ProjectID{2}, protocol.ProjectID{3}
	groupChat := protocol.SessionID{0x44}
	host := &p2FakeHost{fakeCommandCenterHost: fakeCommandCenterHost{
		nodeID:            protocol.NodeID{1},
		now:               time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC),
		projects:          map[protocol.ProjectID]string{alpha: "Alpha", beta: "Beta", gamma: "Gamma"},
		teams:             []protocol.TeamProfile{{ID: team, Name: "Core", Lead: &leadRole, Members: []protocol.RoleID{leadRole}}},
		roles:             []protocol.RoleProfile{{ID: leadRole, Name: "Lin"}},
		directorySessions: map[string]protocol.SessionID{team.String(): groupChat},
	}}
	svc := &BoardService{host: host, store: store}
	host.svc = svc
	lead := "team:" + team.String()
	brief := assistant.BriefSchedule{Enabled: true, Weekdays: []int{1, 2, 3, 4, 5}, Hour: 9, Timezone: "UTC"}
	for _, c := range []assistant.Charter{
		{Project: alpha, Lead: lead, Brief: brief},
		{Project: beta, Lead: lead, Brief: brief},
		{Project: gamma, Lead: lead},
	} {
		if _, err := store.SaveCharter(c, 0); err != nil {
			t.Fatal(err)
		}
	}
	post := func(project protocol.ProjectID, kind, summary string, done ...string) {
		t.Helper()
		if _, _, _, err := store.PostReport(assistant.Report{Project: project, Kind: kind, Health: assistant.HealthOnTrack, Summary: summary, Done: done}, false); err != nil {
			t.Fatal(err)
		}
	}
	post(alpha, assistant.ReportKindBrief, "Alpha shipped login", "Login")
	post(alpha, assistant.ReportKindUpdate, "Alpha mid-day update")
	post(beta, assistant.ReportKindBrief, noChangeBriefSummary)
	post(gamma, assistant.ReportKindBrief, "Gamma has no brief plan")

	scheduleLeadReport(ctx, host, lead)
	sched, ok := host.schedules[leadReportSchedulePrefix+lead]
	if !ok || sched.Topic != wakeTopicLeadReport {
		t.Fatalf("lead report schedule = %+v", host.schedules)
	}
	scheduleLeadReport(ctx, host, lead)
	if again := host.schedules[leadReportSchedulePrefix+lead]; again.Revision != sched.Revision {
		t.Fatal("a pending lead report was pushed back by a later brief")
	}

	wake := func() {
		t.Helper()
		if err := handleLeadReportWake(ctx, host, native.WakeEvent{Topic: wakeTopicLeadReport, Payload: sched.Payload}); err != nil {
			t.Fatal(err)
		}
	}
	wake()
	if len(host.deliveries) != 1 {
		t.Fatalf("deliveries = %+v", host.deliveries)
	}
	first := host.deliveries[0]
	report := decodeLeadReport(t, first.Text)
	if first.Session != groupChat || first.Speaker != "Lin" || len(report.Projects) != 1 ||
		report.Projects[0].Project != alpha || report.Projects[0].Name != "Alpha" || report.Projects[0].Summary != "Alpha shipped login" {
		t.Fatalf("combined report = %+v in %+v", report, first)
	}

	wake()
	if len(host.deliveries) != 1 {
		t.Fatalf("the same briefs were reported twice: %+v", host.deliveries)
	}

	post(beta, assistant.ReportKindBrief, "Beta fixed the crash")
	post(alpha, assistant.ReportKindBrief, "Alpha is green")
	wake()
	if len(host.deliveries) != 2 {
		t.Fatalf("deliveries = %+v", host.deliveries)
	}
	report = decodeLeadReport(t, host.deliveries[1].Text)
	if len(report.Projects) != 2 || report.Projects[0].Project != beta || report.Projects[1].Summary != "Alpha is green" {
		t.Fatalf("second report = %+v", report)
	}
}

func decodeLeadReport(t *testing.T, text string) assistant.LeadReport {
	t.Helper()
	body, ok := strings.CutPrefix(text, "```"+assistant.LeadReportBlock+"\n")
	body, closed := strings.CutSuffix(body, "\n```")
	var report assistant.LeadReport
	if !ok || !closed || json.Unmarshal([]byte(body), &report) != nil {
		t.Fatalf("not a lead report block: %q", text)
	}
	return report
}
