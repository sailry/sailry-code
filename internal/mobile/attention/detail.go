package attention

import (
	"cmp"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (v *View) actionRow(c *ui.Context, glyph *ui.SVG, title string, run func()) {
	t := c.Theme()
	ui.Row(c.Key(title)).FillWidth().MinHeight(54).AlignItems(ui.Center).Gap(12).Role(ui.RoleButton).Label(title).OnClick(run).Children(func() {
		icon(c, glyph, 20, t.Text)
		ui.Text(c, title).FontSize(16).Grow(1).Basis(0).MinWidth(0).TextColor(t.Text)
		arrow(c)
	})
}

func (v *View) detail(c *ui.Context) {
	r, t := v.report, c.Theme()
	if allowed(v.item, r, "card_answer") {
		v.ask(c)
		return
	}
	can := func(action string) bool { return allowed(v.item, r, action) }
	guide := v.canGuide() && str(r, "session") == str(v.scope, "session") && r["status"] == "in_progress"
	var footer func()
	if guide || can("card_cancel") || can("card_recheck") || can("card_accept") || can("task_merge_worktree") {
		footer = func() {
			for _, action := range []string{"card_dismiss_late_delivery", "card_cancel"} {
				if can(action) {
					actionButton(c, actionName(action), t.Danger, t.Surface, func() { v.act(action) })
				}
			}
			if can("card_return") {
				secondary(c, actionName("card_return"), func() { v.composing = "card_return"; v.notice = "" })
			}
			if guide {
				primary(c, i18n.T("task_guide_running"), v.beginGuide)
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
			name, ink := taskState(c, r)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				badge(c, name, ink)
				ui.Box(c).Grow(1)
				ui.Text(c, itemLabel(r)).FontSize(14).TextColor(t.TextMuted)
			})
			ui.Text(c, str(r, "title")).FontSize(19).TextColor(t.Text)
			if body := str(r, "description"); body != "" {
				v.sectionRow(c, taskSection{title: i18n.T("common_description"), description: body}, nil)
			}
			if v.subject(r).name != "" {
				divider(c, 0)
				v.owner(c, r, "")
			}
		})
		v.progress(c)
		v.reportSection(c, i18n.T("task_progress"), str(r, "progress"), nil)
		v.reportSection(c, i18n.T("task_delivery"), str(r, "delivery"), nil)
		v.reportSection(c, i18n.T("task_new_delivery"), str(r, "pending_delivery"), nil)
		v.reportSection(c, i18n.T("task_owner_request"), str(r, "owner_ask"), nil)
		v.reportSection(c, i18n.T("task_failed"), cmp.Or(str(r, "failure"), str(r, "failure_reason")), errorIcon)
		if criteria := stringsOf(r, "acceptance_criteria"); len(criteria) > 0 {
			v.reportSection(c, i18n.T("task_acceptance_criteria"), "- "+strings.Join(criteria, "\n- "), nil)
		}
		for i, section := range wire.Objects(r, "sections") {
			part := taskSection{
				title:       cmp.Or(str(section, "title"), i18n.T("task_details")),
				description: str(section, "desc"), body: str(section, "content"),
			}
			if part.body != "" || part.description != "" {
				panel(c.Key(i), func() { v.sectionRow(c, part, nil) })
			}
		}
		check := at(r, "acceptance")
		if check["state"] == "passed" {
			if detail := str(check, "detail"); detail != "" {
				v.reportSection(c, i18n.T("task_checks_passed"), detail, checkIcon)
			} else {
				panel(c, func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						icon(c, checkIcon, 20, t.Success)
						label(c, i18n.T("task_checks_passed"), t.Text)
					})
				})
			}
		} else if detail := str(check, "detail"); detail != "" {
			title := i18n.T("task_checks_pending")
			var mark *ui.SVG
			if check["state"] == "failed" {
				title, mark = i18n.T("task_checks_failed"), errorIcon
			}
			v.reportSection(c, title, detail, mark)
		}
		if str(v.item, "needs_input") != "" && num(v.item, "revision") == num(r, "revision") {
			label(c, i18n.T("task_check_on_computer"), t.TextMuted)
		}
		v.conversation(c)
		if open, ok := v.scope["openBot"].(func(string)); ok && r["owner_action"] == "reply" && str(r, "owner") != "" {
			button(c, i18n.T("task_reply_to_assistant"), t.Accent, func() { open(str(r, "owner")) })
		}
	}, footer)
}

func (v *View) progress(c *ui.Context) {
	render, ok := v.scope["checklist"].(func(*ui.Context, inbox.Message) bool)
	session := str(v.report, "session")
	if !ok || v.report["status"] != "in_progress" || session == "" {
		return
	}
	var steps []inbox.Step
	if v.client == nil && v.scope["stepsSession"] == session {
		steps, _ = v.scope["steps"].([]inbox.Step)
	} else if v.live.live && v.live.turn != "" && v.scope["session"] == session {
		steps = v.live.steps
	}
	if len(steps) == 0 {
		return
	}
	message := inbox.Message{ID: itemLabel(v.report) + "/" + v.live.turn, Turn: v.live.turn, Running: true, Steps: steps}
	for _, step := range steps {
		if step.State == "completed" || step.State == "skipped" {
			message.Completed++
		}
	}
	render(c, message)
}

func (v *View) conversation(c *ui.Context) {
	r, t := v.report, c.Theme()
	if open, ok := v.scope["open"].(func(string)); ok && str(r, "session") != "" {
		ui.Column(c).FillWidth().PaddingX(16).Radius(22).Background(t.Surface).Children(func() {
			v.actionRow(c, chatIcon, i18n.T("task_open_conversation"), func() { open(str(r, "session")) })
		})
	}
}

func (v *View) ask(c *ui.Context) {
	r := taskQuestion(v.item, v.report)
	t := c.Theme()
	var inputs form.Fields
	v.formPage(c, func() {
		v.owner(c, v.report, i18n.T("task_reply_status"))
		panel(c, func() {
			ui.Text(c, str(r, "needs_input")).Selectable().FontSize(17).TextColor(t.Text).LineHeight(1.5)
			options := stringsOf(r, "needs_input_options")
			for i, title := range options {
				divider(c, 0)
				choice(c.Key(i), title, v.option == title, func() {
					if v.option == title {
						v.option = ""
					} else {
						v.option = title
					}
				})
			}
			hint := i18n.T("request_your_answer")
			if len(options) > 0 {
				ui.Text(c, i18n.T("task_additional_notes")).FontSize(14).TextColor(t.TextMuted)
				if v.option != "" {
					hint = i18n.T("common_optional")
				}
			}
			fieldInput(c, &inputs, hint, &v.note, true)
		})
		v.conversation(c)
	}, func() {
		if allowed(v.item, v.report, "card_cancel") {
			actionButton(c, actionName("card_cancel"), t.Danger, t.Surface, func() { v.act("card_cancel") })
		}
		primary(c, actionName("card_answer"), inputs.Guard(c, func() { v.act("card_answer") }))
	})
}

func (v *View) composePage(c *ui.Context) {
	action := v.composing
	t := c.Theme()
	text, title, hint, submit, send := &v.note, i18n.T("task_revision_notes"), i18n.T("task_revision_prompt"), i18n.T("task_send_feedback"), func() { v.act(action) }
	if action == "guide" {
		if !v.canGuide() || v.guideFor != v.live.turn {
			empty(c, waitIcon, i18n.T("task_guidance_unavailable"), i18n.T("common_back"), func() { v.Back() })
			return
		}
		text, title, hint, submit, send = &v.guide, i18n.T("task_more_instructions"), i18n.T("task_add_instructions"), i18n.T("task_send_guidance"), v.guideTurn
	}
	var inputs form.Fields
	v.formPage(c, func() {
		status := ""
		if action == "guide" {
			status = i18n.T("task_running")
		}
		v.owner(c, v.report, status)
		panel(c, func() {
			ui.Text(c, title).FontSize(14).TextColor(t.TextMuted)
			fieldInput(c, &inputs, hint, text, true)
		})
	}, func() {
		fill, ink := viewport.Primary(t)
		actionButton(c, submit, ink, fill, inputs.Guard(c, send)).Disabled(strings.TrimSpace(*text) == "")
	})
}

func (v *View) confirmAction(c *ui.Context) {
	t := c.Theme()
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
	dismiss := func() { v.confirm = "" }
	_, h := c.Size()
	_, _, bottom, _ := c.SafeArea()
	height := float32(152)
	if text != "" {
		height = 222
	}
	if action == "card_return" {
		height = 288
	}
	fraction := (height + min(bottom, 64)) / max(1, h)
	viewport.Drawer(c.Key("confirm"), title, fraction, dismiss, func() {
		viewport.DrawerHeader(c, title, "", dismiss)
		if text != "" {
			viewport.Scroll(c).Fill().Children(func() {
				panel(c, func() { label(c, text, t.TextMuted) })
			})
		}
		ui.Row(c).FillWidth().Shrink(0).Gap(10).Children(func() {
			secondary(c, i18n.T("common_cancel"), dismiss)
			bg, fg := viewport.Primary(t)
			if danger {
				fg, bg = t.Danger, t.Danger.Alpha(.10)
			}
			actionButton(c, title, fg, bg, func() { v.act(action) }).Label(i18n.With("common_confirm_action", "action", title))
		})
	})
}
