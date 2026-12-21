//go:build mobileui

// Test the same MyGo touch handling as the Android and iOS packages.
package mobile

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func holdMessageText(v *ui.Tester, x, y float32) {
	testFingerDown(v, x, y)
	v.Advance(650 * time.Millisecond)
	v.Frame()
	testFingerUp(v, x, y)
	v.Advance(400 * time.Millisecond)
	v.Frame()
}

func touchSelectionAction(t *testing.T, v *ui.Tester, name string) {
	t.Helper()
	r, ok := v.Find(name)
	if !ok {
		t.Fatalf("missing %q: %v", name, v.Texts())
	}
	p := r.Center()
	testFingerDown(v, p.X, p.Y)
	v.Advance(50 * time.Millisecond)
	testFingerUp(v, p.X, p.Y)
	v.Advance(400 * time.Millisecond)
	v.Frame()
}

func TestMessageLongPressCopy(t *testing.T) {
	for _, tc := range []struct {
		name, text, visible     string
		user, running, archived bool
	}{
		{"outgoing", "Copy my message", "Copy my message", true, false, false},
		{"markdown", "**Summary**\n\nLine two\n\n`code`", "Line two", false, false, false},
		{"code", "Example:\n\n```go\npackage sample\n```", "package sample", false, false, false},
		{"stream", "Partial reply", "Partial reply", false, true, false},
		{"archive", "Archived answer", "Archived answer", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, v := threadTester(t, 2)
			th := a.thread
			th.draft = "do not replace"
			th.chat.ReadOnly, a.overview.Chats[2].ReadOnly = tc.archived, tc.archived
			th.items = []inbox.Message{{ID: "msg", Turn: "t", User: tc.user, Running: tc.running, Text: tc.text}}
			a.changed()
			v.Frame()
			v.Advance(time.Second)
			r, ok := v.Find(tc.visible)
			if !ok {
				t.Fatal(v.Texts())
			}
			holdMessageText(v, r.X+22, r.Y+r.H/2)
			if th.menu != "" || th.selection == nil || th.selection.text != tc.text {
				t.Fatalf("missing in-place selection: %q %v", th.menu, v.Texts())
			}
			if after, ok := v.Find(tc.visible); !ok || after != r {
				t.Fatalf("long press moved the text: %+v -> %+v", r, after)
			}
			if actions, _ := v.EditMenu(); len(actions) > 0 {
				t.Fatalf("duplicate native menu: %v", actions)
			}
			if tc.running {
				th.items[0].Text += " arrived later"
				a.changed()
				v.Frame()
				v.Advance(time.Second)
				if !v.HasText(th.items[0].Text) {
					t.Fatalf("selection stopped the stream: %v", v.Texts())
				}
			}
			touchSelectionAction(t, v, i18n.T("chat_select_all"))
			touchSelectionAction(t, v, i18n.T("common_copy"))
			if v.Clipboard() != tc.text || th.selection != nil || th.menu != "" || th.draft != "do not replace" {
				t.Fatalf("clipboard=%q menu=%q snapshot=%v draft=%q", v.Clipboard(), th.menu, th.selection, th.draft)
			}
		})
	}
}

func TestMessageLongPressSelection(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"word", "selection"},
		{"drag", "selection here\nnext line"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, v := threadTester(t, 2)
			testResize(v, 320, 690)
			// Non-BMP prefix distinguishes rune, byte and UTF-16 offsets.
			const text = "Hi🌐 selection here\nnext line"
			a.thread.items = []inbox.Message{{ID: "msg", Turn: "t", User: true, Text: text}}
			a.changed()
			v.Frame()
			v.Advance(time.Second)
			r, ok := v.Find(text)
			if !ok {
				t.Fatal(v.Texts())
			}
			holdMessageText(v, r.X+70, r.Y+21)
			m := a.thread.selection
			if m == nil || m.selected() != "selection" {
				t.Fatalf("one hold did not select the word: %+v %v", m, v.Texts())
			}
			if tc.name == "drag" {
				// Drag the end handle from the first word to the end of line two.
				knob := m.caret(m.end, true)
				testFingerDown(v, knob.X, knob.Y+knob.H+5)
				testFingerMove(v, r.X+r.W, r.Y+r.H-10)
				testFingerUp(v, r.X+r.W, r.Y+r.H-10)
				v.Frame()
			}
			v.SetClipboard("unchanged")
			v.Type("ignored")
			v.Command("paste")
			v.Frame()
			if a.thread.items[0].Text != text || a.thread.selection != m {
				t.Fatal("read-only message was edited")
			}
			v.FailClipboard(errors.New("clipboard busy"))
			touchSelectionAction(t, v, i18n.T("common_copy"))
			if v.Clipboard() != "unchanged" || a.thread.selection != m || !v.HasText(i18n.T("common_copy")) {
				t.Fatal("failed write lost the selection or clipboard")
			}
			v.FailClipboard(nil)
			if tc.name == "word" {
				testResize(v, 690, 320)
				v.SetInsets(0, 44, 21, 44)
				v.Frame()
				v.Advance(time.Second)
			}
			copyButton, ok := v.AccessByRole(ui.RoleButton, i18n.T("common_copy"))
			if !ok {
				t.Fatal("selection button missing")
			}
			r = copyButton.Bounds
			testFingerDown(v, r.X+r.W/2, r.Y+r.H/2)
			v.Advance(50 * time.Millisecond)
			testFingerUp(v, r.X+r.W/2, r.Y+r.H/2)
			v.Advance(400 * time.Millisecond)
			if got := v.Clipboard(); got != tc.want {
				t.Fatalf("copied %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMessageLongPressChinese(t *testing.T) {
	defer i18n.Set(i18n.Language())
	i18n.Set("zh-CN")
	a, v := threadTester(t, 2)
	testResize(v, 320, 640)
	text := i18n.T("image_save_original")
	th := a.thread
	th.items = []inbox.Message{{ID: "msg", User: true, Text: text}}
	a.changed()
	v.Frame()
	v.Advance(time.Second)
	r, ok := v.Find(text)
	if !ok || i18n.Language() != "zh-CN" || len([]rune(text)) < 2 {
		t.Fatal("missing localized bubble", v.Texts())
	}
	holdMessageText(v, r.X+18, r.Y+r.H/2)
	if m := th.selection; m == nil || m.selected() != string([]rune(text)[0]) {
		t.Fatal("long press did not isolate the first ideograph")
	}
	touchSelectionAction(t, v, i18n.T("message_quote"))
	if th.selection != nil || th.quote == nil || th.quote.text != string([]rune(text)[0]) {
		t.Fatal("quoted more than the selection")
	}
	tap(t, v, i18n.T("message_remove_quote"))
	if th.quote != nil {
		t.Fatal("could not cancel localized quote")
	}
}

func TestMessageLongPressQuote(t *testing.T) {
	a, v := threadTester(t, 2)
	th := a.thread
	th.draft = "unfinished"
	th.items = []inbox.Message{{ID: "reply", Turn: "t", Text: "**First** word\n\nLast line"}}
	a.changed()
	v.Frame()
	v.Advance(time.Second)
	r, ok := v.Find("Last line")
	if !ok {
		t.Fatal(v.Texts())
	}
	holdMessageText(v, r.X+13, r.Y+r.H/2)
	m := th.selection
	if m == nil || m.selected() != "Last" {
		t.Fatalf("did not select rendered word: %+v", m)
	}
	knob := m.caret(m.start, false)
	first := m.parts[0].r
	testFingerDown(v, knob.X, knob.Y-5)
	testFingerMove(v, first.X, first.Y)
	testFingerUp(v, first.X, first.Y)
	v.Frame()
	touchSelectionAction(t, v, i18n.T("message_quote"))
	if th.quote == nil || th.quote.text != "First word\n\nLast" || th.selection != nil || th.draft != "unfinished" {
		t.Fatalf("quote=%+v selection=%+v draft=%q", th.quote, th.selection, th.draft)
	}
}

func TestMessageLongPressCancelAndScroll(t *testing.T) {
	t.Run("long reply", func(t *testing.T) {
		a, v := threadTester(t, 2)
		testResize(v, 320, 630)
		text := strings.Repeat("## Section\n\n1. First\n2. Second\n\n```go\nvar n int\n```\n\n", 15) + "Final paragraph"
		a.thread.items = []inbox.Message{{ID: "long", Turn: "turn", Text: text}}
		a.changed()
		v.Frame()
		v.Advance(time.Second)
		r, ok := v.Find("Final paragraph")
		if !ok {
			t.Fatal("tail not rendered")
		}
		holdMessageText(v, r.X+12, r.Y+r.H/2)
		m := a.thread.selection
		if m == nil || m.selected() != "Final" {
			t.Fatal("wrong word in long reply")
		}
		if end := m.caret(m.end, true); end.Intersect(r).Empty() {
			t.Fatalf("handle missed tail: %+v %+v", end, r)
		}
		if actions, _ := v.EditMenu(); len(actions) != 0 {
			t.Fatalf("native and app menus both visible: %v", actions)
		}
		touchSelectionAction(t, v, i18n.T("chat_select_all"))
		touchSelectionAction(t, v, i18n.T("common_copy"))
		if v.Clipboard() != text {
			t.Fatal("full Markdown copy truncated")
		}
	})
	a, v := threadTester(t, 2)
	th := a.thread
	th.draft = "keep the draft"
	text := strings.Repeat("earlier line\n\n", 80) + "Visible end"
	th.items = []inbox.Message{{ID: "msg", Turn: "t", Text: text}}
	a.changed()
	v.SetClipboard("unchanged")
	v.Frame()
	v.Advance(time.Second)
	r, ok := v.Find("Visible end")
	if !ok {
		t.Fatal("missing last line")
	}
	x, y := r.X+22, r.Y+r.H/2
	testFingerDown(v, x, y)
	v.FingerCancel()
	v.Advance(time.Second)
	if th.menu != "" || th.selection != nil {
		t.Fatal("cancelled press selected text")
	}
	holdMessageText(v, x, y)
	if th.selection == nil || th.selection.text != text || th.selection.selected() != "Visible" {
		t.Fatal("long message truncated or wrong paragraph selected")
	}
	testFingerDown(v, 4, y)
	testFingerUp(v, 4, y)
	v.Frame()
	if a.thread != th || a.page != chat || th.menu != "" || th.selection != nil || th.draft != "keep the draft" || v.Clipboard() != "unchanged" {
		t.Fatal("closing the selector changed the chat, draft or clipboard")
	}
	holdMessageText(v, x, y)
	if th.selection == nil {
		t.Fatal("could not select again")
	}
	a.back()
	v.Frame()
	if a.page != chat || a.thread != th || th.selection != nil || v.HasText(i18n.T("chat_select_all")) {
		t.Fatal("back must clear selection before leaving chat")
	}
	testFingerDown(v, x, y)
	testFingerMove(v, x, y+24)
	testFingerMove(v, x, y+65)
	v.Advance(time.Second)
	testFingerUp(v, x, y+65)
	v.Advance(time.Second)
	if th.menu != "" || th.selection != nil || th.scroll.AtEnd() {
		t.Fatal("drag did not scroll or opened the selector")
	}
}

func TestMessageLongPressMarkdownActions(t *testing.T) {
	a, v := threadTester(t, 2)
	photo := sampleAttachment("photos")
	photo.Reference = "render/0"
	const url = "https://example.org/guide"
	const text = "Selectable sentence\n\n[Guide](" + url + ")\n\n```go\npackage sample\n```\n\n![Chart](sailry-image:render/0)"
	a.thread.items = []inbox.Message{{ID: "msg", Turn: "t", Text: text, Files: []inbox.Attachment{photo}}}
	a.changed()
	v.Frame()
	v.Advance(time.Second)
	find := func(name string) ui.Rect {
		t.Helper()
		r, ok := v.Find(name)
		if !ok {
			t.Fatalf("missing %q: %v", name, v.Texts())
		}
		return r
	}
	press := func(name string) {
		r := find(name)
		x, y := r.X+min(18, r.W/2), r.Y+r.H/2
		testFingerDown(v, x, y)
		v.Advance(50 * time.Millisecond)
		testFingerUp(v, x, y)
		v.Advance(400 * time.Millisecond)
		v.Frame()
		if a.thread.selection != nil {
			t.Fatalf("short tap on %s opened the selector", name)
		}
	}
	r := find("Selectable sentence")
	testPress(v, r.X+1, r.Y+r.H/2)
	testMove(v, r.X+r.W-1, r.Y+r.H/2)
	testRelease(v, r.X+r.W-1, r.Y+r.H/2)
	v.Command("copy")
	v.Frame()
	if !strings.Contains(v.Clipboard(), "Selectable") {
		t.Fatalf("mouse selection lost: %q", v.Clipboard())
	}
	press("Guide")
	if got := v.OpenedURLs(); len(got) != 1 || got[0] != url {
		t.Fatal(got)
	}
	press("Copy code")
	if strings.TrimSpace(v.Clipboard()) != "package sample" {
		t.Fatalf("code copy: %q", v.Clipboard())
	}
	press("Chart")
	if a.reader == nil || a.reader.attachment == nil || a.reader.attachment.Reference != photo.Reference {
		t.Fatal("image tap did not open the original attachment")
	}
}

func TestMessageLongPressError(t *testing.T) {
	a, v := threadTester(t, 2)
	result := &inbox.TurnResult{Status: "failed", Kind: "model_request", Code: "unavailable"}
	const text = "The model is temporarily unavailable"
	a.thread.items = []inbox.Message{{ID: "msg", Turn: "t", Text: text, Result: result}}
	a.changed()
	v.Frame()
	v.Advance(time.Second)
	title := failureTitle(result)
	heading, ok := v.Find(title)
	if !ok {
		t.Fatal(v.Texts())
	}
	// The alert icon is inside the card but isn't selectable text.
	holdMessageText(v, heading.X-16, heading.Center().Y)
	if a.thread.selection != nil {
		t.Fatal("error card background selected hidden text")
	}
	holdMessageText(v, heading.X+9, heading.Center().Y)
	if m := a.thread.selection; m == nil || m.selected() != "Model" || m.body.Bounds() != heading {
		t.Fatalf("error title did not select the displayed word: %+v", m)
	}
	touchSelectionAction(t, v, i18n.T("chat_select_all"))
	touchSelectionAction(t, v, i18n.T("common_copy"))
	if v.Clipboard() != title+"\n"+result.Code+"\n"+text {
		t.Fatalf("title full copy: %q", v.Clipboard())
	}
	v.SetClipboard("unchanged")
	r, ok := v.Find(text)
	if !ok {
		t.Fatal(v.Texts())
	}
	holdMessageText(v, r.X+40, r.Y+r.H/2)
	if m := a.thread.selection; m == nil || m.selected() != "model" {
		t.Fatal("error selection did not match the displayed word")
	}
	touchSelectionAction(t, v, i18n.T("chat_select_all"))
	touchSelectionAction(t, v, i18n.T("common_copy"))
	if got := v.Clipboard(); got != failureTitle(result)+"\n"+result.Code+"\n"+text {
		t.Fatalf("error card: %q", got)
	}
}
