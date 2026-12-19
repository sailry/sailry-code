//go:build mygo1

package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

func unavailable(c *ui.Context) {
	kit.Result(c, kit.ResultProps{Icon: icons.Terminal, Title: i18n.T(c, "unavailable")}).Style(style.Grow(1), style.Justify(style.Center))
}

func (w *window) bindSlotChanges(binding native.WindowContext) {
	if binding.App != nil {
		w.notifySlots = binding.App.Notify
	}
}
