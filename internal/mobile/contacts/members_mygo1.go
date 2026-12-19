//go:build mygo1

package contacts

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (v *View) portraits(c *ui.Context) {
	faces, _ := v.scope["faces"].([]*ui.SVG)
	if len(faces) == 0 && v.Avatar == nil {
		return
	}
	labels := portraitLabels()
	icon := ui.NewSignal(v.icon)
	ui.DynamicOn(func() float32 { return portraitSize(c.Size().Get().Width) }, func(size float32) {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Padding(4, 7)).Children(func() {
			for _, i := range []int{0, 2, 1, 3, 4} {
				if i >= len(faces) && v.Avatar == nil {
					continue
				}
				selected := func() bool { return icon.Get() == icons[i] }
				ui.Box().Key(i).Style(s.Size(size), s.Radius(17), centered, s.When(selected, s.BorderWidth(2), s.BorderColor(s.Palette.Accent))).Role(ui.RoleButton).Label(labels[i]).AccessSelected(selected).OnClick(func() {
					v.icon = icons[i]
					icon.Set(v.icon)
				}).Children(func() {
					if v.Avatar != nil {
						v.Avatar(c, icons[i], false, size-8)
					} else {
						ui.Image(faces[i]).Style(s.Size(size - 14))
					}
				})
			}
		})
	})
}

func (v *View) roster(c *ui.Context) {
	t := &s.Palette
	ui.Text(i18n.T("contact_members")).Style(s.FontSize(15), s.TextColor(t.TextMuted), s.Padding(6, 5, 0, 5))
	lead := ui.NewSignal(v.lead)
	ui.DynamicOn(func() bool { return c.Size().Get().Width < 360 }, func(compact bool) {
		gutter, gap, avatar := float32(15), float32(11), float32(39)
		if compact {
			gutter, gap, avatar = 12, 8, 36
		}
		viewport.Card(c).Style(s.PaddingX(gutter)).Children(func() {
			shown := v.eachMember(func(id, member string, divider bool) {
				if divider {
					ui.Box().Style(s.Height(1), s.MarginLeft(20+avatar+2*gap), s.Background(t.Border))
				}
				selected := ui.NewSignal(slices.Contains(v.members, id))
				toggle := func() {
					v.toggle(id)
					selected.Set(slices.Contains(v.members, id))
					lead.Set(v.lead)
					v.publish()
				}
				ui.Row().Key(id).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(gap), s.MinHeight(64)).Children(func() {
					ui.Row().Style(s.MinHeight(60), s.Gap(gap), s.Align(s.Center)).Role(ui.RoleButton).Label(member).AccessSelected(selected.Get).OnClick(toggle).Children(func() {
						ui.Box().Style(s.Size(20), s.Radius(10), centered, s.BorderWidth(1.5), s.BorderColor(t.TextMuted.Alpha(.55)), s.When(selected.Get, s.BorderWidth(0), s.Background(t.Accent))).Children(func() {
							ui.Show(selected, func() { ui.Icon(memberCheck).Style(s.Size(14), s.TextColor(t.AccentText)) })
						})
						if v.Avatar != nil {
							v.Avatar(c, "role:"+id, false, avatar)
						}
					})
					ui.DynamicOn(selected.Get, func(on bool) {
						ui.Column().Style(flexWidth).Children(func() {
							height, align := float32(54), s.Center
							if on {
								height, align = 34, s.End
								if compact {
									height, align = 44, s.Center
								}
							}
							ui.Row().Style(s.Width(s.Fill), s.Height(height), s.Gap(6), s.Align(s.Center)).Children(func() {
								ui.Row().Style(s.Height(height), flexWidth, s.Align(align)).OnClick(toggle).Children(func() {
									ui.Text(member).Style(s.Width(s.Fill), singleLine, s.TextColor(t.Text), s.FontSize(16))
								})
								if on && compact {
									v.leadAction(lead, id)
								}
							})
							if on {
								v.memberModel(id, member)
							}
						})
						if on && !compact {
							v.leadAction(lead, id)
						}
					})
				})
			}, func(id string) {
				present := ui.NewSignal(true)
				ui.Show(present, func() {
					action(i18n.T("contact_remove_unavailable_member"), t.Danger, func() {
						v.toggle(id)
						present.Set(false)
						lead.Set(v.lead)
						v.publish()
					})
				})
			})
			if !shown {
				ui.Text(i18n.T("contact_create_an_assistant_first")).Style(s.FontSize(15), s.TextColor(t.TextMuted), s.PaddingY(18))
			}
		})
	})
}

func (v *View) memberModel(id, member string) {
	model := child(v.overrides, id)
	name := v.modelName(model)
	ui.Row().Style(s.Height(44), s.Width(s.Fill), s.Gap(4), s.PaddingTop(3), s.Align(s.Start)).Role(ui.RoleButton).Label(memberModelLabel(member, name, model)).OnClick(func() { v.pick(id) }).Children(func() {
		modelLabel(name, model, false)
		ui.Icon(backIcon).Style(s.Size(15), s.Shrink(0), s.Pose(s.Transform{Rotate: -90}), s.MarginTop(2), s.TextColor(s.Palette.TextMuted))
	})
}

func (v *View) leadAction(lead *ui.Signal[string], id string) {
	t := &s.Palette
	ui.Show(func() bool { return lead.Get() == id }, func() {
		ui.Text(i18n.T("contact_coordinator")).Style(s.FontSize(14), s.Padding(5, 8), s.Radius(10), s.Background(t.Accent.Alpha(.1)), s.TextColor(t.Accent))
	}, func() {
		action(i18n.T("contact_set_lead"), t.Accent, func() {
			v.lead, v.notice = id, ""
			lead.Set(id)
			v.publish()
		})
	})
}
