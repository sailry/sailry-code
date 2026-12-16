package attention

import (
	"cmp"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"

	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (r request) toolName() string {
	return cmp.Or(i18n.Label(r.toolLabel), r.tool, r.title())
}

func (r request) title() string {
	if r.approval {
		return i18n.T("request_permission_requested")
	}
	if at(r.spec, "input")["kind"] == "plan" {
		return i18n.T("request_confirm_plan")
	}
	return i18n.T("request_reply_title")
}

func (r request) countdown(c *ui.Context, fallback string) string {
	left := r.autoAtMs - c.Now().UnixMilli()
	if r.autoAtMs <= 0 || left <= 0 {
		return fallback
	}
	c.After(time.Duration((left-1)%1000+1) * time.Millisecond)
	seconds := min(120, (left+999)/1000)
	if r.approval {
		return i18n.With("request_auto_once", "seconds", seconds)
	}
	return i18n.With("request_auto_choice", "seconds", seconds)
}

func (v *View) requestRow(c *ui.Context, r request) {
	t := c.Theme()
	name, act, glyph := str(r.spec, "prompt"), i18n.T("request_reply"), chatIcon
	if r.approval {
		name, act, glyph = r.toolName(), i18n.T("request_review"), alertIcon
	}
	if name == "" {
		name = r.title()
	}
	sub := v.subject(nil)
	ui.Row(c).FillWidth().MinHeight(64).AlignItems(ui.Center).PaddingY(8).Gap(10).Role(ui.RoleButton).Label(name).OnClick(func() {
		if !v.blocked() {
			v.focus = r.id
			v.notice = ""
		}
	}).Children(func() {
		v.avatar(c, sub, glyph, 38)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, name).MaxLines(2).Ellipsis("…").FontSize(16).TextColor(t.Text)
			if sub.name != "" {
				ui.Text(c, sub.name).SingleLine().Ellipsis("…").FontSize(14).TextColor(t.TextMuted)
			}
		})
		ui.Text(c, r.countdown(c, act)).SingleLine().FontSize(14).TextColor(t.TextMuted)
		arrow(c)
	})
}

func (v *View) requestPage(c *ui.Context) {
	if !v.live.live {
		if v.watchFailed {
			empty(c, alertIcon, i18n.T("task_waiting_reconnect"), i18n.T("common_retry"), v.refresh)
		} else {
			empty(c, alertIcon, i18n.T("common_connecting"), "", nil)
		}
		return
	}
	r := v.selected()
	if r == nil {
		empty(c, checkIcon, i18n.T("request_already_handled"), i18n.T("task_return_to_chat"), v.exit)
		return
	}
	if r.approval {
		v.approval(c, *r)
		return
	}
	if v.drafts[r.id] == nil {
		v.drafts[r.id] = &draft{}
	}
	v.question(c, *r, v.drafts[r.id])
}

func (v *View) approval(c *ui.Context, r request) {
	t := c.Theme()
	name := r.toolName()
	v.formPage(c, func() {
		v.owner(c, nil, r.countdown(c, i18n.T("request_pending_approval")))
		panel(c, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				tile(c, alertIcon, 36, t.Warning)
				ui.Text(c, name).Grow(1).MinWidth(0).Basis(0).FontSize(16).TextColor(t.Text)
			})
			if r.unrestricted {
				label(c, i18n.T("request_full_access_warning"), t.Danger)
			}
			label(c, str(r.spec, "context"), t.TextMuted)
			files := wire.Objects(at(r.spec, "changes"), "files")
			if len(files) > 0 {
				for _, file := range files {
					path := str(file, "path")
					if target := str(file, "destination"); target != "" {
						path += " → " + target
					}
					label(c, path, t.Text)
					label(c, str(file, "diff"), t.TextMuted)
				}
			} else {
				description := i18n.Label(at(r.spec, "description"))
				if description == "" {
					description = i18n.Label(at(r.spec, "prompt"))
				}
				if description != "" && description != name {
					ui.Column(c).FillWidth().Padding(12).Radius(12).Background(t.SurfaceHover).Children(func() { label(c, description, t.Text) })
				}
			}
			for _, note := range wire.Objects(r.spec, "notices") {
				label(c, i18n.Label(note), t.Warning)
			}
			if !r.ready {
				label(c, i18n.T("request_waiting_for_details"), t.TextMuted)
			}
		})
	}, func() {
		secondary(c, i18n.T("request_deny"), func() { v.respond(r, "deny", nil) })
		if r.ready {
			primary(c, i18n.T("request_allow_once"), func() { v.respond(r, "approve", nil) })
		}
	})
}

func choice(c *ui.Context, title string, on bool, run func()) {
	t := c.Theme()
	ui.Row(c).FillWidth().Gap(10).MinHeight(46).PaddingY(4).AlignItems(ui.Center).Role(ui.RoleButton).Label(title).AccessSelected(on).OnClick(run).Children(func() {
		if on {
			icon(c, checkIcon, 20, t.Accent)
		} else {
			icon(c, offIcon, 20, t.TextMuted)
		}
		ui.Text(c, title).FontSize(16).TextColor(t.Text).Grow(1).MinWidth(0).Basis(0)
	})
}

func option(c *ui.Context, f *field, title string, i int, multiple bool) {
	choice(c.Key(i), title, slices.Contains(f.selected, i), func() { f.toggle(i, multiple) })
}

func (v *View) question(c *ui.Context, r request, d *draft) {
	t := c.Theme()
	input := at(r.spec, "input")
	kind := str(input, "kind")
	if link := v.link; link != nil {
		v.link = nil
		raw := str(at(link.spec, "input"), "url")
		if link.id == r.id && kind == "url" && raw == str(input, "url") && safeLink(raw) && !v.blocked() && v.client != nil {
			v.sending = true
			c.OpenURLThen(raw, func(err error) {
				if v.ctx.Err() != nil {
					return
				}
				v.sending = false
				if err != nil {
					v.notice = i18n.T("common_link_failed")
					return
				}
				v.respond(*link, "opened", nil)
			})
		}
	}
	var inputs form.Fields
	submit := i18n.T("request_send_answer")
	v.formPage(c, func() {
		prompt := str(r.spec, "prompt")
		if kind == "plan" {
			v.owner(c, nil, "")
			if prompt == "" {
				prompt = r.plan
			}
			if prompt != "" {
				panel(c, func() {
					box := ui.Column(c).FillWidth()
					box.Children(func() { markdown.View(c, prompt, v.documentLinks().Markdown(c, box)).Selectable() })
				})
			} else {
				button(c, i18n.T("task_return_to_chat"), t.Accent, v.exit)
			}
		} else {
			v.owner(c, nil, r.countdown(c, i18n.T("request_reply_badge")))
		}
		panel(c, func() {
			if prompt != "" && kind != "plan" {
				ui.Text(c, prompt).Selectable().FontSize(17).TextColor(t.Text).LineHeight(1.5)
			}
			switch kind {
			case "text", "plan":
				placeholder := i18n.T("request_your_answer")
				if kind == "plan" {
					ui.Text(c, i18n.T("request_feedback")).FontSize(14).TextColor(t.TextMuted)
					placeholder = i18n.T("request_plan_feedback")
					submit = i18n.T("request_send_feedback")
				}
				fieldInput(c, &inputs, placeholder, &d.text, kind == "plan" || input["multiline"] == true)

			case "choice":
				multi := input["multiple"] == true
				for i, title := range stringsOf(input, "options") {
					divider(c, 0)
					choice(c.Key(i), title, slices.Contains(d.selected, i), func() {
						if !multi {
							d.other = false
						}
						d.toggle(i, multi)
					})
				}
				if input["allow_other"] == true {
					divider(c, 0)
					choice(c.Key("other"), i18n.T("request_other"), d.other, func() {
						d.other = !d.other
						if !d.other {
							d.text = ""
						}
						if !multi {
							d.selected = nil
						}
					})
					if d.other {
						fieldInput(c, &inputs, i18n.T("request_your_answer"), &d.text, true)
					}
				}
			case "form":
				for _, item := range wire.Objects(input, "fields") {
					name := str(item, "name")
					x := c.Key(name)
					ui.Column(c.Key(name)).FillWidth().Gap(8).Children(func() {
						title := str(item, "title")
						if title == "" {
							title = name
						}
						if item["required"] == true {
							title += " *"
						}
						field := d.get(name)
						sub := at(item, "input")
						label(c, title, t.Text)
						label(c, str(item, "description"), t.TextMuted)
						switch sub["kind"] {
						case "boolean":
							option(x, field, i18n.T("common_yes"), 0, false)
						case "choice":
							for i, opt := range wire.Objects(sub, "options") {
								option(x, field, str(opt, "title"), i, sub["multiple"] == true)
							}
						case "number", "text":
							fieldInput(x, &inputs, title, &field.text, sub["multiline"] == true)
						default:
							submit = ""
						}
					})
				}
			case "url":
				submit = ""
				raw := str(input, "url")
				label(c, raw, t.Text)
			default:
				submit = ""
				label(c, i18n.T("request_answer_on_computer"), t.TextMuted)
			}
		})
	}, func() {
		secondary(c, i18n.T("request_cancel"), func() { v.respond(r, "cancel", d) })
		if kind == "url" || kind == "form" {
			actionButton(c, i18n.T("request_decline"), t.Danger, t.Surface, func() { v.respond(r, "decline", d) })
		}
		if kind == "url" && safeLink(str(input, "url")) {
			primary(c, i18n.T("request_open_link"), func() {
				if v.client == nil {
					v.respond(r, "opened", d)
					return
				}
				v.link = &r
			})
		}
		if submit == "" {
			return
		}
		answer := inputs.Guard(c, func() { v.respond(r, "answer", d) })
		if kind == "plan" && num(v.scope, "revision") > 0 {
			secondary(c, submit, answer)
			primary(c, i18n.T("request_start_coding"), inputs.Guard(c, func() { v.respond(r, "start_coding", d) }))
		} else {
			primary(c, submit, answer)
		}
	})
}
