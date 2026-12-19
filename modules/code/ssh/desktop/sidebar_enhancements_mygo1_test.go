//go:build mygo1

package desktop_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	protocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
	cryptossh "golang.org/x/crypto/ssh"
)

func TestCodeSSHFolderDialogCancelCloses(t *testing.T) {
	w := newCodeSSHWindow(t)
	w.openSSHPage()

	w.Click(w.control(ui.RoleMenuButton, sshText("ssh_sidebar_more")))
	w.Click(w.control(ui.RoleMenuItem, sshText("ssh_sidebar_new_folder")))
	w.Await("new folder dialog did not open", func() bool {
		return w.hasControl(ui.RoleTextField, sshText("ssh_sidebar_folder_name")) &&
			w.hasControl(ui.RoleButton, sshText("ssh_sidebar_cancel"))
	})

	w.Click(w.control(ui.RoleButton, sshText("ssh_sidebar_cancel")))
	w.Await("clicking cancel did not close the new folder dialog", func() bool {
		return !w.hasControl(ui.RoleTextField, sshText("ssh_sidebar_folder_name"))
	})
}

func TestCodeSSHRemoveSelectedLocalProfiles(t *testing.T) {
	w := newCodeSSHWindow(t)
	alpha := w.saveSSHProfile("Alpha Fixture", 1)
	beta := w.saveSSHProfile("Beta Fixture", 1)
	keep := w.saveSSHProfile("Keep Fixture", 1)
	w.openSSHPage()

	w.Click(w.control(ui.RoleButton, alpha.Name))
	b := w.control(ui.RoleButton, beta.Name).Bounds
	w.Tester.HoldModifiers(ui.Cmd)
	w.Tester.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	w.Tester.HoldModifiers(0)
	removeLabel := sshText("ssh_sidebar_delete")
	confirmText := strings.ReplaceAll(sshText("ssh_remove_selected_confirm"), "%{count}", "2")
	profileLabel := func(p protocol.SshProfile) string {
		return fmt.Sprintf("%s (%s@%s:%d)", p.Name, p.Username, p.Host, p.Port)
	}
	openRemoveSelected := func() {
		row := w.control(ui.RoleButton, beta.Name).Bounds
		w.Tester.RightClickAt(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
		if err := w.Tester.ChooseMenuItem(removeLabel); err != nil {
			t.Fatalf("choose %s: %v", removeLabel, err)
		}
	}
	openRemoveSelected()
	w.Await("bulk confirmation did not list exactly the two saved profiles", func() bool {
		all := strings.Join(w.Tester.Texts(), "\n")
		return strings.Contains(all, confirmText) && strings.Contains(all, profileLabel(alpha)) &&
			strings.Contains(all, profileLabel(beta)) && !strings.Contains(all, profileLabel(keep))
	})
	w.Click(w.control(ui.RoleButton, sshText("settings_cancel")))
	w.Await("cancel did not dismiss the bulk confirmation", func() bool { return !strings.Contains(strings.Join(w.Tester.Texts(), "\n"), confirmText) })
	before := support.Result[[]protocol.SshProfile](t, w.Do(protocol.Command{Kind: "list_ssh"}))
	want := map[protocol.SshID]uint64{alpha.ID: alpha.Revision, beta.ID: beta.Revision, keep.ID: keep.Revision}
	for _, profile := range before {
		if revision, ok := want[profile.ID]; !ok || revision != profile.Revision {
			t.Fatalf("cancel left an unexpected profile %s at revision %d", profile.ID, profile.Revision)
		}
		delete(want, profile.ID)
	}
	if len(want) != 0 {
		t.Fatalf("cancel deleted %d of the saved fixture profiles", len(want))
	}

	openRemoveSelected()
	w.Click(w.control(ui.RoleButton, sshText("settings_delete")))
	w.Await("only the unselected profile should remain in the sidebar", func() bool {
		return !w.hasControl(ui.RoleButton, alpha.Name) && !w.hasControl(ui.RoleButton, beta.Name) &&
			w.hasControl(ui.RoleButton, keep.Name)
	})
	if got := w.onlySSHProfile(); got.ID != keep.ID || got.Revision != keep.Revision {
		t.Fatalf("unselected profile changed: got %s at revision %d, want %s at %d", got.ID, got.Revision, keep.ID, keep.Revision)
	}

	b = w.control(ui.RoleButton, keep.Name).Bounds
	w.Tester.RightClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	if err := w.Tester.ChooseMenuItem(sshText("ssh_sidebar_delete")); err != nil {
		t.Fatal(err)
	}
	singleText := strings.ReplaceAll(sshText("ssh_remove_confirm"), "%{name}", keep.Name)
	w.Await("the existing single-profile menu did not open its confirmation", func() bool {
		return w.Tester.HasText(singleText)
	})
}

func TestCodeSSHRemoveSelectedHonorsConfirmedRevisions(t *testing.T) {
	w := newCodeSSHWindow(t)
	alpha := w.saveSSHProfile("Alpha Fixture", 1)
	beta := w.saveSSHProfile("Beta Fixture", 1)
	w.openSSHPage()
	alphaRow := w.control(ui.RoleButton, alpha.Name)
	betaRow := w.control(ui.RoleButton, beta.Name)
	w.Click(alphaRow)
	b := betaRow.Bounds
	w.Tester.HoldModifiers(ui.Cmd)
	w.Tester.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	w.Tester.HoldModifiers(0)
	w.Tester.RightClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	if err := w.Tester.ChooseMenuItem(sshText("ssh_sidebar_delete")); err != nil {
		t.Fatalf("choose batch remove: %v", err)
	}
	confirm := w.control(ui.RoleButton, sshText("settings_delete"))

	// Removals follow the visible row order, not the order in which we clicked.
	first, second := alpha, beta
	if betaRow.Bounds.Y < alphaRow.Bounds.Y {
		first, second = beta, alpha
	}
	first.Notes = "Edited after opening confirmation"
	updated := support.Result[protocol.SshProfile](t, w.Do(protocol.Command{Kind: "save_ssh", Data: protocol.CommandSaveSshPayload{
		Profile: first, ExpectedRevision: first.Revision,
	}}))
	w.Click(confirm)
	w.Await("stale confirmation did not report a revision conflict", func() bool {
		for _, text := range w.Tester.Texts() {
			if strings.HasPrefix(text, sshText("ssh_conflict")) {
				return true
			}
		}
		return false
	})
	profiles := support.Result[[]protocol.SshProfile](t, w.Do(protocol.Command{Kind: "list_ssh"}))
	want := map[protocol.SshID]uint64{updated.ID: updated.Revision, second.ID: second.Revision}
	for _, profile := range profiles {
		if revision, ok := want[profile.ID]; !ok || revision != profile.Revision {
			t.Fatalf("revision conflict left an unexpected profile %s at revision %d", profile.ID, profile.Revision)
		}
		delete(want, profile.ID)
	}
	if len(want) != 0 {
		t.Fatalf("stale confirmation removed %d profiles", len(want))
	}
}

func TestCodeSSHEmptySidebar(t *testing.T) {
	w := newCodeSSHWindow(t)
	w.openSSHPage()
	w.Await("expected only the empty server list hint", func() bool {
		return w.Tester.HasText(sshText("ssh_sidebar_empty")) && !w.Tester.HasText(sshText("ssh_sidebar_connected_empty"))
	})
}

func TestCodeSSHConnectedGroupNotesAndSearch(t *testing.T) {
	peer := newCodeSSHPeer(t)
	w := newCodeSSHWindow(t)
	first := w.saveSSHProfile("Alpha Server", peer.port)
	second := w.saveSSHProfile("Beta Server", peer.port)

	// Save notes on Alpha Server via protocol so we verify both persistence and UI rendering.
	first.Notes = "Production East Primary"
	first = support.Result[protocol.SshProfile](t, w.Do(protocol.Command{
		Kind: "save_ssh",
		Data: protocol.CommandSaveSshPayload{Profile: first, ExpectedRevision: first.Revision},
	}))
	first = support.Result[protocol.SshProfile](t, w.Do(protocol.Command{
		Kind: "trust_ssh",
		Data: protocol.CommandTrustSshPayload{Profile: first.ID, ExpectedRevision: first.Revision, Key: peer.key},
	}))

	w.openSSHPage()
	w.Await("connected group empty state and server notes did not render", func() bool {
		return w.Tester.HasText(sshText("ssh_sidebar_connected")) &&
			w.Tester.HasText(sshText("ssh_sidebar_connected_empty")) &&
			w.Tester.HasText("Production East Primary")
	})
	alphaRow := w.control(ui.RoleButton, first.Name)
	betaRow := w.control(ui.RoleButton, second.Name)
	if alphaRow.Bounds.H != betaRow.Bounds.H || alphaRow.Bounds.H > 32 {
		t.Fatalf("server row with notes should stay single-line: alpha.H=%.1f beta.H=%.1f", alphaRow.Bounds.H, betaRow.Bounds.H)
	}

	// Open connection to Alpha Server and verify it appears under Connected group.
	w.openSSHTerminal(first)
	w.Await("connected server did not replace empty connected hint", func() bool {
		return !w.Tester.HasText(sshText("ssh_sidebar_connected_empty")) &&
			w.Tester.HasText(first.Name)
	})

	// Toggle search bar from Servers group header and filter by note text.
	w.Click(w.control(ui.RoleButton, sshText("ssh_sidebar_search")))
	w.Await("search input did not open", func() bool {
		return w.hasControl(ui.RoleTextField, sshText("ssh_sidebar_search"))
	})
	w.Click(w.control(ui.RoleTextField, sshText("ssh_sidebar_search")))
	w.Tester.Type("East Primary")
	w.Await("search did not filter servers by notes", func() bool {
		return w.Tester.HasText(first.Name) && !w.Tester.HasText(second.Name)
	})
	w.Tester.Type(" unmatched")
	w.Await("a search miss should not imply disconnection", func() bool {
		return w.Tester.HasText(sshText("ssh_sidebar_search_empty")) && !w.Tester.HasText(sshText("ssh_sidebar_connected_empty"))
	})

	// Clear and collapse search by clicking the header search toggle again.
	w.Click(w.control(ui.RoleButton, sshText("ssh_sidebar_search")))
	w.Await("collapsing search did not restore all servers", func() bool {
		return !w.hasControl(ui.RoleTextField, sshText("ssh_sidebar_search")) &&
			w.Tester.HasText(second.Name)
	})
}

func TestCodeSSHImportCardDismissAndModalImport(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := cryptossh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sshDir, "id_ed25519"), pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := "# Staging API box\nHost staging-api\n  HostName 192.0.2.10\n  Port 2222\n  User ops\n"
	if err := os.WriteFile(filepath.Join(sshDir, "config"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	w := newCodeSSHWindow(t)
	w.openSSHPage()

	// Import reminder card should appear initially.
	w.Await("import reminder card did not appear", func() bool {
		return w.hasControl(ui.RoleButton, sshText("ssh_import_card_title"))
	})

	// Clicking the card opens the import modal, displays the scanned location and host (without extra note line).
	w.Click(w.control(ui.RoleButton, sshText("ssh_import_card_title")))
	w.Await("import modal did not display scanned location and host", func() bool {
		return w.Tester.HasText(sshText("ssh_import_title")) &&
			w.Tester.HasText(sshDir) &&
			w.Tester.HasText("staging-api") &&
			!w.Tester.HasText("Staging API box")
	})

	// Click import confirm button and verify profile is saved as private_key with notes.
	w.Click(w.control(ui.RoleButton, strings.ReplaceAll(sshText("ssh_import_confirm"), "%{count}", "1")))
	w.Await("imported SSH profile did not appear in sidebar", func() bool {
		return !w.Tester.HasText(sshText("ssh_import_title")) &&
			w.Tester.HasText("staging-api")
	})

	profiles := support.Result[[]protocol.SshProfile](t, w.Do(protocol.Command{Kind: "list_ssh"}))
	if len(profiles) != 1 {
		t.Fatalf("len(profiles) = %d, want 1", len(profiles))
	}
	got := profiles[0]
	if got.Name != "staging-api" || got.Notes != "Staging API box" || got.Host != "192.0.2.10" ||
		got.Port != 2222 || got.Username != "ops" || got.Authentication != "private_key" || got.HostKey != nil {
		t.Fatalf("unexpected imported SSH profile: %+v", got)
	}

	// Dismiss the import reminder card and verify it stays hidden without reopening the modal.
	w.Click(w.control(ui.RoleButton, support.Label("close")))
	w.Await("dismissing import card did not hide it", func() bool {
		return !w.hasControl(ui.RoleButton, sshText("ssh_import_card_title")) &&
			!w.Tester.HasText(sshText("ssh_import_title"))
	})
}

func TestCodeSSHImportModalEmptyStateOpensManualEditor(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	sshDir := filepath.Join(home, ".ssh")

	w := newCodeSSHWindow(t)
	w.openSSHPage()

	w.Click(w.control(ui.RoleButton, sshText("ssh_import_card_title")))
	w.Await("empty import modal did not render location and manual-new CTA", func() bool {
		return w.Tester.HasText(sshText("ssh_import_title")) &&
			w.Tester.HasText(sshDir) &&
			w.Tester.HasText(sshText("ssh_import_empty")) &&
			w.hasControl(ui.RoleButton, sshText("ssh_import_manual_new"))
	})

	w.Click(w.control(ui.RoleButton, sshText("ssh_import_manual_new")))
	w.Await("manual-new button did not open the connection editor", func() bool {
		return !w.Tester.HasText(sshText("ssh_import_title")) &&
			w.hasControl(ui.RoleTextField, sshText("ssh_host"))
	})
}
