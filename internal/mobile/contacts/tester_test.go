//go:build !mygo1

package contacts

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func newTester(_ testing.TB, v *View, w, h int) *ui.Tester {
	return ui.NewTester(func(c *ui.Context) { ui.Column(c).Fill().Children(func() { v.Draw(c) }) }, w, h)
}

func scrollForm(tt *ui.Tester)            { tt.Scroll(155, 435, 0, 460) }
func scrollY(v *View) float32             { return v.scroll.Y }
func buttonSelected(a ui.AccessInfo) bool { return a.Checked }
