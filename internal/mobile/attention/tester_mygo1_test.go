//go:build mygo1

package attention

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

func newTester(t *testing.T, v *View, width, height float32, dark bool) *ui.Tester {
	t.Helper()
	screen := ui.NewTester(func() {
		c := ui.Current()
		if dark {
			c.SetTheme(ui.DarkTheme())
		}
		ui.Column().Style(s.Size(s.Fill)).Children(func() { v.Draw(c) })
	}, width, height)
	t.Cleanup(screen.Close)
	// Click targets are asserted at their resting positions, not during sheet entry.
	screen.SetReduceMotion(true)
	return screen
}
func clickAt(t *ui.Tester, x, y float32)       { t.ClickAt(ui.Point{X: x, Y: y}) }
func setLocale(t *ui.Tester, tag string)       { i18n.Set(tag); t.SetLocale(tag) }
func checklistText(_ *ui.Context, text string) { ui.Text(text) }
