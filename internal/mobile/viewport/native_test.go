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

func TestLiveSheetUpdatesTitleAndHeightWithoutRemount(t *testing.T) {
	mounts := 0
	title, fraction := ui.NewSignal("First"), ui.NewSignal(float32(.4))
	v := newTester(t, func(c *ui.Context) {
		LiveActionSheet(c, title.Get, fraction.Get, func() {}, func() {
			mounts++
			ui.Text("Content")
		})
	}, 390, 800)
	v.Advance(time.Second)
	before, ok := v.Find("Content")
	if !ok {
		t.Fatal(v.Texts())
	}
	title.Set("Second")
	fraction.Set(.7)
	v.Advance(time.Second)
	after, ok := v.Find("Content")
	dialog, found := v.AccessByRole(ui.RoleDialog, "Second")
	if !ok || !found || !v.HasText("Second") || after.Y >= before.Y || mounts != 1 {
		t.Fatalf("dialog=%+v content=%v -> %v mounts=%d", dialog, before, after, mounts)
	}
	checkViewportBindings(t, v)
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
	checkViewportBindings(t, v)
}

func checkViewportBindings(t *testing.T, v *ui.Tester) {
	t.Helper()
	if len(v.Untracked())+len(v.OwnedWrites())+len(v.StaticEffects())+len(v.StoreWrites())+len(v.DisposedMemos()) != 0 {
		t.Errorf("untracked reads %v, owned writes %v, static effects %v, store writes %v, disposed memos %v", v.Untracked(), v.OwnedWrites(), v.StaticEffects(), v.StoreWrites(), v.DisposedMemos())
	}
}

func TestDrawerActionReachableOnFirstFrame(t *testing.T) {
	open := ui.NewSignal(false)
	v := newTester(t, func(c *ui.Context) {
		ui.Show(open, func() {
			Drawer(c, "Remove channel", .4, func() {}, func() {
				ui.Spacer()
				ui.Button("Cancel").Style(s.Height(48)).OnClick(func() { open.Set(false) })
			})
		})
	}, 375, 860)
	open.Set(true)
	v.Frame()
	if err := v.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	if open.Peek() {
		t.Fatal("first-frame click did not dismiss the drawer")
	}
	checkViewportBindings(t, v)
}

func TestDrawerScrimFollowsMotionPreference(t *testing.T) {
	open := ui.NewSignal(false)
	v := newTester(t, func(c *ui.Context) {
		ui.Show(open, func() { Drawer(c, "Form", .6, func() {}, func() {}) })
	}, 390, 800)
	background := v.Image().RGBAAt(48, 80)
	for _, reduced := range []bool{true, false} {
		v.SetReduceMotion(!reduced)
		open.Set(true)
		v.Frame()
		v.Advance(time.Second)
		v.SetReduceMotion(reduced)
		open.Set(false)
		v.Frame()
		v.Advance(32 * time.Millisecond)
		if (v.Image().RGBAAt(48, 80) == background) != reduced {
			t.Errorf("scrim exit did not follow ReduceMotion=%t", reduced)
		}
		v.Advance(time.Second)
	}
	checkViewportBindings(t, v)
}

func TestActionSheetFollowsMotionAndLiftWithoutRemount(t *testing.T) {
	// Compare closing after a keyboard change with mounting at the final lift.
	exit := func(initialBottom float32, initialReduced, reduced bool) []byte {
		t.Helper()
		open := ui.NewSignal(false)
		mounts := 0
		v := newTester(t, func(c *ui.Context) {
			ui.Show(open, func() {
				ActionSheet(c, "Actions", .6, func() { open.Set(false) }, func() {
					mounts++
					ui.Box().Style(s.Width(s.Fill), s.Height(60), s.Background(s.Palette.Accent))
				})
			})
		}, 390, 800)
		v.SetInsets(0, 0, initialBottom, 0)
		v.SetReduceMotion(initialReduced)
		empty := v.Image().Pix
		open.Set(true)
		v.Frame()
		v.Advance(time.Second)
		v.SetInsets(0, 0, 250, 0)
		v.SetReduceMotion(reduced)
		v.Frame()
		dialog, ok := v.AccessByRole(ui.RoleDialog, "Actions")
		if !ok || dialog.Bounds.Y+dialog.Bounds.H != 540 || mounts != 1 {
			t.Fatalf("sheet did not follow the keyboard in place: %v, mounts %d", dialog.Bounds, mounts)
		}
		open.Set(false)
		v.Frame()
		v.Advance(32 * time.Millisecond)
		frame := v.Image().Pix
		if bytes.Equal(frame, empty) != reduced {
			t.Errorf("exit did not follow ReduceMotion=%t after mounting with %t", reduced, initialReduced)
		}
		v.Advance(time.Second)
		if !bytes.Equal(v.Image().Pix, empty) {
			t.Error("sheet remained visible after exit")
		}
		checkViewportBindings(t, v)
		return frame
	}
	exit(0, false, true)
	want := exit(250, false, false)
	if !bytes.Equal(exit(0, true, false), want) {
		t.Error("re-enabled exit did not use the current keyboard lift")
	}
	// A tall keyboard forces the sheet to its minimum height, so the total
	// distance to the bottom also changes when the keyboard shrinks.
	if !bytes.Equal(exit(400, false, false), want) {
		t.Error("exit retained the keyboard lift from mount")
	}
}

func TestNativeEdgesFollowTheme(t *testing.T) {
	v := newTester(t, func(c *ui.Context) {
		ui.Column().Style(s.Size(s.Fill)).Children(func() {
			for _, strip := range []func(*ui.Context) ui.Element{Strip, SurfaceStrip} {
				strip(c).Style(s.Width(s.Fill), s.Height(44)).Children(func() {
					ui.Box().Style(s.Size(320, 44), s.Shrink(0), s.Background(s.Hex("#6d74d9")))
				})
			}
			Inbox(c, ui.ScrollView().Style(s.Width(s.Fill), s.Height(120)), ui.NewScrollState(), 0, 0, 0, false)
		})
	}, 160, 208)
	v.SetDark(false)
	light := edgeImage(v)
	v.SetDark(true)
	dark := edgeImage(v)
	for _, p := range []struct{ x, y int }{{158, 22}, {158, 66}, {80, 148}} {
		if light.RGBAAt(p.x, p.y) == dark.RGBAAt(p.x, p.y) {
			t.Errorf("stale edge color at (%d, %d) after theme switch", p.x, p.y)
		}
	}
	checkViewportBindings(t, v)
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
	v := newTester(t, func(c *ui.Context) {
		ui.DynamicOn(c.Theme, func(theme *ui.Theme) { markdown.View(source, Markdown(theme)) })
	}, 390, 740)
	defer checkViewportBindings(t, v)
	if _, ok := v.Find("report"); !ok {
		t.Fatal("missing fallback for incomplete report")
	}
	source.Set(reportPreviewSource)
	v.Frame()
	if _, ok := v.Find("Harbor API"); !ok {
		t.Fatal("completed report remained a code block")
	}
}

func TestCodeBlockFollowsThemeWithoutRemount(t *testing.T) {
	light, dark := ui.LightTheme(), ui.DarkTheme()
	mounts := 0
	const src = "```go\nx := 1\n```"
	v := newTester(t, func(c *ui.Context) {
		c.SetThemes(light, dark)
		mounts++
		markdown.View(src, Markdown(light))
	}, 320, 240)
	defer checkViewportBindings(t, v)
	v.SetDark(false)
	v.Frame()
	v.SetDark(true)
	v.Frame()
	fresh := newTester(t, func(c *ui.Context) {
		c.SetTheme(dark)
		markdown.View(src, Markdown(dark))
	}, 320, 240)
	fresh.Frame()
	if mounts != 1 {
		t.Fatalf("expected single mount, got %d", mounts)
	}
	if !bytes.Equal(v.Image().Pix, fresh.Image().Pix) {
		t.Fatal("code block kept stale light colors after switching to dark")
	}
}
