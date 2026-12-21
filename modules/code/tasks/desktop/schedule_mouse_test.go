package desktop

import (
	"testing"

	mygoi18n "github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func clickScheduleControl(t *testing.T, tt *ui.Tester, role ui.AccessRole, name string) {
	t.Helper()
	item, ok := tt.AccessByRole(role, name)
	if !ok || item.Bounds.W <= 0 || item.Bounds.H <= 0 {
		t.Fatalf("missing %q: %v", name, tt.Texts())
	}
	b := item.Bounds
	tt.ClickAt(b.Center())
	tt.Frame()
}

func TestReportScheduleMouseEdit(t *testing.T) {
	hour, minute := 9, 0
	catalog := i18n.New(Locales)
	canWrite := ui.NewSignal(false)
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		ui.Dynamic(func() { renderScheduleTime(c, "time", &hour, &minute, !canWrite.Get()) })
	}, 900, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	clickScheduleControl(t, tt, ui.RoleButton, "Time")
	if tt.HasText("23:–") {
		t.Fatal("read-only time picker opened")
	}
	canWrite.Set(true)
	tt.Frame()
	clickScheduleControl(t, tt, ui.RoleButton, "Time")
	clickScheduleControl(t, tt, ui.RoleButton, "23:–")
	clickScheduleControl(t, tt, ui.RoleButton, "23:47")
	if hour != 23 || minute != 47 {
		t.Fatalf("time = %02d:%02d", hour, minute)
	}
}

func TestScheduleKeyboardEdit(t *testing.T) {
	hour, minute := 23, 18
	catalog := i18n.New(Locales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, catalog)
		ui.Dynamic(func() { renderScheduleTime(c, "time", &hour, &minute, false) })
	}, 400, 300)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.SetRegion(mygoi18n.Region{Locale: "en-US", HourCycle: 12})
	tt.Frame()
	input, hasInput := tt.AccessByRole(ui.RoleGroup, "Time")
	period, hasPeriod := tt.AccessByRole(ui.RoleStepper, "Time AM/PM")
	button, hasButton := tt.AccessByRole(ui.RoleButton, "Time")
	if !hasInput || !hasPeriod || !hasButton || period.Bounds.X+period.Bounds.W > button.Bounds.X || button.Bounds.X+button.Bounds.W-input.Bounds.X != 136 {
		t.Fatalf("12-hour input and picker must fit in 136px: input=%+v period=%+v button=%+v", input.Bounds, period.Bounds, button.Bounds)
	}
	clickScheduleControl(t, tt, ui.RoleStepper, "Time minutes")
	tt.Key(0, ui.KeyUp)
	if hour != 23 || minute != 19 {
		t.Fatalf("keyboard edit = %02d:%02d, want 23:19", hour, minute)
	}
}
