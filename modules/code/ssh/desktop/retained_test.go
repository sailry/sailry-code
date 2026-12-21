package desktop

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestSSHInitialProjectionBeforeMount(t *testing.T) {
	p := newSSHPage(t.Context(), view.Services{Connected: func() bool { return false }}, nil, newSSHSidebar())
	defer p.close()
	if p.signals == nil || !p.signals.locked.Peek() || !p.signals.dialog.Peek().locked {
		t.Fatal("disconnected page was not initialized before mount")
	}
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, i18n.New(Locales))
		theme.Apply(c, "", theme.Light)
		p.render(c)
	}, 800, 600)
	defer tt.Close()
	tt.Frame()
	if len(tt.OwnedWrites()) != 0 || len(tt.StoreWrites()) != 0 {
		t.Fatalf("mount writes: %v %v", tt.OwnedWrites(), tt.StoreWrites())
	}
}

func TestSSHRetainsTerminalAndPathDuringTransfer(t *testing.T) {
	var mounts, renders, releases int
	var window *ui.Context
	var refresh func()
	services := view.Services{
		Async: func(f func()) bool { refresh = f; return true },
		Prepare: func(cmd protocol.Command) protocol.Request {
			return protocol.Request{ID: protocol.NewRequestID(), Command: cmd}
		},
		Execute: func(context.Context, protocol.Request) (protocol.Output, error) {
			dir := protocol.SshDirectory{Path: "/home", Entries: []protocol.FileEntry{{Name: "progress.dat"}}}
			return protocol.Output{Kind: "ssh_outcome", Data: protocol.SshOutcome{Kind: "directory", Data: dir}}, nil
		},
		Post: func(f func(*ui.Context)) bool { f(window); return true },
		MountTerminal: func(protocol.TerminalID, func(view.TerminalInfo) bool) view.Terminal {
			mounts++
			return view.Terminal{
				Render: func(*ui.Context) { renders++; ui.Text("embedded terminal") },
				Close:  func() { releases++ },
			}
		},
	}
	p := newSSHPage(t.Context(), services, nil, newSSHSidebar())
	defer p.close()
	var slotChanges int
	p.notifySlots = func() { slotChanges++ }
	profile := protocol.SshProfile{ID: protocol.SshID{1}, Name: "Fixture"}
	p.profiles = []protocol.SshProfile{profile}
	p.activeTerminal = protocol.TerminalID{2}
	p.terminals = []protocol.TerminalInfo{{ID: p.activeTerminal, Ssh: &profile.ID}}
	p.loaded, p.sftpOpen = true, true
	b := newSFTPBrowser(profile)
	b.entries = []protocol.FileEntry{{Name: "first.txt"}}
	b.path = "/home"
	b.advanceRevision()
	p.browsers[profile.ID] = b
	p.publish()
	cat := i18n.New(Locales)
	tester := ui.NewTester(func() {
		window = ui.Current()
		i18n.Bind(window, cat)
		theme.Apply(window, "", theme.Light)
		p.render(window)
	}, 900, 720)
	defer tester.Close()
	tester.Frame()
	if !tester.HasText("first.txt") || !tester.HasText("embedded terminal") {
		t.Fatalf("missing terminal or file: %q", tester.Texts())
	}
	if err := tester.Click(i18n.T(window, "settings_edit")); err != nil {
		t.Fatal(err)
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("/draft")
	job := transferSnapshot{ID: protocol.RequestID{1}, Profile: profile.ID, Source: "progress.dat", HasProgress: true, Size: 100}
	for _, copied := range []uint64{5, 44, 90} {
		job.Copied = copied
		p.post(func(c *ui.Context) { p.onTransfersChanged(c, []transferSnapshot{job}) })
		tester.Frame()
		input, ok := tester.AccessByRole(ui.RoleTextField, i18n.T(window, "ssh_remote_path"))
		if !ok || !input.Focused || input.Value != "/draft" || !tester.HasText(job.Source) {
			t.Fatalf("lost draft or progress: %+v, %q", input, tester.Texts())
		}
	}
	job.Stage = sshTransferDone
	p.post(func(c *ui.Context) { p.onTransfersChanged(c, []transferSnapshot{job}) })
	tester.Frame()
	if refresh == nil || !b.pending {
		t.Fatal("completed transfer did not request a directory refresh")
	}
	tester.Type("-during")
	refresh()
	tester.Frame()
	tester.Type("-after")
	tester.Frame()
	input, ok := tester.AccessByRole(ui.RoleTextField, i18n.T(window, "ssh_remote_path"))
	if !ok || !input.Focused || input.Value != "/draft-during-after" || !b.editing || b.pending || len(b.entries) != 1 || b.entries[0].Name != "progress.dat" {
		t.Fatalf("directory refresh replaced the editor or missed the new file: input=%+v entries=%v", input, b.entries)
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if b.editing || !tester.HasText("home") {
		t.Fatalf("Escape did not restore path: %q", tester.Texts())
	}
	p.post(func(*ui.Context) { b.entries = []protocol.FileEntry{{Name: "next.txt"}}; b.advanceRevision() })
	tester.Frame()
	if !tester.HasText("next.txt") || tester.HasText("first.txt") {
		t.Fatalf("stale directory: %q", tester.Texts())
	}
	if mounts != 1 || renders != 1 || releases != 0 {
		t.Fatalf("terminal mounts=%d renders=%d closes=%d", mounts, renders, releases)
	}
	if slotChanges != 1 {
		t.Fatalf("progress or directory changed shell slots: notifications=%d, want 1", slotChanges)
	}
	p.setVisible(false)
	if releases != 1 {
		t.Fatalf("terminal releases on hide=%d, want 1", releases)
	}
}
