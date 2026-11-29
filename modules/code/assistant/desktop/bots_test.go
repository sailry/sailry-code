package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const testBotID = "0123456789abcdef0123456789abcdef"

func TestOwnerBotLeadMatchesModelLeadSessions(t *testing.T) {
	var model view.Session
	model.Roles.Execution = protocol.ConversationExecutionModel
	for _, lead := range []string{service.LeadBot, "bot:" + testBotID} {
		if !matchesLeadRoster(model, lead) {
			t.Errorf("a model lead session does not match %q", lead)
		}
	}
	if matchesLeadRoster(model, "team:x") || matchesLeadRoster(model, "bot:") {
		t.Fatal("a model session matches a team or malformed lead")
	}

}

func TestChatSidebarShowsOnlySailry(t *testing.T) {
	p := &workbench{}
	p.data = readCatalog(p.services, nil)
	p.data.addBots([]service.Bot{{ID: testBotID, Name: "Retired"}})
	if _, found := p.data.recipient(service.BotLead(testBotID)); found {
		t.Fatal("retired Bot became a chat recipient")
	}
	var opened string
	cat := i18n.New(Locales)
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		sections := p.chatSidebarSections(c, screenActions{Select: func(target string) { opened = target }})
		if len(sections) != 1 || sections[0].Add != nil || len(sections[0].Rows) != 1 {
			t.Fatalf("unexpected sidebar: %+v", sections)
		}
		row := sections[0].Rows[0]
		if row.Key != sailry || row.Title != "Sailry" {
			t.Fatalf("sidebar identity: %+v", row)
		}
		row.Open()
	}, 320, 240)
	tester.Frame()
	p.loaded = true
	tester.Frame()
	if opened != sailry {
		t.Fatalf("sidebar opened %q", opened)
	}
}
