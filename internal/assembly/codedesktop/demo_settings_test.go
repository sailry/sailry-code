package codedesktop_test

import (
	"runtime"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop/internal/demoi18n"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
)

// A section title is local to the route. Wait for the actual controls before
// sending any synthetic refresh: a refresh would mask a missed window wakeup.
func checkDemoSettings(w *support.Window, label func(string) string, demo demoi18n.Catalog) {
	t := w.T
	t.Helper()
	main := func() ui.Rect { b, _ := assistantColumnsWithLabels(w, label); return b }
	side := func() ui.Rect { return assistantSidebar(main()) }
	control := func(role ui.AccessRole, key string) ui.AccessInfo {
		t.Helper()
		return awaitAssistantTaskControl(w, main, role, label(key))
	}
	text := func(key string) {
		t.Helper()
		w.Await(key, func() bool { return w.Tester.HasText(label(key)) })
	}
	open := func(key string) {
		t.Helper()
		w.Click(awaitAssistantTaskControl(w, side, ui.RoleButton, label(key)))
		w.Await("selected "+key, func() bool {
			button, ok := assistantColumnControl(w, side(), ui.RoleButton, label(key))
			return ok && button.Selected
		})
	}
	cancel := func(field string) {
		t.Helper()
		w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleButton, label("settings_cancel")))
		w.Await("dismiss "+field, func() bool {
			_, ok := w.Tester.AccessByRole(ui.RoleTextField, label(field))
			return !ok
		})
	}
	menu := func(button ui.AccessInfo, key string) {
		t.Helper()
		w.Click(button)
		shown := func() bool {
			for _, item := range w.Tester.AccessAll() {
				switch item.Role {
				case ui.RoleMenuItem, ui.RoleMenuItemCheckBox, ui.RoleMenuItemRadio:
					if item.Name == label(key) && !item.Offscreen {
						return true
					}
				}
			}
			return false
		}
		w.Await("menu item "+key, shown)
		checkDemoRefresh(t, w)
		if !shown() {
			t.Fatalf("refresh dismissed menu item %s", key)
		}
		w.Tester.Key(0, ui.KeyEscape)
		w.Await("dismiss menu "+key, func() bool { return !shown() })
	}
	// Enter drafts without submitting commands, installing packages or pairing.
	typeDraft := func(key, value string) {
		t.Helper()
		w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleTextField, label(key)))
		w.Tester.Key(ui.Cmd, ui.KeyA)
		w.Tester.Type(value)
		w.Await("edited "+key, func() bool {
			field, ok := w.Tester.AccessByRole(ui.RoleTextField, label(key))
			return ok && field.Focused && field.Value == value
		})
	}
	form := func(button ui.AccessInfo, field, value string) {
		t.Helper()
		w.Click(button)
		if input := awaitAssistantTaskControl(w, w.Bounds, ui.RoleTextField, label(field)); input.Value == value {
			t.Fatalf("cancelled %s draft survived reopening", field)
		}
		typeDraft(field, value)
		cancel(field)
	}
	choose := func(button ui.AccessInfo, key string) {
		t.Helper()
		w.Click(button)
		w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleMenuItem, label(key)))
	}
	// Exercise the three independently loaded pages at the normal window size.
	for pass := range 2 {
		open("settings_conversation")
		control(ui.RoleSlider, "settings_compaction_threshold")
		control(ui.RoleSlider, "teams_concurrency")
		w.Await("loaded conversation limits", func() bool {
			return w.Tester.HasText("80%") && w.Tester.HasText("8")
		})
		const prompt = "Keep demo replies short."
		w.Click(control(ui.RoleTextField, "settings_custom_prompt"))
		if pass == 0 {
			w.Tester.Type(prompt)
		}
		w.Await("custom prompt after editing or returning", func() bool {
			field, ok := w.Tester.AccessByRole(ui.RoleTextField, label("settings_custom_prompt"))
			return ok && field.Focused && field.Value == prompt
		})
		checkDemoRefresh(t, w)
		if field := control(ui.RoleTextField, "settings_custom_prompt"); !field.Focused || field.Value != prompt {
			t.Fatal("refresh disrupted the prompt editor")
		}
		open("settings_providers")
		text("settings_providers_description")
		control(ui.RoleTextField, "provider_list_search")
		w.Await("default provider model", func() bool { return w.Tester.HasText("DeepSeek V4 Pro") })
		checkDemoRefresh(t, w)
		typeDraft("provider_list_search", "missing-demo-provider")
		text("provider_empty_live")
		if w.Tester.HasText("DeepSeek V4 Pro") {
			t.Fatal("unmatched provider remained in filtered results")
		}
		typeDraft("provider_list_search", "DeepSeek")
		w.Click(awaitAssistantTaskControl(w, main, ui.RoleButton, "DeepSeek"))
		text("provider_edit_title")
		if name := awaitAssistantTaskControl(w, w.Bounds, ui.RoleTextField, label("settings_name")); name.Value != "DeepSeek" {
			t.Fatalf("unexpected provider name %q", name.Value)
		}
		typeDraft("settings_name", "Demo rename")
		checkDemoRefresh(t, w)
		cancel("settings_name")
		awaitAssistantTaskControl(w, main, ui.RoleButton, "DeepSeek")
		open("settings_memory")
		control(ui.RoleSwitch, "memory_enabled")
		const title, body = "Demo memory", "Use the release checklist."
		if pass == 0 {
			text("memory_empty")
			w.Click(control(ui.RoleButton, "memory_create"))
			w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleTextField, label("memory_title")))
			w.Tester.Type(title)
			w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleTextField, label("memory_body")))
			w.Tester.Type(body)
			w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleButton, label("settings_save")))
			w.Await("saved memory in active catalog", func() bool { return w.Tester.HasText(title) })
			w.Click(control(ui.RoleRadio, "memory_archived"))
			w.Await("archived catalog", func() bool {
				row, ok := w.Tester.AccessByRole(ui.RoleRadio, label("memory_archived"))
				return ok && row.Checked && w.Tester.HasText(label("memory_empty"))
			})
			w.Click(control(ui.RoleRadio, "memory_active"))
		}
		w.Await("saved memory after navigation", func() bool { return w.Tester.HasText(title) })
		checkDemoRefresh(t, w)
		menu(control(ui.RoleMenuButton, "memory_scope"), "memory_global")
		menu(control(ui.RoleMenuButton, "memory_bot"), "memory_all_bots")
		w.Click(control(ui.RoleButton, "settings_edit"))
		w.Await("reload saved memory body", func() bool {
			field, ok := w.Tester.AccessByRole(ui.RoleTextField, label("memory_body"))
			return ok && !field.Disabled && field.Value == body
		})
		checkDemoRefresh(t, w)
		cancel("memory_title")
	}

	// Fit the full sidebar so every section is reached by a real pointer click.
	w.Resize(1600, 1260)
	type page struct {
		section string
		role    ui.AccessRole
		key     string
	}
	pages := []page{
		{"settings_general", ui.RoleSwitch, "power_prevent_sleep"},
		{"settings_appearance", ui.RoleSlider, "settings_message_text_size"},
		{"settings_shortcuts", ui.RoleButton, "menu_new_conversation"},
		{"settings_dictation", ui.RoleMenuButton, "dictation_microphone_label"},
		{"settings_teams", ui.RoleRadio, "teams_groups"},
		{"settings_connectors", ui.RoleButton, "mcp_add"},
		{"settings_plugins", ui.RoleButton, "plugins_download"},
		{"settings_skills", ui.RoleButton, "skills_install"},
		{"settings_media", ui.RoleButton, "media_image_understanding"},
		{"settings_terminal", ui.RoleMenuButton, "terminal_shell"},
		{"settings_connections", ui.RoleButton, "connections_connect_phone"},
		{"settings_search", ui.RoleMenuButton, "search_default_driver"},
		{"hooks_settings", ui.RoleButton, "hooks_add"},
		{"settings_runtime", ui.RoleMenuButton, "runtime_python_index"},
		{"settings_browser", ui.RoleSwitch, "browser_external_enabled"},
		{"settings_computer", ui.RoleSwitch, "computer_enabled"},
		{"settings_permissions", ui.RoleButton, "standing_approvals_add"},
		{"settings_backup", ui.RoleSwitch, "backup_schedule_enabled"},
		{"settings_experimental", ui.RoleSwitch, "settings_sidebar_metrics"},
		{"settings_about", ui.RoleText, "settings_license"},
	}
	const mirror = "https://mirror.example.invalid/simple"
	for pass := range 2 {
		grants := make(map[string]string)
		for _, p := range pages {
			open(p.section)
			entry := control(p.role, p.key)
			switch p.section {
			case "settings_general":
				menu(control(ui.RoleMenuButton, "settings_language"), "settings_language_english")
				notify := control(ui.RoleSwitch, "settings_notify_system")
				w.Click(notify)
				w.Await("notification preference reached the window", func() bool {
					row, ok := w.Tester.AccessByRole(ui.RoleSwitch, notify.Name)
					return ok && row.Checked != notify.Checked && w.Preferences.Data.Notifications[0] == row.Checked
				})
			case "settings_appearance":
				mode := []string{"appearance_dark", "appearance_light"}[pass]
				w.Click(control(ui.RoleRadio, mode))
				w.Await(mode, func() bool {
					row, ok := w.Tester.AccessByRole(ui.RoleRadio, label(mode))
					return ok && row.Checked && w.Preferences.Data.Appearance.Mode == []string{"dark", "light"}[pass]
				})
			case "settings_dictation":
				menu(entry, "dictation_microphone_default")
			case "settings_shortcuts":
				w.Click(entry)
				text("shortcut_record")
				w.Tester.Key(ui.Cmd, ui.KeyK)
				text("shortcut_conflict")
				w.Tester.Key(0, ui.KeyEscape)
				w.Await("cancel shortcut recording", func() bool { return !w.App.Settings.Keys.Recording() })
			case "settings_teams":
				awaitAssistantTaskControl(w, main, ui.RoleButton, demo.LiamName)
				w.Click(entry)
				w.Await("seeded group", func() bool { return w.Tester.HasText(demo.DesignTeamName) })
				w.Click(control(ui.RoleRadio, "teams_roles"))
			case "settings_connectors":
				text("connector_empty")
				w.Click(entry)
				text("mcp_transport")
				if input := awaitAssistantTaskControl(w, w.Bounds, ui.RoleTextField, label("settings_name")); input.Value == "demo-server" {
					t.Fatal("cancelled connector draft survived reopening")
				}
				typeDraft("settings_name", "demo-server")
				w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleRadio, label("plugins_http")))
				typeDraft("mcp_url", "https://demo.example.invalid/mcp")
				w.Tester.Key(0, ui.KeyEscape)
				text("connector_empty")
			case "settings_plugins":
				text("plugins_empty")
				form(entry, "plugins_path", "demo/plugin")
			case "settings_skills":
				awaitAssistantTaskControl(w, main, ui.RoleButton, "Python")
				form(entry, "skills_subdirectory", "demo/skill")
			case "settings_media":
				w.Await("loaded AI capabilities", func() bool {
					a := w.App.Settings.AI
					return a != nil && len(a.Saved.Capabilities) > 0 && !a.Pending
				})
				w.Click(control(p.role, p.key))
				awaitAssistantTaskControl(w, w.Bounds, ui.RoleListItem, label("media_follow"))
				checkDemoRefresh(t, w)
				awaitAssistantTaskControl(w, w.Bounds, ui.RoleListItem, label("media_follow"))
				w.Tester.Key(0, ui.KeyEscape)
			case "settings_connections":
				form(control(ui.RoleButton, "connections_add_executor"), "host_pairing_mode", "123")
			case "settings_terminal":
				control(ui.RoleSlider, "settings_font_size")
				paste := control(ui.RoleSwitch, "settings_paste_protection")
				w.Click(paste)
				w.Await("terminal preference reached the window", func() bool {
					row, ok := w.Tester.AccessByRole(ui.RoleSwitch, paste.Name)
					return ok && row.Checked != paste.Checked && row.Checked == w.Preferences.Data.Terminal.PasteProtection
				})
				form(control(ui.RoleButton, "settings_add"), "terminal_variable", "DEMO_SETTING")
			case "settings_search":
				awaitAssistantTaskControl(w, main, ui.RoleSwitch, "Exa")
				before := w.App.Settings.Search
				if pass == 1 && before.DefaultDriver != "model" {
					t.Fatal("search driver was lost after leaving settings")
				}
				driver := []string{"model", "auto"}[pass]
				choose(control(p.role, p.key), "search_driver_"+driver)
				w.Await("saved search driver "+driver, func() bool {
					m := w.App.Settings.Search
					fallback, ok := w.Tester.AccessByRole(ui.RoleSwitch, label("search_fallback"))
					return ok && m.Revision > before.Revision && !m.Pending && !m.Loading && m.DefaultDriver == driver && fallback.Disabled == (driver == "model")
				})
			case "settings_runtime":
				if pass == 0 {
					choose(entry, "runtime_python_custom")
					typeDraft("runtime_python_custom_url", mirror)
					w.Tester.Key(0, ui.KeyEnter)
				}
				w.Await("saved Python index", func() bool {
					py := w.App.Settings.Python
					field, ok := w.Tester.AccessByRole(ui.RoleTextField, label("runtime_python_custom_url"))
					return ok && !field.Disabled && !py.Pending && py.Saved.Custom == mirror && field.Value == mirror
				})
			case "settings_backup":
				w.Click(control(ui.RoleButton, "backup_configure"))
				awaitAssistantTaskControl(w, w.Bounds, ui.RoleTextField, label("backup_passphrase"))
				w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleRadio, label("backup_s3")))
				typeDraft("backup_bucket", "demo-backup")
				cancel("backup_bucket")
			case "hooks_settings":
				text("hooks_empty")
				w.Click(entry)
				text("hooks_command")
				typeDraft("hooks_name", "Demo hook")
				w.Tester.Key(0, ui.KeyEscape)
				text("hooks_empty")
			case "settings_browser":
				w.Click(entry)
				w.Await("saved external browser preference", func() bool {
					field := w.App.Settings.Browser.ExternalEnabled
					row, ok := w.Tester.AccessByRole(p.role, label(p.key))
					return ok && !row.Disabled && !field.Pending && field.Saved != entry.Checked && row.Checked == field.Saved
				})
			case "settings_computer":
				w.Await("computer settings loaded", func() bool {
					m := w.App.Settings.Computer
					return m.Loaded && !m.Checking && m.Enabled.Saved && len(m.Permissions) == 2
				})
				computer := w.App.Settings.Computer
				if !computer.Available {
					text("computer_helper_unavailable")
				}
				for _, permission := range computer.Permissions {
					grants[permission.Resource] = permission.Status
				}
				statuses := []string{"permission_not_needed"}
				if runtime.GOOS == "darwin" {
					statuses = []string{"permission_required", "permission_granted", "permission_unknown"}
				}
				for _, resource := range []string{"permission_accessibility", "permission_screen"} {
					status := grants[resource]
					if !slices.Contains(statuses, status) {
						t.Fatalf("unexpected %s status %q", resource, status)
					}
					text(resource)
					text(status)
				}
			case "settings_permissions":
				w.Await("loaded standing approvals and host permissions", func() bool {
					m := w.App.Settings
					if !m.StandingApprovals.Loaded || m.StandingApprovals.Loading || m.PermissionActions == nil || m.Busy["permissions"] {
						return false
					}
					host := make(map[string]string)
					for _, row := range m.PermissionActions.HostPermissions {
						host[row.Resource] = row.Status
					}
					for resource, status := range grants {
						if host[resource] != status {
							return false
						}
					}
					return len(grants) == 2
				})
				for _, permission := range w.App.Settings.PermissionActions.HostPermissions {
					text(permission.Resource)
					text(permission.Status)
				}
				text("standing_approvals_empty")
				// Host rows above the action move it as permissions arrive.
				w.Click(control(p.role, p.key))
				text("standing_approvals_add_title")
				typeDraft("standing_approvals_module", "demo.module")
				w.Tester.Key(0, ui.KeyEscape)
			case "settings_experimental":
				text("settings_ram")
				w.Click(entry)
				w.Await("sidebar metrics changed", func() bool {
					row, ok := w.Tester.AccessByRole(p.role, label(p.key))
					return ok && row.Checked != entry.Checked && w.Preferences.Data.SidebarMetrics == row.Checked
				})
			case "settings_about":
				text("settings_build")
				w.Await("version and license", func() bool {
					version := w.App.Settings.Version
					return version != "" && w.Tester.HasText(version) && w.Tester.HasText("Apache-2.0")
				})
			}
			checkDemoRefresh(t, w)
			control(p.role, p.key)
			t.Logf("settings pass %d: %s", pass+1, p.section)
		}
	}
}
