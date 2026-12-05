package desktop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const importKeyNoneOption = "__password__"

type sshImportEntry struct {
	host       sshImportHost
	selected   bool
	expanded   bool
	exists     bool
	notes      string
	keyPath    string
	keyName    string
	encrypted  bool
	passphrase string
	showPass   bool
	password   string
	showPwd    bool
	status     string // "" | "imported" | "failed"
	errMsg     string
}

type sshImportDialog struct {
	scanDir       string
	pickingDir    bool
	scanning      bool
	scanErr       string
	keys          []sshImportKey
	entries       []sshImportEntry
	folder        string
	importing     bool
	importedCount int
	failedCount   int
}

func (d *sshImportDialog) clearSecrets() {
	if d == nil {
		return
	}
	for i := range d.entries {
		d.entries[i].passphrase = ""
		d.entries[i].password = ""
	}
}

func (d *sshImportDialog) selectedCount() int {
	n := 0
	for i := range d.entries {
		if d.entries[i].selected && d.entries[i].status != "imported" {
			n++
		}
	}
	return n
}

func (p *sshPage) openImportDialog() {
	if p.locked() {
		return
	}
	p.closeDialog()
	dir := ""
	if d, _, _, err := defaultSSHDir(); err == nil {
		dir = d
	}
	dlg := &sshImportDialog{scanDir: dir, scanning: true}
	p.importDlg = dlg
	p.startSSHImportScan(dlg)
}

func (p *sshPage) pickImportDir(c *ui.Context, dlg *sshImportDialog) {
	if p.importDlg != dlg || p.services.PickFolder == nil || dlg.pickingDir || dlg.importing || dlg.scanning || p.locked() {
		return
	}
	dlg.pickingDir = true
	p.goAsync(func() {
		dir, err := p.services.PickFolder(p.ctx)
		p.post(func(c *ui.Context) {
			dlg.pickingDir = false
			if p.importDlg != dlg {
				return
			}
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					dlg.scanErr = err.Error()
				}
				return
			}
			if trimmed := strings.TrimSpace(dir); trimmed != "" {
				dlg.scanDir = trimmed
				p.startSSHImportScan(dlg)
			}
		})
	})
}

func (p *sshPage) startSSHImportScan(dlg *sshImportDialog) {
	if dlg == nil {
		return
	}
	dlg.scanning = true
	dlg.scanErr = ""
	dlg.entries = nil
	dlg.keys = nil
	dlg.importedCount = 0
	dlg.failedCount = 0
	targetDir := strings.TrimSpace(dlg.scanDir)
	scanner := p.scanSSH
	if scanner == nil {
		if targetDir != "" {
			scanner = func() (sshScanResult, error) {
				return scanCustomSSHDir(targetDir)
			}
		} else {
			scanner = scanDefaultLocalSSH
		}
	}
	p.goAsync(func() {
		res, err := scanner()
		p.post(func(c *ui.Context) {
			if p.importDlg != dlg {
				return
			}
			dlg.scanning = false
			if err != nil {
				dlg.scanErr = err.Error()
				return
			}
			if res.Dir != "" {
				dlg.scanDir = res.Dir
			}
			dlg.keys = res.Keys
			entries := make([]sshImportEntry, 0, len(res.Hosts))
			for _, host := range res.Hosts {
				exists := p.importHostExists(host)
				entries = append(entries, sshImportEntry{
					host:      host,
					selected:  !exists,
					exists:    exists,
					notes:     host.Notes,
					keyPath:   host.KeyPath,
					keyName:   host.KeyName,
					encrypted: host.KeyEncrypted,
				})
			}
			dlg.entries = entries
		})
	})
}

func (p *sshPage) importHostExists(host sshImportHost) bool {
	for _, existing := range p.profiles {
		if strings.EqualFold(existing.Name, host.Alias) {
			return true
		}
		if strings.EqualFold(existing.Host, host.Host) &&
			existing.Port == host.Port &&
			existing.Username == host.Username {
			return true
		}
	}
	return false
}

func (p *sshPage) runSSHImport(c *ui.Context, dlg *sshImportDialog) {
	if p.importDlg != dlg || dlg.importing || dlg.scanning || p.locked() || p.services.Execute == nil || p.services.Prepare == nil {
		return
	}
	type importJob struct {
		index      int
		host       sshImportHost
		notes      string
		folder     string
		keyPath    string
		passphrase string
		password   string
	}
	folder := strings.TrimSpace(dlg.folder)
	var jobs []importJob
	for i := range dlg.entries {
		e := &dlg.entries[i]
		if !e.selected || e.status == "imported" {
			continue
		}
		e.status = ""
		e.errMsg = ""
		jobs = append(jobs, importJob{
			index:      i,
			host:       e.host,
			notes:      strings.TrimSpace(e.notes),
			folder:     folder,
			keyPath:    e.keyPath,
			passphrase: e.passphrase,
			password:   e.password,
		})
	}
	if len(jobs) == 0 {
		return
	}

	dlg.importing = true
	dlg.importedCount = 0
	dlg.failedCount = 0
	keyReadFailedMsg := i18n.T(c, "ssh_key_read_failed")
	importFailedMsg := i18n.T(c, "ssh_import_failed")

	p.goAsync(func() {
		imported, failed := 0, 0
		for _, job := range jobs {
			if p.ctx.Err() != nil {
				break
			}
			profile := protocol.SshProfile{
				ID:       protocol.NewSshID(),
				Name:     job.host.Alias,
				Notes:    job.notes,
				Folder:   job.folder,
				Host:     job.host.Host,
				Port:     job.host.Port,
				Username: job.host.Username,
			}
			var cred *protocol.SshCredential
			var errMsg string
			if job.keyPath != "" {
				keyBytes, err := readSSHPrivateKeyForImport(job.keyPath)
				if err != nil {
					errMsg = keyReadFailedMsg
				} else {
					var pass *protocol.Secret
					if job.passphrase != "" {
						s := protocol.NewSecret(job.passphrase)
						pass = &s
					}
					profile.Authentication = sshAuthPrivateKey
					cred = &protocol.SshCredential{
						Kind: "private_key",
						Data: protocol.SshCredentialPrivateKeyPayload{
							Key:        protocol.NewSecret(string(keyBytes)),
							Passphrase: pass,
						},
					}
					clear(keyBytes)
				}
			} else {
				profile.Authentication = sshAuthPassword
				cred = &protocol.SshCredential{
					Kind: "password",
					Data: protocol.SshCredentialPasswordPayload{
						Password: protocol.NewSecret(job.password),
					},
				}
			}
			job.passphrase = ""
			job.password = ""

			if errMsg == "" {
				cmd := protocol.Command{
					Kind: "save_ssh",
					Data: protocol.CommandSaveSshPayload{
						Profile:          profile,
						ExpectedRevision: 0,
						Credential:       cred,
					},
				}
				if _, err := p.services.Execute(p.ctx, p.services.Prepare(cmd)); err != nil {
					errMsg = err.Error()
					if errMsg == "" {
						errMsg = importFailedMsg
					}
				}
			}

			idx := job.index
			itemErr := errMsg
			if itemErr == "" {
				imported++
			} else {
				failed++
			}
			p.post(func(c *ui.Context) {
				if p.importDlg != dlg || idx < 0 || idx >= len(dlg.entries) {
					return
				}
				if itemErr == "" {
					dlg.entries[idx].status = "imported"
					dlg.entries[idx].selected = false
					dlg.entries[idx].exists = true
					dlg.entries[idx].passphrase = ""
					dlg.entries[idx].password = ""
					dlg.importedCount++
				} else {
					dlg.entries[idx].status = "failed"
					dlg.entries[idx].errMsg = itemErr
					dlg.failedCount++
				}
			})
		}

		finalImported, finalFailed := imported, failed
		p.post(func(c *ui.Context) {
			if p.importDlg != dlg {
				return
			}
			dlg.importing = false
			if finalImported > 0 {
				p.refresh(c)
				p.toast(c, "ssh-import", "info", i18n.T(c, "ssh_import_done", "count", finalImported))
			}
			if finalFailed == 0 && finalImported > 0 {
				p.closeDialog()
			}
		})
	})
}

func (p *sshPage) renderImportDialog(c *ui.Context, dlg *sshImportDialog) {
	pal := theme.Of(c)
	locked := p.locked() || dlg.importing
	title := i18n.T(c, "ssh_import_title")
	emptyState := !dlg.scanning && dlg.scanErr == "" && len(dlg.entries) == 0

	p.renderDialogFrame(c, "ssh-import-dialog", title, 560, func() {
		ui.Column(c.Key("body")).FillWidth().Shrink(1).MinHeight(0).Gap(12).Children(func() {
			// Explicit Scan Location Bar so users always see where is being scanned.
			ui.Row(c.Key("scan-location")).FillWidth().AlignItems(ui.Center).Gap(8).
				Padding(7, 10).Radius(pal.Radius).Background(pal.Background).Border(1, pal.Border).Children(func() {
				ui.Text(c, i18n.T(c, "ssh_import_location")).FontSize(kit.RowFont).TextColor(pal.MutedForeground).SingleLine().Shrink(0)
				pathText := dlg.scanDir
				if pathText == "" {
					pathText = "~/.ssh"
				}
				ui.Text(c, pathText).FontSize(kit.RowFont).TextColor(pal.Foreground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
				if p.services.PickFolder != nil {
					kit.Secondary(c.Key("pick-dir"), i18n.T(c, "ssh_import_change_dir")).
						Disabled(dlg.pickingDir || dlg.scanning || locked).OnClick(func() {
						p.pickImportDir(c, dlg)
					})
				}
			})

			if dlg.scanning {
				ui.Column(c.Key("scanning")).FillWidth().Padding(28, 20).Radius(pal.Radius).
					Background(pal.Background).Border(1, pal.Border).AlignItems(ui.Center).Children(func() {
					ui.Text(c, i18n.T(c, "ssh_import_scanning")).FontSize(kit.RowFont).TextColor(pal.MutedForeground)
				})
				return
			}
			if dlg.scanErr != "" {
				ui.Text(c, dlg.scanErr).FontSize(kit.RowFont).TextColor(pal.Danger)
				return
			}
			if len(dlg.entries) == 0 {
				ui.Column(c.Key("empty")).FillWidth().Padding(32, 20).Radius(pal.Radius).
					Background(pal.Background).Border(1, pal.Border).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Box(c.Key("icon")).Size(40, 40).Radius(pal.Radius).Center().
						Background(pal.Foreground.Alpha(0.05)).Border(1, pal.Border).Children(func() {
						ui.Icon(c, icons.Terminal).FontSize(18).TextColor(pal.MutedForeground)
					})
					ui.Text(c, i18n.T(c, "ssh_import_empty")).FontSize(kit.RowFont).TextColor(pal.Foreground)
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

			ui.Row(c.Key("controls")).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				selectable, selected := 0, 0
				for i := range dlg.entries {
					if dlg.entries[i].status == "imported" {
						continue
					}
					selectable++
					if dlg.entries[i].selected {
						selected++
					}
				}
				allSelected := selectable > 0 && selected == selectable
				selectLabel := fmt.Sprintf("%s (%d/%d)", i18n.T(c, "ssh_import_select_all"), selected, len(dlg.entries))
				ui.Checkbox(c.Key("select-all"), &allSelected, selectLabel).Disabled(locked || selectable == 0).OnChange(func() {
					if locked {
						return
					}
					for i := range dlg.entries {
						if dlg.entries[i].status != "imported" {
							dlg.entries[i].selected = allSelected
						}
					}
				})
				ui.Spacer(c)
				ui.Text(c, i18n.T(c, "ssh_import_folder")).FontSize(kit.RowFont).TextColor(pal.MutedForeground).SingleLine().Shrink(0)
				ui.Box(c.Key("folder-box")).Width(150).Shrink(0).Children(func() {
					if _, changed := kit.SelectField(c, "ssh-import-folder", &chosenFolder, kit.SelectProps{
						Label:       i18n.T(c, "ssh_import_folder"),
						Placeholder: i18n.T(c, "ssh_folder_none"),
						Options:     folderOpts,
						Disabled:    locked,
					}); changed {
						if chosenFolder == ungroupedFolderOption {
							dlg.folder = ""
						} else {
							dlg.folder = chosenFolder
						}
					}
				})
			})

			keyOpts := make([]kit.SelectOption, 0, len(dlg.keys)+1)
			keyOpts = append(keyOpts, kit.SelectOption{Value: importKeyNoneOption, Label: i18n.T(c, "ssh_import_password_auth")})
			for _, k := range dlg.keys {
				keyOpts = append(keyOpts, kit.SelectOption{Value: k.Path, Label: k.Name})
			}

			// Unified flat bordered host list with 1px horizontal dividers.
			ui.Column(c.Key("list-frame")).FillWidth().Shrink(1).MinHeight(0).
				Radius(pal.Radius).Background(pal.Background).Border(1, pal.Border).Clip().Children(func() {
				ui.Scroll(c.Key("list")).FillWidth().MaxHeight(320).Shrink(1).MinHeight(0).Children(func() {
					ui.Column(c.Key("rows")).FillWidth().Children(func() {
						for i := range dlg.entries {
							idx := i
							entry := &dlg.entries[idx]
							if idx > 0 {
								ui.Box(c.Key(fmt.Sprintf("sep-%d", idx))).FillWidth().Height(1).Background(pal.Border)
							}
							item := ui.Column(c.Key(fmt.Sprintf("host-%d", idx))).FillWidth().Padding(10, 12)
							if entry.selected {
								item.Background(pal.Foreground.Alpha(0.02))
							}
							item.Children(func() {
								ui.Row(c.Key("header")).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
									checked := entry.selected
									ui.Checkbox(c.Key("sel"), &checked, "").Label(entry.host.Alias).
										Disabled(locked || entry.status == "imported").Shrink(0).OnChange(func() {
										if !locked {
											entry.selected = checked
										}
									})

									target := fmt.Sprintf("%s@%s:%d", entry.host.Username, entry.host.Host, entry.host.Port)
									if entry.host.Username == "" {
										target = fmt.Sprintf("%s:%d", entry.host.Host, entry.host.Port)
									}
									ui.Column(c.Key("info")).Grow(1).Shrink(1).MinWidth(0).Gap(kit.TitleGap).Children(func() {
										ui.Text(c, entry.host.Alias).FontSize(kit.RowFont).TextColor(pal.Foreground).
											SingleLine().Ellipsis("…")
										ui.Text(c, target).FontSize(kit.CaptionFont).TextColor(pal.MutedForeground).
											SingleLine().Ellipsis("…")
									})

									chevron := icons.ChevronRight
									if entry.expanded {
										chevron = icons.ChevronDown
									}
									kit.IconButton(c.Key("toggle"), chevron, entry.host.Alias, 22, false).
										Shrink(0).TextColor(pal.MutedForeground).OnClick(func() {
										entry.expanded = !entry.expanded
									})
								})

								ui.Row(c.Key("badges")).FillWidth().Padding(4, 0, 0, 26).Wrap().AlignItems(ui.Center).Gap(6).Children(func() {
									if entry.keyName != "" {
										renderImportBadge(c, "key", entry.keyName, pal.MutedForeground, pal.Foreground.Alpha(0.06)).MaxWidth(180)
									} else {
										renderImportBadge(c, "auth", i18n.T(c, "ssh_import_password_auth"), pal.MutedForeground, pal.Foreground.Alpha(0.06))
									}
									if entry.encrypted {
										renderImportBadge(c, "enc", i18n.T(c, "ssh_import_encrypted_key"), pal.Warning, pal.Warning.Alpha(0.12))
									}
									if entry.host.UnsupportedProxy {
										renderImportBadge(c, "proxy", i18n.T(c, "ssh_import_proxy_warn"), pal.Warning, pal.Warning.Alpha(0.12))
									}
									if entry.status == "imported" {
										renderImportBadge(c, "done", i18n.T(c, "ssh_import_imported"), pal.Success, pal.Success.Alpha(0.12))
									} else if entry.exists {
										renderImportBadge(c, "exists", i18n.T(c, "ssh_import_exists"), pal.MutedForeground, pal.Foreground.Alpha(0.06))
									}
								})

								if entry.expanded {
									rowLocked := locked || entry.status == "imported"
									rowKeyOpts := slices.Clone(keyOpts)
									if entry.host.KeyPath != "" && !slices.ContainsFunc(rowKeyOpts, func(opt kit.SelectOption) bool { return opt.Value == entry.host.KeyPath }) {
										rowKeyOpts = append(rowKeyOpts, kit.SelectOption{Value: entry.host.KeyPath, Label: entry.host.KeyName})
									}
									chosenKey := entry.keyPath
									if chosenKey == "" {
										chosenKey = importKeyNoneOption
									}
									ui.Column(c.Key("details")).FillWidth().Padding(8, 0, 0, 26).Gap(8).Children(func() {
										if _, changed := kit.SelectField(c, "key-pick", &chosenKey, kit.SelectProps{
											Label:       i18n.T(c, "ssh_key_path"),
											Placeholder: i18n.T(c, "ssh_import_password_auth"),
											Options:     rowKeyOpts,
											Disabled:    rowLocked,
										}); changed {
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
										}
										if entry.keyPath != "" && entry.encrypted {
											kit.SecretInput(c.Key("passphrase"), &entry.passphrase, &entry.showPass, kit.SecretInputProps{
												Label:       i18n.T(c, "ssh_passphrase"),
												Placeholder: i18n.T(c, "ssh_form_passphrase_hint"),
												Disabled:    rowLocked,
											})
										} else if entry.keyPath == "" {
											kit.SecretInput(c.Key("password"), &entry.password, &entry.showPwd, kit.SecretInputProps{
												Label:       i18n.T(c, "ssh_password"),
												Placeholder: i18n.T(c, "ssh_form_password_hint"),
												Disabled:    rowLocked,
											})
										}
										ui.TextInput(c.Key("notes"), &entry.notes).
											Label(i18n.T(c, "ssh_notes")).
											Placeholder(i18n.T(c, "ssh_form_notes_hint")).
											Disabled(rowLocked).FillWidth()
									})
								}

								if entry.status == "failed" && entry.errMsg != "" {
									ui.Box(c.Key("err")).FillWidth().Padding(6, 0, 0, 26).Children(func() {
										ui.Text(c, entry.errMsg).FontSize(kit.CaptionFont).TextColor(pal.Danger)
									})
								}
							})
						}
					})
				})
			})
		})
	}, func() {
		kit.Secondary(c.Key("rescan"), i18n.T(c, "ssh_import_rescan")).Disabled(dlg.scanning || dlg.pickingDir || locked).OnClick(func() {
			p.startSSHImportScan(dlg)
		})
		ui.Spacer(c)
		kit.Secondary(c.Key("cancel"), i18n.T(c, "settings_cancel")).Disabled(dlg.importing).OnClick(func() {
			p.closeDialog()
		})
		if emptyState {
			newLabel := i18n.T(c, "ssh_import_manual_new")
			kit.Primary(c.Key("manual-new"), newLabel, locked).Children(func() {
				ui.Text(c, newLabel).FontSize(kit.RowFont).SingleLine()
			}).OnClick(func() {
				p.openEditor(nil, "")
			})
			return
		}
		count := dlg.selectedCount()
		confirmLabel := i18n.T(c, "ssh_import_confirm", "count", count)
		if dlg.importing {
			confirmLabel = i18n.T(c, "ssh_import_importing")
		}
		kit.Primary(c.Key("import"), confirmLabel, dlg.scanning || dlg.pickingDir || locked || count == 0).Children(func() {
			ui.Text(c, confirmLabel).FontSize(kit.RowFont).SingleLine()
		}).OnClick(func() {
			p.runSSHImport(c, dlg)
		})
	})
}

func renderImportBadge(c *ui.Context, key, label string, fg, bg ui.Color) ui.Element {
	return ui.Row(c.Key(key)).Padding(2, 6).Radius(theme.Of(c).Radius / 2).Background(bg).Shrink(0).Children(func() {
		ui.Text(c, label).FontSize(kit.CaptionFont).TextColor(fg).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
	})
}
