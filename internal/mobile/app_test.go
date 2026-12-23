package mobile

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func tap(t *testing.T, v *ui.Tester, title string) {
	t.Helper()
	v.Advance(260 * time.Millisecond)
	if err := v.Click(title); err != nil {
		t.Fatalf("%v: %v", err, v.Texts())
	}
	v.Advance(260 * time.Millisecond)
}

func TestDemoFlow(t *testing.T) {
	a := newApp()
	defer a.reset()
	v := newTester(t, a.view, 402, 874)
	v.SetInsets(59, 0, 34, 0)
	if v.HasText("Demo") || v.HasText(wire.DemoPIN) {
		t.Fatal("pairing must not advertise the local PIN")
	}
	tap(t, v, "Enter pairing code")
	// The PIN keyboard can still cover the safe area in the first home frame.
	v.SetInsets(59, 0, 334, 0)
	v.Type("888888")
	if _, ok := v.Find("Me"); !ok {
		t.Fatal("PIN keyboard hid the floating navigation")
	}
	v.SetInsets(59, 0, 34, 0)
	if a.demo == nil || a.client != nil || a.page != home || v.HasText("Demo") {
		t.Fatalf("expected offline demo: %v", v.Texts())
	}
	tap(t, v, "Unread")
	if _, ok := v.Find("Zhou"); !ok {
		t.Fatal("contacts should remain available")
	}
	tap(t, v, "Recent")
	// Use an idle contact. Chen already has a running task.
	tap(t, v, "Tang")
	tap(t, v, "Assistant profile")
	tap(t, v, "New chat")
	previous := len(a.overview.Archived)
	v.SetInsets(59, 0, 334, 0)
	tap(t, v, "Message")
	v.Type("Hello")
	tap(t, v, "Send")
	if len(a.overview.Archived) != previous+1 || !a.overview.Archived[0].BotHistory || a.overview.Archived[0].ReadOnly || a.overview.Archived[0].BotID != a.thread.chat.BotID {
		t.Fatal("first message did not rotate the idle assistant conversation")
	}
	if !v.HasText("Hello") || !v.HasText("Hi! What are you working on") || v.HasText("Demo") {
		t.Fatalf("unexpected local conversation: %v", v.Texts())
	}
	tap(t, v, "Back")
	v.SetInsets(59, 0, 34, 0)
	tap(t, v, "Back")
	tap(t, v, "Projects")
	tap(t, v, "Harbor API")
	tap(t, v, "Terminal")
	if a.terminal == nil {
		t.Fatal("missing terminal")
	}
	tap(t, v, "Back")
	if a.terminal != nil {
		t.Fatal("terminal stayed open")
	}
	tap(t, v, "Back")
	tap(t, v, "Me")
	tap(t, v, "Appearance")
	tap(t, v, "Dark")
	tap(t, v, "Back")
	tap(t, v, "Disconnect")
	tap(t, v, "Confirm disconnect")
	if a.page != pairing || a.host != nil || len(a.overview.Chats) != 0 || a.demo != nil {
		t.Fatal("retained demo state")
	}
}

func TestInvalidCodeDoesNotOpenHost(t *testing.T) {
	a := newApp()
	for _, s := range []string{"12345", "12345x", "１２３４５６"} {
		a.connect(s, "", nil)
		if a.busy || a.host != nil || a.demo != nil {
			t.Fatal("invalid code started a connection")
		}
	}
	a.connect(wire.DemoPIN, "https://example.invalid", nil)
	if a.host != nil {
		t.Fatal("an external invitation must never start the demo")
	}
}

func TestDemoStopAndDraftIsolation(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	v := newTester(t, a.view, 375, 760)
	v.SetInsets(48, 0, 34, 0)
	a.openThread(a.overview.Chats[1])
	a.changed()
	v.Frame()
	tap(t, v, "Read 2 files, ran 1 command")
	if _, ok := v.Find("LoginForm.tsx"); ok || a.thread.menu != "" {
		t.Fatal("a tool summary exposed raw details")
	}
	tap(t, v, "Stop")
	if _, ok := v.Find("Stop"); ok {
		t.Fatal("stopped turn still running")
	}
	tap(t, v, "Message")
	v.Type("draft")
	tap(t, v, "Back")
	a.openThread(a.overview.Chats[0])
	if a.thread.draft != "" {
		t.Fatal("draft leaked between chats")
	}
	a.back()
	a.openThread(a.overview.Chats[1])
	if a.thread.draft != "draft" {
		t.Fatal("lost draft")
	}
}

func TestChatOnlyBuildsVisibleMessages(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.openThread(a.overview.Chats[2])
	for i := range 1500 {
		key := fmt.Sprintf("message-%d", i)
		a.thread.items = append(a.thread.items, inbox.Message{ID: key, Text: key, User: true})
	}
	v := newTester(t, a.view, 375, 740)
	v.SetInsets(40, 0, 315, 0)
	if _, ok := v.Find("message-1499"); !ok {
		t.Fatal("latest message not visible above keyboard")
	}
	if _, ok := v.Find("message-0"); ok || len(v.Texts()) > 75 {
		t.Fatal("long chat built hidden rows")
	}
}

func TestComposerWaitsForIMEAndNeverStopsFromPreedit(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.openThread(a.overview.Chats[1])
	view := newTester(t, a.view, 390, 840)
	view.SetInsets(48, 0, 315, 0)
	turn := a.thread.active()
	if turn == "" {
		t.Fatal("expected running demo turn")
	}
	tap(t, view, "Queue a message")
	view.Compose("Hello", 5)
	if _, ok := view.Find("Stop"); ok {
		t.Fatal("preedit must not expose Stop")
	}
	before := len(a.thread.items)
	view.Type("Hello ")
	view.Compose("world", 5)
	if r, ok := view.Find("Send"); ok {
		testClickAt(view, r.X+r.W/2, r.Y+r.H/2)
	}
	if a.thread.active() != turn || len(a.thread.items) != before {
		t.Fatalf("preedit stopped the turn or sent a partial message: %v", view.Texts())
	}
	view.Type("world")
	tap(t, view, "Send")
	if len(a.thread.items) != before+1 || !a.thread.items[before].Queued || a.thread.items[before].Text != "Hello world" || a.thread.draft != "" {
		t.Fatalf("expected one complete message: %v", view.Texts())
	}
}

func TestBackOnRootPairingScreenBelongsToSystem(t *testing.T) {
	a := newApp()
	if a.handlesBack() {
		t.Fatal("first launch would trap system back")
	}
	a.code, a.pin = true, "888"
	if !a.handlesBack() {
		t.Fatal("back should dismiss the code field")
	}
	a.back()
	if a.handlesBack() || a.pin != "" {
		t.Fatal("back should clear partial PIN and return to root")
	}
}

func TestProjectToolsReturnToTheirChat(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.overview.Chats[2].Worktree = "topic"
	a.openThread(a.overview.Chats[2])
	a.thread.draft = "keep editing"
	p := a.overview.Projects[0]
	if a.projectResources(p)["worktree"] != "topic" || p["worktree"] != nil || a.projectResources(a.overview.Projects[1])["worktree"] != nil {
		t.Fatal("worktree must only follow its own chat")
	}
	v := newTester(t, a.view, 390, 844)
	for _, section := range []string{"Terminal", "Files", "Git", "Ports"} {
		tap(t, v, "Chat settings")
		tap(t, v, section)
		if a.page != terminal && a.page != details {
			t.Fatalf("could not open %s", section)
		}
		tap(t, v, "Back")
		if section == "Ports" {
			tap(t, v, "Cancel")
			if a.page != details || a.panel == nil {
				t.Fatal("cancel left the forwarded ports page")
			}
			tap(t, v, "Back")
			tap(t, v, "Stop and leave")
		}
		if a.page != chat || a.terminal != nil || a.panel != nil || a.thread.menu != "" || a.thread.draft != "keep editing" {
			t.Fatalf("%s did not return to the original draft", section)
		}
	}
}

func TestDisconnectedComposerKeepsOneStatusAndTheDraft(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.openThread(a.overview.Chats[2])
	a.demo = nil
	a.thread.draft = "unsent"
	v := newTester(t, a.view, 375, 760)
	if _, ok := v.Find("Reconnect"); !ok {
		t.Fatal("missing connection state")
	}
	// Also cover a tap that raced the disconnect before the next frame.
	a.submit("")
	if a.thread.issue != "" || a.thread.draft != "unsent" || a.thread.inputSeq != 0 || a.thread.sending {
		t.Fatal("offline send changed the draft or showed a duplicate status")
	}
}

func TestPendingRequestsRequireExplicitActions(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.openThread(a.overview.Chats[0])
	a.thread.draft = "any other updates?"
	a.submit("")
	if !a.currentChat().Pending {
		t.Fatal("ordinary chat acknowledged a pending request")
	}
	v := newTester(t, a.view, 390, 844)
	tap(t, v, "Review pending requests")
	tap(t, v, "Run tests")
	tap(t, v, "Allow once")
	tap(t, v, "Back")
	if !a.currentChat().Pending {
		t.Fatal("permission acknowledged the separate question")
	}
	tap(t, v, "Review pending requests")
	if _, ok := v.Find("Allow once"); ok {
		t.Fatal("a handled permission was presented again")
	}
	tap(t, v, "Which theme should I preview")
	tap(t, v, "Cancel request")
	tap(t, v, "Back")
	if a.currentChat().Pending || a.pending() {
		t.Fatal("last action did not clear the pending marker")
	}
}

func TestNavigationStaysAboveScrollableContent(t *testing.T) {
	for _, tc := range []struct {
		page          route
		tab           int
		fixed, moving string
	}{
		{home, 0, "Search", "Harbor API"},
		{home, 1, "Tasks", "Design team"},
		{home, 2, "Projects", "Lumen Web"},
		{home, 3, "Me", "Appearance"},
		{composeChat, 0, "Back", "Dev team"},
		{contact, 1, "Edit group", "Dev team"},
		{project, 2, "Back", "Files"},
		{archived, 3, "Back", "Chen"},
	} {
		t.Run(tc.moving, func(t *testing.T) {
			a := newApp()
			a.startDemo()
			defer a.reset()
			a.overview.Archived = a.overview.Chats
			a.project, a.bot = a.overview.Projects[0], a.overview.Bots[0]
			a.page, a.tab = tc.page, tc.tab
			h := float32(350)
			if tc.tab == 0 && tc.page == home {
				h = 620
			}
			v := newTester(t, a.view, 390, int(h))
			v.SetInsets(28, 0, 12, 0)
			find := func(title string) ui.Rect {
				t.Helper()
				r, ok := v.Find(title)
				if !ok {
					t.Fatalf("missing %s in %v", title, v.Texts())
				}
				return r
			}
			top, row := find(tc.fixed), find(tc.moving)
			if top.Y > 250 {
				t.Fatalf("expected header, got %v", top)
			}
			testScroll(v, 190, h-135, 0, 35)
			if after := find(tc.fixed); after != top {
				t.Errorf("navigation moved from %v to %v", top, after)
			}
			if after := find(tc.moving); after.Y >= row.Y {
				t.Errorf("content did not scroll from %v to %v", row, after)
			}
		})
	}
}

func TestMessageSearchAndFiltersStayReachable(t *testing.T) {
	a := newApp()
	a.startDemo()
	defer a.reset()
	v := newTester(t, a.view, 375, 740)
	v.SetInsets(45, 0, 28, 0)
	before, ok := v.Find("Search")
	if !ok {
		t.Fatal("missing search action")
	}
	testScroll(v, 170, 430, 0, 800)
	if first, _ := a.inboxVisible(); first == 0 {
		t.Fatal("inbox did not scroll")
	}
	if after, ok := v.Find("Search"); !ok || after != before {
		t.Fatal("search moved off screen")
	}
	tap(t, v, "Unread")
	if first, _ := a.inboxVisible(); first != 1 {
		t.Fatal("filter did not reset inbox")
	}
	tap(t, v, "Recent")
	tap(t, v, "Search")
	mounted := len(v.Remakes())
	for _, bottom := range []float32{320, 28, 320} {
		v.SetInsets(45, 0, bottom, 0)
		v.Frame()
	}
	for _, run := range v.Remakes()[mounted:] {
		if run.Remade() && run.Made > 0 && run.Retired > 0 && strings.Contains(run.At, "home_view.go:") {
			t.Fatalf("keyboard replaced mounted search results: %+v", run)
		}
	}
	v.Type("sailry-go")
	if !v.HasText("Check network changes") || v.HasText("Harbor API") {
		t.Fatalf("search did not filter: %v", v.Texts())
	}
	v.Type("x")
	if !v.HasText("No matches") {
		t.Fatalf("missing empty state: %v", v.Texts())
	}
}

func TestInboxFiltersPinAfterShortcutsAndReturn(t *testing.T) {
	a := newApp()
	a.startDemo()
	defer a.reset()
	v := newTester(t, a.view, 375, 690)
	v.SetInsets(45, 0, 28, 0)
	y := func() float32 {
		t.Helper()
		r, ok := v.Find("Recent")
		if !ok {
			t.Fatal("missing inbox filter")
		}
		return r.Y
	}
	start := y()
	testScroll(v, 170, 450, 0, 42)
	if got := y(); got >= start || got <= start-shortcutHeight {
		t.Fatalf("filter did not follow the shortcuts: %v -> %v", start, got)
	}
	testScroll(v, 170, 450, 0, 130)
	pinned := y()
	if pinned != start-shortcutHeight {
		t.Fatalf("unexpected filter position: %v -> %v", start, pinned)
	}
	testScroll(v, 170, 450, 0, 160)
	if y() != pinned {
		t.Fatal("filter moved with chats")
	}
	// The unread badge on a chat also has the accessible label "Unread".
	testClickAt(v, 145, pinned+20)
	v.Advance(260 * time.Millisecond)
	if y() != pinned || a.filter != 1 {
		t.Fatal("switch to short results lost the pinned filter")
	}
	tap(t, v, "New chat")
	tap(t, v, "Back")
	if y() != pinned {
		t.Fatalf("return lost the pinned filter: %v -> %v", pinned, y())
	}
	testScroll(v, 170, 450, 0, -200)
	if y() != start {
		t.Fatal("pulling down did not reveal shortcuts")
	}
}

func TestPageTransitions(t *testing.T) {
	a := newApp()
	a.startDemo()
	defer a.reset()
	v := newTester(t, a.view, 375, 740)
	x := func(title string) float32 {
		t.Helper()
		r, ok := v.Find(title)
		if !ok {
			t.Fatalf("missing %q", title)
		}
		return r.X
	}
	click := func(title string) {
		t.Helper()
		if err := v.Click(title); err != nil {
			t.Fatal(err)
		}
		v.Advance(60 * time.Millisecond)
	}
	homeX := x("Search")
	click("New chat")
	coming := x("Back")
	v.Advance(240 * time.Millisecond)
	backX := x("Back")
	if coming <= backX {
		t.Fatal("detail did not slide in from the right")
	}
	click("Back")
	if x("Search") >= homeX {
		t.Fatal("inbox did not return from the left")
	}
	v.Advance(240 * time.Millisecond)
	click("New chat")
	a.back()
	v.Frame()
	v.Advance(300 * time.Millisecond)
	if x("Search") != homeX || a.page != home {
		t.Fatal("interrupted transition left a displaced page")
	}
	v.SetPreferences(ui.Preferences{ReduceMotion: true})
	click("New chat")
	if x("Back") != backX {
		t.Fatal("reduced motion still slides")
	}
}

func TestQuickSettingsRequireExplicitEscalation(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.openThread(a.overview.Chats[2])
	v := newTester(t, a.view, 390, 844)
	v.SetInsets(48, 0, 34, 0)
	v.Frame()
	open := func(name string) { a.openConfiguration(name); a.changed(); v.Frame() }
	open("permission")
	tap(t, v, "Full access")
	if a.configFor(a.currentChat())["permission"] == "full" || !v.HasText("Confirm") {
		t.Fatal("full access missing confirmation", v.Texts())
	}
	tap(t, v, "Close")
	if a.configFor(a.currentChat())["permission"] == "full" {
		t.Fatal("dismiss applied elevated permissions")
	}
	open("permission")
	tap(t, v, "Full access")
	tap(t, v, "Confirm")
	if a.configFor(a.currentChat())["permission"] != "full" || a.thread.menu != "" {
		t.Fatal("explicit approval did not apply")
	}
	open("permission")
	tap(t, v, "Ask first")
	if a.configFor(a.currentChat())["permission"] != "ask" || a.thread.menu != "" {
		t.Fatal("permission downgrade did not apply")
	}
	open("model")
	tap(t, v, "gpt-5.4-mini")
	cfg := a.configFor(a.currentChat())
	if cfg["permission"] != "ask" || cfg["model"] != "gpt-5.4-mini" || a.thread.menu != "" {
		t.Fatal("model choice did not preserve permissions", cfg)
	}
}

func TestInboxPinsOnlyAfterShortcutsAndClipsRows(t *testing.T) {
	a := newApp()
	a.startDemo()
	defer a.reset()
	v := newTester(t, a.view, 390, 730)
	v.SetInsets(48, 0, 28, 0)
	filter := func() ui.Rect {
		t.Helper()
		r, ok := v.Find("Recent")
		if !ok {
			t.Fatalf("missing filter for offset %.1f", inboxOffset(a))
		}
		return r
	}
	full := filter()
	scroll := func(y float32) {
		t.Helper()
		testScroll(v, 190, 442, 0, y-inboxOffset(a))
	}
	scroll(40)
	if offset := full.Y - filter().Y; offset != 40 {
		t.Fatalf("filters detached from shortcuts: %.1f", offset)
	}
	scroll(shortcutHeight)
	pinned := filter()
	if full.Y-pinned.Y != shortcutHeight {
		t.Fatalf("bad sticky threshold %v, %v", full, pinned)
	}
	// Compare the area above and outside both curved edges with an empty
	// edge. A row underneath must never tint it, even between two swipes.
	frame := v.Image()
	top := int(pinned.Y) + filterHeight
	for _, delta := range []float32{1, 12, 44, 80, 90, 113, 147, 220, 900, 87, 1} {
		scroll(shortcutHeight + delta)
		if got := filter(); got != pinned {
			t.Fatalf("pinned filter moved at %.1f: %v -> %v", inboxOffset(a), pinned, got)
		}
		moved := v.Image()
		for _, x := range []int{11, 14, 375, 378} {
			for y := top - 5; y <= top+4; y++ {
				if frame.RGBAAt(x, y) != moved.RGBAAt(x, y) {
					t.Fatalf("row leaked at (%d,%d), scroll %.1f", x, y, inboxOffset(a))
				}
			}
		}
	}
	tap(t, v, "Unread")
	if filter() != pinned {
		t.Fatal("short list moved the filters")
	}
	scroll(0)
	if filter() != full {
		t.Fatal("shortcuts did not return with the list")
	}
}

func TestInboxFourAcrossScrollsThroughEveryBot(t *testing.T) {
	for _, width := range []float32{320, 390, 430} {
		a := newApp()
		a.startDemo()
		defer a.reset()
		a.overview.Bots = nil
		for i := range 6 {
			name := fmt.Sprintf("Bot %d", i)
			a.overview.Bots = append(a.overview.Bots, inbox.Bot{ID: fmt.Sprintf("role:%d", i), Name: name})
		}
		v := newTester(t, a.view, int(width), 780)
		v.Advance(time.Second)
		b, ok := testAccess(v, "Bot 0")
		fourth, yes := testAccess(v, "Bot 3")
		if !ok || !yes || b.Bounds.X != 16 || fourth.Bounds.X+fourth.Bounds.W != width-16 || b.Bounds.W != (width-32)/4 {
			t.Fatalf("expected four equal shortcuts at %v: %+v %+v", width, b, fourth)
		}
		y := b.Bounds.Y + 24
		phoneDrag(v, width-38, y, -width*.62, 1, false)
		last, ok := testAccess(v, "Bot 5")
		if !ok || last.Offscreen || last.Bounds.X+last.Bounds.W > width || a.page != home {
			t.Fatalf("last shortcut unreachable at %v: %+v", width, last)
		}
		phoneDrag(v, 34, y, width*.62, 2, false)
		tap(t, v, "Bot 0")
		if a.page != chat || a.thread == nil || a.thread.chat.ID != "" || a.thread.chat.BotID != "role:0" || a.thread.chat.Title != "Bot 0" {
			t.Fatal("shortcut lost its target")
		}
	}
}

func TestHeaderRecoveryAndHistoryBusy(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.openThread(a.overview.Chats[2])
	a.demo = nil
	a.overview.Connected = true
	a.thread.opening = true
	v := newTester(t, a.view, 390, 844)
	busy := func(want bool) {
		t.Helper()
		v.Frame()
		if _, ok := testAccess(v, "Loading"); ok != want {
			t.Fatalf("expected busy=%t, got %v", want, v.Texts())
		}
	}
	busy(true)
	a.thread.opening = false
	a.changed()
	busy(false)
	a.thread.loading = true
	a.changed()
	busy(true)
	a.thread.loading = false
	a.applyOverview(inbox.Overview{})
	a.changed()
	busy(true)
	if v.HasText("Reconnect") {
		t.Fatal("flashed offline warning")
	}
	a.applyOverview(inbox.Overview{Connected: true})
	a.changed()
	busy(false)
	a.applyOverview(inbox.Overview{})
	a.changed()
	v.Advance(11 * time.Second)
	busy(false)
	if !v.HasText("Reconnect") {
		t.Fatal("offline retry missing")
	}
	a.closeThread()
	a.page = home
	a.beginRecovery()
	v = newTester(t, a.view, 390, 844)
	busy(true)
	if v.HasText("Reconnect") {
		t.Fatal("home flashed offline warning")
	}
}

func TestLargeShortcutStripBuildsOnlyNearbyBots(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	for i := range 600 {
		id := fmt.Sprintf("extra-%d", i)
		a.overview.Bots = append(a.overview.Bots, inbox.Bot{ID: id, Name: id})
	}
	v := newTester(t, a.view, 390, 844)
	v.Advance(time.Second)
	if _, ok := testAccess(v, "extra-599"); ok {
		t.Fatal("built every assistant")
	}
	r, ok := testAccess(v, "Chen")
	if !ok {
		t.Fatal("missing first shortcuts")
	}
	testScroll(v, 190, r.Bounds.Y+22, 90000, 0)
	v.Frame()
	v.Advance(time.Second)
	last, ok := testAccess(v, "extra-599")
	if !ok || last.Offscreen || last.Bounds.X+last.Bounds.W > 390 {
		t.Fatalf("last assistant unreachable: %+v", last)
	}
}

func TestMobileBotHistorySwitchesOnSendOnly(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	v := newTester(t, a.view, 390, 940)
	var old, current inbox.Chat
	for _, ch := range a.overview.Archived {
		if ch.ID == "archive-checks" {
			old = ch
		}
	}
	for _, ch := range a.overview.Chats {
		if ch.BotID == old.BotID {
			current = ch
		}
	}
	if old.ID == "" || current.ID == "" {
		t.Fatal("missing demo contact")
	}
	assertCurrent := func(want, history string) {
		t.Helper()
		count, archived := 0, 0
		for _, ch := range a.overview.Chats {
			if ch.BotID == old.BotID {
				count++
				if ch.ID != want || ch.ReadOnly || ch.BotHistory {
					t.Fatalf("wrong current %+v", ch)
				}
			}
		}
		for _, ch := range a.overview.Archived {
			if ch.BotID == old.BotID {
				archived++
				if ch.ID != history || ch.ReadOnly || !ch.BotHistory {
					t.Fatalf("wrong history %+v", ch)
				}
			}
		}
		if count != 1 || archived != 1 {
			t.Fatalf("got %d current, %d historical", count, archived)
		}
	}
	tap(t, v, "Zhou")
	tap(t, v, "Assistant profile")
	tap(t, v, old.Title)
	tap(t, v, "Message")
	v.Type("continuing old chat")
	assertCurrent(current.ID, old.ID)
	tap(t, v, "Back")
	tap(t, v, old.Title)
	if a.thread.draft != "continuing old chat" {
		t.Fatal("history navigation lost the draft")
	}
	assertCurrent(current.ID, old.ID)
	tap(t, v, "Send")
	assertCurrent(old.ID, current.ID)
	if a.thread.chat.ID != old.ID || len(a.demo[old.ID]) != 4 || a.demo[old.ID][2].Text != "continuing old chat" {
		t.Fatal("send did not append to the original history")
	}
	tap(t, v, "Back")
	tap(t, v, "Message")
	if a.thread.chat.ID != old.ID {
		t.Fatal("contact action did not follow the new current chat")
	}
}

func TestBotHistoryBusySendPreservesDraft(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.page = archived
	v := newTester(t, a.view, 390, 978)
	var old inbox.Chat
	for _, ch := range a.overview.Archived {
		if ch.ID == "archive-login" {
			old = ch
		}
	}
	tap(t, v, "View "+old.Title)
	tap(t, v, "Message")
	v.Type("keep this text")
	tap(t, v, "Send")
	if a.thread.draft != "keep this text" || a.thread.issue == "" || !a.currentChat().BotHistory || len(a.demo[old.ID]) != 2 {
		t.Fatal("busy send rotated history or discarded the draft")
	}
}

func TestInboxShortcutOpensCurrentBotDesk(t *testing.T) {
	for _, index := range []int{0, 1} {
		a := newApp()
		a.startDemo()
		t.Cleanup(a.reset)
		bot := a.overview.Bots[index]
		v := newTester(t, a.view, 390, 844)
		v.Advance(time.Second)
		shortcut, ok := testAccess(v, bot.Name)
		if !ok {
			t.Fatal("missing shortcut")
		}
		current := a.overview.Chats[index]
		project := current
		project.ID, project.ProjectID = "unrelated", "project"
		a.overview.Chats = []inbox.Chat{project, current}
		a.changed()
		v.Frame()
		testClickAt(v, shortcut.Bounds.X+20, shortcut.Bounds.Y+20)
		v.Advance(time.Second)
		if a.page != chat || a.thread == nil || a.thread.chat.ID != current.ID || a.thread.from != home {
			t.Fatal("shortcut missed the current desk")
		}
		a.back()
		if a.page != home {
			t.Fatal("chat did not return directly to the inbox")
		}
		current.BotHistory = true
		a.overview.Archived = []inbox.Chat{current}
		a.overview.Chats = []inbox.Chat{project}
		a.changed()
		v.Advance(time.Second)
		testClickAt(v, shortcut.Bounds.X+20, shortcut.Bounds.Y+20)
		v.Advance(time.Second)
		if a.page != chat || a.thread == nil || a.thread.chat.ID != "" || a.thread.chat.BotID != bot.ID || a.thread.chat.Group != bot.Group {
			t.Fatal("shortcut with only history should open a new draft")
		}
		checkAppBindings(t, v)
	}
}
