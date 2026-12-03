package desktop

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	testprotocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestParseTaskSchemeID(t *testing.T) {
	cases := []struct {
		url  string
		want uint64
		ok   bool
	}{
		{"sailry-task://2", 2, true},
		{"sailry-task://T-12", 12, true},
		{"sailry-task://#T-7", 7, true},
		{"https://example.com/2", 0, false},
		{"sailry-task://abc", 0, false},
		{"sailry-task://0", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseTaskSchemeID(tc.url)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("parseTaskSchemeID(%q) = (%d, %v), want (%d, %v)", tc.url, got, ok, tc.want, tc.ok)
		}
	}
}

func TestTaskEntityReferenceItemsOrderAndPayload(t *testing.T) {
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{2}
	items := []service.Item{
		{ID: 1, Node: node, Project: proj, Title: "Done item", Status: service.Done, UpdatedAt: 100},
		{ID: 2, Node: node, Project: proj, Title: "Needs reply item", Status: service.InProgress, NeedsInput: "Choose A or B", UpdatedAt: 50},
		{ID: 3, Node: node, Project: proj, Title: "Active item", Status: service.InProgress, UpdatedAt: 80},
		{ID: 4, Node: node, Project: proj, Title: "Cancelled item", Status: service.Cancelled, UpdatedAt: 200},
		{ID: 5, Node: node, Project: proj, Title: "Review item", Status: service.InReview, Owner: "role:coder", UpdatedAt: 90},
	}
	got := taskEntityReferenceItems(items, node, func(protocol.ProjectID) string { return "Harbor API" })
	wantIDs := []string{"2", "3", "5", "1", "4"}
	if len(got) != len(wantIDs) {
		t.Fatalf("len(got) = %d, want %d", len(got), len(wantIDs))
	}
	for i, id := range wantIDs {
		if got[i].ID != id || got[i].Type != "task" || got[i].Badge != "Harbor API" {
			t.Fatalf("item[%d] = %+v, want ID=%s", i, got[i], id)
		}
	}
}

func TestTaskLinksOpenWorkPageWhenHidden(t *testing.T) {
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{2}
	var opened []string
	wb := &workbench{
		services: view.Services{
			Node: node,
			OpenPage: func(target string) {
				opened = append(opened, target)
			},
		},
		visible: func() bool { return false },
	}
	router := &assistantLinkRouter{}
	router.attach(wb)

	if err := router.handleTaskScheme(nil, native.LinkTarget{Node: node, URL: "sailry-task://5"}, native.LinkActions{}); err != nil {
		t.Fatalf("handleTaskScheme failed: %v", err)
	}
	if len(opened) != 1 || opened[0] != string(PageID) {
		t.Fatalf("opened pages after scheme = %v, want [%s]", opened, PageID)
	}
	dl, ok := wb.takePendingDeepLink()
	if !ok || dl.payload.Item != 5 {
		t.Fatalf("pending deep link after scheme = (%+v, %v), want item 5", dl, ok)
	}

	// UUID work_id links (e.g. sailry-task://#T-<uuid>) resolve to their board card.
	workID := protocol.RequestID{0x12, 0xaa, 0xd2, 0x05, 0x4b, 0xd2, 0x44, 0x18, 0xb9, 0x65, 0xc7, 0x05, 0xf0, 0x05, 0x4c, 0xb7}
	wb.items = []service.Item{{ID: 11, Node: node, Project: proj, WorkID: workID, Title: "Review aula project", Status: service.InProgress}}
	var uuidDec, unknownDec native.LinkDecoration
	var okUUIDDec, okUnknownDec bool
	tt := ui.NewTester(func(c *ui.Context) {
		uuidDec, okUUIDDec = taskLinkDecoration(c, router, node, "sailry-task://#T-"+workID.String())
		unknownDec, okUnknownDec = taskLinkDecoration(c, router, node, "sailry-task://00000000-0000-0000-0000-000000000099")
	}, 200, 100)
	tt.Frame()
	if !okUUIDDec || !strings.Contains(uuidDec.Tooltip, "#T-11") {
		t.Fatalf("taskLinkDecoration(work UUID) = (%+v, %v), want #T-11", uuidDec, okUUIDDec)
	}
	if okUnknownDec {
		t.Fatalf("unmatched UUID should not decorate as valid task link, got %+v", unknownDec)
	}
	if err := router.handleTaskScheme(nil, native.LinkTarget{Node: node, URL: "sailry-task://" + workID.String()}, native.LinkActions{}); err != nil {
		t.Fatalf("handleTaskScheme(work UUID) failed: %v", err)
	}
	dlUUID, ok := wb.takePendingDeepLink()
	if !ok || dlUUID.payload.Item != 11 {
		t.Fatalf("pending deep link after work UUID = (%+v, %v), want item 11", dlUUID, ok)
	}
	opened = opened[:1]

	ref := protocol.ConversationReference{
		Target: protocol.ConversationReferenceTarget{
			Kind: "entity",
			Data: protocol.ConversationReferenceTargetEntityPayload{
				Type:    "task",
				ID:      "7",
				Project: proj.String(),
			},
		},
	}
	if err := router.handleEntityReference(nil, native.LinkTarget{Node: node, Reference: ref}, native.LinkActions{}); err != nil {
		t.Fatalf("handleEntityReference failed: %v", err)
	}
	if len(opened) != 2 || opened[1] != string(PageID) {
		t.Fatalf("opened pages after entity ref = %v, want 2 opens of %s", opened, PageID)
	}
	dl, ok = wb.takePendingDeepLink()
	if !ok || dl.payload.Item != 7 || dl.payload.Project != proj.String() {
		t.Fatalf("pending deep link after entity ref = (%+v, %v), want item 7 project %s", dl, ok, proj)
	}
}

func TestTaskLinkDecoration(t *testing.T) {
	node := protocol.NodeID{4}
	proj := protocol.ProjectID{5}
	wb := &workbench{
		services: view.Services{Node: node},
		items: []service.Item{
			{ID: 1, Node: node, Project: proj, Title: "Ship audio player", Status: service.Done},
			{ID: 2, Node: node, Project: proj, Title: "Add reopen button", Status: service.InReview},
			{ID: 3, Node: node, Project: proj, Title: "Wait for reply", Status: service.InProgress, NeedsInput: "Which color?"},
		},
	}
	wb.setCurrentNode(node)
	router := &assistantLinkRouter{workbenches: []*workbench{wb}}

	var decDone, decReview, decWait, decUnknown native.LinkDecoration
	var okDone, okReview, okWait, okUnknown, okInvalid bool
	tt := ui.NewTester(func(c *ui.Context) {
		decDone, okDone = taskLinkDecoration(c, router, node, "sailry-task://1")
		decReview, okReview = taskLinkDecoration(c, router, node, "sailry-task://2")
		decWait, okWait = taskLinkDecoration(c, router, node, "sailry-task://3")
		decUnknown, okUnknown = taskLinkDecoration(c, router, node, "sailry-task://99")
		_, okInvalid = taskLinkDecoration(c, router, node, "https://example.com")
	}, 200, 100)
	tt.Frame()

	if !okDone || decDone.Icon == nil || !strings.Contains(decDone.Tooltip, "#T-1 Ship audio player") {
		t.Fatalf("done decoration = (%+v, %v)", decDone, okDone)
	}
	if !okReview || decReview.Icon == nil || !strings.Contains(decReview.Tooltip, "#T-2 Add reopen button") {
		t.Fatalf("review decoration = (%+v, %v)", decReview, okReview)
	}
	if !okWait || decWait.Icon == nil || !strings.Contains(decWait.Tooltip, "#T-3 Wait for reply") {
		t.Fatalf("wait decoration = (%+v, %v)", decWait, okWait)
	}
	if !okUnknown || decUnknown.Icon == nil || decUnknown.Tooltip != "#T-99" {
		t.Fatalf("unknown decoration = (%+v, %v)", decUnknown, okUnknown)
	}
	if okInvalid {
		t.Fatal("non-sailry-task URL should not decorate")
	}
}

func TestInboxSchemeAndTriageEntityLinks(t *testing.T) {
	cases := []struct {
		url  string
		want uint64
		ok   bool
	}{
		{"sailry-inbox://18", 18, true},
		{"sailry-inbox://I-24", 24, true},
		{"sailry-inbox://#9", 9, true},
		{"sailry-task://18", 0, false},
		{"sailry-inbox://0", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseInboxSchemeID(tc.url)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("parseInboxSchemeID(%q) = (%d, %v), want (%d, %v)", tc.url, got, ok, tc.want, tc.ok)
		}
	}

	node := protocol.NodeID{6}
	proj := protocol.ProjectID{7}
	var opened []string
	wb := &workbench{
		services: view.Services{
			Node: node,
			OpenPage: func(target string) {
				opened = append(opened, target)
			},
		},
		visible: func() bool { return false },
		triage: []service.TriageItem{
			{ID: 18, Project: proj, Title: "command.plugin_command:busy", Ref: protocol.ExternalRef{Key: "SAILRY-HARNESS-78"}},
		},
	}
	wb.setCurrentNode(node)
	router := &assistantLinkRouter{}
	router.attach(wb)

	var dec native.LinkDecoration
	var okDec bool
	tt := ui.NewTester(func(c *ui.Context) {
		dec, okDec = inboxLinkDecoration(c, router, node, "sailry-inbox://18")
	}, 200, 100)
	tt.Frame()
	if !okDec || dec.Icon == nil || dec.Tooltip != "SAILRY-HARNESS-78 · command.plugin_command:busy" {
		t.Fatalf("inboxLinkDecoration = (%+v, %v)", dec, okDec)
	}

	if err := router.handleInboxScheme(nil, native.LinkTarget{Node: node, URL: "sailry-inbox://18"}, native.LinkActions{}); err != nil {
		t.Fatalf("handleInboxScheme failed: %v", err)
	}
	dl, ok := wb.takePendingDeepLink()
	if !ok || dl.payload.Tab != "triage" || dl.payload.Item != 18 {
		t.Fatalf("pending deep link after inbox scheme = (%+v, %v)", dl, ok)
	}

	ref := protocol.ConversationReference{
		Target: protocol.ConversationReferenceTarget{
			Kind: "entity",
			Data: protocol.ConversationReferenceTargetEntityPayload{
				Type:    "triage",
				ID:      "18",
				Project: proj.String(),
			},
		},
		Label: "SAILRY-HARNESS-78",
	}
	if err := router.handleEntityReference(nil, native.LinkTarget{Node: node, Reference: ref}, native.LinkActions{}); err != nil {
		t.Fatalf("handleEntityReference(triage) failed: %v", err)
	}
	dl, ok = wb.takePendingDeepLink()
	if !ok || dl.payload.Tab != "triage" || dl.payload.Item != 18 || dl.payload.Project != proj.String() {
		t.Fatalf("pending deep link after triage entity ref = (%+v, %v)", dl, ok)
	}
	if len(opened) != 2 {
		t.Fatalf("opened pages = %v, want 2 opens", opened)
	}
	wb.active, wb.loaded = true, true
	wb.visible = func() bool { return true }
	wb.triage[0].Summary, wb.triage[0].Status = "Feedback from the source", service.TriageOpen
	var panel view.PanelTabSpec
	wb.services.OpenPanelTab = func(spec view.PanelTabSpec) bool { panel = spec; return true }
	if err := router.handleEntityReference(nil, native.LinkTarget{Node: node, Reference: ref}, native.LinkActions{}); err != nil {
		t.Fatal(err)
	}
	if panel.Render == nil || panel.Title != wb.triage[0].Title || panel.Key != "feedback/"+proj.String()+"/18" {
		t.Fatalf("feedback link opened the wrong destination: %q, %q", panel.Key, panel.Title)
	}
	cat := i18n.New(Locales)
	win := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		ui.Column(c).Fill().Children(func() { panel.Render(c) })
	}, 640, 360)
	win.Frame()
	if !win.HasText(wb.triage[0].Title) || !win.HasText(wb.triage[0].Summary) {
		t.Fatalf("feedback detail did not show its source text: %q", win.Texts())
	}
	wb.triage = append(wb.triage, service.TriageItem{ID: 19, Project: protocol.ProjectID{8}, Status: service.TriageOpen}, service.TriageItem{ID: 20, Project: proj, Status: service.TriageDismissed})
	wb.recordsFeedbackProject = proj
	rows := wb.collectRecordEntries(nil, &recordsViewState{})
	if len(rows) != 1 || rows[0].Feedback == nil || rows[0].Feedback.ID != 18 {
		t.Fatalf("project feedback included other projects or closed items: %+v", rows)
	}
}

func TestBotSchemeLinkDecorationAndRouting(t *testing.T) {
	roleID := protocol.RoleID{9}
	roleKey := "role:" + roleID.String()
	teamID := protocol.TeamID{10}
	teamKey := "team:" + teamID.String()
	roleURL := "sailry-bot://role/" + roleID.String()
	teamURL := "sailry-bot://team/" + teamID.String()
	for _, tc := range []struct {
		url  string
		want string
		ok   bool
	}{
		{roleURL, roleKey, true},
		{teamURL, teamKey, true},
		{"sailry-bot://role/", "", false},
		{"sailry-bot://team/invalid", "", false},
		{roleURL + "/extra", "", false},
		{"sailry-bot://" + roleKey, roleKey, true},
		{"sailry-bot://" + roleID.String(), roleID.String(), true},
		{"sailry-bot://sailry", sailry, true},
		{"https://example.com", "", false},
	} {
		got, ok := parseBotSchemeKey(tc.url)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("parseBotSchemeKey(%q) = (%q, %v), want (%q, %v)", tc.url, got, ok, tc.want, tc.ok)
		}
	}

	node := protocol.NodeID{8}
	var opened []string
	wb := &workbench{
		services: view.Services{
			Node:     node,
			OpenPage: func(target string) { opened = append(opened, target) },
		},
		visible: func() bool { return false },
		data: catalog{
			recipients: []recipient{
				{recipientRow: recipientRow{Key: roleKey, Name: "主力开发", Group: "role", ID: roleID.String()}, draft: view.ConversationDraft{Role: roleID}},
				{recipientRow: recipientRow{Key: teamKey, Name: "开发小队", Group: "team", ID: teamID.String()}, draft: view.ConversationDraft{Team: teamID}},
			},
		},
	}
	wb.setCurrentNode(node)
	router := &assistantLinkRouter{}
	router.attach(wb)

	var dec, teamDec native.LinkDecoration
	var okDec, okTeamDec, okInline bool
	var inlineIcon *ui.SVG
	var inlineTip string
	tt := ui.NewTester(func(c *ui.Context) {
		dec, okDec = botLinkDecoration(c, router, node, roleURL)
		teamDec, okTeamDec = botLinkDecoration(c, router, node, teamURL)
		inlineIcon, _, inlineTip, okInline = decorateInlineLink(c, router, node, teamURL)
	}, 200, 100)
	tt.Frame()
	if !okDec || dec.Icon == nil || dec.Tooltip != "主力开发" {
		t.Fatalf("botLinkDecoration = (%+v, %v)", dec, okDec)
	}
	if !okTeamDec || teamDec.Icon == nil || teamDec.Tooltip != "开发小队" {
		t.Fatalf("team botLinkDecoration = (%+v, %v), want icon + 开发小队", teamDec, okTeamDec)
	}
	if !okInline || inlineIcon == nil || inlineTip != "开发小队" {
		t.Fatalf("decorateInlineLink(team) = (%v, %q, %v)", inlineIcon != nil, inlineTip, okInline)
	}
	if err := router.handleBotScheme(nil, native.LinkTarget{Node: node, URL: roleURL}, native.LinkActions{}); err != nil {
		t.Fatalf("handleBotScheme failed: %v", err)
	}
	if len(opened) != 1 || opened[0] != string(PageID) || wb.selected != roleKey {
		t.Fatalf("opened pages %v, selected contact %q", opened, wb.selected)
	}
}

func TestBotLinkOnExecutorOpensDesktopContact(t *testing.T) {
	local, peer := protocol.NodeID{1}, protocol.NodeID{2}
	role := protocol.RoleProfile{ID: protocol.RoleID{3}, Name: "Reviewer"}
	roleKey := "role:" + role.ID.String()
	var ready bool
	var opened []protocol.NodeID
	services := view.Services{
		Node: local, Connected: func() bool { return true },
		Nodes: func() []view.NodeInfo { return []view.NodeInfo{{ID: peer, Connected: true}} },
		PrepareOn: func(protocol.NodeID, protocol.Command) (protocol.Request, error) {
			t.Fatal("navigation prepared a command")
			return protocol.Request{}, nil
		},
		ExecuteOn: func(context.Context, protocol.NodeID, protocol.Request) (protocol.Output, error) {
			t.Fatal("navigation executed a command")
			return protocol.Output{}, nil
		},
		Snapshot: func(node protocol.NodeID) (*testprotocol.Snapshot, bool) {
			if node == local {
				return &testprotocol.Snapshot{Roles: []protocol.RoleProfile{role}}, true
			}
			if !ready {
				return nil, false
			}
			return &testprotocol.Snapshot{}, true
		},
		OpenSession: func(node protocol.NodeID, session protocol.SessionID) {
			if session != (protocol.SessionID{}) {
				t.Fatalf("opened unrelated session %v", session)
			}
			opened = append(opened, node)
		},
	}
	wb := &workbench{services: services, visible: func() bool { return true }, loaded: true}
	wb.hosts.base = services
	wb.data = readCatalog(services, nil)
	router := &assistantLinkRouter{}
	router.attach(wb)
	if err := router.handleBotScheme(nil, native.LinkTarget{Node: peer, URL: "sailry-bot://" + roleKey}, native.LinkActions{}); err != nil {
		t.Fatal(err)
	}
	// On the visible page the link shows the contact's profile; its Message
	// button opens the chat.
	if wb.profileKey != roleKey || wb.selected == roleKey {
		t.Fatalf("link opened profile %q, selected %q; want the profile only", wb.profileKey, wb.selected)
	}
	wb.closeContactProfile()
	wb.selectRecipient(roleKey)
	wb.data = readCatalog(wb.services, nil)
	wb.projectScreen()
	if len(opened) != 0 || wb.services.Node != local || wb.selected != roleKey {
		t.Fatalf("pending contact on %v = %q, ordinary chats %v", wb.services.Node, wb.selected, opened)
	}
	ready = true
	wb.data = readCatalog(wb.services, nil)
	wb.projectScreen()
	if len(opened) != 0 || wb.services.Node != local || wb.selected != roleKey {
		t.Fatalf("executor roster replaced desktop contact: node=%v, selected=%q", wb.services.Node, wb.selected)
	}
}

func TestSessionSchemeLinksAndDecorations(t *testing.T) {
	sessID := protocol.SessionID{0x01, 0x94, 0x00, 0x00, 0x00, 0x00, 0x70, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01}
	for _, tc := range []struct {
		url  string
		want protocol.SessionID
		ok   bool
	}{
		{"sailry-session://" + sessID.String(), sessID, true},
		{"sailry-session://" + sessID.String() + "/turn?x=1", sessID, true},
		{"sailry-task://" + sessID.String(), protocol.SessionID{}, false},
		{"sailry-session://not-a-uuid", protocol.SessionID{}, false},
		{"sailry-session://", protocol.SessionID{}, false},
	} {
		got, ok := parseSessionSchemeID(tc.url)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("parseSessionSchemeID(%q) = (%v, %v), want (%v, %v)", tc.url, got, ok, tc.want, tc.ok)
		}
	}

	node := protocol.NodeID{1}
	var openedNode protocol.NodeID
	var openedSession protocol.SessionID
	sess := view.Session{ID: sessID}
	sess.Activity.Title = "Investigate Sentry"
	wb := &workbench{
		services: view.Services{
			Node: node,
			OpenSession: func(n protocol.NodeID, id protocol.SessionID) {
				openedNode, openedSession = n, id
			},
		},
		data: catalog{
			sessions: map[protocol.SessionID]view.Session{
				sessID: sess,
			},
		},
	}
	wb.setCurrentNode(node)
	router := &assistantLinkRouter{}
	router.attach(wb)

	var dec native.LinkDecoration
	var okDec bool
	tt := ui.NewTester(func(c *ui.Context) {
		dec, okDec = sessionLinkDecoration(c, router, node, "sailry-session://"+sessID.String())
	}, 200, 100)
	tt.Frame()
	if !okDec || dec.Icon == nil || dec.Tooltip != "Investigate Sentry" {
		t.Fatalf("sessionLinkDecoration = (%+v, %v)", dec, okDec)
	}
	if err := router.handleSessionScheme(nil, native.LinkTarget{Node: node, URL: "sailry-session://" + sessID.String()}, native.LinkActions{}); err != nil {
		t.Fatalf("handleSessionScheme failed: %v", err)
	}
	if openedNode != node || openedSession != sessID {
		t.Fatalf("OpenSession = (%v, %v), want (%v, %v)", openedNode, openedSession, node, sessID)
	}
}

func TestRoutedTaskSessionLinkUsesExecutorAndRejectsOfflineDispatch(t *testing.T) {
	desktop, executor := protocol.NodeID{1}, protocol.NodeID{2}
	session := protocol.SessionID{9}
	state := view.NodeAvailability{Online: true, Label: "Build Box"}
	var opens int
	wb := &workbench{
		services: view.Services{Node: desktop, NodeAvailability: func(node protocol.NodeID) view.NodeAvailability {
			if node != executor {
				t.Fatalf("queried availability for %v", node)
			}
			return state
		}, OpenSession: func(node protocol.NodeID, id protocol.SessionID) {
			if node != executor || id != session {
				t.Fatalf("opened %v / %v", node, id)
			}
			opens++
		}},
		items: []service.Item{{Node: desktop, Assignment: session, ExecutionNode: executor, ExecutionName: "Build Box"}},
	}
	wb.setCurrentNode(desktop)
	router := &assistantLinkRouter{}
	router.attach(wb)
	router.openSessionLink(nil, desktop, session)
	for _, removed := range []bool{false, true} {
		state.Online, state.Removed = false, removed
		router.openSessionLink(nil, desktop, session)
		var failure error
		if !wb.dispatchUnavailable(executor, "Build Box", func(err error) { failure = err }) || failure == nil {
			t.Fatalf("dispatch did not report the unavailable executor (removed=%v)", removed)
		}
	}
	if opens != 1 {
		t.Fatalf("opened execution session %d times", opens)
	}
}

func TestWorkUUIDPendingLinkAndCrossNodeLinkDecorations(t *testing.T) {
	local, peer := protocol.NodeID{1}, protocol.NodeID{2}
	proj := protocol.ProjectID{3}
	workID := protocol.RequestID{0xaa, 0xbb, 0xcc, 0xdd, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c}
	sessID := protocol.SessionID{0x01, 0x94, 0x00, 0x00, 0x00, 0x00, 0x70, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x55}

	var openedPages []string
	var openedPanelKeys []string
	sess := view.Session{ID: sessID}
	sess.Activity.Title = "Local Only Session"

	wb := &workbench{
		visible: func() bool { return false },
		services: view.Services{
			Node: local,
			OpenPage: func(id string) {
				openedPages = append(openedPages, id)
			},
			OpenPanelTab: func(spec view.PanelTabSpec) bool {
				openedPanelKeys = append(openedPanelKeys, spec.Key)
				return true
			},
		},
		triage: []service.TriageItem{
			{ID: 18, Project: proj, Title: "Local Sentry Issue", Ref: protocol.ExternalRef{Key: "LOCAL-18"}},
		},
		data: catalog{
			sessions: map[protocol.SessionID]view.Session{sessID: sess},
		},
	}
	wb.setCurrentNode(local)
	router := &assistantLinkRouter{}
	router.attach(wb)

	// 1. WorkID UUID link before wb.loaded queues pendingLink with WorkID and opens PageID instead of failing.
	if err := router.handleTaskScheme(nil, native.LinkTarget{Node: local, URL: "sailry-task://#T-" + workID.String()}, native.LinkActions{}); err != nil {
		t.Fatalf("expected unloaded workID link to queue pendingLink instead of erroring, got %v", err)
	}
	if len(openedPages) != 1 || openedPages[0] != string(PageID) {
		t.Fatalf("expected OpenPage(%s), got %v", PageID, openedPages)
	}
	// Once loaded, applyPendingDeepLink resolves WorkID to item #19 and opens its panel tab.
	wb.active, wb.loaded = true, true
	wb.items = []service.Item{{ID: 19, Node: local, Project: proj, WorkID: workID, Title: "Queued work UUID"}}
	wb.applyPendingDeepLink()
	if !slices.Contains(openedPanelKeys, local.String()+"/19") {
		t.Fatalf("expected pending WorkID deep link to open task #19 panel tab, got %v", openedPanelKeys)
	}

	// 2. Remote-node inbox and session links must NOT decorate with local-node titles/states.
	var peerInboxDec, peerSessDec native.LinkDecoration
	tt := ui.NewTester(func(c *ui.Context) {
		peerInboxDec, _ = inboxLinkDecoration(c, router, peer, "sailry-inbox://18")
		peerSessDec, _ = sessionLinkDecoration(c, router, peer, "sailry-session://"+sessID.String())
	}, 200, 100)
	tt.Frame()
	if peerInboxDec.Tooltip != "#18" {
		t.Fatalf("remote inbox link leaked local triage title: %q", peerInboxDec.Tooltip)
	}
	if peerSessDec.Tooltip != "" {
		t.Fatalf("remote session link leaked local session title: %q", peerSessDec.Tooltip)
	}
}
