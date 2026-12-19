package codedesktop_test

import (
	"slices"
	"testing"

	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/features"
	databases "github.com/sailry/sailry-code/modules/code/databases/desktop"
	ssh "github.com/sailry/sailry-code/modules/code/ssh/desktop"
	assistant "github.com/sailry/sailry-code/modules/code/tasks/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	"github.com/sailry/sailry-harness/sdk/desktop/harness"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/settings"
)

func TestAssemblySelectsCodeAndBasePages(t *testing.T) {
	assembly := codedesktop.Assembly()
	if !assembly.EnableProjects {
		t.Fatal("Code assembly must enable Projects workspace via projects.Register")
	}
	if assembly.DefaultPage != native.ConversationPage {
		t.Fatalf("DefaultPage = %q, want %q", assembly.DefaultPage, native.ConversationPage)
	}
	var pages []native.Page
	botCount := 0
	botHideRail := false
	for _, page := range assembly.WorkspacePages {
		pages = append(pages, page.Page)
		if page.Page == assistant.PageID {
			botCount++
			botHideRail = page.HideRail
		}
	}
	if botCount != 1 {
		t.Fatalf("bot workspace page count = %d, want 1", botCount)
	}
	if !botHideRail {
		t.Fatal("Code assembly must embed Bots into the shared sidebar (HideRail == true)")
	}
	base := harness.Assembly()
	if slices.Contains(pages, "page:creative-space") {
		t.Fatal("Code must not register the canvas page")
	}
	for _, wantPage := range []native.Page{bot.PageID, databases.PageID, ssh.PageID, native.FilesPage, native.GitPage} {
		if !slices.Contains(pages, wantPage) {
			t.Fatalf("workspace pages %v missing %q", pages, wantPage)
		}
	}
	for _, page := range base.WorkspacePages {
		if !slices.Contains(pages, page.Page) {
			t.Fatalf("workspace pages %v missing Harness page %q", pages, page.Page)
		}
	}
	if len(assembly.MetricContributions) != len(base.MetricContributions) {
		t.Fatal("Code is missing Harness composer and provider metrics")
	}
	if assembly.HasPanelResource(native.Terminal) != features.Terminal || features.Terminal != slices.ContainsFunc(assembly.SettingsPages, func(page settings.NativePage) bool { return page.Section == settings.Terminal }) {
		t.Fatal("terminal actions or settings do not match the build")
	}
	if features.Terminal {
		app := native.NewPreview(assembly)
		app.OpenWorkspaceTerminal("project-shell", "Project shell")
		if app.ActiveTerminal() != "project-shell" {
			t.Fatal("Code did not open the terminal workspace pane")
		}
	}
	if assembly.ProviderUI == nil {
		t.Fatal("base provider contribution is absent")
	}
	if len(assembly.ExecutionSettings) != len(base.ExecutionSettings) {
		t.Fatal("Code added execution settings beyond those supplied by Harness")
	}
	if got := len(assembly.ProjectWorkflows); got != 3 {
		t.Fatalf("project workflows = %d, want Git, Worktrees and delivery checks", got)
	}
	catalog := i18n.New(assembly.Locales...)
	for _, language := range []string{"en", "zh-CN"} {
		keys := []string{"git_page", "ssh", "tasks_tab_tasks", "tasks_checks_title", "tasks_waiting", "bot_page_title"}
		if features.Terminal {
			keys = append(keys, "terminal_environment", "terminal_variable")
		}
		for _, key := range keys {
			if catalog.In(language, key) == key {
				t.Errorf("%s is not localized in %s", key, language)
			}
		}
	}
}

func TestUnassembledDesktopHasNoCodeContributions(t *testing.T) {
	empty := desktop.Assemble()
	if len(empty.WorkspacePages) != 0 || len(empty.SettingsPages) != 0 || len(empty.Locales) != 0 || empty.ProviderUI != nil || len(empty.ExecutionSettings) != 0 || empty.HasPanelResource(native.Terminal) || len(empty.ProjectWorkflows) != 0 {
		t.Fatalf("empty assembly contains implicit product contributions: %+v", empty)
	}
}
