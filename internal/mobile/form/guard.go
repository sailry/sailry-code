// Package form coordinates text input with native mobile keyboards.
package form

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

// Guard checks composition at click time, even for a header built before
// its fields. Give the action KeepFocus so it does not cancel marked text.
func (f *Fields) Guard(c *ui.Context, submit func()) func() {
	return func() {
		if f.IsComposing() {
			c.Toast(i18n.T("form_finish_composing"))
			return
		}
		submit()
	}
}
