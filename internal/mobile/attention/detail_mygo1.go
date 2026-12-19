//go:build mygo1

package attention

import (
	"cmp"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (v *View) actionRow(glyph *ui.SVG, title string, run func()) {
	t := &s.Palette
	ui.Row().Key(title).Style(s.Width(s.Fill), s.MinHeight(54), s.Align(s.Center), s.Gap(12)).Role(ui.RoleButton).Label(title).OnClick(run).Children(func() {
		icon(glyph, 20, t.Text)
		ui.Text(title).Style(s.FontSize(16), flexWidth, s.TextColor(t.Text))
		arrow()
	})
}

func (v *View) detail(c *ui.Context) {
	r, t := v.report, &s.Palette
	if allowed(v.item, r, "card_answer") {
		v.ask(c)
		return
	}
	can := func(action string) bool { return allowed(v.item, r, action) }
	progress := ui.NewMemo(func() string {
		p := v.signals.state.Get()
		if p.live {
			return p.turn
		}
		return ""
	})
	guide := str(r, "session") == str(v.scope, "session") && r["status"] == "in_progress" && str(r, "session") != ""
	var footer func()
	if guide || can("card_cancel") || can("card_recheck") || can("card_accept") || can("task_merge_worktree") {
		footer = func() {
			for _, action := range []string{"card_dismiss_late_delivery", "card_cancel"} {
				if can(action) {
					actionButton(actionName(action), t.Danger, t.Surface, func() { v.act(action) })
				}
			}
			if can("card_return") {
				secondary(actionName("card_return"), func() { v.composing = "card_return"; v.notice = ""; v.publish() })
			}
			if guide {
				ui.Show(func() bool { return v.signals.state.Get().canGuide }, func() { primary(c, i18n.T("task_guide_running"), v.beginGuide) })
			}
			for _, action := range []string{"card_recheck", "card_accept", "task_merge_worktree"} {
				if can(action) {
					primary(c, actionName(action), func() { v.act(action) })
				}
			}
		}
	}
	v.formPage(c, func() {
		panel(c, func() {
			name, ink := taskState(t, r)
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				badge(name, ink)
				ui.Box().Style(s.Grow(1))
				ui.Text(itemLabel(r)).Style(s.FontSize(14), s.TextColor(t.TextMuted))
			})
			ui.Text(str(r, "title")).Style(s.FontSize(19), s.TextColor(t.Text))
			if body := str(r, "description"); body != "" {
				v.sectionRow(taskSection{title: i18n.T("common_description"), description: body}, nil)
			}
			if v.subject(r).name != "" {
				divider(0)
				v.owner(c, r, "")
			}
		})
		ui.Dynamic(func() { progress.Get(); v.signals.steps.Get(); v.progress(c) })
		v.reportSection(i18n.T("task_progress"), str(r, "progress"), nil)
		v.reportSection(i18n.T("task_delivery"), str(r, "delivery"), nil)
		v.reportSection(i18n.T("task_new_delivery"), str(r, "pending_delivery"), nil)
		v.reportSection(i18n.T("task_owner_request"), str(r, "owner_ask"), nil)
		v.reportSection(i18n.T("task_failed"), cmp.Or(str(r, "failure"), str(r, "failure_reason")), errorIcon)
		if criteria := stringsOf(r, "acceptance_criteria"); len(criteria) > 0 {
			v.reportSection(i18n.T("task_acceptance_criteria"), "- "+strings.Join(criteria, "\n- "), nil)
		}
		for _, section := range wire.Objects(r, "sections") {
			part := taskSection{
				title:       cmp.Or(str(section, "title"), i18n.T("task_details")),
				description: str(section, "desc"), body: str(section, "content"),
			}
			if part.body != "" || part.description != "" {
				panel(c, func() { v.sectionRow(part, nil) })
			}
		}
		check := at(r, "acceptance")
		if check["state"] == "passed" {
			if detail := str(check, "detail"); detail != "" {
				v.reportSection(i18n.T("task_checks_passed"), detail, checkIcon)
			} else {
				panel(c, func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
						icon(checkIcon, 20, t.Success)
						label(i18n.T("task_checks_passed"), t.Text)
					})
				})
			}
		} else if detail := str(check, "detail"); detail != "" {
			title := i18n.T("task_checks_pending")
			var mark *ui.SVG
			if check["state"] == "failed" {
				title, mark = i18n.T("task_checks_failed"), errorIcon
			}
			v.reportSection(title, detail, mark)
		}
		if str(v.item, "needs_input") != "" && num(v.item, "revision") == num(r, "revision") {
			label(i18n.T("task_check_on_computer"), t.TextMuted)
		}
		v.conversation(c)
		if open, ok := v.scope["openBot"].(func(string)); ok && r["owner_action"] == "reply" && str(r, "owner") != "" {
			button(i18n.T("task_reply_to_assistant"), t.Accent, func() { open(str(r, "owner")) })
		}
	}, footer)
}

func (v *View) conversation(c *ui.Context) {
	r, t := v.report, &s.Palette
	if open, ok := v.scope["open"].(func(string)); ok && str(r, "session") != "" {
		ui.Column().Style(s.Width(s.Fill), s.PaddingX(16), s.Radius(22), s.Background(t.Surface)).Children(func() {
			v.actionRow(chatIcon, i18n.T("task_open_conversation"), func() { open(str(r, "session")) })
		})
	}
}

func (v *View) ask(c *ui.Context) {
	r := taskQuestion(v.item, v.report)
	t := &s.Palette
	var inputs form.Fields
	v.formPage(c, func() {
		v.owner(c, v.report, i18n.T("task_reply_status"))
		panel(c, func() {
			ui.Text(str(r, "needs_input")).Selectable().Style(s.FontSize(17), s.TextColor(t.Text), s.LineHeight(1.5))
			options := stringsOf(r, "needs_input_options")
			selected := ui.NewSignal(v.option)
			for i, title := range options {
				divider(0)
				choice(i, title, func() bool { return selected.Get() == title }, func() {
					if v.option == title {
						v.option = ""
					} else {
						v.option = title
					}
					selected.Set(v.option)
				})
			}
			hint := func() string {
				if len(options) > 0 && selected.Get() != "" {
					return i18n.T("common_optional")
				}
				return i18n.T("request_your_answer")
			}
			if len(options) > 0 {
				ui.Text(i18n.T("task_additional_notes")).Style(s.FontSize(14), s.TextColor(t.TextMuted))
			}
			fieldInput(&inputs, hint, &v.note, true)
		})
		v.conversation(c)
	}, func() {
		if allowed(v.item, v.report, "card_cancel") {
			actionButton(actionName("card_cancel"), t.Danger, t.Surface, func() { v.act("card_cancel") })
		}
		primary(c, actionName("card_answer"), inputs.Guard(c, func() { v.act("card_answer") }))
	})
}

func (v *View) composePage(c *ui.Context) {
	action := v.composing
	t := &s.Palette
	text, title, hint, submit, send := &v.note, i18n.T("task_revision_notes"), i18n.T("task_revision_prompt"), i18n.T("task_send_feedback"), func() { v.act(action) }
	if action == "guide" {
		if !v.canGuide() || v.guideFor != v.live.turn {
			empty(waitIcon, i18n.T("task_guidance_unavailable"), i18n.T("common_back"), func() { v.Back() })
			return
		}
		text, title, hint, submit, send = &v.guide, i18n.T("task_more_instructions"), i18n.T("task_add_instructions"), i18n.T("task_send_guidance"), v.guideTurn
	}
	var inputs form.Fields
	var value *ui.Signal[string]
	v.formPage(c, func() {
		status := ""
		if action == "guide" {
			status = i18n.T("task_running")
		}
		v.owner(c, v.report, status)
		panel(c, func() {
			ui.Text(title).Style(s.FontSize(14), s.TextColor(t.TextMuted))
			value = fieldInput(&inputs, hint, text, true)
		})
	}, func() {
		primary(c, submit, inputs.Guard(c, send)).Disabled(func() bool { return strings.TrimSpace(value.Get()) == "" })
	})
}

func (v *View) confirmAction(c *ui.Context) {
	t := &s.Palette
	action := v.confirm
	title := actionName(action)
	text := ""
	danger := false
	switch action {
	case "card_cancel":
		text = i18n.T("task_keep_progress")
		danger = true
	case "card_return":
		text = v.note
	case "task_merge_worktree":
		text = i18n.T("task_merge_prompt")
	case "card_recheck":
		text = i18n.T("task_keep_results")
	case "card_dismiss_late_delivery":
		text = i18n.T("task_dismiss_prompt")
		danger = true
	}
	dismiss := func() { v.Back() }
	h := c.Size().Peek().Height
	bottom := c.SafeArea().Peek().Bottom
	height := float32(152)
	if text != "" {
		height = 222
	}
	if action == "card_return" {
		height = 288
	}
	fraction := (height + min(bottom, 64)) / max(1, h)
	viewport.Drawer(c, title, fraction, dismiss, func() {
		viewport.DrawerHeader(c, title, "", dismiss)
		if text != "" {
			viewport.Scroll(c).Style(fillBody).Children(func() {
				panel(c, func() { label(text, t.TextMuted) })
			})
		}
		ui.Row().Style(s.Width(s.Fill), s.Shrink(0), s.Gap(10)).Children(func() {
			secondary(i18n.T("common_cancel"), dismiss)
			var confirm ui.Element
			run := func() { v.act(action) }
			if danger {
				confirm = actionButton(title, t.Danger, t.Danger.Alpha(.10), run)
			} else {
				confirm = primary(c, title, run)
			}
			confirm.Label(i18n.With("common_confirm_action", "action", title))
		})
	})
}
