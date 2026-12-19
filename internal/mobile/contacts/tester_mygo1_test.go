//go:build mygo1

package contacts

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func newTester(t testing.TB, v *View, w, h int) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Size(s.Fill)).Children(func() { v.Draw(ui.Current()) })
	}, float32(w), float32(h))
	t.Cleanup(tt.Close)
	return tt
}

func scrollForm(tt *ui.Tester) {
	p := ui.Point{X: 155, Y: 435}
	tt.MoveTo(p)
	tt.Scroll(p, 0, 460)
}
func scrollY(v *View) float32             { return v.scroll.Y() }
func buttonSelected(a ui.AccessInfo) bool { return a.Selected }
