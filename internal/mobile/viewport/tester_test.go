package viewport

import (
	"image"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func newTester(t testing.TB, view func(*ui.Context), w, h float32) *ui.Tester {
	t.Helper()
	v := ui.NewTester(func() { view(ui.Current()) }, w, h)
	t.Cleanup(v.Close)
	return v
}

func edgeImage(v *ui.Tester) *image.RGBA {
	// Only service a repaint requested by the post-present scroll binding.
	if v.FrameRequested() {
		v.Frame()
	}
	return v.Image()
}
func clickAt(v *ui.Tester, x, y float32) { v.ClickAt(ui.Point{X: x, Y: y}) }
func resize(v *ui.Tester, w, h int)      { v.Resize(float32(w), float32(h)) }
func testRow(*ui.Context) ui.Element     { return ui.Row().Style(s.Width(s.Fill)) }
func testPage(*ui.Context) ui.Element {
	return ui.Column().Style(s.Size(s.Fill), s.Background(s.Palette.Background))
}
func testMarkdown(c *ui.Context, source string) {
	ui.DynamicOn(c.Theme, func(theme *ui.Theme) { markdown.View(source, Markdown(theme)) })
}
func fillTest(e ui.Element) ui.Element { return e.Style(s.Size(s.Fill)) }
func tallBox(*ui.Context) {
	ui.Box().Style(s.Height(420), s.Width(s.Fill), s.Background(s.Hex("#6d74d9")))
}
func scrollTest(v *ui.Tester, dy float32) {
	p := ui.Point{X: 80, Y: 60}
	v.MoveTo(p)
	v.Scroll(p, 0, dy)
}

type testList struct{ *ui.ListElement[int, int] }

func (l *testList) mount(c *ui.Context) ui.Element {
	l.ListElement = ui.List([]int{0, 1}, func(i int) int { return i }, func(int, ui.ListRow) { tallBox(c) })
	return l.Element
}
func (l *testList) start() { l.ScrollTo(0, s.Start) }

// Native Visible returns a half-open interval. The shared assertion uses
// the inclusive index of the final visible row.
func (l *testList) Visible() (int, int) {
	first, end := l.ListElement.Visible()
	return first, end - 1
}

func segmentTester(t testing.TB, labels []string, selected *int, disabled *bool) (*ui.Tester, func()) {
	t.Helper()
	index, busy := ui.NewSignal(*selected), ui.NewSignal(*disabled)
	v := newTester(t, func(c *ui.Context) {
		Segments(c, labels, index.Get, busy, func(i int) { *selected = i; index.Set(i) })
	}, 288, 60)
	return v, func() { busy.Set(true) }
}

func filterFrames(t testing.TB, run func(searchOwner)) func() {
	t.Helper()
	frame := ui.NewSignal(0)
	v := newTester(t, func(*ui.Context) {
		var cache TextSearch
		ui.Effect(func() { frame.Get(); run(&cache) })
	}, 320, 600)
	return func() { frame.Set(frame.Peek() + 1); v.Frame() }
}
