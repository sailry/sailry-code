package desktop

import (
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type boardTask struct {
	facts   taskPaneFacts
	item    service.Item
	session protocol.SessionID // the execution conversation, if available
}

// renderTaskHeader names the task by number and stage. The full title leads
// the details body, so the header does not repeat it.
func renderTaskHeader(c *ui.Context, item service.Item) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key("task-heading")).Grow(1).MinWidth(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
		ui.Text(c, itemNumber(item.ID)).FontSize(m.title).TextColor(p.Foreground).SingleLine().Shrink(0)
		ui.Row(c.Key("stage")).Shrink(1).MinWidth(0).Gap(m.tight).AlignItems(ui.Center).Children(func() {
			statusMark(c, item.Status)
			ui.Text(c, statusLabel(c, item.Status)).FontSize(m.caption).TextColor(p.MutedForeground).
				SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		})
	})
}

// renderTaskDetails shows the task before its conversation (renderTaskPane).
func (p *workbench) renderTaskDetails(c *ui.Context, task boardTask) { p.renderTaskPane(c, task) }

// renderTaskConversation mounts the task's execution conversation, composer
// included, while it is open below the details.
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
			return p.active && p.board && p.boardItem == task.item.ID && p.data.connected &&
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
		Match:    func(s view.Session) bool { return !s.Archived && s.ID == source },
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
