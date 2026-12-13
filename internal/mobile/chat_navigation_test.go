package mobile

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestChatProfileRestoresThreadAndOrigin(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	a.bot = a.overview.Bots[1]
	a.groupParent = a.overview.Bots[0]
	a.page, a.parent = contact, home
	a.openThread(a.overview.Chats[0])
	th := a.thread
	th.draft = "unfinished"
	v := ui.NewTester(a.view, 390, 844)
	v.SetInsets(48, 0, 34, 0)
	v.Frame()
	for _, jump := range []bool{false, true} {
		tap(t, v, "Group profile")
		if a.page != contact || !a.bot.Group || a.groupParent.ID != "" {
			t.Fatal("group profile did not open above the chat")
		}
		tap(t, v, "Chen")
		if a.bot.ID != "role:b" || a.groupParent.ID != "team:dev" {
			t.Fatal("member did not open with the current group as parent")
		}
		if jump {
			a.jumpChat(th.chat.ID)
		} else {
			a.back()
			if a.page != contact || !a.bot.Group {
				t.Fatal("member skipped its group")
			}
			a.back()
		}
		if a.page != chat || a.thread != th || th.profile != nil || th.draft != "unfinished" || th.ctx.Err() != nil || a.bot.ID != "role:b" || a.groupParent.ID != "team:dev" {
			t.Fatal("return lost the chat or its original navigation stack")
		}
		v.Frame()
	}
	a.back()
	if a.page != contact || a.bot.ID != "role:b" {
		t.Fatal("chat did not return to the original member")
	}
	a.back()
	if !a.bot.Group {
		t.Fatal("missing parent group")
	}
}

func TestRevokedChatLeavesIndependentFilePanelOpen(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.startDemo()
	old := a.overview.Chats
	ch := old[2]
	a.openThread(ch)
	th := a.thread
	th.draft = "do not send"
	a.push("files", a.overview.Projects[0])
	panel := a.panel
	a.expireThread(th)
	if panel == nil || a.panel != panel || a.page != details || panel.from != home {
		t.Fatal("lost the editor or retained a revoked return destination")
	}
	if a.thread != nil || th.items != nil || th.ctx.Err() == nil || a.drafts[draftKey(ch)] != nil {
		t.Fatal("revoked thread retained drafts, messages or a subscription")
	}
	if len(a.overview.Chats) != len(old)-1 || old[2].ID != ch.ID {
		t.Fatal("revocation modified a published snapshot")
	}
	a.pop()
	if a.page != home {
		t.Fatal("file panel returned to revoked chat")
	}
	a.openThread(ch)
	a.thread.draft = "new draft"
	a.expireThread(th)
	if a.thread == nil || a.thread.draft != "new draft" || a.drafts[draftKey(ch)] != a.thread.composer {
		t.Fatal("old subscription removed a new draft")
	}
}
