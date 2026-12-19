//go:build !mygo1

package settings

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func newScreen(_ *testing.T, page *View, w, h int, reduced bool) *ui.Tester {
	return ui.NewTesterWith(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { page.Draw(c) })
	}, w, h, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: reduced}})
}

func hasAccess(v *ui.Tester, name string) bool { _, ok := v.Access(name); return ok }
func scroll(v *ui.Tester, x, y, dy float32)    { v.Scroll(x, y, 0, dy) }
