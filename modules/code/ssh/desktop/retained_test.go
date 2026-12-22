package desktop

import (
	"context"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestSSHClosedDialogsIgnoreConnectionChanges(t *testing.T) {
	p := newSSHPage(t.Context(), view.Services{}, newTransferStore(), newSSHSidebar())
	defer p.close()
	cat := i18n.New(Locales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		p.renderDialogs(c)
	}, 800, 960)
	defer tt.Close()
	defer checkSSHSignals(t, tt)
	tt.SetLocale("en")
	tt.Frame()
	before := len(tt.Remakes())
	for _, connected := range []bool{true, false, true} {
		p.connected = connected
		p.publish()
		tt.Frame()
	}
	for _, r := range tt.Remakes()[before:] {
		if r.Remade() && strings.Contains(r.At, "/ssh/desktop/dialogs_view.go:") {
			t.Fatalf("closed dialogs reacted to connection change: %+v", r)
		}
	}
	p.openEditor(nil, "")
	tt.Frame()
	if !tt.HasText(cat.In("en", "ssh_new")) {
		t.Fatalf("editor did not open: %v", tt.Texts())
	}
}

func checkSSHSignals(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for kind, sites := range map[string][]string{
		"untracked read": tt.Untracked(), "owned write": tt.OwnedWrites(),
		"store write": tt.StoreWrites(), "static effect": tt.StaticEffects(),
		"disposed memo": tt.DisposedMemos(),
	} {
		if len(sites) > 0 {
			t.Errorf("%s (%d), first at %s", kind, len(sites), sites[0])
		}
	}
}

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
	checkSSHSignals(t, tt)
}

func TestSSHFolderDialogRetainsDraftAcrossLocaleAndTheme(t *testing.T) {
	s := newSSHSidebar()
	cat := i18n.New(Locales)
	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		s.renderDialogs(c, sshSidebarCallbacks{})
	}, 800, 620)
	defer tt.Close()
	defer checkSSHSignals(t, tt)
	tt.SetLocale("en")
	s.openCreateFolder()
	tt.Frame()
	if err := tt.Click(cat.In("en", "ssh_sidebar_folder_name")); err != nil {
		t.Fatal(err)
	}
	tt.Type("Build")
	theme.Apply(c, "", theme.Dark)
	tt.Frame()
	tt.Type(" hosts")
	tt.SetLocale("zh-CN")
	input, ok := tt.AccessByRole(ui.RoleTextField, cat.In("zh-CN", "ssh_sidebar_folder_name"))
	if !ok || input.Value != "Build hosts" || !tt.HasText(cat.In("zh-CN", "ssh_sidebar_new_folder")) {
		t.Fatalf("input=%+v texts=%v", input, tt.Texts())
	}
	if err := tt.Click(cat.In("zh-CN", "ssh_sidebar_cancel")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.dialogOpen.Peek() || len(s.customFolders) != 0 {
		t.Fatal("cancel did not discard the draft")
	}
}

func TestSSHEditorKeepsInputAcrossThemeAndPublish(t *testing.T) {
	p := newSSHPage(t.Context(), view.Services{}, newTransferStore(), newSSHSidebar())
	defer p.close()
	p.connected = true
	p.openEditor(nil, "")
	cat := i18n.New(Locales)
	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		p.renderDialogs(c)
	}, 800, 960)
	defer tt.Close()
	defer checkSSHSignals(t, tt)
	tt.SetLocale("en")
	tt.Frame()
	label := cat.In("en", "settings_name")
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Type("Build")
	p.publish()
	theme.Apply(c, "", theme.Dark)
	tt.Frame()
	tt.Type(" host")
	tt.Frame()
	if input, ok := tt.AccessByRole(ui.RoleTextField, label); !ok || input.Value != "Build host" || p.editor.name != input.Value {
		t.Fatalf("draft lost focus or edits: %+v", input)
	}
}

func TestSSHRetainsTerminalAndPathDuringTransfer(t *testing.T) {
	var mounts, renders, releases, conversations, headers, bodies, closes int
	visible := ui.NewSignal(false)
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
		MountConversation: func(spec view.ConversationSpec) view.Conversation {
			if cfg := spec.Config(view.SessionConfig{}); cfg.Resource == nil || cfg.Resource.Data != (protocol.SshID{1}) {
				t.Fatal("wrong SSH profile")
			}
			conversations++
			return view.Conversation{Render: func(*ui.Context) { bodies++ }, Header: func(*ui.Context, string) { headers++ }, Close: func() { closes++ }}
		},
		MountTerminal: func(id protocol.TerminalID, _ func(view.TerminalInfo) bool) view.Terminal {
			if id != (protocol.TerminalID{2}) {
				t.Fatal("wrong terminal")
			}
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
		ui.Show(visible, func() {
			p.render(window)
			slots := p.slots()
			slots.DetailsHeader(window)
			slots.Details(window)
		})
	}, 900, 720)
	defer tester.Close()
	defer checkSSHSignals(t, tester)
	tester.SetLocale("en")
	visible.Set(true)
	tester.Frame()
	if !tester.HasText("first.txt") || !tester.HasText("embedded terminal") {
		t.Fatalf("missing terminal or file: %q", tester.Texts())
	}
	if err := tester.Click(cat.In("en", "settings_edit")); err != nil {
		t.Fatal(err)
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("/draft")
	job := transferSnapshot{ID: protocol.RequestID{1}, Profile: profile.ID, Source: "progress.dat", HasProgress: true, Size: 100}
	for _, copied := range []uint64{5, 44, 90} {
		job.Copied = copied
		p.post(func(c *ui.Context) { p.onTransfersChanged(c, []transferSnapshot{job}) })
		tester.Frame()
		input, ok := tester.AccessByRole(ui.RoleTextField, cat.In("en", "ssh_remote_path"))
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
	input, ok := tester.AccessByRole(ui.RoleTextField, cat.In("en", "ssh_remote_path"))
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
	hide := func() {
		p.setVisible(false)
		visible.Set(false)
		tester.Frame()
	}
	hide()
	p.post(func(*ui.Context) { b.entries = []protocol.FileEntry{{Name: "background.txt"}}; b.advanceRevision() })
	tester.Frame()
	if releases != 1 || closes != 1 || mounts != 1 || conversations != 1 || tester.HasText("embedded terminal") {
		t.Fatalf("hidden views: mounts=%d/%d releases=%d/%d", mounts, conversations, releases, closes)
	}
	tester.SetLocale("zh-CN")
	p.setVisible(true)
	visible.Set(true)
	tester.Frame()
	if _, ok := tester.AccessNamed(cat.In("zh-CN", "ssh_files_parent")); !ok {
		t.Fatalf("missing translated toolbar: %v", tester.Texts())
	}
	if mounts != 2 || renders != 2 || conversations != 2 || headers != 2 || bodies != 2 || !tester.HasText("embedded terminal") || !tester.HasText("background.txt") {
		t.Fatalf("remounted terminal=%d conversations=%d header=%d body=%d: %v", mounts, conversations, headers, bodies, tester.Texts())
	}
	hide()
	p.close()
	if releases != 2 || closes != 2 {
		t.Fatalf("releases=%d/%d", releases, closes)
	}
}

func TestSSHHeaderFollowsCurrentPage(t *testing.T) {
	services := view.Services{MountTerminal: func(protocol.TerminalID, func(view.TerminalInfo) bool) view.Terminal { return view.Terminal{} }}
	p := newSSHPage(t.Context(), services, nil, newSSHSidebar())
	defer p.close()
	other := newSSHPage(t.Context(), services, nil, newSSHSidebar())
	defer other.close()
	id := protocol.SshID{1}
	p.profiles = []protocol.SshProfile{{ID: id, Name: "First host"}}
	p.activeTerminal = protocol.TerminalID{1}
	p.terminals = []protocol.TerminalInfo{{ID: p.activeTerminal, Ssh: &id}}
	p.publish()
	slots := p.slots()
	if slots.HeaderKey == "" || slots.HeaderKey == other.slots().HeaderKey {
		t.Fatal("missing per-page header identity")
	}
	cat := i18n.New(Locales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Dynamic(func() {
			ui.Row().Children(func() { slots.Title(c); slots.Tabs(c); slots.Header(c) })
		})
	}, 800, 100)
	defer tt.Close()
	defer checkSSHSignals(t, tt)
	tt.SetLocale("en")
	check := func(label string, locked bool) {
		t.Helper()
		tt.Frame()
		button, ok := tt.AccessByRole(ui.RoleButton, cat.In("en", "ssh_sftp"))
		if !ok || button.Disabled != locked || !tt.HasText(label) || slots.HeaderKey != p.slots().HeaderKey {
			t.Fatalf("stale SSH header: found=%t disabled=%t want=%t texts=%v", ok, button.Disabled, locked, tt.Texts())
		}
	}
	check("First host", false)
	p.profiles = []protocol.SshProfile{{ID: id, Name: "Renamed host"}}
	p.connected = false
	p.publish()
	check("Renamed host", true)
	tt.SetLocale("zh-CN")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, cat.In("zh-CN", "ssh_sftp")); !ok {
		t.Fatalf("stale localized header: %v", tt.Texts())
	}
}
