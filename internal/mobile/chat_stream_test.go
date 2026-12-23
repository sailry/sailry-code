package mobile

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

// Replay eight immutable snapshots in a loop: seven token appends, then
// restart the reply. Transport and snapshot creation are outside the timing.
func chatStreamSnapshots(n int) []inbox.Timeline {
	items := make([]inbox.Message, n)
	for i := range items {
		items[i] = inbox.Message{ID: fmt.Sprintf("item-%d", i), Turn: fmt.Sprintf("turn-%d", i/2), User: i%2 == 0, Text: fmt.Sprintf("Message %d", i)}
	}
	items[n-1].Running = true
	frames := make([]inbox.Timeline, 8)
	for i := range frames {
		rows := slices.Clone(items)
		rows[n-1].Text = "**Progress**\n\nWorking" + strings.Repeat(" go", i)
		frames[i] = inbox.Timeline{Connected: true, Items: rows}
	}
	return frames
}

func mountStream(t testing.TB, initial inbox.Timeline) (*app, *ui.Tester) {
	t.Helper()
	a := newApp()
	t.Cleanup(a.reset)
	a.startDemo()
	a.openThread(a.overview.Chats[2])
	a.thread.applyTimeline(initial)
	v := newTester(t, a.view, 390, 844)
	v.SetInsets(48, 0, 34, 0)
	v.Advance(time.Second)
	if !a.thread.scroll.AtEnd() || !v.HasText("Working") {
		t.Fatalf("stream not visible at mount: %v", v.Texts())
	}
	return a, v
}

func BenchmarkMobileChatStream(b *testing.B) {
	for _, n := range []int{128, 8192} {
		for _, mode := range []string{"following", "reading", "notify"} {
			b.Run(fmt.Sprintf("%s/%d", mode, n), func(b *testing.B) {
				frames := chatStreamSnapshots(n)
				a, v := mountStream(b, frames[0])
				th := a.thread
				if mode == "reading" {
					th.scroll.ScrollTo(n/2, testStart)
					v.Advance(time.Second)
					// Settle the one-time new-message badge outside the sample.
					th.applyTimeline(frames[len(frames)-1])
					a.changed()
					v.Advance(time.Second)
					if th.scroll.AtEnd() || !v.HasText(fmt.Sprintf("Message %d", n/2)) {
						b.Fatal("missing historical row")
					}
				}
				before := v.Stats()
				b.ReportAllocs()
				i := 0
				for b.Loop() {
					if mode != "notify" {
						i = (i + 1) % len(frames)
						th.applyTimeline(frames[i])
					}
					a.changed()
					v.Frame()
				}
				after := v.Stats()
				b.ReportMetric(float64(after.Made-before.Made)/float64(b.N), "nodes/op")
				b.ReportMetric(float64(after.Bindings-before.Bindings)/float64(b.N), "bindings/op")
				if mode == "following" {
					v.Advance(time.Second)
					if !th.scroll.AtEnd() || !v.HasText("Working"+strings.Repeat(" go", i)) {
						b.Fatal("latest token missing", v.Texts())
					}
				}
			})
		}
	}
}

func TestChatStreamRetainsRowsAndReleasesList(t *testing.T) {
	frames := chatStreamSnapshots(4096)
	a, v := mountStream(t, frames[0])
	th := a.thread
	list := th.scroll.list
	if list == nil || v.HasText("Message 0") {
		t.Fatal("transcript did not virtualize")
	}
	// Keep a real selection in the previous reply while the active row streams.
	r, ok := v.Find("Message 4093")
	if !ok {
		t.Fatal(v.Texts())
	}
	testPress(v, r.X+1, r.Y+r.H/2)
	testMove(v, r.X+r.W-1, r.Y+r.H/2)
	testRelease(v, r.X+r.W-1, r.Y+r.H/2)
	before := len(v.Remakes())
	for i, frame := range frames[1:] {
		// Tool metadata is not part of the displayed reply. A new host
		// snapshot must not drop that row's Markdown selection.
		frame.Items[4093].Tools = []string{fmt.Sprintf("tool-%d", i)}
		th.applyTimeline(frame)
		a.changed()
		v.Frame()
	}
	v.Advance(time.Second)
	if th.scroll.list != list || !th.scroll.AtEnd() || !v.HasText("Working"+strings.Repeat(" go", len(frames)-1)) {
		t.Fatal("lost stream or follow state", v.Texts())
	}
	for _, run := range v.Remakes()[before:] {
		if run.Remade() && strings.Contains(run.At, "chat_view.go:") {
			t.Fatalf("token remounted chat content: %+v", run)
		}
	}
	v.Command("copy")
	v.Frame()
	if !strings.Contains(v.Clipboard(), "Message") {
		t.Fatalf("lost selection: %q", v.Clipboard())
	}
	th.scroll.ScrollTo(2000, testStart)
	v.Advance(time.Second)
	anchor, ok := v.Find("Message 2000")
	if !ok || th.scroll.AtEnd() {
		t.Fatal("did not reach history")
	}
	th.applyTimeline(frames[0])
	a.changed()
	v.Advance(time.Second)
	if !v.HasText(i18n.T("chat_new_messages")) {
		t.Fatal("no new-message badge while reading history")
	}
	made := v.Stats().Made
	for _, frame := range frames[1:] {
		th.applyTimeline(frame)
		a.changed()
		v.Frame()
	}
	if after, ok := v.Find("Message 2000"); !ok || anchor != after || v.Stats().Made != made || th.scroll.list != list {
		t.Fatalf("background stream rebuilt history or shifted anchor: %v -> %v, made %d nodes", anchor, after, v.Stats().Made-made)
	}
	// An edit with unchanged IDs must still update its row, but not the
	// neighboring messages. Exercise a replacement snapshot, not a remount.
	updated := slices.Clone(th.items)
	updated[2000].Text = "Corrected question"
	before = len(v.Remakes())
	th.applyTimeline(inbox.Timeline{Items: updated, Connected: true})
	a.changed()
	v.Frame()
	if !v.HasText("Corrected question") || v.HasText("Message 2000") || th.scroll.list != list {
		t.Fatal("same-key correction did not reach the mounted row", v.Texts())
	}
	remade := 0
	for _, run := range v.Remakes()[before:] {
		if run.Remade() && strings.Contains(run.At, "chat_view.go:") {
			remade += run.Runs
		}
	}
	if remade > 1 {
		t.Fatalf("single correction rebuilt %d rows", remade)
	}
	a.openThread(a.overview.Chats[3])
	a.changed()
	v.Advance(time.Second)
	if th.ctx.Err() == nil || list.Valid() || th.scroll.list != nil || th.scroll.owner != nil || a.thread.scroll.list == nil {
		t.Fatal("old transcript retained after switching sessions")
	}
	checkAppBindings(t, v)
}

func TestMobileToolProgressRetainsMessages(t *testing.T) {
	initial := chatStreamSnapshots(1024)[0]
	a, v := mountStream(t, initial)
	th := a.thread
	work := inbox.Message{ID: "work", Turn: initial.Items[1023].Turn, Running: true, Activity: []inbox.Activity{{Kind: "read", Count: 1, Running: true}}}
	publish := func(items []inbox.Message) {
		th.applyTimeline(inbox.Timeline{Items: items, Connected: true})
		a.changed()
		v.Frame()
	}
	checkRows := func(before int) {
		t.Helper()
		for _, run := range v.Remakes()[before:] {
			if run.Remade() && strings.Contains(run.At, "chat_view.go:") {
				t.Errorf("unrelated message replacement: %+v", run)
				return
			}
		}
	}
	items := slices.Clone(initial.Items)
	items[1023].Running = false
	publish(items)
	v.Advance(time.Second)
	before := len(v.Remakes())
	items = append(items, work)
	publish(items)
	checkRows(before)
	v.Advance(time.Second)
	before = len(v.Remakes())
	made := v.Stats().Made
	for count := 2; count <= 12; count++ {
		updated := slices.Clone(items)
		updated[1024].Activity = []inbox.Activity{{Kind: "read", Count: count, Running: true}}
		publish(updated)
		if !v.HasText(fmt.Sprintf("Read %d files", count)) {
			t.Fatal(v.Texts())
		}
	}
	if n := v.Stats().Made - made; n != 0 {
		t.Errorf("tool count alone made %d nodes", n)
	}
	checkRows(before)
	before = len(v.Remakes())
	items[1024].Activity = []inbox.Activity{{Kind: "read", Count: 12}, {Kind: "command", Count: 1, Running: true}}
	publish(items)
	if !v.HasText("Read 12 files") || !v.HasText("Ran 1 command") {
		t.Fatal(v.Texts())
	}
	checkRows(before)
	checkAppBindings(t, v)
}

func TestMobileSameLengthSnapshotChangesTranscriptKeys(t *testing.T) {
	frame := chatStreamSnapshots(128)[0]
	a, v := mountStream(t, frame)
	before := v.Stats().Made
	for range 12 {
		a.changed()
		v.Frame()
	}
	if extra := v.Stats().Made - before; extra != 0 {
		t.Fatalf("unchanged transcript created %d nodes", extra)
	}
	// A new snapshot may replace an interior ID at the same position,
	// while still having exactly the same number of visible messages.
	frame.Items = slices.Clone(frame.Items)
	frame.Items[126].ID = "replacement"
	frame.Items[126].Text = "Replaced question"
	a.thread.applyTimeline(frame)
	a.changed()
	v.Frame()
	if !v.HasText("Replaced question") || v.HasText("Message 126") || !v.HasText("Working") {
		t.Fatalf("stale row keys after a replacement: %v", v.Texts())
	}
	checkAppBindings(t, v)
}
