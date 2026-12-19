//go:build mygo1

package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (v *resourceViews) renderTerminal(c *ui.Context, id protocol.TerminalID) {
	mounted, ok := v.terminalView(id)
	if !ok {
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill))
		return
	}
	ui.Column().Key("ssh-terminal-"+id.String()).Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0)).Children(func() {
		mounted.Render(c)
	})
}
