package desktop

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type dbCatalog struct {
	profile  protocol.DatabaseProfile
	names    []string
	tables   map[string][]protocol.DatabaseTable
	expanded map[string]*bool
	loading  map[string]bool
	failed   map[string]bool
	database *string
	current  string
}

func newDBCatalog(profile protocol.DatabaseProfile) *dbCatalog {
	return &dbCatalog{
		profile:  profile,
		tables:   map[string][]protocol.DatabaseTable{},
		expanded: map[string]*bool{},
		loading:  map[string]bool{},
		failed:   map[string]bool{},
	}
}

func (cat *dbCatalog) isLoading() bool {
	return len(cat.loading) > 0
}

func (cat *dbCatalog) expandState(name string) *bool {
	if b, ok := cat.expanded[name]; ok {
		return b
	}
	v := false
	cat.expanded[name] = &v
	return &v
}

func (cat *dbCatalog) isExpanded(name string) bool {
	b, ok := cat.expanded[name]
	return ok && *b
}

func (cat *dbCatalog) setExpanded(name string, open bool) {
	b := cat.expandState(name)
	*b = open
}

func (cat *dbCatalog) expandedNames() []string {
	var out []string
	for _, name := range cat.names {
		if cat.isExpanded(name) {
			out = append(out, name)
		}
	}
	for name, b := range cat.expanded {
		if b != nil && *b && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func (cat *dbCatalog) applyCatalog(data protocol.DatabaseCatalog, reset bool) {
	if reset {
		cat.tables = map[string][]protocol.DatabaseTable{}
		cat.names = nil
		cat.expanded = map[string]*bool{}
		cat.current = ""
	}
	if data.Kind == "databases" {
		if list, ok := protocol.DataAs[[]string](data.Data); ok {
			cat.names = slices.Clone(list)
		}
		return
	}
	if payload, ok := protocol.DataAs[protocol.DatabaseCatalogTablesPayload](data.Data); ok {
		cat.tables[payload.Database] = slices.Clone(payload.Tables)
		if !slices.Contains(cat.names, payload.Database) {
			cat.names = append(cat.names, payload.Database)
		}
	}
}

func tableDisplayLabel(dbName string, table protocol.DatabaseTable) string {
	if table.Schema == "main" || table.Schema == dbName || table.Schema == "" {
		return table.Name
	}
	return table.Schema + "." + table.Name
}

func (w *dbWorkspace) renderCatalog(c *ui.Context) {
	cat := w.catalog
	profile := w.openedProfile()
	if w.home || profile == nil || cat == nil {
		return
	}
	p := theme.Of(c)
	locked := w.locked()
	engine := profileEngine(*profile)

	ui.Column(c.Key("db-catalog")).Fill().MinWidth(0).MinHeight(0).Children(func() {
		ui.Scroll(c).Fill().MinWidth(0).Padding(4).Children(func() {
			tree := ui.TreeBase(c)
			tree.Root.Gap(1).FillWidth().Children(func() {
				for dbIdx, name := range cat.names {
					dbName := name
					dbID := fmt.Sprintf("db:%d", dbIdx)
					open := cat.expandState(dbName)
					before := *open
					c.Key(dbID)
					parts := tree.Item(open)
					active := cat.current == dbID
					row := parts.Row.Label(dbName).Height(28).Gap(8).PaddingX(8).MinWidth(0).Radius(p.Radius).Tooltip(dbName)
					row.PaddingStart(8).AccessSelected(active)
					if active {
						row.Background(p.SidebarItem(true, false))
					} else if row.Hovered() {
						row.Background(p.SidebarItem(false, true))
					}
					row.Children(func() {
						ui.Icon(c, icons.Database).Size(15, 15).Shrink(0).TextColor(p.MutedForeground)
						ui.Text(c, dbName).FontSize(kit.RowFont).SingleLine().Grow(1).MinWidth(0).TextColor(p.Foreground)
					})
					if row.Clicked() {
						cat.current = dbID
						*open = !*open
					}
					if before != *open {
						if *open {
							target := dbName
							w.loadCatalog(cat, &target, false)
						}
					}
					parts.Group(func() {
						kit.SidebarTreeGuide(c, 16)
						tables, loaded := cat.tables[dbName]
						if !loaded {
							if cat.failed[dbName] {
								retryID := fmt.Sprintf("retry:%d", dbIdx)
								c.Key(retryID)
								rParts := tree.Item(nil)
								rRow := rParts.Row.Label(i18n.T(c, "db_refresh")).Height(28).Gap(8).MarginStart(20).PaddingStart(4).PaddingEnd(8).MinWidth(0).Radius(p.Radius)
								if rRow.Hovered() {
									rRow.Background(p.SidebarItem(false, true))
								}
								rRow.Children(func() {
									ui.Icon(c, icons.RotateCw).Size(14, 14).Shrink(0).TextColor(p.MutedForeground)
									ui.Text(c, i18n.T(c, "db_refresh")).FontSize(kit.RowFont).SingleLine().Grow(1).MinWidth(0).TextColor(p.MutedForeground)
								})
								if rRow.Clicked() {
									target := dbName
									w.loadCatalog(cat, &target, false)
								}
							} else {
								loadID := fmt.Sprintf("loading:%d", dbIdx)
								c.Key(loadID)
								lParts := tree.Item(nil)
								lRow := lParts.Row.Label(i18n.T(c, "db_catalog_loading")).Height(28).Gap(8).MarginStart(20).PaddingStart(4).PaddingEnd(8).MinWidth(0).Radius(p.Radius).Disabled(true)
								lRow.Children(func() {
									kit.BusySized(c, 13)
									ui.Text(c, i18n.T(c, "db_catalog_loading")).FontSize(kit.RowFont).SingleLine().Grow(1).MinWidth(0).TextColor(p.MutedForeground)
								})
							}
							return
						}
						if len(tables) == 0 {
							emptyID := fmt.Sprintf("empty:%d", dbIdx)
							c.Key(emptyID)
							eParts := tree.Item(nil)
							eRow := eParts.Row.Label(i18n.T(c, "db_tables_empty")).Height(28).Gap(8).MarginStart(20).PaddingStart(4).PaddingEnd(8).MinWidth(0).Radius(p.Radius).Disabled(true)
							eRow.Children(func() {
								ui.Text(c, i18n.T(c, "db_tables_empty")).FontSize(kit.RowFont).SingleLine().Grow(1).MinWidth(0).TextColor(p.SecondaryInk())
							})
							return
						}
						for tIdx, tbl := range tables {
							table := tbl
							tableID := fmt.Sprintf("table:%d:%d", dbIdx, tIdx)
							label := tableDisplayLabel(dbName, table)
							c.Key(tableID)
							tParts := tree.Item(nil)
							tActive := cat.current == tableID
							tRow := tParts.Row.Label(label).Height(28).Gap(8).MarginStart(20).PaddingStart(4).PaddingEnd(8).MinWidth(0).Radius(p.Radius).Tooltip(label)
							tRow.AccessSelected(tActive)
							if tActive {
								tRow.Background(p.SidebarItem(true, false))
							} else if tRow.Hovered() {
								tRow.Background(p.SidebarItem(false, true))
							}
							tRow.Children(func() {
								ui.Icon(c, icons.Table).Size(15, 15).Shrink(0).TextColor(p.MutedForeground)
								ui.Text(c, label).FontSize(kit.RowFont).SingleLine().Grow(1).MinWidth(0).TextColor(p.Foreground)
							})
							if tRow.Clicked() {
								cat.current = tableID
								dbCopy := dbName
								cat.database = &dbCopy
								w.openTableData(dbName, table)
							}
							tRow.ContextMenu(func(m *ui.Menu) {
								readOnly := profile.ReadOnly
								if m.Item(i18n.T(c, "db_table_open")).Disabled(locked).Chosen() {
									dbCopy := dbName
									cat.database = &dbCopy
									w.openTableData(dbName, table)
								}
								if m.Item(i18n.T(c, "db_table_structure")).Disabled(locked).Chosen() {
									dbCopy := dbName
									cat.database = &dbCopy
									w.openTableStructure(dbName, table)
								}
								m.Separator()
								if m.Item(i18n.T(c, "db_table_copy_name")).Chosen() {
									w.writeClipboard(table.Name)
								}
								if m.Item(i18n.T(c, "db_table_copy_select")).Chosen() {
									w.writeClipboard("SELECT * FROM " + sqlTableName(engine, table) + " LIMIT 1000")
								}
								if engine != string(protocol.DatabaseEnginePostgres) {
									if m.Item(i18n.T(c, "db_table_copy_definition")).Disabled(locked).Chosen() {
										dbCopy := dbName
										cat.database = &dbCopy
										w.copyTableDefinition(dbName, table)
									}
								}
								m.Separator()
								if m.Item(i18n.T(c, "db_table_clear")).Danger().Disabled(locked || readOnly).Chosen() {
									dbCopy := dbName
									cat.database = &dbCopy
									w.confirmTableMutation(c, "clear", dbName, table)
								}
								if m.Item(i18n.T(c, "db_table_drop")).Danger().Disabled(locked || readOnly).Chosen() {
									dbCopy := dbName
									cat.database = &dbCopy
									w.confirmTableMutation(c, "drop", dbName, table)
								}
							})
						}
					})
				}
			})
		})
	})
}
