package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func TestAskFooterTracksSubmissionAndCancellation(t *testing.T) {
	board, _ := boardViewFor(service.NewStore(t.TempDir()))
	state := newAskSelection()
	cat := i18n.New(Locales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderTaskAskOptions(c, state, board, service.Item{ID: 1, Status: service.InProgress}, []string{"Continue"}, nil, true)
	}, 500, 160)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	check := func(disabled, busy bool) {
		t.Helper()
		tt.Frame()
		button, ok := tt.AccessByRole(ui.RoleButton, cat.In("en", "tasks_ask_confirm"))
		if !ok || button.Disabled != disabled || button.Busy != busy {
			t.Fatalf("confirm disabled=%v busy=%v, want %v %v: %+v", button.Disabled, button.Busy, disabled, busy, button)
		}
	}
	check(true, false)
	state.selected.Set(0)
	check(false, false)
	for _, readOnly := range []bool{true, false} {
		board.readOnly = readOnly
		board.notifyProjections(boardChange{kind: "access"})
		check(readOnly, false)
		cancel, ok := tt.AccessByRole(ui.RoleButton, cat.In("en", "tasks_menu_cancel"))
		if !ok || cancel.Disabled != readOnly {
			t.Fatalf("cancel ignored read-only=%t: %+v", readOnly, cancel)
		}
	}
	state.submitting.Set(true)
	check(true, true)
	state.cancelling.Set(true)
	state.submitting.Set(false)
	check(true, false)
	state.cancelling.Set(false)
	check(false, false)
}
