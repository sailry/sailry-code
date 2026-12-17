package mobile

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestPreviewNotificationsAndRestore(t *testing.T) {
	a := newApp()
	defer a.reset()
	initial := a.alerts.enabled
	a.startDemo()
	if len(a.overview.Archived) == 0 {
		t.Fatal("missing archived conversations")
	}
	a.tab = 3
	view := ui.NewTester(a.view, 390, 980)
	tap(t, view, "Session notifications")
	if a.sample["settings.muted"] != true || a.alerts.enabled != initial || a.alerts.requesting {
		t.Fatal("preview notification toggle changed real preferences or requested permission")
	}
	tap(t, view, "Session notifications")
	if a.sample["settings.muted"] != false {
		t.Fatal("notification toggle did not switch back")
	}
	n := len(a.overview.Chats)
	old := a.overview.Archived[0]
	entry := a.overview.Archived[len(a.overview.Archived)-1]
	tap(t, view, "Archived chats")
	tap(t, view, "View "+old.Title)
	if a.thread == nil || !a.thread.chat.ReadOnly || len(a.thread.items) == 0 {
		t.Fatal("contact history did not open read-only")
	}
	a.back()
	view.Frame()
	tap(t, view, "Restore "+entry.Title)
	if len(a.overview.Chats) != n+1 || a.overview.Chats[0].ID != entry.ID || len(a.demo[entry.ID]) == 0 {
		t.Fatal("restoring a preview chat did not preserve its messages")
	}
}

func TestSystemBarIconsMatchVisibleSurface(t *testing.T) {
	a := newApp()
	defer a.reset()
	view := ui.NewTester(a.view, 390, 844)
	for _, tc := range []struct {
		mode   mygo.ThemeSource
		page   route
		failed bool
		icons  mygo.BarStyle
	}{
		{mygo.ThemeLight, pairing, false, mygo.BarStyleDark},
		{mygo.ThemeDark, pairing, false, mygo.BarStyleLight},
		{mygo.ThemeLight, scanning, false, mygo.BarStyleLight},
		{mygo.ThemeLight, scanning, true, mygo.BarStyleDark},
		{mygo.ThemeSystem, pairing, false, mygo.BarStyleDark},
	} {
		a.mode, a.page, a.cameraFailed = tc.mode, tc.page, tc.failed
		view.Frame()
		if a.bars != tc.icons {
			t.Fatalf("mode %v, route %d, failed %v: bar icons %v", tc.mode, tc.page, tc.failed, a.bars)
		}
	}
}
