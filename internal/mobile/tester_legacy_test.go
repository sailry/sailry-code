//go:build !mygo1

package mobile

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func newTester(t testing.TB, view func(*ui.Context), w, h int) *ui.Tester {
	t.Helper()
	return ui.NewTester(view, w, h)
}
func testResize(v *ui.Tester, w, h int)                          { v.SetSize(w, h) }
func testAccess(v *ui.Tester, name string) (ui.AccessInfo, bool) { return v.Access(name) }
func testClickAt(v *ui.Tester, x, y float32)                     { v.ClickAt(x, y) }
func testScroll(v *ui.Tester, x, y, dx, dy float32)              { v.Scroll(x, y, dx, dy) }
func testFingerDown(v *ui.Tester, x, y float32)                  { v.FingerDown(x, y) }
func testFingerMove(v *ui.Tester, x, y float32)                  { v.FingerMove(x, y) }
func testFingerUp(v *ui.Tester, x, y float32)                    { v.FingerUp(x, y) }
func testPress(v *ui.Tester, x, y float32)                       { v.Press(x, y) }
func testMove(v *ui.Tester, x, y float32)                        { v.Move(x, y) }
func testRelease(v *ui.Tester, x, y float32)                     { v.Release(x, y) }
func testFramePending(v *ui.Tester) bool                         { return v.FramePending() }
func inboxOffset(a *app) float32                                 { return a.scroll[0].Y }
func (a *app) inboxVisible() (int, int)                          { return a.list.Visible() }

const testStart = ui.Start

func swipeTester(t testing.TB, back func()) *ui.Tester {
	return newTester(t, func(c *ui.Context) {
		page := ui.Column(c).Fill()
		if swipeBack(page, 390) {
			back()
		}
		page.Children(func() {
			ui.ScrollHorizontal(c).FillWidth().Height(150).Children(func() { ui.Box(c).Width(1000).Height(100) })
			ui.Box(c).FillWidth().Grow(1)
		})
	}, 390, 844)
}
func checklistTester(t testing.TB, th *thread, m *inbox.Message) (*ui.Tester, func()) {
	return newTester(t, func(c *ui.Context) { th.checklist(c, *m) }, 390, 700), func() {}
}
func testZoom(b *lightbox, scale, x, y float32) {
	b.input(ui.InputEvent{Kind: ui.InputZoom, Scale: scale, X: x, Y: y})
}
func testPan(b *lightbox, x, y float32) {
	b.input(ui.InputEvent{Kind: ui.InputPointerMove, X: x, Y: y})
}
