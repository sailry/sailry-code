package desktop

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type catalogItem struct {
	id, database, label, kind string
	table                     protocol.DatabaseTable
}

func (w *dbWorkspace) renderCatalog(c *ui.Context) {
	cat := w.catalog
	if cat == nil {
		return
	}
	selected := ui.NewSignal(cat.current)
	expanded := ui.NewSet[string]()
	roots := func() []catalogItem {
		w.catalogVersion.Get()
		rows := make([]catalogItem, len(cat.names))
		for i, name := range cat.names {
			rows[i] = catalogItem{id: fmt.Sprintf("db:%d", i), database: name, label: name, kind: "database"}
		}
		return rows
	}
	children := func(parent catalogItem) []catalogItem {
		if parent.kind != "database" {
			return nil
		}
		db := parent.database
		tables, loaded := cat.tables[db]
		if len(tables) == 0 {
			key := "db_catalog_loading"
			if loaded {
				key = "db_tables_empty"
			} else if cat.failed[db] {
				key = "db_refresh"
			}
			return []catalogItem{{id: parent.id + key, database: db, label: i18n.T(c, key), kind: key}}
		}
		items := make([]catalogItem, len(tables))
		for i, t := range tables {
			items[i] = catalogItem{id: fmt.Sprintf("table:%s:%d", parent.id[3:], i), database: db, label: tableDisplayLabel(db, t), kind: "table", table: t}
		}
		return items
	}
	// Restore expansion without replaying a browse when a retained pane mounts.
	ui.Watch(w.catalogVersion.Get, func(_, _ uint64) {
		var ids []string
		for i, name := range cat.names {
			if cat.isExpanded(name) {
				ids = append(ids, fmt.Sprintf("db:%d", i))
			}
		}
		expanded.Replace(ids...)
		selected.Set(cat.current)
	})
	ui.WatchFunc(expanded.Keys, func(ids, _ []string) {
		for i, name := range cat.names {
			open := slices.Contains(ids, fmt.Sprintf("db:%d", i))
			if open != cat.isExpanded(name) {
				cat.setExpanded(name, open)
				if open {
					w.loadCatalog(cat, &name, false)
				}
			}
		}
	}, slices.Equal[[]string])
	ui.Watch(selected.Get, func(id, _ string) { cat.current = id })
	activate := func(item catalogItem) {
		db := item.database
		switch item.kind {
		case "database":
			selected.Set(item.id)
			expanded.Toggle(item.id)
		case "db_refresh":
			w.loadCatalog(cat, &db, false)
		case "table":
			selected.Set(item.id)
			cat.database = &db
			w.openTableData(db, item.table)
		}
	}
	tree := ui.TreeBase(roots, func(item catalogItem) string { return item.id }, children, func(item catalogItem, r ui.TreeRow) {
		row := r.Element().Label(item.label).Tooltip(item.label).Style(s.Height(28), s.Gap(8), s.Align(s.Center), s.MinWidth(0), s.PaddingEnd(8), s.PaddingStart(8+float32(r.Depth())*16), s.Dynamic(func() s.Attr {
			p := theme.Of(c)
			active := r.Selected()
			return s.Of(s.Radius(p.Radius), s.Background(p.SidebarItem(active, false)), s.Hover(s.Background(p.SidebarItem(active, true))))
		}))
		if r.Depth() > 0 {
			kit.SidebarTreeGuide(c, 16)
		}
		row.OnClick(func() { activate(item) })
		var icon *ui.SVG
		switch item.kind {
		case "database":
			icon = icons.Database
		case "table":
			icon = icons.Table
			row.ContextMenu(func(m *ui.Menu) { w.tableMenu(c, m, cat, item) })
		case "db_refresh":
			icon = icons.RotateCw
		case "db_catalog_loading":
			row.Disabled(true)
			kit.BusySized(c, 13)
		default:
			row.Disabled(true)
		}
		if icon != nil {
			ui.Icon(icon).Style(s.FontSize(15), s.Shrink(0), s.TextColor(func() s.Color { return theme.MutedForeground(c) }))
		}
		ui.Text(item.label).Style(s.FontSize(kit.RowFont), s.SingleLine(true), s.Grow(1), s.MinWidth(0), s.TextColor(func() s.Color {
			p := theme.Of(c)
			if item.kind == "database" || item.kind == "table" {
				return p.Foreground
			}
			return p.SecondaryInk()
		}))
	})
	tree.Expanded(expanded).Select(selected).RowLabel(func(item catalogItem) string { return item.label }).OnActivate(activate).RowHeight(28).Style(s.Size(s.Fill), s.MinHeight(0), s.MinWidth(0), s.Overflow(s.Scroll), s.Padding(4))
	tree.Key("db-catalog")
}

func (w *dbWorkspace) tableMenu(c *ui.Context, m *ui.Menu, cat *dbCatalog, item catalogItem) {
	p := w.openedProfile()
	if p == nil || w.catalog != cat {
		return
	}
	db, t := item.database, item.table
	engine := profileEngine(*p)
	action := func(key string, fn func(string, protocol.DatabaseTable)) {
		m.Item(i18n.T(c, key)).Disabled(w.locked()).OnClick(func() { cat.database = &db; fn(db, t) })
	}
	action("db_table_open", w.openTableData)
	action("db_table_structure", w.openTableStructure)
	m.Separator()
	m.Item(i18n.T(c, "db_table_copy_name")).OnClick(func() { w.writeClipboard(t.Name) })
	m.Item(i18n.T(c, "db_table_copy_select")).OnClick(func() { w.writeClipboard("SELECT * FROM " + sqlTableName(engine, t) + " LIMIT 1000") })
	if engine != string(protocol.DatabaseEnginePostgres) {
		action("db_table_copy_definition", w.copyTableDefinition)
	}
	m.Separator()
	for _, kind := range []string{"clear", "drop"} {
		m.Item(i18n.T(c, "db_table_"+kind)).Danger().Disabled(w.locked() || p.ReadOnly).OnClick(func() { cat.database = &db; w.confirmTableMutation(c, kind, db, t) })
	}
}
