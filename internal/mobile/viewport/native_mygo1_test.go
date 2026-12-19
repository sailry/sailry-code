//go:build mygo1

package viewport

import (
	"bytes"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func TestMountedControlsFollowTheme(t *testing.T) {
	for _, tc := range []struct {
		name string
		view func(*ui.Context)
	}{
		{"drawer", func(c *ui.Context) { Drawer(c, "Form", .6, func() {}, func() {}) }},
		{"sheet", func(c *ui.Context) { ActionSheet(c, "Actions", .6, func() {}, func() {}) }},
		{"segments", func(c *ui.Context) { Segments(c, []string{"One", "Two"}, 0, false, func(int) {}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			light, dark := ui.LightTheme(), ui.DarkTheme()
			v := newTester(t, func(c *ui.Context) {
				c.SetThemes(light, dark)
				tc.view(c)
			}, 288, 560)
			v.SetDark(false)
			v.Advance(time.Second)
			v.SetDark(true)
			v.Advance(time.Second)
			fresh := newTester(t, func(c *ui.Context) {
				c.SetTheme(dark)
				tc.view(c)
			}, 288, 560)
			fresh.Advance(time.Second)
			if !bytes.Equal(v.Image().Pix, fresh.Image().Pix) {
				t.Fatal("theme switch left colors different from a fresh dark view")
			}
		})
	}
}

func TestDrawerRespondsToKeyboardWithoutRemount(t *testing.T) {
	mounted, dismissed := 0, 0
	back := func() { dismissed++ }
	v := newTester(t, func(c *ui.Context) {
		Drawer(c, "Form", .6, back, func() {
			mounted++
			DrawerHeader(c, "Form", "Details", back)
			ui.Spacer()
			ui.Text("Action").Style(s.Shrink(0))
		})
	}, 390, 800)
	v.SetReduceMotion(true)
	v.Frame()
	before, ok := v.Find("Form")
	if !ok || before.Y < 319.99 || before.Y > 320.01 {
		t.Fatalf("drawer did not start at the lower stop: %v", before)
	}
	v.SetInsets(32, 0, 300, 0)
	v.Frame()
	action, ok := v.Find("Action")
	if !ok || action.Y+action.H > 500 || mounted != 1 {
		t.Fatalf("action obscured by keyboard: %v, mounts: %d", action, mounted)
	}
	v.SetInsets(0, 0, 0, 0)
	v.Frame()
	after, ok := v.Find("Form")
	if !ok || after.Y != before.Y || mounted != 1 {
		t.Fatalf("resting stop not restored: %v -> %v, mounts: %d", before, after, mounted)
	}
	v.ClickAt(ui.Point{X: 120, Y: 480})
	if dismissed != 0 {
		t.Fatal("press inside the drawer dismissed it")
	}
	v.Key(0, ui.KeyEscape)
	v.ClickAt(ui.Point{X: 120, Y: 100})
	if dismissed != 2 {
		t.Fatalf("expected one dismissal per shortcut and backdrop press, got %d", dismissed)
	}
	v.ClickAt(ui.Point{X: 195, Y: 328})
	if r, ok := v.Find("Form"); !ok || r.Y != 6 {
		t.Fatalf("handle did not expand drawer: %v", r)
	}
	v.ClickAt(ui.Point{X: 195, Y: 14})
	if r, ok := v.Find("Form"); !ok || r.Y != before.Y {
		t.Fatalf("handle did not collapse drawer: %v", r)
	}
	v.Drag(ui.Point{X: 195, Y: 328}, ui.Point{X: 195, Y: 750})
	v.Frame()
	if dismissed != 3 {
		t.Fatalf("swipe did not reach the same dismissal guard: %d", dismissed)
	}
	if r, ok := v.Find("Form"); !ok || r.Y != before.Y {
		t.Fatalf("blocked dismissal lost drawer: %v", r)
	}
}

func TestNativeCardListRetainsScrollOnRemount(t *testing.T) {
	state := ui.NewScrollState()
	open := ui.NewSignal(true)
	v := newTester(t, func(c *ui.Context) {
		ui.Show(open, func() {
			CardList(c, state, 100, func(i int) { ui.Box().Style(s.Height(40), s.Width(s.Fill)) })
		})
	}, 160, 120)
	v.Frame()
	scrollTest(v, 54)
	if state.Y() != 54 {
		t.Fatalf("scroll offset %v", state.Y())
	}
	open.Set(false)
	v.Frame()
	open.Set(true)
	v.Frame()
	if state.Y() != 54 {
		t.Fatalf("offset after remount %v", state.Y())
	}
}

func TestStreamingReportReplacesIncompleteCode(t *testing.T) {
	source := ui.NewSignal("```report\n{\"projects\": [")
	v := newTester(t, func(c *ui.Context) { markdown.View(source, Markdown(c.Theme())) }, 390, 740)
	if _, ok := v.Find("report"); !ok {
		t.Fatal("missing fallback for incomplete report")
	}
	source.Set(reportPreviewSource)
	v.Frame()
	if _, ok := v.Find("Harbor API"); !ok {
		t.Fatal("completed report remained a code block")
	}
}
