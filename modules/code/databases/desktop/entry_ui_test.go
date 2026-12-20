package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestDatabasePaginationRendersVisibleLabels(t *testing.T) {
	cat := i18n.New(workspaceLocales)
	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderPagination(c, "db-pages", 2, 5, 3, func(int) {})
	}, 400, 80, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	defer tester.Close()
	defer CheckDatabaseSignals(t, tester)
	tester.SetLocale("en")
	tester.Frame()
	for _, want := range []string{"‹", "1", "2", "3", "›"} {
		if !tester.HasText(want) {
			t.Fatalf("pagination missing visible button text %q", want)
		}
	}
}

func TestDatabaseWorkspaceShowsRecoveryBarWithoutModal(t *testing.T) {
	w := newWorkspace(t.Context(), func() bool { return true }, view.Services{Node: protocol.NodeID{1}})
	defer w.close()
	w.pending = &pendingOp{id: protocol.NewRequestID(), commandKind: "query_database", unknown: true}
	w.changed(changePending)
	cat := i18n.New(workspaceLocales)
	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		w.render(c)
	}, 800, 600, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	defer tester.Close()
	defer CheckDatabaseSignals(t, tester)
	tester.SetLocale("en")
	tester.Frame()
	if !tester.HasText(cat.In("en", "db_check_result")) {
		t.Fatal("expected workspace-level Check result button when pending outcome is unknown")
	}
	if !tester.HasText(cat.In("en", "db_stop")) {
		t.Fatal("expected workspace-level Stop button for cancellable unknown database operation")
	}
}
