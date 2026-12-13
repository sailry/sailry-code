package contacts

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func outline(path string) *ui.SVG {
	return ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.8' stroke-linecap='round' stroke-linejoin='round'>" + path + "</svg>"))
}

var (
	backIcon = outline("<path d='M15 6l-6 6 6 6'/>")

	memberCheck = outline("<path d='m5 12 5 5L19 7' stroke-width='2.4'/>")
	modelIcon   = outline("<rect x='5' y='5' width='14' height='14' rx='2'/><path d='M9 9h6v6H9zM8 2v3m4-3v3m4-3v3M8 19v3m4-3v3m4-3v3M2 8h3m-3 4h3m-3 4h3M19 8h3m-3 4h3m-3 4h3'/>")
)

func action(c *ui.Context, title string, ink ui.Color, fn func()) {
	ui.Row(c).MinWidth(44).MinHeight(44).Center().KeepFocus().Role(ui.RoleButton).Label(title).OnClick(fn).Children(func() {
		ui.Text(c, title).FontSize(15).TextColor(ink)
	})
}

func field(c *ui.Context, inputs *form.Fields, label, placeholder string, s *string, multi bool) ui.Element {
	t := c.Theme()
	ui.Text(c, label).FontSize(14).TextColor(t.TextMuted)
	e := inputs.Editor(c.Key(label), s, multi).FillWidth().Height(46).Radius(14).FontSize(16).PaddingX(13).TextColor(t.Text).Border(0, t.SurfaceHover).Background(t.SurfaceHover).Placeholder(placeholder).Label(placeholder)
	if multi {
		e.Height(94).PaddingY(12)
	}
	return e
}

func (v *View) Draw(c *ui.Context) {
	var inputs form.Fields
	t := c.Theme()
	title := i18n.T("contact_new_assistant")
	if v.revision > 0 {
		title = i18n.T("contact_edit_assistant")
	}
	if v.kind == "team" {
		title = i18n.T("contact_new_group")
		if v.revision > 0 {
			title = i18n.T("contact_edit_group")
		}
	}
	if v.picking != "" {
		title = i18n.T("contact_choose_model")
	}
	ui.Row(c).FillWidth().Height(56).Shrink(0).PaddingX(16).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Box(c).Size(44, 44).Center().Radius(22).Background(t.Surface).Role(ui.RoleButton).Label(i18n.T("common_back")).OnClick(func() {
			if !v.Back() {
				v.exit()
			}
		}).Children(func() { ui.Icon(c, backIcon).Size(21, 21).TextColor(t.Text) })
		ui.Text(c, title).SingleLine().MinWidth(0).Grow(1).Basis(0).TextAlign(ui.Center).FontSize(18).TextColor(t.Text)
		if v.request == "" && !v.working && !v.unavailable && !v.confirm && v.picking == "" {
			action(c, i18n.T("common_save"), t.Accent, inputs.Guard(c, v.save))
		} else {
			ui.Box(c).Width(44)
		}
	})
	if v.notice != "" && (!v.confirm || v.unavailable || v.request != "") {
		ui.Text(c, v.notice).Padding(8, 18).TextColor(t.Warning).FontSize(14)
	}
	if v.unavailable {
		if v.notice == "" {
			ui.Text(c, i18n.T("contact_unavailable")).Padding(8, 18).FontSize(15).TextColor(t.TextMuted)
		}
		return
	}
	if v.working {
		status := i18n.T("common_saving")
		if v.confirm {
			status = i18n.T("common_removing")
		}
		if v.request != "" {
			status = i18n.T("common_checking_result")
		}
		ui.Text(c, status).FontSize(14).TextColor(t.TextMuted).Padding(8, 18)
		return
	}
	if v.request != "" {
		action(c, i18n.T("common_check_result"), t.Accent, inputs.Guard(c, v.save))
		return
	}
	if v.picking != "" {
		v.modelList(c)
		return
	}
	placeholder := i18n.T("contact_assistant_name")
	remove := i18n.T("contact_remove_assistant")
	if v.kind == "team" {
		placeholder, remove = i18n.T("contact_group_name"), i18n.T("contact_remove_group")
	}
	viewport.Fade(c, ui.Scroll(c.Key("editor")), &v.scroll, 0).Fill().Children(func() {
		ui.Column(c).FillWidth().Padding(12, 16, 16, 16).Gap(14).Children(func() {
			if v.kind == "role" {
				v.portraits(c)
			}
			viewport.Card(c).Padding(16).Gap(9).Children(func() {
				field(c, &inputs, i18n.T("common_name"), placeholder, &v.name, false).Label(i18n.T("contact_enter_name"))
				field(c, &inputs, i18n.T("common_description"), i18n.T("contact_short_introduction"), &v.description, false)
				if v.kind == "role" {
					v.modelRow(c)
				}
				field(c, &inputs, i18n.T("contact_instructions"), i18n.T("contact_role_and_responsibilities"), &v.instructions, true)
			})
			if v.kind == "team" {
				v.roster(c)
			}
			if v.revision > 0 {
				ui.Row(c).FillWidth().Height(48).Center().Radius(16).Background(t.Danger.Alpha(.09)).Role(ui.RoleButton).Label(i18n.T("contact_remove")).OnClick(func() {
					v.confirm, v.notice = true, ""
				}).Children(func() { ui.Text(c, remove).FontSize(16).TextColor(t.Danger) })
			}
		})
	})
	if v.confirm {
		v.confirmRemove(c, remove)
	}
}

func (v *View) confirmRemove(c *ui.Context, title string) {
	t := c.Theme()
	dismiss := func() { v.Back() }
	_, h := c.Size()
	_, _, bottom, _ := c.SafeArea()
	fraction := max(float32(.28), (222+min(bottom, 64))/max(h, 1))
	viewport.Drawer(c.Key("remove"), title, fraction, dismiss, func() {
		viewport.DrawerHeader(c, title, "", dismiss)
		name := str(v.original, "name")
		msg := i18n.With("contact_confirm_assistant_text", "name", name)
		if v.kind == "team" {
			msg = i18n.With("contact_confirm_group_text", "name", name)
		}
		viewport.Scroll(c).Fill().Children(func() {
			ui.Column(c).FillWidth().Radius(18).Padding(16).Background(t.Surface).Gap(8).Children(func() {
				ui.Text(c, msg).FontSize(15).LineHeight(1.5).TextColor(t.TextMuted)
				if v.notice != "" {
					ui.Text(c, v.notice).FontSize(14).TextColor(t.Warning)
				}
			})
		})
		ui.Row(c).FillWidth().Height(48).Shrink(0).Gap(10).Children(func() {
			for i, name := range []string{i18n.T("common_cancel"), i18n.T("contact_confirm_removal")} {
				bg, ink, run := t.Surface, t.Text, dismiss
				if i == 1 {
					bg, ink, run = t.Danger.Alpha(.1), t.Danger, v.save
				}
				ui.Box(c.Key(i)).Grow(1).Basis(0).Height(48).Center().Radius(16).Background(bg).Role(ui.RoleButton).Label(name).OnClick(run).Children(func() { ui.Text(c, name).FontSize(15).TextColor(ink) })
			}
		})
	})
}

func (v *View) portraits(c *ui.Context) {
	faces, _ := v.scope["faces"].([]*ui.SVG)
	if len(faces) == 0 && v.Avatar == nil {
		return
	}
	t := c.Theme()
	labels := []string{i18n.T("avatar_drop"), i18n.T("avatar_star"), i18n.T("avatar_square"), i18n.T("avatar_flower"), i18n.T("avatar_ghost")}
	width, _ := c.Size()
	size := min(float32(50), max(float32(36), (width-48)/5))
	ui.Row(c).FillWidth().Justify(ui.SpaceBetween).Padding(4, 7).Children(func() {
		for _, i := range []int{0, 2, 1, 3, 4} {
			if i >= len(faces) && v.Avatar == nil {
				continue
			}
			selected := icons[i] == v.icon
			avatar := ui.Box(c.Key(i)).Size(size, size).Radius(17).Center().Role(ui.RoleButton).Label(labels[i]).AccessSelected(selected)
			if selected {
				avatar.Border(2, t.Accent)
			}
			avatar.OnClick(func() { v.icon = icons[i] }).Children(func() {
				if v.Avatar != nil {
					v.Avatar(c, icons[i], false, size-8)
				} else {
					ui.Image(c, faces[i]).Size(size-14, size-14)
				}
			})
		}
	})
}

func (v *View) roster(c *ui.Context) {
	t := c.Theme()
	width, _ := c.Size()
	gutter, gap, avatar := float32(15), float32(11), float32(39)
	compact := width < 360
	if compact {
		gutter, gap, avatar = 12, 8, 36
	}
	ui.Text(c, i18n.T("contact_members")).FontSize(15).TextColor(t.TextMuted).Padding(6, 5, 0, 5)
	viewport.Card(c).PaddingX(gutter).Children(func() {
		shown := map[string]bool{}
		for _, b := range v.bots {
			id, role := strings.CutPrefix(b.ID, "role:")
			if !role || b.Group || id == "" || shown[id] {
				continue
			}
			if len(shown) > 0 {
				ui.Box(c.Key("divider:" + id)).Height(1).MarginLeft(20 + avatar + 2*gap).Background(t.Border)
			}
			shown[id] = true
			x := c.Key(b.ID)
			selected := slices.Contains(v.members, id)
			toggle := func() { v.toggle(id) }
			ui.Row(x).FillWidth().AlignItems(ui.Center).Gap(gap).MinHeight(64).Children(func() {
				ui.Row(x.Key("member")).MinHeight(60).Gap(gap).AlignItems(ui.Center).Role(ui.RoleButton).Label(b.Name).AccessSelected(selected).OnClick(toggle).Children(func() {
					mark := ui.Box(c).Size(20, 20).Radius(10).Center()
					if selected {
						mark.Background(t.Accent).Children(func() { ui.Icon(c, memberCheck).Size(14, 14).TextColor(t.AccentText) })
					} else {
						mark.Border(1.5, t.TextMuted.Alpha(.55))
					}
					if v.Avatar != nil {
						v.Avatar(x, b.ID, false, avatar)
					}
				})
				ui.Column(x.Key("identity")).Grow(1).Basis(0).MinWidth(0).Children(func() {
					height, align := float32(54), ui.Center
					if selected {
						height, align = 34, ui.End
						if compact {
							height, align = 44, ui.Center
						}
					}
					ui.Row(x.Key("name")).FillWidth().Height(height).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Row(x.Key("toggle")).Height(height).Grow(1).Basis(0).MinWidth(0).AlignItems(align).OnClick(toggle).Children(func() {
							ui.Text(c, b.Name).FillWidth().SingleLine().Ellipsis("…").TextColor(t.Text).FontSize(16)
						})
						if selected && compact {
							v.leadAction(x, id)
						}
					})
					if !selected {
						return
					}
					model := child(v.overrides, id)
					name := v.modelName(model)
					sep := i18n.T("common_clause_separator")
					label := i18n.T("contact_choose_model") + sep + b.Name + sep + name
					if effort := wire.EffortLabel(model["effort"]); effort != "" && effort != "default" {
						label += sep + effort
					}
					ui.Row(x.Key("model")).Height(44).FillWidth().Gap(4).PaddingTop(3).AlignItems(ui.Start).Role(ui.RoleButton).Label(label).OnClick(func() { v.picking = id; v.notice = "" }).Children(func() {
						modelLabel(c, name, model, false)
						ui.Icon(c, backIcon).Size(15, 15).Shrink(0).Rotate(-90).MarginTop(2).TextColor(t.TextMuted)
					})
				})
				if selected && !compact {
					v.leadAction(x, id)
				}
			})
		}
		for _, id := range v.members {
			if !shown[id] {
				action(c.Key(id), i18n.T("contact_remove_unavailable_member"), t.Danger, func() { v.toggle(id) })
			}
		}
		if len(shown) == 0 {
			ui.Text(c, i18n.T("contact_create_an_assistant_first")).FontSize(15).TextColor(t.TextMuted).PaddingY(18)
		}
	})
}

func (v *View) leadAction(c *ui.Context, id string) {
	t := c.Theme()
	if v.lead == id {
		ui.Text(c, i18n.T("contact_coordinator")).FontSize(14).Padding(5, 8).Radius(10).Background(t.Accent.Alpha(.10)).TextColor(t.Accent)
		return
	}
	action(c.Key("lead"), i18n.T("contact_set_lead"), t.Accent, func() { v.lead = id; v.notice = "" })
}
