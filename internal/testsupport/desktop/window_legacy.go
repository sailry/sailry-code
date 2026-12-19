//go:build !mygo1

package desktop

import "github.com/egoist/mygo/ui"

func (w *Window) mount() {
	w.Tester = ui.NewTesterWith(func(c *ui.Context) {
		width, height := c.Size()
		zoom := c.Zoom()
		w.bounds = ui.Rect{W: width * zoom, H: height * zoom}
		w.App.View(c)
	}, Width, Height, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
}

// Notify needs no signal: the immediate-mode shell reads the model every frame.
func (w *Window) Notify() {}

// Click presses the center of an accessible element.
func (w *Window) Click(entry ui.AccessInfo) {
	b := entry.Bounds
	w.Tester.ClickAt(b.X+b.W/2, b.Y+b.H/2)
}

// Resize changes the acceptance window size in DIPs.
func (w *Window) Resize(width, height int) {
	w.Tester.SetSize(width, height)
}

// RightClickAt opens the context menu at a point in the window.
func (w *Window) RightClickAt(p ui.Point) {
	w.Tester.RightClickAt(p.X, p.Y)
}
