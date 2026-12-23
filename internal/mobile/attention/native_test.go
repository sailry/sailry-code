package attention

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func TestClosedRequestDoesNotRecreateDraft(t *testing.T) {
	v := New(t.Context(), nil, obj{"session": "1"}, nil, func() {})
	v.focus = "question"
	v.Close()
	if v.focus != "" {
		t.Fatal("closed view retained the selected request")
	}
	v.requestPage(nil)
	if v.drafts != nil {
		t.Fatal("closed view recreated a draft")
	}
}

func TestPendingEditorSurvivesLiveUpdates(t *testing.T) {
	v := New(t.Context(), nil, obj{"session": "1", "overview": inbox.Overview{Chats: []inbox.Chat{{ID: "1", Title: "Assistant"}}}}, nil, func() {})
	defer v.Close()
	v.focus = "question"
	v.selected().spec["input"] = obj{"kind": "text", "multiline": true}
	mounted := ui.NewSignal(true)
	mounts := 0
	screen := ui.NewTester(func() {
		mounts++
		c := ui.Current()
		v.selected().autoAtMs = c.Now().UnixMilli() + 10000
		ui.Column().Style(s.Size(s.Fill)).Children(func() { ui.Show(mounted, func() { v.Draw(c) }) })
	}, 390, 800)
	t.Cleanup(screen.Close)
	if !screen.HasText("Use first option in 10s") || screen.Timers() != 1 {
		t.Fatalf("missing deadline: %v, %d timers", screen.Texts(), screen.Timers())
	}
	if err := screen.Click("Your answer"); err != nil {
		t.Fatal(err)
	}
	screen.Type("A")
	screen.Compose("zhong", 5)
	remakes := len(screen.Remakes())
	v.live.steps = []inbox.Step{{Description: "New step"}}
	v.live.requests[0].ready = false
	v.notice = "Updated"
	v.publish()
	screen.Advance(time.Second)
	if !screen.Focused("Your answer") || !screen.HasText("Updated") || !screen.HasText("Use first option in 9s") || mounts != 1 || len(screen.Remakes()) != remakes {
		t.Fatalf("unrelated updates replaced the editor: %v, %v", screen.Texts(), screen.Remakes())
	}
	if err := screen.Click("Send answer"); err != nil {
		t.Fatal(err)
	}
	if v.focus != "question" || !screen.Focused("Your answer") {
		t.Fatal("submitted a marked composition")
	}
	screen.Type("★")
	if v.drafts[v.focus].text != "A★" {
		t.Fatal("lost committed draft")
	}
	mounted.Set(false)
	screen.Frame()
	if v.signals != nil {
		t.Fatal("page retained bindings")
	}
	if len(screen.Untracked()) != 0 || len(screen.OwnedWrites()) != 0 || len(screen.StaticEffects()) != 0 {
		t.Fatalf("untracked reads %v, owned writes %v, static effects %v", screen.Untracked(), screen.OwnedWrites(), screen.StaticEffects())
	}
}

// Count timers without a focused editor or toast, which have their own timers.
func TestApprovalCountdownCleanup(t *testing.T) {
	v := New(t.Context(), nil, obj{"session": "1"}, nil, func() {})
	defer v.Close()
	mounted := ui.NewSignal(true)
	screen := ui.NewTester(func() {
		c := ui.Current()
		v.live.requests[0].autoAtMs = c.Now().UnixMilli() + 10000
		ui.Column().Style(s.Size(s.Fill)).Children(func() { ui.Show(mounted, func() { v.Draw(c) }) })
	}, 390, 800)
	t.Cleanup(screen.Close)
	screen.Advance(time.Second)
	if screen.Timers() != 1 || !screen.HasText("Allow once in 9s") {
		t.Fatalf("missing approval timer: %v, %d timers", screen.Texts(), screen.Timers())
	}
	mounted.Set(false)
	screen.Frame()
	if screen.Timers() != 0 {
		t.Fatalf("retained countdown after unmount: %d", screen.Timers())
	}
}

func TestBoardRefreshKeepsTaskRows(t *testing.T) {
	reply := func(revision int, title string) obj {
		var tasks []obj
		for i := range 30 {
			tasks = append(tasks, obj{"id": i + 1, "revision": revision, "title": title, "status": "in_progress"})
			title = "Other"
		}
		return command("native_module_result", obj{"output": obj{"items": tasks}})
	}
	client := &fake{replies: []obj{reply(1, "First")}}
	post := make(chan func(), 1)
	receive := func() {
		t.Helper()
		select {
		case f := <-post:
			f()
		case <-time.After(3 * time.Second):
			t.Fatal("missing task response")
		}
	}
	v := New(t.Context(), client, nil, func(f func()) { post <- f }, func() {})
	defer v.Close()
	receive()
	screen := newTester(t, v, 390, 844, false)
	screen.Frame()
	if !screen.HasText("First") {
		t.Fatal(screen.Texts())
	}
	before := len(screen.Remakes())
	refresh := func(revision int, title string) {
		client.replies = []obj{reply(revision, title)}
		v.refresh()
		screen.Frame()
		receive()
		screen.Frame()
	}
	for i := range 4 {
		refresh(i+2, "First")
	}
	refresh(6, "Changed")
	for _, r := range screen.Remakes()[before:] {
		if r.Remade() && r.Made > 1 {
			t.Errorf("refresh replaced %d nodes at %s", r.Made, r.At)
		}
	}
	if !screen.HasText("Changed") || screen.HasText("First") {
		t.Fatal(screen.Texts())
	}
	if err := screen.Click("#T-2  Other"); err != nil {
		t.Fatal(err)
	}
	receive()
	if num(v.item, "revision") != 6 {
		t.Fatalf("opened stale task: %#v", v.item)
	}
}
