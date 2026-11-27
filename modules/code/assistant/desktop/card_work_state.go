package desktop

import (
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// cardWorkState describes the linked conversation, not the card's board phase.
type cardWorkState uint8

const (
	cardWorkNone cardWorkState = iota
	cardWorkUnknown
	cardWorkQueued
	cardWorkRunning
	cardWorkStopping
	cardWorkAwaitingReply
	cardWorkAwaitingApproval
	cardWorkTurnFinished
	cardWorkInterrupted
)

func projectCardWorkState(source *view.Session, connected bool) cardWorkState {
	if !connected || source == nil {
		return cardWorkUnknown
	}
	activity := &source.Activity
	run := activity.Run
	// Forks may inherit another session's run, but only the linked session's
	// own activity can establish its work state.
	if run == nil || run.Origin != nil && *run.Origin != source.ID {
		if !source.Archived && activity.Queued != 0 {
			return cardWorkQueued
		}
		return cardWorkUnknown
	}
	switch run.Status {
	case "completed":
		// The summary retains the finished run until a queued turn starts.
		if !source.Archived && activity.Queued != 0 {
			return cardWorkQueued
		}
		return cardWorkTurnFinished
	case "cancelled", "failed", "interrupted":
		return cardWorkInterrupted
	}
	if source.Archived {
		return cardWorkUnknown
	}
	switch run.Status {
	case protocol.ConversationStatusQueued:
		return cardWorkQueued
	case protocol.ConversationStatusStopping:
		return cardWorkStopping
	case protocol.ConversationStatusRunning:
		if activity.Waiting != nil {
			switch *activity.Waiting {
			case "input":
				return cardWorkAwaitingReply
			case "approval":
				return cardWorkAwaitingApproval
			default:
				return cardWorkUnknown
			}
		}
		// Run-level waits (e.g. controller login) are not a reply or approval.
		if run.Waiting == nil {
			return cardWorkRunning
		}
	}
	return cardWorkUnknown
}

func cardWorkStateLook(p *theme.Palette, state cardWorkState) (key string, ink ui.Color) {
	key, ink = "assistant_card_state_unknown", p.MutedForeground
	switch state {
	case cardWorkRunning:
		key, ink = "assistant_card_running", p.Info
	case cardWorkQueued:
		key, ink = "assistant_activity_queued", p.Info
	case cardWorkStopping:
		key, ink = "chat_stopping", p.Warning
	case cardWorkAwaitingReply:
		key, ink = "assistant_activity_input", p.Warning
	case cardWorkAwaitingApproval:
		key, ink = "assistant_activity_approval", p.Warning
	case cardWorkTurnFinished:
		key = "assistant_card_turn_finished"
	case cardWorkInterrupted:
		key, ink = "assistant_card_interrupted", p.Warning
	}
	return key, ink
}

// cardWorkStateLabel names the state as the task conversation's, so it is
// not read as the card's stage.
func cardWorkStateLabel(c *ui.Context, state cardWorkState) string {
	key, _ := cardWorkStateLook(theme.Of(c), state)
	return i18n.T(c, "assistant_card_session_state", "state", i18n.T(c, key))
}

// renderCardWorkState is a caption in the card's footer: only the dot takes
// the state's color, so a run state never competes with the lane's stage.
func renderCardWorkState(c *ui.Context, state cardWorkState) {
	if state == cardWorkNone {
		return
	}
	p, m := theme.Of(c), metricsOf(c)
	key, ink := cardWorkStateLook(p, state)
	dot := m.dot * 0.75
	row := ui.Row(c).Role(ui.RoleGroup).Label(cardWorkStateLabel(c, state)).MinWidth(0).Shrink(1).Gap(m.tight).AlignItems(ui.Center).Children(func() {
		ui.Box(c.Key("dot")).Size(dot, dot).Radius(dot / 2).Background(ink).Shrink(0)
		ui.Text(c.Key("label"), i18n.T(c, key)).FontSize(m.caption).TextColor(p.MutedForeground).
			SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
	})
	kit.Tooltip(c, row, cardWorkStateLabel(c, state))
}
