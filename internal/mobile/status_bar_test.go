package mobile

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// The sheet handles pointer presses on behalf of its draggable Close handle.
// Click the actual target and check dismissal rather than invoking its action.
func closeActionSheet(t *testing.T, v *ui.Tester, th *thread) {
	t.Helper()
	close, ok := v.Find("Close")
	if !ok || close.W < 44 || close.H < 44 {
		t.Fatal("missing close handle", close, v.Texts())
	}
	testClickAt(v, close.X+close.W/2, close.Y+close.H/2)
	v.Frame()
	if th.statusPanel != "" || th.menu != "" {
		t.Fatal("tap on sheet handle did not dismiss it", v.Texts())
	}
}

func TestTasksKeepTheirPlaceWhenReplyArrives(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	th.items = []inbox.Message{
		{ID: "t/row/0/0", Turn: "t", Text: "Intro"},
		{ID: "t/tasks", Turn: "t", Steps: []inbox.Step{{Description: "Verify", State: "in_progress"}}},
		{ID: "t/row/0/3", Turn: "t", Text: "Final", Running: true},
	}
	a.changed()
	v.Frame()
	if _, ok := v.Find("Tasks 0/1"); !ok || v.HasText("Verify") {
		t.Fatal(v.Texts())
	}
	tap(t, v, "Tasks 0/1")
	if _, ok := testAccess(v, "In progress"); !ok || !v.HasText("Verify") || th.items[1].Running {
		t.Fatal("the panel must show live progress without changing the transcript row", v.Texts())
	}
	closeActionSheet(t, v, th)
	th.items[1].Steps[0].State = "completed"
	th.items[1].Completed = 1
	th.items[2].Running = false
	a.changed()
	v.Frame()
	v.Frame()
	before, b := v.Find("Intro")
	step, s := v.Find("Verify")
	final, f := v.Find("Final")
	if _, ok := v.Find("Tasks 0/1"); !b || !s || !f || before.Y >= step.Y || step.Y >= final.Y || ok {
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
	a.changed()
	v.Frame()
	if _, ok := v.Find("Tasks 0/1"); ok || !v.HasText("Previous plan") {
		t.Fatal("a new run promoted a historical checklist", v.Texts())
	}
	th.items[0].Turn, th.items[0].ID = "current", "current/tasks"
	a.changed()
	v.Frame()
	if _, ok := v.Find("Tasks 0/1"); !ok || v.HasText("Previous plan") {
		t.Fatal("matching cached tasks should stay collapsed", v.Texts())
	}
	th.applyTimeline(inbox.Timeline{Items: th.items, Connected: true})
	a.changed()
	v.Frame()
	if _, ok := v.Find("Tasks 0/1"); ok || !v.HasText("Previous plan") {
		t.Fatal("a live terminal page must override a lagging directory", v.Texts())
	}
}

func TestNotificationReturnsToTranscriptFromTaskSheet(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	th.items = []inbox.Message{{ID: "t/tasks", Turn: "t", Running: true, Steps: []inbox.Step{{Description: "Review", State: "in_progress"}}}}
	a.changed()
	v.Frame()
	tap(t, v, "Tasks 0/1")
	if th.statusPanel == "" || a.transcriptVisible() {
		t.Fatal("task sheet did not cover the transcript")
	}
	a.address = childRoute("entry", "computer")
	a.overview.Connected = true
	a.alerts.tapped = alertID(wire.RouteKey(a.address), th.chat.ID)
	a.routeNotification()
	v.Frame()
	if a.alerts.tapped != "" || a.thread != th || !a.transcriptVisible() || v.HasText("Review") {
		t.Fatalf("same-chat notification left the transcript covered: %q %v", th.statusPanel, v.Texts())
	}
	checkAppBindings(t, v)
}

func TestTaskSheetKeepsScrollWhileProgressChanges(t *testing.T) {
	a, v := threadTester(t, 1)
	steps := make([]inbox.Step, 45)
	for i := range steps {
		steps[i].Description = fmt.Sprintf("Check %02d", i)
	}
	a.thread.items = []inbox.Message{{ID: "t/tasks", Turn: "t", Running: true, Steps: steps}}
	a.changed()
	testResize(v, 390, 844)
	v.Frame()
	tap(t, v, "Tasks 0/45")
	v.Advance(time.Second)
	testScroll(v, 190, 590, 0, 520)
	v.Advance(time.Second)
	before, ok := v.Find("Check 20")
	if !ok || before.Y < 300 || before.Y > 810 {
		t.Fatalf("did not reach middle: %v", before)
	}
	made := v.Stats().Made
	steps[0].State = "completed"
	a.thread.items[0].Completed = 1
	a.changed()
	v.Frame()
	v.Advance(time.Second)
	// One status glyph changed. Neither the transcript nor the other
	// forty-four tasks should be replaced, even outside the viewport.
	if n := v.Stats().Made - made; n > 1 {
		t.Fatalf("progress made %d nodes", n)
	}
	made = v.Stats().Made
	for i := range 6 {
		a.thread.agents = []inbox.Agent{{ID: "a", Name: fmt.Sprintf("Worker %d", i)}}
		steps[3].Description = fmt.Sprintf("Revision %d", i)
		a.changed()
		v.Frame()
		if i == 0 {
			made = v.Stats().Made
		}
	}
	if n := v.Stats().Made - made; n != 0 {
		t.Fatalf("agent or task labels made %d nodes", n)
	}
	after, ok := v.Find("Check 20")
	if !ok || before.Y != after.Y || !v.HasText("Tasks 1/45") {
		t.Fatalf("progress moved the list: %v -> %v, %v", before, after, v.Texts())
	}
	closeActionSheet(t, v, a.thread)
	checkAppBindings(t, v)
}

func TestTaskActionSheetFloatsAboveSafeArea(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	th.items = []inbox.Message{{ID: "t/tasks", Turn: "t", Running: true, Steps: []inbox.Step{{Description: "Check", State: "in_progress"}, {Description: "Finish"}}}}
	a.changed()
	testResize(v, 390, 844)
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
	testClickAt(v, 6, first.Y+4)
	v.Frame()
	if th.statusPanel != "" {
		t.Fatal("tap in the outer gutter should dismiss")
	}
	tap(t, v, "Tasks 0/2")
	v.Frame()
	testFingerDown(v, 195, grab.Y+12)
	testFingerMove(v, 195, grab.Y+40)
	testFingerMove(v, 195, grab.Y+115)
	testFingerUp(v, 195, grab.Y+115)
	v.Frame()
	v.Frame()
	if th.statusPanel != "" {
		t.Fatal("swiping down should dismiss the sheet")
	}
}

func TestStatusCapsulesTrackProgressAndTurnNotDetailText(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	th.items = []inbox.Message{{ID: "first/tasks", Turn: "first", Running: true, Steps: []inbox.Step{{Description: "Draft"}}}}
	th.agents = []inbox.Agent{{ID: "one", Name: "Initial agent"}}
	a.changed()
	v.Frame()
	// Wide capsules render name and count separately. The full label belongs
	// to the button; also check the progress that is actually drawn.
	hasButton := func(name string) bool {
		_, ok := v.AccessByRole(ui.RoleButton, name)
		return ok
	}
	if !hasButton("Tasks 0/1") || !hasButton("Agents 1") || !v.HasExactText("0/1") {
		t.Fatal(v.Texts())
	}
	current := &th.items[0]
	current.ID, current.Turn = "second/tasks", "second"
	a.changed()
	v.Frame()
	before := len(v.Remakes())
	current.Steps[0].Description = "Revised step"
	th.agents[0].Name = "Updated agent"
	a.changed()
	v.Frame()
	for _, run := range v.Remakes()[before:] {
		if run.Remade() && strings.Contains(run.At, "status_bar_view.go:") {
			t.Fatalf("detail text rebuilt collapsed capsules: %+v", run)
		}
	}
	tap(t, v, "Tasks 0/1")
	if th.statusPanel != "steps:second" || !v.HasText("Revised step") || v.HasText("Draft") {
		t.Fatal("stale task capsule or details", th.statusPanel, v.Texts())
	}
	closeActionSheet(t, v, th)
	tap(t, v, "Agents 1")
	if !v.HasText("Updated agent") || v.HasText("Initial agent") {
		t.Fatal("stale agent details", v.Texts())
	}
	made := v.Stats().Made
	for i := range 8 {
		th.agents[0].Name = fmt.Sprintf("Revised agent %d", i)
		current.Steps[0].Description = fmt.Sprintf("Update %d", i)
		a.changed()
		v.Frame()
		if !v.HasText(th.agents[0].Name) || v.Stats().Made != made {
			t.Fatalf("agent status was stale or remounted: %v", v.Texts())
		}
	}
	closeActionSheet(t, v, th)
	current.Steps = append(current.Steps, inbox.Step{Description: "Finish"})
	th.agents = append(th.agents, inbox.Agent{ID: "two"})
	a.changed()
	v.Frame()
	if !hasButton("Tasks 0/2") || !hasButton("Agents 2") || !v.HasExactText("0/2") {
		t.Fatal("totals did not refresh", v.Texts())
	}
	current.Completed, current.Steps[0].State = 1, "completed"
	a.changed()
	v.Frame()
	if !hasButton("Tasks 1/2") || hasButton("Tasks 0/2") || !v.HasExactText("1/2") || v.HasExactText("0/2") {
		t.Fatal("task progress did not refresh", v.Texts())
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
	a.changed()
	testResize(v, 320, 720)
	v.SetInsets(48, 0, 280, 0)
	v.Frame()
	// The modal and the button share a title. Its progress text is unique
	// to the capsule, and must not move while the dialog is above it.
	progress, found := v.Find("1/2")
	capsule, present := v.Find("Tasks 1/2")
	if !found || !present {
		t.Fatal("missing task progress", v.Texts())
	}
	var inputY float32
	check := func() {
		t.Helper()
		r, ok := v.Find("Queue a message")
		ag, hasAgent := v.Find("Agents 1")
		todo, hasTodo := v.Find("Tasks 1/2")
		shown, found := v.Find("1/2")
		if !found || shown != progress {
			t.Fatal("task progress moved", progress, shown, v.Texts())
		}
		// Find resolves the topmost layer. Check the whole touch target
		// whenever exposed, and keep its entire space free in every frame.
		if !hasTodo || th.statusPanel != "steps:turn" && todo != capsule {
			t.Fatal("task capsule moved or disappeared", capsule, todo, v.Texts())
		}
		queue, hasQueue := v.Find("Queue 1")
		if !ok || !hasAgent || !hasQueue || ag.X+ag.W > capsule.X || capsule.X+capsule.W > queue.X || queue.X+queue.W > 320 || ag.Y != capsule.Y || capsule.Y != queue.Y || queue.Y+queue.H > r.Y || r.Y+r.H > 440 || inputY != 0 && inputY != r.Y {
			t.Fatal("capsule geometry", ag, capsule, queue, r, v.Texts())
		}
		inputY = r.Y
	}
	check()
	if v.HasText("Verify") || v.HasText("Next") || v.HasText("Manage queued message") {
		t.Fatal(v.Texts())
	}
	tap(t, v, "Tasks 1/2")
	check()
	if a.transcriptVisible() || !v.HasText("Verify") || !v.HasText("Inspect") {
		t.Fatal(v.Texts())
	}
	closeActionSheet(t, v, th)
	check()
	tap(t, v, "Agents 1")
	check()
	if v.HasText("Verify") || !v.HasText("QA helper") {
		t.Fatal(v.Texts())
	}
	closeActionSheet(t, v, th)
	tap(t, v, "Queue 1")
	check()
	if v.HasText("QA helper") || !v.HasText("Next") || !v.HasText("Manage queued message") {
		t.Fatal(v.Texts())
	}
	closeActionSheet(t, v, th)
	check()
	th.items[0].Running = false
	th.items[0].Completed = 2
	th.items = th.items[:1]
	th.agents = nil
	a.changed()
	v.Frame()
	if v.HasText("Agents 1") || v.HasText("Queue 1") || v.HasText("Queue 0") || !v.HasText("Verify") {
		t.Fatal(v.Texts())
	}
}
