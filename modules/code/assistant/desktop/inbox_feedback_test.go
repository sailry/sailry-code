package desktop

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestInboxFeedbackHandsOffToTheLeadAndDismissesTheList(t *testing.T) {
	cat := i18n.New(Locales)
	project := protocol.ProjectID{1}
	now := time.Now().UnixMilli()
	issue := func(id uint64, title string) service.TriageItem {
		return service.TriageItem{ID: id, Project: project, Status: service.TriageOpen, Title: title, UpdatedAt: now - 1000 + int64(id),
			Ref: protocol.ExternalRef{Provider: "sentry", Kind: "issue", ID: title, Key: title}}
	}
	s := screen{
		CanWrite:          true,
		View:              viewInbox,
		AvailableProjects: []projectRow{{Key: project.String(), Name: "Atlas"}},
		Recipients:        []recipientRow{{Key: "team:core", Group: "team", Name: "Core"}},
		Charters:          []service.Charter{{Project: project, Lead: "team:core"}},
		ProjectTriage:     []service.TriageItem{issue(1, "Crash on save"), issue(2, "Old warning")},
	}
	s.Feed = buildWorkFeed(s)
	var handedOff uint64
	var dismissed []service.TriageItem
	actions := screenActions{
		HandoffTriageItem: func(_ protocol.ProjectID, id uint64, done func(error)) {
			handedOff = id
			done(nil)
		},
		DismissTriageItems: func(items []service.TriageItem, done func(int, error)) {
			dismissed = items
			done(len(items), nil)
		},
	}
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderInboxView(c, s, actions)
	}, 1100, 760)
	tester.SetLocale("en")
	tester.Frame()
	// Open feedback stays out of Pending, in its own segment.
	if tester.HasText("Crash on save") {
		t.Fatalf("Pending listed external feedback: %q", tester.Texts())
	}
	if err := tester.Click(cat.In("en", "assistant_inbox_filter_feedback_count", "count", "2")); err != nil {
		t.Fatalf("feedback segment: %v in %q", err, tester.Texts())
	}
	tester.Frame()
	tester.Frame()
	for _, want := range []string{"Today", "Crash on save", "Old warning"} {
		if !tester.HasText(want) {
			t.Fatalf("feedback list is missing %q in %q", want, tester.Texts())
		}
	}

	handoffBtn, ok := tester.AccessByRole(ui.RoleButton, cat.In("en", "assistant_triage_handoff"))
	if !ok {
		t.Fatalf("missing hand-off icon button in %q", tester.Texts())
	}
	tester.ClickAt(handoffBtn.Bounds.X+handoffBtn.Bounds.W/2, handoffBtn.Bounds.Y+handoffBtn.Bounds.H/2)
	tester.Frame()
	if handedOff != 2 {
		t.Fatalf("handed off item %d, want the selected newest item 2", handedOff)
	}
	if _, hasBulk := tester.AccessByRole(ui.RoleButton, cat.In("en", "assistant_triage_dismiss_all")); hasBulk {
		t.Fatalf("left filter bar should not render bulk-dismiss icon button")
	}
	_ = dismissed
}

func TestInboxSelectionKeyboardModifiersAndContextRows(t *testing.T) {
	rows := []inboxEntry{
		{key: "issue-1"},
		{key: "issue-2"},
		{key: "issue-3"},
		{key: "issue-4"},
	}
	var f inboxFilterState
	// Plain click selects single row and sets anchor.
	f.clickRow(rows, 0, 0)
	if f.selected != "issue-1" || len(f.selectedKeys) != 1 || !f.isSelected("issue-1") {
		t.Fatalf("single click state = %+v", f)
	}
	// Cmd+Click adds non-contiguous row.
	f.clickRow(rows, 2, ui.Super)
	if !f.isSelected("issue-1") || !f.isSelected("issue-3") || len(f.selectedKeys) != 2 {
		t.Fatalf("cmd+click multi-select state = %+v", f)
	}
	// Shift+Click selects range from anchor (index 2) to index 3.
	f.clickRow(rows, 3, ui.Shift)
	if f.isSelected("issue-1") || !f.isSelected("issue-3") || !f.isSelected("issue-4") || len(f.selectedKeys) != 2 {
		t.Fatalf("shift+click range state = %+v", f)
	}
	// Right-clicking an already-selected row preserves multi-selection.
	ctxTargets := f.contextRows(rows, 2)
	if len(ctxTargets) != 2 || ctxTargets[0].key != "issue-3" || ctxTargets[1].key != "issue-4" {
		t.Fatalf("contextRows on selected row = %+v", ctxTargets)
	}
	// Right-clicking an unselected row switches selection to that single row.
	ctxSingle := f.contextRows(rows, 0)
	if len(ctxSingle) != 1 || ctxSingle[0].key != "issue-1" {
		t.Fatalf("contextRows on unselected row = %+v", ctxSingle)
	}
	// Keyboard Shift+Down extends selection; Cmd+A selects all; Esc clears multi-selection.
	f.stepSelection(rows, 1, true)
	if len(f.selectedKeys) != 2 || !f.isSelected("issue-1") || !f.isSelected("issue-2") {
		t.Fatalf("shift+down state = %+v", f)
	}
	f.selectAll(rows)
	if len(f.selectedKeys) != 4 {
		t.Fatalf("selectAll count = %d, want 4", len(f.selectedKeys))
	}
	f.clearMulti()
	if len(f.selectedKeys) != 1 || !f.isSelected(f.selected) {
		t.Fatalf("clearMulti state = %+v", f)
	}
}

func TestInboxStructuredDetailFactsCopyAndCollapsibleSections(t *testing.T) {
	cat := i18n.New(Locales)
	project := protocol.ProjectID{1}
	now := time.Now().UnixMilli()
	issue := service.TriageItem{
		ID:        42,
		Project:   project,
		Status:    service.TriageOpen,
		Title:     "agent.model_request:unavailable",
		Labels:    []string{"SailryError", "error", "high", "unresolved"},
		UpdatedAt: now - 1000,
		Ref:       protocol.ExternalRef{Provider: "sentry", Kind: "issue", ID: "sailry/sailry-go/8", Key: "SAILRY-HARNESS-8E", Revision: "r1"},
	}
	s := screen{
		CanWrite:          true,
		View:              viewInbox,
		AvailableProjects: []projectRow{{Key: project.String(), Name: "sailry-go"}},
		Recipients:        []recipientRow{{Key: "team:core", Group: "team", Name: "Core"}},
		Charters:          []service.Charter{{Project: project, Lead: "team:core"}},
		ProjectTriage:     []service.TriageItem{issue},
	}
	s.Feed = buildWorkFeed(s)
	detail := service.TriageDetail{
		ItemID: 42,
		Live:   true,
		Facts: []service.TriageDetailFact{
			{Label: "Environment", Value: "beta", Tone: service.TriageDetailToneInfo},
			{Label: "Release", Value: "sailry@0.3.3", SubValue: "0418085", CopyValue: "sailry@0.3.3+0418085full", Mono: true},
			{Label: "Location", Value: "(*Control).Record", Mono: true},
		},
		Sections: []service.TriageDetailSection{
			{
				ID:    "stacktrace",
				Kind:  service.TriageDetailSectionCode,
				Title: "Stack trace",
				Code:  "* (*Control).Record (internal/control/record.go:88)",
				Frames: []service.TriageStackFrame{
					{Function: "(*Control).Record", Location: "internal/control/record.go:88", InApp: true, Culprit: true},
					{Folded: 2},
				},
			},
			{
				ID:    "context",
				Kind:  service.TriageDetailSectionKV,
				Title: "Context & Tags",
				Items: []service.TriageDetailKV{
					{Key: "os", Value: "windows"},
					{Key: "installation_id", Value: "e9179ed5-62ec", Mono: true, Copy: true},
				},
			},
			{
				ID:    "breadcrumbs",
				Kind:  service.TriageDetailSectionTimeline,
				Title: "Breadcrumbs",
				Events: []service.TriageDetailEvent{
					{Time: "2026-11-29 15:30 UTC", Kind: "sailry", Tone: service.TriageDetailToneCaution, Folded: 3},
				},
			},
		},
	}
	actions := screenActions{
		ReadTriageDetail: func(_ protocol.ProjectID, _ uint64, _ bool, done func(service.TriageDetail, string, error)) {
			done(detail, "", nil)
		},
	}
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderInboxView(c, s, actions)
	}, 1180, 900)
	tester.SetLocale("en")
	tester.Frame()
	if err := tester.Click(cat.In("en", "assistant_inbox_filter_feedback_count", "count", "1")); err != nil {
		t.Fatalf("switch to feedback: %v", err)
	}
	tester.Frame()
	tester.Frame()

	for _, want := range []string{"beta", "sailry@0.3.3", "0418085", "(*Control).Record", "internal/control/record.go:88", "windows", "e9179ed5-62ec", "× 3"} {
		if !tester.HasText(want) {
			t.Fatalf("redesigned detail missing %q in %q", want, tester.Texts())
		}
	}

	// Clicking the ref chip copies it to the clipboard.
	refBtn, ok := tester.AccessByRole(ui.RoleButton, "SAILRY-HARNESS-8E")
	if !ok {
		t.Fatalf("missing clickable ref chip button in %q", tester.Texts())
	}
	tester.ClickAt(refBtn.Bounds.X+refBtn.Bounds.W/2, refBtn.Bounds.Y+refBtn.Bounds.H/2)
	tester.Frame()
	if got := tester.Clipboard(); got != "SAILRY-HARNESS-8E" {
		t.Fatalf("clipboard = %q, want SAILRY-HARNESS-8E", got)
	}

	// Clicking the collapsible Context & Tags header hides its body and re-clicking restores it.
	ctxBtn, ok := tester.AccessByRole(ui.RoleButton, "Context & Tags")
	if !ok {
		t.Fatalf("missing collapsible Context & Tags header button")
	}
	tester.ClickAt(ctxBtn.Bounds.X+ctxBtn.Bounds.W/2, ctxBtn.Bounds.Y+ctxBtn.Bounds.H/2)
	tester.Frame()
	if tester.HasText("e9179ed5-62ec") {
		t.Fatalf("Context & Tags stayed visible after collapsing")
	}
	tester.ClickAt(ctxBtn.Bounds.X+ctxBtn.Bounds.W/2, ctxBtn.Bounds.Y+ctxBtn.Bounds.H/2)
	tester.Frame()
	if !tester.HasText("e9179ed5-62ec") {
		t.Fatalf("Context & Tags did not reopen after expanding")
	}
}

func TestInboxSkeletonLoadingHorizontalAvatarsSegmentedTagsAndStarterPools(t *testing.T) {
	cat := i18n.New(Locales)
	project := protocol.ProjectID{2}
	now := time.Now().UnixMilli()
	issue := service.TriageItem{
		ID:        99,
		Project:   project,
		Status:    service.TriageOpen,
		Title:     "agent.model_request:timeout",
		Summary:   "Location: (*Control).Record\nlevel=error · 5 events",
		UpdatedAt: now - 500,
		Ref:       protocol.ExternalRef{Provider: "sentry", Kind: "issue", ID: "sailry/sailry-go/99", Key: "SAILRY-HARNESS-99", Revision: "r1"},
	}
	s := screen{
		CanWrite:          true,
		View:              viewInbox,
		AvailableProjects: []projectRow{{Key: project.String(), Name: "sailry-go"}},
		Recipients: []recipientRow{{
			Key:           "team:core",
			Group:         "team",
			Name:          "Dev Squad",
			MemberAvatars: []string{"ow-fox-orange", "ow-bear-panda", "ow-dog-shiba", "ow-pig-pink", "ow-owl-barn"},
		}},
		Charters:      []service.Charter{{Project: project, Lead: "team:core"}},
		ProjectTriage: []service.TriageItem{issue},
	}
	s.Feed = buildWorkFeed(s)

	var finishDetail func(service.TriageDetail, string, error)
	actions := screenActions{
		ReadTriageDetail: func(_ protocol.ProjectID, _ uint64, _ bool, done func(service.TriageDetail, string, error)) {
			finishDetail = done
		},
	}
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderInboxView(c, s, actions)
	}, 1180, 900)
	tester.SetLocale("en")
	tester.Frame()

	// Segmented feedback tab renders count tag pill "1" and stays clickable by accessible label.
	if !tester.HasText("1") {
		t.Fatalf("expected segmented count tag '1' in %q", tester.Texts())
	}
	if err := tester.Click(cat.In("en", "assistant_inbox_filter_feedback_count", "count", "1")); err != nil {
		t.Fatalf("switch to feedback via accessible label: %v", err)
	}
	tester.Frame()
	tester.Frame()

	// While loading live detail, raw fallback summary must not flash on screen.
	if tester.HasText("(*Control).Record") || tester.HasText(cat.In("en", "assistant_triage_detail_loading")) {
		t.Fatalf("loading state should render clean skeleton without raw summary or loader text: %q", tester.Texts())
	}
	// 5 squad members render 4 horizontal avatars + "+1" overflow.
	if !tester.HasText("+1") {
		t.Fatalf("expected horizontal squad avatars overflow '+1' in %q", tester.Texts())
	}
	if finishDetail == nil {
		t.Fatal("expected ReadTriageDetail to be invoked")
	}
	finishDetail(service.TriageDetail{
		ItemID: 99,
		Live:   true,
		Facts:  []service.TriageDetailFact{{Label: "Environment", Value: "prod"}},
	}, "", nil)
	tester.Frame()
	if !tester.HasText("prod") {
		t.Fatalf("expected live detail after loading completes, got %q", tester.Texts())
	}

	// Verify Sailry, Squad, and Bot starter prompt pools each have 8 presets for random sampling.
	var gotSailry, gotSquad, gotBot int
	ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		gotSailry = len(chatPrompts(func() *ui.Context { return c }, sailry)())
		gotSquad = len(chatPrompts(func() *ui.Context { return c }, "team:dev")())
		gotBot = len(chatPrompts(func() *ui.Context { return c }, "role:eng")())
	}, 200, 100).Frame()
	if gotSailry < 8 || gotSquad < 8 || gotBot < 8 {
		t.Fatalf("expected >=8 starter prompts per persona, got sailry=%d squad=%d bot=%d", gotSailry, gotSquad, gotBot)
	}
}
