//go:build !mygo1

package term

import "github.com/egoist/mygo/ui"

type termTester = ui.Tester

func newTermTester(v *View, w, h int, header float32) *termTester {
	if header == 0 {
		return ui.NewTester(v.Draw, w, h)
	}
	return ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			ui.Row(c).Height(header).Shrink(0).Children(func() { v.HeaderAction(c) })
			v.Draw(c)
		})
	}, w, h)
}
