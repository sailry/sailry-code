//go:build !mygo1

package resources

import (
	"io/fs"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (v *View) drawFiles(c *ui.Context) {
	if v.client != nil && v.tree != "" || v.sample != nil {
		t := c.Theme()
		ui.Row(c).FillWidth().Height(44).Shrink(0).Radius(14).ClipInset(0, 0, 0, 0, 14).AlignItems(ui.Center).Background(t.Surface).Children(func() {
			var inputs form.Fields
			ui.Box(c).Size(44, 44).Center().Role(ui.RoleButton).Label(i18n.T("common_search")).Disabled(v.busy).OnClick(inputs.Guard(c, v.search)).Children(func() { glyph(c, viewport.SearchIcon, 18, t.TextMuted) })
			label := i18n.T("file_search_file_contents")
			input := inputs.Editor(c, &v.query, false).Placeholder(label).Label(label).FontSize(15).Keyboard(ui.KeyboardSearch).ReturnKey(ui.ReturnSearch).Grow(1).Basis(0).Height(44).Border(0, t.Surface).Padding(0).Background(t.Surface).ReadOnly(v.busy)
			if input.Submitted() && !v.busy {
				inputs.Guard(c, v.search)()
			}
			if (v.query != "" || v.matches != nil) && !input.Composing() {
				viewport.ClearSearch(c, v.busy, func() {
					v.resetSearch()
					v.list = ui.ListState{}
				})
			}
		})
	}
	if v.matches != nil {
		v.matchRows(c)
		return
	}
	v.breadcrumb(c, v.folder)
	list := wire.Objects(v.listing, "entries")
	next := v.listing["next"]
	if next == nil && v.listing["truncated"] == true {
		note(c, i18n.T("file_showing_partial_results"))
	}
	v.rows(c, len(list), func(i int) {
		item := list[i]
		name := wire.String(item, "name")
		full := path.Join(v.folder, name)
		dir := item["kind"] == "directory"
		tag := ""
		if dir {
			tag = i18n.T("file_folder")
		} else if item["size"] != nil {
			tag = formatSize(item["size"])
		}
		fileRow(c, name, tag, dir, func() {
			if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "/\\") {
				return
			}
			switch {
			case dir:
				v.directory(full, nil)
			default:
				v.openFile(full)
			}
		})
	})
	if next != nil && ui.Button(c, i18n.T("file_load_more")).Height(44).Disabled(v.busy).Clicked() {
		v.directory(v.folder, next)
	}
}
func (v *View) unavailableFiles(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).FillWidth().Grow(1).Center().Gap(12).Padding(0, 16, 84, 16).Children(func() {
		ui.Box(c).Size(54, 54).Radius(18).Background(t.Accent.Alpha(.09)).Center().Children(func() {
			glyph(c, folderIcon, 25, t.Accent)
		})
		ui.Text(c, i18n.T("file_cannot_read_files")).FontSize(16).TextColor(t.Text)
		ui.Text(c, v.issue).FontSize(14).TextAlign(ui.Center).TextColor(t.TextMuted)
		if v.client != nil && v.tree != "" && ui.Button(c, i18n.T("common_retry")).Height(44).Radius(14).Background(t.Accent.Alpha(.09)).Border(0, t.Surface).TextColor(t.Accent).Clicked() {
			v.directory(v.folder, nil)
		}
	})
}
