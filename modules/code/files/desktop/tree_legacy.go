//go:build !mygo1

package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func (t *fileTree) draw(c *ui.Context, open func(string)) {
	t.rebuild()
	root := t.root()
	if state := t.ensurePage(root.path); state != nil {
		if state.read != nil && !state.loaded {
			ui.Column(c.Key("files-loading")).Grow(1).Center().Children(func() { controls.FileTreeBusy(c) })
			return
		}
		if state.loaded && !state.failed && len(state.entries) == 0 && len(t.drafts[root.path]) == 0 {
			controls.Result(c, controls.ResultProps{Icon: native.FilesIcon, Title: i18n.T(c, "files_directory_empty")}).Grow(1).Justify(ui.Center)
			t.tail(c, root.path)
			return
		}
	}
	p := theme.Of(c)
	box := ui.Scroll(c.Key("tree")).Grow(1).PaddingY(8)
	scroll := ui.Local(box, "scroll", func() ui.ScrollState { return ui.ScrollState{} })
	box.TrackScroll(scroll).ContextMenu(func(m *ui.Menu) { t.treeMenu(c, m, t.selection("")) }).Children(func() {
		if root.name == "" {
			return
		}
		tree := ui.TreeBase(c)
		t.treeKeys(c, tree.Root)
		tree.Root.Children(func() {
			var draw func(treeEntry, *native.FileNode)
			draw = func(entry treeEntry, sample *native.FileNode) {
				c.Key(entry.path)
				var folder *bool
				if entry.directory {
					folder = t.folder(entry.path)
				}
				item := tree.Item(folder)
				// Indent the whole row past the parent guide, keeping the
				// icon inset inside the highlight at every depth.
				const inset, iconSize, guideGap = 8, 16, 6
				const center = inset + iconSize/2
				indent := (center + guideGap) * float32(item.Depth())
				row := item.Row.Height(28).MarginStart(indent).PaddingX(inset).Gap(8).
					Radius(p.Radius).Cursor(ui.CursorPointer).Label(entry.name)
				if t.focus != nil && *t.focus == entry.path {
					row.Focus()
					t.focus = nil
				}
				if row.Clicked() {
					mods := row.ClickModifiers()
					shift, add := mods&ui.Shift != 0, mods&(ui.Super|ui.Ctrl) != 0
					t.sel.pick(t.visible, entry.path, shift, add)
					if !shift && !add {
						if folder != nil {
							*folder = !*folder
						} else {
							open(entry.path)
						}
					}
				} else if row.FocusVisible() && t.sel.current != entry.path {
					t.sel.pick(t.visible, entry.path, false, false)
				}
				row.ContextMenu(func(m *ui.Menu) { t.sel.context(t.visible, entry.path); t.treeMenu(c, m, t.selection(entry.path)) })
				if entry.path != root.path {
					row.Drag(native.FileDrag{Source: t.project, Path: entry.path, Directory: entry.directory})
				}
				dir := t.directory(entry.path)
				movable := func(d native.FileDrag) bool {
					return d.Source == t.project && parentDir(d.Path) != dir && !within(dir, d.Path)
				}
				if d, ok := ui.Drop[native.FileDrag](row); ok && movable(d) {
					t.action(c, native.FileAction{Kind: "files_move", Paths: []string{d.Path}, Directory: dir})
				}
				if d, ok := ui.DragOver[native.FileDrag](row); ok && movable(d) {
					row.Background(p.SidebarItem(false, true))
				}
				text := p.MutedForeground
				if t.sel.selected[entry.path] {
					row.Background(p.SidebarItem(true, false)).AccessSelected(true)
					text = p.HoverForeground
				} else if row.Hovered() {
					row.Background(p.SidebarItem(false, true))
					text = p.Foreground
				}
				row.TextColor(text).Children(func() {
					icon := icons.FileTreeDocument
					if folder != nil {
						icon = native.FilesIcon
						if *folder {
							icon = icons.FileTreeFolderOpen
						}
					}
					ui.Icon(c, icon).FontSize(iconSize).TextColor(p.MutedForeground).Shrink(0)
					ui.Text(c, entry.name).FontSize(controls.RowFont).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				})
				if folder != nil {
					item.Group(func() {
						controls.SidebarTreeGuide(c, indent+center)
						t.ensurePage(entry.path)
						t.children(entry, sample, draw)
						t.tail(c, entry.path)
					})
					t.recordExpansion(entry.path, *folder)
				}
			}
			draw(root, t.project.Data.Files)
		})
	})
}

func (t *fileTree) tail(c *ui.Context, name string) {
	state := t.pages[name]
	if state == nil {
		return
	}
	if state.read != nil && !state.loaded {
		ui.Row(c.Key("loading")).Height(28).Children(func() { controls.FileTreeBusy(c) })
		return
	}
	button := func(key string, disabled bool, choose func()) {
		label := i18n.T(c, key)
		controls.Ghost(c.Key(key), label, false).Disabled(disabled).Height(28).PaddingX(0).
			Children(func() { ui.Text(c, label).FontSize(controls.RowFont) }).OnClick(choose)
	}
	if state.failed {
		button("refresh", false, func() { t.refresh(name) })
	}
	if state.next != nil {
		button("files_load_more", state.read != nil, func() { t.more(name) })
	}
	if state.partial {
		ui.Text(c.Key("partial"), i18n.T(c, "files_listing_partial")).FontSize(controls.RowFont).TextColor(theme.Of(c).MutedForeground)
	}
}
