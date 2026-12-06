package desktop

import (
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	ungroupedFolderOption = "__none__"

	sshAuthPassword   = protocol.SshAuthenticationPassword
	sshAuthPrivateKey = protocol.SshAuthentication("private_key")
	sshAuthKeyPath    = protocol.SshAuthentication("key_path")
	sshAuthAgent      = protocol.SshAuthentication("agent")
)

type connectionEditor struct {
	original       protocol.SshProfile
	name           string
	notes          string
	folder         string
	host           string
	port           string
	username       string
	authentication protocol.SshAuthentication
	password       string
	showPassword   bool
	privateKey     string
	passphrase     string
	showPassphrase bool
	keyFileName    string
	keyFileBytes   []byte
	pickingKey     bool
	sharingScope   string // "private" | "global" | "projects"
	projects       []protocol.ProjectID
}

func newConnectionEditor(profile *protocol.SshProfile, defaultFolder string) *connectionEditor {
	orig := protocol.SshProfile{
		ID:             protocol.NewSshID(),
		Port:           22,
		Folder:         strings.TrimSpace(defaultFolder),
		Authentication: protocol.SshAuthenticationPassword,
	}
	if profile != nil {
		orig = *profile
	}
	folder := strings.TrimSpace(orig.Folder)
	if folder == "" {
		folder = strings.TrimSpace(defaultFolder)
	}
	scope := "private"
	var projects []protocol.ProjectID
	if orig.Sharing != nil {
		switch orig.Sharing.Kind {
		case "global":
			scope = "global"
		case "projects":
			scope = "projects"
			if ids, ok := protocol.DataAs[[]protocol.ProjectID](orig.Sharing.Data); ok {
				projects = slices.Clone(ids)
			}
		}
	}
	auth := orig.Authentication
	if auth == "" {
		auth = protocol.SshAuthenticationPassword
	}
	return &connectionEditor{
		original:       orig,
		name:           orig.Name,
		notes:          orig.Notes,
		folder:         folder,
		host:           orig.Host,
		port:           strconv.FormatUint(uint64(orig.Port), 10),
		username:       orig.Username,
		authentication: auth,
		sharingScope:   scope,
		projects:       projects,
	}
}

func (e *connectionEditor) clearSecrets() {
	if e == nil {
		return
	}
	e.password = ""
	e.privateKey = ""
	e.passphrase = ""
	clear(e.keyFileBytes)
	e.keyFileBytes = nil
	e.keyFileName = ""
}

func (e *connectionEditor) buildSavePayload() (protocol.CommandSaveSshPayload, error) {
	portNum, err := strconv.Atoi(strings.TrimSpace(e.port))
	if err != nil || portNum < 0 || portNum > 65535 {
		return protocol.CommandSaveSshPayload{}, invalid("invalid port")
	}
	var sharing *protocol.ConnectionSharing
	switch e.sharingScope {
	case "private", "":
		sharing = nil
	case "global":
		sharing = &protocol.ConnectionSharing{Kind: "global"}
	case "projects":
		if len(e.projects) == 0 {
			return protocol.CommandSaveSshPayload{}, invalid("invalid sharing")
		}
		seen := map[protocol.ProjectID]bool{}
		for _, id := range e.projects {
			if seen[id] {
				return protocol.CommandSaveSshPayload{}, invalid("invalid sharing")
			}
			seen[id] = true
		}
		sharing = &protocol.ConnectionSharing{Kind: "projects", Data: slices.Clone(e.projects)}
	default:
		return protocol.CommandSaveSshPayload{}, invalid("invalid sharing")
	}
	if e.authentication == sshAuthAgent && (e.original.Revision == 0 || e.original.Authentication != sshAuthAgent) {
		return protocol.CommandSaveSshPayload{}, invalid("unsupported authentication")
	}
	hasKeyFile := len(e.keyFileBytes) > 0
	if e.authentication == sshAuthKeyPath && !hasKeyFile &&
		(e.original.Revision == 0 || e.original.Authentication != sshAuthKeyPath) {
		return protocol.CommandSaveSshPayload{}, invalid("key file required")
	}
	changed := false
	switch e.authentication {
	case sshAuthPassword:
		changed = e.password != ""
	case sshAuthPrivateKey:
		changed = e.privateKey != ""
	case sshAuthKeyPath:
		changed = hasKeyFile
	}
	replace := e.original.Revision == 0 || e.original.Authentication != e.authentication || changed
	auth := e.authentication
	if auth == sshAuthKeyPath && hasKeyFile {
		auth = sshAuthPrivateKey
	}

	profile := e.original
	profile.Name = e.name
	profile.Notes = strings.TrimSpace(e.notes)
	profile.Folder = strings.TrimSpace(e.folder)
	profile.Host = e.host
	profile.Port = uint16(portNum)
	profile.Username = e.username
	profile.Authentication = auth
	profile.Sharing = sharing

	var cred *protocol.SshCredential
	if replace {
		switch e.authentication {
		case sshAuthPassword:
			cred = &protocol.SshCredential{
				Kind: "password",
				Data: protocol.SshCredentialPasswordPayload{Password: protocol.NewSecret(e.password)},
			}
		case sshAuthPrivateKey:
			var pass *protocol.Secret
			if e.passphrase != "" {
				s := protocol.NewSecret(e.passphrase)
				pass = &s
			}
			cred = &protocol.SshCredential{
				Kind: "private_key",
				Data: protocol.SshCredentialPrivateKeyPayload{Key: protocol.NewSecret(e.privateKey), Passphrase: pass},
			}
		case sshAuthKeyPath:
			var pass *protocol.Secret
			if e.passphrase != "" {
				s := protocol.NewSecret(e.passphrase)
				pass = &s
			}
			cred = &protocol.SshCredential{
				Kind: "private_key",
				Data: protocol.SshCredentialPrivateKeyPayload{Key: protocol.NewSecret(string(e.keyFileBytes)), Passphrase: pass},
			}
		}
	}

	return protocol.CommandSaveSshPayload{
		Profile:          profile,
		ExpectedRevision: e.original.Revision,
		Credential:       cred,
	}, nil
}

type confirmationDialog struct {
	titleKey string
	text     string
	items    []string
	run      func(c *ui.Context)
}

type fileEditDialog struct {
	scope     fileScope
	action    string // "rename" | "new_file" | "new_directory"
	path      string
	directory string
	value     string
}

type transferDialogState struct {
	profile     protocol.SshProfile
	worktree    protocol.WorktreeID
	projectPath string
	remotePath  string
}

func (p *sshPage) hasDialogOpen() bool {
	return p.hostKeyRequired() != nil || p.confirmation != nil || p.editor != nil ||
		p.fileEdit != nil || p.transfer != nil || p.commandOpen
}

func (p *sshPage) hasModalRecovery() bool {
	if p.hostKeyRequired() != nil {
		return true
	}
	if p.confirmation != nil {
		return false
	}
	if p.editor != nil {
		return true
	}
	if p.fileEdit != nil {
		return false
	}
	return p.transfer != nil || p.commandOpen
}

func (p *sshPage) canCancelPending() bool {
	if p.pending == nil {
		return false
	}
	switch p.pending.task.commandKind() {
	case "run_ssh", "check_ssh", "open_ssh_terminal", "transfer_ssh":
		return true
	default:
		return false
	}
}

func (p *sshPage) hostKeyRequired() *protocol.SshOutcomeHostKeyRequiredPayload {
	if p.outcome == nil || p.outcome.Kind != "host_key_required" {
		return nil
	}
	payload, ok := protocol.DataAs[protocol.SshOutcomeHostKeyRequiredPayload](p.outcome.Data)
	if !ok {
		return nil
	}
	return &payload
}

func (p *sshPage) renderDialogs(c *ui.Context) {
	p.sidebar.renderDialogs(c, p.sidebarCallbacks())

	if hk := p.hostKeyRequired(); hk != nil {
		p.renderHostKeyDialog(c, *hk)
		return
	}
	if p.confirmation != nil {
		p.renderConfirmDialog(c, p.confirmation)
		return
	}
	if p.editor != nil {
		p.renderEditorDialog(c, p.editor)
		return
	}
	if p.importDlg != nil {
		p.renderImportDialog(c, p.importDlg)
		return
	}
	if p.fileEdit != nil {
		p.renderFileEditDialog(c, p.fileEdit)
		return
	}
	if p.transfer != nil {
		p.renderTransferDialog(c, p.transfer)
		return
	}
	if p.commandOpen {
		p.renderCommandDialog(c)
	}
}

func (p *sshPage) dialogWidth(c *ui.Context, desired float32) float32 {
	w, _ := c.Size()
	if w > 0 {
		return min(desired, max(w-64, 280))
	}
	return desired
}

func (p *sshPage) renderDialogFrame(c *ui.Context, key string, title string, width float32, body, footer func()) {
	open := true
	_, h := c.Size()
	maxH := float32(640)
	if h > 120 {
		maxH = h - 96
	}
	kit.Dialog(c.Key(key), &open, func() {
		ui.Column(c.Key("frame")).Width(p.dialogWidth(c, width)).MaxHeight(maxH).MinHeight(0).Gap(0).Children(func() {
			kit.DialogHeader(c, title)
			body()
			if footer != nil {
				kit.DialogFooter(c, footer)
			}
		})
	}).Label(title)
	if !open {
		p.closeDialog()
	}
}

func (p *sshPage) renderPendingRecoveryControls(c *ui.Context) {
	if p.pending == nil || !p.pending.task.isUnknown() {
		return
	}
	running := p.pending.task.isRunning()
	kit.Secondary(c.Key("inspect"), i18n.T(c, "ssh_inspect")).Disabled(running).OnClick(func() {
		p.inspectPending(c)
	})
	if p.canCancelPending() {
		kit.Secondary(c.Key("stop"), i18n.T(c, "ssh_stop")).OnClick(func() {
			p.cancelPending()
		})
	} else {
		kit.Secondary(c.Key("dismiss"), i18n.T(c, "close")).Disabled(running).OnClick(func() {
			p.dismissPending(c)
		})
	}
}

func (p *sshPage) renderUncertainFeedback(c *ui.Context) {
	if p.pending == nil || !p.pending.task.isUnknown() {
		return
	}
	ui.Row(c.Key("ssh-pending")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Spacer(c)
		p.renderPendingRecoveryControls(c)
	})
}

func (p *sshPage) renderUnknownRecoveryBar(c *ui.Context) {
	if p.pending == nil || !p.pending.task.isUnknown() {
		return
	}
	pal := theme.Of(c)
	ui.Row(c.Key("ssh-pending-bar")).FillWidth().Shrink(0).Padding(8, 12).Gap(8).
		AlignItems(ui.Center).Background(pal.Muted).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
		ui.Text(c, i18n.T(c, "ssh_unknown")).FontSize(kit.RowFont).TextColor(pal.Foreground).Grow(1).MinWidth(0)
		p.renderPendingRecoveryControls(c)
	})
}

func (p *sshPage) renderHostKeyDialog(c *ui.Context, hk protocol.SshOutcomeHostKeyRequiredPayload) {
	pal := theme.Of(c)
	locked := p.locked()
	title := i18n.T(c, "ssh_trust_title")
	p.renderDialogFrame(c, "ssh-host-key-dialog", title, 520, func() {
		ui.Column(c.Key("body")).FillWidth().Gap(12).Children(func() {
			msgKey, color := "ssh_key_unknown", pal.Foreground
			if hk.Changed {
				msgKey, color = "ssh_key_changed", pal.Danger
			}
			ui.Text(c, i18n.T(c, msgKey)).FontSize(kit.RowFont).TextColor(color)
			ui.Text(c, hk.Key.Fingerprint).FontSize(kit.RowFont).TextColor(pal.MutedForeground).Selectable()
			p.renderUncertainFeedback(c)
		})
	}, func() {
		kit.Secondary(c.Key("cancel"), i18n.T(c, "settings_cancel")).OnClick(func() {
			p.closeDialog()
		})
		trustLabel := i18n.T(c, "ssh_trust")
		kit.Primary(c.Key("trust"), trustLabel, locked).Children(func() {
			ui.Text(c, trustLabel).FontSize(kit.RowFont).SingleLine()
		}).OnClick(func() {
			p.trustHostKey(c, hk.Key)
		})
	})
}

func (p *sshPage) renderConfirmDialog(c *ui.Context, dlg *confirmationDialog) {
	locked := p.locked()
	title := i18n.T(c, dlg.titleKey)
	p.renderDialogFrame(c, "ssh-confirm-dialog", title, 480, func() {
		pal := theme.Of(c)
		if len(dlg.items) == 0 {
			ui.Text(c, dlg.text).FontSize(kit.RowFont).TextColor(pal.Foreground)
			return
		}
		ui.Column(c).FillWidth().Gap(8).Shrink(1).MinHeight(0).Children(func() {
			ui.Text(c, dlg.text).FontSize(kit.RowFont).TextColor(pal.Foreground).Shrink(0)
			ui.Scroll(c.Key("remove-items")).FillWidth().MaxHeight(240).Shrink(1).MinHeight(0).Children(func() {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					for _, item := range dlg.items {
						ui.Text(c, item).FontSize(kit.RowFont).TextColor(pal.Foreground)
					}
				})
			})
		})
	}, func() {
		kit.Secondary(c.Key("cancel"), i18n.T(c, "settings_cancel")).OnClick(func() {
			p.closeDialog()
		})
		kit.Danger(c.Key("confirm"), title).Disabled(locked).OnClick(func() {
			p.confirmDialog(c)
		})
	})
}

func (p *sshPage) renderEditorDialog(c *ui.Context, ed *connectionEditor) {
	pal := theme.Of(c)
	locked := p.locked()
	picking := ed.pickingKey
	titleKey := "ssh_new"
	if ed.original.Revision > 0 {
		titleKey = "ssh_edit"
	}
	title := i18n.T(c, titleKey)

	authOrder := []protocol.SshAuthentication{
		sshAuthPassword,
		sshAuthPrivateKey,
		sshAuthKeyPath,
	}
	authLabels := []string{
		i18n.T(c, "ssh_password"),
		i18n.T(c, "ssh_private_key"),
		i18n.T(c, "ssh_key_file"),
	}
	if ed.original.Revision > 0 && ed.original.Authentication == sshAuthAgent {
		authOrder = append(authOrder, sshAuthAgent)
		authLabels = append(authLabels, i18n.T(c, "ssh_agent_short"))
	}
	authIdx := slices.Index(authOrder, ed.authentication)

	p.renderDialogFrame(c, "ssh-editor-dialog", title, 540, func() {
		ui.Scroll(c.Key("scroll")).FillWidth().Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c.Key("form")).FillWidth().Gap(12).Children(func() {
				if kit.Segmented(c, "ssh-auth", &authIdx, authLabels, kit.SegmentedProps{Block: true, Disabled: locked || picking}).Changed() &&
					authIdx >= 0 && authIdx < len(authOrder) {
					ed.authentication = authOrder[authIdx]
				}

				kit.Field(c, "name", i18n.T(c, "settings_name"), "", func() {
					ui.TextInput(c.Key("in"), &ed.name).
						Label(i18n.T(c, "settings_name")).
						Placeholder(i18n.T(c, "form_name_hint")).
						Disabled(locked).FillWidth()
				})

				kit.Field(c, "notes", i18n.T(c, "ssh_notes"), "", func() {
					ui.TextInput(c.Key("in"), &ed.notes).
						Label(i18n.T(c, "ssh_notes")).
						Placeholder(i18n.T(c, "ssh_form_notes_hint")).
						Disabled(locked).FillWidth()
				})

				folders := p.sidebar.allFolders(p.profiles, ed.folder)
				folderOpts := make([]kit.SelectOption, 0, len(folders)+1)
				folderOpts = append(folderOpts, kit.SelectOption{Value: ungroupedFolderOption, Label: i18n.T(c, "ssh_folder_none")})
				for _, f := range folders {
					folderOpts = append(folderOpts, kit.SelectOption{Value: f, Label: f})
				}
				chosenFolder := ed.folder
				if chosenFolder == "" {
					chosenFolder = ungroupedFolderOption
				}
				kit.Field(c, "folder", i18n.T(c, "ssh_folder"), "", func() {
					if _, changed := kit.SelectField(c, "ssh-folder", &chosenFolder, kit.SelectProps{
						Label:       i18n.T(c, "ssh_folder"),
						Placeholder: i18n.T(c, "ssh_folder_none"),
						Options:     folderOpts,
						Disabled:    locked || picking,
					}); changed {
						if chosenFolder == ungroupedFolderOption {
							ed.folder = ""
						} else {
							ed.folder = chosenFolder
						}
					}
				})

				kit.Field(c, "host", i18n.T(c, "ssh_host"), "", func() {
					ui.TextInput(c.Key("in"), &ed.host).
						Label(i18n.T(c, "ssh_host")).
						Placeholder(i18n.T(c, "ssh_form_host_hint")).
						Disabled(locked).FillWidth()
				})

				kit.Field(c, "port", i18n.T(c, "ssh_port"), "", func() {
					ui.TextInput(c.Key("in"), &ed.port).
						Label(i18n.T(c, "ssh_port")).
						Placeholder(i18n.T(c, "ssh_form_port_hint")).
						Disabled(locked).FillWidth()
				})

				kit.Field(c, "username", i18n.T(c, "ssh_username"), "", func() {
					ui.TextInput(c.Key("in"), &ed.username).
						Label(i18n.T(c, "ssh_username")).
						Placeholder(i18n.T(c, "ssh_form_username_hint")).
						Disabled(locked).FillWidth()
				})

				switch ed.authentication {
				case sshAuthPassword:
					kit.Field(c, "password", i18n.T(c, "ssh_password"), "", func() {
						kit.SecretInput(c.Key("in"), &ed.password, &ed.showPassword, kit.SecretInputProps{
							Label:       i18n.T(c, "ssh_password"),
							Placeholder: i18n.T(c, "ssh_form_password_hint"),
							Disabled:    locked,
						})
					})
				case sshAuthPrivateKey:
					kit.Field(c, "private_key", i18n.T(c, "ssh_private_key"), "", func() {
						ui.TextArea(c.Key("in"), &ed.privateKey).
							Label(i18n.T(c, "ssh_private_key")).
							Placeholder(i18n.T(c, "form_private_key_hint")).
							Disabled(locked).FillWidth().Height(96)
					})
					kit.Field(c, "passphrase", i18n.T(c, "ssh_passphrase"), "", func() {
						kit.SecretInput(c.Key("in"), &ed.passphrase, &ed.showPassphrase, kit.SecretInputProps{
							Label:       i18n.T(c, "ssh_passphrase"),
							Placeholder: i18n.T(c, "ssh_form_passphrase_hint"),
							Disabled:    locked,
						})
					})
				case sshAuthKeyPath:
					kit.Field(c, "key_path", i18n.T(c, "ssh_key_path"), "", func() {
						label := ed.keyFileName
						if label == "" {
							label = i18n.T(c, "ssh_key_choose")
						}
						kit.Secondary(c.Key("choose"), label).FillWidth().Disabled(locked || picking).OnClick(func() {
							p.chooseEditorKeyFile(c, ed)
						})
					})
					kit.Field(c, "passphrase", i18n.T(c, "ssh_passphrase"), "", func() {
						kit.SecretInput(c.Key("in"), &ed.passphrase, &ed.showPassphrase, kit.SecretInputProps{
							Label:       i18n.T(c, "ssh_passphrase"),
							Placeholder: i18n.T(c, "ssh_form_passphrase_hint"),
							Disabled:    locked,
						})
					})
				}

				// Sharing scope selector.
				hasProjects := len(p.projects) > 0
				if !hasProjects && ed.sharingScope == "projects" && len(ed.projects) == 0 {
					ed.sharingScope = "private"
				}
				scopes := []string{"private", "global", "projects"}
				scopeIdx := slices.Index(scopes, ed.sharingScope)
				if scopeIdx < 0 {
					scopeIdx = 0
				}
				kit.Field(c, "sharing", i18n.T(c, "ssh_sharing_title"), "", func() {
					ui.Column(c).FillWidth().Gap(8).Children(func() {
						ui.RadioGroup(c.Key("scope"), func() {
							for i, sc := range scopes {
								idx := i
								disabled := locked || (sc == "projects" && !hasProjects)
								ui.Radio(c.Key(sc), &scopeIdx, idx, i18n.T(c, "ssh_sharing_"+sc)).
									Disabled(disabled).OnChange(func() {
									if !disabled {
										ed.sharingScope = scopes[scopeIdx]
									}
								})
							}
						}).Row().Gap(16)

						if ed.sharingScope == "projects" && hasProjects {
							ui.Scroll(c.Key("projects")).FillWidth().MaxHeight(192).Children(func() {
								ui.Column(c).FillWidth().Gap(6).Padding(4, 0).Children(func() {
									for _, proj := range p.projects {
										projID := proj.ID
										checked := slices.Contains(ed.projects, projID)
										ui.Checkbox(c.Key(projID.String()), &checked, proj.Name).
											Disabled(locked).OnChange(func() {
											if locked {
												return
											}
											if checked {
												if !slices.Contains(ed.projects, projID) {
													ed.projects = append(ed.projects, projID)
												}
											} else {
												ed.projects = slices.DeleteFunc(ed.projects, func(id protocol.ProjectID) bool { return id == projID })
											}
										})
									}
								})
							})
						}
					})
				})

				if ed.original.Revision > 0 {
					ui.Text(c, i18n.T(c, "ssh_keep_credential")).FontSize(kit.RowFont).TextColor(pal.MutedForeground)
				}
				p.renderUncertainFeedback(c)
			})
		})
	}, func() {
		kit.Secondary(c.Key("test"), i18n.T(c, "ssh_connect")).Disabled(locked || picking || ed.original.Revision == 0).OnClick(func() {
			p.checkProfile(c, ed.original)
		})
		ui.Spacer(c)
		kit.Secondary(c.Key("cancel"), i18n.T(c, "settings_cancel")).OnClick(func() {
			p.closeDialog()
		})
		saveLabel := i18n.T(c, "settings_save")
		kit.Primary(c.Key("save"), saveLabel, locked || picking).Children(func() {
			ui.Text(c, saveLabel).FontSize(kit.RowFont).SingleLine()
		}).OnClick(func() {
			p.saveEditor(c, ed)
		})
	})
}

func (p *sshPage) renderFileEditDialog(c *ui.Context, dlg *fileEditDialog) {
	locked := p.locked()
	titleKey := "files_new_file"
	switch dlg.action {
	case "rename":
		titleKey = "files_rename"
	case "new_directory":
		titleKey = "files_new_directory"
	}
	title := i18n.T(c, titleKey)
	p.renderDialogFrame(c, "ssh-file-edit-dialog", title, 408, func() {
		ui.TextInput(c.Key("entry-name"), &dlg.value).
			Label(i18n.T(c, "files_entry_name")).
			Placeholder(i18n.T(c, "ssh_form_filename_hint")).
			Disabled(locked).FillWidth().OnSubmit(func() {
			p.submitFileEdit(c)
		})
	}, func() {
		kit.Secondary(c.Key("cancel"), i18n.T(c, "settings_cancel")).OnClick(func() {
			p.closeDialog()
		})
		saveLabel := i18n.T(c, "settings_save")
		kit.Primary(c.Key("save"), saveLabel, locked).Children(func() {
			ui.Text(c, saveLabel).FontSize(kit.RowFont).SingleLine()
		}).OnClick(func() {
			p.submitFileEdit(c)
		})
	})
}

func (p *sshPage) renderCommandDialog(c *ui.Context) {
	locked := p.locked()
	title := i18n.T(c, "ssh_run")
	p.renderDialogFrame(c, "ssh-command-dialog", title, 560, func() {
		ui.Column(c.Key("body")).FillWidth().Gap(12).Children(func() {
			ui.TextArea(c.Key("command"), &p.commandText).
				Label(title).
				Placeholder(i18n.T(c, "ssh_command_hint")).
				Disabled(locked).FillWidth().Height(88)
			if p.outcome != nil && p.outcome.Kind == "completed" {
				if completed, ok := protocol.DataAs[protocol.SshOutcomeCompletedPayload](p.outcome.Data); ok {
					if completed.Stdout != "" {
						outText := completed.Stdout
						kit.Field(c, "stdout", i18n.T(c, "ssh_command_stdout"), "", func() {
							ui.TextArea(c.Key("out"), &outText).ReadOnly(true).FillWidth().Height(120)
						})
					}
					if completed.Stderr != "" {
						errText := completed.Stderr
						kit.Field(c, "stderr", i18n.T(c, "ssh_command_stderr"), "", func() {
							ui.TextArea(c.Key("err"), &errText).ReadOnly(true).FillWidth().Height(100)
						})
					}
					if completed.Truncated {
						ui.Text(c, i18n.T(c, "ssh_command_truncated")).FontSize(kit.RowFont).TextColor(theme.Of(c).MutedForeground)
					}
				}
			}
			p.renderUncertainFeedback(c)
		})
	}, func() {
		kit.Secondary(c.Key("cancel"), i18n.T(c, "settings_cancel")).OnClick(func() {
			p.closeDialog()
		})
		kit.Primary(c.Key("run"), title, locked || strings.TrimSpace(p.commandText) == "").Children(func() {
			ui.Text(c, title).FontSize(kit.RowFont).SingleLine()
		}).OnClick(func() {
			p.runSSHCommand(c)
		})
	})
}

func (p *sshPage) renderTransferDialog(c *ui.Context, dlg *transferDialogState) {
	locked := p.locked()
	title := i18n.T(c, "ssh_transfer")

	projectNames := map[protocol.ProjectID]string{}
	for _, proj := range p.projects {
		projectNames[proj.ID] = proj.Name
	}
	var opts []kit.SelectOption
	for _, tree := range p.worktrees {
		if tree.Project == nil {
			continue
		}
		label := tree.Path
		if name := projectNames[*tree.Project]; name != "" {
			label = name + " (" + tree.Path + ")"
		}
		opts = append(opts, kit.SelectOption{Value: tree.ID.String(), Label: label})
	}
	selectedTree := ""
	if dlg.worktree != (protocol.WorktreeID{}) {
		selectedTree = dlg.worktree.String()
	}

	p.renderDialogFrame(c, "ssh-transfer-dialog", title, 540, func() {
		ui.Column(c.Key("body")).FillWidth().Gap(12).Children(func() {
			kit.Field(c, "worktree", i18n.T(c, "ssh_worktree"), "", func() {
				if _, changed := kit.SelectField(c, "ssh-worktree", &selectedTree, kit.SelectProps{
					Label:       i18n.T(c, "ssh_worktree"),
					Placeholder: i18n.T(c, "ssh_no_project"),
					Options:     opts,
					Disabled:    locked || len(opts) == 0,
				}); changed {
					for _, tree := range p.worktrees {
						if tree.Project != nil && tree.ID.String() == selectedTree {
							dlg.worktree = tree.ID
							break
						}
					}
				}
			})
			kit.Field(c, "project-path", i18n.T(c, "ssh_project_path"), "", func() {
				ui.TextInput(c.Key("in"), &dlg.projectPath).
					Label(i18n.T(c, "ssh_project_path")).
					Placeholder(i18n.T(c, "ssh_form_source_path_hint")).
					Disabled(locked).FillWidth()
			})
			kit.Field(c, "remote-path", i18n.T(c, "ssh_remote_path"), "", func() {
				ui.TextInput(c.Key("in"), &dlg.remotePath).
					Label(i18n.T(c, "ssh_remote_path")).
					Placeholder(i18n.T(c, "ssh_form_destination_path_hint")).
					Disabled(locked).FillWidth()
			})
			p.renderUncertainFeedback(c)
		})
	}, func() {
		noTree := dlg.worktree == (protocol.WorktreeID{})
		kit.Secondary(c.Key("cancel"), i18n.T(c, "settings_cancel")).OnClick(func() {
			p.closeDialog()
		})
		kit.Secondary(c.Key("download"), i18n.T(c, "ssh_download")).Disabled(locked || noTree).OnClick(func() {
			p.submitTransferFile(c, protocol.SshDirectionDownload)
		})
		uploadLabel := i18n.T(c, "ssh_upload")
		kit.Primary(c.Key("upload"), uploadLabel, locked || noTree).Children(func() {
			ui.Text(c, uploadLabel).FontSize(kit.RowFont).SingleLine()
		}).OnClick(func() {
			p.submitTransferFile(c, protocol.SshDirectionUpload)
		})
	})
}
