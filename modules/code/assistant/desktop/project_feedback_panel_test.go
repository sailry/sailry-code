package desktop

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestProjectFeedbackOpensInRightPanelAndRendersUnifiedDetail(t *testing.T) {
	node := protocol.NodeID{7}
	proj := protocol.ProjectID{9}
	groupKey := "team:dev"

	var openedTabs []view.PanelTabSpec
	var detailCalls, handoffCalls, dismissCalls int
	var gotHandoffProject protocol.ProjectID
	var gotHandoffID uint64

	detailResp := triageDetailPayload{
		Detail: service.TriageDetail{
			ItemID:       42,
			Live:         true,
			BodyMarkdown: "Full Sentry error message with complete context.",
			Facts: []service.TriageDetailFact{
				{Label: "Environment", Value: "production", Tone: service.TriageDetailToneCaution},
				{Label: "Events", Value: "41", Tone: service.TriageDetailToneNegative},
			},
			Sections: []service.TriageDetailSection{
				{
					ID:    "stacktrace",
					Kind:  service.TriageDetailSectionCode,
					Title: "Stacktrace",
					Frames: []service.TriageStackFrame{
						{Function: "(*Control).Record", Location: "telemetry/control.go:118", ContextLine: "return c.record(err)", InApp: true, Culprit: true},
					},
				},
				{
					ID:    "tags",
					Kind:  service.TriageDetailSectionKV,
					Title: "Tags",
					Items: []service.TriageDetailKV{{Key: "logger", Value: "sailry", Mono: true}},
				},
				{
					ID:    "breadcrumbs",
					Kind:  service.TriageDetailSectionTimeline,
					Title: "Breadcrumbs",
					Events: []service.TriageDetailEvent{
						{Time: "11:29:58", Kind: "http", Title: "POST /v1/messages", Body: "503 Service Unavailable"},
					},
				},
			},
		},
	}

	var wb *workbench
	wb = &workbench{
		ctx:      context.Background(),
		view:     viewRecipient,
		selected: groupKey,
		active:   true,
		loaded:   true,
		data: catalog{
			connected: true,
			projects:  []projectEntry{{id: proj, Name: "sailry-go"}},
		},
		charters: []service.Charter{{Project: proj, Lead: groupKey}},
		triage: []service.TriageItem{
			{
				ID:          42,
				Project:     proj,
				Title:       "agent.model_request:unavailable",
				Summary:     "Short truncated summary",
				Status:      service.TriageOpen,
				Ref:         protocol.ExternalRef{Provider: "sentry", Kind: "issue", ID: "5544", Key: "SAILRY-HARNESS-87", URL: "https://sentry.io/issues/5544/"},
				FirstSeenAt: 1700000000000,
				UpdatedAt:   1700000000000,
			},
		},
		projection: screen{CanWrite: true},
		services: view.Services{
			Node:      node,
			Connected: func() bool { return true },
			Async:     func(fn func()) bool { fn(); return true },
			Post:      func(fn func(*ui.Context)) bool { fn(nil); return true },
			Prepare:   func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(node, cmd) },
			OpenPanelTab: func(spec view.PanelTabSpec) bool {
				openedTabs = append(openedTabs, spec)
				return true
			},
			Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
				call, ok := req.Command.Data.(*protocol.NativeModuleCall)
				if !ok {
					return protocol.Output{}, nil
				}
				switch call.Action {
				case "triage_detail":
					detailCalls++
					raw, _ := json.Marshal(detailResp)
					return protocol.Output{Data: &protocol.NativeModuleResult{Output: raw}}, nil
				case "triage_handoff":
					handoffCalls++
					var reqBody struct {
						Project protocol.ProjectID `json:"project"`
						ID      uint64             `json:"id"`
					}
					_ = json.Unmarshal(call.Input, &reqBody)
					gotHandoffProject, gotHandoffID = reqBody.Project, reqBody.ID
					raw, _ := json.Marshal(map[string]any{"turn": protocol.TurnID{1}})
					return protocol.Output{Data: &protocol.NativeModuleResult{Output: raw}}, nil
				case "triage_dismiss":
					dismissCalls++
					raw, _ := json.Marshal(service.TriageItem{ID: 42, Project: proj, Status: service.TriageDismissed})
					return protocol.Output{Data: &protocol.NativeModuleResult{Output: raw}}, nil
				case "command_center_list":
					raw, _ := json.Marshal(map[string]any{"triage": wb.triage, "charters": wb.charters})
					return protocol.Output{Data: &protocol.NativeModuleResult{Output: raw}}, nil
				default:
					raw, _ := json.Marshal(map[string]any{})
					return protocol.Output{Data: &protocol.NativeModuleResult{Output: raw}}, nil
				}
			},
		},
	}

	cat := i18n.New(Locales)

	// 1. Opening project external feedback must open in the right panel and NOT leave group chat for viewRecords.
	var opened, triggerOpen bool
	tt := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		if triggerOpen && !opened {
			opened = wb.openProjectFeedbackPanel(c, proj, groupKey)
		}
		if len(openedTabs) > 0 && openedTabs[0].Render != nil {
			ui.Column(c).Fill().Children(func() { openedTabs[0].Render(c) })
		}
	}, 520, 680)
	tt.SetLocale("zh-CN")
	triggerOpen = true
	tt.Frame()

	if !opened || wb.view != viewRecipient || wb.selected != groupKey {
		t.Fatalf("external feedback left the group chat: opened=%v view=%v selected=%q", opened, wb.view, wb.selected)
	}
	if len(openedTabs) != 1 || openedTabs[0].Kind != projectFeedbackPanelKind || openedTabs[0].Title != "sailry-go · 反馈数据" {
		t.Fatalf("unexpected feedback list panel tab: %+v", openedTabs)
	}
	if !tt.HasText("agent.model_request:unavailable") || !tt.HasText("SAILRY-HARNESS-87") {
		t.Fatalf("feedback list panel did not render item: %q", tt.Texts())
	}

	// 2. Opening feedback detail invokes unified triage_detail and renders full Facts, Body, Stacktrace, KV, Breadcrumbs.
	rec := feedbackRecord(wb.triage[0], "sailry-go", groupKey)
	wb.openRecordPanel(rec, screenActions{})
	if len(openedTabs) != 2 || detailCalls != 1 {
		t.Fatalf("expected detail tab + 1 triage_detail call, got tabs=%d detailCalls=%d", len(openedTabs), detailCalls)
	}
	detailTab := openedTabs[1]
	ttDetail := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		ui.Column(c).Fill().Children(func() { detailTab.Render(c) })
	}, 640, 820)
	ttDetail.SetLocale("zh-CN")
	ttDetail.Frame()

	for _, want := range []string{
		"Full Sentry error message with complete context.",
		"production",
		"(*Control).Record",
		"telemetry/control.go:118",
		"POST /v1/messages",
		"处理",
		"忽略",
	} {
		if !ttDetail.HasText(want) {
			t.Fatalf("unified feedback detail missing %q in rendered texts: %q", want, ttDetail.Texts())
		}
	}

	// 3. Clicking "处理" sends triage_handoff for the project + feedback item.
	btn, ok := ttDetail.AccessByRole(ui.RoleButton, "处理")
	if !ok {
		t.Fatal("missing Resolve button in feedback detail")
	}
	ttDetail.ClickAt(btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2)
	ttDetail.Frame()
	if handoffCalls != 1 || gotHandoffProject != proj || gotHandoffID != 42 {
		t.Fatalf("expected triage_handoff(proj, 42), got calls=%d proj=%v id=%d", handoffCalls, gotHandoffProject, gotHandoffID)
	}

	// 4. Clicking "忽略" invokes triage_dismiss.
	ign, ok := ttDetail.AccessByRole(ui.RoleButton, "忽略")
	if !ok {
		t.Fatal("missing Ignore button in feedback detail")
	}
	ttDetail.ClickAt(ign.Bounds.X+ign.Bounds.W/2, ign.Bounds.Y+ign.Bounds.H/2)
	ttDetail.Frame()
	if dismissCalls != 1 {
		t.Fatalf("expected triage_dismiss call, got %d", dismissCalls)
	}
}

func TestFeedbackPanelResourceScopeAndProjectFilter(t *testing.T) {
	cat := i18n.New(Locales)
	projA := protocol.ProjectID{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1}
	projB := protocol.ProjectID{2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2}
	wb := &workbench{
		active:   true,
		visible:  func() bool { return true },
		selected: "team:dev",
		projection: screen{
			CharterProjects: []projectNavRow{
				{ProjectID: projA, Name: "alpha"},
				{ProjectID: projB, Name: "beta"},
			},
		},
		data: catalog{
			connected: true,
			projects: []projectEntry{
				{id: projA, Name: "alpha"},
				{id: projB, Name: "beta"},
			},
		},
		triage: []service.TriageItem{
			{ID: 1, Project: projA, Status: service.TriageOpen, Title: "Alpha crash", Ref: protocol.ExternalRef{Provider: "sentry", Key: "ALPHA-1"}},
			{ID: 2, Project: projB, Status: service.TriageOpen, Title: "Beta issue", Ref: protocol.ExternalRef{Provider: "github", Key: "#99"}},
		},
	}
	router := &assistantLinkRouter{workbenches: []*workbench{wb}}
	assembly := &native.Assembly{}
	registerFeedbackPanelResource(assembly, router)
	res := feedbackPanelResource(router)
	if res.Available(&native.PanelState{Scope: ""}) {
		t.Fatal("feedback resource must not be offered on ConversationPage")
	}
	if res.Available(&native.PanelState{Scope: "page/" + string(PageID) + "#records"}) {
		t.Fatal("feedback resource must not be offered on Records scope")
	}
	if !res.Available(&native.PanelState{Scope: "page/" + string(PageID) + "#chat/local/bot:general"}) {
		t.Fatal("feedback resource must be offered on Bot chat scope")
	}
	if !res.Available(&native.PanelState{Scope: "page/" + string(PageID) + "#chat/local/team:dev"}) {
		t.Fatal("feedback resource must be offered on Group chat scope")
	}

	tt := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		ui.Column(c).Fill().Children(func() {
			res.Render(c, &native.PanelState{}, native.PanelTab{Kind: feedbackPanelResourceKind})
		})
	}, 640, 820)
	tt.SetLocale("zh-CN")
	tt.Frame()
	for _, want := range []string{"全部项目", "全部来源", "Alpha crash", "Beta issue"} {
		if !tt.HasText(want) {
			t.Fatalf("feedback panel missing %q in texts: %q", want, tt.Texts())
		}
	}
}
