//go:build mygo1

package desktop

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// Each surface owns its elements and scroll position. The project owns the
// selection, directory requests and expansion state shared by both surfaces.
type treeView struct {
	*fileTree
	c                  *ui.Context
	open               func(string)
	rows               map[string]ui.Element
	selected, expanded *ui.Set[string]
	listings           map[string]*listing
	version            uint64
	mode               *ui.Signal[listMode]
	searching          *ui.Signal[bool]
}

type listMode int

const (
	showRows listMode = iota
	showLoading
	showEmpty
)

type listing struct {
	children *ui.Signal[[]treeEntry]
	tail     *ui.Signal[listTail]
}
type listTail struct{ loading, failed, more, partial, busy bool }

func (t *fileTree) listen(notify func()) {
	if t.listeners == nil {
		t.listeners = make(map[uint64]func())
	}
	t.nextListener++
	id := t.nextListener
	t.listeners[id] = notify
	ui.OnCleanup(func() { delete(t.listeners, id) })
}

// RefreshFiles is the project browser's UI-thread notification for hosts
// whose directory revision or external file selection is not itself reactive.
func (t *fileTree) RefreshFiles() {
	t.dirty = true
	t.publish()
}

func renderTree(project *native.Project, c *ui.Context, _ bool, open func(string)) {
	t := treeFor(project)
	ui.Column().Key(project).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		t.mount()
		ui.OnCleanup(t.unmount)
		v := &treeView{
			fileTree: t, c: c, open: open, rows: map[string]ui.Element{},
			selected: ui.NewSet[string](), expanded: ui.NewSet[string](),
			listings: map[string]*listing{}, mode: ui.NewSignal(showRows), searching: ui.NewSignal(false),
		}
		changed := ui.NewSignal(struct{}{}).OwnedWrite()
		t.listen(changed.Notify)
		ui.WatchFunc(func() uint64 {
			changed.Get()
			if t.ctx != nil {
				return t.host.Revision()
			}
			return 0
		}, func(_, _ uint64) { v.sync() }, nil)
		if project.Actions != nil {
			v.toolbar()
			if project.Actions.OpenManagedFile != nil {
				v.open = func(path string) {
					if a := project.Actions; a != nil && a.OpenManagedFile != nil {
						a.OpenManagedFile(path, 0)
					}
				}
			}
			ui.Show(v.searching, func() { t.renderSearch(c) }, v.draw)
		} else {
			v.draw()
		}
	})
}

func (v *treeView) toolbar() {
	c := v.c
	ui.Row().Key("file-header").Style(s.Height(40), s.Shrink(0), s.Gap(4), s.BorderWidth(0, 0, 1, 0), s.BorderColor(func() s.Color { return theme.Of(c).WorkspaceBorder() })).Children(func() {
		ui.Text(func() string { return i18n.T(c, "file_tree") }).Style(s.FontSize(controls.RowFont), s.SingleLine(true), s.Grow(1), s.Shrink(1))
		controls.MenuButton(c, "file-create-"+v.project.ID, func(b ui.Element) {
			controls.IconLook(c, b.Key("create"), icons.Plus, i18n.T(c, "files_create"), "", 28, false)
		}, func(m *controls.Menu) { v.createMenu(c, m) }, controls.MenuOptions{At: s.AnchorBottomEnd, Self: s.AnchorTopEnd})
		ui.DynamicOn(v.searching.Get, func(selected bool) {
			controls.IconButton(c, icons.FileSearch, i18n.T(c, "file_search"), 28, selected).Key("search").OnClick(v.toggleSearch)
		})
	})
}

func (v *treeView) sync() {
	t := v.fileTree
	t.update()
	v.searching.Set(t.searchOpen)
	if t.searchOpen && t.project.Actions != nil {
		return
	}
	t.rebuild()
	v.selected.Replace(t.sel.paths(t.visible)...)
	if v.version != t.layout {
		v.version = t.layout
		children := map[string][]treeEntry{}
		var expanded []string
		for i, name := range t.visible {
			e := t.entries[name]
			if i != 0 {
				parent := parentDir(name)
				children[parent] = append(children[parent], e)
			}
			if !e.directory {
				continue
			}
			if v.listings[name] == nil {
				v.listings[name] = &listing{ui.NewSignalFunc([]treeEntry(nil), slices.Equal[[]treeEntry]), ui.NewSignal(listTail{})}
			}
			if *t.folder(name) {
				expanded = append(expanded, name)
				t.ensurePage(name)
			}
		}
		for name, dir := range v.listings {
			if !t.entries[name].directory {
				delete(v.listings, name)
				continue
			}
			dir.children.Set(children[name])
		}
		v.expanded.Replace(expanded...)
	}
	for name, dir := range v.listings {
		var tail listTail
		if page := t.pages[name]; page != nil {
			tail = listTail{loading: page.read != nil && !page.loaded, failed: page.failed, more: page.next != nil, partial: page.partial, busy: page.read != nil}
		}
		dir.tail.Set(tail)
	}
	mode := showRows
	root := t.root()
	if page := t.pages[root.path]; page != nil {
		switch {
		case page.read != nil && !page.loaded:
			mode = showLoading
		case page.loaded && !page.failed && len(page.entries) == 0 && len(t.drafts[root.path]) == 0:
			mode = showEmpty
		}
	}
	v.mode.Set(mode)
}

func (v *treeView) draw() {
	c := v.c
	ui.DynamicOn(v.mode.Get, func(mode listMode) {
		root := v.root()
		switch mode {
		case showLoading:
			ui.Column().Key("files-loading").Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() { controls.FileTreeBusy(c) })
		case showEmpty:
			controls.Result(c, controls.ResultProps{Icon: native.FilesIcon, Title: i18n.T(c, "files_directory_empty")}).Style(s.Grow(1), s.Justify(s.Center))
			v.tail(root.path)
		default:
			ui.ScrollView().Key("tree").Style(s.Grow(1), s.MinHeight(0), s.PaddingY(8)).ContextMenu(func(m *ui.Menu) { v.treeMenu(c, m, v.selection("")) }).Children(func() {
				if root.name == "" {
					return
				}
				tree := ui.Column().Role(ui.RoleTree).Multiselectable(true).FocusGroup(ui.Vertical).Style(s.Gap(2))
				v.shortcuts(tree)
				tree.Children(func() { v.row(root, 0) })
			})
		}
	})
}

func (v *treeView) row(entry treeEntry, depth int) {
	c, name := v.c, entry.path
	const inset, iconSize, guideGap = 8, 16, 6
	const center = inset + iconSize/2
	indent := (center + guideGap) * float32(depth)
	selected := func() bool { return v.selected.Has(name) }
	expanded := func() bool { return v.expanded.Has(name) }
	hover, over := ui.NewSignal(false), ui.NewSignal(false)
	row := ui.Row().Key(name).Role(ui.RoleTreeItem).Level(depth+1).Label(entry.name).Focusable().AccessSelected(selected).OnHover(hover.Set).Style(
		s.Height(28), s.MarginStart(indent), s.PaddingX(inset), s.Gap(8), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Radius(func() float32 { return theme.Of(c).Radius }),
		s.Background(func() s.Color {
			on := selected()
			return theme.Of(c).SidebarItem(on, !on && (hover.Get() || over.Get()))
		}),
		s.TextColor(func() s.Color {
			p := theme.Of(c)
			if selected() {
				return p.HoverForeground
			}
			if hover.Get() {
				return p.Foreground
			}
			return p.MutedForeground
		}))
	v.rows[name] = row
	ui.OnCleanup(func() { delete(v.rows, name) })
	row.OnClick(func() {
		mods := c.Modifiers()
		shift, add := mods&ui.Shift != 0, mods&(ui.Super|ui.Ctrl) != 0
		v.sel.pick(v.visible, name, shift, add)
		if !shift && !add {
			if entry.directory {
				v.toggle(name)
			} else {
				v.open(name)
			}
		}
		v.publish()
	}).OnFocus(func(focused bool) {
		if focused && row.FocusVisible() && v.sel.current != name {
			v.sel.pick(v.visible, name, false, false)
			v.publish()
		}
	}).ContextMenu(func(m *ui.Menu) {
		v.sel.context(v.visible, name)
		v.publish()
		v.treeMenu(c, m, v.selection(name))
	})
	if depth > 0 {
		row.Drag(native.FileDrag{Source: v.project, Path: name, Directory: entry.directory})
	}
	dir := v.directory(name)
	movable := func(d native.FileDrag) bool {
		return d.Source == v.project && parentDir(d.Path) != dir && !within(dir, d.Path)
	}
	row.OnDrop(func(d native.FileDrag, _ ui.Point) {
		if movable(d) {
			v.action(c, native.FileAction{Kind: "files_move", Paths: []string{d.Path}, Directory: dir})
		}
	}).OnDragOver(func(d native.FileDrag, in bool) { over.Set(in && movable(d)) })
	row.Children(func() {
		ui.Icon(func() *ui.SVG {
			if !entry.directory {
				return icons.FileTreeDocument
			}
			if expanded() {
				return icons.FileTreeFolderOpen
			}
			return native.FilesIcon
		}).Style(s.FontSize(iconSize), s.TextColor(func() s.Color { return theme.MutedForeground(c) }), s.Shrink(0))
		ui.Text(entry.name).Style(s.FontSize(controls.RowFont), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
	})
	if entry.directory {
		row.Expanded(expanded)
		ui.Show(expanded, func() {
			ui.Column().Style(s.Gap(2)).Children(func() {
				controls.SidebarTreeGuide(c, indent+center)
				ui.For(v.listings[name].children, func(child treeEntry) string { return child.path }, func(child treeEntry) { v.row(child, depth+1) })
				v.tail(name)
			})
		})
	}
}

func (v *treeView) tail(name string) {
	c := v.c
	tail := v.listings[name].tail
	ui.Show(func() bool { return tail.Get().loading }, func() { ui.Row().Key("loading").Style(s.Height(28)).Children(func() { controls.FileTreeBusy(c) }) }, func() {
		button := func(key string, choose func()) ui.Element {
			label := i18n.T(c, key)
			return controls.Ghost(c, label, false).Key(key).Style(s.Height(28), s.PaddingX(0)).Children(func() { ui.Text(label).Style(s.FontSize(controls.RowFont)) }).OnClick(choose)
		}
		ui.Show(func() bool { return tail.Get().failed }, func() { button("refresh", func() { v.refresh(name) }) })
		ui.Show(func() bool { return tail.Get().more }, func() {
			button("files_load_more", func() { v.more(name) }).Disabled(func() bool { return tail.Get().busy })
		})
		ui.Show(func() bool { return tail.Get().partial }, func() {
			ui.Text(func() string { return i18n.T(c, "files_listing_partial") }).Key("partial").Style(s.FontSize(controls.RowFont), s.TextColor(func() s.Color { return theme.MutedForeground(c) }))
		})
	})
}
