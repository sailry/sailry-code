package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

func sailryRow(s screen) recipientRow {
	for _, row := range s.Recipients {
		if row.Key == sailry {
			row.Name, row.nameKey = "Sailry", assistantBotNameKey
			return row
		}
	}
	return recipientRow{Key: sailry, Name: "Sailry", nameKey: assistantBotNameKey}
}

func (p *workbench) chatSidebarSections(c *ui.Context, a screenActions) []native.SidebarSection {
	row := sailryRow(p.projection)
	return []native.SidebarSection{{
		Key: "assistant-bots", Title: i18n.T(c, "assistant_bots"),
		Rows: []native.SidebarSectionRow{{
			Key: sailry, Title: row.displayName(c),
			Selected: p.active && p.activeView() == viewRecipient,
			Leading:  func(c *ui.Context) { navGlyph(c, row, metricsOf(c).mark) },
			Open:     func() { a.Select(sailry) },
		}},
	}}
}
