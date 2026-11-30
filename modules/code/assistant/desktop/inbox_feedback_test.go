package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestInboxFeedbackHandsOffToTheLeadAndDismissesTheList(t *testing.T) {
	cat := i18n.New(Locales)
	project := protocol.ProjectID{1}
	issue := func(id uint64, title string) service.TriageItem {
		return service.TriageItem{ID: id, Project: project, Status: service.TriageOpen, Title: title, UpdatedAt: int64(id),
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
	tester.Frame()

	if err := tester.Click(cat.In("en", "assistant_triage_handoff")); err != nil {
		t.Fatalf("hand-off button: %v in %q", err, tester.Texts())
	}
	tester.Frame()
	if handedOff != 2 {
		t.Fatalf("handed off item %d, want the selected newest item 2", handedOff)
	}

	dismissAll, ok := tester.AccessByRole(ui.RoleButton, cat.In("en", "assistant_triage_dismiss_all"))
	if !ok {
		t.Fatalf("missing the dismiss-listed-feedback button in %q", tester.Texts())
	}
	tester.ClickAt(dismissAll.Bounds.X+dismissAll.Bounds.W/2, dismissAll.Bounds.Y+dismissAll.Bounds.H/2)
	tester.Frame()
	if !tester.HasText(cat.In("en", "assistant_triage_dismiss_all_title", "count", "2")) {
		t.Fatalf("bulk dismiss did not ask first: %q", tester.Texts())
	}
	var confirm ui.AccessInfo
	for _, entry := range tester.AccessAll() {
		if entry.Role == ui.RoleButton && entry.Name == cat.In("en", "assistant_triage_dismiss_all") && entry.Bounds != dismissAll.Bounds {
			confirm = entry
		}
	}
	if confirm.Name == "" {
		t.Fatal("missing the confirmation button")
	}
	tester.ClickAt(confirm.Bounds.X+confirm.Bounds.W/2, confirm.Bounds.Y+confirm.Bounds.H/2)
	tester.Frame()
	if len(dismissed) != 2 {
		t.Fatalf("dismissed %+v, want both listed items", dismissed)
	}
}
