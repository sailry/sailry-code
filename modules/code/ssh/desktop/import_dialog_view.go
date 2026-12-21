package desktop

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func (p *sshPage) renderImportDialog(c *ui.Context, dlg *sshImportDialog) {
	pal := theme.Of(c)
	locked := p.locked() || dlg.importing
	title := i18n.T(c, "ssh_import_title")
	emptyState := !dlg.scanning && dlg.scanErr == "" && len(dlg.entries) == 0

	selected := make([]*ui.Signal[bool], len(dlg.entries))
	status := make([]*ui.Signal[string], len(dlg.entries))
	for i := range dlg.entries {
		selected[i] = draftValue(&dlg.entries[i].selected)
		status[i] = ui.NewSignal(dlg.entries[i].status)
	}
	dlg.notifyEntry = func(i int) {
		selected[i].Set(dlg.entries[i].selected)
		status[i].Set(dlg.entries[i].status)
	}
	ui.OnCleanup(func() { dlg.notifyEntry = nil })
	count := ui.NewMemo(func() int {
		n := 0
		for i, checked := range selected {
			if checked.Get() && status[i].Get() != "imported" {
				n++
			}
		}
		return n
	})
	p.renderDialogFrame(c, "ssh-import-dialog", title, 560, func() {
		ui.Column().Key("body").Style(style.Width(style.Fill), style.Shrink(1), style.MinHeight(0), style.Gap(12)).Children(func() {
			// Explicit Scan Location Bar so users always see where is being scanned.
			ui.Row().Key("scan-location").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Padding(7, 10), style.Radius(pal.Radius), style.Background(pal.Background), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
				ui.Text(i18n.T(c, "ssh_import_location")).Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground), style.SingleLine(true), style.Shrink(0))
				pathText := dlg.scanDir
				if pathText == "" {
					pathText = "~/.ssh"
				}
				ui.Text(pathText).Style(style.FontSize(kit.RowFont), style.TextColor(pal.Foreground), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0))
				if p.services.PickFolder != nil {
					kit.Secondary(c, i18n.T(c, "ssh_import_change_dir")).Key("pick-dir").Disabled(dlg.pickingDir || dlg.scanning || locked).OnClick(func() {
						p.pickImportDir(c, dlg)
					})
				}
			})

			if dlg.scanning {
				ui.Column().Key("scanning").Style(style.Width(style.Fill), style.Padding(28, 20), style.Radius(pal.Radius), style.Background(pal.Background), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center)).Children(func() {
					ui.Text(i18n.T(c, "ssh_import_scanning")).Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground))
				})
				return
			}
			if dlg.scanErr != "" {
				ui.Text(dlg.scanErr).Style(style.FontSize(kit.RowFont), style.TextColor(pal.Danger))
				return
			}
			if len(dlg.entries) == 0 {
				ui.Column().Key("empty").Style(style.Width(style.Fill), style.Padding(32, 20), style.Radius(pal.Radius), style.Background(pal.Background), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Gap(10)).Children(func() {
					ui.Box().Key("icon").Style(style.Size(40, 40), style.Radius(pal.Radius), style.Align(style.Center), style.Justify(style.Center), style.Background(pal.Foreground.Alpha(0.05)), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
						ui.Icon(icons.Terminal).Style(style.FontSize(18), style.TextColor(pal.MutedForeground))
					})
					ui.Text(i18n.T(c, "ssh_import_empty")).Style(style.FontSize(kit.RowFont), style.TextColor(pal.Foreground))
				})
				return
			}

			// Compact single-row toolbar: Select all + inline target folder dropdown.
			folders := p.sidebar.allFolders(p.profiles, dlg.folder)
			folderOpts := make([]kit.SelectOption, 0, len(folders)+1)
			folderOpts = append(folderOpts, kit.SelectOption{Value: ungroupedFolderOption, Label: i18n.T(c, "ssh_folder_none")})
			for _, f := range folders {
				folderOpts = append(folderOpts, kit.SelectOption{Value: f, Label: f})
			}
			chosenFolder := dlg.folder
			if chosenFolder == "" {
				chosenFolder = ungroupedFolderOption
			}

			ui.Row().Key("controls").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
				ui.Dynamic(func() {
					n := count.Get()
					selectable := 0
					for i := range dlg.entries {
						if dlg.entries[i].status != "imported" {
							selectable++
						}
					}
					all := ui.NewSignal(selectable > 0 && n == selectable)
					label := fmt.Sprintf("%s (%d/%d)", i18n.T(c, "ssh_import_select_all"), n, len(dlg.entries))
					ui.Checkbox(all, label).Key("select-all").Disabled(locked || selectable == 0).OnChange(func() {
						for i, checked := range selected {
							if dlg.entries[i].status != "imported" {
								checked.Set(all.Peek())
							}
						}
					})
				})
				ui.Box().Style(style.Grow(1))
				ui.Text(i18n.T(c, "ssh_import_folder")).Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground), style.SingleLine(true), style.Shrink(0))
				ui.Box().Key("folder-box").Style(style.Width(150), style.Shrink(0)).Children(func() {
					choice := ui.NewSignal(chosenFolder)
					kit.SelectField(c, "ssh-import-folder", choice, kit.SelectProps{
						Label:       i18n.T(c, "ssh_import_folder"),
						Placeholder: i18n.T(c, "ssh_folder_none"),
						Options:     folderOpts,
						Disabled:    locked,
					})
					ui.Watch(choice.Get, func(chosenFolder, prev string) {
						if prev == "" {
							return
						}

						if chosenFolder == ungroupedFolderOption {
							dlg.folder = ""
						} else {
							dlg.folder = chosenFolder
						}
					})
				})
			})

			keyOpts := make([]kit.SelectOption, 0, len(dlg.keys)+1)
			keyOpts = append(keyOpts, kit.SelectOption{Value: importKeyNoneOption, Label: i18n.T(c, "ssh_import_password_auth")})
			for _, k := range dlg.keys {
				keyOpts = append(keyOpts, kit.SelectOption{Value: k.Path, Label: k.Name})
			}

			// Unified flat bordered host list with 1px horizontal dividers.
			ui.Column().Key("list-frame").Style(style.Width(style.Fill), style.Shrink(1), style.MinHeight(0), style.Radius(pal.Radius), style.Background(pal.Background), style.BorderWidth(1), style.BorderColor(pal.Border), style.Overflow(style.Clip)).Children(func() {
				ui.ScrollView().Key("list").Style(style.Width(style.Fill), style.MaxHeight(320), style.Shrink(1), style.MinHeight(0)).Children(func() {
					ui.Column().Key("rows").Style(style.Width(style.Fill)).Children(func() {
						for i := range dlg.entries {
							idx := i
							entry := &dlg.entries[idx]
							if idx > 0 {
								ui.Box().Key(fmt.Sprintf("sep-%d", idx)).Style(style.Width(style.Fill), style.Height(1), style.Background(pal.Border))
							}
							item := ui.Column().Key(fmt.Sprintf("host-%d", idx)).Style(style.Width(style.Fill), style.Padding(10, 12))
							checked := selected[idx]
							expanded := draftValue(&entry.expanded)
							key := ui.NewSignal(entry.keyPath)
							item.Style(style.When(checked, style.Background(pal.Foreground.Alpha(0.02))))
							item.Children(func() {
								ui.Dynamic(func() {
									status[idx].Get()
									ui.Row().Key("header").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
										ui.Checkbox(checked, "").Key("sel").Label(entry.host.Alias).Disabled(locked || entry.status == "imported").Style(style.Shrink(0))
										target := fmt.Sprintf("%s@%s:%d", entry.host.Username, entry.host.Host, entry.host.Port)
										if entry.host.Username == "" {
											target = fmt.Sprintf("%s:%d", entry.host.Host, entry.host.Port)
										}
										ui.Column().Key("info").Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(kit.TitleGap)).Children(func() {
											ui.Text(entry.host.Alias).Style(style.FontSize(kit.RowFont), style.TextColor(pal.Foreground), style.SingleLine(true), style.Ellipsis("…"))
											ui.Text(target).Style(style.FontSize(kit.CaptionFont), style.TextColor(pal.MutedForeground), style.SingleLine(true), style.Ellipsis("…"))
										})

										ui.DynamicOn(expanded.Get, func(open bool) {
											chevron := icons.ChevronRight
											if open {
												chevron = icons.ChevronDown
											}
											kit.IconButton(c, chevron, entry.host.Alias, 22, false).Key("toggle").Style(style.Shrink(0), style.TextColor(pal.MutedForeground)).OnClick(func() {
												expanded.Set(!open)
											})
										})
									})

									ui.Row().Key("badges").Style(style.Width(style.Fill), style.Padding(4, 0, 0, 26), style.Wrap(true), style.Align(style.Center), style.Gap(6)).Children(func() {
										ui.Dynamic(func() {
											key.Get()
											if entry.keyName != "" {
												renderImportBadge(c, "key", entry.keyName, pal.MutedForeground, pal.Foreground.Alpha(0.06)).Style(style.MaxWidth(180))
											} else {
												renderImportBadge(c, "auth", i18n.T(c, "ssh_import_password_auth"), pal.MutedForeground, pal.Foreground.Alpha(0.06))
											}
											if entry.encrypted {
												renderImportBadge(c, "enc", i18n.T(c, "ssh_import_encrypted_key"), pal.Warning, pal.Warning.Alpha(0.12))
											}
										})
										if entry.host.UnsupportedProxy {
											renderImportBadge(c, "proxy", i18n.T(c, "ssh_import_proxy_warn"), pal.Warning, pal.Warning.Alpha(0.12))
										}
										if entry.status == "imported" {
											renderImportBadge(c, "done", i18n.T(c, "ssh_import_imported"), pal.Success, pal.Success.Alpha(0.12))
										} else if entry.exists {
											renderImportBadge(c, "exists", i18n.T(c, "ssh_import_exists"), pal.MutedForeground, pal.Foreground.Alpha(0.06))
										}
									})

									ui.Dynamic(func() {
										if !expanded.Get() {
											return
										}
										rowLocked := locked || entry.status == "imported"
										rowKeyOpts := slices.Clone(keyOpts)
										if entry.host.KeyPath != "" && !slices.ContainsFunc(rowKeyOpts, func(opt kit.SelectOption) bool { return opt.Value == entry.host.KeyPath }) {
											rowKeyOpts = append(rowKeyOpts, kit.SelectOption{Value: entry.host.KeyPath, Label: entry.host.KeyName})
										}
										chosenKey := entry.keyPath
										if chosenKey == "" {
											chosenKey = importKeyNoneOption
										}
										ui.Column().Key("details").Style(style.Width(style.Fill), style.Padding(8, 0, 0, 26), style.Gap(8)).Children(func() {
											choice := ui.NewSignal(chosenKey)
											kit.SelectField(c, "key-pick", choice, kit.SelectProps{
												Label:       i18n.T(c, "ssh_key_path"),
												Placeholder: i18n.T(c, "ssh_import_password_auth"),
												Options:     rowKeyOpts,
												Disabled:    rowLocked,
											})
											ui.Watch(choice.Get, func(chosenKey, prev string) {
												if prev == "" {
													return
												}

												if chosenKey == importKeyNoneOption {
													entry.keyPath = ""
													entry.keyName = ""
													entry.encrypted = false
													entry.passphrase = ""
												} else if kIdx := slices.IndexFunc(dlg.keys, func(k sshImportKey) bool { return k.Path == chosenKey }); kIdx >= 0 {
													entry.keyPath = dlg.keys[kIdx].Path
													entry.keyName = dlg.keys[kIdx].Name
													entry.encrypted = dlg.keys[kIdx].Encrypted
													entry.password = ""
												} else if chosenKey == entry.host.KeyPath {
													entry.keyPath = entry.host.KeyPath
													entry.keyName = entry.host.KeyName
													entry.encrypted = entry.host.KeyEncrypted
													entry.password = ""
												}
												key.Set(entry.keyPath)
											})
											ui.Dynamic(func() {
												key.Get()
												if entry.keyPath != "" && entry.encrypted {
													kit.SecretInput(c, draftValue(&entry.passphrase), draftValue(&entry.showPass), kit.SecretInputProps{
														Label:       i18n.T(c, "ssh_passphrase"),
														Placeholder: i18n.T(c, "ssh_form_passphrase_hint"),
														Disabled:    rowLocked,
													})
												} else if entry.keyPath == "" {
													kit.SecretInput(c, draftValue(&entry.password), draftValue(&entry.showPwd), kit.SecretInputProps{
														Label:       i18n.T(c, "ssh_password"),
														Placeholder: i18n.T(c, "ssh_form_password_hint"),
														Disabled:    rowLocked,
													})
												}
											})
											ui.TextInput(draftValue(&entry.notes)).Placeholder(i18n.T(c, "ssh_form_notes_hint")).Key("notes").Label(i18n.T(c, "ssh_notes")).Disabled(rowLocked).Style(style.Width(style.Fill))
										})
									})
									if entry.status == "failed" && entry.errMsg != "" {
										ui.Box().Key("err").Style(style.Width(style.Fill), style.Padding(6, 0, 0, 26)).Children(func() {
											ui.Text(entry.errMsg).Style(style.FontSize(kit.CaptionFont), style.TextColor(pal.Danger))
										})
									}
								})
							})
						}
					})
				})
			})
		})
	}, func() {
		kit.Secondary(c, i18n.T(c, "ssh_import_rescan")).Key("rescan").Disabled(dlg.scanning || dlg.pickingDir || locked).OnClick(func() {
			p.startSSHImportScan(dlg)
		})
		ui.Box().Style(style.Grow(1))
		kit.Secondary(c, i18n.T(c, "settings_cancel")).Key("cancel").Disabled(dlg.importing).OnClick(func() {
			p.closeDialog()
		})
		if emptyState {
			newLabel := i18n.T(c, "ssh_import_manual_new")
			kit.Primary(c, newLabel, locked).Key("manual-new").Children(func() {
				ui.Text(newLabel).Style(style.FontSize(kit.RowFont), style.SingleLine(true))
			}).OnClick(func() {
				p.openEditor(nil, "")
			})
			return
		}
		ui.Dynamic(func() {
			count := count.Get()
			confirmLabel := i18n.T(c, "ssh_import_confirm", "count", count)
			if dlg.importing {
				confirmLabel = i18n.T(c, "ssh_import_importing")
			}
			kit.Primary(c, confirmLabel, dlg.scanning || dlg.pickingDir || locked || count == 0).Key("import").Children(func() {
				ui.Text(confirmLabel).Style(style.FontSize(kit.RowFont), style.SingleLine(true))
			}).OnClick(func() {
				p.runSSHImport(c, dlg)
			})
		})
	})
}

func renderImportBadge(c *ui.Context, key, label string, fg, bg style.Color) ui.Element {
	return ui.Row().Key(key).Style(style.Padding(2, 6), style.Radius(func() float32 { return theme.Of(c).Radius / 2 }), style.Background(bg), style.Shrink(0)).Children(func() {
		ui.Text(label).Style(style.FontSize(kit.CaptionFont), style.TextColor(fg), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
	})
}
