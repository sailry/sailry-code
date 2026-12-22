package desktop

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func dialogWidth(c *ui.Context, desired float32) func() float32 {
	size := c.Size()
	return func() float32 {
		if width := size.Get().Width; width > 0 {
			return min(desired, max(width-90, 280))
		}
		return desired
	}
}

// The draft outlives the mounted controls when the page is hidden.
func draftField[T comparable](value *T) *ui.Signal[T] {
	signal := ui.NewSignal(*value)
	ui.Watch(signal.Get, func(next, _ T) { *value = next })
	return signal
}

func (w *dbWorkspace) renderEditorDialog(c *ui.Context) {
	ui.Watch(w.editing.Get, func(open, was bool) {
		if was && !open && w.editorOpen {
			w.closeDialogs()
		}
	})
	kit.Dialog(c, w.editing, func(panel ui.Element) {
		ed := w.editor
		if ed == nil {
			return
		}
		size := c.Size()
		ui.Column().Key("db-editor-root").Style(s.Width(dialogWidth(c, 560)), s.Gap(12)).Children(func() {
			ui.Dynamic(func() {
				key := "db_new"
				if ed.original.Revision > 0 {
					key = "db_edit"
				}
				title := i18n.T(c, key)
				panel.Label(title)
				kit.DialogHeader(c, title)
			})
			ui.ScrollView().Key("body").Style(s.Width(s.Fill), s.MaxHeight(func() float32 {
				if h := size.Get().Height; h > 260 {
					return h - 220
				}
				return 360
			})).Children(func() {
				ui.Column().Key("db-editor").Style(s.Width(s.Fill), s.Gap(14), s.Padding(2, 4, 2, 2)).Children(func() {
					w.renderEditorFields(c, ed)
					ui.Dynamic(func() {
						if w.operation.Get().unknown {
							ui.Row().Key("db-pending").Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End), s.Align(s.Center)).Children(func() { w.renderPendingRecoveryControls(c) })
						}
					})
				})
			})
			ui.Row().Key("footer").Style(s.Width(s.Fill), s.Shrink(0), s.Gap(8), s.Align(s.Center), s.Justify(s.End), s.PaddingTop(12)).Children(func() {
				ui.Dynamic(func() {
					kit.Secondary(c, i18n.T(c, "db_cancel")).Key("db-cancel-edit").OnClick(w.closeDialogs)
					kit.Secondary(c, i18n.T(c, "db_check")).Key("db-test-edit").Disabled(w.lockedUI).OnClick(func() { w.saveEditor(true) })
					label := i18n.T(c, "db_save")
					kit.Primary(c, label, false).Key("db-save").Disabled(w.lockedUI).Children(func() { ui.Text(label).Style(s.FontSize(kit.RowFont), s.SingleLine(true)) }).OnClick(func() { w.saveEditor(false) })
				})
			})
		})
	}, kit.DialogOptions{Close: w.closeDialogs})
}

func (w *dbWorkspace) renderEditorFields(c *ui.Context, ed *editorDraft) {
	engines := []string{string(protocol.DatabaseEngineMysql), string(protocol.DatabaseEnginePostgres), string(protocol.DatabaseEngineSqlite)}
	engine := ui.NewSignal(max(0, slices.Index(engines, ed.engine)))
	methods := []string{"tcp", "socket", "ssh"}
	method := ui.NewSignal(max(0, slices.Index(methods, ed.method)))
	port := draftField(&ed.port)
	ui.Watch(engine.Get, func(i, _ int) { ed.switchEngine(engines[i]); port.Set(ed.port) })
	ui.Watch(method.Get, func(i, _ int) { ed.method = methods[i] })
	network := func() bool { return engines[engine.Get()] != "sqlite" }
	ui.Dynamic(func() {
		props := kit.SegmentedProps{Block: true, Disabled: w.lockedUI.Get()}
		kit.Segmented(c, "db-engine", engine, []string{i18n.T(c, "db_mysql"), i18n.T(c, "db_postgres"), i18n.T(c, "db_sqlite")}, props)
	})
	ui.Show(network, func() {
		ui.Dynamic(func() {
			props := kit.SegmentedProps{Block: true, Disabled: w.lockedUI.Get()}
			kit.Segmented(c, "db-transport", method, []string{i18n.T(c, "db_transport_tcp"), i18n.T(c, "db_transport_socket"), i18n.T(c, "db_transport_ssh")}, props)
		})
	})
	input := func(key, labelKey, hintKey string, value *ui.Signal[string]) {
		ui.Dynamic(func() {
			label, hint := i18n.T(c, labelKey), i18n.T(c, hintKey)
			kit.Field(c, key, label, "", func() {
				ui.TextInput(value).Placeholder(hint).Element.Key("input").Label(label).Disabled(w.lockedUI).Style(s.Width(s.Fill))
			})
		})
	}
	input("name", "db_field_name", "db_form_name_hint", draftField(&ed.name))
	input("notes", "db_notes", "db_form_notes_hint", draftField(&ed.notes))
	selectedFolder := ed.folder
	if selectedFolder == "" {
		selectedFolder = "__none__"
	}
	folder := ui.NewSignal(selectedFolder)
	ui.Watch(folder.Get, func(f, _ string) {
		if f == "__none__" {
			f = ""
		}
		ed.folder = f
	})
	ui.Dynamic(func() {
		label, none := i18n.T(c, "db_folder"), i18n.T(c, "db_folder_none")
		kit.Field(c, "folder", label, "", func() {
			ui.Dynamic(func() {
				w.profileRows.Get()
				w.sidebar.folderVersion.Get()
				opts := []kit.SelectOption{{Value: "__none__", Label: none}}
				for _, f := range w.sidebar.allFolders(ed.folder) {
					opts = append(opts, kit.SelectOption{Value: f, Label: f})
				}
				kit.SelectField(c, "db-folder", folder, kit.SelectProps{Label: label, Placeholder: none, Options: opts, Disabled: w.lockedUI.Get()})
			})
		})
	})
	path, host := draftField(&ed.path), draftField(&ed.host)
	ui.Dynamic(func() {
		if !network() {
			input("path", "db_path", "db_path_hint", path)
			return
		}
		if methods[method.Get()] != "socket" {
			input("host", "db_host", "db_form_host_hint", host)
			return
		}
		label := "db_socket"
		if engines[engine.Get()] == "postgres" {
			label = "db_socket_directory"
		}
		input("path", label, "db_path_hint", path)
	})
	ui.Show(network, func() {
		ui.Show(func() bool { return methods[method.Get()] != "socket" || engines[engine.Get()] == "postgres" }, func() { input("port", "db_port", "db_form_port_hint", port) })
		input("database", "db_name", "db_form_database_hint", draftField(&ed.database))
		input("username", "db_username", "db_form_username_hint", draftField(&ed.username))
		password, shown := draftField(&ed.password), draftField(&ed.passwordShown)
		ui.Dynamic(func() {
			pwLabel, hint := i18n.T(c, "db_password"), i18n.T(c, "db_form_password_hint")
			kit.Field(c, "password", pwLabel, "", func() {
				ui.DynamicOn(w.lockedUI.Get, func(locked bool) {
					kit.SecretInput(c, password, shown, kit.SecretInputProps{Label: pwLabel, Placeholder: hint, Disabled: locked})
				})
			})
		})
		tls, ssh := draftField(&ed.tls), draftField(&ed.sshID)
		ui.Dynamic(func() {
			if methods[method.Get()] == "socket" {
				return
			}
			label := i18n.T(c, "db_tls")
			opts := []kit.SelectOption{{Value: string(protocol.DatabaseTlsRequire), Label: i18n.T(c, "db_tls_require")}, {Value: string(protocol.DatabaseTlsPrefer), Label: i18n.T(c, "db_tls_prefer")}, {Value: string(protocol.DatabaseTlsDisable), Label: i18n.T(c, "db_tls_disable")}}
			kit.Field(c, "tls", label, "", func() {
				ui.DynamicOn(w.lockedUI.Get, func(locked bool) {
					kit.SelectField(c, "db-tls", tls, kit.SelectProps{Label: label, Placeholder: label, Options: opts, Disabled: locked})
				})
			})
		})
		ui.Dynamic(func() {
			if methods[method.Get()] != "ssh" {
				return
			}
			label := i18n.T(c, "db_ssh_connection")
			kit.Field(c, "ssh", label, "", func() {
				ui.Dynamic(func() {
					var opts []kit.SelectOption
					for _, item := range w.sshChoices.Get() {
						opts = append(opts, kit.SelectOption{Value: item.ID.String(), Label: item.Name})
					}
					kit.SelectField(c, "db-ssh", ssh, kit.SelectProps{Label: label, Placeholder: i18n.T(c, "db_ssh_select"), Options: opts, Disabled: w.lockedUI.Get() || len(opts) == 0})
				})
			})
		})
	})
	scope := draftField(&ed.sharingScope)
	ui.Dynamic(func() { w.renderSharingField(c, ed, scope) })
	readOnly := draftField(&ed.readOnly)
	ui.Dynamic(func() { kit.FormSwitch(c, "read-only", i18n.T(c, "db_read_only"), "", readOnly, w.lockedUI.Get()) })
}

func (w *dbWorkspace) renderSharingField(c *ui.Context, ed *editorDraft, scope *ui.Signal[string]) {
	private, global, projectsLabel := i18n.T(c, "db_sharing_private"), i18n.T(c, "db_sharing_global"), i18n.T(c, "db_sharing_projects")
	emptyLabel := i18n.T(c, "db_sharing_empty")
	kit.Field(c, "sharing", i18n.T(c, "db_sharing_title"), "", func() {
		ui.Column().Key("sharing-body").Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.RadioGroup(func() {
				ui.Radio(scope, "private", private).Key("private").Disabled(w.lockedUI)
				ui.Radio(scope, "global", global).Key("global").Disabled(w.lockedUI)
				ui.Radio(scope, "projects", projectsLabel).Key("projects").Disabled(w.lockedUI)
			}).Key("db-sharing").Style(s.Direction(s.Horizontal), s.Gap(16))
			ui.Show(func() bool { return scope.Get() == "projects" }, func() {
				ui.ScrollView().Key("db-sharing-projects").Style(s.Width(s.Fill), s.MaxHeight(160)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.PaddingY(4)).Children(func() {
						ui.Show(func() bool { return len(w.projectChoices.Get()) == 0 }, func() {
							kit.EmptyBox(c, "empty", emptyLabel)
						})
						ui.For(w.projectChoices.Get, func(project projectChoice) protocol.ProjectID { return project.ID }, func(project projectChoice) {
							id := project.ID
							checked := ui.NewSignal(slices.Contains(ed.projects, id))
							ui.Checkbox(checked, project.Name).Key(id.String()).Disabled(w.lockedUI)
							ui.Watch(checked.Get, func(on, _ bool) {
								if on {
									if !slices.Contains(ed.projects, id) {
										ed.projects = append(ed.projects, id)
									}
								} else {
									ed.projects = slices.DeleteFunc(ed.projects, func(k protocol.ProjectID) bool { return k == id })
								}
							})
						})
					})
				})
			})
		})
	})
}

func (w *dbWorkspace) renderSQLDialog(c *ui.Context) {
	closeSQL := func() { w.sqlOpen = false; w.querying.Set(false) }
	ui.Watch(w.querying.Get, func(open, was bool) {
		if was && !open && w.confirmation == nil && w.editor == nil {
			w.sqlOpen = false
		}
	})
	kit.Dialog(c, w.querying, func(panel ui.Element) {
		ui.Column().Key("db-sql-root").Style(s.Width(dialogWidth(c, 720)), s.Gap(12)).Children(func() {
			ui.Dynamic(func() {
				title := i18n.T(c, "db_new_query")
				panel.Label(title)
				kit.DialogHeader(c, title)
			})
			box := ui.Column().Key("db-sql").Style(s.Width(s.Fill), s.MinWidth(0), s.Height(256), s.PaddingY(8), s.BorderWidth(1), s.BorderColor(func() s.Color { return theme.Of(c).Input }), s.Radius(func() float32 { return theme.Of(c).Radius }), s.Overflow(s.Clip))
			kit.Code(c, box, w.sqlText, kit.CodeOptions{Language: editor.LanguageNamed("sql"), Numbers: true, Editable: true, Wrap: true, Fill: true,
				Changed: func(text string) { w.sqlDraft = text; w.sqlText.Set(text) },
				Bind: func(st *editor.State) {
					st.ReadOnly = w.locked()
					ui.Watch(func() string { return i18n.T(c, "db_sql") }, func(hint, previous string) {
						st.Placeholder = hint
						if previous != "" {
							st.Refresh()
						}
					})
					st.Label = "Code editor"
					ui.Watch(w.lockedUI.Get, func(locked, _ bool) {
						if st.ReadOnly != locked {
							st.ReadOnly = locked
							st.Refresh()
						}
					})
					st.OnInput = func(ev editor.InputEvent) bool {
						if ev.Kind != editor.InputKeyDown || ev.Key != ui.KeyEnter || ev.Mods&(ui.Cmd|ui.Ctrl) == 0 {
							return false
						}
						w.runSQL()
						return true
					}
				},
			})
			ui.Row().Key("db-sql-footer").Style(s.Width(s.Fill), s.Shrink(0), s.MinWidth(0), s.Gap(8), s.Align(s.Center), s.PaddingTop(12)).Children(func() {
				ui.Row().Key("db-execution-target").Style(s.Grow(1), s.MinWidth(0), s.Gap(6), s.Align(s.Center), s.TextColor(func() s.Color { return theme.Of(c).MutedForeground })).Children(func() {
					ui.Icon(icons.Database).Style(s.FontSize(15), s.Shrink(0))
					ui.Text(func() string { w.tabName.Get(); return w.targetDatabaseName() }).Style(s.FontSize(kit.RowFont), s.SingleLine(true), s.MinWidth(0))
				})
				ui.Dynamic(func() { kit.Secondary(c, i18n.T(c, "db_cancel")).Key("db-sql-cancel").OnClick(closeSQL) })
				ui.Dynamic(func() {
					if w.operation.Get().unknown {
						w.renderPendingRecoveryControls(c)
					} else {
						w.renderQueryActionButton(c, "sql-modal-action", false)
					}
				})
			})
		})
	}, kit.DialogOptions{Close: closeSQL})
}

func (w *dbWorkspace) renderPendingRecoveryControls(c *ui.Context) {
	op := w.operation.Peek()
	kit.Secondary(c, i18n.T(c, "db_check_result")).Key("db-check-result").Disabled(op.running).OnClick(w.checkPending)
	if op.kind == "query_database" || op.kind == "check_database" {
		kit.Secondary(c, i18n.T(c, "db_stop")).Key("db-stop").OnClick(w.cancelPending)
	}
}

func (w *dbWorkspace) renderUnknownRecoveryBar(c *ui.Context) {
	ui.Row().Key("db-pending-bar").Style(s.Width(s.Fill), s.Shrink(0), s.Padding(8, 12), s.Gap(8), s.Align(s.Center), s.Background(func() s.Color { return theme.Of(c).Muted }), s.BorderWidth(0, 0, 1, 0), s.BorderColor(func() s.Color { return theme.Of(c).Border })).Children(func() {
		ui.Text(i18n.T(c, "db_unknown")).Style(s.FontSize(kit.RowFont), s.TextColor(func() s.Color { return theme.Of(c).Foreground }), s.Grow(1), s.MinWidth(0))
		w.renderPendingRecoveryControls(c)
	})
}

func (w *dbWorkspace) renderConfirmDialog(c *ui.Context) {
	kit.Confirm(c, w.confirming, func() kit.Confirmation {
		conf := w.confirmation
		if conf == nil {
			return kit.Confirmation{}
		}
		title := i18n.T(c, conf.titleKey)
		msg := i18n.T(c, conf.messageKey, conf.args...)
		if len(conf.targets) > 0 {
			var lines []string
			for _, target := range conf.targets {
				name := target.name
				if target.detail != "" {
					name += " (" + target.detail + ")"
				}
				lines = append(lines, name)
			}
			msg += "\n\n" + strings.Join(lines, "\n")
		}
		return kit.Confirmation{Title: title, Message: msg, Buttons: []string{i18n.T(c, "db_cancel"), title}, Default: 0, Cancel: 0, Destructive: []int{1}}
	}, func(button int) {
		if button == 1 {
			w.executeConfirmation()
		} else {
			w.confirmOpen = false
			w.confirmation = nil
			w.changed(changeDialogs)
		}
	})
}
