package desktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const importKeyNoneOption = "__password__"

type sshImportEntry struct {
	host       sshImportHost
	selected   bool
	exists     bool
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
	dlg := &sshImportDialog{scanning: true}
	p.importDlg = dlg
	p.startSSHImportScan(dlg)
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
	scanner := p.scanSSH
	if scanner == nil {
		scanner = scanDefaultLocalSSH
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
			dlg.keys = res.Keys
			entries := make([]sshImportEntry, 0, len(res.Hosts))
			for _, host := range res.Hosts {
				exists := p.importHostExists(host)
				entries = append(entries, sshImportEntry{
					host:      host,
					selected:  !exists,
					exists:    exists,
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
				Notes:    job.host.Notes,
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

	p.renderDialogFrame(c, "ssh-import-dialog", title, 580, func() {
		ui.Column(c.Key("body")).FillWidth().Shrink(1).MinHeight(0).Gap(12).Children(func() {
			if dlg.scanning {
				ui.Text(c, i18n.T(c, "ssh_import_scanning")).FontSize(14).TextColor(pal.MutedForeground)
				return
			}
			if dlg.scanErr != "" {
				ui.Text(c, dlg.scanErr).FontSize(14).TextColor(pal.Danger)
				return
			}
			if len(dlg.entries) == 0 {
				ui.Text(c, i18n.T(c, "ssh_import_empty")).FontSize(14).TextColor(pal.MutedForeground)
				if len(dlg.keys) > 0 {
					ui.Text(c, i18n.T(c, "ssh_import_keys_found", "count", len(dlg.keys))).
						FontSize(14).TextColor(pal.MutedForeground)
				}
				return
			}

			// Top controls: select all + target folder + detected keys count.
			ui.Row(c.Key("controls")).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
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
				if len(dlg.keys) > 0 {
					ui.Text(c, i18n.T(c, "ssh_import_keys_found", "count", len(dlg.keys))).
						FontSize(14).TextColor(pal.MutedForeground).SingleLine()
				}
			})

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
			kit.Field(c, "import-folder", i18n.T(c, "ssh_import_folder"), "", func() {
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

			keyOpts := make([]kit.SelectOption, 0, len(dlg.keys)+1)
			keyOpts = append(keyOpts, kit.SelectOption{Value: importKeyNoneOption, Label: i18n.T(c, "ssh_import_password_auth")})
			for _, k := range dlg.keys {
				keyOpts = append(keyOpts, kit.SelectOption{Value: k.Path, Label: k.Name})
			}

			ui.Scroll(c.Key("list")).FillWidth().MaxHeight(320).Shrink(1).MinHeight(0).Children(func() {
				ui.Column(c.Key("rows")).FillWidth().Gap(8).Children(func() {
					for i := range dlg.entries {
						idx := i
						entry := &dlg.entries[idx]
						ui.Column(c.Key(fmt.Sprintf("host-%d", idx))).FillWidth().Padding(10, 12).Radius(pal.Radius).
							Border(1, pal.Border).Background(pal.Foreground.Alpha(0.03)).Gap(6).Children(func() {
							ui.Row(c.Key("top")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
								checked := entry.selected
								ui.Checkbox(c.Key("sel"), &checked, entry.host.Alias).
									Disabled(locked || entry.status == "imported").OnChange(func() {
									if !locked {
										entry.selected = checked
									}
								})
								ui.Spacer(c)
								if entry.keyName != "" {
									renderImportBadge(c, "key", entry.keyName, pal.MutedForeground, pal.Foreground.Alpha(0.06))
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

							target := fmt.Sprintf("%s@%s:%d", entry.host.Username, entry.host.Host, entry.host.Port)
							if entry.host.Username == "" {
								target = fmt.Sprintf("%s:%d", entry.host.Host, entry.host.Port)
							}
							ui.Text(c, target).FontSize(14).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…")
							if entry.host.Notes != "" {
								ui.Text(c, entry.host.Notes).FontSize(14).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…")
							}

							if entry.selected && entry.status != "imported" {
								if entry.keyPath != "" && entry.encrypted {
									kit.SecretInput(c.Key("passphrase"), &entry.passphrase, &entry.showPass, kit.SecretInputProps{
										Label:       i18n.T(c, "ssh_passphrase"),
										Placeholder: i18n.T(c, "ssh_form_passphrase_hint"),
										Disabled:    locked,
									})
								} else if entry.keyPath == "" {
									if len(dlg.keys) > 0 {
										chosenKey := importKeyNoneOption
										if _, changed := kit.SelectField(c, "key-pick", &chosenKey, kit.SelectProps{
											Label:       i18n.T(c, "ssh_key_path"),
											Placeholder: i18n.T(c, "ssh_import_password_auth"),
											Options:     keyOpts,
											Disabled:    locked,
										}); changed && chosenKey != importKeyNoneOption {
											if kIdx := slices.IndexFunc(dlg.keys, func(k sshImportKey) bool { return k.Path == chosenKey }); kIdx >= 0 {
												entry.keyPath = dlg.keys[kIdx].Path
												entry.keyName = dlg.keys[kIdx].Name
												entry.encrypted = dlg.keys[kIdx].Encrypted
											}
										}
									}
									if entry.keyPath == "" {
										kit.SecretInput(c.Key("password"), &entry.password, &entry.showPwd, kit.SecretInputProps{
											Label:       i18n.T(c, "ssh_password"),
											Placeholder: i18n.T(c, "ssh_form_password_hint"),
											Disabled:    locked,
										})
									}
								}
							}
							if entry.status == "failed" && entry.errMsg != "" {
								ui.Text(c, entry.errMsg).FontSize(14).TextColor(pal.Danger)
							}
						})
					}
				})
			})
		})
	}, func() {
		kit.Secondary(c.Key("rescan"), i18n.T(c, "ssh_import_rescan")).Disabled(dlg.scanning || locked).OnClick(func() {
			p.startSSHImportScan(dlg)
		})
		ui.Spacer(c)
		kit.Secondary(c.Key("cancel"), i18n.T(c, "settings_cancel")).Disabled(dlg.importing).OnClick(func() {
			p.closeDialog()
		})
		count := dlg.selectedCount()
		confirmLabel := i18n.T(c, "ssh_import_confirm", "count", count)
		if dlg.importing {
			confirmLabel = i18n.T(c, "ssh_import_importing")
		}
		kit.Primary(c.Key("import"), confirmLabel, dlg.scanning || locked || count == 0).Children(func() {
			ui.Text(c, confirmLabel).FontSize(14).SingleLine()
		}).OnClick(func() {
			p.runSSHImport(c, dlg)
		})
	})
}

func renderImportBadge(c *ui.Context, key, label string, fg, bg ui.Color) {
	ui.Row(c.Key(key)).Padding(2, 6).Radius(4).Background(bg).Shrink(0).Children(func() {
		ui.Text(c, label).FontSize(kit.CaptionFont).TextColor(fg).SingleLine()
	})
}
