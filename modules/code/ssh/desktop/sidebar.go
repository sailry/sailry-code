package desktop

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/desktop/connectionselection"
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
	MoveSelected      func(c *ui.Context, ids []protocol.SshID, folder string)
	Check             func(c *ui.Context, id protocol.SshID)
	Run               func(c *ui.Context, id protocol.SshID)
	Transfer          func(c *ui.Context, id protocol.SshID)
	Remove            func(c *ui.Context, id protocol.SshID)
	RemoveSelected    func(c *ui.Context, ids []protocol.SshID)
	RenameFolder      func(c *ui.Context, oldName, newName string)
	DeleteFolder      func(c *ui.Context, name string)
	Import            func(c *ui.Context)
	DismissImportHint func()
}

// A saved profile can have a separate shortcut row in Connected.
type sshSidebarRowKey struct {
	id        protocol.SshID
	connected bool
}

type sshSidebar struct {
	selection     connectionselection.Selection[sshSidebarRowKey]
	customFolders []string
	openConnected *ui.Signal[bool]
	openServers   *ui.Signal[bool]
	openUngrouped *ui.Signal[bool]
	openFolders   map[string]*ui.Signal[bool]

	searchOpen     *ui.Signal[bool]
	searchQuery    *ui.Signal[string]
	foldersChanged *ui.Signal[struct{}]

	dialogOpen  *ui.Signal[bool]
	dialogKind  string // "create" | "rename"
	dialogOld   string
	dialogDraft *ui.Signal[string]
	dialogError *ui.Signal[string]
}

func newSSHSidebar() *sshSidebar {
	return &sshSidebar{
		openConnected:  ui.NewSignal(true),
		openServers:    ui.NewSignal(true),
		openUngrouped:  ui.NewSignal(true),
		searchOpen:     ui.NewSignal(false),
		searchQuery:    ui.NewSignal(""),
		foldersChanged: ui.NewSignal(struct{}{}),
		dialogOpen:     ui.NewSignal(false),
		dialogDraft:    ui.NewSignal(""),
		dialogError:    ui.NewSignal(""),
		openFolders:    map[string]*ui.Signal[bool]{},
	}
}

func (s *sshSidebar) removeProfile(id protocol.SshID) {
	s.selection.Remove(sshSidebarRowKey{id: id})
	s.selection.Remove(sshSidebarRowKey{id: id, connected: true})
}

func (s *sshSidebar) folderOpen(name string) *ui.Signal[bool] {
	if b, ok := s.openFolders[name]; ok {
		return b
	}
	b := ui.NewSignal(true)
	s.openFolders[name] = b
	return b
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
	s.dialogOpen.Set(true)
	s.dialogKind = "create"
	s.dialogOld = ""
	s.dialogDraft.Set("")
	s.dialogError.Set("")
}

func (s *sshSidebar) openRenameFolder(name string) {
	s.dialogOpen.Set(true)
	s.dialogKind = "rename"
	s.dialogOld = name
	s.dialogDraft.Set(name)
	s.dialogError.Set("")
}

func (s *sshSidebar) deleteFolder(c *ui.Context, name string, cb sshSidebarCallbacks) {
	s.customFolders = slices.DeleteFunc(s.customFolders, func(f string) bool { return f == name })
	delete(s.openFolders, name)
	s.foldersChanged.Notify()
	if cb.DeleteFolder != nil {
		cb.DeleteFolder(c, name)
	}
}

func (s *sshSidebar) submitFolderDialog(c *ui.Context, cb sshSidebarCallbacks) {
	name := strings.TrimSpace(s.dialogDraft.Peek())
	if name == "" || len(name) > 128 || strings.ContainsFunc(name, unicode.IsControl) {
		s.dialogError.Set(i18n.T(c, "ssh_sidebar_folder_invalid"))
		return
	}
	if s.dialogKind == "rename" && name == s.dialogOld {
		s.dialogOpen.Set(false)
		s.dialogError.Set("")
		return
	}
	if s.dialogKind == "create" {
		if !slices.Contains(s.customFolders, name) {
			s.customFolders = append(s.customFolders, name)
		}
		s.openFolders[name] = ui.NewSignal(true)
		s.foldersChanged.Notify()
		s.dialogOpen.Set(false)
		s.dialogError.Set("")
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
	s.dialogOpen.Set(false)
	s.dialogError.Set("")
	s.foldersChanged.Notify()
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
	kit.SidebarPane{
		Key: "ssh-sidebar",
		Header: func() {
			ui.Dynamic(func() {
				kit.NewSessionButton(c, "ssh-connect-server", i18n.T(c, "ssh_sidebar_connect")).Disabled(locked).OnClick(func() {
					if cb.NewConnection != nil {
						cb.NewConnection(c, "")
					}
				})
			})
		},
	}.Draw(c, func() {
		if !importHintDismissed {
			ui.Dynamic(func() { s.renderImportHintCard(c, locked, cb) })
		}

		type matches struct {
			connected, ungrouped     []protocol.SshProfile
			folders, visibleFolders  []string
			byID                     map[protocol.SshID]protocol.SshProfile
			byFolder                 map[string][]protocol.SshProfile
			open                     map[string]*ui.Signal[bool]
			order                    func() []sshSidebarRowKey
			showUngrouped, searching bool
			total                    int
		}
		results := ui.NewMemo(func() *matches {
			s.foldersChanged.Get()
			query := strings.TrimSpace(s.searchQuery.Get())
			searching := query != ""
			folders := s.allFolders(profiles, "")
			byFolder := map[string][]protocol.SshProfile{}
			byID := make(map[protocol.SshID]protocol.SshProfile, len(profiles))
			var ungrouped []protocol.SshProfile
			var connectedProfiles []protocol.SshProfile
			matchedTotal := 0
			for _, p := range profiles {
				if !matchesSSHSearch(p, query) {
					continue
				}
				matchedTotal++
				byID[p.ID] = p
				if connected[p.ID] {
					connectedProfiles = append(connectedProfiles, p)
				}
				if f := strings.TrimSpace(p.Folder); f != "" {
					byFolder[f] = append(byFolder[f], p)
				} else {
					ungrouped = append(ungrouped, p)
				}
			}
			visibleFolders := folders
			if searching {
				visibleFolders = slices.DeleteFunc(slices.Clone(folders), func(folder string) bool { return len(byFolder[folder]) == 0 })
			}
			showUngrouped := len(visibleFolders) > 0 && len(ungrouped) > 0
			// A search temporarily expands folders. Selection must follow the
			// same expansion state as the rows, including subsequent collapses.
			open := make(map[string]*ui.Signal[bool], len(visibleFolders))
			for _, folder := range visibleFolders {
				if searching {
					open[folder] = ui.NewSignal(true)
				} else {
					open[folder] = s.folderOpen(folder)
				}
			}
			order := func() []sshSidebarRowKey {
				var order []sshSidebarRowKey
				appendRows := func(items []protocol.SshProfile, inConnectedGroup bool) {
					for _, item := range items {
						order = append(order, sshSidebarRowKey{id: item.ID, connected: inConnectedGroup})
					}
				}
				if s.openConnected.Peek() {
					appendRows(connectedProfiles, true)
				}
				if s.openServers.Peek() {
					for _, folder := range visibleFolders {
						if open[folder].Peek() {
							appendRows(byFolder[folder], false)
						}
					}
					if !showUngrouped {
						appendRows(ungrouped, false)
					}
				}
				if showUngrouped && s.openUngrouped.Peek() {
					appendRows(ungrouped, false)
				}

				return order
			}

			return &matches{connectedProfiles, ungrouped, folders, visibleFolders, byID, byFolder, open, order, showUngrouped, searching, matchedTotal}
		})
		ui.Dynamic(func() {
			m := results.Get()
			connectedProfiles, searching, order, byID, folders := m.connected, m.searching, m.order, m.byID, m.folders
			if len(connectedProfiles) > 0 || len(profiles) > 0 && !searching {
				kit.SidebarGroup{
					Key:   "ssh-connected",
					Title: i18n.T(c, "ssh_sidebar_connected"),
					Open:  s.openConnected,
				}.Draw(c, func() {
					kit.SidebarTree(c, func() {
						if len(connectedProfiles) == 0 {
							ui.Dynamic(func() { kit.SidebarEmptyRow(c, i18n.T(c, "ssh_sidebar_connected_empty")) })
						} else {
							for _, item := range connectedProfiles {
								s.renderRow(c, item, true, true, activeID, order, byID, folders, locked, cb)
							}
						}
					})
				})
			}

		})
		ui.Dynamic(func() {
			searchLabel := i18n.T(c, "ssh_sidebar_search")
			moreLabel := i18n.T(c, "ssh_sidebar_more")
			kit.SidebarGroup{
				Key:   "ssh-servers",
				Title: i18n.T(c, "ssh_sidebar_servers"),
				Open:  s.openServers,
				Actions: func(muted style.Color) {
					searchColor := func() style.Color {
						if s.searchOpen.Get() || s.searchQuery.Get() != "" {
							return theme.Of(c).Foreground
						}
						return muted
					}
					kit.IconButton(c, icons.Search, searchLabel, 20, false).Key("search").Style(style.TextColor(searchColor)).OnClick(func() {
						s.searchOpen.Set(!s.searchOpen.Peek())
						if !s.searchOpen.Peek() {
							s.searchQuery.Set("")
						}
					})
					kit.MenuButton(c, "ssh-servers-more", func(b ui.Element) {
						kit.IconLook(c, b.Disabled(locked), icons.EllipsisVertical, moreLabel, "", 20, false)
						b.Style(style.TextColor(muted))
					}, func(m *kit.Menu) {
						if m.Item(i18n.T(c, "ssh_sidebar_new_folder")).Disabled(locked).Chosen() {
							s.openCreateFolder()
						}
						if m.Item(i18n.T(c, "ssh_import_action")).Disabled(locked).Chosen() && cb.Import != nil {
							cb.Import(c)
						}
					}, kit.MenuOptions{At: style.AnchorBottomEnd, Self: style.AnchorTopEnd})
				},
			}.Draw(c, func() {
				kit.SidebarTree(c, func() {
					ui.Dynamic(func() {
						if s.searchOpen.Get() {
							kit.SidebarSearch(c, s.searchQuery, s.searchOpen, searchLabel, i18n.T(c, "ssh_sidebar_search_placeholder"), i18n.T(c, "close"))
						}
					})
					ui.Dynamic(func() {
						m := results.Get()
						searching, matchedTotal, folders, visibleFolders, byFolder, ungrouped, showUngrouped, order, byID := m.searching, m.total, m.folders, m.visibleFolders, m.byFolder, m.ungrouped, m.showUngrouped, m.order, m.byID
						if searching && matchedTotal == 0 {
							kit.SidebarEmptyRow(c, i18n.T(c, "ssh_sidebar_search_empty"))
							return
						}
						if len(profiles) == 0 && len(folders) == 0 {
							kit.SidebarEmptyRow(c, i18n.T(c, "ssh_sidebar_empty"))
							return
						}
						for _, folderName := range visibleFolders {
							items := byFolder[folderName]
							open := m.open[folderName]
							kit.SidebarFolderRow{
								Key:   "folder/" + folderName,
								Title: folderName,
								Open:  open,
								Badge: func() string {
									if len(items) == 0 {
										return ""
									}
									count := fmt.Sprint(len(items))
									kit.Tag(c, count)
									return count
								},
								Trailing: func(hovered bool) {
									if !hovered || locked {
										return
									}
									ui.Dynamic(func() {
										kit.IconButton(c, icons.Plus, i18n.T(c, "ssh_sidebar_new_in_folder"), 20, false).Key("add-in-folder").Style(style.TextColor(theme.Of(c).MutedForeground)).OnClick(func() {
											if cb.NewConnection != nil {
												cb.NewConnection(c, folderName)
											}
										})
									})
								},
								Menu: func(m *ui.Menu) {
									m.Item(i18n.T(c, "ssh_sidebar_new_in_folder")).Disabled(locked).OnClick(func() {
										if cb.NewConnection != nil {
											cb.NewConnection(c, folderName)
										}
									})
									m.Item(i18n.T(c, "ssh_sidebar_rename_folder")).Disabled(locked).OnClick(func() {
										s.openRenameFolder(folderName)
									})
									m.Separator()
									m.Item(i18n.T(c, "ssh_sidebar_delete_folder")).Danger().Disabled(locked).OnClick(func() {
										s.deleteFolder(c, folderName, cb)
									})
								},
							}.Draw(c, func() {
								for _, item := range items {
									s.renderRow(c, item, connected[item.ID], false, activeID, order, byID, folders, locked, cb)
								}
							})
						}
						if !showUngrouped {
							for _, item := range ungrouped {
								s.renderRow(c, item, connected[item.ID], false, activeID, order, byID, folders, locked, cb)
							}
						}
					})
				})
			})
		})
		ui.Dynamic(func() {
			m := results.Get()
			showUngrouped, ungrouped, order, byID, folders := m.showUngrouped, m.ungrouped, m.order, m.byID, m.folders
			if showUngrouped {
				kit.SidebarGroup{
					Key:   "ssh-ungrouped",
					Title: i18n.T(c, "ssh_sidebar_ungrouped"),
					Open:  s.openUngrouped,
				}.Draw(c, func() {
					kit.SidebarTree(c, func() {
						for _, item := range ungrouped {
							s.renderRow(c, item, connected[item.ID], false, activeID, order, byID, folders, locked, cb)
						}
					})
				})
			}
		})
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
	ui.Box().Key("ssh-import-card").Style(style.Width(style.Fill), style.Margin(0, 0, 8, 0)).Children(func() {
		card := ui.ButtonBase().Key("open").Label(title).Style(style.Width(style.Fill), style.Radius(pal.RadiusLg), style.Overflow(style.Clip), style.Cursor(style.CursorPointer)).Disabled(locked)

		card.Draw(func(pt *ui.Painter, r ui.Rect) {
			pt.Clip(r, pal.RadiusLg, func() {
				pt.Image(bannerSVG, r, ui.FillBox)
				if pt.Hovered() && !locked {
					pt.Fill(r, hoverSheen, 0)
				}
			})
		}).OnClick(func() {
			if cb.Import != nil {
				cb.Import(c)
			}
		}).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Padding(10, 26, 10, 12), style.Align(style.Center), style.Gap(10)).Children(func() {
				ui.Box().Key("icon").Style(style.Size(36, 36), style.Radius(pal.RadiusLg), style.Shrink(0), style.Align(style.Center), style.Justify(style.Center), style.Background(iconBg)).Children(func() {
					ui.Icon(icons.Download).Style(style.FontSize(17), style.TextColor(iconInk))
				})
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(kit.TitleGap)).Children(func() {
					ui.Text(title).Style(style.FontSize(kit.RowFont), style.TextColor(titleInk), style.SingleLine(true), style.Ellipsis("…"))
					ui.Text(desc).Style(style.FontSize(kit.CaptionFont), style.TextColor(descInk), style.SingleLine(true), style.Ellipsis("…"))
				})
			})
		})
		kit.IconButton(c, icons.Close, i18n.T(c, "close"), 18, false).Key("dismiss").Style(style.Position(style.Absolute), style.Top(5), style.Right(5), style.TextColor(dismissInk)).OnClick(func() {
			if cb.DismissImportHint != nil {
				cb.DismissImportHint()
			}
		})
	})
}

func (s *sshSidebar) renderRow(c *ui.Context, profile protocol.SshProfile, isConnected, inConnectedGroup bool, activeID protocol.SshID, order func() []sshSidebarRowKey, byID map[protocol.SshID]protocol.SshProfile, folders []string, locked bool, cb sshSidebarCallbacks) {
	key := sshSidebarRowKey{id: profile.ID, connected: inConnectedGroup}
	selected := func() bool { return s.selection.Has(key) }
	keyPrefix := "ssh/"
	if inConnectedGroup {
		keyPrefix = "connected/"
	}
	row := kit.SidebarListRow{
		Key:    keyPrefix + profile.ID.String(),
		Title:  profile.Name,
		Detail: strings.TrimSpace(profile.Notes),

		Active: isConnected,
		Trailing: func(hovered bool) {
			if hovered && !locked {
				p := theme.Of(c)
				ui.Row().Style(style.Gap(2), style.Align(style.Center), style.Shrink(0)).Children(func() {
					if inConnectedGroup && cb.Disconnect != nil {
						kit.IconButton(c, icons.Close, i18n.T(c, "ssh_sidebar_disconnect"), 20, false).Key("disconnect").Style(style.TextColor(p.MutedForeground)).OnClick(func() {
							cb.Disconnect(c, profile.ID)
						})
					}
					kit.IconButton(c, icons.Settings2, i18n.T(c, "ssh_sidebar_edit"), 20, false).Key("edit").Style(style.TextColor(p.MutedForeground)).OnClick(func() {
						if cb.Edit != nil {
							cb.Edit(c, profile.ID)
						}
					})
				})
			}
		},
		Menu: func(m *ui.Menu) {
			ctxKeys := s.selection.MenuTargets(key, order())
			var uniqueIDs, localIDs []protocol.SshID
			seenIDs := make(map[protocol.SshID]bool, len(ctxKeys))
			anyHasFolder := false
			for _, k := range ctxKeys {
				if seenIDs[k.id] {
					continue
				}
				seenIDs[k.id] = true
				uniqueIDs = append(uniqueIDs, k.id)
				if prof, ok := byID[k.id]; ok && prof.Source == nil {
					localIDs = append(localIDs, k.id)
					if strings.TrimSpace(prof.Folder) != "" {
						anyHasFolder = true
					}
				}
			}
			if len(uniqueIDs) > 1 {
				if (len(folders) > 0 || anyHasFolder) && cb.MoveSelected != nil {
					m.Submenu(i18n.T(c, "ssh_sidebar_move_to_folder"), func(sub *ui.Menu) {
						sub.Item(i18n.T(c, "ssh_sidebar_ungrouped")).Disabled(locked || len(localIDs) == 0).OnClick(func() {
							cb.MoveSelected(c, localIDs, "")
						})
						for _, f := range folders {
							target := f
							sub.Item(target).Disabled(locked || len(localIDs) == 0).OnClick(func() {
								cb.MoveSelected(c, localIDs, target)
							})
						}
					})
					m.Separator()
				}
				m.Item(i18n.T(c, "ssh_sidebar_delete")).Danger().Disabled(locked || len(localIDs) == 0 || cb.RemoveSelected == nil).OnClick(func() {
					cb.RemoveSelected(c, localIDs)
				})
				return
			}
			m.Item(i18n.T(c, "ssh_sidebar_open")).Disabled(locked).OnClick(func() {
				if cb.Open != nil {
					cb.Open(c, profile.ID)
				}
			})
			if isConnected && cb.Disconnect != nil {
				m.Item(i18n.T(c, "ssh_sidebar_disconnect")).Disabled(locked).OnClick(func() {
					cb.Disconnect(c, profile.ID)
				})
			}
			m.Item(i18n.T(c, "ssh_sidebar_edit")).Disabled(locked).OnClick(func() {
				if cb.Edit != nil {
					cb.Edit(c, profile.ID)
				}
			})
			if len(folders) > 0 || profile.Folder != "" {
				m.Submenu(i18n.T(c, "ssh_sidebar_move_to_folder"), func(sub *ui.Menu) {
					sub.Item(i18n.T(c, "ssh_sidebar_ungrouped")).Checked(profile.Folder == "").Disabled(locked).OnClick(func() {
						if profile.Folder != "" && cb.Move != nil {
							cb.Move(c, profile.ID, "")
						}
					})
					for _, f := range folders {
						target := f
						sub.Item(target).Checked(profile.Folder == target).Disabled(locked).OnClick(func() {
							if profile.Folder != target && cb.Move != nil {
								cb.Move(c, profile.ID, target)
							}
						})
					}
				})
			}
			m.Separator()
			m.Item(i18n.T(c, "ssh_sidebar_check")).Disabled(locked).OnClick(func() {
				if cb.Check != nil {
					cb.Check(c, profile.ID)
				}
			})
			m.Item(i18n.T(c, "ssh_sidebar_run")).Disabled(locked).OnClick(func() {
				if cb.Run != nil {
					cb.Run(c, profile.ID)
				}
			})
			m.Item(i18n.T(c, "ssh_sidebar_transfer")).Disabled(locked).OnClick(func() {
				if cb.Transfer != nil {
					cb.Transfer(c, profile.ID)
				}
			})
			m.Separator()
			m.Item(i18n.T(c, "ssh_sidebar_delete")).Danger().Disabled(locked).OnClick(func() {
				if cb.Remove != nil {
					cb.Remove(c, profile.ID)
				}
			})
		},
	}.DrawConnection(c)
	if profile.ID == activeID {
		row.Current(ui.CurrentItem)
	}
	row.OnMenuPress(func(ui.Point) { s.selection.Context(key, order()) })
	row.AccessSelected(selected).Style(style.Dynamic(func() style.Attr {
		if !selected() {
			return style.Of()
		}
		p := theme.Of(c)
		return style.Of(style.Background(p.SidebarItem(true, false)), style.TextColor(p.SidebarAccentForeground), style.Hover(style.Background(p.SidebarItem(true, true))))
	}))
	row.OnClick(func() {
		if s.selection.Click(key, order(), c.Modifiers()) && inConnectedGroup && cb.FocusConnected != nil {
			cb.FocusConnected(c, profile.ID)
		}
	})
	row.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks == 2 && c.Modifiers() == 0 && s.selection.Click(key, order(), 0) && cb.Open != nil {
			cb.Open(c, profile.ID)
		}
	})
}

func (s *sshSidebar) renderDialogs(c *ui.Context, cb sshSidebarCallbacks) {
	ui.Dynamic(func() {
		if !s.dialogOpen.Get() {
			return
		}
		title := i18n.T(c, "ssh_sidebar_new_folder")
		if s.dialogKind == "rename" {
			title = i18n.T(c, "ssh_sidebar_rename_folder")
		}
		name := i18n.T(c, "ssh_sidebar_folder_name")
		placeholder := i18n.T(c, "ssh_sidebar_folder_placeholder")
		cancel := i18n.T(c, "ssh_sidebar_cancel")
		saveLabel := i18n.T(c, "ssh_sidebar_save")
		kit.FormDialog(c, s.dialogOpen, title, func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				ui.Text(name).Style(style.FontSize(kit.RowFont), style.TextColor(func() style.Color { return theme.Of(c).Foreground }))
				ui.TextInput(s.dialogDraft).Placeholder(placeholder).OnSubmit(func() { s.submitFolderDialog(c, cb) }).Key("ssh-folder-name").Label(name).Style(style.Width(style.Fill))
				ui.Show(func() bool { return s.dialogError.Get() != "" }, func() {
					ui.Text(s.dialogError).Style(style.FontSize(kit.RowFont), style.TextColor(func() style.Color { return theme.Of(c).Danger }))
				})
			})
		}, func() {
			kit.Secondary(c, cancel).Key("cancel").OnClick(func() { s.dialogOpen.Set(false) })
			kit.Primary(c, saveLabel, false).Key("save").Disabled(func() bool { return strings.TrimSpace(s.dialogDraft.Get()) == "" }).Children(func() { ui.Text(saveLabel).Style(style.FontSize(kit.RowFont), style.SingleLine(true)) }).OnClick(func() { s.submitFolderDialog(c, cb) })
		})
	})
}
