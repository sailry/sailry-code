//go:build mygo1

package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// The shell samples slot availability on Notify. The mounted controls follow
// the active profile directly, even when the shell keeps its details pane.
func (w *dbWorkspace) slots() native.WorkspaceSlots {
	id := w.active.Peek()
	slots := native.WorkspaceSlots{
		PreferenceKey: preferenceKey, MinNavigationWidth: 220, MinDetailsWidth: 320,
		Navigation: w.sidebar.render,
		Title:      func(c *ui.Context) { ui.Text(i18n.T(c, "db_title")).Style(s.FontSize(kit.RowFont), s.SingleLine(true)) },
		Header: func(c *ui.Context) {
			ui.Dynamic(func() {
				kit.IconButton(c, icons.Table, i18n.T(c, "db_tables_panel"), 28, w.catalogOpen.Get() && w.active.Get() != (protocol.DatabaseID{})).Key("db-catalog-toggle").Style(s.Shrink(0)).Disabled(func() bool { return w.active.Get() == (protocol.DatabaseID{}) || w.lockedUI.Get() }).OnClick(func() { w.catalogOpen.Set(!w.catalogOpen.Peek()) })
			})
			kit.IconButton(c, icons.RotateCw, i18n.T(c, "db_refresh"), 28, false).Key("db-refresh-catalog").Style(s.Shrink(0)).Disabled(func() bool { return w.active.Get() == (protocol.DatabaseID{}) || w.loading.Get() || w.lockedUI.Get() }).OnClick(func() {
				if w.catalog != nil && w.openedProfile() != nil && !w.catalog.isLoading() && !w.locked() {
					w.loadCatalog(w.catalog, nil, true)
				}
			})
		}, Close: func(*ui.Context) { w.closeOpenedTab() },
	}
	if id == (protocol.DatabaseID{}) {
		return slots
	}
	slots.Tabs = func(c *ui.Context) {
		ui.Dynamic(func() {
			id := w.active.Get()
			if id == (protocol.DatabaseID{}) {
				return
			}
			label := i18n.T(c, "db_close")
			kit.NavigationTabs(c, []kit.NavigationTab{{ID: id.String(), Label: w.tabName.Get(), Icon: icons.HardDrive, Closable: true, CloseDisabled: w.operation.Get().kind != "", CloseLabel: label}}, kit.NavigationTabsProps{
				Selected: id.String(), CloseLabel: label, MaxWidth: 180,
				Select: func(key string) {
					if key == w.opened.String() && w.pending == nil {
						w.home = false
						w.changed(changeConnection)
					}
				},
				Close: func(key string) {
					if key == w.opened.String() {
						w.closeOpenedTab()
					}
				},
			})
		})
	}
	slots.DetailsLabel = "db_assistant"
	slots.Details = func(c *ui.Context) {
		ui.DynamicOn(w.active.Get, func(id protocol.DatabaseID) {
			if mounted := w.assistant.ensureMounted(id); mounted.Render != nil {
				ui.Column().Key("db-assistant-panel").Style(s.Size(s.Fill), s.MinHeight(0), s.MinWidth(0)).Children(func() { mounted.Render(c) })
			}
		})
	}
	slots.DetailsHeader = func(c *ui.Context) {
		ui.DynamicOn(w.active.Get, func(id protocol.DatabaseID) { w.assistant.renderHeader(c, id, i18n.T(c, "db_assistant")) })
	}
	return slots
}
