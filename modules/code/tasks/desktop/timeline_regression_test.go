package desktop

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	sdkproto "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestTimelineLateSubmissionAfterOwnerDecision(t *testing.T) {
	for _, status := range []service.Status{service.InProgress, service.Todo} {
		t.Run(string(status), func(t *testing.T) {
			store := service.NewStore(t.TempDir())
			node := protocol.NodeID{1}
			work := protocol.ProjectTaskWork{
				ID: protocol.RequestID{1}, Project: protocol.ProjectID{2}, Session: new(protocol.SessionID{3}),
				Role: &protocol.RoleReference{ID: [16]byte{4}, Revision: 1}, Title: "Verify results", Message: "Check the tests",
				State: protocol.ProjectTaskWorkInProgress, Revision: 1, CreatedAt: 100, UpdatedAt: 110,
			}
			if _, _, _, err := store.ImportNodeWorkDetailed(node, work); err != nil {
				t.Fatal(err)
			}
			work.Revision++
			work.UpdatedAt++
			work.State, work.Detail = protocol.ProjectTaskWorkSubmitted, "Initial delivery"
			_, item, effect, err := store.ImportNodeWorkDetailed(node, work)
			if err != nil || !effect.AppliedDelivery || item.Status != service.InReview {
				t.Fatalf("initial submission: status=%s effect=%+v err=%v", item.Status, effect, err)
			}
			if status == service.Todo {
				if item, err = store.Accept(item.ID, item.Revision, "Verified"); err == nil {
					item, err = store.Move(item.ID, item.Revision, status)
				}
			} else {
				item, err = store.Return(item.ID, item.Revision, "Revise the tests")
			}
			if err != nil {
				t.Fatal(err)
			}
			work.Revision++
			work.UpdatedAt++
			work.Detail = "Late report from prior run"
			_, after, effect, err := store.ImportNodeWorkDetailed(node, work)
			if err != nil || after.Status != status || after.Delivery != item.Delivery || effect.AppliedDelivery || effect.AppliedLateDelivery {
				t.Fatalf("late submission: status=%s delivery=%q effect=%+v err=%v", after.Status, after.Delivery, effect, err)
			}
			records, err := store.History(item.ID)
			if err != nil || len(records) < 3 {
				t.Fatalf("history: %v, %v", records, err)
			}
			cat := i18n.New(Locales)
			tt := ui.NewTester(func() {
				c := ui.Current()
				i18n.Bind(c, cat)
				theme.Apply(c, "", theme.Dark)
				ui.Dynamic(func() {
					pal := theme.Of(c)
					for _, rec := range records {
						if rec.WorkState != protocol.ProjectTaskWorkSubmitted {
							continue
						}
						icon, tone := taskRecordVisual(pal, rec)
						if rec.Text == work.Detail && (icon != icons.Terminal || tone != pal.MutedForeground) {
							t.Error("late report must have a neutral execution marker")
						}
						if rec.Text == "Initial delivery" && (icon != icons.Check || tone != pal.Success) {
							t.Error("applied delivery lost its success marker")
						}
					}
					renderTaskActivity(c, nil, records, (*taskLinkRouter)(nil).markdownProps(c, protocol.NodeID{}))
				})
			}, 460, 900)
			t.Cleanup(tt.Close)
			tt.SetLocale("en")
			tt.Frame()
			texts := tt.Texts()
			last := -1
			for _, want := range []string{"Submission received", work.Detail, "Moved to In review", "Initial delivery"} {
				idx := slices.Index(texts, want)
				if idx <= last {
					t.Fatalf("missing or out of order %q: %v", want, texts)
				}
				last = idx
			}
			if !tt.HasText(kit.FormatTimestampMs(work.UpdatedAt)) || tt.HasText("Delivered") {
				t.Fatalf("unexpected submission timestamp or delivery claim: %v", texts)
			}
		})
	}
}

func TestTimelineStartIntentAndOwnerLabels(t *testing.T) {
	store := service.NewStore(t.TempDir())
	draft := service.Draft{Node: protocol.NodeID{1}, Project: protocol.ProjectID{2}, Title: "Check start", Owner: "role:first"}
	item, err := store.Create(draft)
	if err != nil {
		t.Fatal(err)
	}
	if item, err = store.MoveOwned(item.ID, item.Revision, service.Todo, "role:second"); err != nil {
		t.Fatal(err)
	}
	if item, err = store.MoveOwned(item.ID, item.Revision, service.Todo, ""); err != nil {
		t.Fatal(err)
	}
	work := protocol.RequestID{5}
	role := &protocol.RoleReference{ID: [16]byte{6}, Revision: 1}
	draft.Owner = "role:" + role.ID.String()
	req := protocol.NewRequest(draft.Node, protocol.Command{Kind: "start_project_task", Data: &protocol.StartProjectTaskInput{
		Task: &work, Project: draft.Project, Message: "Check the tests", Role: role,
	}})
	if _, err := store.BeginStart(item.ID, item.Revision, draft, work, req); err != nil {
		t.Fatal(err)
	}
	records, err := store.History(item.ID)
	if err != nil || len(records) != 4 {
		t.Fatalf("history: %v, %v", records, err)
	}
	cat := i18n.New(Locales)
	for _, tc := range []struct {
		locale, assigned, cleared, requested, started, moved string
	}{
		{"en", "Assigned to role:second", "Assignee cleared", "Run requested", "Run started", "Moved to To do"},
		{"zh-CN", "负责人变更为 role:second", "已清除负责人", "已请求启动", "开始执行", "移至「待办」"},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			var confirmedStart string
			tt := ui.NewTester(func() {
				c := ui.Current()
				i18n.Bind(c, cat)
				theme.Apply(c, "", theme.Dark)
				ui.Dynamic(func() {
					renderTaskActivity(c, nil, records, (*taskLinkRouter)(nil).markdownProps(c, protocol.NodeID{}))
				})
				ui.Dynamic(func() {
					confirmedStart = taskRecordTitle(c, service.TaskRecord{Kind: service.RecordExecutionEvent, State: service.ExecutionStarted}, nil)
				})
			}, 460, 800)
			t.Cleanup(tt.Close)
			tt.SetLocale(tc.locale)
			tt.Frame()
			if confirmedStart != tc.started {
				t.Errorf("confirmed start = %q, want %q", confirmedStart, tc.started)
			}
			for _, want := range []string{tc.assigned, tc.cleared, tc.requested} {
				if !tt.HasText(want) {
					t.Errorf("missing %q: %v", want, tt.Texts())
				}
			}
			if tt.HasText(tc.started) || tt.HasText(tc.moved) {
				t.Errorf("timeline claims a start or column move: %v", tt.Texts())
			}
		})
	}
}

func TestTimelineCollapsibleLongNote(t *testing.T) {
	records := []service.TaskRecord{
		{
			Kind:   service.RecordMoved,
			Status: service.InReview,
			At:     1000,
			Text:   "[#T-9 审查](sailry-session://abc) **重点**\nSecond line hidden until expanded\nThird line details",
		},
	}
	cat := i18n.New(Locales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		ui.Dynamic(func() {
			renderTaskActivity(c, nil, records, (*taskLinkRouter)(nil).markdownProps(c, protocol.NodeID{}))
		})
	}, 460, 600)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText("#T-9 审查 重点") {
		t.Fatalf("expected cleaned collapsed preview line: %v", tt.Texts())
	}
	if tt.HasText("Second line hidden until expanded") {
		t.Fatalf("long multi-line note should start collapsed: %v", tt.Texts())
	}
	btn, ok := tt.AccessByRole(ui.RoleButton, "#T-9 审查 重点")
	if !ok {
		t.Fatalf("missing collapse toggle button: %v", tt.Texts())
	}
	tt.ClickAt(btn.Bounds.Center())
	tt.Frame()
	if !tt.HasText("Second line hidden until expanded") {
		t.Fatalf("clicking toggle should expand note body: %v", tt.Texts())
	}
}

func TestArtifactSchemeParsingAndOpenDispatch(t *testing.T) {
	sid := protocol.SessionID{5, 6, 7}
	aid := protocol.ArtifactID{9, 8, 7}
	raw := "sailry-artifact://" + sid.String() + "/" + aid.String()
	gotSID, gotAID, ok := parseArtifactLinkTarget(raw)
	if !ok || gotSID != sid || gotAID != aid {
		t.Fatalf("parseArtifactLinkTarget(%q) = (%v, %v, %v)", raw, gotSID, gotAID, ok)
	}
	if _, _, bad := parseArtifactLinkTarget("sailry-artifact://not-a-uuid/bad"); bad {
		t.Fatal("invalid artifact URL should not parse")
	}

	var openedNode protocol.NodeID
	var openedSession protocol.SessionID
	var openedArtifact protocol.ArtifactID
	bv := newBoardView()
	nodeID := protocol.NodeID{4}
	bv.mu.Lock()
	bv.services.Node = nodeID
	bv.services.OpenArtifact = func(n protocol.NodeID, s protocol.SessionID, a protocol.ArtifactID, _ string) bool {
		openedNode, openedSession, openedArtifact = n, s, a
		return true
	}
	bv.mu.Unlock()
	router := newTaskLinkRouter(bv)
	props := router.markdownProps(nil, nodeID)
	icon, _, _, matched := props.DecorateLink(raw)
	if !matched || icon != icons.FileText {
		t.Fatalf("expected FileText decoration for sailry-artifact, got matched=%v icon=%v", matched, icon)
	}
	props.OnLink(raw)
	if openedNode != nodeID || openedSession != sid || openedArtifact != aid {
		t.Fatalf("OpenArtifact received (%v, %v, %v), want (%v, %v, %v)", openedNode, openedSession, openedArtifact, nodeID, sid, aid)
	}
}

func TestTaskDetailCollapsibleMarkdownAndShortStaysExpanded(t *testing.T) {
	shortText := "Short summary line"
	longText := "Lead conclusion line\nLine two\nLine three\nLine four\nHidden fifth detail line"
	tableText := "Summary\n| Col A | Col B |\n| --- | --- |\n| 1 | 2 |"
	if shouldCollapseTaskMarkdown(shortText, 220) {
		t.Fatal("short text should not collapse")
	}
	if !shouldCollapseTaskMarkdown(longText, 260) {
		t.Fatal("multi-line text (>4 lines) should collapse")
	}
	if !shouldCollapseTaskMarkdown(tableText, 260) {
		t.Fatal("markdown table should collapse")
	}

	cat := i18n.New(Locales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		mdProps := (*taskLinkRouter)(nil).markdownProps(c, protocol.NodeID{})
		ui.Column().Key("root").Style(style.Width(style.Fill)).Children(func() {
			ui.Dynamic(func() {
				renderCollapsibleTaskMarkdown(c, "short", shortText, 220, mdProps)
				renderCollapsibleTaskMarkdown(c, "long", longText, 260, mdProps)
			})
		})
	}, 480, 600)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()

	if !tt.HasText("Short summary line") {
		t.Fatalf("short markdown should render expanded: %v", tt.Texts())
	}
	if !tt.HasText("Lead conclusion line") {
		t.Fatalf("long markdown missing preview header: %v", tt.Texts())
	}
	if tt.HasText("Hidden fifth detail line") {
		t.Fatalf("long markdown should start collapsed: %v", tt.Texts())
	}
	btn, ok := tt.AccessByRole(ui.RoleButton, "Lead conclusion line")
	if !ok {
		t.Fatalf("missing collapse toggle button for long markdown: %v", tt.Texts())
	}
	tt.ClickAt(btn.Bounds.Center())
	tt.Frame()
	if !tt.HasText("Hidden fifth detail line") {
		t.Fatalf("clicking toggle should expand long markdown body: %v", tt.Texts())
	}
}

func TestEmbeddedSessionPanelMountsPureReadOnly(t *testing.T) {
	nodeID := protocol.NodeID{8}
	sessID := protocol.SessionID{9}
	var gotSpec view.ConversationSpec
	var openedTab view.PanelTabSpec
	bv := newBoardView()
	bv.attachSlotContext(view.Services{
		Node: nodeID,
		Snapshot: func(n protocol.NodeID) (*sdkproto.Snapshot, bool) {
			if n != nodeID {
				return nil, false
			}
			return &sdkproto.Snapshot{
				Node: nodeID,
				Sessions: []protocol.Session{{
					ID: sessID,
					Config: protocol.SessionConfig{
						Model:      "claude-sonnet",
						Mode:       protocol.WorkModeFlagship,
						Permission: protocol.PermissionSmart,
					},
				}},
			}, true
		},
		MountConversation: func(spec view.ConversationSpec) view.Conversation {
			gotSpec = spec
			return view.Conversation{
				Render: func(c *ui.Context) {
					ui.Text("Read-only transcript body").Key("transcript")
				},
			}
		},
		OpenPanelTab: func(spec view.PanelTabSpec) bool {
			openedTab = spec
			return true
		},
		OpenSession: func(protocol.NodeID, protocol.SessionID) {},
	}, nil)

	router := newTaskLinkRouter(bv)
	router.openSession(nodeID, sessID)
	if !gotSpec.ReadOnly || !gotSpec.HideTurnMenus || !gotSpec.HideNewSession || !gotSpec.HideHistory || gotSpec.CanSend != nil {
		t.Fatalf("embedded task session must mount pure ReadOnly without composer or turn menus: %+v", gotSpec)
	}
	if openedTab.Render == nil {
		t.Fatal("openSession did not open embedded panel tab")
	}

	cat := i18n.New(Locales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		openedTab.Render(c)
	}, 520, 400)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()

	if !tt.HasText("Read-only transcript body") {
		t.Fatalf("embedded read-only session panel missing transcript body: %v", tt.Texts())
	}
	for _, unwanted := range []string{"claude-sonnet", "Collaborate", "Smart permissions"} {
		if tt.HasText(unwanted) {
			t.Fatalf("embedded read-only session panel should not render meta pill %q: %v", unwanted, tt.Texts())
		}
	}
}
