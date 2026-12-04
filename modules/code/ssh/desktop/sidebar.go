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

type sshSidebarCallbacks struct {
	NewConnection     func(c *ui.Context, folder string)
	Open              func(c *ui.Context, id protocol.SshID)
	FocusConnected    func(c *ui.Context, id protocol.SshID)
	Disconnect        func(c *ui.Context, id protocol.SshID)
	Edit              func(c *ui.Context, id protocol.SshID)
	Move              func(c *ui.Context, id protocol.SshID, folder string)
	Check             func(c *ui.Context, id protocol.SshID)
	Run               func(c *ui.Context, id protocol.SshID)
	Transfer          func(c *ui.Context, id protocol.SshID)
	Remove            func(c *ui.Context, id protocol.SshID)
	RenameFolder      func(c *ui.Context, oldName, newName string)
	DeleteFolder      func(c *ui.Context, name string)
	Import            func(c *ui.Context)
	DismissImportHint func()
}

type sshSidebar struct {
	selectedID    protocol.SshID
	lastActiveID  protocol.SshID
	customFolders []string
	openConnected *bool
	openServers   *bool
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

func newSSHSidebar() *sshSidebar {
	openConnected, openServers, openUngrouped := true, true, true
	return &sshSidebar{
		openConnected: &openConnected,
		openServers:   &openServers,
		openUngrouped: &openUngrouped,
		openFolders:   map[string]*bool{},
	}
}

func (s *sshSidebar) syncSelection(profiles []protocol.SshProfile, activeID protocol.SshID) {
	if activeID != s.lastActiveID && activeID != (protocol.SshID{}) {
		s.selectedID = activeID
	} else if s.selectedID != (protocol.SshID{}) {
		if !slices.ContainsFunc(profiles, func(p protocol.SshProfile) bool { return p.ID == s.selectedID }) {
			s.selectedID = activeID
		}
	} else if activeID != (protocol.SshID{}) {
		s.selectedID = activeID
	}
	s.lastActiveID = activeID
}

func (s *sshSidebar) selectProfile(c *ui.Context, id protocol.SshID) {
	if s.selectedID != id {
		s.selectedID = id
		if c != nil {
			c.Invalidate()
		}
	}
}

func (s *sshSidebar) folderOpen(name string) *bool {
	if b, ok := s.openFolders[name]; ok {
		return b
	}
	b := true
	s.openFolders[name] = &b
	return &b
}

func (s *sshSidebar) allFolders(profiles []protocol.SshProfile, extra string) []string {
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
	for _, p := range profiles {
		add(p.Folder)
	}
	add(extra)
	slices.Sort(folders)
	return folders
}

func (s *sshSidebar) openCreateFolder() {
	s.dialogOpen = true
	s.dialogKind = "create"
	s.dialogOld = ""
	s.dialogDraft = ""
	s.dialogError = ""
}

func (s *sshSidebar) openRenameFolder(name string) {
	s.dialogOpen = true
	s.dialogKind = "rename"
	s.dialogOld = name
	s.dialogDraft = name
	s.dialogError = ""
}

func (s *sshSidebar) deleteFolder(c *ui.Context, name string, cb sshSidebarCallbacks) {
	s.customFolders = slices.DeleteFunc(s.customFolders, func(f string) bool { return f == name })
	delete(s.openFolders, name)
	if cb.DeleteFolder != nil {
		cb.DeleteFolder(c, name)
	}
}

func (s *sshSidebar) submitFolderDialog(c *ui.Context, cb sshSidebarCallbacks) {
	name := strings.TrimSpace(s.dialogDraft)
	if name == "" || len(name) > 128 || strings.ContainsFunc(name, unicode.IsControl) {
		s.dialogError = i18n.T(c, "ssh_sidebar_folder_invalid")
		return
	}
	if s.dialogKind == "rename" && name == s.dialogOld {
		s.dialogOpen = false
		s.dialogError = ""
		return
	}
	if s.dialogKind == "create" {
		if !slices.Contains(s.customFolders, name) {
			s.customFolders = append(s.customFolders, name)
		}
		b := true
		s.openFolders[name] = &b
		s.dialogOpen = false
		s.dialogError = ""
		return
	}
	oldName := s.dialogOld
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
	if cb.RenameFolder != nil {
		cb.RenameFolder(c, oldName, name)
	}
}

func matchesSSHSearch(profile protocol.SshProfile, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	return strings.Contains(strings.ToLower(profile.Name), q) ||
		strings.Contains(strings.ToLower(profile.Notes), q) ||
		strings.Contains(strings.ToLower(profile.Host), q)
}

func (s *sshSidebar) render(c *ui.Context, profiles []protocol.SshProfile, connected map[protocol.SshID]bool, activeID protocol.SshID, locked bool, importHintDismissed bool, cb sshSidebarCallbacks) {
	s.syncSelection(profiles, activeID)
	selectedID := s.selectedID
	if selectedID == (protocol.SshID{}) {
		selectedID = activeID
	}
	query := strings.TrimSpace(s.searchQuery)
	searching := query != ""
	folders := s.allFolders(profiles, "")
	byFolder := map[string][]protocol.SshProfile{}
	var ungrouped []protocol.SshProfile
	var connectedProfiles []protocol.SshProfile
	matchedTotal := 0
	for _, p := range profiles {
		if !matchesSSHSearch(p, query) {
			continue
		}
		matchedTotal++
		if connected[p.ID] {
			connectedProfiles = append(connectedProfiles, p)
		}
		if f := strings.TrimSpace(p.Folder); f != "" {
			byFolder[f] = append(byFolder[f], p)
		} else {
			ungrouped = append(ungrouped, p)
		}
	}

	kit.SidebarPane{
		Key: "ssh-sidebar",
		Header: func() {
			kit.NewSessionButton(c, "ssh-connect-server", i18n.T(c, "ssh_sidebar_connect")).Disabled(locked).OnClick(func() {
				if cb.NewConnection != nil {
					cb.NewConnection(c, "")
				}
			})
		},
	}.Draw(c, func() {
		pal := theme.Of(c)
		if !importHintDismissed {
			s.renderImportHintCard(c, locked, cb)
		}

		kit.SidebarGroup{
			Key:   "ssh-connected",
			Title: i18n.T(c, "ssh_sidebar_connected"),
			Open:  s.openConnected,
		}.Draw(c, func() {
			ui.Column(c).Gap(2).Children(func() {
				if len(connectedProfiles) == 0 {
					ui.Text(c, i18n.T(c, "ssh_sidebar_connected_empty")).
						FontSize(14).TextColor(pal.MutedForeground).Padding(4, 8)
				} else {
					for _, item := range connectedProfiles {
						s.renderRow(c, item, true, true, selectedID, folders, locked, false, cb)
					}
				}
			})
		})

		kit.SidebarGroup{
			Key:   "ssh-servers",
			Title: i18n.T(c, "ssh_sidebar_servers"),
			Open:  s.openServers,
			Actions: func(muted ui.Color) {
				searchColor := muted
				if s.searchOpen || searching {
					searchColor = pal.Foreground
				}
				kit.IconButton(c.Key("search"), icons.Search, i18n.T(c, "ssh_sidebar_search"), 20, false).
					TextColor(searchColor).OnClick(func() {
					s.searchOpen = !s.searchOpen
					if !s.searchOpen {
						s.searchQuery = ""
					}
				})
				kit.IconButton(c.Key("import"), icons.Download, i18n.T(c, "ssh_import_action"), 20, false).
					TextColor(muted).Disabled(locked).OnClick(func() {
					if cb.Import != nil {
						cb.Import(c)
					}
				})
				kit.IconButton(c.Key("new-folder"), icons.FolderPlus, i18n.T(c, "ssh_sidebar_new_folder"), 20, false).
					TextColor(muted).Disabled(locked).OnClick(func() { s.openCreateFolder() })
				kit.IconButton(c.Key("new-conn"), icons.Plus, i18n.T(c, "ssh_sidebar_new_connection"), 20, false).
					TextColor(muted).Disabled(locked).OnClick(func() {
					if cb.NewConnection != nil {
						cb.NewConnection(c, "")
					}
				})
			},
		}.Draw(c, func() {
			ui.Column(c).Gap(2).Children(func() {
				if s.searchOpen {
					bar := ui.Row(c.Key("ssh-search-bar")).FillWidth().AlignItems(ui.Center).Gap(4).Padding(2, 0, 6, 0)
					bar.OnShortcut(0, ui.KeyEscape, func() {
						s.searchQuery = ""
						s.searchOpen = false
					})
					bar.Children(func() {
						ui.TextInput(c.Key("ssh-search-input"), &s.searchQuery).
							Label(i18n.T(c, "ssh_sidebar_search")).
							Placeholder(i18n.T(c, "ssh_sidebar_search_placeholder")).
							FillWidth().Grow(1).Shrink(1).MinWidth(0)
						kit.IconButton(c.Key("ssh-search-clear"), icons.Close, i18n.T(c, "close"), 20, false).
							TextColor(pal.MutedForeground).OnClick(func() {
							if s.searchQuery != "" {
								s.searchQuery = ""
							} else {
								s.searchOpen = false
							}
						})
					})
				}
				if searching && matchedTotal == 0 {
					ui.Text(c, i18n.T(c, "ssh_sidebar_search_empty")).
						FontSize(14).TextColor(pal.MutedForeground).Padding(4, 8)
					return
				}
				visibleFolders := 0
				for _, folder := range folders {
					folderName := folder
					items := byFolder[folderName]
					if searching && len(items) == 0 {
						continue
					}
					visibleFolders++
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
							kit.IconButton(c.Key("add-in-folder"), icons.Plus, i18n.T(c, "ssh_sidebar_new_in_folder"), 20, false).
								TextColor(theme.Of(c).MutedForeground).OnClick(func() {
								if cb.NewConnection != nil {
									cb.NewConnection(c, folderName)
								}
							})
						},
						Menu: func(m *ui.Menu) {
							if m.Item(i18n.T(c, "ssh_sidebar_new_in_folder")).Disabled(locked).Chosen() && cb.NewConnection != nil {
								cb.NewConnection(c, folderName)
							}
							if m.Item(i18n.T(c, "ssh_sidebar_rename_folder")).Disabled(locked).Chosen() {
								s.openRenameFolder(folderName)
							}
							m.Separator()
							if m.Item(i18n.T(c, "ssh_sidebar_delete_folder")).Danger().Disabled(locked).Chosen() {
								s.deleteFolder(c, folderName, cb)
							}
						},
					}.Draw(c, func() {
						for _, item := range items {
							s.renderRow(c, item, connected[item.ID], false, selectedID, folders, locked, true, cb)
						}
					})
				}
				if visibleFolders == 0 {
					for _, item := range ungrouped {
						s.renderRow(c, item, connected[item.ID], false, selectedID, folders, locked, false, cb)
					}
				}
			})
		})
		if len(folders) > 0 && len(ungrouped) > 0 && (!searching || matchedTotal > 0) {
			kit.SidebarGroup{
				Key:   "ssh-ungrouped",
				Title: i18n.T(c, "ssh_sidebar_ungrouped"),
				Open:  s.openUngrouped,
			}.Draw(c, func() {
				ui.Column(c).Gap(2).Children(func() {
					for _, item := range ungrouped {
						s.renderRow(c, item, connected[item.ID], false, selectedID, folders, locked, false, cb)
					}
				})
			})
		}
	})
}

func (s *sshSidebar) renderImportHintCard(c *ui.Context, locked bool, cb sshSidebarCallbacks) {
	pal := theme.Of(c)
	title := i18n.T(c, "ssh_import_card_title")
	desc := i18n.T(c, "ssh_import_card_desc")
	bgAlpha, hoverAlpha := float32(0.11), float32(0.16)
	borderAlpha, hoverBorderAlpha := float32(0.34), float32(0.50)
	iconBgAlpha, iconBorderAlpha := float32(0.18), float32(0.28)
	if !pal.Dark {
		bgAlpha, hoverAlpha = 0.07, 0.11
		borderAlpha, hoverBorderAlpha = 0.26, 0.42
		iconBgAlpha, iconBorderAlpha = 0.12, 0.22
	}
	ui.Box(c.Key("ssh-import-card")).FillWidth().Margin(0, 0, 8, 0).Children(func() {
		card := ui.ButtonBase(c.Key("open")).Label(title).FillWidth().
			Padding(10, 28, 10, 10).Radius(pal.Radius + 2).
			Cursor(ui.CursorPointer).Disabled(locked)
		if card.Hovered() && !locked {
			card.Background(pal.Primary.Alpha(hoverAlpha)).Border(1, pal.Primary.Alpha(hoverBorderAlpha))
		} else {
			card.Background(pal.Primary.Alpha(bgAlpha)).Border(1, pal.Primary.Alpha(borderAlpha))
		}
		card.OnClick(func() {
			if cb.Import != nil {
				cb.Import(c)
			}
		}).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Box(c.Key("icon")).Size(34, 34).Radius(pal.Radius).Shrink(0).Center().
					Background(pal.Primary.Alpha(iconBgAlpha)).
					Border(1, pal.Primary.Alpha(iconBorderAlpha)).Children(func() {
					ui.Icon(c, icons.Download).FontSize(16).TextColor(pal.Primary)
				})
				ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, title).FontSize(14).FontWeight(600).TextColor(pal.Foreground).SingleLine().Ellipsis("…")
					ui.Text(c, desc).FontSize(14).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…")
				})
			})
		})
		kit.IconButton(c.Key("dismiss"), icons.Close, i18n.T(c, "close"), 20, false).
			Absolute().Top(6).Right(6).TextColor(pal.MutedForeground).OnClick(func() {
			if cb.DismissImportHint != nil {
				cb.DismissImportHint()
			}
		})
	})
}

func (s *sshSidebar) renderRow(c *ui.Context, item protocol.SshProfile, isConnected, inConnectedGroup bool, selectedID protocol.SshID, folders []string, locked, nested bool, cb sshSidebarCallbacks) {
	p := theme.Of(c)
	profile := item
	keyPrefix := "ssh/"
	if inConnectedGroup {
		keyPrefix = "connected/"
	}
	kit.SidebarListRow{
		Key:      keyPrefix + profile.ID.String(),
		Title:    profile.Name,
		Detail:   strings.TrimSpace(profile.Notes),
		Selected: profile.ID == selectedID,
		Active:   isConnected,
		Nested:   nested,
		Leading: func() {
			dotColor := p.MutedForeground.Alpha(0.45)
			if isConnected {
				dotColor = p.Success
			}
			ui.Box(c).Size(7, 7).Radius(3.5).Shrink(0).Background(dotColor)
		},
		Trailing: func(hovered bool) {
			if hovered && !locked {
				ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
					if inConnectedGroup && cb.Disconnect != nil {
						kit.IconButton(c.Key("disconnect"), icons.Close, i18n.T(c, "ssh_sidebar_disconnect"), 20, false).
							TextColor(p.MutedForeground).OnClick(func() {
							cb.Disconnect(c, profile.ID)
						})
					}
					kit.IconButton(c.Key("edit"), icons.Settings2, i18n.T(c, "ssh_sidebar_edit"), 20, false).
						TextColor(p.MutedForeground).OnClick(func() {
						if cb.Edit != nil {
							cb.Edit(c, profile.ID)
						}
					})
				})
				return
			}
			if isConnected && !inConnectedGroup {
				ui.Text(c, i18n.T(c, "ssh_sidebar_connected")).FontSize(kit.CaptionFont).TextColor(p.MutedForeground).SingleLine().Shrink(0)
			}
		},
		Menu: func(m *ui.Menu) {
			if m.Item(i18n.T(c, "ssh_sidebar_open")).Disabled(locked).Chosen() {
				s.selectProfile(c, profile.ID)
				if cb.Open != nil {
					cb.Open(c, profile.ID)
				}
			}
			if isConnected && cb.Disconnect != nil {
				if m.Item(i18n.T(c, "ssh_sidebar_disconnect")).Disabled(locked).Chosen() {
					cb.Disconnect(c, profile.ID)
				}
			}
			if m.Item(i18n.T(c, "ssh_sidebar_edit")).Disabled(locked).Chosen() && cb.Edit != nil {
				cb.Edit(c, profile.ID)
			}
			if len(folders) > 0 || profile.Folder != "" {
				m.Submenu(i18n.T(c, "ssh_sidebar_move_to_folder"), func(sub *ui.Menu) {
					if sub.Item(i18n.T(c, "ssh_sidebar_ungrouped")).Checked(profile.Folder == "").Disabled(locked).Chosen() && profile.Folder != "" && cb.Move != nil {
						cb.Move(c, profile.ID, "")
					}
					for _, f := range folders {
						target := f
						if sub.Item(target).Checked(profile.Folder == target).Disabled(locked).Chosen() && profile.Folder != target && cb.Move != nil {
							cb.Move(c, profile.ID, target)
						}
					}
				})
			}
			m.Separator()
			if m.Item(i18n.T(c, "ssh_sidebar_check")).Disabled(locked).Chosen() && cb.Check != nil {
				cb.Check(c, profile.ID)
			}
			if m.Item(i18n.T(c, "ssh_sidebar_run")).Disabled(locked).Chosen() && cb.Run != nil {
				cb.Run(c, profile.ID)
			}
			if m.Item(i18n.T(c, "ssh_sidebar_transfer")).Disabled(locked).Chosen() && cb.Transfer != nil {
				cb.Transfer(c, profile.ID)
			}
			m.Separator()
			if m.Item(i18n.T(c, "ssh_sidebar_delete")).Danger().Disabled(locked).Chosen() && cb.Remove != nil {
				cb.Remove(c, profile.ID)
			}
		},
		OnClick: func() {
			s.selectProfile(c, profile.ID)
			if inConnectedGroup && cb.FocusConnected != nil {
				cb.FocusConnected(c, profile.ID)
			}
		},
		OnDoubleClick: func() {
			s.selectProfile(c, profile.ID)
			if cb.Open != nil {
				cb.Open(c, profile.ID)
			}
		},
	}.Draw(c)
}

func (s *sshSidebar) renderDialogs(c *ui.Context, cb sshSidebarCallbacks) {
	if !s.dialogOpen {
		s.dialogError = ""
		return
	}
	title := i18n.T(c, "ssh_sidebar_new_folder")
	if s.dialogKind == "rename" {
		title = i18n.T(c, "ssh_sidebar_rename_folder")
	}
	kit.FormDialog(c, &s.dialogOpen, title, func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Text(c, i18n.T(c, "ssh_sidebar_folder_name")).FontSize(kit.RowFont).TextColor(theme.Of(c).Foreground)
			input := ui.TextInput(c.Key("ssh-folder-name"), &s.dialogDraft).
				Label(i18n.T(c, "ssh_sidebar_folder_name")).
				Placeholder(i18n.T(c, "ssh_sidebar_folder_placeholder")).
				FillWidth()
			input.OnSubmit(func() {
				s.submitFolderDialog(c, cb)
			})
			if s.dialogError != "" {
				ui.Text(c, s.dialogError).FontSize(kit.CaptionFont).TextColor(theme.Of(c).Danger)
			}
		})
	}, func() {
		kit.Secondary(c.Key("cancel"), i18n.T(c, "ssh_sidebar_cancel")).OnClick(func() {
			s.dialogOpen = false
			s.dialogError = ""
		})
		saveLabel := i18n.T(c, "ssh_sidebar_save")
		kit.Primary(c.Key("save"), saveLabel, strings.TrimSpace(s.dialogDraft) == "").Children(func() {
			ui.Text(c, saveLabel).FontSize(14).SingleLine()
		}).OnClick(func() {
			s.submitFolderDialog(c, cb)
		})
	})
	if !s.dialogOpen {
		s.dialogError = ""
	}
}
