package desktop

import (
	"net"
	"strings"
	"testing"

	myterminal "github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestRetainedTerminalAttachmentAndOverlays(t *testing.T) {
	const id = "fixture"
	state := &liveTerminal{reading: true}
	rt := &terminalRuntime{
		live: map[string]*liveTerminal{id: state}, focus: id,
		display: native.TerminalDisplay{PasteProtection: true},
	}
	pipe, peer := net.Pipe()
	defer peer.Close()
	terminal, err := myterminal.New(terminalOptions(pipe, rt.display))
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	mounts := 0
	tt := ui.NewTester(func() {
		mounts++
		c := ui.Current()
		i18n.Bind(c, testCatalog)
		theme.Apply(c, "", theme.Dark)
		rt.terminalPane(c, id)
	}, 720, 480)
	defer func() {
		tt.Close()
		if mounts != 1 || len(rt.views.byID) != 0 {
			t.Fatalf("mounts=%d, stale bindings=%d", mounts, len(rt.views.byID))
		}
	}()
	tt.SetLocale("en")
	tt.Frame()
	if rt.focus != id {
		t.Fatal("loader consumed pending focus")
	}
	if writes := tt.OwnedWrites(); len(writes) != 0 {
		t.Fatalf("terminal mount wrote signals during render: %v", writes)
	}
	self, other := protocol.NodeID{1}, protocol.NodeID{2}
	state.conn = &terminalConn{self: self, info: protocol.TerminalInfo{Owner: &self, Status: protocol.TerminalStatus{Kind: "running"}}}
	state.terminal, state.reading = terminal, false
	rt.publishTerminal(id)
	tt.Frame()
	if !tt.Focused("Terminal") || rt.focus != "" {
		t.Fatal("attached terminal did not receive focus")
	}
	idle := len(tt.Remakes())
	for range 3 {
		rt.publishTerminal(id)
		tt.Frame()
	}
	for _, r := range tt.Remakes()[idle:] {
		if r.Remade() && strings.Contains(r.At, "/terminal/desktop/") {
			t.Fatalf("unchanged terminal replaced UI: %+v", r)
		}
	}
	if writes := tt.OwnedWrites(); len(writes) != 0 {
		t.Fatalf("terminal focus wrote signals in an effect: %v", writes)
	}
	state.conn.info.Owner = &other
	rt.publishTerminal(id)
	tt.Frame()
	label := testCatalog.In("en", "terminal_take_control")
	if !tt.HasText(label) {
		t.Fatalf("missing take-control action: %q", tt.Texts())
	}
	state.conn.info.Owner = &self
	rt.publishTerminal(id)
	tt.Frame()
	if tt.HasText(label) || !tt.Focused("Terminal") {
		t.Fatal("control change replaced the focused grid")
	}
	if rt.holdTerminalPaste(id, transfer.TextData("single")) || !rt.holdTerminalPaste(id, transfer.TextData("first\nsecond")) {
		t.Fatal("incorrect paste protection")
	}
	tt.Frame()
	if !tt.HasText(testCatalog.In("en", "terminal_paste_confirm")) {
		t.Fatalf("missing paste confirmation: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if rt.paste != nil {
		t.Fatal("cancel kept the held clipboard snapshot")
	}
}

func TestTerminalPlacementTransfersGrid(t *testing.T) {
	const id = "moving"
	pipe, peer := net.Pipe()
	defer peer.Close()
	term, err := myterminal.New(terminalOptions(pipe, native.TerminalDisplay{}))
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	rt := &terminalRuntime{live: map[string]*liveTerminal{id: {terminal: term}}, focus: id}
	pane := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, testCatalog)
		theme.Apply(c, "", theme.Dark)
		rt.terminalView(c, id)
		ui.Show(pane.Get, func() { rt.terminalPane(c, id) })
	}, 720, 480)
	defer tt.Close()
	tt.Frame()
	v := rt.views.byID[id]
	if v == nil || !tt.Focused("Terminal") {
		t.Fatal("initial workspace grid did not acquire focus")
	}
	for _, count := range []int{1, 0, 1, 0} {
		pane.Set(count == 1)
		tt.Frame()
		rt.focus = id
		rt.publishTerminal(id)
		tt.Frame()
		if rt.views.byID[id] != v || v.refs != 1+count || v.panes.Peek() != count || !tt.Focused("Terminal") || rt.focus != "" {
			t.Fatalf("grid transfer failed: panes=%d refs=%d focus=%q", v.panes.Peek(), v.refs, rt.focus)
		}
		if writes := tt.OwnedWrites(); len(writes) != 0 {
			t.Fatalf("grid transfer wrote runtime state during render: %v", writes)
		}
	}
}

func TestEmbeddedTerminalFocusAfterAttachment(t *testing.T) {
	app := native.NewPreview(native.Assemble())
	rt := &terminalRuntime{host: native.TerminalRuntimeHost{App: app, Display: func() native.TerminalDisplay { return native.TerminalDisplay{} }}}
	pipe, peer := net.Pipe()
	defer peer.Close()
	terminal, err := myterminal.New(terminalOptions(pipe, rt.display))
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	mounted := &embeddedTerminal{id: protocol.TerminalID{1}, state: &liveTerminal{reading: true}}
	var focus string
	var other ui.Element
	mounts := 0
	tt := ui.NewTester(func() {
		c := ui.Current()
		app.View(c)
		other = ui.Button("Other")
		mounts++
		rt.drawEmbedded(c, mounted, false, &focus)
	}, 1280, 800)
	defer tt.Close()
	tt.Frame()
	focus = mounted.id.String()
	app.Notify()
	tt.Frame()
	if focus == "" {
		t.Fatal("pending focus consumed before the terminal attached")
	}
	mounted.state.reading, mounted.state.terminal = false, terminal
	mounted.changed()
	tt.Frame()
	for range 3 {
		other.Focus()
		tt.Frame()
		if !tt.Focused("Other") {
			t.Fatal("failed to move focus away from terminal")
		}
		focus = mounted.id.String()
		app.Notify()
		tt.Frame()
		if !tt.Focused("Terminal") || focus != "" || mounts != 1 {
			t.Fatal("mounted terminal did not consume a subsequent focus request")
		}
	}
}

func TestEmbeddedTerminalFailedAttachment(t *testing.T) {
	rt := &terminalRuntime{host: native.TerminalRuntimeHost{Display: func() native.TerminalDisplay { return native.TerminalDisplay{} }}}
	mounted := &embeddedTerminal{state: &liveTerminal{reading: true}}
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, testCatalog)
		theme.Apply(c, "", theme.Dark)
		var focus string
		rt.drawEmbedded(c, mounted, false, &focus)
	}, 720, 480)
	tt.SetLocale("en")
	tt.Frame()
	mounted.state.reading, mounted.state.failed = false, true
	mounted.changed()
	tt.Frame()
	if !tt.HasText(testCatalog.In("en", "unavailable")) {
		t.Errorf("failed attachment left the loader visible: %q", tt.Texts())
	}
	tt.Close()
	if mounted.changed != nil {
		t.Error("embedded view kept its UI callback after unmount")
	}
}
