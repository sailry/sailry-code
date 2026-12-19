//go:build mygo1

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
					viewport.ClearSearch(c, busy, v.event(func() { v.resetSearch(); v.rowsRevision++; v.list = listState{} }))
				})
			})
		})
	}
	ui.DynamicOn(v.signals.rows.Get, func(uint64) { v.browser(c) })
}
func (v *View) browser(c *ui.Context) {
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
		v.fileRow(c, name, tag, dir, func() {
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
	if next != nil {
		ui.Button(i18n.T("file_load_more")).Style(s.Height(44)).Disabled(v.signals.busy).OnClick(v.event(func() { v.directory(v.folder, next) }))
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
