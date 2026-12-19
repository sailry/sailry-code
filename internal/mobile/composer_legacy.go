//go:build !mygo1

package mobile

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (a *app) composerView(c *ui.Context, ch inbox.Chat, room float32) {
	th, t := a.thread, c.Theme()
	issue := th.composerIssue()
	if issue != "" && (th.pending != nil || th.request != "") {
		hint(c, issue)
	}
	offline := a.demo == nil && !a.overview.Connected
	if th.pending != nil {
		a.pendingControl(c)
		return
	}
	if th.request != "" {
		if !offline {
			primary(c, i18n.T("composer_check_send_status"), func() { a.submit("") })
		}
		return
	}
	active := th.active()
	geometry := th.measureComposer(ch, room, issue)
	tray, mentions, compact := geometry.tray, geometry.mentions, geometry.compact
	room = geometry.room
	if compact {
		if geometry.strip > 0 {
			a.compactDraft(c, ch, geometry.strip, issue, tray, mentions)
		}
	} else if issue != "" {
		hint(c, issue)
	}
	if !compact {
		if th.attaching {
			hint(c, i18n.T("composer_preparing_attachment"))
		}
		if len(th.files) > 0 {
			a.filesBar(c)
		}
		if mentions {
			a.mentionBar(c, ch)
		}
	}
	placeholder := i18n.T("common_message")
	if active != "" {
		placeholder = i18n.T("composer_queue_a_message")
	}
	panel := ui.Column(c.Key("composer")).Shrink(0).Margin(5, 13, 6, 13).Padding(4, 6).Background(t.Surface)
	if room < 66 {
		panel.Margin(2, 13).Padding(2, 6)
	}
	shadow := composerShadow
	if t.Dark {
		shadow = dockShadow
	}
	panel.Shadow(0, 5, 22, 0, shadow).Children(func() {
		// A single editor keeps its native selection, undo history and marked
		// text while the buttons move into the second row.
		var inputs form.Fields
		const lineHeight = 24
		lines := min(5, max(1, 1+int((room-118)/lineHeight)))
		input := inputs.Editor(c.Key(th.inputSeq), &th.draft, true).Placeholder(placeholder).Label(placeholder).
			MinHeight(44).Lines(1, lines).Background(ui.Transparent).Border(0, t.Border).
			FontSize(16).FixedLineHeight(lineHeight).FocusRing(false).Disabled(th.sending)
		focused := input.Focused()
		if focused && th.menu == "attach" {
			th.menu = ""
		}
		var target float32
		expand := geometry.expand
		if expand && (focused || th.draft != "" || inputs.Composing || tray || th.menu == "members" || th.menu == "quick") {
			target = 1
		}
		amount := panel.Animate("editor", target, 160*time.Millisecond)
		if !expand {
			amount = 0
		}
		border := t.Border
		if focused {
			border = t.Accent.Alpha(.33)
		}
		panel.Border(1, border).Radius(27 - 4*amount)
		input.ZIndex(1).MarginLeft(48*(1-amount)).MarginRight(48*(1-amount)).Padding((44-lineHeight)/2, 11*amount)
		ui.Row(c.Key("controls")).FillWidth().Height(44).MarginTop(-44 * (1 - amount)).AlignItems(ui.Center).Gap(4).Children(func() {
			button(ui.Box(c).Size(44, 44).Shrink(0).Radius(22).Center().Disabled(th.editing != 0 || th.locked() || inputs.Composing), i18n.T("common_more_actions"), func() {
				th.toggleAttachments()
			}).Children(func() {
				var angle float32
				if tray || th.menu == "members" {
					angle = 45
				}
				i := icon(c, plus, 22, t.Text)
				i.Rotate(i.Animate("open", angle, 165*time.Millisecond))
			})
			if target > 0 && amount > .5 {
				ui.Row(c.Key("options")).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Center).Opacity(amount).Children(func() {
					a.longTaskButton(c, ch, th.locked() || inputs.Composing)
					a.composerOptions(c, ch, th.locked() || inputs.Composing)
				})
			} else {
				ui.Box(c).Grow(1).IgnoreInput(true)
			}
			title, glyph, bg, fg := i18n.T("composer_send"), send, accentFill(t), outgoingText
			action := a.composerAction(ch, active, inputs.Composing)
			if action.turn != "" {
				title, glyph, bg, fg = i18n.T("composer_stop"), stop, t.Accent.Alpha(.14), t.Accent
			} else if action.empty {
				bg, fg = t.SurfaceHover, t.TextMuted
			}
			button(ui.Box(c.Key("action")).Size(44, 44).Shrink(0).Radius(22).Center().Disabled(action.disabled), title, func() { a.submit(action.turn) }).Children(func() {
				ui.Box(c).Size(39, 39).Radius(20).Center().Background(bg).Children(func() { icon(c, glyph, 22, fg) })
			})
		})
	})
	if tray && !compact {
		a.attachMenu(c, ch)
	}
}

func (a *app) longTaskButton(c *ui.Context, ch inbox.Chat, disabled bool) {
	t := c.Theme()
	ink, title := t.TextMuted, i18n.T("common_enable_long_tasks")
	if a.longEnabled(ch) {
		ink, title = t.Accent, i18n.T("common_disable_long_tasks")
	}
	button(ui.Box(c.Key("long")).Size(44, 44).Shrink(0).Center().AccessSelected(a.longEnabled(ch)).Disabled(disabled), title, func() {
		a.chooseLongTask(ch)
	}).Children(func() { icon(c, clockIcon, 22, ink) })
}

// Show model and permission controls only when the input is expanded.
func (a *app) composerOptions(c *ui.Context, ch inbox.Chat, disabled bool) {
	t, config := c.Theme(), a.configFor(ch)
	if scope := a.permissionScope(ch); scope != inbox.PermissionAskOnly {
		value := a.permissionFor(ch, scope)
		symbol, color := permissionIcon(c, value)
		button(ui.Box(c).Size(44, 44).Center().Disabled(disabled), i18n.T("common_permissions")+i18n.T("common_clause_separator")+permissionName(value), func() {
			a.openConfiguration("permission")
		}).Children(func() {
			if value == "full" {
				ui.Box(c).Size(38, 38).Radius(19).Background(t.Warning.Alpha(.12)).Center().Children(func() { icon(c, symbol, 22, color) })
			} else {
				icon(c, symbol, 22, color)
			}
		})
	}
	ui.Box(c).Grow(1)
	name := wire.String(config, "model")
	if name == "" {
		name = i18n.T("config_host_default")
	}
	button(ui.Box(c.Key("model")).Size(44, 44).Center().Disabled(disabled), i18n.T("common_model")+i18n.T("common_clause_separator")+name, func() {
		a.openConfiguration("model")
	}).Children(func() { icon(c, modelsIcon, 22, t.TextMuted) })

}

// When the keyboard leaves too little height to stack draft controls,
// share one horizontal strip. Keep the editor mounted below the strip.
func (a *app) compactDraft(c *ui.Context, ch inbox.Chat, h float32, issue string, tray, mentions bool) {
	th := a.thread
	width := max(1, viewport.ContentWidth(c)-26)
	viewport.Strip(c.Key("draft-strip")).Height(h).Shrink(0).Children(func() {
		ui.Row(c).Height(h).AlignItems(ui.Center).PaddingX(13).Gap(8).Children(func() {
			if issue != "" || th.attaching {
				if issue == "" {
					issue = i18n.T("composer_preparing_attachment")
				}
				viewport.Scroll(c).Width(min(width, 340)).MaxHeight(h).Children(func() {
					ui.Text(c, issue).FontSize(14).TextColor(c.Theme().TextMuted).PaddingX(6)
				})
			}
			if tray {
				ui.Row(c).Width(min(width, 360)).Height(h).Radius(18).Background(c.Theme().Surface).AlignItems(ui.Center).Children(func() {
					a.attachmentActions(c, ch, func(c *ui.Context, title string, s *ui.SVG, ink ui.Color, fn func()) {
						button(ui.Box(c.Key(title)).Height(44).Grow(1).Basis(0).Center(), title, fn).Children(func() { icon(c, s, 22, ink) })
					})
				})
			} else if mentions {
				a.mentionButtons(c, a.matchingMembers(ch), 94, min(54, h))
			}
			for i, f := range th.files {
				ui.Column(c.Key(i)).Width(min(276, width)).Children(func() { a.draftFileCard(c, f, i, h) })
			}
		})
	})
}

func (a *app) mentionBar(c *ui.Context, ch inbox.Chat) {
	t, members := c.Theme(), a.matchingMembers(ch)
	if len(members) == 0 {
		return
	}
	available := max(0, viewport.ContentWidth(c)-26)
	width := max(float32(94), available/float32(len(members)))
	ui.Box(c.Key("mentions")).Height(54).MarginX(13).Radius(19).ClipInset(0, 0, 0, 0, 19).Background(t.Surface).Transition(reveal).Shrink(0).Children(func() {
		ui.ScrollHorizontal(c).Fill().Scrollbars(false).Children(func() {
			ui.Row(c).Height(54).Children(func() {
				a.mentionButtons(c, members, width, 54)
			})
		})
	})
}

func (a *app) mentionButtons(c *ui.Context, members []inbox.Bot, width, height float32) {
	th, t := a.thread, c.Theme()
	for _, b := range members {
		button(ui.Row(c.Key(b.ID)).Width(width).Height(height).Center().Gap(7).PaddingX(8).Disabled(th.locked() || th.pending != nil), b.Name, func() {
			th.insertMention(b)
		}).Children(func() {
			a.avatar(c, b.ID, false, 30)
			label(c, b.Name, 15, t.Text).Shrink(1)
		})
	}
}
