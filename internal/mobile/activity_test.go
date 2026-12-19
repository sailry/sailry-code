package mobile

import (
	"testing"

	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func TestToolSpinnerFollowsActivityNotTurn(t *testing.T) {
	a, v := threadTester(t, 2)
	testResize(v, 320, 680)
	th := a.thread
	th.items = []inbox.Message{{ID: "work", Turn: "turn", Running: true, Activity: []inbox.Activity{
		{Kind: "read", Count: 1},
		{Kind: "command", Count: 1, Running: true},
		{Kind: "search", Count: 1, Warning: true},
	}}}
	a.changed()
	v.Frame()
	read, readOK := v.Find("Read 1 file")
	command, commandOK := v.Find("Ran 1 command")
	spinner, ok := testAccess(v, "In progress")
	if !readOK || !commandOK || !ok || read.X != command.X || spinner.Bounds.X+spinner.Bounds.W > command.X || spinner.Bounds.Y < command.Y || spinner.Bounds.Y >= command.Y+command.H {
		t.Fatalf("tool indicators: read=%v command=%v spinner=%v texts=%v", read, command, spinner, v.Texts())
	}
	m := &th.items[0]
	checkIdle := func() {
		t.Helper()
		v.Frame()
		if _, ok := testAccess(v, "In progress"); ok {
			t.Fatalf("unexpected tool spinner: %v", v.Texts())
		}
	}
	th.stopped = m.Turn
	a.changed()
	checkIdle()
	th.stopped = ""
	m.Running = false
	a.changed()
	checkIdle()
	m.Running = true
	m.Activity[1].Running = false
	a.changed()
	checkIdle()
	m.Activity[1].Warning = true
	a.changed()
	checkIdle()
	m.Activity[1].Warning = false
	m.Activity[1].Running = true
	m.Running = false
	th.items = append(th.items, inbox.Message{ID: "reply", Turn: "turn", Text: "More output", Running: true})
	a.changed()
	v.Frame()
	if _, ok := testAccess(v, "In progress"); !ok {
		t.Fatal("later output hid the running tool")
	}
	th.items[1].Turn = "another"
	a.changed()
	checkIdle()
}
