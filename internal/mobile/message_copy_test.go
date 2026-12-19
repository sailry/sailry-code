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
			if th.menu != "message" || th.messageText == nil || *th.messageText != tc.text {
				t.Fatalf("missing text sheet: %q %v", th.menu, v.Texts())
			}
			if tc.running {
				th.items[0].Text += " arrived later"
				a.changed()
				v.Frame()
			}
			tap(t, v, i18n.T("chat_copy_message"))
			if v.Clipboard() != tc.text || th.messageText != nil || th.menu != "" || th.draft != "do not replace" {
				t.Fatalf("clipboard=%q menu=%q snapshot=%v draft=%q", v.Clipboard(), th.menu, th.messageText, th.draft)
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
			holdMessageText(v, r.X+28, r.Y+18)
			field, ok := v.AccessByRole(ui.RoleTextField, i18n.T("chat_select_message"))
			if !ok || !field.ReadOnly {
				t.Fatalf("not a read-only selector: %+v %v", field, v.Texts())
			}
			r = field.Bounds
			holdMessageText(v, r.X+70, r.Y+25)
			if tc.name == "drag" {
				// Drag the end handle from the first word to the end of line two.
				testFingerDown(v, r.X+115, r.Y+38)
				testFingerMove(v, r.X+160, r.Y+62)
				testFingerUp(v, r.X+160, r.Y+62)
				v.Frame()
			}
			v.SetClipboard("unchanged")
			v.Type("ignored")
			v.Command("paste")
			v.Frame()
			if *a.thread.messageText != text {
				t.Fatal("read-only message was edited")
			}
			v.FailClipboard(errors.New("clipboard busy"))
			tap(t, v, i18n.T("chat_copy_selection"))
			if v.Clipboard() != "unchanged" || a.thread.menu != "message" || !v.HasText(i18n.T("chat_copy_selection")) {
				t.Fatal("failed write lost the selection or clipboard")
			}
			v.FailClipboard(nil)
			if tc.name == "word" {
				testResize(v, 690, 320)
				v.SetInsets(0, 44, 21, 44)
				v.Frame()
				v.Advance(time.Second)
			}
			copyButton, ok := v.AccessByRole(ui.RoleButton, i18n.T("chat_copy_selection"))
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

func TestMessageLongPressCancelAndScroll(t *testing.T) {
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
	if th.menu != "" {
		t.Fatal("cancelled press opened a drawer")
	}
	holdMessageText(v, x, y)
	if th.messageText == nil || *th.messageText != text {
		t.Fatal("long message truncated")
	}
	tap(t, v, i18n.T("common_close"))
	if a.thread != th || a.page != chat || th.menu != "" || th.messageText != nil || th.draft != "keep the draft" || v.Clipboard() != "unchanged" {
		t.Fatal("closing the selector changed the chat, draft or clipboard")
	}
	testFingerDown(v, x, y)
	testFingerMove(v, x, y+65)
	v.Advance(time.Second)
	testFingerUp(v, x, y+65)
	v.Advance(time.Second)
	if th.menu != "" {
		t.Fatal("scroll opened a drawer")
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
		if a.thread.menu == "message" {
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
	r, ok := v.Find(text)
	if !ok {
		t.Fatal(v.Texts())
	}
	holdMessageText(v, r.X+32, r.Y+r.H/2)
	tap(t, v, i18n.T("chat_copy_message"))
	if got := v.Clipboard(); got != failureTitle(result)+"\n"+result.Code+"\n"+text {
		t.Fatalf("error card: %q", got)
	}
}
