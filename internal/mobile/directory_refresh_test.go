package mobile

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func TestDirectoryFieldsStayMounted(t *testing.T) {
	for _, screen := range []string{"inbox", "search", "bots", "projects", "profile", "summary", "shortcuts", "roster"} {
		t.Run(screen, func(t *testing.T) {
			a := newApp()
			a.startDemo()
			defer a.reset()
			advance := func(i int) string {
				changed := fmt.Sprintf("live-%d", i)
				switch screen {
				case "inbox", "search":
					a.overview.Chats[1].Preview = changed
				case "bots":
					a.overview.Bots[1].Profile["description"] = changed
				case "projects":
					a.overview.Projects[0]["name"] = changed
				case "profile":
					a.overview.Chats[0].Title = changed
				case "summary":
					a.overview.Bots[0].Profile["description"] = changed
				case "shortcuts", "roster":
					b := &a.overview.Bots[1]
					b.Profile = wire.Object{"revision": i}
					b.Name = changed
				}
				return changed
			}
			switch screen {
			case "search":
				a.searching = true
			case "bots":
				a.tab = 1
			case "projects":
				a.tab = 2
			case "profile", "summary", "roster":
				a.showBot(a.overview.Bots[0])
			}
			advance(0)
			v := newTester(t, a.view, 390, 844)
			v.Advance(time.Second)
			before := len(v.Remakes())
			for i := 1; i <= 8; i++ {
				updated := advance(i)
				a.changed()
				v.Frame()
				if !v.HasText(updated) {
					t.Fatalf("missing %s: %q", updated, v.Texts())
				}
			}
			checkAppBindings(t, v)
			for _, r := range v.Remakes()[before:] {
				if r.Remade() {
					t.Fatalf("changing a field remounted content: %+v", r)
				}
			}
		})
	}
}

func TestInboxPressSurvivesPreview(t *testing.T) {
	a := newApp()
	a.startDemo()
	defer a.reset()
	a.overview.Chats = []inbox.Chat{{ID: "2", Title: "Opening", Preview: "First", Running: true}}
	v := newTester(t, a.view, 390, 844)
	v.Advance(time.Second)
	item, ok := v.AccessByRole(ui.RoleButton, "Opening")
	if !ok {
		t.Fatal(v.Texts())
	}
	location := item.Bounds.Center()
	testFingerDown(v, location.X, location.Y)
	a.overview.Chats[0].Title = "Current title"
	a.overview.Chats[0].Preview = "Second"
	a.overview.Chats[0].Running = false
	a.overview.Chats[0].Unread = true
	a.changed()
	v.Frame()
	if _, ok := v.AccessByRole(ui.RoleButton, "Current title"); !ok || !v.HasText("Second") {
		t.Fatal(v.Texts())
	}
	testFingerUp(v, location.X, location.Y)
	v.Advance(time.Second)
	if a.thread == nil || a.thread.chat.Title != "Current title" {
		t.Fatal("an update during the press lost the tap or opened old data", v.Texts())
	}
	checkAppBindings(t, v)
}

func TestBackgroundPreviewLeavesOtherPagesMounted(t *testing.T) {
	for _, screen := range []string{"bots", "projects", "settings", "appearance", "devices", "archived", "compose", "profile", "project"} {
		t.Run(screen, func(t *testing.T) {
			a := newApp()
			a.startDemo()
			defer a.reset()
			switch screen {
			case "bots":
				a.tab = 1
			case "projects":
				a.tab = 2
			case "settings":
				a.tab = 3
			case "appearance":
				a.page = themes
			case "devices":
				a.page = devices
			case "archived":
				a.page = archived
			case "compose":
				a.page = composeChat
			case "profile":
				a.showBot(a.overview.Bots[0])
			case "project":
				a.project, a.page = a.overview.Projects[0], project
			}
			v := newTester(t, a.view, 390, 844)
			v.Advance(time.Second)
			before := len(v.Remakes())
			for range 16 {
				a.overview.Chats[1].Preview += " delta"
				a.changed()
				v.Frame()
			}
			checkAppBindings(t, v)
			if len(v.Remakes()) != before {
				t.Fatalf("background preview rebuilt %s: %+v", screen, v.Remakes()[before:])
			}
		})
	}
}
