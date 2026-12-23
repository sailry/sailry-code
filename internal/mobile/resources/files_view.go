package resources

import (
	"io/fs"
	"path"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (v *View) drawFiles(c *ui.Context) {
	if v.client != nil && v.tree != "" || v.sample != nil {
		t := &s.Palette
		ui.Row().Style(s.Width(s.Fill), s.Height(44), s.Shrink(0), s.Radius(14), s.ClipInset(s.Inset{Radius: 14}), s.Align(s.Center), s.Background(t.Surface)).Children(func() {
			var inputs form.Fields
			b := v.signals
			submit := inputs.Guard(c, v.event(v.search))
			ui.Box().Style(s.Size(44), centered).KeepFocus().Role(ui.RoleButton).Label(i18n.T("common_search")).Disabled(b.busy).OnClick(submit).Children(func() { glyph(c, viewport.SearchIcon, 18, t.TextMuted) })
			label := i18n.T("file_search_file_contents")
			input := inputs.Input(b.query).Placeholder(label).Keyboard(ui.KeyboardSearch).ReturnKey(ui.ReturnSearch).ReadOnly(b.busy).OnSubmit(submit).OnChange(func() { v.query = b.query.Peek() })
			input.Label(label).Style(s.FontSize(15), s.Grow(1), s.Basis(0), s.Height(44), s.BorderWidth(0), s.Padding(0), s.Background(t.Surface))
			ui.Show(func() bool { return (b.query.Get() != "" || b.matches.Get()) && !input.Composing() }, func() {
				ui.DynamicOn(b.busy.Get, func(busy bool) {
					viewport.ClearSearch(c, busy, v.event(func() { v.query = ""; v.search() }))
				})
			})
		})
	}
	// Decode the collection once per host result. Only structural changes
	// replace the list. Visible entries track their own values below.
	rows := ui.NewMemo(func() *browserRows {
		v.signals.rows.Get()
		if v.matches != nil {
			return &browserRows{wire.Objects(v.matches, "matches")}
		}
		return &browserRows{wire.Objects(v.listing, "entries")}
	})
	type layout struct {
		tree, folder, query            string
		count                          int
		matches, failed, next, partial bool
	}
	ui.DynamicOn(func() layout {
		key := layout{tree: v.tree, folder: v.folder, count: len(rows.Get().items)}
		if v.matches != nil {
			key.matches, key.query, key.failed = true, v.matchQuery, v.refreshFailed
			key.partial = v.matches["truncated"] == true || v.matches["partial"] == true
		} else {
			key.next = v.listing["next"] != nil
			key.partial = !key.next && v.listing["truncated"] == true
		}
		return key
	}, func(k layout) {
		if k.matches {
			v.matchRows(c, rows, k.count)
			return
		}
		v.browser(c, rows, k.count)
	})
}

type browserRows struct{ items []object }

func (b *browserRows) at(i int) object {
	if i >= len(b.items) {
		return nil
	}
	return b.items[i]
}

func (v *View) browser(c *ui.Context, rows *ui.Memo[*browserRows], count int) {
	v.breadcrumb(c, v.folder)
	next := v.listing["next"]
	if next == nil && v.listing["truncated"] == true {
		note(c, i18n.T("file_showing_partial_results"))
	}
	type entry struct {
		name, tag string
		dir       bool
	}
	v.rows(c, count, func(i int) {
		ui.DynamicOn(func() entry {
			item := rows.Get().at(i)
			row := entry{name: wire.String(item, "name"), dir: item["kind"] == "directory"}
			if row.dir {
				row.tag = i18n.T("file_folder")
			} else if item["size"] != nil {
				row.tag = formatSize(item["size"])
			}
			return row
		}, func(row entry) {
			full := path.Join(v.folder, row.name)
			v.fileRow(c, row.name, row.tag, row.dir, func() {
				if !fs.ValidPath(row.name) || row.name == "." || strings.ContainsAny(row.name, "\\\x00") {
					return
				}
				if row.dir {
					v.directory(full, nil)
				} else {
					v.openFile(full)
				}
			})
		})
	})
	if next != nil {
		ui.Button(i18n.T("file_load_more")).Style(s.Height(44)).Disabled(v.signals.busy).OnClick(v.event(func() { v.directory(v.folder, v.listing["next"]) }))
	}
}
func (v *View) unavailableFiles(c *ui.Context) {
	t := &s.Palette
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), centered, s.Gap(12), s.Padding(0, 16, 84, 16)).Children(func() {
		ui.Box().Style(s.Size(54, 54), s.Radius(18), s.Background(t.Accent.Alpha(.09)), centered).Children(func() {
			glyph(c, folderIcon, 25, t.Accent)
		})
		ui.Text(i18n.T("file_cannot_read_files")).Style(s.FontSize(16), s.TextColor(t.Text))
		ui.Text(v.signals.issue).Style(s.FontSize(14), s.TextAlign(s.Center), s.TextColor(t.TextMuted))
		if v.client != nil && v.tree != "" {
			ui.Button(i18n.T("common_retry")).Style(s.Height(44), s.Radius(14), s.Background(t.Accent.Alpha(.09)), s.BorderWidth(0), s.TextColor(t.Accent)).OnClick(v.event(func() { v.directory(v.folder, nil) }))
		}
	})
}
