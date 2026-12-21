package mobile

import (
	"context"
	"maps"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/attention"
	"github.com/sailry/sailry-code/internal/mobile/contacts"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/resources"
	"github.com/sailry/sailry-code/internal/mobile/settings"
	"github.com/sailry/sailry-code/internal/mobile/updates"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type subpage interface {
	Draw(*ui.Context)
	Back() bool
	Close()
}

// A pushed page retains the conversation and its draft. Its callbacks
// become invalid before the parent resumes, even on a device change.
type pageOwner struct {
	parent *pageOwner
	reader *linkedDocument
	depth  int
	ctx    context.Context
	subpage
	from   route
	cancel context.CancelFunc
}

// The same project can be open on different branches. Tools launched
// from a chat must use its worktree without changing the project default.
func (a *app) projectResources(scope wire.Object) wire.Object {
	project := maps.Clone(scope)
	if project == nil {
		project = wire.Object{}
	}
	project["worktrees"] = a.overview.Worktrees
	if a.thread != nil {
		ch := a.currentChat()
		if ch.ProjectID != "" && ch.ProjectID == project["id"] && ch.Worktree != "" {
			project["worktree"] = ch.Worktree
		}
	}
	return project
}

func (a *app) push(section string, scope wire.Object) {
	defer a.changed()
	if a.host == nil {
		return
	}
	depth := 0
	if a.panel != nil {
		// Only a task link can push a report over an existing document or
		// task. Keep the original view and its drafts until Back.
		if section != "tasks" || scope["openTask"] == nil && scope["openSession"] == nil {
			return
		}
		depth = a.panel.depth + 1
		if depth >= 4 {
			a.alerts.toast = i18n.T("common_link_failed")
			return
		}
	}
	ctx, cancel := context.WithCancel(a.host)
	owner := &pageOwner{ctx: ctx, from: a.page, cancel: cancel, parent: a.panel, reader: a.reader, depth: depth}
	a.panel, a.reader = owner, nil
	a.page = details
	post := func(update func()) { a.post(ctx, update) }
	exit := func() {
		if a.panel == owner {
			a.pop()
			a.changed()
		}
	}
	switch section {
	case "files", "git", "ports", "worktrees":
		project := a.projectResources(scope)
		project["computer"] = a.hostLabel()
		if a.demo != nil {
			project["sample"] = a.sample
			project["art"] = markData
			project["avatar"] = a.avatar
		}
		v := resources.New(ctx, a.client, project, section, post, exit)
		v.Recovering = a.recovering
		v.Window = a.win
		v.OpenPreview = func(d document.Source) {
			if a.panel == owner && ctx.Err() == nil {
				a.openDocument(d, "")
			}
		}
		v.Links = func(ctx context.Context, tree, name string) document.Links {
			return a.links(ctx, a.origin("", "", tree, name))
		}
		owner.subpage = v
	case "updates":
		v := updates.New(ctx, a.demo != nil, post, exit)
		v.Recovering = a.recovering
		v.Mark = mark
		owner.subpage = v
	case "models", "usage":
		v := settings.New(ctx, a.client, section, post, exit)
		v.Recovering = a.recovering
		v.DefaultProvider = wire.String(a.overview.Defaults, "provider")
		if a.demo != nil {
			v.UseSample(a.sample)
		}
		owner.subpage = v
	case "contacts":
		if scope == nil {
			scope = wire.Object{}
		}
		scope["bots"], scope["providers"], scope["faces"] = a.overview.Bots, a.overview.Providers, faces
		if a.demo != nil {
			scope["demo"] = a.sample
		}
		scope["saved"] = func(id, name string) {
			if a.panel != owner {
				return
			}
			if a.demo != nil {
				members, _ := scope["members"].([]string)
				a.demoContact(id, name, members)
			}
			if owner.from == contact && a.bot.ID == id {
				if name == "" {
					if a.groupParent.ID != "" {
						a.bot, a.groupParent = a.groupParent, inbox.Bot{}
					} else {
						if a.thread != nil && a.thread.profile != nil {
							a.closeThread()
						}
						owner.from = a.parent
						a.bot = inbox.Bot{}
					}
				} else {
					a.bot.Name = name
				}
			}
		}
		editor := contacts.New(ctx, a.client, scope, post, exit)
		editor.Recovering = a.recovering
		editor.Avatar = a.avatar
		owner.subpage = editor
	case "tasks":
		if scope == nil {
			scope = wire.Object{}
		}
		scope["overview"], scope["avatar"] = a.overview, a.avatar
		scope["checklist"] = (&thread{expanded: map[string]bool{}}).checklist
		scope["open"] = func(id string) {
			if a.panel != owner {
				return
			}
			defer a.changed()
			a.closePanels()
			a.jumpChat(id)
		}
		scope["openBot"] = func(id string) {
			if a.panel != owner {
				return
			}
			defer a.changed()
			a.closePanels()
			for _, b := range a.overview.Bots {
				if b.ID == id {
					a.closeThread()
					a.page = home
					a.showBot(b)
					return
				}
			}
			a.notice = i18n.T("message_assistant_unavailable")
		}
		if a.demo != nil {
			for _, ch := range a.overview.Chats {
				if session := wire.String(scope, "session"); !ch.Running || session != "" && session != ch.ID {
					continue
				}
				for _, msg := range a.demo[ch.ID] {
					if msg.Running && len(msg.Steps) > 0 {
						scope["steps"], scope["stepsSession"] = msg.Steps, ch.ID
					}
				}
			}
			scope["demo"] = a.sample
		}
		v := attention.New(ctx, a.client, scope, post, exit)
		v.Recovering = a.recovering
		v.Links = func(ctx context.Context, session, tree string) document.Links {
			if tree == "" && a.thread != nil && session != "" && session == a.thread.chat.ID {
				tree = a.thread.chat.Worktree
			}
			return a.links(ctx, a.origin(session, "", tree, ""))
		}
		owner.subpage = v
	default:
		a.pop()
	}
}

func (a *app) pop() {
	if owner := a.panel; owner != nil {
		a.closeDocuments()
		a.panel, a.reader = owner.parent, owner.reader
		a.page = owner.from
		owner.cancel()
		if owner.subpage != nil {
			owner.Close()
		}
		if a.page == chat {
			a.acknowledgeRead()
		}
	}
}

// A session jump or reset discards every suspended reader, including the
// one from which a task link was opened.
func (a *app) closePanels() {
	for a.panel != nil {
		a.pop()
	}
	a.closeDocuments()
}

func (a *app) jumpChat(id string) {
	if a.thread != nil && a.thread.chat.ID == id {
		a.closeDocuments()
		// An explicit jump targets the transcript, not the enclosing
		// attachment or the options page behind the artifact list.
		th := a.thread
		th.statusPanel = ""
		if th.menu == "artifacts" {
			th.leaveMenu()
			if th.menu == "options" {
				th.leaveMenu()
			}
		}
		if a.thread.profile != nil {
			a.returnToChat()
			return
		}
		a.page = chat
		a.acknowledgeRead()
		return
	}
	for _, ch := range a.overview.Chats {
		if ch.ID == id {
			a.closeThread()
			a.page = home
			a.openThread(ch)
			return
		}
	}
	a.notice = i18n.T("chat_unavailable")
	if a.thread != nil {
		a.thread.issue = a.notice
	}
}

func (a *app) tasksForChat() { a.openChatRequests("") }

func (a *app) openChatRequests(request string) {
	ch := a.currentChat()
	if ch.ID != "" {
		scope := wire.Object{"session": ch.ID, "revision": ch.Revision(), "openRequest": request}
		if a.demo != nil {
			scope["running"], scope["pending"] = ch.Running, ch.Pending
			scope["handled"] = func() {
				for i, it := range a.overview.Chats {
					if it.ID == ch.ID {
						a.overview.Chats[i].Pending = false
					}
				}
			}
		}
		a.push("tasks", scope)
	}
}
