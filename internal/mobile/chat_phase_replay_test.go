package mobile

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func TestMobileStreamPhasesRetainReply(t *testing.T) {
	initial := chatStreamSnapshots(4096)[0]
	tail := &initial.Items[len(initial.Items)-1]
	tail.Text = "| Check | Result |\n|---|---|\n" + strings.Repeat("| File | Ready |\n", 18) + "\nWorking"
	a, v := mountStream(t, initial)
	th := a.thread
	list := th.scroll.list
	r, ok := v.Find("Working")
	if !ok {
		t.Fatal("missing selection target")
	}
	testPress(v, r.X+1, r.Y+r.H/2)
	testMove(v, r.X+r.W-1, r.Y+r.H/2)
	testRelease(v, r.X+r.W-1, r.Y+r.H/2)
	for cycle := range 3 {
		for _, step := range []string{"thinking", "reading", "done", "stop", "generating"} {
			next := initial
			next.Items = slices.Clone(initial.Items)
			m := &next.Items[len(next.Items)-1]
			th.stopped = ""
			if step != "generating" {
				next.ThinkingTurn = m.Turn
			}
			if step == "reading" || step == "done" {
				m.Activity = []inbox.Activity{{Kind: "read", Count: 2, Running: step == "reading"}}
			}
			if step == "stop" {
				th.stopped = m.Turn
			}
			th.applyTimeline(next)
			a.changed()
			v.Advance(80 * time.Millisecond)
			thinking, reading := step == "thinking" || step == "done", step == "reading" || step == "done"
			if !v.HasText("Working") || !v.HasText("Ready") || list != th.scroll.list || !th.scroll.AtEnd() ||
				v.HasText(i18n.T("chat_thinking")) != thinking || v.HasText("Read 2 files") != reading {
				t.Fatalf("phase %s lost content or follow state in cycle %d: %v", step, cycle, v.Texts())
			}
			v.Command("copy")
			v.Frame()
			if !strings.Contains(v.Clipboard(), "Working") {
				t.Fatalf("phase %s lost selection: %q", step, v.Clipboard())
			}
			v.SetClipboard("")
		}
	}
	checkAppBindings(t, v)
}
