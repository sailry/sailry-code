package desktop

import (
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type reportReference struct {
	node    protocol.NodeID
	project protocol.ProjectID
	id      uint64
}

// screenProjectName is a chartered project's name.
func screenProjectName(s screen, id protocol.ProjectID) string {
	for _, row := range s.CharterProjects {
		if row.ProjectID == id {
			return row.Name
		}
	}
	return ""
}

func renderReportBulletSection(c *ui.Context, key, heading string, lines []string) {
	if len(lines) == 0 {
		return
	}
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key(key)).FillWidth().Gap(kit.TitleGap).Children(func() {
		ui.Text(c.Key("heading"), heading).FontSize(kit.RowFont).TextColor(p.MutedForeground).SingleLine()
		for i, line := range lines {
			ui.Row(c.Key(i)).FillWidth().Gap(m.item).AlignItems(ui.Start).Children(func() {
				ui.Text(c.Key("dot"), "•").FontSize(kit.RowFont).TextColor(p.Description()).Shrink(0)
				ui.Text(c.Key("line"), line).FontSize(kit.RowFont).LineHeight(1.45).TextColor(p.Foreground).Grow(1).Shrink(1).MinWidth(0)
			})
		}
	})
}
