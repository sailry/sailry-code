package desktop

import (
	"testing"

	mygoi18n "github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func clickScheduleControl(t *testing.T, tt *ui.Tester, role ui.Role, name string) {
	t.Helper()
	item, ok := tt.AccessByRole(role, name)
	if !ok || item.Bounds.W <= 0 || item.Bounds.H <= 0 {
		t.Fatalf("missing %q: %v", name, tt.Texts())
	}
	b := item.Bounds
	tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
	tt.Frame()
}

func TestScheduleMouseSave(t *testing.T) {
	dir := t.TempDir()
	store := service.NewStore(dir)
	project := protocol.ProjectID{1}
	_, err := store.SaveCharter(service.Charter{Project: project, Lead: service.LeadBot,
		Brief: service.BriefSchedule{Enabled: true, Weekdays: []int{1}, Hour: 9}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	b := newTestBoardView(store)
	b.openCharterDialog(project)
	catalog := i18n.New(Locales)
	canWrite := false
	tt := ui.NewTesterWith(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		renderCharterDialog(c, b, canWrite)
	}, 900, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	tt.SetLocale("en")
	tt.Frame()
	clickScheduleControl(t, tt, ui.RoleButton, "Time")
	if tt.HasText("23:–") {
		t.Fatal("read-only time picker opened")
	}
	canWrite = true
	tt.Frame()
	clickScheduleControl(t, tt, ui.RoleButton, "Time")
	clickScheduleControl(t, tt, ui.RoleButton, "23:–")
	clickScheduleControl(t, tt, ui.RoleButton, "23:47")
	clickScheduleControl(t, tt, ui.RoleButton, "Save")
	got, found, err := service.NewStore(dir).ReadCharter(project)
	if err != nil || !found || got.Brief.Hour != 23 || got.Brief.Minute != 47 {
		t.Fatalf("reloaded brief = %+v; found=%v err=%v", got.Brief, found, err)
	}
}

func TestScheduleKeyboardEdit(t *testing.T) {
	hour, minute := 23, 18
	catalog := i18n.New(Locales)
	tt := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		renderScheduleTime(c, "time", &hour, &minute, false)
	}, 400, 300)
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
