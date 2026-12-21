//go:build mobileui

package mobile

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func selectReplyWord(t *testing.T, source, line, word string) (*app, *ui.Tester, *messageSelection) {
	t.Helper()
	a, v := threadTester(t, 2)
	a.thread.items = []inbox.Message{{ID: "msg", Turn: "t", Text: source}}
	a.changed()
	v.Frame()
	v.Advance(time.Second)
	r, ok := v.Find(line)
	if !ok {
		t.Fatalf("missing %q: %v", line, v.Texts())
	}
	holdMessageText(v, r.X+10, r.Center().Y)
	m := a.thread.selection
	if m == nil || m.selected() != word {
		t.Fatalf("expected %q after hold on %q, selection=%+v", word, line, m)
	}
	return a, v, m
}

func dragMessageHandle(v *ui.Tester, m *messageSelection, start bool, target ui.Point) {
	knob, offset := m.caret(m.end, true), float32(12)
	y := knob.Y + knob.H + 5
	if start {
		knob, offset = m.caret(m.start, false), -12
		y = knob.Y - 5
	}
	testFingerDown(v, knob.X+1, y)
	testFingerMove(v, target.X, target.Y+offset)
	testFingerUp(v, target.X, target.Y+offset)
	v.Frame()
}

func TestMessageLongPressParagraphBoundary(t *testing.T) {
	const source = "First\n\nSecond"
	for _, tc := range []struct {
		word  string
		start bool
	}{{"First", true}, {"Second", false}} {
		t.Run(tc.word, func(t *testing.T) {
			a, v, m := selectReplyWord(t, source, tc.word, tc.word)
			first, last := m.parts[0].r, m.parts[1].r
			// Move both handles toward the same break, one on either side.
			// The second move must not leave just a synthetic separator.
			startOfSecond := ui.Point{X: last.X, Y: last.Center().Y}
			endOfFirst := ui.Point{X: first.X + first.W - 1, Y: first.Center().Y}
			if tc.start {
				dragMessageHandle(v, m, false, startOfSecond)
				dragMessageHandle(v, m, true, endOfFirst)
			} else {
				dragMessageHandle(v, m, true, endOfFirst)
				dragMessageHandle(v, m, false, startOfSecond)
			}
			if m.selected() != tc.word || a.thread.selection != m {
				t.Fatal("a paragraph separator replaced the word")
			}
			if tc.start {
				touchSelectionAction(t, v, i18n.T("common_copy"))
				if v.Clipboard() != tc.word {
					t.Fatalf("copied %q", v.Clipboard())
				}
			} else {
				touchSelectionAction(t, v, i18n.T("message_quote"))
				if a.thread.quote == nil || a.thread.quote.text != tc.word {
					t.Fatalf("quote=%+v", a.thread.quote)
				}
			}
		})
	}
}

func TestMessageSelectionUnmountedBlocks(t *testing.T) {
	a, v, m := selectReplyWord(t, "First\n\nSecond", "Second", "Second")
	first, last := &m.parts[0], &m.parts[1]
	if m.caret(last.at, false).Intersect(last.r).Empty() || m.caret(last.at, true).Intersect(first.r).Empty() {
		t.Fatal("wrong caret affinity at a paragraph break")
	}
	// Replacing a bounds callback doesn't dirty the tree like an actual
	// unmount does. Request a paint so MyGo runs the overlay's AfterFrame.
	unmount := func(part *messagePart) {
		part.bounds = func() ui.Rect { return ui.Rect{} }
		m.body.Repaint()
		v.Frame()
	}
	unmount(first)
	if m.nearest(ui.Point{}) != last || !m.caret(0, false).Empty() || m.selected() != "Second" {
		t.Fatal("unmounted paragraph captured a hit or moved the selection")
	}
	unmount(last)
	v.Frame()
	m.word(ui.Point{})
	m.drag(ui.Point{}, true)
	if a.thread.selection != nil || m.nearest(ui.Point{}) != nil || !m.caret(m.end, true).Empty() || v.HasText(i18n.T("chat_select_all")) {
		t.Fatal("no visible endpoints should dismiss the selection")
	}
}

func TestMessageLongPressReport(t *testing.T) {
	defer i18n.Set(i18n.Language())
	i18n.Set("en")
	for _, tc := range []struct{ health, label, word string }{
		{"", "", ""},
		{"on_track", i18n.T("report_health_on_track"), "On"},
		{"at_risk", i18n.T("report_health_at_risk"), "At"},
		{"off_track", i18n.T("report_health_off_track"), "Off"},
	} {
		name, field, heading := "no_health", "", "Atlas"
		if tc.health != "" {
			name, field = tc.health, `,"health":"`+tc.health+`"`
			heading += "\n\n" + tc.label
		}
		source := "Intro\n\n```report\n" + `{"projects":[{"project":"hidden-id","name":"Atlas"` + field + `,"summary":"Ready now","done":["Checked"]}]}` + "\n```\n\nAfter"
		t.Run(name, func(t *testing.T) {
			if tc.health != "" {
				t.Run("label", func(t *testing.T) {
					selectReplyWord(t, source, tc.label, tc.word)
				})
			}
			checkReportSelection(t, source, heading)
		})
	}
}

func checkReportSelection(t *testing.T, source, heading string) {
	t.Helper()
	for _, mode := range []string{"word", "cross", "all"} {
		t.Run(mode, func(t *testing.T) {
			line, word, want := "Ready now", "Ready", "Ready"
			if mode == "cross" {
				line, word = "Intro", "Intro"
			}
			_, v, m := selectReplyWord(t, source, line, word)
			switch mode {
			case "cross":
				last, ok := v.Find("After")
				if !ok {
					t.Fatal(v.Texts())
				}
				dragMessageHandle(v, m, false, ui.Point{X: last.X + last.W - 1, Y: last.Center().Y})
				want = "Intro\n\n" + heading + "\n\nReady now\n\n" + i18n.T("report_done") + "\n\n• Checked\n\nAfter"
			case "all":
				touchSelectionAction(t, v, i18n.T("chat_select_all"))
				want = source
			}
			touchSelectionAction(t, v, i18n.T("common_copy"))
			if got := v.Clipboard(); got != want {
				t.Fatalf("%s copied %q, want %q", mode, got, want)
			}
		})
	}
}

func TestMessageLongPressInlineText(t *testing.T) {
	const source = "Start\n\nA ![**plot**](chart.png) and ![](empty.png)\n\nSee[^b] and [^a]\n\nUse <node>x</node><br><b>bold</b> <img alt=\"x &amp; y\">\n\n```go\n\tword\n```\n\nFinish\n\n[^a]: first\n[^b]: second"
	const want = "Start\n\nA [plot] and [image]\n\nSee[2] and [1]\n\nUse <node>x</node>\nbold [x & y]\n\n\tword\n\nFinish"
	_, v, m := selectReplyWord(t, source, "Start", "Start")
	if len(m.parts) < 5 || m.parts[4].text != "\tword" || m.parts[4].layout == nil || m.parts[4].layout.Params.Style.TabSize != 4 {
		t.Fatal("selection did not use the rendered code's four-column tabs")
	}
	last, ok := v.Find("Finish")
	if !ok {
		t.Fatal(v.Texts())
	}
	dragMessageHandle(v, m, false, ui.Point{X: last.X + last.W - 1, Y: last.Center().Y})
	touchSelectionAction(t, v, i18n.T("common_copy"))
	if got := v.Clipboard(); got != want {
		t.Fatalf("cross-paragraph copy %q, want %q", got, want)
	}
}
