package desktop

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestConnectedHostsListLocalFirstAndSkipOffline(t *testing.T) {
	local, peer, gone := protocol.NodeID{1}, protocol.NodeID{2}, protocol.NodeID{3}
	base := view.Services{
		Node: local,
		Nodes: func() []view.NodeInfo {
			return []view.NodeInfo{
				{ID: peer, Label: "studio", Connected: true},
				{ID: gone, Label: "laptop"},
				{ID: local, Label: "this mac", Local: true, Connected: true},
			}
		},
		NodeLabel: func(id protocol.NodeID) string {
			if id == peer {
				return "Studio"
			}
			return ""
		},
	}
	got := connectedHosts(base)
	if len(got) != 2 || got[0].Node != local || !got[0].Local || got[1].Node != peer || got[1].Label != "Studio" {
		t.Fatalf("hosts = %+v", got)
	}
	if only := connectedHosts(view.Services{Node: local}); len(only) != 1 || only[0].Node != local {
		t.Fatalf("a window without peers lists %+v", only)
	}
}

func TestHostServicesRouteCommandsAndMountsToThePeer(t *testing.T) {
	local, peer := protocol.NodeID{1}, protocol.NodeID{2}
	var prepared, executed []protocol.NodeID
	var mounted protocol.NodeID
	base := view.Services{
		Node:      local,
		Connected: func() bool { return true },
		Nodes: func() []view.NodeInfo {
			return []view.NodeInfo{{ID: local, Local: true, Connected: true}, {ID: peer, Connected: true}}
		},
		PrepareOn: func(n protocol.NodeID, cmd protocol.Command) (protocol.Request, error) {
			prepared = append(prepared, n)
			return protocol.Request{Command: cmd}, nil
		},
		ExecuteOn: func(_ context.Context, n protocol.NodeID, _ protocol.Request) (protocol.Output, error) {
			executed = append(executed, n)
			return protocol.Output{}, nil
		},
		MountConversation: func(spec view.ConversationSpec) view.Conversation {
			mounted = spec.Node
			return view.Conversation{}
		},
	}
	if s := hostServices(base, local); s.Prepare != nil {
		t.Fatal("the window's own host was rebound")
	}
	s := hostServices(base, peer)
	if s.Node != peer || !s.Connected() || s.Outcome != nil {
		t.Fatalf("peer services: node %v, connected %v", s.Node, s.Connected())
	}
	req := s.Prepare(protocol.Command{Kind: "x"})
	if _, err := s.Execute(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	s.MountConversation(view.ConversationSpec{})
	if len(prepared) != 1 || prepared[0] != peer || len(executed) != 1 || executed[0] != peer || mounted != peer {
		t.Fatalf("prepared %v, executed %v, mounted %v", prepared, executed, mounted)
	}
}

func TestInboxListsOtherHostsItemsAndOpensThemThere(t *testing.T) {
	cat := i18n.New(Locales)
	local, peer := protocol.NodeID{1}, protocol.NodeID{2}
	at := time.Now().UnixMilli()
	s := screen{
		CanWrite: true, View: viewInbox, Host: local,
		Hosts: []hostInfo{{Node: local, Label: "Mac", Local: true}, {Node: peer, Label: "Studio"}},
		Inbox: []inboxRow{
			{InboxItem: service.InboxItem{ID: 1, Kind: service.InboxBlocked, Title: "Local block", CreatedAt: at}},
			{InboxItem: service.InboxItem{ID: 1, Kind: service.InboxReview, Title: "Peer review", CreatedAt: at - 1}, Node: peer, Host: "Studio"},
		},
	}
	s.Feed = buildWorkFeed(s)
	var resolved []uint64
	var opened []protocol.NodeID
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Column(c.Key("root")).Fill().Children(func() {
			renderInboxView(c.Key("inbox"), s, screenActions{
				ResolveInbox: func(id uint64, _ string) { resolved = append(resolved, id) },
				OpenInboxOn:  func(n protocol.NodeID) { opened = append(opened, n) },
			})
		})
	}, 920, 620)
	tester.SetLocale("en")
	tester.Frame()
	for _, text := range []string{"Local block", "Peer review", "Blocked", "Mac", "Awaiting review", "Studio"} {
		if !tester.HasText(text) {
			t.Fatalf("missing %q in %q", text, tester.Texts())
		}
	}
	row, ok := tester.AccessByRole(ui.RoleButton, "Peer review")
	if !ok {
		t.Fatal("the peer item is not a button")
	}
	tester.ClickAt(row.Bounds.X+row.Bounds.W/2, row.Bounds.Y+row.Bounds.H/2)
	tester.Frame()
	if len(opened) != 0 || len(resolved) != 0 {
		t.Fatalf("selecting a row acted on it: opened %v, resolved %v", opened, resolved)
	}
	if _, local := tester.AccessByRole(ui.RoleButton, "Mark as handled"); local {
		t.Fatal("another host's item offered to be handled here")
	}
	open, ok := tester.AccessByRole(ui.RoleButton, "Open on Studio")
	if !ok {
		t.Fatalf("the peer item has no way to its host: %q", tester.Texts())
	}
	tester.ClickAt(open.Bounds.X+open.Bounds.W/2, open.Bounds.Y+open.Bounds.H/2)
	tester.Frame()
	if len(opened) != 1 || opened[0] != peer || len(resolved) != 0 {
		t.Fatalf("opened %v, resolved %v", opened, resolved)
	}
	if err := tester.Click("Peer review"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, ui.KeyE)
	if len(resolved) != 0 {
		t.Fatal("the shortcut handled a remote item on the local host")
	}
	if err := tester.Click("Local block"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, ui.KeyE)
	tester.Frame()
	if len(resolved) != 1 || resolved[0] != 1 || !tester.HasText("Open on Studio") {
		t.Fatalf("handling from the list resolved %v and did not advance to the peer item", resolved)
	}
	s.CanWrite = false
	tester.Frame()
	if err := tester.Click("Local block"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, ui.KeyE)
	if len(resolved) != 1 {
		t.Fatal("the shortcut handled an item in a read-only inbox")
	}
	s.CanWrite = true
	tester.SetSize(480, 620)
	tester.Frame()
	back, ok := tester.AccessByRole(ui.RoleButton, "Back to Inbox")
	if !ok {
		t.Fatalf("the narrow detail has no back action: %q", tester.Texts())
	}
	tester.ClickAt(back.Bounds.X+back.Bounds.W/2, back.Bounds.Y+back.Bounds.H/2)
	tester.Frame()
	tester.Key(0, ui.KeyTab)
	tester.Key(0, ui.KeyE)
	tester.Frame()
	if len(resolved) != 2 || resolved[1] != 1 || !tester.HasText("Open on Studio") {
		t.Fatalf("handling from the narrow list resolved %v and did not advance", resolved)
	}
}

func TestLargeInboxBuildsOnlyVisibleRowsAndShowsTheSelectedReport(t *testing.T) {
	s := screen{CanWrite: true, View: viewInbox}
	for id := 512; id > 0; id-- {
		s.ProjectReports = append(s.ProjectReports, service.Report{ID: uint64(id), At: int64(id), Summary: fmt.Sprintf("Report %03d", id), Done: []string{fmt.Sprintf("Verified evidence %03d", id)}})
	}
	s.Feed = buildWorkFeed(s)
	cat := i18n.New(Locales)
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		filter := inboxFilterOf(c)
		filter.segment = inboxAllSegment
		renderInboxView(c, s, screenActions{})
	}, 820, 500)
	tester.SetLocale("en")
	tester.Frame()
	tester.Frame()
	button, found := tester.AccessByRole(ui.RoleButton, "Report 511")
	if !found || tester.HasText("Report 001") {
		t.Fatal("long inbox did not keep the newest reports in the viewport")
	}
	if !tester.HasText("Verified evidence 512") {
		t.Fatal("the first report was not selected")
	}
	tester.ClickAt(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
	tester.Frame()
	if !tester.HasText("Verified evidence 511") || tester.HasText("Verified evidence 512") {
		t.Fatal("selecting a report did not show it")
	}
}
