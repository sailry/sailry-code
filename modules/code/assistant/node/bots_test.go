package assistantnode

import (
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestBotChatScope(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	svc := &BoardService{store: store}
	bot, err := store.SaveBot(assistant.Bot{Name: "Frontend lead"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	led, other := protocol.ProjectID{1}, protocol.ProjectID{2}
	if _, err := store.SaveCharter(assistant.Charter{Project: led, Lead: assistant.BotLead(bot.ID)}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveCharter(assistant.Charter{Project: other, Lead: assistant.LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	chat := func(kind, id string) *native.AgentInvocation {
		inv := &native.AgentInvocation{}
		inv.Session.Association = &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: kind, ID: id}
		inv.Session.Roles.Execution = protocol.ConversationExecutionModel
		return inv
	}
	if id, ok := invocationBot(chat("group_chat", "sailry")); !ok || id != assistant.DefaultBotID {
		t.Fatalf("the built-in chat is %q, %v", id, ok)
	}
	own := chat(BotAssociationKind, "bot:"+bot.ID)
	id, ok := invocationBot(own)
	if !ok || id != bot.ID || !botConversation(own) {
		t.Fatalf("an owner bot chat is %q, %v, conversation %v", id, ok, botConversation(own))
	}
	if _, ok := invocationBot(chat(BotAssociationKind, "bot:default")); ok {
		t.Fatal("bot:default names an owner bot")
	}
	scope := botProjectScope(svc, bot.ID)
	if !scope.allows(led) || scope.allows(other) {
		t.Fatal("an owner bot's scope is not the projects it leads")
	}
	all := map[protocol.ProjectID]string{led: "led", other: "other"}
	if got := scope.filter(all); len(got) != 1 || got[led] != "led" {
		t.Fatalf("filtered = %v", got)
	}
	if def := botProjectScope(svc, assistant.DefaultBotID); !def.allows(other) || len(def.filter(all)) != 2 {
		t.Fatal("the built-in bot is not scoped to every project")
	}
	// The Bot's own chat names the projects it leads, and only those.
	host := &p2FakeHost{svc: svc}
	host.projects = map[protocol.ProjectID]string{led: "Beacon Docs", other: "Harbor API"}
	text := botLedProjects(t.Context(), host, svc, bot.ID)
	if !strings.Contains(text, "Beacon Docs") || !strings.Contains(text, led.String()) || strings.Contains(text, "Harbor API") {
		t.Fatalf("led projects = %q", text)
	}
	idle, _ := store.SaveBot(assistant.Bot{Name: "Idle"}, 0)
	if text := botLedProjects(t.Context(), host, svc, idle.ID); !strings.Contains(text, "no project") {
		t.Fatalf("an idle bot is told %q", text)
	}
}
