package mobile

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func phoneDrag(v *ui.Tester, x, y, dx, dy float32, cancel bool) {
	v.Advance(300 * time.Millisecond)
	v.FingerDown(x, y)
	for i := 1; i <= 6; i++ {
		v.Advance(20 * time.Millisecond)
		v.FingerMove(x+dx*float32(i)/6, y+dy*float32(i)/6)
	}
	v.Advance(30 * time.Millisecond)
	if cancel {
		v.FingerCancel()
	} else {
		v.FingerUp(x+dx, y+dy)
	}
	v.Frame()
	v.Advance(300 * time.Millisecond)
}

func TestSwipeBackNavigation(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.openThread(a.overview.Chats[2])
	th := a.thread
	th.draft = "keep this draft"
	v := ui.NewTester(a.view, 390, 844)
	v.SetInsets(44, 0, 32, 0)
	v.Frame()
	tap(t, v, "Chat settings")
	for _, d := range []struct {
		x, dx, dy float32
		cancel    bool
	}{
		{12, 180, 0, true}, {120, 32, 2, false}, {220, -160, 3, false}, {16, 70, -165, false}, {16, 135, -104, false},
	} {
		phoneDrag(v, d.x, 345, d.dx, d.dy, d.cancel)
		if a.page != chat || th.menu == "" {
			t.Fatalf("unexpected back after %+v", d)
		}
	}
	phoneDrag(v, 110, 345, 185, 6, false)
	if a.page != chat || a.thread != th || th.menu != "" || th.draft != "keep this draft" {
		t.Fatalf("settings back: page=%v menu=%q", a.page, th.menu)
	}
	phoneDrag(v, 8, 430, 202, 4, false)
	if a.page != home || a.thread != nil {
		t.Fatalf("chat back: page=%v", a.page)
	}
	phoneDrag(v, 8, 430, 170, 0, false)
	if a.handlesBack() || a.page != home {
		t.Fatal("root took back")
	}
}

func TestSwipeBackRespectsHorizontalContent(t *testing.T) {
	var backs int
	v := ui.NewTester(func(c *ui.Context) {
		page := ui.Column(c).Fill()
		if swipeBack(page, 390) {
			backs++
		}
		page.Children(func() {
			ui.ScrollHorizontal(c).FillWidth().Height(150).Children(func() { ui.Box(c).Width(1000).Height(100) })
			ui.Box(c).FillWidth().Grow(1)
		})
	}, 390, 844)
	v.Frame()
	phoneDrag(v, 20, 76, 196, 3, false)
	if backs != 0 {
		t.Fatal("horizontal scroll triggered back")
	}
	phoneDrag(v, 20, 416, 196, 3, false)
	if backs != 1 {
		t.Fatalf("got %d back events", backs)
	}
}

func TestMobileBackKey(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.page = themes
	v := ui.NewTester(a.view, 390, 844)
	v.Frame()
	v.Key(0, ui.KeyBack)
	v.Frame()
	if a.page != home {
		t.Fatal("back key ignored")
	}
}
