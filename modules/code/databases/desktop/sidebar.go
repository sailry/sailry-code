package desktop

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type dbSidebar struct {
	owner         *dbWorkspace
	selectedID    protocol.DatabaseID
	customFolders []string
	openDatabases *bool
	openUngrouped *bool
	openFolders   map[string]*bool

	dialogOpen  bool
	dialogKind  string // "create" | "rename"
	dialogOld   string
	dialogDraft string
	dialogError string
}

func newDBSidebar(owner *dbWorkspace) *dbSidebar {
	openDatabases, openUngrouped := true, true
	return &dbSidebar{
		owner:         owner,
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

func (s *dbSidebar) syncSelection() {
	active := s.owner.activeProfileID()
	if s.selectedID != (protocol.DatabaseID{}) {
		if !slices.ContainsFunc(s.owner.profiles, func(p protocol.DatabaseProfile) bool { return p.ID == s.selectedID }) {
			s.selectedID = active
		}
	} else if active != (protocol.DatabaseID{}) {
		s.selectedID = active
	}
}

func (s *dbSidebar) selectProfile(c *ui.Context, id protocol.DatabaseID) {
	if s.selectedID != id {
		s.selectedID = id
		if c != nil {
			c.Invalidate()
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

func (s *dbSidebar) render(c *ui.Context) {
	s.syncSelection()
	profiles := s.owner.profiles
	folders := s.allFolders("")
	selectedID := s.selectedID
	if selectedID == (protocol.DatabaseID{}) {
		selectedID = s.owner.activeProfileID()
	}
	locked := s.owner.locked()

	byFolder := map[string][]protocol.DatabaseProfile{}
	var ungrouped []protocol.DatabaseProfile
	for _, p := range profiles {
		if f := strings.TrimSpace(p.Folder); f != "" {
			byFolder[f] = append(byFolder[f], p)
		} else {
			ungrouped = append(ungrouped, p)
		}
	}

	kit.SidebarPane{
		Key: "db-sidebar",
		Header: func() {
			kit.NewSessionButton(c, "db-connect-database", i18n.T(c, "db_sidebar_connect")).Disabled(locked).OnClick(func() {
				s.owner.openEditor(nil, "")
			})
		},
	}.Draw(c, func() {
		kit.SidebarGroup{
			Key:   "db-databases",
			Title: i18n.T(c, "db_sidebar_databases"),
			Open:  s.openDatabases,
			Actions: func(muted ui.Color) {
				kit.IconButton(c.Key("new-folder"), icons.FolderPlus, i18n.T(c, "db_sidebar_new_folder"), 20, false).
					TextColor(muted).Disabled(locked).OnClick(func() { s.openCreateFolder() })
				kit.IconButton(c.Key("new-conn"), icons.Plus, i18n.T(c, "db_sidebar_new_connection"), 20, false).
					TextColor(muted).Disabled(locked).OnClick(func() { s.owner.openEditor(nil, "") })
			},
		}.Draw(c, func() {
			ui.Column(c).Gap(2).Children(func() {
				for _, folder := range folders {
					folderName := folder
					items := byFolder[folderName]
					open := s.folderOpen(folderName)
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
							s.renderRow(c, item, selectedID, folders, locked, true)
						}
					})
				}
				if len(folders) == 0 {
					for _, item := range ungrouped {
						s.renderRow(c, item, selectedID, folders, locked, false)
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
						s.renderRow(c, item, selectedID, folders, locked, false)
					}
				})
			})
		}
	})
}

func (s *dbSidebar) renderRow(c *ui.Context, item protocol.DatabaseProfile, selectedID protocol.DatabaseID, folders []string, locked, nested bool) {
	p := theme.Of(c)
	profile := item
	connected := profile.ID == s.owner.opened
	engine := profileEngine(profile)
	kit.SidebarListRow{
		Key:      "db/" + profile.ID.String(),
		Title:    profile.Name,
		Selected: profile.ID == selectedID,
		Active:   connected,
		Nested:   nested,
		Leading: func() {
			dotColor := p.MutedForeground.Alpha(0.45)
			if connected {
				dotColor = p.Success
			}
			ui.Box(c).Size(7, 7).Radius(3.5).Shrink(0).Background(dotColor)
		},
		Trailing: func(hovered bool) {
			if hovered && !locked {
				kit.IconButton(c.Key("edit"), icons.Settings2, i18n.T(c, "db_sidebar_edit"), 20, false).
					TextColor(p.MutedForeground).OnClick(func() {
					s.owner.openEditor(&profile, "")
				})
				return
			}
			if tag := dbEngineTag(engine); tag != "" {
				ui.Text(c, tag).FontSize(kit.CaptionFont).TextColor(p.MutedForeground).SingleLine().Shrink(0)
			}
		},
		Menu: func(m *ui.Menu) {
			if m.Item(i18n.T(c, "db_sidebar_open")).Disabled(locked).Chosen() {
				s.selectProfile(c, profile.ID)
				s.owner.openProfile(profile)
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
		OnClick: func() {
			s.selectProfile(c, profile.ID)
		},
		OnDoubleClick: func() {
			if locked {
				return
			}
			s.selectProfile(c, profile.ID)
			s.owner.openProfile(profile)
		},
	}.Draw(c)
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
