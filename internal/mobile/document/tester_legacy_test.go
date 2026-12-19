//go:build !mygo1

package document

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func overlayTester(_ *testing.T, body func(*ui.Context)) (*ui.Tester, func(bool)) {
	shown := true
	v := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill()
		if shown {
			body(c)
		}
	}, 390, 844)
	return v, func(on bool) { shown = on }
}
func columnTester(_ *testing.T, body func(*ui.Context, ui.Element), w, h int) *ui.Tester {
	return ui.NewTester(func(c *ui.Context) {
		col := ui.Column(c).Fill()
		col.Children(func() { body(c, col) })
	}, w, h)
}
func markdownTester(t *testing.T, text string, links Links) (*ui.Tester, func() bool) {
	var selected bool
	v := columnTester(t, func(c *ui.Context, col ui.Element) {
		md := markdown.View(c, text, links.Markdown(c, col)).Selectable()
		selected = len(md.SelectedTexts()) != 0
	}, 390, 844)
	return v, func() bool { return selected }
}
func testActionBar(c *ui.Context)               { ui.Box(c).FillWidth().Height(52) }
func previewY(r *Reader) float32                { return r.scroll.Y }
func sourceVisible(r *Reader) (int, int)        { return r.source.Visible() }
func scrollTest(v *ui.Tester, x, y, dy float32) { v.Scroll(x, y, 0, dy) }
func clickTest(v *ui.Tester, x, y float32)      { v.ClickAt(x, y) }
func dragTest(v *ui.Tester, x0, y0, x, y float32) {
	v.Press(x0, y0)
	v.Move(x, y)
	v.Release(x, y)
}
func tapTest(v *ui.Tester, x, y float32) {
	v.FingerDown(x, y)
	v.Advance(50 * time.Millisecond)
	v.FingerUp(x, y)
	v.Advance(800 * time.Millisecond)
}
