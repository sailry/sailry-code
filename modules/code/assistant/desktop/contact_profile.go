package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// showContactProfile opens a Bot's or Group's profile over the page, as a
// link to it in a reply does, instead of leaving the chat it was read in.
func (p *workbench) showContactProfile(key string) bool {
	resolved, _, ok := resolveBotSchemeRecipient(p, key)
	if !ok {
		return false
	}
	p.profileKey = resolved
	p.invalidate()
	return true
}

func (p *workbench) closeContactProfile() {
	if p.profileKey != "" {
		p.profileKey = ""
		p.invalidate()
	}
}

// renderContactProfile draws the open profile: who the contact is, what it is
// doing for the owner, and for a Group its members.
func (p *workbench) renderContactProfile(c *ui.Context) {
	if p.profileKey == "" {
		return
	}
	rec, ok := p.data.recipient(p.profileKey)
	if !ok {
		p.profileKey = ""
		return
	}
	pal, m := theme.Of(c), metricsOf(c)
	isGroup := rec.Group == "team"
	waiting, _, running, _ := p.contactCardTasks(rec.Key, isGroup)
	waitingCount := p.contactWaitingCount(rec.Key, waiting)
	w, h := c.Size()
	width := min(w-40, float32(400))
	open := true
	panel := kit.Dialog(c.Key("contact-profile"), &open, func() {
		ui.Column(c.Key("frame")).Width(width).MaxHeight(min(h-64, 560)).Shrink(1).MinHeight(0).Gap(m.inset).Children(func() {
			ui.Row(c.Key("head")).FillWidth().Shrink(0).Gap(12).AlignItems(ui.Center).Padding(0, 32, 0, 0).Children(func() {
				renderAvatarAt(c, rec.recipientRow, 44)
				ui.Column(c.Key("who")).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c.Key("name"), rec.displayName(c)).FontSize(m.heading).FontWeight(600).TextColor(pal.PopoverForeground).SingleLine().Ellipsis("…")
					kind := i18n.T(c, "assistant_profile_kind_bot")
					if isGroup {
						kind = i18n.T(c, "assistant_profile_kind_group", "count", len(p.contactMembersFor(rec)))
					}
					ui.Text(c.Key("kind"), kind).FontSize(14).TextColor(pal.MutedForeground).SingleLine()
				})
			})
			if desc := p.contactCardDescription(rec); desc != "" {
				ui.Text(c.Key("desc"), desc).FontSize(14).LineHeight(1.5).TextColor(pal.Foreground.Alpha(0.86)).FillWidth().MaxLines(4).Ellipsis("…")
			}
			// What it is doing for the owner, as two figures.
			ui.Row(c.Key("stats")).FillWidth().Shrink(0).Gap(8).Children(func() {
				stat := func(key, label string, n int, tone ui.Color) {
					ui.Column(c.Key(key)).Grow(1).Basis(0).MinWidth(0).Padding(10, 12).Radius(10).Gap(2).
						Background(pal.Foreground.Alpha(0.04)).Children(func() {
						ui.Text(c.Key("n"), fmt.Sprint(n)).FontSize(m.heading).FontWeight(600).TextColor(tone).SingleLine()
						ui.Text(c.Key("l"), label).FontSize(14).TextColor(pal.MutedForeground).SingleLine()
					})
				}
				waitTone := pal.Foreground
				if waitingCount > 0 {
					waitTone = pal.Warning
				}
				stat("waiting", i18n.T(c, "assistant_card_waiting"), waitingCount, waitTone)
				stat("running", i18n.T(c, "assistant_card_running"), len(running), pal.Foreground)
			})
			if members := p.contactMembersFor(rec); isGroup && len(members) > 0 {
				ui.Column(c.Key("members")).FillWidth().Shrink(1).MinHeight(0).Gap(4).Children(func() {
					ui.Text(c.Key("h"), i18n.T(c, "assistant_card_tab_members")).FontSize(14).TextColor(pal.HeadingInk())
					ui.Scroll(c.Key("list")).FillWidth().Shrink(1).MinHeight(0).Children(func() {
						ui.Column(c.Key("rows")).FillWidth().Gap(2).Children(func() {
							for _, member := range members {
								mem := member
								row := ui.ButtonBase(c.Key(mem.Row.Key)).Label(mem.Row.Name).FillWidth().Padding(6, 8).Radius(8).Gap(10).
									AlignItems(ui.Center).Cursor(ui.CursorPointer).OnClick(func() { p.showContactProfile(mem.Row.Key) })
								if row.Hovered() {
									row.Background(pal.Hover)
								}
								row.Children(func() {
									renderAvatarAt(c, mem.Row, 24)
									ui.Column(c.Key("t")).Grow(1).Shrink(1).MinWidth(0).Children(func() {
										ui.Text(c.Key("n"), mem.Row.displayName(c)).FontSize(14).TextColor(pal.Foreground).SingleLine().Ellipsis("…")
										if mem.Description != "" {
											ui.Text(c.Key("d"), mem.Description).FontSize(kit.CaptionFont).TextColor(pal.HeadingInk()).SingleLine().Ellipsis("…")
										}
									})
								})
							}
						})
					})
				})
			}
		})
	}, kit.DialogOptions{Close: p.closeContactProfile})
	panel.Label(rec.displayName(c))
	if !open {
		p.closeContactProfile()
	}
}
