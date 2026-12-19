//go:build mygo1

package document

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func TestMovieFailureUpdatesMountedSlot(t *testing.T) {
	var fail func()
	var closed bool
	v := columnTester(t, func(c *ui.Context, _ ui.Element) {
		state := &moviePlayer{cancel: func() { closed = true }}
		slot := webSlot(c)
		slot.Children(func() { ui.Text("Playing") })
		fail = movieFailure(c, nil, slot, state)
	}, 320, 580)
	if !v.HasText("Playing") || closed {
		t.Fatal("missing player")
	}
	fail()
	v.Frame()
	if !closed || v.HasText("Playing") || !v.HasText("Couldn't load preview") {
		t.Fatal("failed player was not released", v.Texts())
	}
}

func overlayTester(t *testing.T, body func(*ui.Context)) (*ui.Tester, func(bool)) {
	shown := ui.NewSignal(true)
	v := ui.NewTester(func() {
		ui.Column().Style(s.Size(s.Fill))
		ui.Show(shown, func() { body(ui.Current()) })
	}, 390, 844)
	t.Cleanup(v.Close)
	return v, func(on bool) { shown.Set(on) }
}
func columnTester(t *testing.T, body func(*ui.Context, ui.Element), w, h float32) *ui.Tester {
	v := ui.NewTester(func() {
		col := ui.Column().Style(s.Size(s.Fill))
		col.Children(func() { body(ui.Current(), col) })
	}, w, h)
	t.Cleanup(v.Close)
	return v
}
func markdownTester(t *testing.T, text string, links Links) (*ui.Tester, func() bool) {
	var md *markdown.ViewElement
	v := columnTester(t, func(c *ui.Context, col ui.Element) {
		md = markdown.View(text, links.Markdown(c, col))
	}, 390, 844)
	return v, func() bool { return len(md.SelectedTexts()) != 0 }
}
func testActionBar(*ui.Context)          { ui.Box().Style(s.Width(s.Fill), s.Height(52)) }
func previewY(r *Reader) float32         { return r.scroll.Y() }
func sourceVisible(r *Reader) (int, int) { return r.lines.Visible() }
func scrollTest(v *ui.Tester, x, y, dy float32) {
	p := ui.Point{X: x, Y: y}
	v.MoveTo(p)
	v.Scroll(p, 0, dy)
}
func clickTest(v *ui.Tester, x, y float32) { v.ClickAt(ui.Point{X: x, Y: y}) }
func dragTest(v *ui.Tester, x0, y0, x, y float32) {
	p := ui.Point{X: x, Y: y}
	v.Press(ui.Point{X: x0, Y: y0}, 0)
	v.MoveTo(p)
	v.Release(p)
}
func tapTest(v *ui.Tester, x, y float32) {
	p := ui.Point{X: x, Y: y}
	v.FingerDown(p)
	v.Advance(50 * time.Millisecond)
	v.FingerUp(p)
	v.Advance(800 * time.Millisecond)
}
