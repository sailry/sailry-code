//go:build !mygo1

package viewport

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func newTester(t testing.TB, view func(*ui.Context), w, h float32) *ui.Tester {
	t.Helper()
	return ui.NewTester(view, int(w), int(h))
}

func edgeImage(v *ui.Tester) *image.RGBA        { return v.Image() }
func clickAt(v *ui.Tester, x, y float32)        { v.ClickAt(x, y) }
func resize(v *ui.Tester, w, h int)             { v.SetSize(w, h) }
func testRow(c *ui.Context) ui.Element          { return ui.Row(c).FillWidth() }
func testPage(c *ui.Context) ui.Element         { return ui.Column(c).Fill().Background(c.Theme().Background) }
func testMarkdown(c *ui.Context, source string) { markdown.View(c, source, Markdown(c.Theme())) }
func fillTest(e ui.Element) ui.Element          { return e.Fill() }
func tallBox(c *ui.Context)                     { ui.Box(c).Height(420).FillWidth().Background(ui.Hex("#6d74d9")) }
func scrollTest(v *ui.Tester, dy float32) {
	v.Move(80, 60)
	v.Scroll(80, 60, 0, dy)
}

type testList struct{ ui.ListState }

func (l *testList) mount(c *ui.Context) ui.Element {
	return ui.List(c, &l.ListState, 2, func(int) { tallBox(c) })
}
func (l *testList) start() { l.ScrollTo(0, ui.Start) }

func segmentTester(t testing.TB, labels []string, selected *int, disabled *bool) (*ui.Tester, func()) {
	t.Helper()
	v := newTester(t, func(c *ui.Context) {
		Segments(c, labels, *selected, *disabled, func(i int) { *selected = i })
	}, 288, 60)
	return v, func() { *disabled = true }
}

func filterFrames(t testing.TB, run func(searchOwner)) func() {
	t.Helper()
	v := newTester(t, func(c *ui.Context) { run(ui.Box(c)) }, 320, 600)
	return v.Frame
}
