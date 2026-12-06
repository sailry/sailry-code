package desktop

import (
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type editorDraft struct {
	original      protocol.DatabaseProfile
	engine        string // "sqlite" | "mysql" | "postgres"
	method        string // "tcp" | "socket" | "ssh"
	tls           string // "disable" | "prefer" | "require"
	sshID         string
	folder        string
	name          string
	notes         string
	path          string
	host          string
	port          string
	database      string
	username      string
	password      string
	passwordShown bool
	readOnly      bool
	sharingScope  string // "private" | "global" | "projects"
	projects      []protocol.ProjectID
}

func newEditorDraft(profile *protocol.DatabaseProfile, defaultFolder string) *editorDraft {
	var orig protocol.DatabaseProfile
	if profile != nil {
		orig = cloneProfile(*profile)
	} else {
		orig = protocol.DatabaseProfile{
			ID:         protocol.NewDatabaseID(),
			Revision:   0,
			Name:       "",
			Folder:     defaultFolder,
			Connection: protocol.DatabaseConnection{Kind: "sqlite", Data: protocol.DatabaseConnectionSqlitePayload{}},
			ReadOnly:   true,
		}
	}
	ed := &editorDraft{
		original:     orig,
		engine:       profileEngine(orig),
		method:       "tcp",
		tls:          string(protocol.DatabaseTlsDisable),
		folder:       orig.Folder,
		name:         orig.Name,
		notes:        orig.Notes,
		port:         "3306",
		readOnly:     orig.ReadOnly,
		sharingScope: "private",
	}
	if ed.engine == "" {
		ed.engine = string(protocol.DatabaseEngineSqlite)
	}
	if ed.folder == "" {
		ed.folder = defaultFolder
	}
	switch orig.Connection.Kind {
	case "sqlite":
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionSqlitePayload](orig.Connection.Data); ok {
			ed.path = p.Path
		}
	case "socket":
		ed.method = "socket"
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionSocketPayload](orig.Connection.Data); ok {
			ed.path = p.Path
			ed.port = strconv.Itoa(int(p.Port))
			ed.database = p.Database
			ed.username = p.Username
		}
	case "ssh":
		ed.method = "ssh"
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionSshPayload](orig.Connection.Data); ok {
			ed.host = p.Host
			ed.port = strconv.Itoa(int(p.Port))
			ed.database = p.Database
			ed.username = p.Username
			if p.Tls != "" {
				ed.tls = string(p.Tls)
			}
			if p.Ssh != (protocol.SshID{}) {
				ed.sshID = p.Ssh.String()
			}
		}
	case "network":
		ed.method = "tcp"
		if p, ok := protocol.DataAs[protocol.DatabaseConnectionNetworkPayload](orig.Connection.Data); ok {
			ed.host = p.Host
			ed.port = strconv.Itoa(int(p.Port))
			ed.database = p.Database
			ed.username = p.Username
			if p.Tls != "" {
				ed.tls = string(p.Tls)
			}
		}
	}
	if orig.Sharing != nil {
		switch orig.Sharing.Kind {
		case "global":
			ed.sharingScope = "global"
		case "projects":
			ed.sharingScope = "projects"
			if list, ok := protocol.DataAs[[]protocol.ProjectID](orig.Sharing.Data); ok {
				ed.projects = slices.Clone(list)
			}
		}
	}
	return ed
}

func (ed *editorDraft) switchEngine(next string) {
	if next != ed.engine && next != string(protocol.DatabaseEngineSqlite) {
		if ed.port == "" || ed.port == "3306" || ed.port == "5432" {
			if next == string(protocol.DatabaseEnginePostgres) {
				ed.port = "5432"
			} else {
				ed.port = "3306"
			}
		}
	}
	ed.engine = next
}

func (ed *editorDraft) buildProfile(sshChoices []sshChoice) (protocol.DatabaseProfile, error) {
	var sharing *protocol.ConnectionSharing
	switch ed.sharingScope {
	case "private", "":
		sharing = nil
	case "global":
		sharing = &protocol.ConnectionSharing{Kind: "global"}
	case "projects":
		if len(ed.projects) == 0 || len(ed.projects) > 128 {
			return protocol.DatabaseProfile{}, invalid("invalid sharing")
		}
		seen := make(map[protocol.ProjectID]struct{}, len(ed.projects))
		for _, id := range ed.projects {
			if _, dup := seen[id]; dup {
				return protocol.DatabaseProfile{}, invalid("invalid sharing")
			}
			seen[id] = struct{}{}
		}
		sharing = &protocol.ConnectionSharing{Kind: "projects", Data: slices.Clone(ed.projects)}
	default:
		return protocol.DatabaseProfile{}, invalid("invalid sharing")
	}

	var conn protocol.DatabaseConnection
	if ed.engine == string(protocol.DatabaseEngineSqlite) {
		conn = protocol.DatabaseConnection{
			Kind: "sqlite",
			Data: protocol.DatabaseConnectionSqlitePayload{Path: ed.path},
		}
	} else {
		var port uint16
		if ed.method == "socket" && ed.engine == string(protocol.DatabaseEngineMysql) {
			port = 3306
		} else {
			portText := strings.TrimSpace(ed.port)
			parsed, err := strconv.Atoi(portText)
			if err != nil || parsed < 0 || parsed > 65535 || portText == "" {
				return protocol.DatabaseProfile{}, invalid("invalid port")
			}
			port = uint16(parsed)
		}
		engine := protocol.DatabaseEngine(ed.engine)
		tlsMode := protocol.DatabaseTls(ed.tls)
		switch ed.method {
		case "socket":
			conn = protocol.DatabaseConnection{
				Kind: "socket",
				Data: protocol.DatabaseConnectionSocketPayload{
					Engine:   engine,
					Path:     strings.TrimSpace(ed.path),
					Port:     port,
					Database: ed.database,
					Username: ed.username,
				},
			}
		case "ssh":
			var matched protocol.SshID
			found := false
			for _, choice := range sshChoices {
				if choice.ID.String() == ed.sshID {
					matched = choice.ID
					found = true
					break
				}
			}
			if !found {
				return protocol.DatabaseProfile{}, invalid("SSH connection unavailable")
			}
			conn = protocol.DatabaseConnection{
				Kind: "ssh",
				Data: protocol.DatabaseConnectionSshPayload{
					Engine:   engine,
					Host:     strings.TrimSpace(ed.host),
					Port:     port,
					Database: ed.database,
					Username: ed.username,
					Tls:      tlsMode,
					Ssh:      matched,
				},
			}
		default:
			conn = protocol.DatabaseConnection{
				Kind: "network",
				Data: protocol.DatabaseConnectionNetworkPayload{
					Engine:   engine,
					Host:     strings.TrimSpace(ed.host),
					Port:     port,
					Database: ed.database,
					Username: ed.username,
					Tls:      tlsMode,
				},
			}
		}
	}

	out := cloneProfile(ed.original)
	out.Name = ed.name
	out.Notes = strings.TrimSpace(ed.notes)
	out.Folder = strings.TrimSpace(ed.folder)
	out.Connection = conn
	out.ReadOnly = ed.readOnly
	out.Sharing = sharing
	return out, nil
}

func dialogWidth(c *ui.Context, desired float32) float32 {
	w, _ := c.Size()
	if w > 0 {
		return min(desired, max(w-48-42, 280))
	}
	return desired
}

func dialogBodyMaxHeight(c *ui.Context) float32 {
	_, h := c.Size()
	if h > 260 {
		return h - 220
	}
	return 360
}

func (w *dbWorkspace) renderEditorDialog(c *ui.Context) {
	if !w.editorOpen {
		w.editor = nil
		return
	}
	ed := w.editor
	if ed == nil {
		w.editorOpen = false
		return
	}
	p := theme.Of(c)
	locked := w.locked()
	title := i18n.T(c, "db_new")
	if ed.original.Revision > 0 {
		title = i18n.T(c, "db_edit")
	}
	width := dialogWidth(c, 560)

	kit.Dialog(c.Key("db-editor-dialog"), &w.editorOpen, func() {
		ui.Column(c.Key("db-editor-root")).Width(width).Gap(12).Children(func() {
			kit.DialogHeader(c, title)

			// Scrollable form body
			ui.Scroll(c.Key("body")).FillWidth().MaxHeight(dialogBodyMaxHeight(c)).Children(func() {
				ui.Column(c.Key("db-editor")).FillWidth().Gap(14).Padding(2, 4, 2, 2).Children(func() {
					// Engine segmented tabs: MySQL, PostgreSQL, SQLite
					engines := []string{
						string(protocol.DatabaseEngineMysql),
						string(protocol.DatabaseEnginePostgres),
						string(protocol.DatabaseEngineSqlite),
					}
					engineLabels := []string{
						i18n.T(c, "db_mysql"),
						i18n.T(c, "db_postgres"),
						i18n.T(c, "db_sqlite"),
					}
					engineIdx := max(0, slices.Index(engines, ed.engine))
					if kit.Segmented(c, "db-engine", &engineIdx, engineLabels, kit.SegmentedProps{Block: true, Disabled: locked}).Changed() {
						if engineIdx >= 0 && engineIdx < len(engines) {
							ed.switchEngine(engines[engineIdx])
						}
					}

					network := ed.engine != string(protocol.DatabaseEngineSqlite)
					if network {
						methods := []string{"tcp", "socket", "ssh"}
						methodLabels := []string{
							i18n.T(c, "db_transport_tcp"),
							i18n.T(c, "db_transport_socket"),
							i18n.T(c, "db_transport_ssh"),
						}
						methodIdx := max(0, slices.Index(methods, ed.method))
						if kit.Segmented(c, "db-transport", &methodIdx, methodLabels, kit.SegmentedProps{Block: true, Disabled: locked}).Changed() {
							if methodIdx >= 0 && methodIdx < len(methods) {
								ed.method = methods[methodIdx]
							}
						}
					}

					// Name
					kit.Field(c, "name", i18n.T(c, "db_field_name"), "", func() {
						ui.TextInput(c.Key("input"), &ed.name).
							Label(i18n.T(c, "db_field_name")).
							Placeholder(i18n.T(c, "db_form_name_hint")).
							Disabled(locked).FillWidth()
					})

					// Notes
					kit.Field(c, "notes", i18n.T(c, "db_notes"), "", func() {
						ui.TextInput(c.Key("input"), &ed.notes).
							Label(i18n.T(c, "db_notes")).
							Placeholder(i18n.T(c, "db_form_notes_hint")).
							Disabled(locked).FillWidth()
					})

					// Folder
					folderVal := ed.folder
					if folderVal == "" {
						folderVal = "__none__"
					}
					allFolders := w.sidebar.allFolders(ed.folder)
					folderOpts := make([]kit.SelectOption, 0, len(allFolders)+1)
					folderOpts = append(folderOpts, kit.SelectOption{Value: "__none__", Label: i18n.T(c, "db_folder_none")})
					for _, f := range allFolders {
						folderOpts = append(folderOpts, kit.SelectOption{Value: f, Label: f})
					}
					kit.Field(c, "folder", i18n.T(c, "db_folder"), "", func() {
						if _, changed := kit.SelectField(c, "db-folder", &folderVal, kit.SelectProps{
							Label:       i18n.T(c, "db_folder"),
							Placeholder: i18n.T(c, "db_folder_none"),
							Options:     folderOpts,
							Disabled:    locked,
						}); changed {
							if folderVal == "__none__" {
								ed.folder = ""
							} else {
								ed.folder = folderVal
							}
						}
					})

					// Engine-specific connection fields
					if !network || ed.method == "socket" {
						pathLabelKey := "db_path"
						if network {
							if ed.engine == string(protocol.DatabaseEnginePostgres) {
								pathLabelKey = "db_socket_directory"
							} else {
								pathLabelKey = "db_socket"
							}
						}
						pathLabel := i18n.T(c, pathLabelKey)
						kit.Field(c, "path", pathLabel, "", func() {
							ui.TextInput(c.Key("input"), &ed.path).
								Label(pathLabel).
								Placeholder(i18n.T(c, "db_path_hint")).
								Disabled(locked).FillWidth()
						})
					} else {
						hostLabel := i18n.T(c, "db_host")
						kit.Field(c, "host", hostLabel, "", func() {
							ui.TextInput(c.Key("input"), &ed.host).
								Label(hostLabel).
								Placeholder(i18n.T(c, "db_form_host_hint")).
								Disabled(locked).FillWidth()
						})
					}

					if network {
						if ed.method != "socket" || ed.engine == string(protocol.DatabaseEnginePostgres) {
							portLabel := i18n.T(c, "db_port")
							kit.Field(c, "port", portLabel, "", func() {
								ui.TextInput(c.Key("input"), &ed.port).
									Label(portLabel).
									Placeholder(i18n.T(c, "db_form_port_hint")).
									Disabled(locked).FillWidth()
							})
						}
						dbLabel := i18n.T(c, "db_name")
						kit.Field(c, "database", dbLabel, "", func() {
							ui.TextInput(c.Key("input"), &ed.database).
								Label(dbLabel).
								Placeholder(i18n.T(c, "db_form_database_hint")).
								Disabled(locked).FillWidth()
						})
						userLabel := i18n.T(c, "db_username")
						kit.Field(c, "username", userLabel, "", func() {
							ui.TextInput(c.Key("input"), &ed.username).
								Label(userLabel).
								Placeholder(i18n.T(c, "db_form_username_hint")).
								Disabled(locked).FillWidth()
						})
						pwLabel := i18n.T(c, "db_password")
						kit.Field(c, "password", pwLabel, "", func() {
							kit.SecretInput(c.Key("secret"), &ed.password, &ed.passwordShown, kit.SecretInputProps{
								Label:       pwLabel,
								Placeholder: i18n.T(c, "db_form_password_hint"),
								Disabled:    locked,
							})
						})
						if ed.method != "socket" {
							tlsLabel := i18n.T(c, "db_tls")
							tlsOpts := []kit.SelectOption{
								{Value: string(protocol.DatabaseTlsRequire), Label: i18n.T(c, "db_tls_require")},
								{Value: string(protocol.DatabaseTlsPrefer), Label: i18n.T(c, "db_tls_prefer")},
								{Value: string(protocol.DatabaseTlsDisable), Label: i18n.T(c, "db_tls_disable")},
							}
							kit.Field(c, "tls", tlsLabel, "", func() {
								kit.SelectField(c, "db-tls", &ed.tls, kit.SelectProps{
									Label:       tlsLabel,
									Placeholder: tlsLabel,
									Options:     tlsOpts,
									Disabled:    locked,
								})
							})
						}
						if ed.method == "ssh" {
							sshLabel := i18n.T(c, "db_ssh_connection")
							sshOpts := make([]kit.SelectOption, len(w.ssh))
							for i, item := range w.ssh {
								sshOpts[i] = kit.SelectOption{Value: item.ID.String(), Label: item.Name}
							}
							kit.Field(c, "ssh", sshLabel, "", func() {
								kit.SelectField(c, "db-ssh", &ed.sshID, kit.SelectProps{
									Label:       sshLabel,
									Placeholder: i18n.T(c, "db_ssh_select"),
									Options:     sshOpts,
									Disabled:    locked || len(sshOpts) == 0,
								})
							})
						}
					}

					// Sharing scope
					kit.Field(c, "sharing", i18n.T(c, "db_sharing_title"), "", func() {
						ui.Column(c.Key("sharing-body")).FillWidth().Gap(8).Children(func() {
							ui.RadioGroup(c.Key("db-sharing"), func() {
								ui.Radio(c.Key("private"), &ed.sharingScope, "private", i18n.T(c, "db_sharing_private")).Disabled(locked)
								ui.Radio(c.Key("global"), &ed.sharingScope, "global", i18n.T(c, "db_sharing_global")).Disabled(locked)
								ui.Radio(c.Key("projects"), &ed.sharingScope, "projects", i18n.T(c, "db_sharing_projects")).Disabled(locked)
							}).Row().Gap(16)
							if ed.sharingScope == "projects" {
								ui.Scroll(c.Key("db-sharing-projects")).FillWidth().MaxHeight(160).Children(func() {
									ui.Column(c).FillWidth().Gap(6).PaddingY(4).Children(func() {
										if len(w.projects) == 0 {
											ui.Text(c, i18n.T(c, "db_sharing_empty")).FontSize(kit.RowFont).TextColor(p.MutedForeground)
											return
										}
										for _, proj := range w.projects {
											projID := proj.ID
											checked := slices.Contains(ed.projects, projID)
											if ui.Checkbox(c.Key(projID.String()), &checked, proj.Name).Disabled(locked).Changed() {
												if checked {
													if !slices.Contains(ed.projects, projID) {
														ed.projects = append(ed.projects, projID)
													}
												} else {
													ed.projects = slices.DeleteFunc(ed.projects, func(id protocol.ProjectID) bool { return id == projID })
												}
											}
										}
									})
								})
							}
						})
					})

					// Read-only switch
					kit.FormSwitch(c, "read-only", i18n.T(c, "db_read_only"), "", &ed.readOnly, locked)

					// Unknown pending outcome check (never a noisy "Working" bar)
					if w.pending != nil && w.pending.unknown {
						ui.Row(c.Key("db-pending")).FillWidth().Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(func() {
							w.renderPendingRecoveryControls(c)
						})
					}
				})
			})

			// Footer
			ui.Row(c.Key("footer")).FillWidth().Shrink(0).Gap(8).AlignItems(ui.Center).Justify(ui.End).Padding(12, 0, 0, 0).Children(func() {
				kit.Secondary(c.Key("db-cancel-edit"), i18n.T(c, "db_cancel")).OnClick(func() {
					w.closeDialogs()
				})
				kit.Secondary(c.Key("db-test-edit"), i18n.T(c, "db_check")).Disabled(locked).OnClick(func() {
					if !w.locked() {
						w.saveEditor(true)
					}
				})
				saveLabel := i18n.T(c, "db_save")
				kit.Primary(c.Key("db-save"), saveLabel, locked).Children(func() {
					ui.Text(c, saveLabel).FontSize(kit.RowFont).SingleLine()
				}).OnClick(func() {
					if !w.locked() {
						w.saveEditor(false)
					}
				})
			})
		})
	}, kit.DialogOptions{Close: func() { w.closeDialogs() }})
}

func (w *dbWorkspace) renderSQLDialog(c *ui.Context) {
	profile := w.openedProfile()
	if !w.sqlOpen || profile == nil || w.editor != nil || w.confirmation != nil {
		return
	}
	p := theme.Of(c)
	width := dialogWidth(c, 720)
	placeholder := i18n.T(c, "db_sql")

	kit.Dialog(c.Key("db-sql-dialog"), &w.sqlOpen, func() {
		ui.Column(c.Key("db-sql-root")).Width(width).Gap(12).Children(func() {
			kit.DialogHeader(c, i18n.T(c, "db_new_query"))

			// SQL Code editor
			box := ui.Column(c.Key("db-sql")).FillWidth().MinWidth(0).Height(12*20+16).PaddingY(8).
				Border(1, p.Input).Radius(p.Radius).Clip()
			kit.Code(c, box, w.sqlDraft, kit.CodeOptions{
				Language: editor.LanguageNamed("sql"),
				Numbers:  true,
				Editable: true,
				Wrap:     true,
				Fill:     true,
				Changed: func(text string) {
					w.sqlDraft = text
				},
				Bind: func(st *editor.State) {
					st.ReadOnly = w.locked()
					st.Placeholder = placeholder
					st.Label = "Code editor"
					st.OnInput = func(ev ui.InputEvent) bool {
						if ev.Kind != ui.InputKeyDown || ev.Key != ui.KeyEnter || ev.Mods&(ui.Cmd|ui.Ctrl) == 0 {
							return false
						}
						w.runSQL()
						return true
					}
				},
			})

			// Footer: target database + Cancel + Run
			ui.Row(c.Key("db-sql-footer")).FillWidth().Shrink(0).MinWidth(0).Gap(8).AlignItems(ui.Center).Padding(12, 0, 0, 0).Children(func() {
				ui.Row(c.Key("db-execution-target")).Grow(1).MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, icons.Database).Size(15, 15).Shrink(0).TextColor(p.MutedForeground)
					ui.Text(c, w.targetDatabaseName()).FontSize(kit.RowFont).TextColor(p.MutedForeground).SingleLine().MinWidth(0)
				})
				kit.Secondary(c.Key("db-sql-cancel"), i18n.T(c, "db_cancel")).OnClick(func() {
					w.sqlOpen = false
				})
				if w.pending != nil && w.pending.unknown {
					w.renderPendingRecoveryControls(c)
				} else {
					w.renderQueryActionButton(c, "sql-modal-action", false)
				}
			})
		})
	}, kit.DialogOptions{Close: func() { w.sqlOpen = false }})
}

func (w *dbWorkspace) renderPendingRecoveryControls(c *ui.Context) {
	if w.pending == nil || !w.pending.unknown {
		return
	}
	kit.Secondary(c.Key("db-check-result"), i18n.T(c, "db_check_result")).
		Disabled(w.pending.running).OnClick(func() { w.checkPending() })
	if w.pending.commandKind == "query_database" || w.pending.commandKind == "check_database" {
		kit.Secondary(c.Key("db-stop"), i18n.T(c, "db_stop")).OnClick(func() { w.cancelPending() })
	}
}

func (w *dbWorkspace) renderUnknownRecoveryBar(c *ui.Context) {
	if w.pending == nil || !w.pending.unknown {
		return
	}
	p := theme.Of(c)
	ui.Row(c.Key("db-pending-bar")).FillWidth().Shrink(0).Padding(8, 12).Gap(8).
		AlignItems(ui.Center).Background(p.Muted).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Text(c, i18n.T(c, "db_unknown")).FontSize(kit.RowFont).TextColor(p.Foreground).Grow(1).MinWidth(0)
		w.renderPendingRecoveryControls(c)
	})
}

func (w *dbWorkspace) renderConfirmDialog(c *ui.Context) {
	if !w.confirmOpen {
		w.confirmation = nil
		return
	}
	conf := w.confirmation
	if conf == nil {
		w.confirmOpen = false
		return
	}
	p := theme.Of(c)
	width := dialogWidth(c, 520)

	kit.Dialog(c.Key("db-confirm-dialog"), &w.confirmOpen, func() {
		ui.Column(c.Key("db-confirm-root")).Width(width).Gap(12).Children(func() {
			kit.DialogHeader(c, conf.title)
			ui.Column(c.Key("db-confirm")).FillWidth().Gap(8).Children(func() {
				ui.Text(c, conf.message).FontSize(kit.RowFont).TextColor(p.PopoverForeground)
				if len(conf.targets) > 0 {
					ui.Scroll(c.Key("targets")).FillWidth().MaxHeight(min(180, dialogBodyMaxHeight(c))).Gap(8).Children(func() {
						for _, target := range conf.targets {
							ui.Column(c).FillWidth().Gap(2).Children(func() {
								ui.Text(c, target.name).FillWidth().FontSize(kit.RowFont).TextColor(p.PopoverForeground)
								if target.detail != "" {
									ui.Text(c, target.detail).FillWidth().FontSize(kit.CaptionFont).TextColor(p.MutedForeground)
								}
							})
						}
					})
				}
			})
			ui.Row(c.Key("footer")).FillWidth().Shrink(0).Gap(8).AlignItems(ui.Center).Justify(ui.End).Padding(12, 0, 0, 0).Children(func() {
				kit.Secondary(c.Key("db-confirm-cancel"), i18n.T(c, "db_cancel")).OnClick(func() {
					w.confirmOpen = false
					w.confirmation = nil
				})
				kit.Danger(c.Key("db-confirm-submit"), conf.actionLabel).Disabled(w.locked()).OnClick(func() {
					w.executeConfirmation()
				})
			})
		})
	}, kit.DialogOptions{Close: func() {
		w.confirmOpen = false
		w.confirmation = nil
	}})
}
