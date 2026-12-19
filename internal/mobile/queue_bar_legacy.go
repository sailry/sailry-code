//go:build !mygo1

package mobile

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (a *app) queueDetails(c *ui.Context, queued []inbox.Message, pending []inbox.Outgoing) {
	t := c.Theme()
	viewport.Scroll(c.Key("messages")).PaddingX(12).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
		for _, m := range queued {
			row := c.Key(m.ID)
			line(row, 0)
			ui.Row(row).MinHeight(63).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(row, queuePreview(m)).FontSize(15).TextColor(t.Text).Grow(1).Basis(0).MinWidth(0).MaxLines(2)
				a.queueAction(row, m, false)
			})
			for i, f := range m.Files {
				a.attachmentView(row.Key(i), f, &m)
			}
		}
		for _, p := range pending {
			row := c.Key(p.ID)
			if p.Turn != "" {
				row = c.Key(p.Turn)
			}
			line(row, 0)
			ui.Row(row).MinHeight(63).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(row, p.Text).FontSize(15).TextColor(t.Text).Grow(1).Basis(0).MinWidth(0).MaxLines(2)
				a.deliveryControl(row, p, false)
			})
		}
	})
}
