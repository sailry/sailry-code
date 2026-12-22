package codedesktop_test

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop/internal/demoi18n"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

func checkDemoWorkspaces(w *support.Window, label func(string) string, demo demoi18n.Catalog) {
	w.T.Helper()
	rail := func(key string) {
		w.T.Helper()
		w.Click(awaitAssistantTaskControl(w, func() ui.Rect {
			b := w.Bounds()
			b.W = native.RailWidth
			return b
		}, ui.RoleButton, label(key)))
	}
	click := func(role ui.AccessRole, name string) {
		w.T.Helper()
		w.Click(awaitAssistantTaskControl(w, w.Bounds, role, name))
	}
	// Both projects have the same relative path. Check the loaded document, not
	// just a project name that could also appear in the sidebar.
	const readme = "README.md"
	readmeMatches := func(want string) bool {
		project := w.App.Hooks.WorkspaceProject()
		if w.App.Page != native.FilesPage || project == nil || project.Files.File() != readme || !project.FileLoaded(readme) {
			return false
		}
		text, dirty := project.FileDraft(readme)
		return !dirty && text == want
	}
	rail("projects")
	click(ui.RoleButton, demo.ChatTitle)
	w.Await("Harbor conversation", func() bool { return w.Tester.HasText(demo.ChatTurn1User) })
	rail("files")
	click(ui.RoleTreeItem, readme)
	w.Await("Harbor README", func() bool {
		return readmeMatches(demo.HarborReadme) && w.Tester.HasText(demo.HarborName)
	})
	harbor := w.App.Hooks.WorkspaceProject().ID
	for _, target := range []struct {
		session, readme string
		harbor          bool
	}{
		{demo.T2Title, demo.BeaconReadme, false},
		{demo.ChatTitle, demo.HarborReadme, true},
	} {
		rail("projects")
		// Project sessions truncate long titles in the sidebar. Match the
		// displayed prefix there, then verify the exact file and project below.
		var session ui.AccessInfo
		w.Await("project session "+target.session, func() bool {
			main, _ := assistantColumnsWithLabels(w, label)
			for _, row := range w.Tester.AccessAll() {
				if row.Role != ui.RoleButton || row.Disabled || row.Offscreen || !inAssistantColumn(assistantSidebar(main), row.Bounds) {
					continue
				}
				prefix, clipped := strings.CutSuffix(row.Name, "…")
				if row.Name == target.session || clipped && prefix != "" && strings.HasPrefix(target.session, prefix) {
					session = row
					return true
				}
			}
			return false
		})
		w.Click(session)
		rail("files")
		click(ui.RoleTreeItem, readme)
		click(ui.RoleRadio, label("content_source"))
		w.Await("README after switching to "+target.session, func() bool { return readmeMatches(target.readme) })
		checkDemoRefresh(w.T, w)
		if !readmeMatches(target.readme) || (w.App.Hooks.WorkspaceProject().ID == harbor) != target.harbor {
			w.T.Fatalf("wrong worktree after switching to %q", target.session)
		}
	}
	rail("git")
	click(ui.RoleTreeItem, "ratelimit.go")
	w.Await("Harbor working tree diff", func() bool {
		project := w.App.Hooks.WorkspaceProject()
		if w.App.Page != native.GitPage || project == nil || project.ID != harbor || project.Git.Change() != "internal/middleware/ratelimit.go" {
			return false
		}
		for _, entry := range w.Tester.AccessAll() {
			if !entry.Offscreen && strings.Contains(entry.Value, "Retry-After") {
				return true
			}
		}
		return false
	})
	checkDemoRefresh(w.T, w)
	for _, form := range []struct{ page, empty, add, title, cancel string }{
		{"scheduled_tasks_title", "scheduled_tasks_empty", "scheduled_tasks_create", "scheduled_tasks_name", "scheduled_tasks_cancel"},
		{"reminders_page_title", "reminders_empty", "reminders_create", "reminders_title", "reminders_cancel"},
	} {
		rail(form.page)
		w.Await(form.empty, func() bool { return w.Tester.HasText(label(form.empty)) })
		click(ui.RoleButton, label(form.add))
		click(ui.RoleTextField, label(form.title))
		w.Tester.Type("Demo draft")
		w.Await(form.title, func() bool {
			field, found := w.Tester.AccessByRole(ui.RoleTextField, label(form.title))
			return found && field.Value == "Demo draft"
		})
		if form.page == "scheduled_tasks_title" {
			click(ui.RoleRadio, label("scheduled_tasks_weekly"))
			click(ui.RoleButton, label("scheduled_tasks_weekday_1"))
		}
		checkDemoRefresh(w.T, w)
		if field, ok := w.Tester.AccessByRole(ui.RoleTextField, label(form.title)); !ok || field.Value != "Demo draft" {
			w.T.Fatalf("refresh lost the %s draft", form.page)
		}
		if form.page == "scheduled_tasks_title" {
			weekly, ok := w.Tester.AccessByRole(ui.RoleRadio, label("scheduled_tasks_weekly"))
			monday, mon := w.Tester.AccessByRole(ui.RoleButton, label("scheduled_tasks_weekday_1"))
			tuesday, tue := w.Tester.AccessByRole(ui.RoleButton, label("scheduled_tasks_weekday_2"))
			if !ok || !weekly.Checked || !mon || monday.Selected || !tue || !tuesday.Selected {
				w.T.Fatal("refresh did not retain the edited weekly schedule")
			}
		}
		dismiss := func() {
			click(ui.RoleButton, label(form.cancel))
			w.Await("dismiss "+form.page, func() bool {
				_, open := w.Tester.AccessByRole(ui.RoleTextField, label(form.title))
				return !open && w.Tester.HasText(label(form.empty))
			})
		}
		dismiss()
		click(ui.RoleButton, label(form.add))
		if field := awaitAssistantTaskControl(w, w.Bounds, ui.RoleTextField, label(form.title)); field.Value != "" {
			w.T.Fatalf("cancelled %s draft survived reopening: %q", form.page, field.Value)
		}
		if form.page == "scheduled_tasks_title" {
			once, ok := w.Tester.AccessByRole(ui.RoleRadio, label("scheduled_tasks_once"))
			if !ok || !once.Checked {
				w.T.Fatal("cancelled schedule survived reopening")
			}
		}
		dismiss()
	}
	rail("features_all")
	w.Await("feature menu", func() bool { return w.Tester.HasText(label("feature_unpin")) })
	w.Tester.Key(0, ui.KeyEscape)
	rail("search")
	click(ui.RoleTextField, label("search"))
	w.Tester.Type("SSH")
	w.Await("SSH command in filtered search results", func() bool {
		field, ok := w.Tester.AccessByRole(ui.RoleTextField, label("search"))
		if !ok || field.Value != "SSH" || !w.Tester.HasText("SSH") {
			return false
		}
		// The rail has its own SSH button even when the search returns nothing.
		for _, panel := range w.Tester.AccessAll() {
			if panel.Name != label("search") || panel.Role == ui.RoleTextField || panel.Role == ui.RoleButton || panel.Offscreen || !inAssistantColumn(panel.Bounds, field.Bounds) {
				continue
			}
			result, found := assistantColumnControl(w, panel.Bounds, ui.RoleButton, label("ssh"))
			_, unfiltered := assistantColumnControl(w, panel.Bounds, ui.RoleButton, label("projects"))
			return found && !result.Disabled && !unfiltered
		}
		return false
	})
	w.Tester.Key(0, ui.KeyEscape) // Clear the query.
	w.Tester.Key(0, ui.KeyEscape) // Close the command dialog.

	profileMenu := func(name, action string) {
		w.T.Helper()
		// A connected database also has a tab with the same name in the header.
		row := awaitAssistantTaskControl(w, func() ui.Rect {
			return ui.Rect{X: native.RailWidth, Y: native.HeaderHeight, W: w.App.NavWidth, H: w.Bounds().H - native.HeaderHeight}
		}, ui.RoleButton, name)
		w.RightClickAt(row.Bounds.Center())
		if err := w.Tester.ChooseMenuItem(label(action)); err != nil {
			w.T.Fatal(err)
		}
	}
	// Opening a table uses the read-only browser, not the SQL editor. Hide the
	// catalog to fit all five columns, then restore it before disconnecting.
	rail("code_databases")
	profileMenu(demo.DatabaseName, "db_sidebar_open")
	click(ui.RoleTreeItem, "main")
	click(ui.RoleTreeItem, "endpoint_latency")
	click(ui.RoleButton, label("db_tables_panel"))
	for _, value := range []string{"POST /bookings", "GET /bookings/:id", "POST /seats/reserve", "GET /healthz", "600"} {
		w.Await("endpoint_latency result "+value, func() bool { return w.Tester.HasText(value) })
	}
	// Notifications between press and release must keep the header target alive.
	toggle := awaitAssistantTaskControl(w, w.Bounds, ui.RoleButton, label("db_tables_panel"))
	point := toggle.Bounds.Center()
	w.Tester.Press(point, 0)
	w.Tester.Frame()
	checkDemoRefresh(w.T, w)
	w.Tester.Release(point)
	w.Tester.Frame()
	w.Await("catalog toggle after notifications", func() bool {
		item, ok := w.Tester.AccessByRole(ui.RoleTreeItem, "endpoint_latency")
		return ok && !item.Offscreen
	})
	profileMenu(demo.DatabaseName, "db_sidebar_disconnect")
	w.Await("database disconnected", func() bool {
		return w.Tester.HasText(label("db_workspace_empty")) && !w.Tester.HasText("POST /bookings") && !w.Tester.HasText("endpoint_latency")
	})

	// Edit opens the saved profile locally. Never activate the SSH connection.
	rail("ssh")
	profileMenu(demo.SshName, "ssh_sidebar_edit")
	cancel := awaitAssistantTaskControl(w, w.Bounds, ui.RoleButton, label("settings_cancel"))
	for _, field := range []struct{ key, value string }{
		{"ssh_host", "staging-bastion.example.invalid"}, {"ssh_port", "22"}, {"ssh_username", "deploy"},
	} {
		input, ok := w.Tester.AccessByRole(ui.RoleTextField, label(field.key))
		if !ok || input.Value != field.value {
			w.T.Fatalf("SSH profile %s = %q, want %q", field.key, input.Value, field.value)
		}
	}
	click(ui.RoleTextField, label("ssh_host"))
	w.Tester.Key(ui.Cmd, ui.KeyA)
	w.Tester.Type("draft.example.invalid")
	w.Await("edited SSH host", func() bool {
		field, ok := w.Tester.AccessByRole(ui.RoleTextField, label("ssh_host"))
		return ok && field.Value == "draft.example.invalid"
	})
	dismissSSH := func(button ui.AccessInfo) {
		w.Click(button)
		w.Await("dismiss SSH editor", func() bool {
			_, open := w.Tester.AccessByRole(ui.RoleTextField, label("ssh_host"))
			return !open
		})
	}
	dismissSSH(cancel)
	profileMenu(demo.SshName, "ssh_sidebar_edit")
	if host := awaitAssistantTaskControl(w, w.Bounds, ui.RoleTextField, label("ssh_host")); host.Value != "staging-bastion.example.invalid" {
		w.T.Fatalf("cancelled SSH host survived reopening: %q", host.Value)
	}
	dismissSSH(awaitAssistantTaskControl(w, w.Bounds, ui.RoleButton, label("settings_cancel")))
}
