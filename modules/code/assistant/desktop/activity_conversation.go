package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
)

func renderActivityHeader(c *ui.Context, activity activityEntry, close func()) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c).Grow(1).MinWidth(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
		label := i18n.T(c, "assistant_activity_back")
		button := ui.ButtonBase(c.Key("back")).Label(label).Padding(m.tight, m.item).Radius(p.Radius).
			Shrink(0).FocusRingColor(p.Ring).Cursor(ui.CursorPointer).OnClick(close)
		if button.Pressed() {
			button.Background(p.Active)
		} else if button.Hovered() {
			button.Background(p.Hover)
		}
		button.Children(func() { ui.Text(c, label).FontSize(m.caption).TextColor(p.Foreground) })
		ui.Text(c, activityTitle(c, activity.Title)).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).
			SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
	})
}

func (p *workbench) renderActivityConversation(c *ui.Context, row activityEntry) {
	if p.services.MountConversation == nil {
		activityNotice(c, nil, i18n.T(c, "assistant_unavailable"))
		return
	}
	target := row.target
	body := ui.Column(c.Key(target)).Fill().MinWidth(0).MinHeight(0)
	mounted := ui.Local(body, "assistant-activity-conversation", func() view.Conversation {
		return p.services.MountConversation(view.ConversationSpec{
			Session: target.session,
			Match:   func(s view.Session) bool { return !s.Archived && target.matches(s) },
			CanSend: func() bool {
				current := p.projection.ActivityView
				return p.active && p.visible() && !p.board && p.data.connected && current != nil &&
					p.openedActivity == target && current.target == target
			},
		})
	})
	// Only the details pane owns this mount; the main discussion and its draft
	// stay selected when the pane is opened, folded, or replaced.
	body.OnUnmount(mounted.Close).Children(func() {
		if mounted.Render == nil {
			activityNotice(c, nil, i18n.T(c, "assistant_unavailable"))
			return
		}
		mounted.Render(c)
	})
}
