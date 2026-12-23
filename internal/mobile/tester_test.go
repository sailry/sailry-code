package mobile

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func newTester(t testing.TB, view func(*ui.Context), w, h int) *ui.Tester {
	t.Helper()
	// Recovery deadlines come from the host clock, not the default 1970 test epoch.
	v := ui.NewTesterWith(func() { view(ui.Current()) }, float32(w), float32(h), ui.TesterOptions{Now: time.Now()})
	t.Cleanup(v.Close)
	return v
}
func testResize(v *ui.Tester, w, h int)                          { v.Resize(float32(w), float32(h)) }
func testAccess(v *ui.Tester, name string) (ui.AccessInfo, bool) { return v.AccessNamed(name) }
func testClickAt(v *ui.Tester, x, y float32)                     { v.ClickAt(ui.Point{X: x, Y: y}) }
func testScroll(v *ui.Tester, x, y, dx, dy float32)              { v.Scroll(ui.Point{X: x, Y: y}, dx, dy) }
func testFingerDown(v *ui.Tester, x, y float32)                  { v.FingerDown(ui.Point{X: x, Y: y}) }
func testFingerMove(v *ui.Tester, x, y float32)                  { v.FingerMove(ui.Point{X: x, Y: y}) }
func testFingerUp(v *ui.Tester, x, y float32)                    { v.FingerUp(ui.Point{X: x, Y: y}) }
func testPress(v *ui.Tester, x, y float32)                       { v.Press(ui.Point{X: x, Y: y}, 0) }
func testMove(v *ui.Tester, x, y float32)                        { v.MoveTo(ui.Point{X: x, Y: y}) }
func testRelease(v *ui.Tester, x, y float32)                     { v.Release(ui.Point{X: x, Y: y}) }
func testFramePending(v *ui.Tester) bool                         { return v.FrameRequested() }
func inboxOffset(a *app) float32                                 { return a.scroll[0].Y() }

const testStart = s.Start

func swipeTester(t testing.TB, width float32, back func()) (*ui.Tester, *ui.ScrollState) {
	offset := ui.NewScrollState()
	v := newTester(t, func(*ui.Context) {
		page := ui.Column().Style(s.Size(s.Fill))
		swipeBack(page, back)
		page.Children(func() {
			ui.Row().TrackScroll(offset).Style(s.Overflow(s.ScrollX), s.Width(s.Fill), s.Height(150)).Children(func() { ui.Box().Style(s.Size(width, 100), s.Shrink(0)) })
			ui.Box().Style(s.Width(s.Fill), s.Grow(1))
		})
	}, 390, 844)
	return v, offset
}
func checklistTester(t testing.TB, th *thread, m *inbox.Message) (*ui.Tester, func()) {
	snapshot := ui.NewSignal(struct{}{})
	v := newTester(t, func(c *ui.Context) {
		th.replyTasks(c, m.ID, func() inbox.Message { snapshot.Get(); return *m }, func() bool { return false })
	}, 390, 700)
	return v, snapshot.Notify
}
func testZoom(b *lightbox, scale, x, y float32) { b.pinch(ui.Pinch{Scale: scale, X: x, Y: y}) }
func testPan(b *lightbox, x, y float32)         { b.move(x, y) }
