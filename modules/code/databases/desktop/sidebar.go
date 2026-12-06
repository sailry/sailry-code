package desktop

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/desktop/connectionselection"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type dbSidebar struct {
	owner         *dbWorkspace
	selection     connectionselection.Selection[dbSidebarRowKey]
	customFolders []string
	openConnected *bool
	openDatabases *bool
	openUngrouped *bool
	openFolders   map[string]*bool

	searchOpen  bool
	searchQuery string

	dialogOpen  bool
	dialogKind  string // "create" | "rename"
	dialogOld   string
	dialogDraft string
	dialogError string
}

// Connected mirrors a saved row. Keep their positions distinct for Shift ranges.
type dbSidebarRowKey struct {
	id        protocol.DatabaseID
	connected bool
}

func newDBSidebar(owner *dbWorkspace) *dbSidebar {
	openConnected, openDatabases, openUngrouped := true, true, true
	return &dbSidebar{
		owner:         owner,
		openConnected: &openConnected,
		openDatabases: &openDatabases,
		openUngrouped: &openUngrouped,
		openFolders:   map[string]*bool{},
	}
}

func (s *dbSidebar) folderOpen(name string) *bool {
	if b, ok := s.openFolders[name]; ok {
		return b
	}
	b := true
	s.openFolders[name] = &b
	return &b
}

func (s *dbSidebar) allFolders(extra string) []string {
	seen := map[string]bool{}
	var folders []string
	add := func(raw string) {
		if f := strings.TrimSpace(raw); f != "" && !seen[f] {
			seen[f] = true
			folders = append(folders, f)
		}
	}
	for _, f := range s.customFolders {
		add(f)
	}
	for _, p := range s.owner.profiles {
		add(p.Folder)
	}
	add(extra)
	slices.Sort(folders)
	return folders
}

func (s *dbSidebar) forgetMissingProfiles(profiles []protocol.DatabaseProfile) {
	current := make(map[protocol.DatabaseID]struct{}, len(profiles))
	for _, p := range profiles {
		current[p.ID] = struct{}{}
	}
	for _, p := range s.owner.profiles {
		if _, exists := current[p.ID]; !exists {
			s.selection.Remove(dbSidebarRowKey{id: p.ID})
			s.selection.Remove(dbSidebarRowKey{id: p.ID, connected: true})
		}
	}
}

func (s *dbSidebar) openCreateFolder() {
	s.dialogOpen = true
	s.dialogKind = "create"
	s.dialogOld = ""
	s.dialogDraft = ""
	s.dialogError = ""
}

func (s *dbSidebar) openRenameFolder(name string) {
	s.dialogOpen = true
	s.dialogKind = "rename"
	s.dialogOld = name
	s.dialogDraft = name
	s.dialogError = ""
}

func (s *dbSidebar) deleteFolder(name string) {
	s.customFolders = slices.DeleteFunc(s.customFolders, func(f string) bool { return f == name })
	delete(s.openFolders, name)
	s.owner.renameFolder(name, "")
}

func (s *dbSidebar) submitFolderDialog(c *ui.Context) {
	name := strings.TrimSpace(s.dialogDraft)
	kind := s.dialogKind
	oldName := s.dialogOld
	if name == "" || len(name) > 128 || strings.ContainsFunc(name, unicode.IsControl) {
		s.dialogError = i18n.T(c, "db_sidebar_folder_invalid")
		return
	}
	if kind == "rename" && name == oldName {
		s.dialogOpen = false
		s.dialogError = ""
		return
	}
	if kind == "create" {
		if !slices.Contains(s.customFolders, name) {
			s.customFolders = append(s.customFolders, name)
		}
		b := true
		s.openFolders[name] = &b
		s.dialogOpen = false
		s.dialogError = ""
		return
	}
	s.customFolders = slices.DeleteFunc(s.customFolders, func(f string) bool { return f == oldName })
	if !slices.Contains(s.customFolders, name) {
		s.customFolders = append(s.customFolders, name)
	}
	if openState, ok := s.openFolders[oldName]; ok {
		s.openFolders[name] = openState
		delete(s.openFolders, oldName)
	}
	s.dialogOpen = false
	s.dialogError = ""
	s.owner.renameFolder(oldName, name)
}

func dbEngineTag(engine string) string {
	switch strings.ToLower(engine) {
	case "postgres":
		return "PG"
	case "mysql":
		return "MySQL"
	case "sqlite":
		return "SQLite"
	default:
		return engine
	}
}

func matchesDBSearch(profile protocol.DatabaseProfile, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	if strings.Contains(strings.ToLower(profile.Name), q) ||
		strings.Contains(strings.ToLower(profile.Notes), q) {
		return true
	}
	switch profile.Connection.Kind {
	case "sqlite":
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionSqlitePayload](profile.Connection.Data); ok {
			return strings.Contains(strings.ToLower(p.Path), q)
		}
	case "socket":
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionSocketPayload](profile.Connection.Data); ok {
			return strings.Contains(strings.ToLower(p.Path), q) ||
				strings.Contains(strings.ToLower(p.Database), q)
		}
	case "network":
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionNetworkPayload](profile.Connection.Data); ok {
			return strings.Contains(strings.ToLower(p.Host), q) ||
				strings.Contains(strings.ToLower(p.Database), q)
		}
	case "ssh":
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionSshPayload](profile.Connection.Data); ok {
			return strings.Contains(strings.ToLower(p.Host), q) ||
				strings.Contains(strings.ToLower(p.Database), q)
		}
	}
	return false
}

func (s *dbSidebar) render(c *ui.Context) {
	profiles := s.owner.profiles
	folders := s.allFolders("")
	locked := s.owner.locked()
	query := strings.TrimSpace(s.searchQuery)
	searching := query != ""

	byFolder := map[string][]protocol.DatabaseProfile{}
	byID := make(map[protocol.DatabaseID]protocol.DatabaseProfile, len(profiles))
	var ungrouped []protocol.DatabaseProfile
	var connectedProfiles []protocol.DatabaseProfile
	for _, p := range profiles {
		if !matchesDBSearch(p, query) {
			continue
		}
		byID[p.ID] = p
		if p.ID == s.owner.opened {
			connectedProfiles = append(connectedProfiles, p)
		}
		if f := strings.TrimSpace(p.Folder); f != "" {
			byFolder[f] = append(byFolder[f], p)
		} else {
			ungrouped = append(ungrouped, p)
		}
	}

	// Flatten selectable rows in display order, excluding collapsed or filtered rows.
	var order []dbSidebarRowKey
	appendRows := func(rows []protocol.DatabaseProfile, connected bool) {
		for _, p := range rows {
			order = append(order, dbSidebarRowKey{id: p.ID, connected: connected})
		}
	}
	if *s.openConnected {
		appendRows(connectedProfiles, true)
	}
	if *s.openDatabases {
		for _, folder := range folders {
			if searching || *s.folderOpen(folder) {
				appendRows(byFolder[folder], false)
			}
		}
	}
	if len(folders) == 0 && *s.openDatabases || len(folders) > 0 && *s.openUngrouped {
		appendRows(ungrouped, false)
	}
	var removable []protocol.DatabaseProfile
	seen := make(map[protocol.DatabaseID]bool)
	for _, key := range s.selection.Visible(order) {
		p := byID[key.id]
		if p.Source == nil && !seen[p.ID] {
			removable = append(removable, p)
			seen[p.ID] = true
		}
	}

	kit.SidebarPane{
		Key: "db-sidebar",
		Header: func() {
			kit.NewSessionButton(c, "db-connect-database", i18n.T(c, "db_sidebar_connect")).Disabled(locked).OnClick(func() {
				s.owner.openEditor(nil, "")
			})
			// Keep the entry in place when selecting so a second click still reaches its row.
			label := i18n.T(c, "db_sidebar_remove_selected", "count", len(removable))
			kit.Ghost(c.Key("db-remove-selected"), label, false).Height(28).FillWidth().PaddingX(8).
				Disabled(locked || len(removable) == 0).Children(func() {
				ui.Text(c, label).FontSize(kit.RowFont).SingleLine().Ellipsis("…")
			}).OnClick(func() {
				s.owner.confirmRemoveProfiles(c, removable)
			})
		},
	}.Draw(c, func() {
		pal := theme.Of(c)

		kit.SidebarGroup{
			Key:   "db-connected",
			Title: i18n.T(c, "db_sidebar_connected"),
			Open:  s.openConnected,
		}.Draw(c, func() {
			ui.Column(c).Gap(2).Children(func() {
				if len(connectedProfiles) == 0 {
					kit.EmptyBox(c, "connected-empty", i18n.T(c, "db_sidebar_connected_empty"))
				} else {
					for _, item := range connectedProfiles {
						s.renderRow(c, item, true, order, byID, folders, locked, false)
					}
				}
			})
		})

		kit.SidebarGroup{
			Key:   "db-databases",
			Title: i18n.T(c, "db_sidebar_databases"),
			Open:  s.openDatabases,
			Actions: func(muted ui.Color) {
				searchColor := muted
				if s.searchOpen || searching {
					searchColor = pal.Foreground
				}
				kit.IconButton(c.Key("search"), icons.Search, i18n.T(c, "db_sidebar_search"), 20, false).
					TextColor(searchColor).OnClick(func() {
					s.searchOpen = !s.searchOpen
					if !s.searchOpen {
						s.searchQuery = ""
					}
				})
				kit.IconButton(c.Key("new-folder"), icons.FolderPlus, i18n.T(c, "db_sidebar_new_folder"), 20, false).
					TextColor(muted).Disabled(locked).OnClick(func() { s.openCreateFolder() })
				kit.IconButton(c.Key("new-conn"), icons.Plus, i18n.T(c, "db_sidebar_new_connection"), 20, false).
					TextColor(muted).Disabled(locked).OnClick(func() { s.owner.openEditor(nil, "") })
			},
		}.Draw(c, func() {
			ui.Column(c).Gap(2).Children(func() {
				if s.searchOpen {
					bar := ui.Row(c.Key("db-search-bar")).FillWidth().AlignItems(ui.Center).Gap(4).Padding(2, 0, 6, 0)
					bar.OnShortcut(0, ui.KeyEscape, func() {
						s.searchQuery = ""
						s.searchOpen = false
					})
					bar.Children(func() {
						ui.TextInput(c.Key("db-search-input"), &s.searchQuery).
							Label(i18n.T(c, "db_sidebar_search")).
							Placeholder(i18n.T(c, "db_sidebar_search_placeholder")).
							FillWidth().Grow(1).Shrink(1).MinWidth(0)
						kit.IconButton(c.Key("db-search-clear"), icons.Close, i18n.T(c, "db_close"), 20, false).
							TextColor(pal.MutedForeground).OnClick(func() {
							if s.searchQuery != "" {
								s.searchQuery = ""
							} else {
								s.searchOpen = false
							}
						})
					})
				}
				if searching && len(byID) == 0 {
					kit.EmptyBox(c, "search-empty", i18n.T(c, "db_sidebar_search_empty"))
					return
				}
				for _, folder := range folders {
					folderName := folder
					items := byFolder[folderName]
					if searching && len(items) == 0 {
						continue
					}
					open := s.folderOpen(folderName)
					if searching {
						forceOpen := true
						open = &forceOpen
					}
					kit.SidebarFolderRow{
						Key:   "folder/" + folderName,
						Title: folderName,
						Open:  open,
						Badge: func() string {
							if len(items) == 0 {
								return ""
							}
							count := fmt.Sprint(len(items))
							ui.Text(c, count).FontSize(kit.CaptionFont).FontFeatures("tnum").TextColor(theme.Of(c).MutedForeground).SingleLine()
							return count
						},
						Trailing: func(hovered bool) {
							if !hovered || locked {
								return
							}
							kit.IconButton(c.Key("add-in-folder"), icons.Plus, i18n.T(c, "db_sidebar_new_in_folder"), 20, false).
								TextColor(theme.Of(c).MutedForeground).OnClick(func() {
								s.owner.openEditor(nil, folderName)
							})
						},
						Menu: func(m *ui.Menu) {
							if m.Item(i18n.T(c, "db_sidebar_new_in_folder")).Disabled(locked).Chosen() {
								s.owner.openEditor(nil, folderName)
							}
							if m.Item(i18n.T(c, "db_sidebar_rename_folder")).Disabled(locked).Chosen() {
								s.openRenameFolder(folderName)
							}
							m.Separator()
							if m.Item(i18n.T(c, "db_sidebar_delete_folder")).Danger().Disabled(locked).Chosen() {
								s.deleteFolder(folderName)
							}
						},
					}.Draw(c, func() {
						for _, item := range items {
							s.renderRow(c, item, false, order, byID, folders, locked, true)
						}
					})
				}
				if len(folders) == 0 {
					for _, item := range ungrouped {
						s.renderRow(c, item, false, order, byID, folders, locked, false)
					}
				}
			})
		})
		if len(folders) > 0 && len(ungrouped) > 0 {
			kit.SidebarGroup{
				Key:   "db-ungrouped",
				Title: i18n.T(c, "db_sidebar_ungrouped"),
				Open:  s.openUngrouped,
			}.Draw(c, func() {
				ui.Column(c).Gap(2).Children(func() {
					for _, item := range ungrouped {
						s.renderRow(c, item, false, order, byID, folders, locked, false)
					}
				})
			})
		}
	})
}

func (s *dbSidebar) renderRow(c *ui.Context, item protocol.DatabaseProfile, inConnectedGroup bool, order []dbSidebarRowKey, byID map[protocol.DatabaseID]protocol.DatabaseProfile, folders []string, locked, nested bool) {
	p := theme.Of(c)
	profile := item
	connected := profile.ID == s.owner.opened
	engine := profileEngine(profile)
	keyPrefix := "db/"
	if inConnectedGroup {
		keyPrefix = "connected/"
	}
	key := dbSidebarRowKey{id: profile.ID, connected: inConnectedGroup}
	selectRow := func(mods ui.Modifiers) bool {
		plain := s.selection.Click(key, order, mods)
		c.Invalidate()
		return plain
	}
	row := kit.SidebarListRow{
		Key:          keyPrefix + profile.ID.String(),
		Title:        profile.Name,
		Detail:       strings.TrimSpace(profile.Notes),
		InlineDetail: true,
		Selected:     s.selection.Has(key),
		Active:       connected,
		Nested:       nested,
		Leading: func() {
			dotColor := p.MutedForeground.Alpha(0.45)
			if connected {
				dotColor = p.Success
			}
			ui.Box(c).Size(7, 7).Radius(3.5).Shrink(0).Background(dotColor)
		},
		Trailing: func(hovered bool) {
			if hovered && !locked {
				ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
					if inConnectedGroup {
						kit.IconButton(c.Key("disconnect"), icons.Close, i18n.T(c, "db_sidebar_disconnect"), 20, false).
							TextColor(p.MutedForeground).OnClick(func() {
							s.owner.closeOpenedTab()
						})
					}
					kit.IconButton(c.Key("edit"), icons.Settings2, i18n.T(c, "db_sidebar_edit"), 20, false).
						TextColor(p.MutedForeground).OnClick(func() {
						s.owner.openEditor(&profile, "")
					})
				})
				return
			}
			if tag := dbEngineTag(engine); tag != "" {
				ui.Text(c, tag).FontSize(kit.CaptionFont).TextColor(p.MutedForeground).SingleLine().Shrink(0)
			}
		},
		Menu: func(m *ui.Menu) {
			wasSelected := s.selection.Has(key)
			ctxKeys := s.selection.Context(key, order)
			if !wasSelected {
				c.Invalidate()
			}
			var uniqueIDs, batchIDs []protocol.DatabaseID
			var batchProfiles []protocol.DatabaseProfile
			seenIDs := make(map[protocol.DatabaseID]bool, len(ctxKeys))
			anyHasFolder := false
			for _, k := range ctxKeys {
				if seenIDs[k.id] {
					continue
				}
				seenIDs[k.id] = true
				uniqueIDs = append(uniqueIDs, k.id)
				if prof, ok := byID[k.id]; ok && prof.Source == nil {
					batchIDs = append(batchIDs, k.id)
					batchProfiles = append(batchProfiles, prof)
					if strings.TrimSpace(prof.Folder) != "" {
						anyHasFolder = true
					}
				}
			}
			if len(uniqueIDs) > 1 {
				if len(folders) > 0 || anyHasFolder {
					m.Submenu(i18n.T(c, "db_sidebar_move_to_folder"), func(sub *ui.Menu) {
						if sub.Item(i18n.T(c, "db_sidebar_ungrouped")).Disabled(locked || len(batchIDs) == 0).Chosen() {
							s.owner.moveProfiles(batchIDs, "")
						}
						for _, f := range folders {
							target := f
							if sub.Item(target).Disabled(locked || len(batchIDs) == 0).Chosen() {
								s.owner.moveProfiles(batchIDs, target)
							}
						}
					})
					m.Separator()
				}
				if m.Item(i18n.T(c, "db_sidebar_remove_selected", "count", len(batchProfiles))).Danger().Disabled(locked || len(batchProfiles) == 0).Chosen() {
					s.owner.confirmRemoveProfiles(c, batchProfiles)
				}
				return
			}
			if m.Item(i18n.T(c, "db_sidebar_open")).Disabled(locked).Chosen() {
				selectRow(0)
				s.owner.openProfile(profile)
			}
			if connected {
				if m.Item(i18n.T(c, "db_sidebar_disconnect")).Disabled(locked).Chosen() {
					s.owner.closeOpenedTab()
				}
			}
			if m.Item(i18n.T(c, "db_sidebar_edit")).Disabled(locked).Chosen() {
				s.owner.openEditor(&profile, "")
			}
			if len(folders) > 0 || profile.Folder != "" {
				m.Submenu(i18n.T(c, "db_sidebar_move_to_folder"), func(sub *ui.Menu) {
					if sub.Item(i18n.T(c, "db_sidebar_ungrouped")).Checked(profile.Folder == "").Disabled(locked).Chosen() && profile.Folder != "" {
						s.owner.moveProfile(profile, "")
					}
					for _, f := range folders {
						target := f
						if sub.Item(target).Checked(profile.Folder == target).Disabled(locked).Chosen() && profile.Folder != target {
							s.owner.moveProfile(profile, target)
						}
					}
				})
			}
			m.Separator()
			if m.Item(i18n.T(c, "db_sidebar_check")).Disabled(locked).Chosen() {
				s.owner.checkProfile(profile)
			}
			m.Separator()
			if m.Item(i18n.T(c, "db_sidebar_delete")).Danger().Disabled(locked).Chosen() {
				s.owner.confirmRemoveProfile(c, profile)
			}
		},
	}.Draw(c)
	row.OnClick(func() {
		if selectRow(row.ClickModifiers()) && inConnectedGroup && !locked {
			s.owner.home = false
		}
	})
	if !locked && row.DoubleClicked() && (c.Modifiers()|row.ClickModifiers()) == 0 && selectRow(0) {
		s.owner.openProfile(profile)
	}
}

func (s *dbSidebar) renderDialogs(c *ui.Context) {
	if !s.dialogOpen {
		return
	}
	title := i18n.T(c, "db_sidebar_new_folder")
	if s.dialogKind == "rename" {
		title = i18n.T(c, "db_sidebar_rename_folder")
	}
	kit.FormDialog(c, &s.dialogOpen, title, func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Text(c, i18n.T(c, "db_sidebar_folder_name")).FontSize(kit.RowFont).TextColor(theme.Of(c).Foreground)
			input := ui.TextInput(c.Key("db-folder-name"), &s.dialogDraft).
				Label(i18n.T(c, "db_sidebar_folder_name")).
				Placeholder(i18n.T(c, "db_sidebar_folder_placeholder")).
				FillWidth()
			input.OnSubmit(func() {
				s.submitFolderDialog(c)
			})
			if s.dialogError != "" {
				ui.Text(c, s.dialogError).FontSize(kit.CaptionFont).TextColor(theme.Of(c).Danger)
			}
		})
	}, func() {
		kit.Secondary(c.Key("cancel"), i18n.T(c, "db_sidebar_cancel")).OnClick(func() {
			s.dialogOpen = false
			s.dialogError = ""
		})
		saveLabel := i18n.T(c, "db_sidebar_save")
		kit.Primary(c.Key("save"), saveLabel, strings.TrimSpace(s.dialogDraft) == "").Children(func() {
			ui.Text(c, saveLabel).FontSize(kit.RowFont).SingleLine()
		}).OnClick(func() {
			s.submitFolderDialog(c)
		})
	})
}
