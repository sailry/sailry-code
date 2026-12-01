package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestBoardCardKeepsAnArchivedContactSource(t *testing.T) {
	node := protocol.NodeID{1}
	role := protocol.RoleProfile{ID: protocol.RoleID{2}, Name: "Reviewer"}
	source := view.Session{ID: protocol.SessionID{3}, Archived: true, Association: &view.ConversationAssociation{Namespace: assistantNamespace, Kind: service.BotDeskAssociation, ID: role.ID.String()}}
	source.Roles.Profiles = []protocol.RoleProfile{role}
	item := service.Item{ID: 1, Node: node, Session: source.ID, Assignment: protocol.SessionID{4}}
	var spec view.ConversationSpec
	p := workbench{services: view.Services{Node: node, MountConversation: func(s view.ConversationSpec) view.Conversation { spec = s; return view.Conversation{} }}, data: catalog{connected: true, cardSessions: map[protocol.SessionID]*view.Session{source.ID: &source}}}
	facts := p.taskPaneFacts(item)
	if facts.SourceSession != source.ID {
		t.Fatal("the task lost its source when the contact was deleted")
	}
	w := ui.NewTester(func(c *ui.Context) { p.renderTaskSource(c, boardTask{item: item, facts: facts}) }, 640, 320)
	w.Frame()
	if !spec.ReadOnly || spec.Session != source.ID || !spec.Match(source) || spec.Tools != nil {
		t.Fatal("source link did not mount the authorized contact history cleanly")
	}
}
