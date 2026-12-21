package attention

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// Keep the timer with the label, not the page or the current frame.
func (r request) countdown(c *ui.Context, fallback string) func() string {
	left := func() int64 { return r.autoAtMs - c.Now().UnixMilli() }
	millis := ui.NewSignal(left())
	if r.autoAtMs > 0 && millis.Peek() > 0 {
		ui.Watch(millis.Get, func(n, _ int64) {
			if n > 0 {
				delay := time.Duration((n-1)%1000+1) * time.Millisecond
				ui.OnCleanup(c.After(delay, func() { millis.Set(left()) }))
			}
		})
	}
	return func() string {
		n := millis.Get()
		if r.autoAtMs <= 0 || n <= 0 {
			return fallback
		}
		seconds := min(120, (n+999)/1000)
		if r.approval {
			return i18n.With("request_auto_once", "seconds", seconds)
		}
		return i18n.With("request_auto_choice", "seconds", seconds)
	}
}

func (v *View) requestRow(c *ui.Context, r request) {
	t := &s.Palette
	name, act, glyph := str(r.spec, "prompt"), i18n.T("request_reply"), chatIcon
	if r.approval {
		name, act, glyph = r.toolName(), i18n.T("request_review"), alertIcon
	}
	if name == "" {
		name = r.title()
	}
	sub := v.subject(nil)
	ui.Row().Key(r.id).Style(s.Width(s.Fill), s.MinHeight(64), s.Align(s.Center), s.PaddingY(8), s.Gap(10)).Role(ui.RoleButton).Label(name).OnClick(func() {
		if !v.blocked() {
			v.focus = r.id
			v.notice = ""
			v.publish()
		}
	}).Children(func() {
		v.avatar(c, sub, glyph, 38)
		ui.Column().Style(flexWidth, s.Gap(4)).Children(func() {
			ui.Text(name).Style(s.MaxLines(2), s.Ellipsis("…"), s.FontSize(16), s.TextColor(t.Text))
			if sub.name != "" {
				ui.Text(sub.name).Style(singleLine, s.FontSize(14), s.TextColor(t.TextMuted))
			}
		})
		ui.Text(r.countdown(c, act)).Style(s.SingleLine(true), s.FontSize(14), s.TextColor(t.TextMuted))
		arrow()
	})
}

func (v *View) requestPage(c *ui.Context) {
	if v.ctx.Err() != nil {
		return
	}
	if !v.live.live {
		if v.watchFailed {
			empty(alertIcon, i18n.T("task_waiting_reconnect"), i18n.T("common_retry"), v.refresh)
		} else {
			empty(alertIcon, i18n.T("common_connecting"), "", nil)
		}
		return
	}
	r := v.selected()
	if r == nil {
		empty(checkIcon, i18n.T("request_already_handled"), i18n.T("task_return_to_chat"), v.exit)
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
	t := &s.Palette
	name := r.toolName()
	v.formPage(c, func() {
		v.owner(c, nil, i18n.T("request_pending_approval"), r)
		panel(c, func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
				tile(alertIcon, 36, t.Warning)
				ui.Text(name).Style(flexWidth, s.FontSize(16), s.TextColor(t.Text))
			})
			if r.unrestricted {
				label(i18n.T("request_full_access_warning"), t.Danger)
			}
			label(str(r.spec, "context"), t.TextMuted)
			files := wire.Objects(at(r.spec, "changes"), "files")
			if len(files) > 0 {
				for _, file := range files {
					path := str(file, "path")
					if target := str(file, "destination"); target != "" {
						path += " → " + target
					}
					label(path, t.Text)
					label(str(file, "diff"), t.TextMuted)
				}
			} else {
				description := i18n.Label(at(r.spec, "description"))
				if description == "" {
					description = i18n.Label(at(r.spec, "prompt"))
				}
				if description != "" && description != name {
					ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Radius(12), s.Background(t.SurfaceHover)).Children(func() { label(description, t.Text) })
				}
			}
			for _, note := range wire.Objects(r.spec, "notices") {
				label(i18n.Label(note), t.Warning)
			}
			if !r.ready {
				label(i18n.T("request_waiting_for_details"), t.TextMuted)
			}
		})
	}, func() {
		secondary(i18n.T("request_deny"), func() { v.respond(r, "deny", nil) })
		if r.ready {
			primary(c, i18n.T("request_allow_once"), func() { v.respond(r, "approve", nil) })
		}
	})
}

func choice(key any, title string, on func() bool, run func()) {
	t := &s.Palette
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Gap(10), s.MinHeight(46), s.PaddingY(4), s.Align(s.Center)).Role(ui.RoleButton).Label(title).AccessSelected(on).OnClick(run).Children(func() {
		ui.Show(on, func() {
			icon(checkIcon, 20, t.Accent)
		}, func() {
			icon(offIcon, 20, t.TextMuted)
		})
		ui.Text(title).Style(s.FontSize(16), s.TextColor(t.Text), flexWidth)
	})
}

func option(f *field, selection *ui.Signal[[]int], title string, i int, multiple bool) {
	choice(i, title, func() bool { return slices.Contains(selection.Get(), i) }, func() { f.toggle(i, multiple); selection.Set(slices.Clone(f.selected)) })
}

func (v *View) openLink(c *ui.Context, r request) {
	raw := str(at(r.spec, "input"), "url")
	if v.blocked() || !safeLink(raw) || !equal(v.selected(), &r) || !v.live.live {
		return
	}
	if v.client == nil {
		v.respond(r, "opened", nil)
		return
	}
	v.sending = true
	v.publish()
	c.OpenURLThen(raw, func(err error) {
		if v.ctx.Err() != nil {
			return
		}
		v.sending = false
		if err != nil {
			v.notice = i18n.T("common_link_failed")
			v.publish()
			return
		}
		v.respond(r, "opened", nil)
	})
}

func (v *View) question(c *ui.Context, r request, d *draft) {
	t := &s.Palette
	input := at(r.spec, "input")
	kind := str(input, "kind")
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
					box := ui.Column().Style(s.Width(s.Fill))
					box.Children(func() { markdown.View(prompt, v.documentLinks().Markdown(c, box)) })
				})
			} else {
				button(i18n.T("task_return_to_chat"), t.Accent, v.exit)
			}
		} else {
			v.owner(c, nil, i18n.T("request_reply_badge"), r)
		}
		panel(c, func() {
			if prompt != "" && kind != "plan" {
				ui.Text(prompt).Selectable().Style(s.FontSize(17), s.TextColor(t.Text), s.LineHeight(1.5))
			}
			switch kind {
			case "text", "plan":
				placeholder := i18n.T("request_your_answer")
				if kind == "plan" {
					ui.Text(i18n.T("request_feedback")).Style(s.FontSize(14), s.TextColor(t.TextMuted))
					placeholder = i18n.T("request_plan_feedback")
					submit = i18n.T("request_send_feedback")
				}
				fieldInput(&inputs, placeholder, &d.text, kind == "plan" || input["multiline"] == true)

			case "choice":
				multi := input["multiple"] == true
				selection := ui.NewSignalFunc(slices.Clone(d.selected), slices.Equal[[]int])
				other := ui.NewSignal(d.other)
				for i, title := range stringsOf(input, "options") {
					divider(0)
					choice(i, title, func() bool { return slices.Contains(selection.Get(), i) }, func() {
						if !multi {
							d.other = false
						}
						d.toggle(i, multi)
						selection.Set(slices.Clone(d.selected))
						other.Set(d.other)
					})
				}
				if input["allow_other"] == true {
					divider(0)
					choice("other", i18n.T("request_other"), other.Get, func() {
						d.other = !d.other
						other.Set(d.other)
						if !d.other {
							d.text = ""
						}
						if !multi {
							d.selected = nil
							selection.Set(nil)
						}
					})
					ui.Show(other, func() {
						fieldInput(&inputs, i18n.T("request_your_answer"), &d.text, true)
					})
				}
			case "form":
				for _, item := range wire.Objects(input, "fields") {
					name := str(item, "name")

					ui.Column().Key(name).Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
						title := str(item, "title")
						if title == "" {
							title = name
						}
						if item["required"] == true {
							title += " *"
						}
						field := d.get(name)
						selection := ui.NewSignalFunc(slices.Clone(field.selected), slices.Equal[[]int])
						sub := at(item, "input")
						label(title, t.Text)
						label(str(item, "description"), t.TextMuted)
						switch sub["kind"] {
						case "boolean":
							option(field, selection, i18n.T("common_yes"), 0, false)
						case "choice":
							for i, opt := range wire.Objects(sub, "options") {
								option(field, selection, str(opt, "title"), i, sub["multiple"] == true)
							}
						case "number", "text":
							fieldInput(&inputs, title, &field.text, sub["multiline"] == true)
						default:
							submit = ""
						}
					})
				}
			case "url":
				submit = ""
				raw := str(input, "url")
				label(raw, t.Text)
			default:
				submit = ""
				label(i18n.T("request_answer_on_computer"), t.TextMuted)
			}
		})
	}, func() {
		secondary(i18n.T("request_cancel"), func() { v.respond(r, "cancel", d) })
		if kind == "url" || kind == "form" {
			actionButton(i18n.T("request_decline"), t.Danger, t.Surface, func() { v.respond(r, "decline", d) })
		}
		if kind == "url" && safeLink(str(input, "url")) {
			primary(c, i18n.T("request_open_link"), func() { v.openLink(c, r) })
		}
		if submit == "" {
			return
		}
		answer := inputs.Guard(c, func() { v.respond(r, "answer", d) })
		if kind == "plan" {
			ui.Show(func() bool { return v.signals.state.Get().hasRevision }, func() {
				secondary(submit, answer)
				primary(c, i18n.T("request_start_coding"), inputs.Guard(c, func() { v.respond(r, "start_coding", d) }))
			}, func() { primary(c, submit, answer) })
			return
		}
		primary(c, submit, answer)
	})
}
