//go:build mygo1

package resources

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type testRole = ui.AccessRole
type resourceTester struct{ *ui.Tester }

const startLine = s.Start

func newTester(t testing.TB, v *View, w, h int) *resourceTester {
	tt := ui.NewTester(func() { v.Draw(ui.Current()) }, float32(w), float32(h))
	t.Cleanup(tt.Close)
	return &resourceTester{tt}
}
func detailTester(t testing.TB, v *View, w, h int) *resourceTester {
	tt := ui.NewTester(func() {
		c := ui.Current()
		v.mount(c)
		ui.Column().Style(s.Size(s.Fill)).Children(func() { v.drawDetail(c) })
	}, float32(w), float32(h))
	t.Cleanup(tt.Close)
	return &resourceTester{tt}
}
func (tt *resourceTester) ClickAt(x, y float32)    { tt.Tester.ClickAt(ui.Point{X: x, Y: y}) }
func (tt *resourceTester) Move(x, y float32)       { tt.MoveTo(ui.Point{X: x, Y: y}) }
func (tt *resourceTester) FingerDown(x, y float32) { tt.Tester.FingerDown(ui.Point{X: x, Y: y}) }
func (tt *resourceTester) FingerMove(x, y float32) { tt.Tester.FingerMove(ui.Point{X: x, Y: y}) }
func (tt *resourceTester) FingerUp(x, y float32)   { tt.Tester.FingerUp(ui.Point{X: x, Y: y}) }
func (tt *resourceTester) Scroll(x, y, dx, dy float32) {
	tt.Move(x, y)
	tt.Tester.Scroll(ui.Point{X: x, Y: y}, dx, dy)
}
func (tt *resourceTester) SetSize(w, h int) { tt.Resize(float32(w), float32(h)) }
func highlightedSpan(span ui.Span) bool     { return s.Resolve(span.Style).Background().A > 0 }
func visibleRows(state *listState) (int, int) {
	start, end := state.list.Visible()
	return start, end - 1
}
