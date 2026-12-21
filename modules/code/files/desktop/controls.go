package desktop

import (
	"mime"
	"path"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
)

func (t *fileTree) createMenu(c *ui.Context, m *controls.Menu) {
	project := t.project
	directory := t.directory(t.sel.current)
	for _, key := range []string{"files_new_file", "files_new_directory"} {
		if m.Item(i18n.T(c, key)).Chosen() {
			t.action(c, native.FileAction{Kind: key, Directory: directory})
		}
	}
	if m.Item(i18n.T(c, "files_upload")).Disabled(project.Actions.Upload == nil).Chosen() {
		project.Actions.Upload(directory)
	}
	// The menu replays choices by index. Bind the displayed rows to their
	// original operations even if another transfer finishes before the click.
	var pending []native.WorkspaceOperation
	if project.Actions.Pending != nil {
		pending = slices.Clone(project.Actions.Pending())
	}
	m.DynamicTail(func(m *controls.Menu) {
		if m.Item(i18n.T(c, "files_paste")).Disabled(!t.pasteReady(c)).Chosen() {
			t.action(c, native.FileAction{Kind: "files_paste", Directory: directory})
		}
		if len(pending) > 0 {
			m.Separator()
		}
		for _, entry := range pending {
			if m.Item(i18n.T(c, "files_check_result")+" · "+entry.Label).Chosen() && entry.Run != nil {
				entry.Run(c)
			}
		}
	})
}

// Offer separate source and rendered views only for files that have both.
func (t *fileTree) fileOpenMenu(c *ui.Context, m *ui.Menu, name string) {
	if managed := t.project.Actions.OpenManagedFile; managed != nil {
		open := func(path string, line int) { managed(path, line); t.publish() }
		ext := strings.ToLower(path.Ext(name))
		switch ext {
		case ".html", ".htm", ".md", ".markdown", ".mdown", ".ipynb":
			m.Item(i18n.T(c, "content_preview")).OnClick(func() {
				if ext != ".html" && ext != ".htm" && t.project.FileLoaded(name) {
					t.project.DocumentEditorAction(c, name, "document", 0)
				}
				open(name, 0)
			})
			m.Item(i18n.T(c, "files_edit_source")).OnClick(func() {
				open(name, 1)
			})
		default:
			switch {
			case view.IsRichDocument(name), previewImage(ext):
				m.Item(i18n.T(c, "content_preview")).OnClick(func() {
					open(name, 0)
				})
			case editableText(name, ext):
				m.Item(i18n.T(c, "menu_edit")).OnClick(func() {
					open(name, 0)
				})
			}
		}
	}
	m.Item(i18n.T(c, "files_open_external")).OnClick(func() {
		t.action(c, native.FileAction{Kind: "files_open_system", Paths: []string{name}, Directory: parentDir(name)})
	})
}

func editableText(name, ext string) bool {
	base := path.Base(name)
	switch base {
	case "go.mod", "go.sum", "go.work", "go.work.sum":
		return true
	}
	return ext == "" || strings.HasPrefix(base, ".") || editor.LanguageFor(name) != nil ||
		strings.HasPrefix(mime.TypeByExtension(ext), "text/")
}

func previewImage(ext string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".tif", ".tiff":
		return true
	}
	return false
}

func (t *fileTree) treeMenu(c *ui.Context, m *ui.Menu, selected treeSelection) {
	item := func(key string) {
		m.Item(i18n.T(c, key)).OnClick(func() {
			t.action(c, native.FileAction{Kind: key, Paths: selected.Paths, Directory: selected.Directory})
		})
	}
	live := t.project.Actions != nil
	paths := selected.Paths
	if len(paths) > 0 {
		if live {
			if selected.File {
				t.fileOpenMenu(c, m, paths[0])
			} else {
				item("files_open_system")
			}
			m.Separator()
		}
		item("files_copy")
		item("files_cut")
	}
	m.Item(i18n.T(c, "files_paste")).Disabled(!t.pasteReady(c)).OnClick(func() {
		t.action(c, native.FileAction{Kind: "files_paste", Directory: selected.Directory})
	})
	if len(paths) > 0 {
		m.Item(i18n.T(c, "files_copy_path")).OnClick(func() {
			c.WriteClipboard(strings.Join(paths, "\n"))
		})
		if live {
			item("files_insert_conversation")
		}
		m.Separator()
		if len(paths) == 1 {
			if live {
				reveal := "files_reveal_manager"
				switch runtime.GOOS {
				case "darwin":
					reveal = "files_reveal_finder"
				case "windows":
					reveal = "files_reveal_explorer"
				}
				item(reveal)
			}
			item("files_rename")
			if live && selected.File {
				item("files_download")
			}
		}
		item("files_trash")
		m.Separator()
	}
	item("files_new_file")
	item("files_new_directory")
}

func (v *treeView) toggle(name string) {
	folder := v.folder(name)
	*folder = !*folder
	v.recordExpansion(name, *folder)
}

func (v *treeView) shortcuts(root ui.Element) {
	focus := func(name string, extend bool) {
		if row, ok := v.rows[name]; ok {
			v.sel.pick(v.visible, name, extend, false)
			row.Focus()
			v.publish()
		}
	}
	move := func(step int, extend bool) {
		if n := len(v.visible); n > 0 {
			i := max(slices.Index(v.visible, v.sel.current), 0)
			focus(v.visible[min(max(i+step, 0), n-1)], extend)
		}
	}
	root.OnShortcut(ui.Shift, ui.KeyDown, func() { move(1, true) }).OnShortcut(ui.Shift, ui.KeyUp, func() { move(-1, true) }).
		OnShortcut(0, ui.KeyDown, func() { move(1, false) }).OnShortcut(0, ui.KeyUp, func() { move(-1, false) }).
		OnShortcut(0, ui.KeyRight, func() {
			name := v.sel.current
			if !v.entries[name].directory {
				return
			}
			if !*v.folder(name) {
				v.toggle(name)
				v.publish()
				return
			}
			if children := v.listings[name].children.Peek(); len(children) > 0 {
				focus(children[0].path, false)
			}
		}).OnShortcut(0, ui.KeyLeft, func() {
		name := v.sel.current
		if v.entries[name].directory && *v.folder(name) {
			v.toggle(name)
			v.publish()
			return
		}
		if name != v.root().path {
			focus(parentDir(name), false)
		}
	}).OnShortcut(ui.Cmd, ui.KeyA, func() { v.sel.all(v.visible); v.publish() })
	for _, key := range []struct {
		mods   ui.Modifiers
		key    ui.Key
		action string
	}{
		{0, ui.KeyF2, "files_rename"}, {ui.Cmd, ui.KeyC, "files_copy"}, {ui.Cmd, ui.KeyX, "files_cut"}, {ui.Cmd, ui.KeyV, "files_paste"}, {0, ui.KeyDelete, "files_trash"},
	} {
		root.OnShortcut(key.mods, key.key, func() { v.keyboardAction(v.c, key.action) })
	}
}

func (t *fileTree) keyboardAction(c *ui.Context, kind string) {
	// A modifier click can leave the cursor on a deselected row. Keyboard
	// operations follow the visible selection, unlike a row's context menu.
	current := t.sel.current
	if !t.sel.selected[current] || !slices.Contains(t.visible, current) {
		current = ""
		if paths := t.sel.paths(t.visible); len(paths) > 0 {
			current = paths[0]
		} else if kind != "files_paste" {
			return
		}
	}
	selected := t.selection(current)
	if kind == "files_paste" {
		if t.pasteReady(c) {
			t.action(c, native.FileAction{Kind: kind, Directory: selected.Directory})
		}
	} else if len(selected.Paths) > 0 && (kind != "files_rename" || len(selected.Paths) == 1) {
		t.action(c, native.FileAction{Kind: kind, Paths: selected.Paths, Directory: selected.Directory})
	}
}
