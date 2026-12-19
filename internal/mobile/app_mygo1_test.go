//go:build mygo1

package mobile

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func TestDelayedPressInHorizontalStrip(t *testing.T) {
	v := swipeTester(t, func() { t.Error("delayed press in horizontal content triggered back") })
	// Pause first so the scroll container has already delivered the press.
	testFingerDown(v, 20, 76)
	v.Advance(180 * time.Millisecond)
	testFingerMove(v, 112, 77)
	testFingerUp(v, 216, 79)
	v.Advance(300 * time.Millisecond)
}

func checkAppBindings(t *testing.T, v *ui.Tester) {
	t.Helper()
	if len(v.Untracked())+len(v.OwnedWrites())+len(v.StaticEffects())+len(v.StoreWrites()) > 0 {
		t.Fatalf("untracked reads %v, owned writes %v, static effects %v, store writes %v", v.Untracked(), v.OwnedWrites(), v.StaticEffects(), v.StoreWrites())
	}
}

func TestNativeMobileSessionLifetime(t *testing.T) {
	a, v := threadTester(t, 2)
	th := a.thread
	v.Advance(time.Second)
	before := len(v.Remakes())
	list := th.scroll.list
	for range 20 {
		a.changed()
		v.Frame()
	}
	if th.scroll.list != list || list == nil || len(v.Remakes()) != before {
		t.Fatalf("unchanged snapshot replaced conversation content: %v", v.Remakes()[before:])
	}
	checkAppBindings(t, v)
	tap(t, v, "Message")
	v.Type("unsent")
	tap(t, v, "Chat settings")
	if th.scroll.list != nil || list.Valid() {
		t.Fatal("settings kept the inactive transcript mounted")
	}
	tap(t, v, "Back")
	if th.scroll.list == nil || th.draft != "unsent" {
		t.Fatal("settings lost the conversation draft")
	}
	tap(t, v, "Back")
	if th.scroll.list != nil || th.ctx.Err() == nil || a.thread != nil {
		t.Fatal("leaving the conversation kept its resources")
	}
	tap(t, v, "Me")
	tap(t, v, "Appearance")
	tap(t, v, "Dark")
	tap(t, v, "Back")
	checkAppBindings(t, v)
}

func TestNativeMobileTaskBindings(t *testing.T) {
	a, v := threadTester(t, 1)
	a.thread.items = []inbox.Message{
		{ID: "plan", Turn: "t", Steps: []inbox.Step{{Description: "Verify", State: "in_progress"}}},
		{ID: "reply", Turn: "t", Text: "Working", Running: true},
	}
	a.changed()
	v.Advance(time.Second)
	tap(t, v, "Tasks 0/1")
	checkAppBindings(t, v)
}

func TestMobileCatalogSwitchOnMountedPage(t *testing.T) {
	defer i18n.Set("en")
	a, v := threadTester(t, 2)
	for _, tag := range []string{"zh-CN", "en"} {
		i18n.Set(tag)
		a.localeChanged()
		v.Advance(time.Second)
		if _, ok := v.Find(i18n.T("chat_settings")); !ok {
			t.Fatalf("stale conversation labels after switching to %s: %v", tag, v.Texts())
		}
	}
	checkAppBindings(t, v)
}
