package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestBossModeSidebarRemovesBoardInboxAndCountsWaiting(t *testing.T) {
	node := protocol.NodeID{1}
	groupKey := "team:dev"
	botKey := "role:coder"
	p := &workbench{
		services: view.Services{Node: node},
		data: catalog{
			contacts: []contactRow{
				{recipientRow: recipientRow{Key: groupKey, ID: "dev", Group: "team", Name: "Dev Team"}, Node: node, Chatted: true},
				{recipientRow: recipientRow{Key: botKey, ID: "coder", Group: "role", Name: "Coder"}, Node: node, Chatted: true},
			},
		},
		items: []service.Item{
			{ID: 1, Node: node, Title: "Needs boss merge", Status: service.InReview, OwnerAsk: "Confirm merge?", SourceGroup: groupKey},
			{ID: 2, Node: node, Title: "In review without ask", Status: service.InReview, OwnerAsk: "", SourceGroup: groupKey},
			{ID: 3, Node: node, Title: "Active bot work", Status: service.InProgress, Owner: botKey},
		},
	}

	contacts := p.sidebarContacts()
	byKey := map[string]contactRow{}
	for _, c := range contacts {
		byKey[c.Key] = c
	}
	if byKey[groupKey].WaitingCount != 1 || !byKey[groupKey].Waiting {
		t.Fatalf("expected group WaitingCount=1, got %+v", byKey[groupKey])
	}
	if !byKey[botKey].Running || byKey[botKey].WaitingCount != 0 {
		t.Fatalf("expected bot Running=true WaitingCount=0, got %+v", byKey[botKey])
	}

	p.projection = screen{Contacts: contacts}
	var openedRecordsFor string
	w := ui.NewTester(func(c *ui.Context) {
		sections := p.chatSidebarSections(c, screenActions{
			OpenRecords: func(key string) { openedRecordsFor = key },
		})
		if len(sections) != 2 {
			t.Fatalf("expected 2 sidebar sections (Bots, Groups) without top Board/Inbox, got %d", len(sections))
		}
		if sections[0].Key != "assistant-bots" || sections[0].HeaderAction == nil {
			t.Fatalf("expected assistant-bots section with permanent Records HeaderAction")
		}
		if len(sections[1].Rows) != 1 || len(sections[1].Rows[0].Menu) == 0 {
			t.Fatalf("expected group row with context menu including View records")
		}
		sections[1].Rows[0].Menu[0].Run()
	}, 400, 300)
	_ = w
	if openedRecordsFor != groupKey {
		t.Fatalf("expected View records menu to filter to %q, got %q", groupKey, openedRecordsFor)
	}
}

func TestBossModeParseReportSections(t *testing.T) {
	raw := "已完成权限修复。\n做了：\n1. 修复了鉴权校验\n2. 补充了单测\n没做：\n- 未改移动端代码\n下一步：\n请确认是否合并。"
	sec := parseBossReportSections(raw)
	if sec.Summary != "已完成权限修复。" {
		t.Fatalf("unexpected summary: %q", sec.Summary)
	}
	if len(sec.Done) != 2 || sec.Done[0] != "修复了鉴权校验" || sec.Done[1] != "补充了单测" {
		t.Fatalf("unexpected done list: %+v", sec.Done)
	}
	if len(sec.Skipped) != 1 || sec.Skipped[0] != "未改移动端代码" {
		t.Fatalf("unexpected skipped list: %+v", sec.Skipped)
	}
	if sec.Next != "请确认是否合并。" {
		t.Fatalf("unexpected next: %q", sec.Next)
	}
}

func TestBossModeTaskDetailPanelAndMergeReworkShortcuts(t *testing.T) {
	node := protocol.NodeID{1}
	sess := protocol.SessionID{2}
	teamID := protocol.NewTeamID()
	groupKey := "team:" + teamID.String()
	ownerKey := "role:coder"

	var openedTab view.PanelTabSpec
	var sentReq view.SendMessageRequest
	var sentSession protocol.SessionID
	var filledDraft string

	deskSess := view.Session{
		ID:          sess,
		Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: service.SquadDeskAssociation, ID: teamID.String(), Directory: "team"},
	}
	deskSess.Roles.Team = &protocol.TeamReference{ID: teamID, Revision: 1}
	p := &workbench{
		services: view.Services{
			Node: node,
			OpenPanelTab: func(spec view.PanelTabSpec) bool {
				openedTab = spec
				return true
			},
			SendMessage: func(_ protocol.NodeID, s protocol.SessionID, req view.SendMessageRequest) bool {
				sentSession = s
				sentReq = req
				return true
			},
			FillSessionDraft: func(_ protocol.NodeID, _ protocol.SessionID, text string) bool {
				filledDraft = text
				return true
			},
		},
		data: catalog{
			recipients: []recipient{
				{recipientRow: recipientRow{Key: groupKey, ID: teamID.String(), Group: "team", Name: "Dev Team"}, draft: view.ConversationDraft{Team: teamID}},
				{recipientRow: recipientRow{Key: ownerKey, ID: "coder", Group: "role", Name: "Coder"}},
			},
			sessions: map[protocol.SessionID]view.Session{
				sess: deskSess,
			},
		},
		items: []service.Item{
			{ID: 42, Node: node, Title: "Fix login", Status: service.InReview, Owner: ownerKey, SourceGroup: groupKey, Session: sess, OwnerAsk: "Ready to merge?"},
		},
	}

	if !p.openTaskDetailPanel(node, 42) {
		t.Fatal("expected openTaskDetailPanel to succeed")
	}
	if openedTab.Kind != taskDetailPanelKind || !strings.Contains(openedTab.Title, "#42") {
		t.Fatalf("unexpected opened panel tab: %+v", openedTab)
	}

	ui.NewTester(func(c *ui.Context) {
		p.sendMergeShortcut(c, p.items[0])
		p.fillReworkShortcut(c, p.items[0], false)
	}, 400, 300)

	if sentSession != sess || !strings.Contains(sentReq.Text, "#42") || strings.Contains(sentReq.Text, "sailry-task://") || !strings.Contains(sentReq.Text, "@Coder") {
		t.Fatalf("unexpected merge shortcut send: session=%v req=%+v", sentSession, sentReq)
	}
	hasTaskRef := false
	for _, r := range sentReq.References {
		if r.Kind == "entity" && r.ID == "task:42" && r.Label == "#42" {
			hasTaskRef = true
		}
	}
	if !hasTaskRef {
		t.Fatalf("merge shortcut missing entity task reference: %+v", sentReq.References)
	}
	if !strings.Contains(filledDraft, "#42") || strings.Contains(filledDraft, "sailry-task://") || !strings.Contains(filledDraft, "@Coder") {
		t.Fatalf("unexpected rework shortcut draft: %q", filledDraft)
	}
}

func TestBossModeRecordsFilteringDefaultsAndContact(t *testing.T) {
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{3}
	now := time.Now().UnixMilli()
	p := &workbench{
		services:             view.Services{Node: node},
		recordsFilterContact: "team:dev",
		charters: []service.Charter{
			{Project: proj, Lead: "team:dev"},
		},
		items: []service.Item{
			{ID: 1, Node: node, Project: proj, Title: "Auth fix", SourceGroup: "team:dev", UpdatedAt: now},
			{ID: 2, Node: node, Project: proj, Title: "Other bot work", Owner: "role:other", UpdatedAt: now},
		},
		reports: []service.Report{
			{ID: 10, Project: proj, Kind: service.ReportKindUpdate, Summary: "Internal ping", At: now},
			{ID: 11, Project: proj, Kind: service.ReportKindBrief, Summary: "Weekly brief", Done: []string{"Shipped"}, At: now},
		},
	}

	st := &recordsViewState{} // showInternal defaults to false
	entries := p.collectRecordEntries(nil, st)
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries (task #1 + brief #11, hiding internal report #10 & other contact #2), got %d: %+v", len(entries), entries)
	}

	st.showInternal = true
	entriesWithInternal := p.collectRecordEntries(nil, st)
	if len(entriesWithInternal) != 3 {
		t.Fatalf("expected 3 entries with showInternal=true, got %d", len(entriesWithInternal))
	}
}

func TestBossModeShowRecordsOpensPageWhenHidden(t *testing.T) {
	var openedPage string
	p := &workbench{
		active:  true,
		visible: func() bool { return false },
		services: view.Services{
			OpenPage: func(id string) {
				openedPage = id
			},
		},
	}
	p.showRecords("team:dev")
	if p.view != viewRecords {
		t.Fatalf("expected view=viewRecords, got %v", p.view)
	}
	if p.recordsFilterContact != "team:dev" {
		t.Fatalf("expected recordsFilterContact=team:dev, got %q", p.recordsFilterContact)
	}
	if openedPage != string(PageID) {
		t.Fatalf("expected OpenPage(%q) when hidden, got %q", PageID, openedPage)
	}
}

func TestBossModeContactMembersResolvedByRecipientKey(t *testing.T) {
	teamKey := "team:dev"
	roleID := protocol.RoleID{7}
	roleKey := "role:" + roleID.String()
	p := &workbench{
		data: catalog{
			recipients: []recipient{
				{recipientRow: recipientRow{Key: teamKey, ID: "dev", Group: "team", Name: "Dev Team"}},
				{recipientRow: recipientRow{Key: roleKey, ID: roleID.String(), Group: "role", Name: "Coder"}},
			},
			teamDetails: map[string]teamMeta{
				teamKey: {Key: teamKey, Members: []protocol.RoleID{roleID}},
			},
			roleDetails: map[string]roleMeta{
				roleKey: {Key: roleKey, Description: "Writes code"},
			},
		},
	}
	rec, _ := p.data.recipient(teamKey)
	members := p.contactMembersFor(rec)
	if len(members) != 1 || members[0].Row.Key != roleKey {
		t.Fatalf("expected 1 member (%q) via teamDetails[%q], got %+v", roleKey, teamKey, members)
	}
}

func TestBossModeSidebarCountsProposalsAndApprovals(t *testing.T) {
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{5}
	groupKey := "team:dev"
	sess1 := protocol.SessionID{11}
	sess2 := protocol.SessionID{12}
	p := &workbench{
		services: view.Services{Node: node},
		charters: []service.Charter{
			{Project: proj, Lead: groupKey},
		},
		data: catalog{
			contacts: []contactRow{
				{recipientRow: recipientRow{Key: groupKey, ID: "dev", Group: "team", Name: "Dev Team"}, Node: node, Chatted: true},
			},
		},
		proposals: []deskProposal{
			{Project: proj, Title: "Run deploy", Session: sess1, Approval: "ap-1"},
		},
		inbox: []service.InboxItem{
			// Duplicate of live proposal sess1 — must not be double-counted.
			{ID: 1, Kind: service.InboxApproval, Project: proj, Session: sess1, State: service.InboxOpen, Recipient: groupKey, Title: "Run deploy"},
			// Distinct open approval on sess2 — must be counted.
			{ID: 2, Kind: service.InboxApproval, Project: proj, Session: sess2, State: service.InboxOpen, Recipient: groupKey, Title: "Delete branch"},
		},
	}
	contacts := p.sidebarContacts()
	if len(contacts) != 1 {
		t.Fatalf("expected 1 contact, got %d", len(contacts))
	}
	if contacts[0].WaitingCount != 2 || !contacts[0].Waiting {
		t.Fatalf("expected WaitingCount=2 (1 proposal + 1 distinct inbox approval), got %+v", contacts[0])
	}
}

func TestBossModeRecordsApprovalsAndInternalPreReviewRework(t *testing.T) {
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{7}
	now := time.Now().UnixMilli()
	p := &workbench{
		services: view.Services{Node: node},
		charters: []service.Charter{{Project: proj, Lead: "team:dev"}},
		items: []service.Item{
			{
				ID:             10,
				Node:           node,
				Project:        proj,
				Title:          "Fix auth",
				SourceGroup:    "team:dev",
				UpdatedAt:      now,
				PreReviewRound: 1,
				PreReviewNote:  "Checked edge cases",
				ReviewNote:     "Need nil guard",
			},
		},
		proposals: []deskProposal{
			{Project: proj, Title: "Approve migration", Session: protocol.SessionID{9}, Approval: "ap-9", CreatedAt: now},
		},
		inbox: []service.InboxItem{
			{ID: 50, Kind: service.InboxApproval, Project: proj, Recipient: "team:dev", Title: "Approve release", State: service.InboxResolved, CreatedAt: now - 1000, ResolvedAt: now},
		},
	}

	// Default (showInternal=false): 1 task + 2 approvals = 3 entries.
	st := &recordsViewState{}
	entries := p.collectRecordEntries(nil, st)
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries (1 task + 2 approvals) with showInternal=false, got %d: %+v", len(entries), entries)
	}

	// showInternal=true: adds 2 internal entries (prereview + rework) => 5 total.
	st.showInternal = true
	allEntries := p.collectRecordEntries(nil, st)
	if len(allEntries) != 5 {
		t.Fatalf("expected 5 entries (1 task + 2 internal + 2 approvals) with showInternal=true, got %d", len(allEntries))
	}
}

func TestBossModeWaitingCountsBlockedApprovalsAndUnrepliedFeedback(t *testing.T) {
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{8}
	groupKey := "team:dev"
	sess1 := protocol.SessionID{21}
	p := &workbench{
		services: view.Services{Node: node},
		// The lead posted a summary the owner has not answered.
		charters: []service.Charter{{Project: proj, Lead: groupKey, FeedbackSummaryAt: 1}},
		data: catalog{
			contacts: []contactRow{
				{recipientRow: recipientRow{Key: groupKey, ID: "dev", Group: "team", Name: "Dev Team"}, Node: node, Chatted: true},
			},
		},
		items: []service.Item{
			{ID: 1, Node: node, Project: proj, Title: "Blocked task", Status: service.InProgress, SourceGroup: groupKey},
		},
		proposals: []deskProposal{
			{Project: proj, Title: "Approve deploy", Session: sess1, Approval: "ap-1"},
		},
		inbox: []service.InboxItem{
			// Blocked task inbox -> counts (+1)
			{ID: 10, Kind: service.InboxBlocked, Project: proj, Item: 1, State: service.InboxOpen, Recipient: groupKey, Title: "Blocked"},
			// Duplicate approval on sess1 -> skipped
			{ID: 11, Kind: service.InboxApproval, Project: proj, Session: sess1, State: service.InboxOpen, Recipient: groupKey, Title: "Approve deploy"},
			// Informational brief & internal review -> skipped
			{ID: 12, Kind: service.InboxBrief, Project: proj, State: service.InboxOpen, Recipient: groupKey, Title: "Daily brief"},
			{ID: 13, Kind: service.InboxReview, Project: proj, State: service.InboxOpen, Recipient: groupKey, Title: "Internal review"},
		},
		triage: []service.TriageItem{
			// Two open triage items on the same project -> counts as 1 unreplied feedback summary
			{ID: 100, Project: proj, Status: service.TriageOpen, Title: "Sentry crash 1"},
			{ID: 101, Project: proj, Status: service.TriageOpen, Title: "Sentry crash 2"},
		},
	}
	contacts := p.sidebarContacts()
	if len(contacts) != 1 {
		t.Fatalf("expected 1 contact, got %d", len(contacts))
	}
	// 1 Blocked + 1 Proposal + 1 Unreplied Feedback Summary = 3
	if contacts[0].WaitingCount != 3 || !contacts[0].Waiting {
		t.Fatalf("expected WaitingCount=3 (blocked + approval + feedback summary), got %+v", contacts[0])
	}
	waiting, _, _, _ := p.contactCardTasks(groupKey, true)
	if len(waiting) != 1 || waiting[0].ID != 1 {
		t.Fatalf("expected blocked item #1 in Contact Card waiting list, got %+v", waiting)
	}
	if got := p.contactWaitingCount(groupKey, waiting); got != 3 {
		t.Fatalf("expected contactWaitingCount=3 matching sidebar, got %d", got)
	}
	// Once the owner replied, open feedback alone no longer waits on them.
	p.charters[0].FeedbackSummaryAt = 0
	if got := p.sidebarContacts()[0].WaitingCount; got != 2 {
		t.Fatalf("answered summary still counted: WaitingCount=%d, want 2", got)
	}
	if got := p.contactWaitingCount(groupKey, waiting); got != 2 {
		t.Fatalf("answered summary still counted in the card: %d, want 2", got)
	}
	// A summary whose feedback was all handled does not wait either.
	p.charters[0].FeedbackSummaryAt = 1
	p.triage = nil
	if got := p.sidebarContacts()[0].WaitingCount; got != 2 {
		t.Fatalf("summary without open feedback counted: WaitingCount=%d, want 2", got)
	}
}

func TestBossModeMergeNeverTargetsExecutionSession(t *testing.T) {
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{4}
	execSess := protocol.SessionID{99}
	projSess := protocol.SessionID{98}
	groupKey := "team:dev"

	var sent bool
	p := &workbench{
		services: view.Services{
			Node: node,
			SendMessage: func(_ protocol.NodeID, _ protocol.SessionID, _ view.SendMessageRequest) bool {
				sent = true
				return true
			},
		},
		data: catalog{
			sessions: map[protocol.SessionID]view.Session{
				execSess: {ID: execSess, Project: &proj},
				projSess: {ID: projSess, Project: &proj},
			},
		},
	}
	for _, tc := range []struct {
		name string
		item service.Item
	}{
		{"item.Session == item.Assignment", service.Item{ID: 1, Node: node, SourceGroup: groupKey, Session: execSess, Assignment: execSess}},
		{"item.Session is project session", service.Item{ID: 2, Node: node, SourceGroup: groupKey, Session: projSess}},
		{"item.Session unknown", service.Item{ID: 3, Node: node, SourceGroup: groupKey, Session: protocol.SessionID{77}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sent = false
			_, sid, _, _ := p.contactSessionForItem(tc.item)
			if sid != (protocol.SessionID{}) {
				t.Fatalf("expected zero sessionID, got %v", sid)
			}
			ui.NewTester(func(c *ui.Context) {
				p.sendMergeShortcut(c, tc.item)
			}, 300, 200)
			if sent {
				t.Fatal("sendMergeShortcut must never send into an execution or non-desk session")
			}
		})
	}
}

func TestBossModeRecordsMergeAndReworkMountConversationOnDemand(t *testing.T) {
	node := protocol.NodeID{1}
	teamID := protocol.NewTeamID()
	roleID := protocol.NewRoleID()
	groupKey := "team:" + teamID.String()
	ownerKey := "role:" + roleID.String()
	activeDeskSess := protocol.SessionID{44}

	var mountedScopes []service.Scope
	var sentViaMount view.SendMessageRequest
	var filledViaMount string
	var openedPages []string

	makeWorkbench := func(visible bool, selectedSess protocol.SessionID) *workbench {
		sessions := map[protocol.SessionID]view.Session{}
		if selectedSess != (protocol.SessionID{}) {
			s := view.Session{
				ID:          selectedSess,
				Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: service.SquadDeskAssociation, ID: teamID.String(), Directory: "team"},
			}
			s.Roles.Team = &protocol.TeamReference{ID: teamID, Revision: 1}
			sessions[selectedSess] = s
		}
		return &workbench{
			active:        true,
			visible:       func() bool { return visible },
			view:          viewRecords,
			selected:      sailry,
			conversations: make(map[service.Scope]view.Conversation),
			services: view.Services{
				Node: node,
				OpenPage: func(id string) {
					openedPages = append(openedPages, id)
				},
				MountConversation: func(spec view.ConversationSpec) view.Conversation {
					mountedScopes = append(mountedScopes, service.Scope{Node: node, Target: "team:" + spec.Draft.Team.String()})
					sel := func() protocol.SessionID { return selectedSess }
					return view.Conversation{
						Render:          func(*ui.Context) {},
						Close:           func() {},
						FocusSession:    func(id protocol.SessionID) bool { return id != (protocol.SessionID{}) && id == selectedSess },
						SelectedSession: sel,
						SendMessage: func(req view.SendMessageRequest) bool {
							if !spec.CanSend() || sel() == (protocol.SessionID{}) {
								return false
							}
							sentViaMount = req
							return true
						},
						FillPrompt: func(text string) bool {
							filledViaMount = text
							return true
						},
					}
				},
			},
			data: catalog{
				connected: true,
				recipients: []recipient{
					{recipientRow: recipientRow{Key: sailry, Name: "Sailry"}},
					{recipientRow: recipientRow{Key: groupKey, ID: teamID.String(), Group: "team", Name: "Dev Team"}, draft: view.ConversationDraft{Team: teamID}},
					{recipientRow: recipientRow{Key: ownerKey, ID: roleID.String(), Group: "role", Name: "Coder"}, draft: view.ConversationDraft{Role: roleID}},
				},
				teamDetails: map[string]teamMeta{
					groupKey: {Key: groupKey, Members: []protocol.RoleID{roleID}, Lead: &roleID, Model: "claude-sonnet"},
				},
				sessions: sessions,
				associated: map[service.Scope]protocol.SessionID{
					{Node: node, Target: groupKey}: selectedSess,
				},
			},
			items: []service.Item{
				{ID: 77, Revision: 8, Node: node, Title: "Ship billing", Status: service.InReview, Owner: ownerKey, SourceGroup: groupKey, OwnerAsk: "Confirm merge?"},
			},
		}
	}

	// 1a. Sessionless contact (SelectedSession() == 0) while hidden: opens PageID, switches to contact chat, and stages merge draft via FillPrompt.
	wbSessionless := makeWorkbench(false, protocol.SessionID{})
	ui.NewTester(func(c *ui.Context) {
		wbSessionless.sendMergeShortcut(c, wbSessionless.items[0])
	}, 400, 200)
	if len(openedPages) != 1 || openedPages[0] != string(PageID) {
		t.Fatalf("expected Merge on sessionless hidden workbench to open %s, got %v", PageID, openedPages)
	}
	if wbSessionless.view != viewRecipient || wbSessionless.selected != groupKey {
		t.Fatalf("expected Merge fallback to switch to %s chat, got view=%v selected=%q", groupKey, wbSessionless.view, wbSessionless.selected)
	}
	if !strings.Contains(filledViaMount, "#77 (r8)") || strings.Contains(filledViaMount, "sailry-task://") || !strings.Contains(filledViaMount, "@Coder") {
		t.Fatalf("expected sessionless Merge fallback to stage merge message via FillPrompt, got %q", filledViaMount)
	}

	// 1b. Merge from Records with an active desk session mounts on demand and sends via SendMessage.
	filledViaMount = ""
	wbMerge := makeWorkbench(true, activeDeskSess)
	ui.NewTester(func(c *ui.Context) {
		wbMerge.sendMergeShortcut(c, wbMerge.items[0])
	}, 400, 200)
	if !strings.Contains(sentViaMount.Text, "#77 (r8)") || strings.Contains(sentViaMount.Text, "sailry-task://") || !strings.Contains(sentViaMount.Text, "@Coder") {
		t.Fatalf("expected Merge from Records to mount conversation and send, got %+v", sentViaMount)
	}
	if _, mounted := wbMerge.conversations[wbMerge.scopeFor(groupKey)]; !mounted {
		t.Fatal("expected group scope conversation to be mounted on demand")
	}

	// 2. Rework from right-panel tab (fromRecords=false) while viewing another contact or hidden ALWAYS switches to contact chat and fills draft.
	filledViaMount = ""
	openedPages = nil
	wbRework := makeWorkbench(false, protocol.SessionID{})
	wbRework.view = viewRecipient
	wbRework.selected = sailry
	ui.NewTester(func(c *ui.Context) {
		wbRework.fillReworkShortcut(c, wbRework.items[0], false)
	}, 400, 200)
	if len(openedPages) != 1 || openedPages[0] != string(PageID) {
		t.Fatalf("expected Rework while hidden to open %s, got %v", PageID, openedPages)
	}
	if wbRework.view != viewRecipient || wbRework.selected != groupKey {
		t.Fatalf("expected Rework from right-panel tab to switch to %s chat, got view=%v selected=%q", groupKey, wbRework.view, wbRework.selected)
	}
	if !strings.Contains(filledViaMount, "#77") || strings.Contains(filledViaMount, "sailry-task://") || !strings.Contains(filledViaMount, "@Coder") {
		t.Fatalf("expected Rework to mount conversation and fill prompt, got %q", filledViaMount)
	}
}

func TestBossModeDeepLinksAndInboxTriageRouting(t *testing.T) {
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{9}
	teamID := protocol.NewTeamID()
	groupKey := "team:" + teamID.String()
	deskSess := protocol.SessionID{31}
	execSess := protocol.SessionID{32}

	var openedPanels []uint64
	var openedRecordsTabs []string
	rawSessionOpened := false

	sessDesk := view.Session{
		ID:          deskSess,
		Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: service.SquadDeskAssociation, ID: teamID.String(), Directory: "team"},
	}
	sessDesk.Roles.Team = &protocol.TeamReference{ID: teamID, Revision: 1}

	p := &workbench{
		active:   true,
		loaded:   true,
		visible:  func() bool { return true },
		view:     viewRecords,
		selected: sailry,
		services: view.Services{
			Node: node,
			OpenSession: func(_ protocol.NodeID, _ protocol.SessionID) {
				rawSessionOpened = true
			},
			OpenPanelTab: func(spec view.PanelTabSpec) bool {
				if spec.Kind == taskDetailPanelKind {
					openedPanels = append(openedPanels, 1)
				} else if spec.Kind == recordPanelKind {
					openedRecordsTabs = append(openedRecordsTabs, spec.Key)
				}
				return true
			},
			MountConversation: func(spec view.ConversationSpec) view.Conversation {
				return view.Conversation{
					Render:          func(*ui.Context) {},
					Close:           func() {},
					FocusSession:    func(id protocol.SessionID) bool { return id == deskSess },
					SelectedSession: func() protocol.SessionID { return deskSess },
				}
			},
		},
		data: catalog{
			connected: true,
			recipients: []recipient{
				{recipientRow: recipientRow{Key: sailry, Name: "Sailry"}},
				{recipientRow: recipientRow{Key: groupKey, ID: teamID.String(), Group: "team", Name: "Dev Team"}, draft: view.ConversationDraft{Team: teamID}},
			},
			sessions: map[protocol.SessionID]view.Session{
				deskSess: sessDesk,
				execSess: {ID: execSess, Project: &proj},
			},
		},
		charters: []service.Charter{{Project: proj, Lead: groupKey}},
		items: []service.Item{
			{ID: 55, Node: node, Project: proj, Title: "Fix sync", SourceGroup: groupKey, Session: deskSess, Assignment: execSess},
		},
		triage: []service.TriageItem{
			{ID: 201, Project: proj, Status: service.TriageOpen, Title: "Open crash"},
			{ID: 202, Project: proj, Status: service.TriagePromoted, CardID: 55, Title: "Promoted crash"},
			{ID: 203, Project: proj, Status: service.TriageDismissed, Title: "Dismissed crash"},
		},
		inbox: []service.InboxItem{
			{ID: 301, Kind: service.InboxBlocked, Project: proj, Item: 55, Session: deskSess, Recipient: groupKey, State: service.InboxOpen, Title: "Blocked"},
			{ID: 302, Kind: service.InboxApproval, Project: proj, Recipient: groupKey, State: service.InboxResolved, Title: "Approved deploy"},
		},
	}

	// InboxID backfill + Item checked before Project, focusing desk session without leaving Assistant.
	p.applyDeepLink(assistantDeepLink{node: node, payload: service.NoticePayload{InboxID: 301, Project: proj.String()}})
	if rawSessionOpened || p.view != viewRecipient || p.selected != groupKey || len(openedPanels) != 1 {
		t.Fatalf("InboxID deep link failed: rawOpened=%v view=%v selected=%q panels=%d", rawSessionOpened, p.view, p.selected, len(openedPanels))
	}

	// Only ProjectID set selects charter.Lead instead of sailry.
	p.view, p.selected = viewRecords, sailry
	p.applyDeepLink(assistantDeepLink{node: node, payload: service.NoticePayload{Project: proj.String()}})
	if p.view != viewRecipient || p.selected != groupKey {
		t.Fatalf("project-only deep link selected %q (view=%v), want %q", p.selected, p.view, groupKey)
	}

	// Feedback and approvals open their own records. Promoted feedback opens its task.
	p.routeTriageOrInboxID(201, protocol.ProjectID{})
	if p.view != viewRecords || !slices.Equal(openedRecordsTabs, []string{"feedback/" + proj.String() + "/201"}) {
		t.Fatalf("open feedback did not show its record: view=%v tabs=%v", p.view, openedRecordsTabs)
	}
	p.routeTriageOrInboxID(202, protocol.ProjectID{})
	if len(openedPanels) != 2 {
		t.Fatalf("promoted triage did not open task detail panel: panels=%d", len(openedPanels))
	}
	p.view = viewRecipient
	p.routeTriageOrInboxID(203, protocol.ProjectID{})
	if p.view != viewRecords || !slices.Equal(openedRecordsTabs, []string{"feedback/" + proj.String() + "/201", "feedback/" + proj.String() + "/203"}) {
		t.Fatalf("dismissed feedback did not show its record: view=%v tabs=%v", p.view, openedRecordsTabs)
	}
	p.routeTriageOrInboxID(302, protocol.ProjectID{})
	if p.view != viewRecords || !slices.Contains(openedRecordsTabs, "approval/inbox/302") {
		t.Fatalf("resolved approval inbox link did not open approval record: view=%v tabs=%v", p.view, openedRecordsTabs)
	}

	// Notification deep link (applyDeepLink) for a resolved InboxApproval with Session/Recipient/Project must open Approval Record, NOT old execution session or chat.
	rawSessionOpened = false
	openedRecordsTabs = nil
	p.inbox[1].Session = execSess
	p.view, p.selected = viewRecipient, sailry
	p.applyDeepLink(assistantDeepLink{node: node, payload: service.NoticePayload{InboxID: 302, Session: execSess.String(), Project: proj.String()}})
	if rawSessionOpened || p.view != viewRecords || !slices.Contains(openedRecordsTabs, "approval/inbox/302") {
		t.Fatalf("resolved InboxApproval notification opened session/chat instead of approval record: rawOpened=%v view=%v tabs=%v", rawSessionOpened, p.view, openedRecordsTabs)
	}
}

func TestBossModeAsyncNodeAwareTaskHistoryAndExecutorGuards(t *testing.T) {
	node := protocol.NodeID{1}
	peer := protocol.NodeID{0xaa, 0xbb, 0xcc, 0xdd, 0x11, 0x22}
	proj := protocol.ProjectID{4}

	var boardHistoryCalls int
	p := &workbench{
		ctx:    context.Background(),
		active: true,
		data:   catalog{connected: true},
		items: []service.Item{
			{ID: 9, Revision: 2, Node: node, Project: proj, Title: "Migrate DB"},
		},
	}
	p.services = view.Services{
		Node:      node,
		Connected: func() bool { return true },
		Async:     func(fn func()) bool { fn(); return true },
		Post:      func(fn func(*ui.Context)) bool { fn(nil); return true },
		Prepare:   func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(node, cmd) },
		Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
			call, ok := req.Command.Data.(*protocol.NativeModuleCall)
			if ok && call.Action == "board_history" {
				boardHistoryCalls++
				raw, _ := json.Marshal(map[string]any{
					"records": []service.TaskRecord{
						{Kind: service.RecordCreated, Revision: 1, At: 100},
						{Kind: service.RecordDelivered, Revision: 2, At: 200},
					},
				})
				return protocol.Output{Data: &protocol.NativeModuleResult{Output: raw}}, nil
			}
			return protocol.Output{}, nil
		},
		NodeAvailability: func(protocol.NodeID) view.NodeAvailability {
			return view.NodeAvailability{Online: false}
		},
	}

	recs := p.taskHistoryFor(node, 9)
	if boardHistoryCalls != 1 || len(recs) != 2 || recs[0].Revision != 2 {
		t.Fatalf("expected 1 board_history RPC returning 2 sorted records, got calls=%d recs=%+v", boardHistoryCalls, recs)
	}
	// Cached for same revision.
	_ = p.taskHistoryFor(node, 9)
	if boardHistoryCalls != 1 {
		t.Fatalf("expected cached task history on unchanged revision, got %d calls", boardHistoryCalls)
	}

	// canViewProcess and dispatchUnavailable guard nil *ui.Context inside Post and fall back to short node ID.
	if p.canViewProcess(nil, peer, "") {
		t.Fatal("expected offline peer canViewProcess=false")
	}
	var fault error
	if !p.dispatchUnavailable(peer, "", func(err error) { fault = err }) || fault == nil || !strings.Contains(fault.Error(), peer.String()[:8]) {
		t.Fatalf("expected dispatchUnavailable fallback short node ID %q, got %v", peer.String()[:8], fault)
	}
}

func TestBossModeRound2PanelLifecycleLiveRecordsWaitingAndDeletedBots(t *testing.T) {
	cat := i18n.New(Locales)
	node := protocol.NodeID{1}
	peer := protocol.NodeID{2}

	// 1. WeChat QR confirmation syncs owner_external_id (and allowOwnerCommands on new source only).
	var dlgNew, dlgEdit channelDialogState
	dlgNew.qrToken, dlgNew.qrStatus = "tok-1", "wait"
	dlgEdit.qrToken, dlgEdit.qrStatus = "tok-2", "wait"
	dlgEdit.form.expectedRevision = 3
	dlgEdit.form.allowOwnerCommands = false
	qrActions := screenActions{
		PollChannelQR: func(_ string, _ string, done func(string, map[string]string, error)) context.CancelFunc {
			done("confirmed", map[string]string{"bot_token": "secret-tok", "owner_external_id": "wxid_owner"}, nil)
			return nil
		},
	}
	ttQR := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Column(c.Key("new")).Children(func() {
			renderChannelQRLogin(c, qrActions, &dlgNew, &dlgNew.form, "weixin", false)
		})
		ui.Column(c.Key("edit")).Children(func() {
			renderChannelQRLogin(c, qrActions, &dlgEdit, &dlgEdit.form, "weixin", false)
		})
	}, 400, 200)
	ttQR.Frame()
	if dlgNew.form.ownerExternalID != "wxid_owner" || !dlgNew.form.allowOwnerCommands || dlgNew.form.pluginConfig["bot_token"] != "secret-tok" {
		t.Fatalf("new QR confirmation did not sync ownerExternalID/allowOwnerCommands: %+v", dlgNew.form)
	}
	if dlgEdit.form.ownerExternalID != "wxid_owner" || dlgEdit.form.allowOwnerCommands {
		t.Fatalf("re-pair QR confirmation must update ownerExternalID without forcing allowOwnerCommands: %+v", dlgEdit.form)
	}

	// 2. contactSessionForItem ignores deleted-contact/archived/project sessions in item.Session and SelectedSession().
	deletedTeam := protocol.NewTeamID()
	liveTeam := protocol.NewTeamID()
	liveGroupKey := "team:" + liveTeam.String()
	deletedSess := protocol.SessionID{61}
	projHistorySess := protocol.SessionID{62}
	archivedDeskSess := protocol.SessionID{63}
	proj := protocol.ProjectID{7}

	sDeleted := view.Session{
		ID:          deletedSess,
		Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: service.SquadDeskAssociation, ID: deletedTeam.String(), Directory: "team"},
	}
	sDeleted.Roles.Team = &protocol.TeamReference{ID: deletedTeam, Revision: 1}
	sProj := view.Session{ID: projHistorySess, Project: &proj}
	sArchived := view.Session{
		ID:          archivedDeskSess,
		Archived:    true,
		Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: service.SquadDeskAssociation, ID: liveTeam.String(), Directory: "team"},
	}
	sArchived.Roles.Team = &protocol.TeamReference{ID: liveTeam, Revision: 1}

	wb := &workbench{
		active:        true,
		loaded:        true,
		conversations: make(map[service.Scope]view.Conversation),
		services:      view.Services{Node: node},
		data: catalog{
			connected: true,
			recipients: []recipient{
				{recipientRow: recipientRow{Key: sailry, Name: "Sailry"}},
				{recipientRow: recipientRow{Key: liveGroupKey, ID: liveTeam.String(), Group: "team", Name: "Live Team"}, draft: view.ConversationDraft{Team: liveTeam}},
			},
			sessions: map[protocol.SessionID]view.Session{
				deletedSess:      sDeleted,
				projHistorySess:  sProj,
				archivedDeskSess: sArchived,
			},
		},
	}
	wb.conversations[wb.scopeFor(liveGroupKey)] = view.Conversation{
		Close:           func() {},
		SelectedSession: func() protocol.SessionID { return projHistorySess },
	}
	_, picked, _, _ := wb.contactSessionForItem(service.Item{ID: 1, Node: node, SourceGroup: liveGroupKey, Session: deletedSess})
	if picked != (protocol.SessionID{}) {
		t.Fatalf("expected deleted-contact item.Session and project SelectedSession() to be rejected, got %v", picked)
	}
	wb.conversations[wb.scopeFor(liveGroupKey)] = view.Conversation{
		Close:           func() {},
		SelectedSession: func() protocol.SessionID { return archivedDeskSess },
	}
	_, picked, _, _ = wb.contactSessionForItem(service.Item{ID: 2, Node: node, SourceGroup: liveGroupKey, Session: archivedDeskSess})
	if picked != (protocol.SessionID{}) {
		t.Fatalf("expected archived desk session to be rejected, got %v", picked)
	}

	// 3. Panel tab lifecycle (UpdatePanelTab + hide/close/switchHost) & openRecordPanel live refresh.
	openSpecs := map[string]view.PanelTabSpec{}
	var updatedSpecs []view.PanelTabSpec
	var closedTabs []string
	wb.services.OpenPanelTab = func(spec view.PanelTabSpec) bool {
		openSpecs[spec.Kind+":"+spec.Key] = spec
		return true
	}
	wb.services.UpdatePanelTab = func(spec view.PanelTabSpec) bool {
		openSpecs[spec.Kind+":"+spec.Key] = spec
		updatedSpecs = append(updatedSpecs, spec)
		return true
	}
	wb.services.ClosePanelTab = func(kind, key string) bool {
		closedTabs = append(closedTabs, kind+":"+key)
		if sp, ok := openSpecs[kind+":"+key]; ok && sp.OnClose != nil {
			sp.OnClose()
		}
		delete(openSpecs, kind+":"+key)
		return true
	}
	wb.items = []service.Item{{ID: 88, Node: node, Project: proj, Title: "Build API", Status: service.InProgress, SourceGroup: liveGroupKey}}
	wb.triage = []service.TriageItem{{ID: 11, Project: proj, Status: service.TriageOpen, Title: "Sentry NPE", Summary: "Nil deref"}}
	propSess := protocol.SessionID{70}
	wb.proposals = []deskProposal{{Project: proj, Session: propSess, Approval: "ap-70", Title: "Run prod migration", CreatedAt: 1000}}

	if !wb.openTaskDetailPanel(node, 88) {
		t.Fatal("openTaskDetailPanel failed")
	}
	taskTabKey := taskDetailPanelKind + ":" + node.String() + "/88"
	if !openSpecs[taskTabKey].Busy {
		t.Fatal("expected InProgress task tab to start Busy=true")
	}
	// Finish task while hidden (e.g. viewing execution session on ConversationPage) -> UpdatePanelTab clears Busy and updates Title!
	wb.visible = func() bool { return false }
	wb.items[0].Status = service.Done
	wb.items[0].Title = "Build API v2"
	wb.projectScreen()
	if len(updatedSpecs) != 1 || updatedSpecs[0].Busy || !strings.Contains(updatedSpecs[0].Title, "Build API v2") {
		t.Fatalf("expected UpdatePanelTab to clear Busy and update Title while hidden, got %+v", updatedSpecs)
	}

	// Open the live Proposal record tab and verify live refresh on status change.
	entries := wb.collectRecordEntries(nil, &recordsViewState{})
	for _, e := range entries {
		if e.Kind == recordKindApproval {
			wb.openRecordPanel(e, screenActions{})
		}
	}
	wb.proposals = nil // Live proposal resolved without open inbox item!
	propSpec := openSpecs[recordPanelKind+":approval/proposal/ap-70"]
	ttRec := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Column(c.Key("ap")).Children(func() { propSpec.Render(c) })
	}, 500, 600)
	ttRec.SetLocale("en")
	ttRec.Frame()
	if !ttRec.HasText(cat.In("en", "assistant_records_approval_resolved")) {
		t.Fatalf("open live proposal tab did not live-refresh to resolved after clearing from proposals: %v", ttRec.Texts())
	}

	// hide() closes assistant-record tabs, guards nil cancelReads, and keeps p.items alive while openTaskTabs > 0!
	wb.cancelReads = nil
	wb.hide()
	if !slices.Contains(closedTabs, recordPanelKind+":approval/proposal/ap-70") || slices.Contains(closedTabs, taskTabKey) {
		t.Fatalf("hide() should close record tabs but keep task tab open, closed=%v", closedTabs)
	}
	if _, stillFound := wb.findItem(node, 88); !stillFound {
		t.Fatal("hide() wiped p.items while #88 task detail tab was still open")
	}
	// switchHost() closes open task tabs too!
	wb.hosts.base = wb.services
	wb.switchHost(peer, nil)
	if !slices.Contains(closedTabs, taskTabKey) || len(wb.items) != 0 {
		t.Fatalf("switchHost() did not close task tab and clear items: closed=%v items=%d", closedTabs, len(wb.items))
	}

	// 4. Waiting counts alignment (Proposal Recipient, NormalizeContactKey "self" fallthrough, sailry LeadBot mapping, contactCardTasks Decision/Approval).
	roleID := protocol.NewRoleID()
	botKey := "role:" + roleID.String()
	botSess := view.Session{
		ID:          propSess,
		Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: service.BotDeskAssociation, ID: roleID.String(), Directory: "role"},
	}
	botSess.Roles.Profiles = []protocol.RoleProfile{{ID: roleID, Name: "Reviewer"}}
	wbWait := &workbench{
		services: view.Services{Node: node},
		charters: []service.Charter{{Project: proj, Lead: service.LeadBot}},
		data: catalog{
			sessions: map[protocol.SessionID]view.Session{propSess: botSess},
		},
		proposals: []deskProposal{{Project: proj, Session: propSess, Approval: "ap-bot"}},
		items: []service.Item{
			{ID: 1, Node: node, Project: proj, Status: service.InReview, Owner: service.OwnerModel, OwnerAsk: "Check Sailry lead"},
			{ID: 2, Node: node, Project: proj, Status: service.InProgress, Owner: botKey},
			{ID: 3, Node: node, Project: proj, Status: service.InProgress, Owner: botKey},
		},
		inbox: []service.InboxItem{
			{ID: 21, Kind: service.InboxDecision, Item: 2, State: service.InboxOpen, Recipient: botKey},
			{ID: 22, Kind: service.InboxApproval, Item: 3, State: service.InboxOpen, Recipient: botKey},
		},
	}
	counts := wbWait.contactWaitingCounts()
	if counts[sailry] != 1 {
		t.Fatalf("expected sailry waiting count=1 (Owner=self falling through to LeadBot charter), got counts=%+v", counts)
	}
	if counts[botKey] != 3 {
		t.Fatalf("expected bot waiting count=3 (1 session-attributed proposal + 1 decision + 1 approval), got counts=%+v", counts)
	}
	waitingCards, _, _, _ := wbWait.contactCardTasks(botKey, false)
	if len(waitingCards) != 2 {
		t.Fatalf("expected contactCardTasks to include InboxDecision and InboxApproval items, got %+v", waitingCards)
	}

	// 5. Deleted role:<uuid> display name resolution (cardSessions -> historyBots -> localized assistant_deleted_bot).
	delSessionRole := protocol.NewRoleID()
	delHistRole := protocol.NewRoleID()
	delUnknownRole := protocol.NewRoleID()
	histSess := view.Session{ID: protocol.SessionID{91}}
	histSess.Roles.Profiles = []protocol.RoleProfile{{ID: delSessionRole, Name: "Archived Architect"}}
	wbNames := &workbench{
		services: view.Services{Node: node},
		data: catalog{
			cardSessions: map[protocol.SessionID]*view.Session{histSess.ID: &histSess},
		},
	}
	wbNames.setHistoryBots(map[string]service.HistoricalBotIdentity{
		"legacy-bot-1": {Name: "Legacy QA", Role: delHistRole},
	})
	var gotSessName, gotHistName, gotFallbackName string
	ttNames := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		gotSessName = wbNames.recordContactDisplayName(c, "role:"+delSessionRole.String())
		gotHistName = wbNames.recordContactDisplayName(c, "role:"+delHistRole.String())
		gotFallbackName = wbNames.recordContactDisplayName(c, "role:"+delUnknownRole.String())
	}, 200, 100)
	ttNames.SetLocale("en")
	ttNames.Frame()
	if gotSessName != "Archived Architect" || gotHistName != "Legacy QA" || gotFallbackName != cat.In("en", "assistant_deleted_bot") {
		t.Fatalf("deleted bot names = (%q, %q, %q)", gotSessName, gotHistName, gotFallbackName)
	}

	// 6. taskHistory keyed by (node, id), retries after failure, and re-fetches when UpdatedAt advances in flight.
	var postQueue []func(*ui.Context)
	failNext := true
	var rpcCalls int
	wbHist := &workbench{
		ctx:    context.Background(),
		active: true,
		data:   catalog{connected: true},
		items: []service.Item{
			{ID: 5, Revision: 1, UpdatedAt: 100, Node: node, Title: "Local #5"},
			{ID: 5, Revision: 1, UpdatedAt: 100, Node: peer, Title: "Peer #5"},
		},
	}
	wbHist.services = view.Services{
		Node:      node,
		Connected: func() bool { return true },
		Async:     func(fn func()) bool { fn(); return true },
		Post:      func(fn func(*ui.Context)) bool { postQueue = append(postQueue, fn); return true },
		Prepare:   func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(node, cmd) },
		Execute: func(_ context.Context, _ protocol.Request) (protocol.Output, error) {
			rpcCalls++
			if failNext {
				return protocol.Output{}, errors.New("temporary rpc error")
			}
			raw, _ := json.Marshal(map[string]any{
				"records": []service.TaskRecord{{Kind: service.RecordCreated, Revision: 1, At: 100}},
			})
			return protocol.Output{Data: &protocol.NativeModuleResult{Output: raw}}, nil
		},
	}
	wbHist.hosts.base = wbHist.services
	wbHist.hosts.base.PrepareOn = func(n protocol.NodeID, cmd protocol.Command) (protocol.Request, error) {
		return protocol.NewRequest(n, cmd), nil
	}
	wbHist.hosts.base.ExecuteOn = func(ctx context.Context, _ protocol.NodeID, req protocol.Request) (protocol.Output, error) {
		return wbHist.services.Execute(ctx, req)
	}

	_ = wbHist.taskHistoryFor(node, 5)
	_ = wbHist.taskHistoryFor(peer, 5)
	if rpcCalls != 2 {
		t.Fatalf("expected separate board_history fetches per (node, id), got %d", rpcCalls)
	}
	for len(postQueue) > 0 {
		fn := postQueue[0]
		postQueue = postQueue[1:]
		fn(nil)
	}
	// Failed entry does not infinite-loop before reload, then retries after retryFailedTaskHistories().
	_ = wbHist.taskHistoryFor(node, 5)
	if rpcCalls != 2 {
		t.Fatalf("failed entry retried before reload: rpcCalls=%d", rpcCalls)
	}
	failNext = false
	wbHist.retryFailedTaskHistories()
	_ = wbHist.taskHistoryFor(node, 5)
	// Advance UpdatedAt while RPC is in flight -> Post callback must re-trigger ensureTaskHistory(latest)!
	wbHist.items[0].UpdatedAt = 250
	for len(postQueue) > 0 {
		fn := postQueue[0]
		postQueue = postQueue[1:]
		fn(nil)
	}
	if rpcCalls != 4 || len(wbHist.taskHistoryFor(node, 5)) != 1 {
		t.Fatalf("expected retry + in-flight UpdatedAt re-fetch (rpcCalls=4), got rpcCalls=%d", rpcCalls)
	}

	// 7. deleteInboxRecords unmarshals {"deleted": N} in a single profile-scoped RPC (supporting routed approvals).
	var deleteProject protocol.ProjectID
	var deletedIDs []uint64
	var gotToasts []taskToast
	wbDel := &workbench{
		ctx:        context.Background(),
		active:     true,
		data:       catalog{connected: true},
		projection: screen{CanWrite: true},
		recordTabs: map[string]bool{"approval/inbox/77": true},
	}
	var closedApprovalTab string
	wbDel.services = view.Services{
		Node:      node,
		Connected: func() bool { return true },
		Async:     func(fn func()) bool { fn(); return true },
		Post:      func(fn func(*ui.Context)) bool { fn(nil); return true },
		ClosePanelTab: func(kind, key string) bool {
			closedApprovalTab = kind + ":" + key
			return true
		},
		Prepare: func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(node, cmd) },
		Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
			call := req.Command.Data.(*protocol.NativeModuleCall)
			if call.Action == "inbox_delete" {
				deleteProject = call.ProjectID
				var body struct {
					IDs []uint64 `json:"ids"`
				}
				_ = json.Unmarshal(call.Input, &body)
				deletedIDs = body.IDs
				raw, _ := json.Marshal(struct {
					Deleted int `json:"deleted"`
				}{Deleted: len(body.IDs)})
				return protocol.Output{Data: &protocol.NativeModuleResult{Output: raw}}, nil
			}
			return protocol.Output{Data: &protocol.NativeModuleResult{Output: json.RawMessage(`{}`)}}, nil
		},
	}
	wbDel.hosts.base = wbDel.services
	invokedDelete := false
	ttDel := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		if !invokedDelete {
			invokedDelete = true
			wbDel.deleteInboxRecords(c, []service.InboxItem{
				{ID: 77, Kind: service.InboxApproval, Project: proj, State: service.InboxResolved},
				{ID: 78, Kind: service.InboxApproval, Project: protocol.ProjectID{2}, State: service.InboxDismissed},
			}, true)
		}
		gotToasts = slices.Clone(taskUIOf(c).toasts)
	}, 200, 100)
	ttDel.SetLocale("en")
	ttDel.Frame()
	if len(gotToasts) != 1 || gotToasts[0].text != cat.In("en", "assistant_records_deleted") || deleteProject != (protocol.ProjectID{}) || !slices.Equal(deletedIDs, []uint64{77, 78}) || closedApprovalTab != recordPanelKind+":approval/inbox/77" {
		t.Fatalf("deleteInboxRecords failed: toasts=%+v project=%v ids=%v closed=%q", gotToasts, deleteProject, deletedIDs, closedApprovalTab)
	}
}

func TestBossModeRunningSessionSpinnerAndLinkedSessionsCard(t *testing.T) {
	cat := i18n.New(Locales)
	node := protocol.NodeID{0x51}
	proj := protocol.ProjectID{0x52}
	execSess := protocol.SessionID{0x53, 0x01}
	childSess := protocol.SessionID{0x53, 0x02}
	failedChildSess := protocol.SessionID{0x53, 0x04}
	doneSess := protocol.SessionID{0x53, 0x03}
	reviewerRole := protocol.RoleID{0x61}

	nowMs := int64(1796180000000)
	primaryLive := view.Session{
		ID:            execSess,
		Project:       &proj,
		CreationOrder: 10,
	}
	primaryLive.Activity.Title = "Review aula project"
	primaryLive.Activity.Run = &protocol.ConversationRun{
		Session:   execSess,
		Status:    protocol.ConversationStatusRunning,
		StartedMs: &nowMs,
	}
	childLive := view.Session{
		ID:            childSess,
		Project:       &proj,
		CreationOrder: 11,
	}
	rawDelegation, _ := json.Marshal(map[string]any{"session": execSess, "turn": protocol.TurnID{0x53, 0x01}, "entry": "delegate", "index": 0, "role": reviewerRole})
	if err := json.Unmarshal(rawDelegation, &childLive.Delegation); err != nil {
		t.Fatal(err)
	}
	childLive.Activity.Title = "Audit auth middleware"
	childLive.Activity.Run = &protocol.ConversationRun{
		Session:    childSess,
		Status:     protocol.ConversationStatusCompleted,
		FinishedMs: &nowMs,
	}
	failedChildLive := view.Session{
		ID:            failedChildSess,
		Project:       &proj,
		CreationOrder: 12,
	}
	rawFailedDelegation, _ := json.Marshal(map[string]any{"session": execSess, "turn": protocol.TurnID{0x53, 0x02}, "entry": "delegate", "index": 1, "role": nil})
	if err := json.Unmarshal(rawFailedDelegation, &failedChildLive.Delegation); err != nil {
		t.Fatal(err)
	}
	failedChildLive.Activity.Title = "Audit install flow"
	failedChildLive.Activity.Run = &protocol.ConversationRun{
		Session:    failedChildSess,
		Status:     protocol.ConversationStatusFailed,
		FinishedMs: &nowMs,
	}
	doneLive := view.Session{
		ID:            doneSess,
		Project:       &proj,
		CreationOrder: 13,
	}
	doneLive.Activity.Title = "Finished work"
	doneLive.Activity.Run = &protocol.ConversationRun{
		Session:    doneSess,
		Status:     protocol.ConversationStatusCompleted,
		FinishedMs: &nowMs,
	}

	var openedNode protocol.NodeID
	var openedSession protocol.SessionID
	wb := &workbench{
		services: view.Services{
			Node: node,
			OpenSession: func(n protocol.NodeID, s protocol.SessionID) {
				openedNode, openedSession = n, s
			},
		},
		data: catalog{
			recipients: []recipient{{
				recipientRow: recipientRow{
					Key:   "role:" + reviewerRole.String(),
					ID:    reviewerRole.String(),
					Group: "role",
					Name:  "Code Reviewer",
				},
			}},
			cardSessions: map[protocol.SessionID]*view.Session{
				execSess:        &primaryLive,
				childSess:       &childLive,
				failedChildSess: &failedChildLive,
				doneSess:        &doneLive,
			},
		},
	}

	runningItem := service.Item{
		ID:         13,
		Node:       node,
		Project:    proj,
		Title:      "Review aula project",
		Status:     service.InProgress,
		Assignment: execSess,
		UpdatedAt:  nowMs,
	}
	doneItem := service.Item{
		ID:         14,
		Node:       node,
		Project:    proj,
		Title:      "Finished work",
		Status:     service.Done,
		Assignment: doneSess,
		UpdatedAt:  nowMs,
	}
	if !wb.itemHasRunningSession(runningItem) {
		t.Fatal("expected runningItem to report itemHasRunningSession=true")
	}
	if wb.itemHasRunningSession(doneItem) {
		t.Fatal("expected doneItem to report itemHasRunningSession=false")
	}
	// A session with a queued turn inside a paused queue (e.g. interrupted run holding
	// a queued continuation) must classify as Abnormal, never spin forever as Running.
	pausedSess := protocol.SessionID{0x53, 0x09}
	pausedLive := view.Session{ID: pausedSess, Project: &proj}
	pausedLive.Activity.Queued = 1
	pausedLive.Activity.QueuePaused = true
	pausedLive.Activity.Run = &protocol.ConversationRun{Session: pausedSess, Status: protocol.ConversationStatusInterrupted}
	wb.data.cardSessions[pausedSess] = &pausedLive
	pausedItem := service.Item{ID: 19, Node: node, Project: proj, Title: "Paused queue task", Status: service.InProgress, Assignment: pausedSess, UpdatedAt: nowMs}
	if wb.itemHasRunningSession(pausedItem) {
		t.Fatal("paused-queue session must not report itemHasRunningSession=true")
	}
	if got := wb.classifyTaskState(pausedItem, false); got != taskStateAbnormal {
		t.Fatalf("paused-queue task state = %v, want taskStateAbnormal", got)
	}
	linked := wb.linkedSessionsForItem(runningItem)
	if len(linked) != 3 || linked[0].id != execSess || linked[0].kind != "running" ||
		linked[1].id != childSess || linked[1].kind != "completed" || linked[1].actor.Name != "Code Reviewer" ||
		linked[2].id != failedChildSess || linked[2].kind != "failed" {
		t.Fatalf("unexpected linkedSessionsForItem: %+v", linked)
	}

	// Render task detail and verify linked sessions card shows subagent bot name,
	// omits ALL trailing status text (using leading icons instead), and opens on click.
	tt := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderTaskDetail(c, wb, runningItem, nil, false, nil)
	}, 460, 680)
	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText(cat.In("en", "assistant_boss_linked_sessions")) || !tt.HasText("Audit auth middleware") ||
		!tt.HasText("Code Reviewer") || !tt.HasText(cat.In("en", "assistant_boss_subagent_badge")) {
		t.Fatalf("task detail missing linked sessions card content: %v", tt.Texts())
	}
	if tt.HasText(cat.In("en", "assistant_session_status_failed")) || tt.HasText(cat.In("en", "assistant_session_status_done")) {
		t.Fatalf("linked sessions card must omit trailing status text: %v", tt.Texts())
	}
	if err := tt.Click("Audit auth middleware"); err != nil {
		t.Fatalf("failed to click linked subagent session row: %v (texts=%v)", err, tt.Texts())
	}
	if openedNode != node || openedSession != childSess {
		t.Fatalf("clicking linked session row opened (%s, %s), want (%s, %s)", openedNode, openedSession, node, childSess)
	}
}

func TestBossModeFourStatesOwnerActionsAndTimelinePanel(t *testing.T) {
	cat := i18n.New(Locales)
	node := protocol.NodeID{0x55}
	proj := protocol.ProjectID{0x56}
	teamKey := "team:11111111-1111-1111-1111-111111111111"
	stoppedSess := protocol.SessionID{0x71}
	runningSess := protocol.SessionID{0x72}
	parentWork := protocol.RequestID{0x81}
	nowMs := time.Now().UnixMilli()
	startedStopped := nowMs - 120_000
	startedRunning := nowMs - 30_000

	stoppedLive := view.Session{ID: stoppedSess, Project: &proj}
	stoppedLive.Activity.Title = "Stopped run"
	stoppedLive.Activity.Run = &protocol.ConversationRun{
		Session:   stoppedSess,
		Status:    protocol.ConversationStatusCancelled,
		StartedMs: &startedStopped,
	}
	runningLive := view.Session{ID: runningSess, Project: &proj}
	runningLive.Activity.Title = "Active run"
	runningLive.Activity.Run = &protocol.ConversationRun{
		Session:   runningSess,
		Status:    protocol.ConversationStatusRunning,
		StartedMs: &startedRunning,
	}

	var openedTabs []view.PanelTabSpec
	wb := &workbench{
		services: view.Services{
			Node: node,
			OpenPanelTab: func(spec view.PanelTabSpec) bool {
				openedTabs = append(openedTabs, spec)
				return true
			},
			OpenSession: func(protocol.NodeID, protocol.SessionID) {},
		},
		data: catalog{
			connected: true,
			recipients: []recipient{
				{recipientRow: recipientRow{Key: teamKey, Name: "Dev Squad", Group: "team"}},
			},
			cardSessions: map[protocol.SessionID]*view.Session{
				stoppedSess: &stoppedLive,
				runningSess: &runningLive,
			},
		},
		items: []service.Item{
			{
				ID:          21,
				Node:        node,
				Project:     proj,
				Title:       "Review aula",
				Status:      service.InReview,
				SourceGroup: teamKey,
				Owner:       "role:lead",
				OwnerAsk:    legacyEnglishPreReviewFallback,
				WorkID:      parentWork,
				UpdatedAt:   nowMs - 40_000,
			},
			{
				ID:          22,
				Node:        node,
				Project:     proj,
				Title:       "Stopped migration",
				Status:      service.InProgress,
				SourceGroup: teamKey,
				Assignment:  stoppedSess,
				ParentTask:  parentWork,
				UpdatedAt:   nowMs - 30_000,
			},
			{
				ID:          23,
				Node:        node,
				Project:     proj,
				Title:       "Active audit",
				Status:      service.InProgress,
				SourceGroup: teamKey,
				Assignment:  runningSess,
				UpdatedAt:   nowMs - 20_000,
			},
			{
				ID:          24,
				Node:        node,
				Project:     proj,
				Title:       "Completed report",
				Status:      service.Done,
				SourceGroup: teamKey,
				UpdatedAt:   nowMs - 10_000,
			},
			{
				ID:          25,
				Node:        node,
				Project:     proj,
				Title:       "Confirm release plan",
				Status:      service.InReview,
				SourceGroup: teamKey,
				Owner:       "role:lead",
				OwnerAsk:    "Please confirm the release checklist.",
				OwnerAction: service.OwnerActionConfirm,
				UpdatedAt:   nowMs - 5_000,
			},
		},
	}

	// 1. Contact card classifies stopped live session into abnormal, not running.
	waiting, abnormal, running, done := wb.contactCardTasks(teamKey, true)
	if len(waiting) != 2 || len(abnormal) != 1 || abnormal[0].ID != 22 || len(running) != 1 || running[0].ID != 23 || len(done) != 1 || done[0].ID != 24 {
		t.Fatalf("contactCardTasks = (waiting=%d, abnormal=%+v, running=%+v, done=%+v)", len(waiting), abnormal, running, done)
	}

	// 2. Legacy pre-review fallback item (#21) renders localized fallback + Reply (never Merge) + Subtasks card.
	ttLegacy := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderTaskDetail(c, wb, wb.items[0], nil, false, nil)
	}, 460, 720)
	ttLegacy.SetLocale("en")
	ttLegacy.Frame()
	if ttLegacy.HasText(cat.In("en", "assistant_boss_merge")) {
		t.Fatalf("review fallback task must not show Merge button: %v", ttLegacy.Texts())
	}
	if !ttLegacy.HasText(cat.In("en", "assistant_boss_prereview_fallback")) || !ttLegacy.HasText(cat.In("en", "assistant_boss_subtasks")) {
		t.Fatalf("missing localized fallback or subtasks section: %v", ttLegacy.Texts())
	}

	// 3. Confirm-action task (#25) shows Confirm done (not Merge).
	ttConfirm := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderTaskDetail(c, wb, wb.items[4], nil, false, nil)
	}, 460, 720)
	ttConfirm.SetLocale("en")
	ttConfirm.Frame()
	if !ttConfirm.HasText(cat.In("en", "assistant_boss_confirm")) || ttConfirm.HasText(cat.In("en", "assistant_boss_merge")) {
		t.Fatalf("confirm action task should show Confirm done, not Merge: %v", ttConfirm.Texts())
	}

	// 4. Abnormal task (#22) shows Abnormal card with Continue + View session + Parent task link (never Merge).
	ttAbn := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderTaskDetail(c, wb, wb.items[1], nil, false, nil)
	}, 460, 720)
	ttAbn.SetLocale("en")
	ttAbn.Frame()
	if !ttAbn.HasText(cat.In("en", "assistant_boss_abnormal_title")) ||
		!ttAbn.HasText(cat.In("en", "assistant_boss_continue_task")) ||
		!ttAbn.HasText(cat.In("en", "assistant_boss_view_session")) ||
		!ttAbn.HasText(cat.In("en", "assistant_boss_parent_task")) ||
		ttAbn.HasText(cat.In("en", "assistant_boss_merge")) {
		t.Fatalf("abnormal task detail unexpected: %v", ttAbn.Texts())
	}

	// 5. Records status filter filters entries accurately.
	wb.recordsFilterStatus = recordStatusAbnormal
	entries := wb.collectRecordEntries(nil, &recordsViewState{})
	if len(entries) != 1 || entries[0].Item == nil || entries[0].Item.ID != 22 {
		t.Fatalf("records status=abnormal expected #22, got %+v", entries)
	}
	wb.recordsFilterStatus = recordStatusDone
	entries = wb.collectRecordEntries(nil, &recordsViewState{})
	if len(entries) != 1 || entries[0].Item == nil || entries[0].Item.ID != 24 {
		t.Fatalf("records status=done expected #24, got %+v", entries)
	}

	// 6. Contact timeline panel opens in right panel with initial status filter and renders timeline.
	ttTL := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		if len(openedTabs) == 0 {
			wb.openContactTimelinePanel(c, teamKey, recordStatusAbnormal)
		}
		if len(openedTabs) > 0 && openedTabs[0].Render != nil {
			openedTabs[0].Render(c)
		}
	}, 460, 680)
	ttTL.SetLocale("en")
	ttTL.Frame()
	if len(openedTabs) != 1 || openedTabs[0].Kind != contactTimelinePanelKind {
		t.Fatalf("expected timeline tab opened, got %+v", openedTabs)
	}
	if !ttTL.HasText("Stopped migration") || ttTL.HasText("Completed report") {
		t.Fatalf("timeline filtered by abnormal should show only #22, got %v", ttTL.Texts())
	}

	// 7. Managed worktree task shows branch badge and Merge button (never shown on main-worktree tasks).
	wtItem := service.Item{
		ID:              26,
		Revision:        2,
		Node:            node,
		Project:         proj,
		Title:           "Fix auth middleware",
		Status:          service.InReview,
		SourceGroup:     teamKey,
		Owner:           "role:lead",
		OwnerAsk:        "Tests pass on branch; ready to merge.",
		OwnerAction:     service.OwnerActionMerge,
		Worktree:        protocol.WorktreeID{0x79},
		Branch:          "task/fix-auth-79",
		ManagedWorktree: true,
		UpdatedAt:       nowMs,
	}
	ttWT := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderTaskDetail(c, wb, wtItem, nil, false, nil)
	}, 460, 720)
	ttWT.SetLocale("en")
	ttWT.Frame()
	if !ttWT.HasText("task/fix-auth-79") || !ttWT.HasText(cat.In("en", "assistant_boss_merge")) {
		t.Fatalf("managed worktree task should render branch badge and Merge button: %v", ttWT.Texts())
	}
}
