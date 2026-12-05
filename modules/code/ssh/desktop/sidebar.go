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
					kit.EmptyBox(c, "connected-empty", i18n.T(c, "ssh_sidebar_connected_empty"))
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
				kit.MenuButton(c.Key("more"), "ssh-servers-more", func(b ui.Element) {
					kit.IconLook(c, b.Disabled(locked), icons.EllipsisVertical, i18n.T(c, "ssh_sidebar_more"), "", 20, false)
					b.TextColor(muted)
				}, func(m *kit.Menu) {
					if m.Item(i18n.T(c, "ssh_sidebar_new_folder")).Disabled(locked).Chosen() {
						s.openCreateFolder()
					}
					if m.Item(i18n.T(c, "ssh_import_action")).Disabled(locked).Chosen() && cb.Import != nil {
						cb.Import(c)
					}
				}, kit.MenuOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd})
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
					kit.EmptyBox(c, "search-empty", i18n.T(c, "ssh_sidebar_search_empty"))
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

var (
	sshImportBannerDarkSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 360 72" fill="none">` +
		`<defs>` +
		`<linearGradient id="base" x1="0" y1="0" x2="360" y2="72" gradientUnits="userSpaceOnUse">` +
		`<stop offset="0%" stop-color="#1A305B"/>` +
		`<stop offset="48%" stop-color="#141E38"/>` +
		`<stop offset="100%" stop-color="#171D34"/>` +
		`</linearGradient>` +
		`<radialGradient id="glow" cx="54" cy="36" r="128" gradientUnits="userSpaceOnUse">` +
		`<stop offset="0%" stop-color="#3B82F6" stop-opacity="0.34"/>` +
		`<stop offset="55%" stop-color="#6366F1" stop-opacity="0.10"/>` +
		`<stop offset="100%" stop-color="#1E3A8A" stop-opacity="0"/>` +
		`</radialGradient>` +
		`<linearGradient id="ribbon1" x1="150" y1="72" x2="352" y2="4" gradientUnits="userSpaceOnUse">` +
		`<stop offset="0%" stop-color="#1D4ED8" stop-opacity="0.06"/>` +
		`<stop offset="45%" stop-color="#3B82F6" stop-opacity="0.28"/>` +
		`<stop offset="100%" stop-color="#6366F1" stop-opacity="0.36"/>` +
		`</linearGradient>` +
		`<linearGradient id="ribbon2" x1="196" y1="72" x2="360" y2="20" gradientUnits="userSpaceOnUse">` +
		`<stop offset="0%" stop-color="#2563EB" stop-opacity="0.04"/>` +
		`<stop offset="55%" stop-color="#4F46E5" stop-opacity="0.24"/>` +
		`<stop offset="100%" stop-color="#312E81" stop-opacity="0.32"/>` +
		`</linearGradient>` +
		`<linearGradient id="crest" x1="146" y1="72" x2="340" y2="0" gradientUnits="userSpaceOnUse">` +
		`<stop offset="0%" stop-color="#60A5FA" stop-opacity="0"/>` +
		`<stop offset="38%" stop-color="#7AA8FF" stop-opacity="0.46"/>` +
		`<stop offset="78%" stop-color="#818CF8" stop-opacity="0.22"/>` +
		`<stop offset="100%" stop-color="#A5B4FC" stop-opacity="0"/>` +
		`</linearGradient>` +
		`</defs>` +
		`<rect width="360" height="72" fill="url(#base)"/>` +
		`<rect width="360" height="72" fill="url(#glow)"/>` +
		`<path d="M148 72 C204 68 232 20 302 6 C326 1 345 0 360 0 L360 72 Z" fill="url(#ribbon1)"/>` +
		`<path d="M196 72 C248 58 278 28 360 18 L360 72 Z" fill="url(#ribbon2)"/>` +
		`<path d="M148 72 C204 68 232 20 302 6 C326 1 345 0 360 0" stroke="url(#crest)" stroke-width="1.2"/>` +
		`</svg>`))

	sshImportBannerLightSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 360 72" fill="none">` +
		`<defs>` +
		`<linearGradient id="base" x1="0" y1="0" x2="360" y2="72" gradientUnits="userSpaceOnUse">` +
		`<stop offset="0%" stop-color="#EAF2FF"/>` +
		`<stop offset="52%" stop-color="#F3F6FF"/>` +
		`<stop offset="100%" stop-color="#F7F8FE"/>` +
		`</linearGradient>` +
		`<radialGradient id="glow" cx="54" cy="36" r="128" gradientUnits="userSpaceOnUse">` +
		`<stop offset="0%" stop-color="#3B82F6" stop-opacity="0.16"/>` +
		`<stop offset="60%" stop-color="#6366F1" stop-opacity="0.05"/>` +
		`<stop offset="100%" stop-color="#6366F1" stop-opacity="0"/>` +
		`</radialGradient>` +
		`<linearGradient id="ribbon1" x1="150" y1="72" x2="352" y2="4" gradientUnits="userSpaceOnUse">` +
		`<stop offset="0%" stop-color="#3B82F6" stop-opacity="0.03"/>` +
		`<stop offset="48%" stop-color="#3B82F6" stop-opacity="0.13"/>` +
		`<stop offset="100%" stop-color="#6366F1" stop-opacity="0.16"/>` +
		`</linearGradient>` +
		`<linearGradient id="ribbon2" x1="196" y1="72" x2="360" y2="20" gradientUnits="userSpaceOnUse">` +
		`<stop offset="0%" stop-color="#2563EB" stop-opacity="0.02"/>` +
		`<stop offset="55%" stop-color="#6366F1" stop-opacity="0.11"/>` +
		`<stop offset="100%" stop-color="#4F46E5" stop-opacity="0.14"/>` +
		`</linearGradient>` +
		`<linearGradient id="crest" x1="146" y1="72" x2="340" y2="0" gradientUnits="userSpaceOnUse">` +
		`<stop offset="0%" stop-color="#60A5FA" stop-opacity="0"/>` +
		`<stop offset="42%" stop-color="#60A5FA" stop-opacity="0.38"/>` +
		`<stop offset="82%" stop-color="#818CF8" stop-opacity="0.18"/>` +
		`<stop offset="100%" stop-color="#818CF8" stop-opacity="0"/>` +
		`</linearGradient>` +
		`</defs>` +
		`<rect width="360" height="72" fill="url(#base)"/>` +
		`<rect width="360" height="72" fill="url(#glow)"/>` +
		`<path d="M148 72 C204 68 232 20 302 6 C326 1 345 0 360 0 L360 72 Z" fill="url(#ribbon1)"/>` +
		`<path d="M196 72 C248 58 278 28 360 18 L360 72 Z" fill="url(#ribbon2)"/>` +
		`<path d="M148 72 C204 68 232 20 302 6 C326 1 345 0 360 0" stroke="url(#crest)" stroke-width="1.2"/>` +
		`</svg>`))
)

func (s *sshSidebar) renderImportHintCard(c *ui.Context, locked bool, cb sshSidebarCallbacks) {
	pal := theme.Of(c)
	title := i18n.T(c, "ssh_import_card_title")
	desc := i18n.T(c, "ssh_import_card_desc")
	bannerSVG := sshImportBannerLightSVG
	hoverSheen := pal.Primary.Alpha(0.04)
	iconBg := pal.Primary.Alpha(0.12)
	iconInk := pal.Primary
	titleInk := pal.Foreground
	descInk := pal.MutedForeground
	dismissInk := pal.MutedForeground
	if pal.Dark {
		bannerSVG = sshImportBannerDarkSVG
		hoverSheen = pal.Foreground.Alpha(0.04)
		iconBg = pal.Foreground.Alpha(0.10)
		iconInk = pal.Foreground.Alpha(0.92)
		titleInk = pal.Foreground.Alpha(0.95)
		descInk = pal.MutedForeground
		dismissInk = pal.MutedForeground
	}
	ui.Box(c.Key("ssh-import-card")).FillWidth().Margin(0, 0, 8, 0).Children(func() {
		card := ui.ButtonBase(c.Key("open")).Label(title).FillWidth().
			Radius(pal.RadiusLg).Clip().
			Cursor(ui.CursorPointer).Disabled(locked)
		hovered := card.Hovered() && !locked
		card.Draw(func(pt *ui.Painter, r ui.Rect) {
			pt.Clip(r, pal.RadiusLg, func() {
				pt.Image(bannerSVG, r, ui.FillBox)
				if hovered {
					pt.Fill(r, hoverSheen, 0)
				}
			})
		}).OnClick(func() {
			if cb.Import != nil {
				cb.Import(c)
			}
		}).Children(func() {
			ui.Row(c).FillWidth().Padding(10, 26, 10, 12).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Box(c.Key("icon")).Size(36, 36).Radius(pal.RadiusLg).Shrink(0).Center().
					Background(iconBg).Children(func() {
					ui.Icon(c, icons.Download).FontSize(17).TextColor(iconInk)
				})
				ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(kit.TitleGap).Children(func() {
					ui.Text(c, title).FontSize(kit.RowFont).TextColor(titleInk).SingleLine().Ellipsis("…")
					ui.Text(c, desc).FontSize(kit.CaptionFont).TextColor(descInk).SingleLine().Ellipsis("…")
				})
			})
		})
		kit.IconButton(c.Key("dismiss"), icons.Close, i18n.T(c, "close"), 18, false).
			Absolute().Top(5).Right(5).TextColor(dismissInk).OnClick(func() {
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
		Key:          keyPrefix + profile.ID.String(),
		Title:        profile.Name,
		Detail:       strings.TrimSpace(profile.Notes),
		InlineDetail: true,
		Selected:     profile.ID == selectedID,
		Active:       isConnected,
		Nested:       nested,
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
			ui.Text(c, saveLabel).FontSize(kit.RowFont).SingleLine()
		}).OnClick(func() {
			s.submitFolderDialog(c, cb)
		})
	})
	if !s.dialogOpen {
		s.dialogError = ""
	}
}
