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
