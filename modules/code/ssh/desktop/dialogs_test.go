package desktop

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestSSHRemoveSelectedConfirmationScroll(t *testing.T) {
	p := &sshPage{connected: true}
	var ids []protocol.SshID
	for i := byte(1); i <= 30; i++ {
		id := protocol.SshID{i}
		ids = append(ids, id)
		p.profiles = append(p.profiles, protocol.SshProfile{
			ID: id, Revision: 1, Name: fmt.Sprintf("Saved fixture %02d", i), Host: "example.invalid", Port: 22, Username: "fixture",
		})
	}
	cat := i18n.New(Locales)
	tester := ui.NewTesterWith(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		if p.confirmation == nil {
			p.promptRemoveSelected(c, ids)
		}
		p.renderConfirmDialog(c, p.confirmation)
	}, 640, 390, ui.TesterOptions{})
	tester.SetLocale("en")
	tester.Frame()
	first, ok := tester.AccessByRole(ui.RoleText, "Saved fixture 01 (fixture@example.invalid:22)")
	if !ok || first.Offscreen {
		t.Fatal("the first entry is not visible")
	}
	last := "Saved fixture 30 (fixture@example.invalid:22)"
	if item, ok := tester.AccessByRole(ui.RoleText, last); ok && !item.Offscreen {
		t.Fatal("the long list should begin at the first entry and require scrolling to the last")
	}
	b := first.Bounds
	tester.Scroll(b.X+b.W/2, b.Y+b.H/2, 0, 2000)
	tester.Frame()
	if item, ok := tester.AccessByRole(ui.RoleText, last); !ok || item.Offscreen {
		t.Fatal("scrolling did not reveal the final entry")
	}
	for _, key := range []string{"settings_cancel", "settings_delete"} {
		if button, ok := tester.AccessByRole(ui.RoleButton, cat.In("en", key)); !ok || button.Offscreen {
			t.Fatalf("%s button should stay visible when scrolling the list", key)
		}
	}
}

func TestSSHEditorDisablesProjectSharingWithoutProjects(t *testing.T) {
	cat := i18n.New(Locales)
	p := newSSHPage(t.Context(), view.Services{}, newTransferStore(), newSSHSidebar())
	defer p.close()
	ed := newConnectionEditor(nil, "")
	p.editor = ed

	tester := ui.NewTesterWith(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		p.renderEditorDialog(c, ed)
	}, 800, 1000, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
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
	tester.ClickAt(
		projectsInfo.Bounds.X+projectsInfo.Bounds.W/2,
		projectsInfo.Bounds.Y+projectsInfo.Bounds.H/2,
	)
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

	tester := ui.NewTesterWith(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		p.renderEditorDialog(c, ed)
	}, 800, 1000, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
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

	tester := ui.NewTesterWith(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		p.renderEditorDialog(c, ed)
	}, 800, 1000, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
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

	tester.ClickAt(
		projectsInfo.Bounds.X+projectsInfo.Bounds.W/2,
		projectsInfo.Bounds.Y+projectsInfo.Bounds.H/2,
	)
	tester.Frame()
	if ed.sharingScope != "projects" {
		t.Fatalf("sharingScope = %q, want projects", ed.sharingScope)
	}
	if !tester.HasText("Alpha") {
		t.Fatal("expected project checkbox for Alpha after selecting project sharing")
	}
}
