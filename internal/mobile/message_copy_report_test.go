package mobile

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sailry/sailry-code/internal/mobile/document"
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

func TestStreamingReportRetainsCodeUntilComplete(t *testing.T) {
	const initial = "```report\n{\"projects\":[{\"name\":\"Fixture\",\"summary\":\""
	text := ui.NewSignal(initial)
	var parts func() []messagePart
	v := newTester(t, func(c *ui.Context) {
		opts := (document.Links{}).Markdown(c)
		parts = messageBlocks(opts)
		ui.Column().Style(s.Size(s.Fill)).Children(func() { markdown.Stream(text, false, opts) })
	}, 390, 650)
	v.Frame()
	v.Frame()
	start := len(v.Remakes())
	for range 8 {
		text.Set(text.Peek() + " test")
		v.Frame()
	}
	if rows := parts(); len(rows) != 1 || !strings.HasSuffix(rows[0].text, strings.Repeat(" test", 8)) {
		t.Fatalf("unfinished report lost streamed code: %+v", rows)
	}
	for _, r := range v.Remakes()[start:] {
		if r.Remade() && strings.Contains(r.At, "viewport/markdown.go:") {
			t.Fatalf("streaming replaced the report code block: %+v", r)
		}
	}
	text.Set(text.Peek() + "\"}]}\n```")
	v.Frame()
	p := parts()
	if !v.HasText("Fixture") || len(p) == 0 || p[0].text != "Fixture" {
		t.Errorf("text=%v, parts=%+v", v.Texts(), p)
	}
	checkAppBindings(t, v)
}
