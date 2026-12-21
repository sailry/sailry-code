package mobile

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func TestChatKeepsPageGradientAcrossScrolledEdge(t *testing.T) {
	for _, connected := range []bool{true, false} {
		a := newApp()
		defer a.reset()
		a.startDemo()
		a.openThread(a.overview.Chats[2])
		a.demo, a.mode, a.overview.Connected = nil, mygo.ThemeLight, connected
		th := a.thread
		th.items = nil
		for i := range 30 {
			id := fmt.Sprintf("Message %d", i)
			th.items = append(th.items, inbox.Message{ID: id, Text: id, User: i%2 == 0})
		}
		v := newTester(t, a.view, 390, 844)
		v.SetInsets(48, 0, 34, 0)
		v.Advance(time.Second)
		testScroll(v, 150, 415, 0, -230)
		v.Advance(time.Second)
		if r, ok := v.Find("Message 0"); ok && r.Y >= 100 {
			t.Fatal("expected an exposed upper scroll edge")
		}
		// The side gutter spans the header, optional offline notice and
		// message list. No row or avatar should touch this strip.
		frame := v.Image()
		for _, x := range []int{4, 385} {
			for y := 92; y < 200; y++ {
				before, after := frame.RGBAAt(x, y-1), frame.RGBAAt(x, y)
				if d := int(after.R) - int(before.R); d < -2 || d > 2 {
					t.Fatalf("gradient seam at (%d,%d) when connected=%t: %v to %v", x, y, connected, before, after)
				}
			}
		}
	}
}

func TestPreferencesKeepSeparateCardsAndClearTheDock(t *testing.T) {
	for _, mode := range []mygo.ThemeSource{mygo.ThemeLight, mygo.ThemeDark} {
		a := newApp()
		defer a.reset()
		a.startDemo()
		a.tab, a.mode = 3, mode
		v := newTester(t, a.view, 390, 844)
		v.SetInsets(48, 0, 34, 0)
		v.Advance(time.Second)
		rect := func(name string) ui.Rect {
			t.Helper()
			box, ok := testAccess(v, name)
			if !ok || box.Offscreen {
				t.Fatalf("unreachable %q: %v", name, v.Texts())
			}
			return box.Bounds
		}
		frame := v.Image()
		for _, pair := range [][2]string{{"Appearance", "Models"}, {"Usage", "Session notifications"}, {"Version and updates", "Disconnect"}} {
			first, next := rect(pair[0]), rect(pair[1])
			mid := int((first.Y + first.H + next.Y) / 2)
			if next.Y-(first.Y+first.H) < 10 || frame.RGBAAt(210, mid) == frame.RGBAAt(210, int(next.Y+6)) {
				t.Errorf("expected a clear gutter between %q and %q: %v %v", pair[0], pair[1], first, next)
			}
		}
		testResize(v, 320, 650)
		v.Frame()
		before := rect("Sailry")
		testScroll(v, 153, 420, 0, 800)
		v.Advance(time.Second)
		disconnect := rect("Disconnect")
		if disconnect.H < 44 || disconnect.Y+disconnect.H > rect("Projects").Y-8 || before != rect("Sailry") {
			t.Fatalf("header or action overlapped after scrolling: %v %v %v", before, disconnect, rect("Projects"))
		}
	}
}

func TestAppearanceSamplesRepresentTheirOwnModes(t *testing.T) {
	a := newApp()
	a.startDemo()
	defer a.reset()
	a.page = themes
	a.mode = mygo.ThemeLight
	v := newTester(t, a.view, 390, 844)
	v.SetInsets(48, 0, 34, 0)
	before := v.Image()
	tap(t, v, "Dark")
	after := v.Image()
	checkAppBindings(t, v)
	for _, name := range []string{"Light", "Dark", "System"} {
		button, ok := v.AccessByRole(ui.RoleButton, name)
		if !ok || button.Checked != (name == "Dark") {
			t.Fatalf("bad appearance choice %q: %v", name, button)
		}
		r := button.Bounds
		for y := int(r.Y) + 14; y < int(r.Y)+130; y++ {
			for x := int(r.X) + 14; x < int(r.X+r.W)-14; x++ {
				if before.RGBAAt(x, y) != after.RGBAAt(x, y) {
					t.Fatalf("%s sample changed with active appearance at %d,%d", name, x, y)
				}
			}
		}
	}
}

func TestBrandChangeRepaintsAllAppearanceSamples(t *testing.T) {
	a := newApp()
	a.startDemo()
	defer a.reset()
	initial, next := brands[0], brands[1]
	a.page, a.mode, a.brand = themes, mygo.ThemeLight, initial.key
	v := newTester(t, a.view, 390, 844)
	v.SetInsets(48, 0, 34, 0)
	check := func(brand brandColor) {
		t.Helper()
		v.Frame()
		frame := v.Image()
		// Sample the solid outgoing bubble, away from the selection border
		// and on both sides of the system preview's day/night split.
		for _, sample := range []struct {
			name string
			x    float32
			fill s.Color
		}{
			{"Light", .42, brand.day.Accent},
			{"Dark", .68, brand.nightFill},
			{"System", .42, brand.day.Accent},
			{"System", .68, brand.nightFill},
		} {
			button, ok := v.AccessByRole(ui.RoleButton, sample.name)
			if !ok || button.Offscreen {
				t.Fatalf("missing %s preview", sample.name)
			}
			r := button.Bounds
			x, y := int(r.X+sample.x*r.W), int(r.Y+34)
			got, want := frame.RGBAAt(x, y), sample.fill
			if got.R != want.R || got.G != want.G || got.B != want.B {
				t.Fatalf("%s preview for %s at (%d,%d): got %v, want %v", sample.name, brand.key, x, y, got, want)
			}
		}
		checkAppBindings(t, v)
	}
	check(initial)
	if err := v.Click(next.name.Text()); err != nil {
		t.Fatal(err)
	}
	check(next)
}

func TestSearchAcrossFiltersRestoresInbox(t *testing.T) {
	a := newApp()
	a.startDemo()
	defer a.reset()
	v := newTester(t, a.view, 375, 730)
	v.SetInsets(45, 0, 28, 0)
	testScroll(v, 170, 420, 0, 200)
	tap(t, v, "Unread")
	pos := inboxOffset(a)
	tap(t, v, "Search")
	v.Type("sailry-go")
	if v.HasText("Unread") || !v.HasText("Check network changes") {
		t.Fatalf("search retained a filter: %v", v.Texts())
	}
	tap(t, v, "Cancel")
	if a.filter != 1 || a.query != "" || a.searching || inboxOffset(a) != pos || v.HasText("Check network changes") {
		t.Fatalf("search changed inbox: offset %.1f -> %.1f, filter %d", pos, inboxOffset(a), a.filter)
	}
}

func TestEmptyHomesOfferRelevantActions(t *testing.T) {
	a := newApp()
	a.startDemo()
	defer a.reset()
	a.overview.Chats = nil
	a.overview.Bots = nil
	a.overview.Projects = nil
	a.overview.Archived = nil
	v := newTester(t, a.view, 320, 650)
	tap(t, v, "New chat")
	if a.page != composeChat {
		t.Fatal("missing new conversation route")
	}
	a.back()
	a.tab = 1
	a.changed()
	v.Frame()
	tap(t, v, "New assistant")
	if a.panel == nil {
		t.Fatal("missing assistant route")
	}
	a.pop()
	a.tab = 2
	a.changed()
	v.Frame()
	tap(t, v, "My devices")
	if a.page != devices {
		t.Fatal("missing devices route")
	}
	a.back()
	a.tab, a.alerts.denied = 3, true
	a.changed()
	v.Frame()
	if !a.handlesBack() {
		t.Fatal("permission state must support back")
	}
	tap(t, v, "Back to settings")
	if a.alerts.denied || !v.HasText("Appearance") {
		t.Fatal("could not leave notification settings")
	}
	testScroll(v, 180, 430, 0, 900)
	tap(t, v, "Archived chats")
	tap(t, v, "Back to messages")
	if a.page != home || a.tab != 0 {
		t.Fatal("could not leave empty archive")
	}
}

func TestPINFieldRejectsAnOverlongPaste(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.enterCode()
	v := newTester(t, a.view, 375, 745)
	v.Frame()
	for _, bad := range []string{wire.DemoPIN + "7", "8a88888", wire.DemoPIN + "x"} {
		v.Type(bad)
		v.Frame()
		if a.demo != nil || a.busy || a.pin != "" || a.notice == "" {
			t.Fatalf("invalid paste submitted or left a partial code: %q", a.pin)
		}
	}
	v.Type(wire.DemoPIN)
	if a.demo == nil {
		t.Fatal("valid code after invalid paste did not work")
	}
}

func TestChatFiltersKeepTheFullSearchableText(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	chat := &a.overview.Chats[0]
	chat.Preview = "A\n  " + strings.Repeat("user🌐", 3000) + " LastWord"
	line := previewLine(chat.Preview)
	if !strings.HasPrefix(line, "A user🌐") || !strings.HasSuffix(line, "…") || !utf8.ValidString(line) || len(line) > 800 {
		t.Fatalf("invalid long preview of %d bytes", len(line))
	}
	var index viewport.TextSearch
	find := func(filter int, query string) chatRows {
		index.Prepare(query, len(a.overview.Chats))
		return a.filteredChats(filter, &index)
	}
	results := find(1, "  LASTword  ")
	if results.count() != 1 || results.at(0).ID != chat.ID || results.at(0).Preview != chat.Preview {
		t.Fatal("filtered preview replaced searchable text")
	}
	if find(0, "no such message").count() != 0 || find(0, "  ").count() != len(a.overview.Chats) {
		t.Fatal("an empty search and no search results were conflated")
	}
}

func TestGroupProfileClosesEachCardAtItsContent(t *testing.T) {
	for _, mode := range []mygo.ThemeSource{mygo.ThemeLight, mygo.ThemeDark} {
		a := newApp()
		a.startDemo()
		defer a.reset()
		a.mode = mode
		a.showBot(a.overview.Bots[5])
		v := newTester(t, a.view, 390, 844)
		v.SetInsets(48, 0, 34, 0)
		v.Advance(time.Second)
		button := func(name string) ui.Rect {
			t.Helper()
			b, ok := v.AccessByRole(ui.RoleButton, name)
			if !ok || b.Offscreen || b.Bounds.H < 44 {
				t.Fatalf("missing or clipped %s: %v %v", name, b.Bounds, v.Texts())
			}
			return b.Bounds
		}
		add, newChat := button("Add"), button("New chat")
		manage := button("Manage")
		chat := button("Which screens should we review this afternoon")
		if add.Y <= manage.Y || chat.Y < newChat.Y+newChat.H || manage.X+manage.W != newChat.X+newChat.W {
			t.Fatalf("misaligned sections: %v %v %v %v", manage, add, newChat, chat)
		}
		frame := v.Image()
		const x = 48
		surface := frame.RGBAAt(x, int(newChat.Y+4))
		gutter := 0
		for y := int(add.Y+add.H) + 1; y < int(newChat.Y); y++ {
			if frame.RGBAAt(x, y) != surface {
				gutter++
			}
		}
		if gutter < viewport.CardGap-1 || gutter > viewport.CardGap+1 || frame.RGBAAt(x, int(chat.Y+chat.H+8)) == surface {
			t.Fatalf("expected separate, content-sized cards: gap=%d bottom=%v", gutter, chat)
		}
		tap(t, v, "Tang")
		tap(t, v, "Back")
		if !v.HasText("Design team") || !v.HasText("Recent chats") {
			t.Fatal("lost the group after inspecting a member", v.Texts())
		}
	}
}

func TestLongDirectoriesKeepTheirHeadingsAndClearTheDock(t *testing.T) {
	for _, tab := range []int{1, 2, 3} {
		a := newApp()
		a.startDemo()
		defer a.reset()
		a.tab = tab
		heading, last := "My assistants", "item-599"
		if tab == 2 {
			a.overview.Chats = nil
			heading = a.hostLabel()
		}
		if tab == 3 {
			a.page = archived
			last = "Restore " + last
		}
		for i := range 600 {
			id := fmt.Sprintf("item-%d", i)
			switch tab {
			case 1:
				a.overview.Bots = append(a.overview.Bots, inbox.Bot{ID: "role:" + id, Name: id})
			case 2:
				a.overview.Projects = append(a.overview.Projects, wire.Object{"id": id, "name": id})
			case 3:
				a.overview.Archived = append(a.overview.Archived, inbox.Chat{ID: id, Title: id})
			}
		}
		v := newTester(t, a.view, 320, 650)
		v.SetInsets(48, 0, 34, 0)
		v.Frame()
		if v.HasText("item-599") {
			t.Fatalf("tab %d built the entire directory", tab)
		}
		for range 4 {
			testScroll(v, 155, 355, 0, 75000)
			v.Advance(350 * time.Millisecond)
			v.Frame()
		}
		b, ok := v.AccessByRole(ui.RoleButton, last)
		limit := float32(650 - 34)
		if tab != 3 {
			dock, _ := v.AccessByRole(ui.RoleButton, "Me")
			limit = dock.Bounds.Y - 8
			r, ok := v.Find(heading)
			if !ok || r.Y < 48 || r.Y > 200 {
				t.Fatalf("tab %d lost its sticky heading: %v %v", tab, r, v.Texts())
			}
		}
		if !ok || b.Offscreen || b.Bounds.Y+b.Bounds.H > limit || b.Bounds.H < 44 {
			t.Fatalf("tab %d final item %v outside %.1f: %v", tab, b.Bounds, limit, v.Texts())
		}
	}
}

func TestEmptyMessageFiltersCenterAboveDock(t *testing.T) {
	for _, online := range []bool{true, false} {
		a := newApp()
		a.startDemo()
		defer a.reset()
		a.demo = nil
		a.overview.Connected = online
		a.overview.Chats = []inbox.Chat{{ID: "read", Title: "Read chat"}}
		v := newTester(t, a.view, 390, 844)
		v.SetInsets(48, 0, 34, 0)
		for i, title := range []string{"No conversations", "No unread messages", "No group chats", "Nothing pending"} {
			a.filter = i
			if i == 0 {
				a.overview.Chats = nil
				if !online {
					title = "Waiting for your computer"
				}
			} else {
				a.overview.Chats = []inbox.Chat{{ID: "read", Title: "Read chat"}}
			}
			a.changed()
			v.Frame()
			v.Advance(time.Second)
			r, ok := v.Find(title)
			bar, _ := v.Find("Recent")
			dock, _ := v.AccessByRole(ui.RoleButton, "Projects")
			center := (bar.Y + bar.H + dock.Bounds.Y) / 2
			if !ok || r.Y+r.H/2 < center || r.Y+r.H/2 > center+48 || v.HasText("My devices") || v.HasText("Reconnect") == online {
				t.Fatalf("empty filter %d online=%v: %v wanted near %.1f, %v", i, online, r, center, v.Texts())
			}
		}
	}
}

func TestEmptyDirectoryContentCentersAndKeepsActions(t *testing.T) {
	for _, page := range []route{project, contact} {
		for _, group := range []bool{false, true} {
			a := newApp()
			a.startDemo()
			defer a.reset()
			a.overview.Chats, a.overview.Archived = nil, nil
			a.page = page
			a.project = a.overview.Projects[0]
			a.bot = a.overview.Bots[1]
			if group {
				a.bot = a.overview.Bots[0]
			}
			title := "Recent chats"
			if page == project {
				title = "Project chats"
			}
			v := newTester(t, a.view, 390, 844)
			v.SetInsets(48, 0, 34, 0)
			v.Advance(time.Second)
			head, ok := v.Find(title)
			empty, shown := v.Find("No conversations")
			mid := (head.Y + head.H + 800) / 2
			if !ok || !shown || empty.Y+empty.H/2 < mid || empty.Y+empty.H/2 > mid+52 || empty.X+empty.W/2 < 192 || empty.X+empty.W/2 > 198 {
				t.Fatalf("empty %v/%v header=%v text=%v midpoint=%v: %v", page, group, head, empty, mid, v.Texts())
			}
			a.demo = nil
			a.beginRecovery()
			a.changed()
			v.Frame()
			if _, ok := testAccess(v, "Loading"); !ok || v.HasText("No conversations") {
				t.Fatal("empty content flashed during recovery")
			}
			a.applyOverview(inbox.Overview{Connected: true, Bots: a.overview.Bots, Projects: a.overview.Projects})
			a.changed()
			testResize(v, 760, 360)
			testScroll(v, 170, 230, 0, 900)
			v.Advance(time.Second)
			if r, ok := v.Find("No conversations"); !ok || r.Y+r.H > 360 || r.Y < 0 {
				t.Fatalf("landscape content unreachable: %v %v", r, v.Texts())
			}
		}
	}
}
