//go:build !mygo1

package desktop

import (
	"github.com/egoist/mygo/ui"
)

// fillNative adds actions to a right-click menu, the system's.
func fillNative(c *ui.Context, m *ui.Menu, list []action) {
	for _, a := range list {
		switch {
		case a.sep:
			m.Separator()
		case a.sub != nil:
			m.Submenu(a.label, func(m *ui.Menu) { fillNative(c, m, a.sub) }).Disabled(a.disabled)
		default:
			if m.Item(a.label).Checked(a.checked).Disabled(a.disabled).Chosen() {
				a.run(c)
			}
		}
	}
}
