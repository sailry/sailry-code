package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	testprotocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestStage3U1NavigationOrderRemovalsAndSetupPlus(t *testing.T) {
	cat := i18n.New(Locales)
	projA := protocol.ProjectID{1}
	projB := protocol.ProjectID{2}
	teamID := protocol.NewRoleID()
	roleID := protocol.NewRoleID()
	groupKey := (service.Group{ID: "009dc909904e4f93959d514e03e56228", Name: "Weekly Sync"}).Key()

	makeScreen := func(allChartered bool) screen {
		charters := []service.Charter{
			{Project: projA, Lead: service.LeadBot, Health: service.HealthOnTrack},
		}
		navRows := []projectNavRow{
			{
				ProjectID: projA,
				Name:      "Atlas",
				Charter:   charters[0],
				LeadRow:   recipientRow{Key: sailry, Name: "Assistant", nameKey: assistantBotNameKey},
				OpenInbox: 1,
			},
		}
		if allChartered {
			chB := service.Charter{Project: projB, Lead: service.LeadBot, Health: service.HealthAtRisk}
			charters = append(charters, chB)
			navRows = append(navRows, projectNavRow{
				ProjectID: projB,
				Name:      "Beacon",
				Charter:   chB,
				LeadRow:   recipientRow{Key: sailry, Name: "Assistant", nameKey: assistantBotNameKey},
			})
		}
		return screen{
			View:             viewBoard,
			Board:            true,
			CanWrite:         true,
			OpenInboxCount:   4,
			BoardActiveCount: 3,
			AvailableProjects: []projectRow{
				{Key: projA.String(), Name: "Atlas"},
				{Key: projB.String(), Name: "Beacon"},
			},
			Charters:        charters,
			CharterProjects: navRows,
			Recipients: []recipientRow{
				{Key: sailry, Name: "Assistant", nameKey: assistantBotNameKey},
				{Key: groupKey, ID: "5", Name: "Weekly Sync", Group: groupRecipientKind},
				{Key: "team:" + teamID.String(), ID: teamID.String(), Name: "Core Team", Group: "team"},
				{Key: "role:" + roleID.String(), ID: roleID.String(), Name: "Reviewer", Group: "role"},
			},
		}
	}

	cur := makeScreen(false)
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Column(c.Key("root")).Width(240).Height(700).Children(func() {
			renderNavigation(c.Key("nav"), cur, screenActions{
				OpenCharterDialog: func(protocol.ProjectID) {},
			})
		})
	}, 260, 720)
	tester.SetLocale("en")
	tester.Frame()

	// Exact top-to-bottom order:
	// Board, Inbox, Overview, Bots (Bot), Projects (Atlas), Group chats
	// (Weekly Sync). New task lives in the board's header, not here.
	order := []struct {
		role ui.Role
		name string
	}{
		{ui.RoleButton, "Board"},
		{ui.RoleButton, "Inbox"},
		{ui.RoleButton, "Overview"},
		{ui.RoleDisclosure, "Bots"},
		{ui.RoleButton, "Bot"},
		{ui.RoleDisclosure, "Projects"},
		{ui.RoleButton, "Atlas"},
		{ui.RoleDisclosure, "Group chats"},
		{ui.RoleButton, "Weekly Sync"},
	}
	var prevY float32 = -1
	for _, want := range order {
		entry, ok := tester.AccessByRole(want.role, want.name)
		if !ok {
			t.Fatalf("missing nav control %v %q", want.role, want.name)
		}
		if entry.Bounds.Y <= prevY {
			t.Fatalf("nav order broken at %q: Y=%.1f <= previous %.1f", want.name, entry.Bounds.Y, prevY)
		}
		prevY = entry.Bounds.Y
	}

	// Teams and Roles sections and rows must be absent.
	for _, absent := range []string{"Teams", "Roles", "Core Team", "Reviewer", "Sailry Group Chat", "New task"} {
		if _, ok := tester.AccessByRole(ui.RoleDisclosure, absent); ok {
			t.Fatalf("removed disclosure %q still rendered", absent)
		}
		if _, ok := tester.AccessByRole(ui.RoleButton, absent); ok {
			t.Fatalf("removed nav button %q still rendered", absent)
		}
	}

	// Trailing counts appear on Inbox and Board.
	inboxBtn, _ := tester.AccessByRole(ui.RoleButton, "Inbox")
	boardBtn, _ := tester.AccessByRole(ui.RoleButton, "Board")
	if b, ok := tester.Find("4"); !ok || b.Y < inboxBtn.Bounds.Y || b.Y+b.H > inboxBtn.Bounds.Y+inboxBtn.Bounds.H {
		t.Fatalf("Inbox count badge 4 missing inside Inbox nav row: btn=%+v text=%+v ok=%v", inboxBtn.Bounds, b, ok)
	}
	if b, ok := tester.Find("3"); !ok || b.Y < boardBtn.Bounds.Y || b.Y+b.H > boardBtn.Bounds.Y+boardBtn.Bounds.H {
		t.Fatalf("Board count badge 3 missing inside Board nav row: btn=%+v text=%+v ok=%v", boardBtn.Bounds, b, ok)
	}

	// Group chat row is single line (same compact height as Bot row).
	botBtn, _ := tester.AccessByRole(ui.RoleButton, "Bot")
	groupBtn, _ := tester.AccessByRole(ui.RoleButton, "Weekly Sync")
	if groupBtn.Bounds.H != botBtn.Bounds.H {
		t.Fatalf("group chat row height = %.1f, want single-line %.1f", groupBtn.Bounds.H, botBtn.Bounds.H)
	}

	// Projects are the host's own, so the section offers no "+" to set up a
	// lead: every project is listed, in the default mode until it has one.
	setupLabel := cat.In("en", "assistant_project_lead_setup")
	for _, entry := range tester.AccessAll() {
		if entry.Role == ui.RoleButton && entry.Name == setupLabel && !entry.Offscreen {
			t.Fatalf("the navigation still offers %q: %+v", setupLabel, entry)
		}
	}
}

func TestStage3U2InboxFocusOptionSubmitCountsLiveRowsAndKeys(t *testing.T) {
	node := protocol.NodeID{1}
	projA := protocol.ProjectID{2}
	projB := protocol.ProjectID{3}

	leadCurrent := view.Session{
		ID: protocol.SessionID{10}, Revision: 4, CreationOrder: 5,
		Association: &view.ConversationAssociation{
			Namespace: assistantNamespace, Kind: view.ProjectLeadAssociationKind, ID: "project:" + projA.String(),
		},
	}
	leadCurrent.Roles.Execution = protocol.ConversationExecutionModel
	leadCurrent.Activity.Title = "Atlas Lead"
	if err := json.Unmarshal([]byte(`"approval"`), &leadCurrent.Activity.Waiting); err != nil {
		t.Fatal(err)
	}

	// Input wait on another lead session must NOT become a live row (covered by blocked inbox items).
	leadInput := view.Session{
		ID: protocol.SessionID{11}, Revision: 2, CreationOrder: 3,
		Association: &view.ConversationAssociation{
			Namespace: assistantNamespace, Kind: view.ProjectLeadAssociationKind, ID: "project:" + projB.String(),
		},
	}
	leadInput.Roles.Execution = protocol.ConversationExecutionModel
	leadInput.Activity.Title = "Beacon Lead"
	if err := json.Unmarshal([]byte(`"input"`), &leadInput.Activity.Waiting); err != nil {
		t.Fatal(err)
	}

	// Retired lead session waiting for approval must NOT appear as a live row.
	leadRetired := view.Session{
		ID: protocol.SessionID{12}, Revision: 1, CreationOrder: 2,
		Association: &view.ConversationAssociation{
			Namespace: assistantNamespace, Kind: view.ProjectLeadAssociationKind, ID: "project:" + projA.String(),
		},
	}
	leadRetired.Roles.Execution = protocol.ConversationExecutionModel
	if err := json.Unmarshal([]byte(`"approval"`), &leadRetired.Activity.Waiting); err != nil {
		t.Fatal(err)
	}

	// Older lead session (not current) used to verify FocusSession on opening a row.
	leadOlder := view.Session{
		ID: protocol.SessionID{13}, Revision: 7, CreationOrder: 1,
		Association: &view.ConversationAssociation{
			Namespace: assistantNamespace, Kind: view.ProjectLeadAssociationKind, ID: "project:" + projA.String(),
		},
	}
	leadOlder.Roles.Execution = protocol.ConversationExecutionModel

	// Non-lead existing team session (still opens by exact session ID).
	var teamDraft view.ConversationDraft
	teamDraft.Team[0] = 9
	teamKey := "team:" + teamDraft.Team.String()
	teamSess := assignmentParent(14, teamKey, nil)
	teamSess.Roles.Team = &protocol.TeamReference{ID: teamDraft.Team}

	snap := testprotocol.Snapshot{
		Projects: []protocol.Project{{ID: projA, Name: "Atlas"}, {ID: projB, Name: "Beacon"}},
		Sessions: []view.Session{leadCurrent, leadInput, leadRetired, leadOlder, teamSess},
	}
	snap.Teams = slices.Grow(snap.Teams, 1)[:1]
	snap.Teams[0].ID, snap.Teams[0].Name = teamDraft.Team, "Core Team"

	var focused []protocol.SessionID
	staleSelected := leadCurrent.ID
	var executed []protocol.Command
	failResolve := false
	failSubmit := false
	initialCharters := []service.Charter{
		{Project: projA, Lead: service.LeadBot, Session: leadCurrent.ID, RetiredSessions: []protocol.SessionID{leadRetired.ID}},
		{Project: projB, Lead: service.LeadBot, Session: leadInput.ID},
	}
	charterListRaw, err := json.Marshal(struct {
		Charters []service.Charter `json:"charters"`
	}{Charters: initialCharters})
	if err != nil {
		t.Fatal(err)
	}

	services := view.Services{
		Node:      node,
		Connected: func() bool { return true },
		Snapshot:  func(protocol.NodeID) (*testprotocol.Snapshot, bool) { return &snap, true },
		Prepare:   func(cmd protocol.Command) protocol.Request { return protocol.Request{Target: node, Command: cmd} },
		Async:     func(fn func()) bool { fn(); return true },
		Post:      func(fn func(*ui.Context)) bool { fn(nil); return true },
		Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
			executed = append(executed, req.Command)
			if call, ok := req.Command.Data.(*protocol.NativeModuleCall); ok {
				if call.Action == "inbox_resolve" && failResolve {
					return protocol.Output{}, errors.New("resolve failed")
				}
				if call.Action == "command_center_list" {
					return protocol.Output{
						Kind: "native_module",
						Data: &protocol.NativeModuleResult{Output: charterListRaw},
					}, nil
				}
			}
			if req.Command.Kind == "submit_turn" && failSubmit {
				return protocol.Output{}, errors.New("submit failed")
			}
			if req.Command.Kind == protocol.CallNativeModule {
				return protocol.Output{
					Kind: "native_module",
					Data: &protocol.NativeModuleResult{Output: json.RawMessage(`{"id":42,"state":"resolved"}`)},
				}, nil
			}
			return protocol.Output{}, nil
		},
		MountConversation: func(spec view.ConversationSpec) view.Conversation {
			return view.Conversation{
				Render: func(*ui.Context) {}, Close: func() {},
				SelectedSession: func() protocol.SessionID { return staleSelected },
				FocusSession: func(id protocol.SessionID) bool {
					focused = append(focused, id)
					return true
				},
			}
		},
	}

	p := &workbench{
		ctx:           t.Context(),
		active:        true,
		visible:       func() bool { return true },
		loaded:        true,
		view:          viewInbox,
		store:         service.NewStore(t.TempDir()),
		conversations: make(map[service.Scope]view.Conversation),
		services:      services,
		charters: []service.Charter{
			{Project: projA, Lead: service.LeadBot, Session: leadCurrent.ID, RetiredSessions: []protocol.SessionID{leadRetired.ID}},
			{Project: projB, Lead: service.LeadBot, Session: leadInput.ID},
		},
		inbox: []service.InboxItem{
			{ID: 42, Kind: service.InboxDecision, Project: projA, Session: leadOlder.ID, Title: "Ship now?", Options: []string{"Go", "Wait"}, State: service.InboxOpen},
			{ID: 43, Kind: service.InboxBrief, Project: projA, Title: "Old brief", State: service.InboxResolved},
		},
	}
	p.data = readCatalog(services, nil)
	p.projectScreen()

	// Live rows: only leadCurrent (approval wait on current lead), NOT leadInput (input wait) and NOT leadRetired.
	if len(p.projection.Inbox) != 2 || p.projection.OpenInboxCount != 2 {
		t.Fatalf("expected 2 open inbox rows (1 live approval + 1 stored decision), got len=%d count=%d rows=%+v",
			len(p.projection.Inbox), p.projection.OpenInboxCount, p.projection.Inbox)
	}
	liveRow := p.projection.Inbox[0]
	storedRow := p.projection.Inbox[1]
	if !liveRow.LiveApproval || liveRow.Session != leadCurrent.ID || inboxRowKey(liveRow) != "approval-"+leadCurrent.ID.String() {
		t.Fatalf("unexpected live approval row or key: %+v key=%q", liveRow, inboxRowKey(liveRow))
	}
	if storedRow.LiveApproval || storedRow.ID != 42 || inboxRowKey(storedRow) != "inbox-42" {
		t.Fatalf("unexpected stored inbox row or key: %+v key=%q", storedRow, inboxRowKey(storedRow))
	}

	// Unified count: nav badge and Inbox page title both render OpenInboxCount ("2").
	cat := i18n.New(Locales)
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Row(c.Key("root")).Fill().Children(func() {
			ui.Column(c.Key("nav")).Width(220).FillHeight().Children(func() {
				renderNavigation(c.Key("nav-inner"), p.projection, screenActions{})
			})
			ui.Column(c.Key("main")).Grow(1).FillHeight().Children(func() {
				renderInboxTitle(c.Key("inbox-title"), p.projection)
				renderInboxView(c.Key("inbox-body"), p.projection, screenActions{})
			})
		})
	}, 900, 600)
	tester.SetLocale("en")
	tester.Frame()
	inboxNav, ok := tester.AccessByRole(ui.RoleButton, "Inbox")
	if !ok {
		t.Fatal("missing Inbox nav row")
	}
	if b, found := tester.Find("2"); !found || b.W <= 0 {
		t.Fatalf("unified count badge 2 not rendered (nav=%+v)", inboxNav.Bounds)
	}

	// Opening a lead inbox row mounts and focuses leadOlder, and projectScreen must NOT overwrite it with staleSelected!
	p.openInboxItem(storedRow)
	p.projectScreen()
	if !slices.Contains(focused, leadOlder.ID) || p.projection.Session != leadOlder.ID {
		t.Fatalf("opening lead inbox row lost exact session: focused=%v projected=%v", focused, p.projection.Session)
	}

	// Opening a non-lead team session row calls FocusSession by exact session ID.
	p.openInboxItem(inboxRow{InboxItem: service.InboxItem{ID: 99, Session: teamSess.ID}})
	p.projectScreen()
	if !slices.Contains(focused, teamSess.ID) || p.projection.Session != teamSess.ID || p.selected != teamKey {
		t.Fatalf("opening non-lead team inbox row failed: focused=%v projected=%v selected=%q", focused, p.projection.Session, p.selected)
	}

	// Decision option failure: when inbox_resolve fails, submit_turn must NOT run (zero duplicate turns).
	failResolve = true
	failSubmit = false
	executed = nil
	p.replyInboxOption(storedRow, "Go", "", nil)
	sawResolve := false
	for _, cmd := range executed {
		if call, ok := cmd.Data.(*protocol.NativeModuleCall); ok && call.Action == "inbox_resolve" {
			sawResolve = true
		}
		if cmd.Kind == "submit_turn" {
			t.Fatalf("failed inbox_resolve must not call submit_turn: %+v", executed)
		}
	}
	if !sawResolve {
		t.Fatalf("expected inbox_resolve to be attempted first: %+v", executed)
	}

	// Decision option redirect: storedRow.Session is leadOlder (not current charter.Session),
	// so resolve runs FIRST and submit_turn redirects to leadCurrent with question context.
	failResolve = false
	executed = nil
	p.replyInboxOption(storedRow, "Go", "", nil)
	resolveIdx, submitIdx := -1, -1
	var submitCmd *protocol.Command
	var resolveCall *protocol.NativeModuleCall
	for i := range executed {
		if call, ok := executed[i].Data.(*protocol.NativeModuleCall); ok && call.Action == "inbox_resolve" {
			resolveIdx = i
			resolveCall = call
		}
		if executed[i].Kind == "submit_turn" {
			submitIdx = i
			submitCmd = &executed[i]
		}
	}
	if resolveIdx < 0 || submitIdx < 0 || resolveIdx >= submitIdx {
		t.Fatalf("expected inbox_resolve before submit_turn, got resolveIdx=%d submitIdx=%d cmds=%+v", resolveIdx, submitIdx, executed)
	}
	rawSubmit, _ := json.Marshal(submitCmd.Data)
	if !strings.Contains(string(rawSubmit), leadCurrent.ID.String()) ||
		!strings.Contains(string(rawSubmit), `"Regarding: Ship now?\nGo"`) ||
		!strings.Contains(string(rawSubmit), `"expected_revision":4`) {
		t.Fatalf("redirected submit_turn payload mismatch: %s", rawSubmit)
	}
	if !strings.Contains(string(resolveCall.Input), `"id":42`) {
		t.Fatalf("inbox_resolve call mismatch: %+v", resolveCall)
	}

	// Normal flow: when row.Session == charter.Session, resolve runs FIRST and plain option text goes to leadCurrent.
	currentRow := storedRow
	currentRow.Session = leadCurrent.ID
	executed = nil
	p.replyInboxOption(currentRow, "Go", "", nil)
	resolveIdx, submitIdx = -1, -1
	submitCmd = nil
	for i := range executed {
		if call, ok := executed[i].Data.(*protocol.NativeModuleCall); ok && call.Action == "inbox_resolve" {
			resolveIdx = i
		}
		if executed[i].Kind == "submit_turn" {
			submitIdx = i
			submitCmd = &executed[i]
		}
	}
	if resolveIdx < 0 || submitIdx < 0 || resolveIdx >= submitIdx || submitCmd == nil {
		t.Fatalf("normal flow did not resolve before submit: resolveIdx=%d submitIdx=%d", resolveIdx, submitIdx)
	}
	rawSubmit, _ = json.Marshal(submitCmd.Data)
	if !strings.Contains(string(rawSubmit), leadCurrent.ID.String()) || !strings.Contains(string(rawSubmit), `"text":"Go"`) {
		t.Fatalf("normal flow submit_turn payload mismatch: %s", rawSubmit)
	}
}

func TestStage3U3CharterWeekdaysTimezoneUncharteredOnlyTabPreservationAndScheduleError(t *testing.T) {
	projA := protocol.ProjectID{1}
	projB := protocol.ProjectID{2}
	s := screen{
		AvailableProjects: []projectRow{
			{Key: projA.String(), Name: "Atlas"},
			{Key: projB.String(), Name: "Beacon"},
		},
		Charters: []service.Charter{
			{Project: projA, Lead: service.LeadBot},
		},
	}
	// New charter project list shows ONLY unchartered projects (Beacon, not Atlas).
	opts := charterProjectSelectOptions(s, false)
	if len(opts) != 1 || opts[0].Value != projB.String() || opts[0].Label != "Beacon" {
		t.Fatalf("new charter project options = %+v, want only Beacon", opts)
	}
	// When all projects have charters, list is empty.
	s.Charters = append(s.Charters, service.Charter{Project: projB, Lead: service.LeadBot})
	if opts := charterProjectSelectOptions(s, false); len(opts) != 0 {
		t.Fatalf("expected empty project options when all chartered, got %+v", opts)
	}

	// New charter defaults timezone to local IANA zone and preserves timezone + custom weekdays round-trip.
	var dlg charterDialogState
	dlg.syncRequest(screen{
		CharterDialog: charterDialogRequest{seq: 1},
		AvailableProjects: []projectRow{
			{Key: projA.String(), Name: "Atlas"},
		},
	})
	if dlg.briefTimezone != localIANATimezone() {
		t.Fatalf("new charter default timezone = %q, want %q", dlg.briefTimezone, localIANATimezone())
	}
	// Custom weekday subset (Tue, Thu, Sat = [2, 4, 6]) and explicit timezone round-trip.
	editCharter := service.Charter{
		Project:       projA,
		Lead:          service.LeadBot,
		Autonomy:      service.AutonomyPropose,
		ScheduleError: "invalid timezone Mars/Olympus",
		Brief: service.BriefSchedule{
			Enabled:  true,
			Weekdays: []int{2, 4, 6},
			Hour:     8,
			Minute:   30,
			Timezone: "America/New_York",
		},
	}
	dlg.syncRequest(screen{
		CharterDialog: charterDialogRequest{seq: 2, project: projA},
		Charters:      []service.Charter{editCharter},
	})
	if dlg.briefTimezone != "America/New_York" || !slices.Equal(selectedWeekdays(dlg.briefDays), []int{2, 4, 6}) || dlg.scheduleError != editCharter.ScheduleError {
		t.Fatalf("charter dialog did not preserve timezone/weekdays/scheduleError: %+v", dlg)
	}
	// Turning brief off keeps timezone intact.
	dlg.briefDays = [7]bool{}
	brief := dlg.buildBrief()
	if brief.Enabled || brief.Timezone != "America/New_York" {
		t.Fatalf("disabled brief lost timezone: %+v", brief)
	}

	// ScheduleError renders visibly in charter dialog and briefScheduleLabel uses day tags without "·".
	cat := i18n.New(Locales)
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderCharterDialog(c.Key("dlg"), screen{
			CanWrite:      true,
			CharterDialog: charterDialogRequest{seq: 2, project: projA, section: settingsSchedule},
			Charters:      []service.Charter{editCharter},
			AvailableProjects: []projectRow{
				{Key: projA.String(), Name: "Atlas"},
			},
		}, screenActions{})
		label := briefScheduleLabel(c, editCharter.Brief)
		if strings.Contains(label, "·") || !strings.Contains(label, "Tue") || !strings.Contains(label, "Thu") || !strings.Contains(label, "Sat") {
			t.Errorf("unexpected briefScheduleLabel = %q", label)
		}
	}, 900, 760)
	tester.SetLocale("en")
	tester.Frame()
	if !tester.HasText("invalid timezone Mars/Olympus") {
		t.Fatal("Charter.ScheduleError was not rendered in charter dialog")
	}

	// Saving an edited charter for the currently open project keeps the current projectTab.
	store := service.NewStore(t.TempDir())
	saved, err := store.SaveCharter(service.Charter{Project: projA, Lead: service.LeadBot, Goal: "v1"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := &workbench{
		ctx:             t.Context(),
		active:          true,
		loaded:          true,
		visible:         func() bool { return true },
		store:           store,
		view:            viewProject,
		selectedProject: projA,
		projectTab:      projectTabReports,
		charters:        []service.Charter{saved},
		projection:      screen{CanWrite: true},
		services: view.Services{
			Async: func(fn func()) bool { fn(); return true },
			Post:  func(fn func(*ui.Context)) bool { fn(nil); return true },
		},
	}
	p.saveCharter(service.Charter{Project: projA, Lead: service.LeadBot, Goal: "v2"}, saved.Revision, nil)
	if p.projectTab != projectTabReports {
		t.Fatalf("saveCharter switched projectTab to %q, want %q", p.projectTab, projectTabReports)
	}
}

func TestStage3U4ReportsSourcesTriageDeletedLeadAndHeartbeat(t *testing.T) {
	cat := i18n.New(Locales)

	// 1. Expanded report shows summary ONCE and health uses Positive/Caution/Negative tones.
	if healthBadgeTone(service.HealthOnTrack) != kit.Positive ||
		healthBadgeTone(service.HealthAtRisk) != kit.Caution ||
		healthBadgeTone(service.HealthOffTrack) != kit.Negative {
		t.Fatal("unexpected healthBadgeTone mapping")
	}
	const reportSummary = "Unique latency summary line"
	rep := service.Report{
		ID:      1,
		Kind:    service.ReportKindBrief,
		Health:  service.HealthAtRisk,
		Summary: reportSummary,
		Done:    []string{"Added index"},
		Risks:   []string{"Pool saturation"},
	}
	reportTester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		st := ui.Local(c.Root(), projectReportsUIKey{}, func() projectReportsUIState {
			return projectReportsUIState{expanded: map[string]bool{}}
		})
		st.expanded[reportKey(rep)] = true
		ui.Column(c.Key("root")).Width(720).Height(500).Children(func() {
			renderProjectReports(c.Key("reports"), screen{ProjectReports: []service.Report{rep}}, screenActions{})
		})
	}, 740, 520)
	reportTester.SetLocale("en")
	reportTester.Frame()
	// The toggle header button has Label(reportSummary) plus one rendered text node;
	// verify no second summary text node appears inside the expanded body.
	headBtn, ok := reportTester.AccessByRole(ui.RoleButton, reportSummary)
	if !ok {
		t.Fatal("report header toggle button missing")
	}
	bodySummaries := 0
	for _, entry := range reportTester.AccessAll() {
		if entry.Name == reportSummary && entry.Role != ui.RoleButton && entry.Bounds.Y >= headBtn.Bounds.Y+headBtn.Bounds.H {
			bodySummaries++
		}
	}
	if bodySummaries != 0 {
		t.Fatalf("expanded report duplicated summary %d times below header", bodySummaries)
	}
	if !reportTester.HasText("Added index") || !reportTester.HasText("Pool saturation") {
		t.Fatal("expanded report body bullets did not render")
	}

	// 2. Sources dialog: delete asks confirmation (kit.Confirm) & dialog cannot close while busy.
	projA := protocol.ProjectID{1}
	src := service.ProjectSource{
		ID: "src-1", Project: projA, Kind: service.SourceKindGitHubRepo,
		Owner: "acme", Repo: "app", Enabled: true, IncludeIssues: true,
	}
	var srcState *sourcesDialogState
	srcTester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		srcState = sourcesUIOf(c)
		renderSourcesPane(c.Key("sources"), screen{
			CanWrite:       true,
			PageLifetime:   1,
			Sources:        []service.ProjectSource{src},
			ProjectSources: []service.ProjectSource{src},
		}, screenActions{
			DeleteProjectSource: func(protocol.ProjectID, string, uint64, func(error)) {
				t.Fatal("delete fired without confirmation")
			},
		}, projA)
	}, 900, 720)
	srcTester.SetLocale("en")
	srcTester.Frame()
	if srcState == nil {
		t.Fatal("sources pane did not render")
	}
	// Clicking Delete opens confirmation rather than deleting immediately.
	delBtn, ok := srcTester.AccessByRole(ui.RoleButton, cat.In("en", "assistant_source_delete"))
	if !ok {
		t.Fatal("delete source button missing")
	}
	srcTester.ClickAt(delBtn.Bounds.X+delBtn.Bounds.W/2, delBtn.Bounds.Y+delBtn.Bounds.H/2)
	srcTester.Frame()
	if !srcState.deleteAsk || srcState.deleteTarget.ID != src.ID {
		t.Fatalf("clicking Delete did not trigger confirmation state: ask=%v target=%+v", srcState.deleteAsk, srcState.deleteTarget)
	}

	// 3. Triage CI badge tone follows state.
	if ciStateTone("success") != kit.Positive || ciStateTone("pending") != kit.Caution || ciStateTone("failure") != kit.Negative {
		t.Fatal("unexpected ciStateTone mapping")
	}

	// 4. Deleted team/role lead shows localized "Lead removed" text, never raw team:<uuid>/role:<uuid>.
	p := &workbench{}
	for _, rawLead := range []string{"team:" + protocol.NewRoleID().String(), "role:" + protocol.NewRoleID().String()} {
		row := p.leadRecipientRow(rawLead)
		if row.nameKey != leadRemovedNameKey {
			t.Fatalf("deleted lead %q nameKey = %q, want %q", rawLead, row.nameKey, leadRemovedNameKey)
		}
		if strings.Contains(row.Name, "team:") || strings.Contains(row.Name, "role:") {
			t.Fatalf("deleted lead leaked raw ID: %q", row.Name)
		}
		if gotEn := cat.In("en", row.nameKey); gotEn != "Lead removed" {
			t.Fatalf("en lead removed = %q", gotEn)
		}
		if gotZh := cat.In("zh-CN", row.nameKey); gotZh != "负责人已移除" {
			t.Fatalf("zh-CN lead removed = %q", gotZh)
		}
	}

	// 5. Heartbeat off uses its own assistant_heartbeat_off locale key.
	if got := cat.In("en", "assistant_heartbeat_off"); got == "assistant_heartbeat_off" || got == "" {
		t.Fatalf("assistant_heartbeat_off missing in en: %q", got)
	}
	if got := cat.In("zh-CN", "assistant_heartbeat_off"); got == "assistant_heartbeat_off" || got == "" {
		t.Fatalf("assistant_heartbeat_off missing in zh-CN: %q", got)
	}
}

func TestStage3U5LocalesUnusedRemovedAndNoMiddleDot(t *testing.T) {
	deleted := []string{
		"assistant_no_messages",
		"assistant_task_brief",
		"assistant_task_finished_at",
		"assistant_task_none",
		"assistant_task_started_at",
		"assistant_task_times",
		"assistant_task_view",
		"assistant_unlinked",
	}
	for _, path := range []string{"locales/en.yml", "locales/zh-CN.yml"} {
		raw, err := Locales.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(raw)
		if strings.Contains(text, "·") {
			t.Fatalf("%s still contains a middle-dot character '·'", path)
		}
		for _, line := range strings.Split(text, "\n") {
			key, _, ok := strings.Cut(strings.TrimSpace(line), ":")
			if !ok {
				continue
			}
			key = strings.TrimSpace(key)
			if slices.Contains(deleted, key) {
				t.Fatalf("%s still contains deleted unused key %q", path, key)
			}
		}
	}

	cat := i18n.New(Locales)
	max5 := uint64(5)
	proj := protocol.ProjectID{1}
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		tags := standingGrantSummaryTags(c, protocol.StandingApproval{
			Scope:   protocol.StandingApprovalScope{Project: &proj},
			Uses:    2,
			MaxUses: &max5,
		}, 0)
		if len(tags) != 3 {
			t.Fatalf("expected 3 standing grant tags, got %v", tags)
		}
		for _, tag := range tags {
			if strings.Contains(tag, "·") {
				t.Fatalf("standing grant tag contains '·': %q", tag)
			}
		}
	}, 200, 100)
	tester.SetLocale("en")
	tester.Frame()
}

func TestStage3U5ButtonLabelsRenderVisibleTextOnce(t *testing.T) {
	cat := i18n.New(Locales)
	projA := protocol.ProjectID{1}
	countText := func(texts []string, want string) int {
		n := 0
		for _, txt := range texts {
			if txt == want {
				n++
			}
		}
		return n
	}

	// 1. Overview header buttons (owner-digest, setup-lead) and the empty state, which has no setup button:
	// Each button exposes 1 accessible label + 1 rendered ui.Text child (total 2 in Texts()).
	// Blank kit.Primary without children produces 1; duplicated kit.Secondary.Children produces 3.
	ovActions := screenActions{
		OpenDigestDialog:  func() {},
		OpenCharterDialog: func(protocol.ProjectID) {},
	}
	ovHeader := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderOverviewHeader(c.Key("ov-head"), screen{
			CanWrite:          true,
			AvailableProjects: []projectRow{{Key: projA.String(), Name: "Atlas"}},
		}, ovActions)
	}, 800, 120)
	ovHeader.SetLocale("en")
	ovHeader.Frame()
	if _, ok := ovHeader.AccessByRole(ui.RoleButton, cat.In("en", "assistant_digest_settings")); !ok {
		t.Fatalf("no owner-digest settings button in %q", ovHeader.Texts())
	}
	if got := countText(ovHeader.Texts(), cat.In("en", "assistant_digest_settings")); got > 1 {
		t.Fatalf("owner-digest label occurrences = %d, want an icon button without visible text", got)
	}
	// Setting up a lead lives in the empty state and project settings, not the header.
	if got := countText(ovHeader.Texts(), cat.In("en", "assistant_project_lead_setup")); got != 0 {
		t.Fatalf("setup-lead label occurrences in the header = %d, want 0", got)
	}

	ovEmpty := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Column(c.Key("root")).Width(720).Height(420).Children(func() {
			renderOverviewView(c.Key("ov"), screen{
				CanWrite:          true,
				AvailableProjects: []projectRow{{Key: projA.String(), Name: "Atlas"}},
			}, ovActions)
		})
	}, 760, 440)
	ovEmpty.SetLocale("en")
	ovEmpty.Frame()
	if got := countText(ovEmpty.Texts(), cat.In("en", "assistant_project_lead_setup")); got != 0 {
		t.Fatalf("the empty overview still offers lead setup %d times; projects are led in the default mode", got)
	}

	// 2. Sources dialog "Add source" primary button.
	srcTester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderSourcesPane(c.Key("sources"), screen{
			CanWrite:     true,
			PageLifetime: 1,
		}, screenActions{}, projA)
	}, 900, 720)
	srcTester.SetLocale("en")
	srcTester.Frame()
	if got := countText(srcTester.Texts(), cat.In("en", "assistant_source_add")); got != 2 {
		t.Fatalf("sources add primary button occurrences = %d, want 2 (1 accessible label + 1 visible text)", got)
	}

	// 3. Triage empty-state "Configure sources" primary button.
	triageTester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Column(c.Key("root")).Width(720).Height(420).Children(func() {
			renderProjectTriage(c.Key("triage"), screen{
				CanWrite:        true,
				SelectedProject: projA,
			}, screenActions{OpenSourcesDialog: func(protocol.ProjectID) {}})
		})
	}, 760, 440)
	triageTester.SetLocale("en")
	triageTester.Frame()
	if got := countText(triageTester.Texts(), cat.In("en", "assistant_sources_configure")); got != 2 {
		t.Fatalf("triage setup-sources primary button occurrences = %d, want 2 (1 accessible label + 1 visible text)", got)
	}

	// 4. End meeting is an icon button: its label is accessible, not drawn.
	endTester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderEndMeetingButton(c, screen{
			ShowEndMeeting: true,
			CanEndMeeting:  true,
			Session:        protocol.SessionID{1},
			Identity:       recipientRow{Key: sailry},
		}, screenActions{EndMeeting: func(protocol.SessionID, string, func(error)) {}})
	}, 320, 80)
	endTester.SetLocale("en")
	endTester.Frame()
	if got := countText(endTester.Texts(), cat.In("en", "assistant_end_meeting")); got != 1 {
		t.Fatalf("end-meeting button occurrences = %d, want 1 accessible label", got)
	}
}

func TestReviewFix3DecisionOptionRedirectNoLeadErrorAndResolveFirst(t *testing.T) {
	cat := i18n.New(Locales)
	node := protocol.NodeID{1}
	projA := protocol.ProjectID{2}
	teamA := protocol.NewRoleID()
	teamB := protocol.NewRoleID()

	retiredLead := view.Session{
		ID: protocol.SessionID{20}, Revision: 3, CreationOrder: 1,
		Association: &view.ConversationAssociation{
			Namespace: assistantNamespace, Kind: view.ProjectLeadAssociationKind, ID: "project:" + projA.String(),
		},
	}
	retiredLead.Roles.Execution = protocol.ConversationExecutionTeam
	retiredLead.Roles.Team = &protocol.TeamReference{ID: protocol.TeamID(teamA)}

	newLead := view.Session{
		ID: protocol.SessionID{21}, Revision: 9, CreationOrder: 5,
		Association: &view.ConversationAssociation{
			Namespace: assistantNamespace, Kind: view.ProjectLeadAssociationKind, ID: "project:" + projA.String(),
		},
	}
	newLead.Roles.Execution = protocol.ConversationExecutionTeam
	newLead.Roles.Team = &protocol.TeamReference{ID: protocol.TeamID(teamB)}

	snap := testprotocol.Snapshot{
		Projects: []protocol.Project{{ID: projA, Name: "Atlas"}},
		Sessions: []view.Session{retiredLead, newLead},
	}
	snap.Teams = slices.Grow(snap.Teams, 2)[:2]
	snap.Teams[0].ID, snap.Teams[0].Name = protocol.TeamID(teamA), "Team A"
	snap.Teams[1].ID, snap.Teams[1].Name = protocol.TeamID(teamB), "Team B"

	var executed []protocol.Command
	failResolve := false
	failSubmit := false
	services := view.Services{
		Node:      node,
		Connected: func() bool { return true },
		Snapshot:  func(protocol.NodeID) (*testprotocol.Snapshot, bool) { return &snap, true },
		Prepare:   func(cmd protocol.Command) protocol.Request { return protocol.Request{Target: node, Command: cmd} },
		Async:     func(fn func()) bool { fn(); return true },
		Post:      func(fn func(*ui.Context)) bool { fn(nil); return true },
		Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
			executed = append(executed, req.Command)
			if call, ok := req.Command.Data.(*protocol.NativeModuleCall); ok && call.Action == "inbox_resolve" && failResolve {
				return protocol.Output{}, errors.New("resolve rejected")
			}
			if req.Command.Kind == "submit_turn" && failSubmit {
				return protocol.Output{}, errors.New("submit rejected")
			}
			if req.Command.Kind == protocol.CallNativeModule {
				return protocol.Output{
					Kind: "native_module",
					Data: &protocol.NativeModuleResult{Output: json.RawMessage(`{"id":77,"state":"resolved"}`)},
				}, nil
			}
			return protocol.Output{}, nil
		},
	}

	makeWB := func(charters []service.Charter) *workbench {
		wb := &workbench{
			ctx:           t.Context(),
			active:        true,
			visible:       func() bool { return true },
			loaded:        true,
			view:          viewInbox,
			store:         service.NewStore(t.TempDir()),
			conversations: make(map[service.Scope]view.Conversation),
			services:      services,
			charters:      charters,
			inbox: []service.InboxItem{
				{ID: 77, Kind: service.InboxDecision, Project: projA, Session: retiredLead.ID, Title: "Rotate API key?", Options: []string{"Yes", "Later"}, State: service.InboxOpen},
			},
		}
		wb.data = readCatalog(services, nil)
		wb.projectScreen()
		return wb
	}

	// 1. After lead change (teamA -> teamB), clicking an option via inbox UI in both en and zh-CN
	// redirects to newLead (NOT retiredLead) with localized question context, resolving first.
	for _, tc := range []struct {
		locale   string
		wantText string
	}{
		{"en", "Regarding: Rotate API key?\nYes"},
		{"zh-CN", "关于：Rotate API key?\nYes"},
	} {
		t.Run("redirect_"+tc.locale, func(t *testing.T) {
			wb := makeWB([]service.Charter{{
				Project:              projA,
				Lead:                 "team:" + teamB.String(),
				Session:              newLead.ID,
				RetiredSessions:      []protocol.SessionID{retiredLead.ID},
				LeadMinCreationOrder: 2,
			}})
			executed = nil
			failResolve, failSubmit = false, false
			tester := ui.NewTester(func(c *ui.Context) {
				i18n.Bind(c, cat)
				theme.Apply(c, "", theme.Light)
				ui.Column(c.Key("root")).Width(900).Height(600).Children(func() {
					renderInboxView(c.Key("inbox"), wb.projection, screenActions{
						ReplyInboxOption: wb.replyInboxOption,
					})
				})
			}, 920, 620)
			tester.SetLocale(tc.locale)
			tester.Frame()
			btn, ok := tester.AccessByRole(ui.RoleButton, "Yes")
			if !ok {
				t.Fatal("decision option button Yes not rendered")
			}
			tester.ClickAt(btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2)
			tester.Frame()

			resolveIdx, submitIdx := -1, -1
			var submitData any
			for i, cmd := range executed {
				if call, ok := cmd.Data.(*protocol.NativeModuleCall); ok && call.Action == "inbox_resolve" {
					resolveIdx = i
				}
				if cmd.Kind == "submit_turn" {
					submitIdx = i
					submitData = cmd.Data
				}
			}
			if resolveIdx < 0 || submitIdx < 0 || resolveIdx >= submitIdx {
				t.Fatalf("expected inbox_resolve before submit_turn, got %+v", executed)
			}
			raw, _ := json.Marshal(submitData)
			wantEncoded, _ := json.Marshal(tc.wantText)
			if !strings.Contains(string(raw), newLead.ID.String()) || strings.Contains(string(raw), retiredLead.ID.String()) {
				t.Fatalf("submit_turn targeted wrong session: %s", raw)
			}
			if !strings.Contains(string(raw), string(wantEncoded)) || strings.Contains(tc.wantText, "·") {
				t.Fatalf("submit_turn text mismatch: got %s want %s", raw, wantEncoded)
			}
		})
	}

	// 2. When project charter is unbound (no active new lead session) or deleted, clicking an option
	// does NOT send to retiredLead and does NOT resolve, reporting a clear error toast instead.
	for _, tc := range []struct {
		name     string
		charters []service.Charter
	}{
		{"deleted_charter", nil},
		{"unbound_new_lead", []service.Charter{{
			Project:              projA,
			Lead:                 "team:" + teamB.String(),
			Session:              protocol.SessionID{},
			RetiredSessions:      []protocol.SessionID{retiredLead.ID},
			LeadMinCreationOrder: 10, // newer than newLead (5), so no current lead session exists yet
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wb := makeWB(tc.charters)
			executed = nil
			var uiState *taskBoardUI
			tester := ui.NewTester(func(c *ui.Context) {
				i18n.Bind(c, cat)
				theme.Apply(c, "", theme.Light)
				uiState = taskUIOf(c)
				ui.Column(c.Key("root")).Width(900).Height(600).Children(func() {
					renderInboxView(c.Key("inbox"), wb.projection, screenActions{
						ReplyInboxOption: wb.replyInboxOption,
					})
				})
			}, 920, 620)
			tester.SetLocale("en")
			tester.Frame()
			btn, ok := tester.AccessByRole(ui.RoleButton, "Yes")
			if !ok {
				t.Fatal("decision option button Yes not rendered")
			}
			tester.ClickAt(btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2)
			tester.Frame()
			if len(executed) != 0 {
				t.Fatalf("expected 0 Node commands when no active lead session exists, got %+v", executed)
			}
			wantToast := cat.In("en", "assistant_inbox_decision_unavailable")
			if uiState == nil || len(uiState.toasts) == 0 || uiState.toasts[0].outcome != kit.Failed || uiState.toasts[0].text != wantToast {
				t.Fatalf("expected error toast %q, got %+v", wantToast, uiState)
			}
		})
	}

	// 3. If submit_turn fails after inbox_resolve succeeds, error toast is queued cleanly.
	wb := makeWB([]service.Charter{{
		Project: projA,
		Lead:    "team:" + teamB.String(),
		Session: newLead.ID,
	}})
	executed = nil
	failResolve, failSubmit = false, true
	var gotErr error
	wb.replyInboxOption(wb.projection.Inbox[0], "Yes", "", func(err error) { gotErr = err })
	if gotErr == nil || !strings.Contains(gotErr.Error(), "submit rejected") {
		t.Fatalf("expected submit error callback, got %v", gotErr)
	}
}

func TestReviewFix4LegacyTeamAndRoleChatsHideNewChatHeader(t *testing.T) {
	node := protocol.NodeID{1}
	var teamDraft, roleDraft view.ConversationDraft
	teamDraft.Team[0] = 4
	roleDraft.Role[0] = 5
	teamKey := "team:" + teamDraft.Team.String()
	roleKey := "role:" + roleDraft.Role.String()
	group := service.Group{ID: "009dc909904e4f93959d514e03e56228", Name: "Weekly Sync"}
	groupKey := group.Key()

	teamSess := assignmentParent(10, teamKey, nil)
	teamSess.Roles.Team = &protocol.TeamReference{ID: teamDraft.Team}
	roleSess := assignmentParent(11, roleKey, nil)
	roleSess.Roles.Profiles = slices.Grow(roleSess.Roles.Profiles, 1)[:1]
	roleSess.Roles.Profiles[0].ID = roleDraft.Role

	snap := testprotocol.Snapshot{
		Sessions: []view.Session{teamSess, roleSess},
	}
	snap.Teams = slices.Grow(snap.Teams, 1)[:1]
	snap.Teams[0].ID, snap.Teams[0].Name = teamDraft.Team, "Core Team"
	snap.Roles = slices.Grow(snap.Roles, 1)[:1]
	snap.Roles[0].ID, snap.Roles[0].Name = roleDraft.Role, "Reviewer"

	var selected protocol.SessionID
	headerCalls := 0
	var lastSpec view.ConversationSpec
	services := view.Services{
		Node:      node,
		Connected: func() bool { return true },
		Snapshot:  func(protocol.NodeID) (*testprotocol.Snapshot, bool) { return &snap, true },
		MountConversation: func(spec view.ConversationSpec) view.Conversation {
			lastSpec = spec
			return view.Conversation{
				Render: func(*ui.Context) {}, Close: func() {},
				Header: func(c *ui.Context, _ string) {
					headerCalls++
					kit.Secondary(c.Key("new-chat"), "New chat")
				},
				SelectedSession: func() protocol.SessionID { return selected },
				FocusSession: func(id protocol.SessionID) bool {
					selected = id
					return true
				},
			}
		},
	}
	wb := &workbench{
		ctx:           t.Context(),
		active:        true,
		visible:       func() bool { return true },
		loaded:        true,
		store:         service.NewStore(t.TempDir()),
		groups:        []service.Group{group},
		conversations: make(map[service.Scope]view.Conversation),
		services:      services,
	}
	wb.data = readCatalog(services, nil, group)

	cat := i18n.New(Locales)
	renderHeader := func() *ui.Tester {
		headerCalls = 0
		tester := ui.NewTester(func(c *ui.Context) {
			i18n.Bind(c, cat)
			theme.Apply(c, "", theme.Light)
			wb.renderChatHeaderActions(c, wb.scope(), screenActions{})
		}, 400, 80)
		tester.SetLocale("en")
		tester.Frame()
		return tester
	}

	// Legacy team & role sessions opened by ID hide the New chat header action.
	for _, tc := range []struct {
		name string
		sess view.Session
	}{
		{"legacy_team", teamSess},
		{"legacy_role", roleSess},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wb.openSession(node, tc.sess.ID)
			wb.projectScreen()
			if !wb.projection.HideNewChat {
				t.Fatalf("%s: expected HideNewChat=true", tc.name)
			}
			tester := renderHeader()
			if headerCalls != 0 {
				t.Fatalf("%s: conversation header rendered %d times, want 0", tc.name, headerCalls)
			}
			if _, ok := tester.AccessByRole(ui.RoleButton, "New chat"); ok {
				t.Fatalf("%s: New chat button must be hidden", tc.name)
			}
			// Existing legacy session remains replyable, but an unsent draft cannot create a new session.
			if !lastSpec.CanSend() {
				t.Fatalf("%s: existing legacy session should remain replyable", tc.name)
			}
			selected = protocol.SessionID{}
			if lastSpec.CanSend() {
				t.Fatalf("%s: draft state must not allow creating a new team/role session", tc.name)
			}
		})
	}

	// Bot and named group chat keep the New chat header action enabled.
	for _, target := range []string{sailry, groupKey} {
		wb.selectRecipient(target)
		wb.projectScreen()
		if wb.projection.HideNewChat {
			t.Fatalf("%s: expected HideNewChat=false", target)
		}
		tester := renderHeader()
		if headerCalls == 0 {
			t.Fatalf("%s: conversation header was not rendered", target)
		}
		if _, ok := tester.AccessByRole(ui.RoleButton, "New chat"); !ok {
			t.Fatalf("%s: New chat button missing", target)
		}
	}
}

func TestReviewPolishMinutesSwitchAndLocaleParity(t *testing.T) {
	cat := i18n.New(Locales)

	// 2. Meeting minutes proposed todos use Kit SwitchRow (RoleSwitch), zero native RoleCheckBox.
	minutesEntry := service.MeetingMinutes{
		ID:      1,
		Title:   "Sprint Sync",
		Summary: "Agreed on two follow-ups.",
		State:   service.MeetingMinutesPending,
		Todos: []service.ProposedTodo{
			{ID: 1, Title: "Harden auth", Description: "Add rate limiting"},
			{ID: 2, Title: "Cache builds"},
		},
	}
	minTester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Column(c.Key("root")).Width(360).Height(600).Children(func() {
			renderInspectorMinutes(c.Key("min"), screen{
				CanWrite:       true,
				SessionMinutes: []service.MeetingMinutes{minutesEntry},
			}, screenActions{
				ConfirmMinutes: func(uint64, []uint64, protocol.ProjectID, func(error)) {},
			})
		})
	}, 380, 620)
	minTester.SetLocale("en")
	minTester.Frame()
	for _, entry := range minTester.AccessAll() {
		if entry.Role == ui.RoleCheckBox {
			t.Fatalf("minutes panel still rendered a native checkbox: %+v", entry)
		}
	}
	sw, ok := minTester.AccessByRole(ui.RoleSwitch, "Cache builds")
	if !ok {
		t.Fatal("minutes panel did not render Kit SwitchRow for proposed todo")
	}
	minTester.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	minTester.Frame()
	wantOne := cat.In("en", "assistant_minutes_create_todos", "count", "1")
	if _, ok := minTester.AccessByRole(ui.RoleButton, wantOne); !ok {
		t.Fatalf("toggling SwitchRow did not update confirm button to %q", wantOne)
	}

	// 3. Locale parity: en.yml and zh-CN.yml have 100% identical key sets and zero '·'.
	readKeys := func(path string) []string {
		raw, err := Locales.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if strings.Contains(string(raw), "·") {
			t.Fatalf("%s contains '·'", path)
		}
		var keys []string
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, _, ok := strings.Cut(line, ":")
			if ok {
				keys = append(keys, strings.TrimSpace(k))
			}
		}
		slices.Sort(keys)
		return keys
	}
	enKeys := readKeys("locales/en.yml")
	zhKeys := readKeys("locales/zh-CN.yml")
	if !slices.Equal(enKeys, zhKeys) {
		t.Fatalf("locale key sets differ: en=%d zh-CN=%d", len(enKeys), len(zhKeys))
	}
}
