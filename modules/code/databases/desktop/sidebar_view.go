package desktop

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	st "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/desktop/connectionselection"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type dbSidebar struct {
	owner                                       *dbWorkspace
	selection                                   connectionselection.Selection[dbSidebarRowKey]
	selected                                    *ui.Set[dbSidebarRowKey]
	customFolders                               []string
	folderVersion                               *ui.Signal[int]
	openConnected, openDatabases, openUngrouped *ui.Signal[bool]
	openFolders                                 map[string]*ui.Signal[bool]
	searchOpen, dialogOpen                      *ui.Signal[bool]
	searchQuery, dialogDraft, dialogError       *ui.Signal[string]
	dialogOld                                   string
}

func newDBSidebar(owner *dbWorkspace) *dbSidebar {
	return &dbSidebar{owner: owner, selected: ui.NewSet[dbSidebarRowKey](), folderVersion: ui.NewSignal(0),
		openConnected: ui.NewSignal(true), openDatabases: ui.NewSignal(true), openUngrouped: ui.NewSignal(true), openFolders: map[string]*ui.Signal[bool]{},
		searchOpen: ui.NewSignal(false), dialogOpen: ui.NewSignal(false), searchQuery: ui.NewSignal(""), dialogDraft: ui.NewSignal(""), dialogError: ui.NewSignal("")}
}

func (s *dbSidebar) folderOpen(name string) *ui.Signal[bool] {
	if s.openFolders[name] == nil {
		s.openFolders[name] = ui.NewSignal(true)
	}
	return s.openFolders[name]
}

func (s *dbSidebar) editFolder(old string) {
	s.dialogOld = old
	s.dialogDraft.Set(old)
	s.dialogError.Set("")
	s.dialogOpen.Set(true)
}

func (s *dbSidebar) changeFolder(old, name string) {
	if old != "" {
		s.customFolders = slices.DeleteFunc(s.customFolders, func(f string) bool { return f == old })
	}
	if name != "" {
		if !slices.Contains(s.customFolders, name) {
			s.customFolders = append(s.customFolders, name)
		}
		s.openFolders[name] = ui.NewSignal(true)
		if open := s.openFolders[old]; open != nil {
			s.openFolders[name] = open
		}
	}
	delete(s.openFolders, old)
	s.folderVersion.Set(s.folderVersion.Peek() + 1)
	if old != "" {
		s.owner.renameFolder(old, name)
	}
}

func (s *dbSidebar) renderDialogs(c *ui.Context) {
	kit.Dialog(c, s.dialogOpen, func(panel ui.Element) {
		title := i18n.T(c, "db_sidebar_new_folder")
		if s.dialogOld != "" {
			title = i18n.T(c, "db_sidebar_rename_folder")
		}
		panel.Label(title)
		submit := func() {
			name := strings.TrimSpace(s.dialogDraft.Peek())
			if name == "" || len(name) > 128 || strings.ContainsFunc(name, unicode.IsControl) {
				s.dialogError.Set(i18n.T(c, "db_sidebar_folder_invalid"))
				return
			}
			if name != s.dialogOld {
				s.changeFolder(s.dialogOld, name)
			}
			s.dialogOpen.Set(false)
		}
		size := c.Size()
		ui.Column().Key("form").Style(st.Gap(12), st.Width(func() float32 { return min(380, max(size.Get().Width-82, 0)) })).Children(func() {
			kit.DialogHeader(c, title)
			ui.Column().Style(st.Width(st.Fill), st.Gap(8)).Children(func() {
				label := i18n.T(c, "db_sidebar_folder_name")
				ui.Text(label).Style(st.FontSize(kit.RowFont), st.TextColor(func() st.Color { return theme.Of(c).Foreground }))
				ui.TextInput(s.dialogDraft).Placeholder(i18n.T(c, "db_sidebar_folder_placeholder")).OnSubmit(submit).Element.Key("db-folder-name").Label(label).Style(st.Width(st.Fill))
				ui.Show(func() bool { return s.dialogError.Get() != "" }, func() {
					ui.Text(s.dialogError).Style(st.FontSize(kit.RowFont), st.TextColor(func() st.Color { return theme.Of(c).Danger }))
				})
			})
			kit.DialogFooter(c, func() {
				kit.Secondary(c, i18n.T(c, "db_sidebar_cancel")).Key("cancel").OnClick(func() { s.dialogOpen.Set(false) })
				label := i18n.T(c, "db_sidebar_save")
				kit.Primary(c, label, false).Key("save").Disabled(func() bool { return strings.TrimSpace(s.dialogDraft.Get()) == "" }).Children(func() { ui.Text(label).Style(st.FontSize(kit.RowFont), st.SingleLine(true)) }).OnClick(submit)
			})
		})
	})
}

type sidebarList struct {
	folders, visibleFolders []string
	byFolder                map[string][]protocol.DatabaseProfile
	byID                    map[protocol.DatabaseID]protocol.DatabaseProfile
	connected, ungrouped    []protocol.DatabaseProfile
	searching               bool
}

func (s *dbSidebar) filtered() *sidebarList {
	profiles := s.owner.profileRows.Get()
	opened := s.owner.active.Get()
	query := strings.TrimSpace(s.searchQuery.Get())
	s.folderVersion.Get()
	v := &sidebarList{folders: s.allFolders(""), byFolder: map[string][]protocol.DatabaseProfile{}, byID: map[protocol.DatabaseID]protocol.DatabaseProfile{}, searching: query != ""}
	for _, p := range profiles {
		if !matchesDBSearch(p, query) {
			continue
		}
		v.byID[p.ID] = p
		if p.ID == opened {
			v.connected = append(v.connected, p)
		}
		if f := strings.TrimSpace(p.Folder); f != "" {
			v.byFolder[f] = append(v.byFolder[f], p)
		} else {
			v.ungrouped = append(v.ungrouped, p)
		}
	}
	for _, f := range v.folders {
		if !v.searching || len(v.byFolder[f]) != 0 {
			v.visibleFolders = append(v.visibleFolders, f)
		}
	}
	return v
}

// Compute ranges at the gesture, including the current disclosure states.
func (s *dbSidebar) order(v *sidebarList) []dbSidebarRowKey {
	var rows []dbSidebarRowKey
	add := func(items []protocol.DatabaseProfile, connected bool) {
		for _, p := range items {
			rows = append(rows, dbSidebarRowKey{p.ID, connected})
		}
	}
	if s.openConnected.Peek() {
		add(v.connected, true)
	}
	if s.openDatabases.Peek() {
		for _, f := range v.visibleFolders {
			if v.searching || s.folderOpen(f).Peek() {
				add(v.byFolder[f], false)
			}
		}
		if len(v.visibleFolders) == 0 {
			add(v.ungrouped, false)
		}
	}
	if len(v.visibleFolders) > 0 && s.openUngrouped.Peek() {
		add(v.ungrouped, false)
	}
	return rows
}

func (s *dbSidebar) syncSelection() {
	var keys []dbSidebarRowKey
	for _, p := range s.owner.profiles {
		for _, mirror := range []bool{false, true} {
			k := dbSidebarRowKey{p.ID, mirror}
			if s.selection.Has(k) {
				keys = append(keys, k)
			}
		}
	}
	s.selected.Replace(keys...)
}

func (s *dbSidebar) render(c *ui.Context) {
	list := ui.NewMemo(s.filtered)
	kit.SidebarPane{Key: "db-sidebar", Header: func() {
		ui.Dynamic(func() {
			kit.NewSessionButton(c, "db-connect-database", i18n.T(c, "db_sidebar_connect")).Disabled(s.owner.lockedUI).OnClick(func() { s.owner.openEditor(nil, "") })
		})
	}}.Draw(c, func() {
		showConnected := ui.NewMemo(func() bool { v := list.Get(); return len(v.connected) > 0 || len(v.byID) > 0 && !v.searching })
		ui.Dynamic(func() {
			if !showConnected.Get() {
				return
			}
			kit.SidebarGroup{Key: "db-connected", Title: i18n.T(c, "db_sidebar_connected"), Open: s.openConnected}.Draw(c, func() {
				kit.SidebarTree(c, func() {
					ui.Dynamic(func() {
						v := list.Get()
						if len(v.connected) == 0 {
							kit.SidebarEmptyRow(c, i18n.T(c, "db_sidebar_connected_empty"))
						}
						for _, p := range v.connected {
							s.renderRow(c, v, p, true)
						}
					})
				})
			})
		})
		ui.Dynamic(func() { s.renderDatabaseGroup(c, list.Get) })
		ui.Dynamic(func() {
			v := list.Get()
			if len(v.visibleFolders) > 0 && len(v.ungrouped) > 0 {
				kit.SidebarGroup{Key: "db-ungrouped", Title: i18n.T(c, "db_sidebar_ungrouped"), Open: s.openUngrouped}.Draw(c, func() {
					kit.SidebarTree(c, func() {
						for _, p := range v.ungrouped {
							s.renderRow(c, v, p, false)
						}
					})
				})
			}
		})
	})
}

func (s *dbSidebar) renderDatabaseGroup(c *ui.Context, list func() *sidebarList) {
	search := i18n.T(c, "db_sidebar_search")
	newFolder := i18n.T(c, "db_sidebar_new_folder")
	newConnection := i18n.T(c, "db_sidebar_new_connection")
	kit.SidebarGroup{Key: "db-databases", Title: i18n.T(c, "db_sidebar_databases"), Open: s.openDatabases, Actions: func(muted st.Color) {
		kit.IconButton(c, icons.Search, search, 20, false).Key("search").Style(st.TextColor(func() st.Color {
			if s.searchOpen.Get() {
				return theme.Of(c).Foreground
			}
			return muted
		})).OnClick(func() {
			s.searchOpen.Set(!s.searchOpen.Peek())
			if !s.searchOpen.Peek() {
				s.searchQuery.Set("")
			}
		})
		kit.IconButton(c, icons.FolderPlus, newFolder, 20, false).Key("new-folder").Style(st.TextColor(muted)).Disabled(s.owner.lockedUI).OnClick(func() { s.editFolder("") })
		kit.IconButton(c, icons.Plus, newConnection, 20, false).Key("new-conn").Style(st.TextColor(muted)).Disabled(s.owner.lockedUI).OnClick(func() { s.owner.openEditor(nil, "") })
	}}.Draw(c, func() {
		kit.SidebarTree(c, func() {
			ui.Dynamic(func() {
				if s.searchOpen.Get() {
					kit.SidebarSearch(c, s.searchQuery, s.searchOpen, search, i18n.T(c, "db_sidebar_search_placeholder"), i18n.T(c, "db_close"))
				}
			})
			ui.Dynamic(func() {
				v := list()
				if v.searching && len(v.byID) == 0 {
					kit.SidebarEmptyRow(c, i18n.T(c, "db_sidebar_search_empty"))
					return
				}
				if len(v.byID) == 0 && len(v.folders) == 0 {
					kit.SidebarEmptyRow(c, i18n.T(c, "db_sidebar_empty"))
					return
				}
				for _, f := range v.visibleFolders {
					s.renderFolder(c, v, f)
				}
				if len(v.visibleFolders) == 0 {
					for _, p := range v.ungrouped {
						s.renderRow(c, v, p, false)
					}
				}
			})
		})
	})
}

func (s *dbSidebar) renderFolder(c *ui.Context, v *sidebarList, f string) {
	open := s.folderOpen(f)
	if v.searching {
		open = ui.NewSignal(true)
		ui.Watch(open.Get, func(value, _ bool) {
			if !value {
				open.Set(true)
			}
		})
	}
	items := v.byFolder[f]
	add := func() { s.owner.openEditor(nil, f) }
	kit.SidebarFolderRow{Key: "folder/" + f, Title: f, Open: open, Badge: func() string {
		if len(items) == 0 {
			return ""
		}
		count := fmt.Sprint(len(items))
		ui.Text(count).Style(st.FontSize(kit.CaptionFont), st.FontFeatures("tnum"), st.TextColor(func() st.Color { return theme.Of(c).MutedForeground }), st.SingleLine(true))
		return count
	}, Trailing: func(hovered bool) {
		if hovered {
			ui.Show(func() bool { return !s.owner.lockedUI.Get() }, func() {
				kit.IconButton(c, icons.Plus, i18n.T(c, "db_sidebar_new_in_folder"), 20, false).Key("add-in-folder").Style(st.TextColor(func() st.Color { return theme.Of(c).MutedForeground })).OnClick(add)
			})
		}
	}, Menu: func(m *ui.Menu) {
		locked := s.owner.locked()
		m.Item(i18n.T(c, "db_sidebar_new_in_folder")).Disabled(locked).OnClick(add)
		m.Item(i18n.T(c, "db_sidebar_rename_folder")).Disabled(locked).OnClick(func() { s.editFolder(f) })
		m.Separator()
		m.Item(i18n.T(c, "db_sidebar_delete_folder")).Danger().Disabled(locked).OnClick(func() { s.changeFolder(f, "") })
	}}.Draw(c, func() {
		for _, p := range items {
			s.renderRow(c, v, p, false)
		}
	})
}

func (s *dbSidebar) renderRow(c *ui.Context, v *sidebarList, profile protocol.DatabaseProfile, mirror bool) {
	key := dbSidebarRowKey{profile.ID, mirror}
	connected := profile.ID == s.owner.opened
	prefix := "db/"
	if mirror {
		prefix = "connected/"
	}
	selectRow := func(mods ui.Modifiers) bool {
		plain := s.selection.Click(key, s.order(v), mods)
		s.syncSelection()
		return plain
	}
	// Keep the pointer target mounted between the first click and the double press.
	selected := func() bool { return s.selected.Has(key) }
	row := kit.SidebarListRow{Key: prefix + profile.ID.String(), Title: profile.Name, Detail: strings.TrimSpace(profile.Notes), Active: connected,
		OnClick: func() {
			if selectRow(c.Modifiers()) && mirror && !s.owner.locked() {
				s.owner.home = false
				s.owner.changed(changeConnection)
			}
		},
		OnDoubleClick: func() {
			if c.Modifiers() == 0 && !s.owner.locked() && selectRow(0) {
				s.owner.openProfile(profile)
			}
		},
		Menu: func(m *ui.Menu) { s.rowMenu(c, m, v, key, profile) },
		Trailing: func(hovered bool) {
			muted := func() st.Color { return theme.Of(c).MutedForeground }
			ui.Show(func() bool { return hovered && !s.owner.lockedUI.Get() }, func() {
				ui.Row().Style(st.Gap(2), st.Align(st.Center), st.Shrink(0)).Children(func() {
					if mirror {
						kit.IconButton(c, icons.Close, i18n.T(c, "db_sidebar_disconnect"), 20, false).Key("disconnect").Style(st.TextColor(muted)).OnClick(s.owner.closeOpenedTab)
					}
					kit.IconButton(c, icons.Settings2, i18n.T(c, "db_sidebar_edit"), 20, false).Key("edit").Style(st.TextColor(muted)).OnClick(func() { s.owner.openEditor(&profile, "") })
				})
			}, func() {
				if tag := dbEngineTag(profileEngine(profile)); tag != "" {
					ui.Text(tag).Style(st.FontSize(kit.CaptionFont), st.TextColor(muted), st.SingleLine(true), st.Shrink(0))
				}
			})
		}}.DrawConnection(c)
	row.OnMenuPress(func(ui.Point) {
		s.selection.Context(key, s.order(v))
		s.syncSelection()
	})
	row.AccessSelected(selected).Style(st.Dynamic(func() st.Attr {
		p := theme.Of(c)
		ink := st.TextColor(p.SidebarAccentForeground)
		return st.When(selected(), st.Of(st.Background(p.SidebarItem(true, false)), ink, st.Hover(st.Of(st.Background(p.SidebarItem(true, true)), ink))))
	}))
}

func (s *dbSidebar) rowMenu(c *ui.Context, m *ui.Menu, v *sidebarList, key dbSidebarRowKey, profile protocol.DatabaseProfile) {
	locked := s.owner.locked()
	keys := s.selection.MenuTargets(key, s.order(v))
	seen := map[protocol.DatabaseID]bool{}
	var ids []protocol.DatabaseID
	var profiles []protocol.DatabaseProfile
	hasFolder := false
	for _, k := range keys {
		if seen[k.id] {
			continue
		}
		seen[k.id] = true
		if p, ok := v.byID[k.id]; ok && p.Source == nil {
			ids = append(ids, k.id)
			profiles = append(profiles, p)
			hasFolder = hasFolder || strings.TrimSpace(p.Folder) != ""
		}
	}
	multi := len(seen) > 1
	if !multi {
		m.Item(i18n.T(c, "db_sidebar_open")).Disabled(locked).OnClick(func() { s.selection.Click(key, s.order(v), 0); s.syncSelection(); s.owner.openProfile(profile) })
		if profile.ID == s.owner.opened {
			m.Item(i18n.T(c, "db_sidebar_disconnect")).Disabled(locked).OnClick(s.owner.closeOpenedTab)
		}
		m.Item(i18n.T(c, "db_sidebar_edit")).Disabled(locked).OnClick(func() { s.owner.openEditor(&profile, "") })
	}
	if len(v.folders) > 0 || multi && hasFolder || !multi && profile.Folder != "" {
		m.Submenu(i18n.T(c, "db_sidebar_move_to_folder"), func(sub *ui.Menu) {
			for _, f := range append([]string{""}, v.folders...) {
				name := f
				if f == "" {
					name = i18n.T(c, "db_sidebar_ungrouped")
				}
				it := sub.Item(name).Disabled(locked || multi && len(ids) == 0)
				if !multi {
					it.Checked(profile.Folder == f)
				}
				it.OnClick(func() {
					if multi {
						s.owner.moveProfiles(ids, f)
					} else if profile.Folder != f {
						s.owner.moveProfile(profile, f)
					}
				})
			}
		})
		if multi {
			m.Separator()
		}
	}
	if !multi {
		m.Separator()
		m.Item(i18n.T(c, "db_sidebar_check")).Disabled(locked).OnClick(func() { s.owner.checkProfile(profile) })
		m.Separator()
	}
	m.Item(i18n.T(c, "db_sidebar_delete")).Danger().Disabled(locked || multi && len(profiles) == 0).OnClick(func() {
		if multi {
			s.owner.confirmRemoveProfiles(c, profiles)
		} else {
			s.owner.confirmRemoveProfile(c, profile)
		}
	})
}
