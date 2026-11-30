package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func TestDayPresetsSegmentedControl(t *testing.T) {
	catalog := i18n.New(Locales)
	weekdays := [7]bool{true, true, true, true, true, false, false}
	everyday := [7]bool{true, true, true, true, true, true, true}
	custom := [7]bool{true, false, true, false, false, false, false}
	days := weekdays

	tt := ui.NewTesterWith(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Dark)
		ui.Column(c).Fill().Padding(12).Children(func() {
			renderDayPresets(c, &days, false)
		})
	}, 420, 120, ui.TesterOptions{})
	tt.SetLocale("zh-CN")
	tt.Frame()

	wdLabel := catalog.In("zh-CN", "assistant_digest_weekdays")
	edLabel := catalog.In("zh-CN", "assistant_digest_everyday")
	customLabel := catalog.In("zh-CN", "assistant_digest_custom")

	wdTab, ok := tt.Access(wdLabel)
	if !ok || (!wdTab.Selected && !wdTab.Checked) {
		t.Fatalf("expected weekdays segment selected: ok=%v tab=%+v", ok, wdTab)
	}
	edTab, ok := tt.Access(edLabel)
	if !ok || edTab.Selected || edTab.Checked {
		t.Fatalf("expected everyday segment unselected: ok=%v tab=%+v", ok, edTab)
	}

	tt.ClickAt(edTab.Bounds.X+edTab.Bounds.W/2, edTab.Bounds.Y+edTab.Bounds.H/2)
	tt.Frame()
	if days != everyday {
		t.Fatalf("clicking everyday segment did not select everyday: %v", days)
	}

	// Custom days highlight the Custom segment without falsely highlighting Weekdays or Every day.
	days = custom
	tt.Frame()
	wdTab, _ = tt.Access(wdLabel)
	edTab, _ = tt.Access(edLabel)
	customTab, ok := tt.Access(customLabel)
	if !ok || (!customTab.Selected && !customTab.Checked) || wdTab.Checked || edTab.Checked {
		t.Fatalf("custom days did not select Custom segment: wd=%v ed=%v custom=%+v", wdTab.Checked, edTab.Checked, customTab)
	}
}
