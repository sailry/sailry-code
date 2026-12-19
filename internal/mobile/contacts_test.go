package mobile

import (
	"slices"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestDirectoryNavigation(t *testing.T) {
	for _, mode := range []string{"light", "dark"} {
		t.Run(mode, func(t *testing.T) {
			a := newApp()
			a.startDemo()
			defer a.reset()
			if mode == "dark" {
				a.mode = mygo.ThemeDark
			} else {
				a.mode = mygo.ThemeLight
			}
			tt := newTester(t, a.view, 390, 900)
			click := func(label string) { tap(t, tt, label) }
			click("Assistants")
			click("New assistant")
			click("Star")
			click("Enter name")
			tt.Type("UI")
			click("Choose model")
			tap(t, tt, "high")
			click("Save")
			b := a.overview.Bots[len(a.overview.Bots)-1]
			if a.page != home || b.Name != "UI" || portrait(b) != "bot-star-yellow" {
				t.Fatalf("failed to add assistant: %v", tt.Texts())
			}
			click("New group")
			click("Enter name")
			tt.Type("QA")
			click("Chen")
			click("Tang")
			click("Set lead")
			click("Save")
			group := a.overview.Bots[len(a.overview.Bots)-1]
			if !group.Group || group.Name != "QA" || !slices.Equal(group.Members, []string{"role:b", "role:c"}) || group.Profile["lead"] != "c" {
				t.Fatalf("group: %#v, %v", group, tt.Texts())
			}
			tap(t, tt, "QA")
			click("Edit group")
			click("Chen")
			click("Save")
			if a.page != contact || len(a.overview.Bots[len(a.overview.Bots)-1].Members) != 1 {
				t.Fatal("group edit lost")
			}
			click("Edit group")
			click("Remove")
			click("Confirm removal")
			if a.page != home || a.bot.ID != "" || a.client != nil || a.panel != nil {
				t.Fatal("removed group still open")
			}
			click("Dev team")
			click("New chat")
			click("Chat settings")
			click("Model and permissions")
			click("Reasoning")
			tap(t, tt, "high")
			click("Save")
			if a.thread.config["effort"] != "high" || a.overview.Defaults["effort"] != "medium" || !a.canRunLong(a.thread.chat) {
				t.Fatal("demo model setting not isolated")
			}
		})
	}
}

func TestQuestionActionsStayAboveKeyboard(t *testing.T) {
	a := newApp()
	a.startDemo()
	defer a.reset()
	a.openThread(a.overview.Chats[0])
	tt := newTester(t, a.view, 320, 650)
	tt.SetInsets(48, 0, 34, 0)
	tap(t, tt, "View question")
	check := func(bottom float32) ui.Rect {
		t.Helper()
		cancel, ok := tt.AccessByRole(ui.RoleButton, "Cancel request")
		send, found := tt.AccessByRole(ui.RoleButton, "Send answer")
		left, right := cancel.Bounds, send.Bounds
		if !ok || !found || cancel.Offscreen || send.Offscreen || left.Y != right.Y || left.H != right.H || left.W != right.W ||
			left.X+left.W >= right.X || left.H < 44 || right.X+right.W > 320 || right.Y+right.H != 650-bottom-10 {
			t.Fatalf("misplaced question actions above inset %v: %v %v", bottom, left, right)
		}
		return left
	}
	check(34)
	tap(t, tt, "Other")
	tap(t, tt, "Your answer")
	tt.SetInsets(48, 0, 280, 0)
	tt.Frame()
	before := check(280)
	testScroll(tt, 156, 196, 0, 300)
	tt.Frame()
	if check(280) != before {
		t.Fatal("question actions scrolled with the form")
	}
	tap(t, tt, "Cancel request")
	if tt.HasText("Send answer") {
		t.Fatal("cancel did not resolve the request")
	}
}

func TestDemoPendingClearsOnce(t *testing.T) {
	a := newApp()
	a.startDemo()
	defer a.reset()
	a.openThread(a.overview.Chats[0])
	tt := newTester(t, a.view, 380, 840)
	tap(t, tt, "View question")
	tap(t, tt, "Back")
	if a.page != chat || !a.currentChat().Pending {
		t.Fatal("back from the question must return without answering")
	}
	tap(t, tt, "View question")
	tap(t, tt, "Dark")
	tap(t, tt, "Send answer")
	tap(t, tt, "Back")
	if !a.currentChat().Pending || tt.HasText("View question") {
		t.Fatal("answer should leave the independent approval pending")
	}
	tap(t, tt, "Review pending requests")
	tap(t, tt, "Run tests")
	tap(t, tt, "Allow once")
	tap(t, tt, "Back")
	if a.currentChat().Pending || a.page != chat {
		t.Fatalf("stale prompt after answer: %v", tt.Texts())
	}
}
