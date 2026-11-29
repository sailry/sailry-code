package assistantnode

import (
	"testing"

	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestWorkHistoryAssociationsNeverReceiveTools(t *testing.T) {
	m := module{}
	for _, a := range []protocol.ConversationAssociation{
		{Namespace: "sailry-code", Kind: BotAssociationKind, ID: "bot:old"},
		{Namespace: "sailry-code", Kind: protocol.NamedGroupChatAssociationKind, ID: "group:00112233445566778899aabbccddeeff"},
		{Namespace: "sailry-code", Kind: "assistant", ID: "role:old"},
		{Namespace: "sailry-code", Kind: "assistant", ID: "team:old"},
	} {
		if !m.ReadOnlyConversation(a) {
			t.Fatalf("retired association %+v is writable", a)
		}
		inv := &native.AgentInvocation{}
		inv.Session.Association = &a
		tools, err := m.ToolsForTurn(t.Context(), nil, inv)
		if err != nil || len(tools) != 0 {
			t.Fatalf("retired association %+v received %d tools, %v", a, len(tools), err)
		}
		a.Namespace = "other"
		if m.ReadOnlyConversation(a) {
			t.Fatalf("Code retired a different product's group %+v", a)
		}
	}
}
