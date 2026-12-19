//go:build !mygo1

package updates

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func newScreen(_ *testing.T, v *View, w, h int) *ui.Tester {
	return ui.NewTester(func(c *ui.Context) { ui.Column(c).Fill().Children(func() { v.Draw(c) }) }, w, h)
}
