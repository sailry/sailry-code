package desktop

import (
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type boardTask struct {
	facts   taskPaneFacts
	item    service.Item
	session protocol.SessionID // the execution conversation, if available
}

// renderTaskConversation mounts the task's execution conversation, composer
// included, while it is open in the task's modal.
func (p *workbench) renderTaskConversation(c *ui.Context, task boardTask) {
	key := struct {
		item    uint64
		session protocol.SessionID
	}{task.item.ID, task.session}
	p.mountTaskConversation(c, key, view.ConversationSpec{
		Session: task.session,
		Match: func(s view.Session) bool {
			return !s.Archived && matchesCardSource(task.item, s)
		},
		CanSend: func() bool {
			selected := p.projection.Task
			return p.active && p.boardItem == task.item.ID && p.data.connected &&
				selected != nil && selected.session == task.session
		},
	})
}

// renderTaskSource mounts the discussion the task came from, read only: the
// discussion is written from its recipient's conversation, not the board, so
// the pinned mount shows neither composer nor tools.
func (p *workbench) renderTaskSource(c *ui.Context, task boardTask) {
	source := task.facts.SourceSession
	key := struct {
		item   uint64
		source protocol.SessionID
	}{task.item.ID, source}
	p.mountTaskConversation(c, key, view.ConversationSpec{
		Session:  source,
		ReadOnly: true,
		Tools:    p.deskTools(p.scopeFor(sailry)),
		Match: func(s view.Session) bool {
			return s.ID == source && s.Delegation == nil && (!s.Archived || deskRecipient(s) != "" || p.matchesProjectHistory(p.scopeFor(sailry), s))
		},
	})
}

// mountTaskConversation owns one native conversation mount while its element
// is rendered. Switching or closing the view unmounts the element, which
// releases the mount without stopping the session; drafts stay with their
// session.
func (p *workbench) mountTaskConversation(c *ui.Context, key any, spec view.ConversationSpec) {
	body := ui.Column(c.Key(key)).Fill().MinWidth(0).MinHeight(0)
	mounted := ui.Local(body, "assistant-task-conversation", func() view.Conversation {
		if p.services.MountConversation == nil {
			return view.Conversation{}
		}
		return p.services.MountConversation(spec)
	})
	if mounted.Close != nil {
		body.OnUnmount(mounted.Close)
	}
	body.Children(func() {
		if mounted.Render == nil {
			activityNotice(c.Key("task-unavailable"), nil, i18n.T(c, "assistant_unavailable"))
			return
		}
		mounted.Render(c)
	})
}
