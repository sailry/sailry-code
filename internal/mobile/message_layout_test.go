package mobile

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func TestChatReplyRightGutter(t *testing.T) {
	a, v := threadTester(t, 2)
	body := strings.Repeat("A long reply that wraps. ", 4) + "Done."
	file := sampleAttachment("files")
	a.thread.items = []inbox.Message{
		{ID: "prompt", Turn: "t", User: true, Text: "Question"},
		{ID: "reply", Turn: "t", Text: "**Summary**\n\n" + body, Files: []inbox.Attachment{file},
			Deliveries: []inbox.Publication{{Name: "guide.md", Path: "guide.md"}}},
	}
	a.changed()
	for _, width := range []int{320, 390} {
		testResize(v, width, 844)
		v.Frame()
		right := float32(width) - 17
		if r, ok := v.Find("Question"); !ok || r.X+r.W != right {
			t.Fatalf("%d: outgoing bubble moved: %v", width, r)
		}
		// Allow one point for rounding the 13% inset inside the list gutters.
		replyRight := right - (right-17)*0.13
		r, ok := v.Find(body)
		t.Logf("%d: wrapped reply right gutter %.1f", width, float32(width)-(r.X+r.W+14))
		if !ok || r.X != 17+14 || r.H < 40 || r.X+r.W+14 > replyRight+1 {
			t.Fatalf("%d: unexpected wrapped Markdown bounds: %v", width, r)
		}
		for _, name := range []string{attachmentName(file), "guide.md"} {
			button, ok := v.AccessByRole(ui.RoleButton, i18n.With("attachment_preview_name", "file", name))
			r := button.Bounds
			if !ok || r.X != 17 || r.X+r.W > replyRight+1 {
				t.Fatalf("%d: unexpected %s preview bounds: %v", width, name, r)
			}
		}
	}
}
