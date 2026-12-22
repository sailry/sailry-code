package desktop

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (p *sshPage) renderDialogs(c *ui.Context) {
	p.sidebar.renderDialogs(c, p.sidebarCallbacks())
	s := p.bindings()
	visible := ui.NewMemo(func() dialogState {
		d := s.dialog.Get()
		if d.importing == nil && !p.hasDialogOpen() {
			return dialogState{}
		}
		return d
	})
	ui.Dynamic(func() {
		d := visible.Get()
		if d.editor != nil || d.transfer != nil {
			s.projects.Get()
		}
		if d.transfer != nil {
			s.worktrees.Get()
		}
		if d.editor != nil || d.importing != nil {
			s.profiles.Get()
		}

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
	})
}

func (p *sshPage) dialogWidth(c *ui.Context, desired float32) float32 {
	w := c.Size().Get().Width
	if w > 0 {
		return min(desired, max(w-64, 280))
	}
	return desired
}

func (p *sshPage) renderDialogFrame(c *ui.Context, key string, title string, width float32, body, footer func()) {
	open := ui.NewSignal(true)
	ui.Watch(open.Get, func(shown, _ bool) {
		if !shown {
			p.closeDialog()
		}
	})
	kit.Dialog(c, open, func(panel ui.Element) {
		panel.Key(key).Label(title)
		ui.Column().Key("frame").Style(style.Width(func() float32 { return p.dialogWidth(c, width) }), style.MaxHeight(func() float32 {
			h := c.Size().Get().Height
			if h > 120 {
				return h - 96
			}
			return 640
		}), style.MinHeight(0), style.Gap(0)).Children(func() {
			kit.DialogHeader(c, title)
			// Dialog content mounts outside the page's tracked scope. Draft values
			// stay in their own bindings and do not rebuild the form while typing.
			ui.Dynamic(body)
			if footer != nil {
				kit.DialogFooter(c, func() { ui.Dynamic(footer) })
			}
		})
	})
}

func (p *sshPage) renderPendingRecoveryControls(c *ui.Context) {
	if p.pending == nil || !p.pending.task.isUnknown() {
		return
	}
	running := p.pending.task.isRunning()
	kit.Secondary(c, i18n.T(c, "ssh_inspect")).Key("inspect").Disabled(running).OnClick(func() {
		p.inspectPending(c)
	})
	if p.canCancelPending() {
		kit.Secondary(c, i18n.T(c, "ssh_stop")).Key("stop").OnClick(func() {
			p.cancelPending()
		})
	} else {
		kit.Secondary(c, i18n.T(c, "close")).Key("dismiss").Disabled(running).OnClick(func() {
			p.dismissPending(c)
		})
	}
}

func (p *sshPage) renderUncertainFeedback(c *ui.Context) {
	if p.pending == nil || !p.pending.task.isUnknown() {
		return
	}
	ui.Row().Key("ssh-pending").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Box().Style(style.Grow(1))
		p.renderPendingRecoveryControls(c)
	})
}

func (p *sshPage) renderUnknownRecoveryBar(c *ui.Context) {
	if p.pending == nil || !p.pending.task.isUnknown() {
		return
	}
	pal := theme.Of(c)
	ui.Row().Key("ssh-pending-bar").Style(style.Width(style.Fill), style.Shrink(0), style.Padding(8, 12), style.Gap(8), style.Align(style.Center), style.Background(pal.Muted), style.BorderWidth(0, 0, 1, 0), style.BorderColor(pal.Border)).Children(func() {
		ui.Text(i18n.T(c, "ssh_unknown")).Style(style.FontSize(kit.RowFont), style.TextColor(pal.Foreground), style.Grow(1), style.MinWidth(0))
		p.renderPendingRecoveryControls(c)
	})
}

func (p *sshPage) renderHostKeyDialog(c *ui.Context, hk protocol.SshOutcomeHostKeyRequiredPayload) {
	pal := theme.Of(c)
	locked := p.locked()
	title := i18n.T(c, "ssh_trust_title")
	p.renderDialogFrame(c, "ssh-host-key-dialog", title, 520, func() {
		ui.Column().Key("body").Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
			msgKey, color := "ssh_key_unknown", pal.Foreground
			if hk.Changed {
				msgKey, color = "ssh_key_changed", pal.Danger
			}
			ui.Text(i18n.T(c, msgKey)).Style(style.FontSize(kit.RowFont), style.TextColor(color))
			ui.Text(hk.Key.Fingerprint).Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground)).Selectable()
			p.renderUncertainFeedback(c)
		})
	}, func() {
		kit.Secondary(c, i18n.T(c, "settings_cancel")).Key("cancel").OnClick(func() {
			p.closeDialog()
		})
		trustLabel := i18n.T(c, "ssh_trust")
		kit.Primary(c, trustLabel, locked).Key("trust").Children(func() {
			ui.Text(trustLabel).Style(style.FontSize(kit.RowFont), style.SingleLine(true))
		}).OnClick(func() {
			p.trustHostKey(c, hk.Key)
		})
	})
}

func (p *sshPage) renderConfirmDialog(c *ui.Context, dlg *confirmationDialog) {
	open := ui.NewSignal(true)
	kit.Confirm(c, open, func() kit.Confirmation {
		title := i18n.T(c, dlg.titleKey)
		msg := i18n.T(c, dlg.messageKey, dlg.args...)
		if len(dlg.items) > 0 {
			msg += "\n\n" + strings.Join(dlg.items, "\n")
		}
		return kit.Confirmation{
			Title:       title,
			Message:     msg,
			Buttons:     []string{i18n.T(c, "settings_cancel"), title},
			Default:     0,
			Cancel:      0,
			Destructive: []int{1},
		}
	}, func(answer int) {
		if p.confirmation != dlg {
			return
		}
		defer p.publish()
		switch answer {
		case 0:
			p.confirmation = nil
		case 1:
			p.confirmDialog(c)
			if p.confirmation == dlg {
				p.confirmation = nil
			}
		}
	})
}

// Keep each input mounted while its draft changes. Populate the Go draft on
// user edits so closing the view never writes stale fields back to the model.
func draftValue[T comparable](field *T) *ui.Signal[T] {
	value := ui.NewSignal(*field)
	ui.Watch(value.Get, func(next, _ T) { *field = next })
	return value
}

func (p *sshPage) renderEditorDialog(c *ui.Context, ed *connectionEditor) {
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
		ui.ScrollView().Key("scroll").Style(style.Width(style.Fill), style.Shrink(1), style.MinHeight(0)).Children(func() {
			ui.Column().Key("form").Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
				auth := ui.NewSignal(authIdx)
				kit.Segmented(c, "ssh-auth", auth, authLabels, kit.SegmentedProps{Block: true, Disabled: locked || picking})
				ui.Watch(auth.Get, func(idx, _ int) {
					if idx >= 0 && idx < len(authOrder) {
						ed.authentication = authOrder[idx]
					}
				})
				kit.Field(c, "name", i18n.T(c, "settings_name"), "", func() {
					ui.TextInput(draftValue(&ed.name)).Placeholder(i18n.T(c, "form_name_hint")).Key("in").Label(i18n.T(c, "settings_name")).Disabled(locked).Style(style.Width(style.Fill))
				})

				kit.Field(c, "notes", i18n.T(c, "ssh_notes"), "", func() {
					ui.TextInput(draftValue(&ed.notes)).Placeholder(i18n.T(c, "ssh_form_notes_hint")).Key("in").Label(i18n.T(c, "ssh_notes")).Disabled(locked).Style(style.Width(style.Fill))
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
					choice := ui.NewSignal(chosenFolder)
					kit.SelectField(c, "ssh-folder", choice, kit.SelectProps{
						Label:       i18n.T(c, "ssh_folder"),
						Placeholder: i18n.T(c, "ssh_folder_none"),
						Options:     folderOpts,
						Disabled:    locked || picking,
					})
					ui.Watch(choice.Get, func(chosenFolder, _ string) {
						if chosenFolder == ungroupedFolderOption {
							ed.folder = ""
						} else {
							ed.folder = chosenFolder
						}
					})
				})

				kit.Field(c, "host", i18n.T(c, "ssh_host"), "", func() {
					ui.TextInput(draftValue(&ed.host)).Placeholder(i18n.T(c, "ssh_form_host_hint")).Key("in").Label(i18n.T(c, "ssh_host")).Disabled(locked).Style(style.Width(style.Fill))
				})

				kit.Field(c, "port", i18n.T(c, "ssh_port"), "", func() {
					ui.TextInput(draftValue(&ed.port)).Placeholder(i18n.T(c, "ssh_form_port_hint")).Key("in").Label(i18n.T(c, "ssh_port")).Disabled(locked).Style(style.Width(style.Fill))
				})

				kit.Field(c, "username", i18n.T(c, "ssh_username"), "", func() {
					ui.TextInput(draftValue(&ed.username)).Placeholder(i18n.T(c, "ssh_form_username_hint")).Key("in").Label(i18n.T(c, "ssh_username")).Disabled(locked).Style(style.Width(style.Fill))
				})

				ui.Dynamic(func() {
					idx := auth.Get()
					if idx < 0 || idx >= len(authOrder) {
						return
					}
					switch authOrder[idx] {
					case sshAuthPassword:
						kit.Field(c, "password", i18n.T(c, "ssh_password"), "", func() {
							kit.SecretInput(c, draftValue(&ed.password), draftValue(&ed.showPassword), kit.SecretInputProps{
								Label:       i18n.T(c, "ssh_password"),
								Placeholder: i18n.T(c, "ssh_form_password_hint"),
								Disabled:    locked,
							})
						})
					case sshAuthPrivateKey:
						kit.Field(c, "private_key", i18n.T(c, "ssh_private_key"), "", func() {
							ui.TextArea(draftValue(&ed.privateKey)).Placeholder(i18n.T(c, "form_private_key_hint")).Key("in").Label(i18n.T(c, "ssh_private_key")).Disabled(locked).Style(style.Width(style.Fill), style.Height(96))
						})
						kit.Field(c, "passphrase", i18n.T(c, "ssh_passphrase"), "", func() {
							kit.SecretInput(c, draftValue(&ed.passphrase), draftValue(&ed.showPassphrase), kit.SecretInputProps{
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
							kit.Secondary(c, label).Key("choose").Style(style.Width(style.Fill)).Disabled(locked || picking).OnClick(func() {
								p.chooseEditorKeyFile(c, ed)
							})
						})
						kit.Field(c, "passphrase", i18n.T(c, "ssh_passphrase"), "", func() {
							kit.SecretInput(c, draftValue(&ed.passphrase), draftValue(&ed.showPassphrase), kit.SecretInputProps{
								Label:       i18n.T(c, "ssh_passphrase"),
								Placeholder: i18n.T(c, "ssh_form_passphrase_hint"),
								Disabled:    locked,
							})
						})
					}

				})
				// Sharing scope selector.
				hasProjects := len(p.projects) > 0
				if !hasProjects && ed.sharingScope == "projects" && len(ed.projects) == 0 {
					ed.sharingScope = "private"
				}
				scopes := []string{"private", "global", "projects"}
				scope := draftValue(&ed.sharingScope)
				kit.Field(c, "sharing", i18n.T(c, "ssh_sharing_title"), "", func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
						ui.RadioGroup(func() {
							for _, sc := range scopes {
								ui.Radio(scope, sc, i18n.T(c, "ssh_sharing_"+sc)).Key(sc).Disabled(locked || sc == "projects" && !hasProjects)
							}
						}).Key("scope").Style(style.Direction(style.Horizontal), style.Gap(16))
						ui.Show(func() bool { return scope.Get() == "projects" && hasProjects }, func() {
							ui.ScrollView().Key("projects").Style(style.Width(style.Fill), style.MaxHeight(192)).Children(func() {
								ui.Column().Style(style.Width(style.Fill), style.Gap(6), style.Padding(4, 0)).Children(func() {
									for _, proj := range p.projects {
										projID := proj.ID
										checked := ui.NewSignal(slices.Contains(ed.projects, projID))
										ui.Checkbox(checked, proj.Name).Key(projID.String()).Disabled(locked).OnChange(func() {
											if locked {
												return
											}
											if checked.Peek() {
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
						})
					})
				})

				if ed.original.Revision > 0 {
					ui.Text(i18n.T(c, "ssh_keep_credential")).Style(style.FontSize(kit.RowFont), style.TextColor(func() style.Color { return theme.Of(c).MutedForeground }))
				}
				p.renderUncertainFeedback(c)
			})
		})
	}, func() {
		kit.Secondary(c, i18n.T(c, "ssh_connect")).Key("test").Disabled(locked || picking || ed.original.Revision == 0).OnClick(func() {
			p.checkProfile(c, ed.original)
		})
		ui.Box().Style(style.Grow(1))
		kit.Secondary(c, i18n.T(c, "settings_cancel")).Key("cancel").OnClick(func() {
			p.closeDialog()
		})
		saveLabel := i18n.T(c, "settings_save")
		kit.Primary(c, saveLabel, locked || picking).Key("save").Children(func() {
			ui.Text(saveLabel).Style(style.FontSize(kit.RowFont), style.SingleLine(true))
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
		ui.TextInput(draftValue(&dlg.value)).Placeholder(i18n.T(c, "ssh_form_filename_hint")).OnSubmit(func() { p.submitFileEdit(c) }).Key("entry-name").Label(i18n.T(c, "files_entry_name")).Disabled(locked).Style(style.Width(style.Fill))
	}, func() {
		kit.Secondary(c, i18n.T(c, "settings_cancel")).Key("cancel").OnClick(func() {
			p.closeDialog()
		})
		saveLabel := i18n.T(c, "settings_save")
		kit.Primary(c, saveLabel, locked).Key("save").Children(func() {
			ui.Text(saveLabel).Style(style.FontSize(kit.RowFont), style.SingleLine(true))
		}).OnClick(func() {
			p.submitFileEdit(c)
		})
	})
}

func (p *sshPage) renderCommandDialog(c *ui.Context) {
	locked := p.locked()
	title := i18n.T(c, "ssh_run")
	command := draftValue(&p.commandText)
	p.renderDialogFrame(c, "ssh-command-dialog", title, 560, func() {
		ui.Column().Key("body").Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
			ui.TextArea(command).Placeholder(i18n.T(c, "ssh_command_hint")).Key("command").Label(title).Disabled(locked).Style(style.Width(style.Fill), style.Height(88))
			if p.outcome != nil && p.outcome.Kind == "completed" {
				if completed, ok := protocol.DataAs[protocol.SshOutcomeCompletedPayload](p.outcome.Data); ok {
					if completed.Stdout != "" {
						outText := completed.Stdout
						kit.Field(c, "stdout", i18n.T(c, "ssh_command_stdout"), "", func() {
							ui.TextArea(ui.NewSignal(outText)).ReadOnly(true).Key("out").Style(style.Width(style.Fill), style.Height(120))
						})
					}
					if completed.Stderr != "" {
						errText := completed.Stderr
						kit.Field(c, "stderr", i18n.T(c, "ssh_command_stderr"), "", func() {
							ui.TextArea(ui.NewSignal(errText)).ReadOnly(true).Key("err").Style(style.Width(style.Fill), style.Height(100))
						})
					}
					if completed.Truncated {
						ui.Text(i18n.T(c, "ssh_command_truncated")).Style(style.FontSize(kit.RowFont), style.TextColor(theme.Of(c).MutedForeground))
					}
				}
			}
			p.renderUncertainFeedback(c)
		})
	}, func() {
		kit.Secondary(c, i18n.T(c, "settings_cancel")).Key("cancel").OnClick(func() {
			p.closeDialog()
		})
		kit.Primary(c, title, false).Key("run").Disabled(func() bool { return locked || strings.TrimSpace(command.Get()) == "" }).Children(func() {
			ui.Text(title).Style(style.FontSize(kit.RowFont), style.SingleLine(true))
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
	for _, opt := range opts {
		if opt.Value == dlg.worktree.String() {
			selectedTree = opt.Value
			break
		}
	}
	choice := ui.NewSignal(selectedTree)
	disabled := func() bool { return locked || choice.Get() == "" }

	p.renderDialogFrame(c, "ssh-transfer-dialog", title, 540, func() {
		ui.Column().Key("body").Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
			kit.Field(c, "worktree", i18n.T(c, "ssh_worktree"), "", func() {
				kit.SelectField(c, "ssh-worktree", choice, kit.SelectProps{
					Label:       i18n.T(c, "ssh_worktree"),
					Placeholder: i18n.T(c, "ssh_no_project"),
					Options:     opts,
					Disabled:    locked || len(opts) == 0,
				})
				ui.Watch(choice.Get, func(selectedTree, _ string) {
					for _, tree := range p.worktrees {
						if tree.Project != nil && tree.ID.String() == selectedTree {
							dlg.worktree = tree.ID
							break
						}
					}
				})
			})
			kit.Field(c, "project-path", i18n.T(c, "ssh_project_path"), "", func() {
				ui.TextInput(draftValue(&dlg.projectPath)).Placeholder(i18n.T(c, "ssh_form_source_path_hint")).Key("in").Label(i18n.T(c, "ssh_project_path")).Disabled(locked).Style(style.Width(style.Fill))
			})
			kit.Field(c, "remote-path", i18n.T(c, "ssh_remote_path"), "", func() {
				ui.TextInput(draftValue(&dlg.remotePath)).Placeholder(i18n.T(c, "ssh_form_destination_path_hint")).Key("in").Label(i18n.T(c, "ssh_remote_path")).Disabled(locked).Style(style.Width(style.Fill))
			})
			p.renderUncertainFeedback(c)
		})
	}, func() {
		kit.Secondary(c, i18n.T(c, "settings_cancel")).Key("cancel").OnClick(func() {
			p.closeDialog()
		})
		kit.Secondary(c, i18n.T(c, "ssh_download")).Key("download").Disabled(disabled).OnClick(func() {
			p.submitTransferFile(c, protocol.SshDirectionDownload)
		})
		uploadLabel := i18n.T(c, "ssh_upload")
		kit.Primary(c, uploadLabel, false).Key("upload").Disabled(disabled).Children(func() {
			ui.Text(uploadLabel).Style(style.FontSize(kit.RowFont), style.SingleLine(true))
		}).OnClick(func() {
			p.submitTransferFile(c, protocol.SshDirectionUpload)
		})
	})
}
