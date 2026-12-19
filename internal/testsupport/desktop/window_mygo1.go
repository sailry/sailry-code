//go:build mygo1

package desktop

import "github.com/egoist/mygo/ui"

func (w *Window) mount() {
	w.Tester = ui.NewTesterWith(func() {
		c := ui.Current()
		ui.Effect(func() {
			size := c.Size().Get()
			zoom := c.Zoom()
			w.bounds = ui.Rect{W: size.Width * zoom, H: size.Height * zoom}
		})
		w.App.View(c)
	}, Width, Height, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	w.T.Cleanup(w.Tester.Close)
}

// Notify projects direct test changes to the shell model on the UI thread.
func (w *Window) Notify() { w.App.Notify() }

// Click presses the center of an accessible element.
func (w *Window) Click(entry ui.AccessInfo) {
	w.Tester.ClickAt(entry.Bounds.Center())
}

// Resize changes the acceptance window size in DIPs.
func (w *Window) Resize(width, height int) {
	w.Tester.Resize(float32(width), float32(height))
}

// RightClickAt opens the context menu at a point in the window.
func (w *Window) RightClickAt(p ui.Point) {
	w.Tester.RightClickAt(p)
}
