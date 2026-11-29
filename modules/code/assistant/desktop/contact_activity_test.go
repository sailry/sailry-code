package desktop

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestActivityFiltersPendingWorkAndProjectTimeline(t *testing.T) {
	a, b := protocol.ProjectID{1}, protocol.ProjectID{2}
	s := screen{View: viewInbox, Inbox: []inboxRow{
		{InboxItem: service.InboxItem{Project: a, Kind: service.InboxApproval}, LiveApproval: true},
		{InboxItem: service.InboxItem{Project: a, Kind: service.InboxDecision}},
		{InboxItem: service.InboxItem{Project: a, Kind: service.InboxReview}},
		{InboxItem: service.InboxItem{Project: a, Kind: service.InboxBlocked}},
		{InboxItem: service.InboxItem{Project: a, Kind: service.InboxBrief}},
	}, ProjectTriage: []service.TriageItem{{Project: a, Status: service.TriageOpen}, {Project: b, Status: service.TriageOpen}},
		ProjectActivity: &recipientInfo{Timeline: []inspectorEvent{{Item: service.Item{Project: a}}, {Item: service.Item{Project: b}}}}}
	s.Feed = buildWorkFeed(s)
	cat := i18n.New(Locales)
	var kinds []inboxTab
	kind := inboxPending
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		layout := workFeedLayout{}
		layout.update(c, s, kind, a.String(), false)
		kinds = nil
		for _, day := range layout.groups {
			for _, entry := range day.rows {
				if entry.project != a.String() {
					t.Fatal("foreign project in filtered activity")
				}
				kinds = append(kinds, entry.kind)
			}
		}
	}, 700, 400)
	tester.Frame()
	if !slices.Equal(kinds, []inboxTab{inboxPending, inboxPending, inboxPending, inboxPending, inboxIssues}) {
		t.Fatalf("pending entries = %v", kinds)
	}
	kind = inboxProgress
	tester.Frame()
	if !slices.Equal(kinds, []inboxTab{inboxProgress}) {
		t.Fatalf("project progress = %v", kinds)
	}
}

func TestActivityListsEachProposalWithItsProjectAndOriginalConversation(t *testing.T) {
	node, first, second := protocol.NodeID{1}, protocol.ProjectID{2}, protocol.ProjectID{3}
	session := managerTestSession(4)
	waiting := protocol.ActivityWaitingApproval
	session.Activity.Waiting = &waiting
	scope := service.Scope{Node: node, Target: sailry}
	p := workbench{services: view.Services{Node: node}, proposals: []deskProposal{
		{Project: first, Title: "Review login", Session: session.ID, Approval: "a", CreatedAt: 100},
		{Project: second, Title: "Fix exports", Session: session.ID, Approval: "b", CreatedAt: 110},
	}, data: catalog{connected: true, recipients: []recipient{{recipientRow: recipientRow{Key: sailry}}}, associated: map[service.Scope]protocol.SessionID{scope: session.ID}, sessions: map[protocol.SessionID]view.Session{session.ID: session}}}
	rows := p.buildCommandCenterInbox()
	if len(rows) != 2 || rows[0].Project != second || rows[1].Project != first || rows[0].Session != session.ID || inboxRowKey(rows[0]) == inboxRowKey(rows[1]) {
		t.Fatalf("approval rows = %+v", rows)
	}
}

func TestProjectHealthNamesTheStatusOnItsOwnHost(t *testing.T) {
	local, peer := protocol.NodeID{1}, protocol.NodeID{2}
	project := protocol.ProjectID{3}
	p := workbench{
		services: view.Services{Node: local},
		charters: []service.Charter{{Project: project, Health: service.HealthAtRisk}},
		hosts: hostState{index: map[protocol.NodeID]hostIndex{
			peer: {Projects: []hostProject{{ID: project, Charter: service.Charter{Health: service.HealthOnTrack}}}},
		}},
	}
	catalog := i18n.New(Locales)
	window := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		ui.Column(c).Children(func() {
			for _, owner := range []protocol.NodeID{local, peer} {
				row := kit.SidebarProjectRow{
					Key: owner.String() + "/" + project.String(), Title: "Atlas",
					Badge: func() string {
						return p.projectBadge(c.Key("code"), &native.ProjectMenuProject{ID: project.String(), Host: owner.String()})
					},
				}
				row.Draw(c, func() {})
			}
		})
	}, 180, 60)
	window.SetLocale("en")
	window.Frame()
	var statuses []string
	for _, row := range window.AccessAll() {
		if row.Role == ui.RoleDisclosure && row.Name == "Atlas" {
			statuses = append(statuses, row.Description)
			if row.Description == "" {
				continue
			}
			dot, ok := window.Find(row.Description)
			if !ok || dot.W != 6 || dot.H != 6 || dot.Y < row.Bounds.Y || dot.Y+dot.H > row.Bounds.Y+row.Bounds.H {
				t.Fatalf("project row %q has an invalid health mark %+v", row.Description, dot)
			}
		}
	}
	// On track is left unmarked; only a project needing a look has a dot.
	if !slices.Equal(statuses, []string{"At risk", ""}) {
		t.Fatalf("project health by host = %q", statuses)
	}
}

func TestActivityKeepsOneBriefWithItsOwnHostAndProjectReceipt(t *testing.T) {
	node, peer := protocol.NodeID{1}, protocol.NodeID{2}
	project, other := protocol.ProjectID{1}, protocol.ProjectID{2}
	report := service.Report{ID: 7, Project: project, Kind: service.ReportKindBrief, Summary: "Release brief", At: 400}
	local := service.InboxItem{ID: 12, Report: report.ID, Project: project, Kind: service.InboxBrief, CreatedAt: report.At, Session: protocol.SessionID{9}}
	remote := local
	remote.ID = 13
	another := local
	another.ID, another.Project = 14, other
	s := screen{Host: node, View: viewInbox, ProjectReports: []service.Report{report}, Inbox: []inboxRow{
		{Node: peer, InboxItem: remote}, {InboxItem: another}, {InboxItem: local},
	}}
	feed := buildWorkFeed(s)
	if len(feed) != 3 {
		t.Fatalf("one report plus two unrelated notifications produced %d activity rows", len(feed))
	}
	var unmatched []uint64
	for _, entry := range feed {
		if entry.inbox {
			unmatched = append(unmatched, s.Inbox[entry.index].ID)
		} else if entry.kind != inboxReports || entry.receipt == nil || entry.receipt.ID != local.ID || entry.receipt.Session != local.Session {
			t.Fatalf("report lost its original acknowledgment or source conversation: %+v", entry)
		}
	}
	if !slices.Equal(unmatched, []uint64{remote.ID, another.ID}) {
		t.Fatalf("receipt identity crossed host or project: %v", unmatched)
	}
	s.Inbox = nil
	after := buildWorkFeed(s)
	if len(after) != 1 || after[0].inbox || after[0].receipt != nil || s.ProjectReports[after[0].index].Summary != report.Summary {
		t.Fatalf("resolving the inbox item removed its report: %+v", after)
	}
}
