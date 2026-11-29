package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestWorkAndInboxExposeTheSamePausedSquadStep(t *testing.T) {
	member := protocol.RoleID{9}
	card := service.Item{ID: 12, Status: service.InReview, Title: "Verify export", Flow: &protocol.TeamFlowRun{
		Turn: protocol.TurnID{8}, Status: protocol.TeamFlowAwaitingDecision, Revision: 11, Round: 3, MaxRounds: 3,
		Steps:    []protocol.TeamFlowStep{{Kind: protocol.TeamFlowTest, Role: member}},
		Attempts: []protocol.TeamFlowAttempt{{Step: 0, Round: 3, Role: member, Status: "rejected", Result: "The empty export fails."}},
	}}
	for _, surface := range []string{"task", "inbox"} {
		t.Run(surface, func(t *testing.T) {
			s := screen{CanWrite: true, Recipients: []recipientRow{{Key: "role:" + member.String(), Name: "Checker"}}}
			var calls int
			actions := taskActions{ControlStep: func(item service.Item, step int, action string, _ *protocol.RoleID, _ func(error)) {
				if item.ID != card.ID || item.Flow.Turn != card.Flow.Turn || item.Flow.Revision != 11 || step != 0 || action != "skip" {
					t.Fatalf("wrong step control: item %d step %d action %q", item.ID, step, action)
				}
				calls++
			}}
			catalog := i18n.New(Locales)
			window := ui.NewTester(func(c *ui.Context) {
				i18n.Bind(c, catalog)
				theme.Apply(c, "", theme.Light)
				ui.Column(c.Key("body")).FillWidth().Children(func() {
					if surface == "inbox" {
						row := inboxRow{InboxItem: service.InboxItem{ID: 1, Kind: service.InboxDecision, Item: card.ID, Title: card.Title, FlowDecision: true}, FlowTask: &card}
						renderInboxListRow(c, s, screenActions{taskActions: actions}, row)
					} else {
						renderTaskMain(c, taskUIOf(c), boardTask{item: card}, s, actions, paneState{connected: true}, nil, 0)
					}
				})
			}, 800, 800)
			window.SetLocale("en")
			window.Frame()
			if !window.HasText("The empty export fails.") {
				t.Fatal("the reviewer decision lost its evidence", window.Texts())
			}
			if err := window.Click("Skip step"); err != nil {
				t.Fatal(err, window.Texts())
			}
			window.Frame()
			if calls != 1 {
				t.Fatalf("sent %d operations", calls)
			}
		})
	}
}
