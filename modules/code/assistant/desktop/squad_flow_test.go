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

func TestWorkShowsQueuedStepControls(t *testing.T) {
	member := protocol.RoleID{10}
	card := service.Item{ID: 1, Status: service.InProgress, Flow: &protocol.TeamFlowRun{
		Status: protocol.TeamFlowRunning, Round: 1, MaxRounds: 2, Current: 0,
		Steps:     []protocol.TeamFlowStep{{Kind: protocol.TeamFlowImplement, Role: member}, {Kind: protocol.TeamFlowReview, Role: member}},
		Attempts:  []protocol.TeamFlowAttempt{{Step: 0, Round: 1, Role: member, Status: "running"}},
		SkipSteps: []int{1},
	}}
	target := -2
	a := taskActions{ControlStep: func(_ service.Item, step int, action string, _ *protocol.RoleID, _ func(error)) {
		target = step
		card.Flow.Pending = &protocol.TeamFlowControl{Step: step, Action: action}
	}}
	cat := i18n.New(Locales)
	s := screen{CanWrite: true, Recipients: []recipientRow{{Key: "role:" + member.String(), Name: "Builder"}}}
	window := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderFlowSteps(c, card, s, a)
	}, 700, 580)
	window.SetLocale("en")
	window.Frame()
	if err := window.Click("Retry step"); err != nil {
		t.Fatal(err)
	}
	window.Frame()
	if target != 0 || !window.HasText("Retry after the current step finishes.") || !window.HasText("Review / Builder (Skip this round)") {
		t.Fatalf("queued controls: step %d, texts %q", target, window.Texts())
	}
}

func TestSquadStepControlsStayDisabledUntilReply(t *testing.T) {
	member, other := protocol.RoleID{3}, protocol.RoleID{4}
	card := service.Item{ID: 5, Status: service.InReview, Flow: &protocol.TeamFlowRun{
		Turn: protocol.TurnID{5}, Status: protocol.TeamFlowAwaitingDecision,
		Steps:   []protocol.TeamFlowStep{{Kind: protocol.TeamFlowTest, Role: member}},
		Members: []protocol.RoleReference{{ID: member}, {ID: other}},
	}}
	catalog := i18n.New(Locales)
	var calls int
	var complete func(error)
	a := taskActions{ControlStep: func(_ service.Item, _ int, _ string, _ *protocol.RoleID, done func(error)) {
		calls++
		complete = done
	}}
	window := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		renderFlowSteps(c, card, screen{CanWrite: true}, a)
	}, 700, 480)
	window.SetLocale("en")
	window.Frame()
	if err := window.Click("Retry step"); err != nil {
		t.Fatal(err)
	}
	window.Frame()
	for _, control := range []struct {
		role ui.Role
		key  string
	}{
		{ui.RoleButton, "assistant_flow_retry"}, {ui.RoleButton, "assistant_flow_skip"}, {ui.RoleMenuButton, "assistant_flow_reassign"},
	} {
		label := catalog.In("en", control.key)
		if node, ok := window.AccessByRole(control.role, label); !ok || !node.Disabled {
			t.Errorf("%s is available while a change is in flight", label)
		}
	}
	_ = window.Click("Skip step")
	window.Frame()
	if calls != 1 {
		t.Fatalf("second click submitted another change: %d requests", calls)
	}
	complete(nil)
	window.Frame()
	if err := window.Click("Skip step"); err != nil {
		t.Fatal(err)
	}
	window.Frame()
	if calls != 2 {
		t.Fatalf("step did not reopen after completion: %d requests", calls)
	}
}

func TestPausedSquadSuggestsThePreviouslyRequestedChange(t *testing.T) {
	member, other := protocol.RoleID{2}, protocol.RoleID{3}
	card := service.Item{ID: 1, Status: service.InReview, Flow: &protocol.TeamFlowRun{
		Turn: protocol.TurnID{1}, Status: protocol.TeamFlowAwaitingDecision, Current: 0, Revision: 14,
		Members: []protocol.RoleReference{{ID: member}, {ID: other}},
		Steps:   []protocol.TeamFlowStep{{Kind: protocol.TeamFlowImplement, Role: member}},
		Pending: &protocol.TeamFlowControl{Step: 0, Action: "reassign", Role: other},
	}}
	var calls int
	cat := i18n.New(Locales)
	window := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderFlowSteps(c, card, screen{CanWrite: true, Recipients: []recipientRow{{Key: "role:" + other.String(), Name: "Morgan"}}},
			taskActions{ControlStep: func(it service.Item, index int, action string, role *protocol.RoleID, done func(error)) {
				if it.Flow.Revision != 14 || index != 0 || action != "reassign" || role == nil || *role != other {
					t.Fatalf("wrong confirmation: %v %v %v", index, action, role)
				}
				calls++
				done(nil)
			}})
	}, 700, 350)
	window.SetLocale("en")
	window.Frame()
	if calls != 0 {
		t.Fatal("suggested operation was issued without confirmation")
	}
	if err := window.Click("Confirm reassignment to Morgan"); err != nil {
		t.Fatal(err, window.Texts())
	}
	window.Frame()
	if calls != 1 {
		t.Fatalf("sent %d confirmations", calls)
	}
}

func TestSquadFlowShowsPausedQueueUntilResume(t *testing.T) {
	card := service.Item{Status: service.InProgress, Flow: &protocol.TeamFlowRun{Status: protocol.TeamFlowRunning, QueuePaused: true, Round: 1, MaxRounds: 3}}
	cat := i18n.New(Locales)
	w := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderFlowSteps(c, card, screen{}, taskActions{})
	}, 600, 240)
	w.SetLocale("en")
	w.Frame()
	if !w.HasText("Queue paused (round 1 of 3)") {
		t.Fatalf("paused queue = %q", w.Texts())
	}
	card.Flow.QueuePaused = false
	w.Frame()
	if !w.HasText("Round 1 of 3") || w.HasText("Queue paused (round 1 of 3)") {
		t.Fatalf("resumed queue = %q", w.Texts())
	}
}
