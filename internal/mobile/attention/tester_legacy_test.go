//go:build !mygo1

package attention

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

func newTester(t *testing.T, v *View, width, height int, dark bool) *ui.Tester {
	t.Helper()
	return ui.NewTester(func(c *ui.Context) {
		if dark {
			c.SetTheme(ui.DarkTheme())
		}
		ui.Column(c).Fill().Children(func() { v.Draw(c) })
	}, width, height)
}

func clickAt(t *ui.Tester, x, y float32)       { t.ClickAt(x, y) }
func setLocale(_ *ui.Tester, tag string)       { i18n.Set(tag) }
func checklistText(c *ui.Context, text string) { ui.Text(c, text) }
