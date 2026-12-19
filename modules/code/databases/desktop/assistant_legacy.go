//go:build !mygo1

package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (a *assistantView) renderBody(c *ui.Context, id protocol.DatabaseID) {
	mounted := a.ensureMounted(id)
	if mounted.Render == nil {
		return
	}
	ui.Column(c.Key("db-assistant-panel")).Fill().MinWidth(0).MinHeight(0).Children(func() {
		mounted.Render(c)
	})
}
