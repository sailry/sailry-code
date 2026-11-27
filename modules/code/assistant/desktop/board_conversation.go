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
	item    service.Item
	session protocol.SessionID
}

func renderTaskHeader(c *ui.Context, item service.Item) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key("task-heading")).Grow(1).MinWidth(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
		ui.Text(c, itemNumber(item.ID)).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Shrink(0)
		ui.Text(c, item.Title).FontSize(m.title).TextColor(p.Foreground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
	})
}

func (p *workbench) renderTaskDetails(c *ui.Context, task boardTask) {
	if task.session == (protocol.SessionID{}) || p.services.MountConversation == nil {
		key := "assistant_unavailable"
		if task.item.Session == (protocol.SessionID{}) && task.item.Assignment == (protocol.SessionID{}) {
			key = "assistant_unlinked"
		}
		activityNotice(c.Key("task-unavailable"), nil, i18n.T(c, key))
		return
	}
	key := struct {
		item    uint64
		session protocol.SessionID
	}{task.item.ID, task.session}
	body := ui.Column(c.Key(key)).Fill().MinWidth(0).MinHeight(0)
	mounted := ui.Local(body, "assistant-task-conversation", func() view.Conversation {
		return p.services.MountConversation(view.ConversationSpec{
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
	})
	// The pane, not the board selection, owns the mount. Existing session
	// drafts stay with their session when the shell folds or replaces it.
	body.OnUnmount(mounted.Close).Children(func() {
		if mounted.Render == nil {
			activityNotice(c.Key("task-unavailable"), nil, i18n.T(c, "assistant_unavailable"))
			return
		}
		mounted.Render(c)
	})
}
