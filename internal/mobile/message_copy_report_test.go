package mobile

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func TestMessageReportLateCleanup(t *testing.T) {
	old, next := ui.NewSignal(true), ui.NewSignal(false)
	var parts func() []messagePart
	v := newTester(t, func(c *ui.Context) {
		md := viewport.Markdown(c.Theme())
		parts = messageBlocks(md)
		// Both views put their report at block 1. Mount the replacement
		// before disposing of the old view, independent of scheduler order.
		ui.Column().Style(s.Size(s.Fill)).Children(func() {
			ui.Show(old, func() { markdown.View("```report\n{\"projects\":[{\"name\":\"Before\"}]}\n```", md) })
			ui.Show(next, func() { markdown.View("```report\n{\"projects\":[{\"name\":\"After\"}]}\n```", md) })
		})
	}, 390, 640)
	check := func(want string) {
		t.Helper()
		v.Frame()
		got := parts()
		if len(got) != 1 || got[0].text != want || got[0].bounds().Empty() {
			t.Fatalf("expected a mounted %q label, got %+v", want, got)
		}
	}
	check("Before")
	next.Set(true)
	check("After")
	old.Set(false)
	check("After")
	next.Set(false)
	v.Frame()
	if got := parts(); len(got) != 0 {
		t.Fatalf("unmounted report left selectable labels: %+v", got)
	}
}
