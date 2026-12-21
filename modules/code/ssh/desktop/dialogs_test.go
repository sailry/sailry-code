package desktop

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestSSHRemoveSelectedConfirmationUsesSystemDialog(t *testing.T) {
	p := &sshPage{connected: true}
	var ids []protocol.SshID
	for i := byte(1); i <= 5; i++ {
		id := protocol.SshID{i}
		ids = append(ids, id)
		p.profiles = append(p.profiles, protocol.SshProfile{
			ID: id, Revision: 1, Name: fmt.Sprintf("Saved fixture %02d", i), Host: "example.invalid", Port: 22, Username: "fixture",
		})
	}
	cat := i18n.New(Locales)
	initialized := false
	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		if !initialized {
			initialized = true
			p.promptRemoveSelected(c, ids)
		}
		if p.confirmation != nil {
			p.renderConfirmDialog(c, p.confirmation)
		}
	}, 640, 390, ui.TesterOptions{})
	defer tester.Close()
	defer checkSSHSignals(t, tester)
	tester.SetLocale("en")
	tester.Frame()
	for _, lang := range []string{"zh-CN", "en"} {
		tester.SetLocale(lang)
		tester.Frame()
		if !strings.Contains(strings.Join(tester.Texts(), "\n"), cat.In(lang, "ssh_remove_selected_confirm", "count", len(ids))) {
			t.Fatal(tester.Texts())
		}
	}
	allText := strings.Join(tester.Texts(), "\n")
	for _, want := range []string{
		"Saved fixture 01 (fixture@example.invalid:22)",
		"Saved fixture 05 (fixture@example.invalid:22)",
	} {
		if !strings.Contains(allText, want) {
			t.Fatalf("system confirmation missing %q in %q", want, allText)
		}
	}
	for _, key := range []string{"settings_cancel", "settings_delete"} {
		if _, ok := tester.AccessByRole(ui.RoleButton, cat.In("en", key)); !ok {
			t.Fatalf("%s button missing from system confirmation", key)
		}
	}
	cancelBtn, _ := tester.AccessByRole(ui.RoleButton, cat.In("en", "settings_cancel"))
	tester.ClickAt(ui.Point{X: cancelBtn.Bounds.X + cancelBtn.Bounds.W/2, Y: cancelBtn.Bounds.Y + cancelBtn.Bounds.H/2})
	tester.Frame()
	if p.confirmation != nil {
		t.Fatal("clicking Cancel did not dismiss confirmation")
	}
}

func TestSSHEditorDisablesProjectSharingWithoutProjects(t *testing.T) {
	cat := i18n.New(Locales)
	p := newSSHPage(t.Context(), view.Services{}, newTransferStore(), newSSHSidebar())
	defer p.close()
	ed := newConnectionEditor(nil, "")
	p.editor = ed

	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		p.renderDialogs(c)
	}, 800, 1000, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	defer tester.Close()
	defer checkSSHSignals(t, tester)
	tester.SetLocale("en")
	tester.Frame()

	privateInfo, ok := tester.AccessByRole(ui.RoleRadio, cat.In("en", "ssh_sharing_private"))
	if !ok {
		t.Fatal("missing private sharing radio button")
	}
	if privateInfo.Disabled || !privateInfo.Checked {
		t.Fatalf("private radio disabled=%v checked=%v, want false/true", privateInfo.Disabled, privateInfo.Checked)
	}

	globalInfo, ok := tester.AccessByRole(ui.RoleRadio, cat.In("en", "ssh_sharing_global"))
	if !ok {
		t.Fatal("missing global sharing radio button")
	}
	if globalInfo.Disabled {
		t.Fatal("global radio should remain enabled when no projects exist")
	}

	projectsLabel := cat.In("en", "ssh_sharing_projects")
	projectsInfo, ok := tester.AccessByRole(ui.RoleRadio, projectsLabel)
	if !ok {
		t.Fatal("missing project sharing radio button")
	}
	if !projectsInfo.Disabled {
		t.Fatal("project sharing radio should be disabled when there are no projects")
	}
	if tester.HasText(cat.In("en", "ssh_sharing_empty")) {
		t.Fatal("unexpected no-projects empty hint text rendered")
	}

	// Clicking the disabled project-sharing radio must not select it.
	tester.ClickAt(ui.Point{X: projectsInfo.Bounds.X + projectsInfo.Bounds.W/2, Y: projectsInfo.Bounds.Y + projectsInfo.Bounds.H/2})
	tester.Frame()
	if ed.sharingScope != "private" {
		t.Fatalf("clicking disabled project sharing radio changed scope to %q, want private", ed.sharingScope)
	}
	if tester.HasText(cat.In("en", "ssh_sharing_empty")) {
		t.Fatal("unexpected no-projects empty hint text after clicking disabled radio")
	}
}

func TestSSHEditorProjectSharingDraftFallbackWithoutProjects(t *testing.T) {
	cat := i18n.New(Locales)
	p := newSSHPage(t.Context(), view.Services{}, newTransferStore(), newSSHSidebar())
	defer p.close()

	// A draft set to project-shared without any valid project must fall back to private.
	ed := newConnectionEditor(nil, "")
	ed.sharingScope = "projects"
	p.editor = ed

	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		p.renderDialogs(c)
	}, 800, 1000, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	defer tester.Close()
	defer checkSSHSignals(t, tester)
	tester.SetLocale("en")
	tester.Frame()

	if ed.sharingScope != "private" {
		t.Fatalf("draft sharingScope = %q, want private fallback", ed.sharingScope)
	}
	privateInfo, ok := tester.AccessByRole(ui.RoleRadio, cat.In("en", "ssh_sharing_private"))
	if !ok || !privateInfo.Checked {
		t.Fatalf("private radio ok=%v checked=%v, want true/true", ok, privateInfo.Checked)
	}
	projectsInfo, ok := tester.AccessByRole(ui.RoleRadio, cat.In("en", "ssh_sharing_projects"))
	if !ok || !projectsInfo.Disabled {
		t.Fatalf("project sharing radio ok=%v disabled=%v, want true/true", ok, projectsInfo.Disabled)
	}
	if tester.HasText(cat.In("en", "ssh_sharing_empty")) {
		t.Fatal("unexpected no-projects empty hint text rendered")
	}
}

func TestSSHEditorEnablesProjectSharingWhenProjectsExist(t *testing.T) {
	cat := i18n.New(Locales)
	p := newSSHPage(t.Context(), view.Services{}, newTransferStore(), newSSHSidebar())
	defer p.close()
	projID := protocol.ProjectID{1}
	p.projects = []protocol.Project{{ID: projID, Name: "Alpha"}}
	ed := newConnectionEditor(nil, "")
	p.editor = ed

	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		p.renderDialogs(c)
	}, 800, 1000, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	defer tester.Close()
	defer checkSSHSignals(t, tester)
	tester.SetLocale("en")
	tester.Frame()

	projectsLabel := cat.In("en", "ssh_sharing_projects")
	projectsInfo, ok := tester.AccessByRole(ui.RoleRadio, projectsLabel)
	if !ok {
		t.Fatal("missing project sharing radio button")
	}
	if projectsInfo.Disabled {
		t.Fatal("project sharing radio should be enabled when projects exist")
	}

	tester.ClickAt(ui.Point{X: projectsInfo.Bounds.X + projectsInfo.Bounds.W/2, Y: projectsInfo.Bounds.Y + projectsInfo.Bounds.H/2})
	tester.Frame()
	if ed.sharingScope != "projects" {
		t.Fatalf("sharingScope = %q, want projects", ed.sharingScope)
	}
	if !tester.HasText("Alpha") {
		t.Fatal("expected project checkbox for Alpha after selecting project sharing")
	}
}
