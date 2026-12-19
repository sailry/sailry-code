//go:build !mygo1

package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (v *resourceViews) renderTerminal(c *ui.Context, id protocol.TerminalID) {
	mounted, ok := v.terminalView(id)
	if !ok {
		ui.Box(c).Fill()
		return
	}
	ui.Column(c.Key("ssh-terminal-" + id.String())).Fill().MinWidth(0).MinHeight(0).Children(func() {
		mounted.Render(c)
	})
}
