package mobile

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type receiptClient struct{ wire.Client }

func (receiptClient) Resolve(_ context.Context, id string) (wire.Object, error) {
	return wire.Object{"kind": "queued_turn", "data": wire.Object{"session": "one", "id": id, "revision": 1}}, nil
}

func TestQueueBarKeepsPreviewUntilTranscript(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	ch, err := inbox.Check(t.Context(), receiptClient{}, inbox.Chat{ID: "one"}, "turn")
	if err != nil {
		t.Fatal(err)
	}
	th.chat = ch
	const text = "A delayed message"
	draft := inbox.Draft{Text: text}
	th.submitting, th.sending = &draft, true
	th.items = nil
	a.changed()
	messageCount := func() int {
		n := 0
		for _, s := range v.Texts() {
			if s == text {
				n++
			}
		}
		return n
	}
	var position ui.Rect
	check := func(phase string, sending, canManage bool) {
		t.Helper()
		v.Frame()
		button, ok := v.AccessByRole(ui.RoleButton, "Queue 1")
		if !ok || button.Offscreen || position.H != 0 && position != button.Bounds || v.HasText(text) || v.HasText("Sending") || v.HasText("Sent") || v.HasText("Queued") || v.HasText("Manage queued message") {
			t.Fatalf("%s: missing, displaced or expanded capsule: %v %v", phase, button.Bounds, v.Texts())
		}
		position = button.Bounds
		tap(t, v, "Queue 1")
		if messageCount() != 1 || v.HasText("Sending") != sending || v.HasText("Queued") || v.HasText("Sent") || v.HasText("Manage queued message") != canManage {
			t.Fatalf("%s: wrong queue details or permissions: %v", phase, v.Texts())
		}
		closeActionSheet(t, v, th)
	}
	check("sending", true, false)
	th.submitting, th.sending = nil, false
	th.rememberSubmission(ch, draft)
	a.changed()
	check("receipt", false, false)
	m := inbox.Message{ID: "turn/queued", User: true, Text: text, Queued: true, Turn: "turn", QueueItem: wire.Object{"revision": 1}}
	th.applyTimeline(inbox.Timeline{Items: []inbox.Message{m}, Connected: true})
	a.changed()
	check("queued", false, true)
	if len(th.admitted) != 0 {
		t.Fatal("handoff failed", v.Texts())
	}
	cached := m
	cached.Queued, cached.QueueItem = false, nil
	th.applyTimeline(inbox.Timeline{Items: []inbox.Message{cached}})
	a.changed()
	check("cached", false, false)
	if th.transcriptCount(ch) != 0 {
		t.Fatal("offline queue restored an action or jumped to transcript")
	}
	th.applyTimeline(inbox.Timeline{Items: []inbox.Message{m}, Connected: true})
	th.rememberSubmission(ch, draft)
	if len(th.admitted) != 0 {
		t.Fatal("late receipt duplicated the queue")
	}
	m.ID, m.Queued, m.QueueItem = "turn/input/0/0", false, nil
	th.applyTimeline(inbox.Timeline{Items: []inbox.Message{m}, Connected: true})
	a.changed()
	v.Frame()
	if messageCount() != 1 || v.HasText("Queued") || v.HasText("Queue 1") || v.HasText("Queue 0") || v.HasText("Sent") {
		t.Fatal("queue did not hand off to the transcript", v.Texts())
	}
}

func TestQueueCapsuleKeepsMountWhileDetailsRefresh(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	th.admitted = []inbox.Outgoing{{ID: 1, Text: "Local preview", State: inbox.Sending}}
	a.changed()
	v.Advance(time.Second)
	if !v.HasText("Queue 1") {
		t.Fatal(v.Texts())
	}
	before := len(v.Remakes())
	th.admitted[0].State = inbox.Sent
	a.changed()
	v.Frame()
	th.admitted = nil
	th.items = append(th.items, inbox.Message{ID: "next/queued", User: true, Queued: true, Turn: "next", Text: "Host preview", QueueItem: wire.Object{"revision": 1}})
	a.changed()
	v.Frame()
	for _, run := range v.Remakes()[before:] {
		if run.Remade() && strings.Contains(run.At, "status_bar_view.go:") {
			t.Fatalf("same-count handoff rebuilt collapsed queue: %+v", run)
		}
	}
	tap(t, v, "Queue 1")
	if !v.HasText("Host preview") || !v.HasText("Manage queued message") || v.HasText("Local preview") || v.HasText("Sent") {
		t.Fatal("opened stale queue details", v.Texts())
	}
	last := &th.items[len(th.items)-1]
	last.Text, last.QueueItem = "Updated preview", nil
	a.changed()
	v.Frame()
	if !v.HasText("Updated preview") || v.HasText("Host preview") || v.HasText("Manage queued message") {
		t.Fatal("open queue retained stale details or permissions", v.Texts())
	}
	closeActionSheet(t, v, th)
	th.admitted = []inbox.Outgoing{{ID: 2, Text: "Another message", State: inbox.Waiting}}
	a.changed()
	v.Frame()
	if !v.HasText("Queue 2") || v.HasText("Queue 1") || v.HasText("Updated preview") {
		t.Fatal("count change did not update the collapsed queue", v.Texts())
	}
	checkAppBindings(t, v)
}

func TestFirstLivePageKeepsReaderOnSharedTranscript(t *testing.T) {
	a, v := threadTester(t, 2)
	th := a.thread
	th.opening = true
	th.items = nil
	for i := range 130 {
		id := strconv.Itoa(i)
		th.items = append(th.items, inbox.Message{ID: id, Turn: id, Text: id, User: true})
	}
	a.changed()
	v.Frame()
	th.scroll.ScrollTo(50, testStart)
	v.Frame()
	v.Frame()
	if th.scroll.AtEnd() {
		t.Fatal("test did not leave the bottom")
	}
	th.applyTimeline(inbox.Timeline{Items: th.items, Connected: true})
	a.changed()
	v.Frame()
	v.Frame()
	if th.scroll.AtEnd() {
		t.Fatal("the first live frame pulled the reader to the bottom")
	}
}

func TestQueueCapsuleIsCompactAndAccessible(t *testing.T) {
	defer i18n.Set("en")
	for _, lang := range []string{"en", "zh-CN"} {
		i18n.Set(lang)
		a, v := threadTester(t, 1)
		a.thread.items = []inbox.Message{
			{ID: "one/queued", Turn: "one", User: true, Queued: true, Text: "First note"},
			{ID: "two/queued", Turn: "two", User: true, Queued: true, Text: "Second note"},
		}
		a.changed()
		v.Frame()
		title := "Queue 2"
		if lang == "zh-CN" {
			title = i18n.T("chat_queue") + " 2"
		}
		button, ok := v.AccessByRole(ui.RoleButton, title)
		r := button.Bounds
		if !ok || button.Offscreen || r.X != 13 || r.W < 44 || r.W > 110 || r.H < 44 || v.HasText("First note") || v.HasText("Second note") {
			t.Fatalf("%s: expected a compact left-aligned queue target: %v %v", lang, r, v.Texts())
		}
		testClickAt(v, r.X+r.W/2, r.Y+2)
		v.Advance(260 * time.Millisecond)
		if a.thread.statusPanel != "queue" || !v.HasText("First note") || !v.HasText("Second note") {
			t.Fatalf("%s: full queue target did not open details: %v", lang, v.Texts())
		}
	}
}

func TestQueueBarFollowsHostOrderAndStaysAboveKeyboard(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	before := len(th.items)
	for _, text := range []string{"First note", "Second note"} {
		th.items = append(th.items, inbox.Message{ID: text, Turn: text, User: true, Queued: true, Text: text, QueueItem: wire.Object{"revision": 1}})
	}
	a.changed()
	v.Frame()
	if v.HasText("Second note") || v.HasText("First note") || v.HasText("Queued") || v.HasText("Manage queued message") || th.transcriptCount(th.chat) != before {
		t.Fatal("collapsed queue must only show its count", v.Texts())
	}
	tap(t, v, "Queue 2")
	first, ok := v.Find("First note")
	second, found := v.Find("Second note")
	if !ok || !found || first.Y >= second.Y {
		t.Fatal("missing or reordered queue", first, second, v.Texts())
	}
	tap(t, v, "Manage queued message")
	if th.menu != "queue" || th.statusPanel != "" {
		t.Fatal("queue management stacked two sheets", v.Texts())
	}
	closeActionSheet(t, v, th)
	testResize(v, 320, 620)
	v.SetInsets(48, 0, 276, 0)
	v.Frame()
	queue, ok := v.AccessByRole(ui.RoleButton, "Queue 2")
	input, found := v.Find("Queue a message")
	if !ok || queue.Offscreen || !found || queue.Bounds.Y+queue.Bounds.H > input.Y || input.Y+input.H > 344 {
		t.Fatal("queue or input covered", queue.Bounds, input, v.Texts())
	}
	th.items = th.items[:before]
	a.changed()
	v.Frame()
	if v.HasText("Queue 2") || v.HasText("Queue 0") || v.HasText("Second note") || v.HasText("Manage queued message") || th.statusPanel != "" {
		t.Fatal("stale queue", v.Texts())
	}
}

func TestQueueSingleLineOnNarrowScreen(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	long := strings.Repeat("Long message ", 24)
	multiline := "Second line\r\nwith\tmore\n" + long
	local := "Local\n" + long
	for i, text := range []string{long, multiline} {
		turn := "queued-" + strconv.Itoa(i)
		th.items = append(th.items, inbox.Message{ID: turn + "/queued", Turn: turn, User: true, Queued: true, Text: text, QueueItem: wire.Object{"revision": 1}})
	}
	th.admitted = []inbox.Outgoing{{ID: 1, State: inbox.Waiting, Text: local}}
	a.changed()
	testResize(v, 320, 640)
	tap(t, v, "Queue 3")
	if v.HasText("Queued") || v.HasText("Waiting to send") || !v.HasText("Edit") {
		t.Fatal("redundant status or missing local action", v.Texts())
	}
	var rows []ui.Rect
	for _, text := range []string{long, multiline, local} {
		r, ok := v.Find(previewLine(text))
		if !ok || r.W <= 0 || r.H <= 0 || r.H > 26 || r.X+r.W > 320-44 {
			t.Fatal("queue preview wrapped or obscured its action", r, v.Texts())
		}
		if len(rows) > 0 && r.Y-rows[len(rows)-1].Y != queueRowHeight {
			t.Fatal("queue messages must occupy consecutive single rows", rows, r)
		}
		rows = append(rows, r)
	}
	var actions int
	var second ui.Rect
	for _, el := range v.AccessAll() {
		if el.Role != ui.RoleButton || el.Name != "Manage queued message" {
			continue
		}
		r := el.Bounds
		if el.Offscreen || r.W < 44 || r.H < 44 || r.X+r.W > 320 {
			t.Fatal("inaccessible queue management arrow", r)
		}
		actions++
		if y := r.Y + r.H/2; y >= rows[1].Y && y < rows[1].Y+rows[1].H {
			second = r
		}
	}
	if actions != 2 || second.X < rows[1].X+rows[1].W {
		t.Fatal("management arrows do not match the queue rows", actions, second, rows)
	}
	testClickAt(v, second.X+2, second.Y+second.H/2)
	v.Advance(300 * time.Millisecond)
	if th.queueTurn != "queued-1" || th.statusPanel != "" || !v.HasText(previewLine(multiline)) || !v.HasText("Send now") || !v.HasText("Withdraw") {
		t.Fatal("wrong message or missing management details", th.queueTurn, v.Texts())
	}
}

func TestQueueAttachmentsShareOneRowAndOpenReader(t *testing.T) {
	a, v := threadTester(t, 1)
	v.SetSystemMenus(true)
	th := a.thread
	file, photo := sampleAttachment("files"), sampleAttachment("photos")
	th.items = []inbox.Message{
		{ID: "one/queued", Turn: "one", Worktree: "tree", User: true, Queued: true, Files: []inbox.Attachment{file}, QueueItem: wire.Object{"revision": 1}},
		{ID: "two/queued", Turn: "two", Worktree: "tree", User: true, Text: "See\nfiles", Files: []inbox.Attachment{photo, file}},
	}
	a.changed()
	testResize(v, 320, 640)
	tap(t, v, "Queue 2")
	first, ok := v.Find(file.Name())
	second, found := v.Find(photo.Name() + " +1  See files")
	if !ok || !found || second.Y-first.Y != queueRowHeight || first.H > 26 || second.H > 26 || v.HasText(attachmentSize(file)) || v.HasText("Queued") {
		t.Fatal("attachment cards displaced queue summaries", first, second, v.Texts())
	}
	checkReader := func(turn string) {
		t.Helper()
		p := a.reader
		if p == nil || p.attachment == nil || p.attachment.Name() != file.Name() || p.source.Turn != turn || p.source.Worktree != "tree" || th.menu != "" {
			t.Fatal("attachment did not open in the original reader", turn, v.Texts())
		}
		a.back()
		v.Advance(300 * time.Millisecond)
		if a.reader != nil || th.statusPanel != "queue" {
			t.Fatal("return from preview lost the queue")
		}
	}
	tap(t, v, "Preview "+file.Name())
	checkReader("one")
	tap(t, v, "Preview "+photo.Name()+" +1")
	if err := v.ChooseMenuItem(file.Name()); err != nil {
		t.Fatal("second attachment unavailable", err, v.Menu())
	}
	checkReader("two")
	tap(t, v, "Manage queued message")
	if th.queueTurn != "one" || !v.HasText(file.Name()) || !v.HasText("Withdraw") {
		t.Fatal("attachment preview replaced management", v.Texts())
	}
}

func TestChecklistStaysOpenAcrossLiveSnapshotAndKeyboard(t *testing.T) {
	th := &thread{}
	m := inbox.Message{ID: "task/status", Turn: "task", Steps: []inbox.Step{
		{Description: "Inspect", State: "completed"}, {Description: "Verify", State: "in_progress"},
	}, Completed: 1}
	v, publish := checklistTester(t, th, &m)
	var y float32
	for i, h := range []int{700, 700, 320, 700} {
		m.Running = i == 1 || i == 2
		if i == 2 {
			m.ID = "task/row/0/0"
		}
		if i == 3 {
			m.Steps[1].State, m.Completed = "completed", 2
		}
		publish()
		testResize(v, 390, h)
		v.Frame()
		r, ok := v.Find("Verify")
		if !ok || !v.HasText("Inspect") || i > 0 && y != r.Y {
			t.Fatalf("checklist moved or folded at step %d: %v %v", i, r, v.Texts())
		}
		y = r.Y
	}
}
