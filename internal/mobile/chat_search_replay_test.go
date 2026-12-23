package mobile

import (
	"fmt"
	"testing"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func TestMobileHistoryWhileSearchOpen(t *testing.T) {
	snapshot := chatStreamSnapshots(4096)[0]
	a, v := mountStream(t, snapshot)
	th := a.thread
	th.draft = "Retain draft"
	tap(t, v, "Chat settings")
	tap(t, v, "Search this chat")
	tap(t, v, "Find messages")
	v.Type("Message 2048")
	v.Advance(time.Second)
	if !v.HasText("Message 2048") {
		t.Fatal("missing search hit", v.Texts())
	}
	for i := range 5 {
		before := v.Stats().Made
		older := make([]inbox.Message, 64)
		for j := range older {
			id := fmt.Sprintf("older-%d-%d", i, j)
			older[j] = inbox.Message{ID: id, Turn: id, Text: "Seen earlier"}
		}
		snapshot.Items = append(older, snapshot.Items...)
		snapshot.Items[len(snapshot.Items)-1].Text += "!"
		th.applyTimeline(snapshot)
		a.changed()
		v.Advance(80 * time.Millisecond)
		if made := v.Stats().Made - before; made != 0 {
			t.Errorf("page %d created %d nodes for an unchanged search result", i, made)
		}
	}
	tap(t, v, "Message 2048")
	if _, ok := v.Find("Message 2048"); !ok || th.menu != "" || th.scroll.AtEnd() || th.draft != "Retain draft" {
		t.Fatalf("lost match or draft after prepend: %q %v", th.menu, v.Texts())
	}
	checkAppBindings(t, v)
}
