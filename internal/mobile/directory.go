package mobile

import (
	"path"
	"strings"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (a *app) workspace(p wire.Object) (string, string) {
	id, tree := wire.String(p, "id"), wire.String(p, "worktree")
	for _, item := range a.overview.Worktrees {
		if item["id"] != tree || item["project"] != id {
			continue
		}
		name := path.Base(strings.ReplaceAll(wire.String(item, "path"), "\\", "/"))
		if name == "." || name == "/" {
			name = wire.String(p, "name")
		}
		return name, wire.String(item, "branch")
	}
	if a.demo != nil {
		switch id {
		case "atlas":
			return "harbor-api", "main"
		case "lumen":
			return "lumen-web", "fix/login"
		case "mobile":
			return "mobile-ui", "main"
		}
		return wire.String(p, "name"), "main"
	}
	return wire.String(p, "name"), ""
}

// Keep the active thread and its scroll position while viewing a profile.
type profileOrigin struct {
	bot, group inbox.Bot
}

func (a *app) openProfile(b inbox.Bot) {
	th := a.thread
	th.leaveMenu()
	th.profile = &profileOrigin{a.bot, a.groupParent}
	a.bot, a.groupParent, a.page = b, inbox.Bot{}, contact
	if th.from != contact {
		a.parent = th.from
	}
}

func (a *app) returnToChat() {
	th := a.thread
	a.bot, a.groupParent, a.page = th.profile.bot, th.profile.group, chat
	th.profile = nil
	a.acknowledgeRead()
}

func (a *app) editContact(b inbox.Bot) { a.push("contacts", wire.Object{"bot": b.ID}) }
func (a *app) startChat(b inbox.Bot) {
	a.openThread(inbox.Chat{BotID: b.ID, Title: b.Name, Group: b.Group})
}

func (a *app) botDesk(ch *inbox.Chat, id string) bool {
	return ch.BotID == id && ch.ProjectID == "" && (ch.PermissionScope == inbox.PermissionDirectory || a.demo != nil)
}

// Resolve the current desk at tap time. A writable archived chat is still
// history until the host promotes it after a send.
func (a *app) messageBot(id string) {
	b := a.directoryBot(id)
	if b.ID == "" {
		return
	}
	for i := range a.overview.Chats {
		ch := &a.overview.Chats[i]
		if a.botDesk(ch, id) && !ch.ContactHistory() {
			a.openThread(*ch)
			return
		}
	}
	a.startChat(b)
}

func (a *app) directoryChats(b inbox.Bot) []*inbox.Chat {
	pid := wire.String(a.project, "id")
	var recent []*inbox.Chat
	if a.page != composeChat {
		for i := range a.overview.Chats {
			ch := &a.overview.Chats[i]
			if a.page == contact && a.botDesk(ch, b.ID) || a.page == project && ch.ProjectID == pid {
				recent = append(recent, ch)
			}
		}
	}
	if a.page == contact {
		for i := range a.overview.Archived {
			old := &a.overview.Archived[i]
			if old.ContactHistory() && old.BotID == b.ID {
				recent = append(recent, old)
			}
		}
	}
	return recent
}

func (a *app) directoryChat(ch inbox.Chat, b inbox.Bot) inbox.Chat {
	// The sample inbox leads with the contact name. Inside that
	// contact's history use the opening question to identify the chat.
	if items := a.demo[ch.ID]; len(items) > 0 && items[0].User && items[0].Text != "" &&
		(ch.Title == b.Name || ch.Title == wire.String(a.project, "name")) {
		ch.Title = items[0].Text
	}
	return ch
}

func (a *app) pickRecipient(id string) {
	if a.recipient == id {
		a.recipient = ""
	} else {
		a.recipient = id
	}
}

func (a *app) recipientOptions() ([]int, []wire.Object) {
	var bots []int
	if a.recipient != "project" {
		for i, b := range a.overview.Bots {
			if a.recipient == "role" && b.Group || a.recipient == "team" && !b.Group {
				continue
			}
			bots = append(bots, i)
			if a.recipient == "" && len(bots) == 4 {
				break
			}
		}
	}
	projects := a.overview.Projects
	if a.recipient != "" && a.recipient != "project" {
		projects = nil
	}
	return bots, projects
}

func (a *app) recipientHeading(project bool) string {
	title := i18n.T("directory_frequent")
	switch {
	case project:
		title = i18n.T("common_projects")
	case a.recipient == "role":
		title = i18n.T("directory_my_assistants")
	case a.recipient == "team":
		title = i18n.T("directory_groups")
	}
	return title
}
