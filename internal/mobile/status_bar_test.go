package mobile

import (
	"testing"

	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func TestTasksKeepTheirPlaceWhenReplyArrives(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	th.items = []inbox.Message{
		{ID: "t/row/0/0", Turn: "t", Text: "Intro"},
		{ID: "t/tasks", Turn: "t", Steps: []inbox.Step{{Description: "Verify", State: "in_progress"}}},
		{ID: "t/row/0/3", Turn: "t", Text: "Final", Running: true},
	}
	v.Frame()
	if !v.HasText("Tasks 0/1") || v.HasText("Verify") {
		t.Fatal(v.Texts())
	}
	tap(t, v, "Tasks 0/1")
	if _, ok := v.Access("In progress"); !ok || !v.HasText("Verify") || th.items[1].Running {
		t.Fatal("the panel must show live progress without changing the transcript row", v.Texts())
	}
	tap(t, v, "Close")
	th.items[1].Steps[0].State = "completed"
	th.items[1].Completed = 1
	th.items[2].Running = false
	v.Frame()
	v.Frame()
	before, b := v.Find("Intro")
	step, s := v.Find("Verify")
	final, f := v.Find("Final")
	if !b || !s || !f || before.Y >= step.Y || step.Y >= final.Y || v.HasText("Tasks 0/1") {
		t.Fatal(before, step, final, v.Texts())
	}
}

func TestTaskCapsuleRequiresMatchingCachedTurn(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	ch, err := inbox.Check(t.Context(), receiptClient{}, inbox.Chat{ID: "one"}, "current")
	if err != nil {
		t.Fatal(err)
	}
	ch.ID, ch.Running = th.chat.ID, true
	a.overview.Chats = []inbox.Chat{ch}
	th.applyTimeline(inbox.Timeline{Items: []inbox.Message{
		{ID: "prior/tasks", Turn: "prior", Steps: []inbox.Step{{Description: "Previous plan", State: "in_progress"}}},
	}})
	v.Frame()
	if v.HasText("Tasks 0/1") || !v.HasText("Previous plan") {
		t.Fatal("a new run promoted a historical checklist", v.Texts())
	}
	th.items[0].Turn, th.items[0].ID = "current", "current/tasks"
	v.Frame()
	if !v.HasText("Tasks 0/1") || v.HasText("Previous plan") {
		t.Fatal("matching cached tasks should stay collapsed", v.Texts())
	}
	th.applyTimeline(inbox.Timeline{Items: th.items, Connected: true})
	v.Frame()
	if v.HasText("Tasks 0/1") || !v.HasText("Previous plan") {
		t.Fatal("a live terminal page must override a lagging directory", v.Texts())
	}
}

func TestTaskActionSheetFloatsAboveSafeArea(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	th.items = []inbox.Message{{ID: "t/tasks", Turn: "t", Running: true, Steps: []inbox.Step{{Description: "Check", State: "in_progress"}, {Description: "Finish"}}}}
	v.SetSize(390, 844)
	v.SetInsets(44, 0, 34, 0)
	v.Frame()
	tap(t, v, "Tasks 0/2")
	v.Frame()
	grab, g := v.Find("Close")
	first, f := v.Find("Check")
	last, l := v.Find("Finish")
	if !g || !f || !l || grab.X+grab.W/2 != 195 || grab.W <= 44 || first.X < 48 || first.X+first.W > 361 || last.Y+last.H > 800 {
		t.Fatal("expected a centered drag handle and inset list", grab, first, last, v.Texts())
	}
	v.ClickAt(6, first.Y+4)
	v.Frame()
	if th.statusPanel != "" {
		t.Fatal("tap in the outer gutter should dismiss")
	}
	tap(t, v, "Tasks 0/2")
	v.Frame()
	v.FingerDown(195, grab.Y+12)
	v.FingerMove(195, grab.Y+40)
	v.FingerMove(195, grab.Y+115)
	v.FingerUp(195, grab.Y+115)
	v.Frame()
	v.Frame()
	if th.statusPanel != "" {
		t.Fatal("swiping down should dismiss the sheet")
	}
}

func TestCapsulesShareOnePanelAndKeepInputStable(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	th.items = []inbox.Message{
		{ID: "turn/status", Turn: "turn", Running: true, Steps: []inbox.Step{{Description: "Inspect", State: "completed"}, {Description: "Verify", State: "in_progress"}}, Completed: 1},
		{ID: "next/queued", Turn: "next", User: true, Queued: true, Text: "Next", QueueItem: wire.Object{"revision": 1}},
	}
	th.agents = []inbox.Agent{{ID: "child", Name: "QA helper", Status: "running"}}
	v.SetSize(320, 720)
	v.SetInsets(48, 0, 280, 0)
	v.Frame()
	var inputY float32
	check := func() {
		t.Helper()
		r, ok := v.Find("Queue a message")
		ag, hasAgent := v.Find("Agents 1")
		todo, hasTodo := v.Find("Tasks 1/2")
		queue, hasQueue := v.Find("Expand")
		if !hasQueue {
			queue, hasQueue = v.Find("Collapse")
		}
		if !ok || !hasAgent || !hasTodo || !hasQueue || ag.X+ag.W > todo.X || todo.X+todo.W > queue.X || queue.X+queue.W > 320 || ag.Y != todo.Y || todo.Y != queue.Y || queue.Y+queue.H > r.Y || r.Y+r.H > 440 || inputY != 0 && inputY != r.Y {
			t.Fatal("capsule geometry", ag, todo, queue, r, v.Texts())
		}
		inputY = r.Y
	}
	check()
	if v.HasText("Verify") || !v.HasText("Next") {
		t.Fatal(v.Texts())
	}
	tap(t, v, "Tasks 1/2")
	check()
	if a.transcriptVisible() || !v.HasText("Verify") || !v.HasText("Inspect") {
		t.Fatal(v.Texts())
	}
	tap(t, v, "Close")
	tap(t, v, "Agents 1")
	check()
	if v.HasText("Verify") || !v.HasText("QA helper") {
		t.Fatal(v.Texts())
	}
	tap(t, v, "Close")
	tap(t, v, "Expand")
	check()
	if v.HasText("QA helper") || !v.HasText("Manage queued message") {
		t.Fatal(v.Texts())
	}
	tap(t, v, "Close")
	check()
	th.items[0].Running = false
	th.items[0].Completed = 2
	th.items = th.items[:1]
	th.agents = nil
	v.Frame()
	if v.HasText("Agents 1") || v.HasText("Expand") || !v.HasText("Verify") {
		t.Fatal(v.Texts())
	}
}
