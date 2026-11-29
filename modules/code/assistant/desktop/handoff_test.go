package desktop

import (
	"context"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	testprotocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestProjectSessionMenuStagesOneEditableSailryHandoff(t *testing.T) {
	node, project, session := protocol.NodeID{2}, protocol.ProjectID{3}, protocol.SessionID{4}
	source := view.Session{ID: session, Project: &project}
	snapshot := &testprotocol.Snapshot{Node: node, Sessions: []view.Session{source}}
	calls := 0
	services := view.Services{
		Node: node, Connected: func() bool { return true },
		Snapshot: func(id protocol.NodeID) (*testprotocol.Snapshot, bool) { return snapshot, id == node },
		Async:    func(f func()) bool { f(); return true },
		Post:     func(f func(*ui.Context)) bool { f(nil); return true },
		Prepare:  func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(node, cmd) },
		Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
			calls++
			input, ok := req.Command.Data.(*protocol.CommandReadConversationPayload)
			if !ok || req.Command.Kind != "read_conversation" || input.Session != session || input.Limit != 8 {
				t.Fatalf("unexpected command from a draft action: %+v", req)
			}
			part := func(s string) protocol.ConversationPart { return protocol.ConversationPart{Kind: "text", Data: s} }
			return protocol.Output{Data: &protocol.ConversationHistory{Page: protocol.ConversationPage{Session: session, Entries: []protocol.ConversationEntry{
				{Author: "user", Parts: []protocol.ConversationPart{part("Old request")}},
				{Author: "user", Parts: []protocol.ConversationPart{part("Fix the export")}},
				{Author: "assistant", Parts: []protocol.ConversationPart{{Kind: "reasoning", Data: "private reasoning"}, part("The empty file reproduces it.")}},
				{Author: "tool", Parts: []protocol.ConversationPart{part("raw tool output")}},
			}}}}, nil
		},
	}
	p := &workbench{ctx: t.Context(), readContext: t.Context(), active: true, loaded: true, services: services, data: readCatalog(services, nil)}
	p.hosts.base = services
	target := native.SessionMenuTarget{Project: project.String(), Session: session.String(), ProjectName: "Atlas", Title: "Export bug"}
	var action native.SessionMenuEntry
	catalog := i18n.New(Locales)
	window := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		action = p.sessionMenuEntry(c, target)
	}, 320, 200)
	window.SetLocale("en")
	window.Frame()
	if action.Run == nil || !strings.Contains(action.Label, "Sailry") {
		t.Fatalf("ordinary menu: %+v", action)
	}
	action.Run()
	action.Run()
	if calls != 0 || p.view != viewRecipient || p.selected != sailry || len(p.handoffs) != 1 {
		t.Fatal("menu must only open Sailry and prepare a draft")
	}
	var staged string
	canAppend := false
	p.projection.Conversation.AppendPrompt = func(text string) bool {
		if !canAppend {
			return false
		}
		staged = text
		return true
	}
	p.stageHandoff()
	p.stageHandoff()
	if staged != "" || len(p.handoffs) != 1 {
		t.Fatal("busy composer consumed the handoff")
	}
	canAppend = true
	p.stageHandoff()
	p.stageHandoff()
	if calls != 1 || len(p.handoffs) != 0 {
		t.Fatalf("reads=%d, pending=%d", calls, len(p.handoffs))
	}
	for _, want := range []string{"Atlas", "Export bug", project.String(), session.String(), "Your request\nFix the export", "Assistant reply\nThe empty file reproduces it."} {
		if !strings.Contains(staged, want) {
			t.Fatalf("draft missing %q: %s", want, staged)
		}
	}
	for _, private := range []string{"private reasoning", "raw tool output", "Old request"} {
		if strings.Contains(staged, private) {
			t.Fatalf("copied %q into draft", private)
		}
	}
	snapshot.Sessions[0].Archived = true
	window.Frame()
	if action.Run != nil {
		t.Fatal("archived conversation offers a handoff")
	}
}
