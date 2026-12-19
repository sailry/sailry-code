//go:build !mygo1

package desktop

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	plansTab      = "tasks_report_plans"
	deliveriesTab = "tasks_report_deliveries"
)

type reportView struct {
	data            service.ProjectReports
	plans, history  []intakeRow
	updated         time.Time
	loading, busy   bool
	generation      uint64
	problem, locale string
	editor          *reportEditor
}

type reportEditor struct {
	draft     service.ReportPlan
	template  string
	frequency int
	interval  string
	deleting  bool
	problem   string
}

func (v *intakeWindow) reporting() bool { return v.tab == plansTab || v.tab == deliveriesTab }

func (v *intakeWindow) currentRows() []intakeRow {
	switch v.tab {
	case plansTab:
		return v.reports.plans
	case deliveriesTab:
		return v.reports.history
	}
	_, rows := v.b.intakeData(v.tab)
	return rows
}

func reportStamp(ms int64, p *service.ReportPlan) string {
	t := time.UnixMilli(ms)
	if p != nil && p.Frequency != "interval" && p.Timezone != "" {
		if loc, err := time.LoadLocation(p.Timezone); err == nil {
			t = t.In(loc)
		}
	}
	return t.Format("01-02 15:04")
}

func reportFrequency(c *ui.Context, p service.ReportPlan) string {
	if p.Frequency == "interval" {
		return i18n.T(c, "tasks_plan_every_hours", "count", p.Hours)
	}
	label := i18n.T(c, "tasks_plan_daily")
	if p.Frequency == "weekly" {
		label = i18n.T(c, "tasks_plan_on_day", "day", weekdayShortLabel(c, p.Weekday))
	}
	return fmt.Sprintf("%s %02d:%02d", label, p.Hour, p.Minute)
}

func (v *intakeWindow) indexReports(c *ui.Context) {
	r := &v.reports
	r.locale = c.Locale()
	r.plans, r.history = nil, nil
	scope := func(id protocol.ProjectID) string {
		if id == (protocol.ProjectID{}) {
			return i18n.T(c, "tasks_plan_all_projects")
		}
		return cmp.Or(v.b.projectName(id), i18n.T(c, "tasks_plan_unavailable"))
	}
	for i := range r.data.Plans {
		p := &r.data.Plans[i]
		status := "tasks_queue_enabled"
		if p.Paused {
			status = "tasks_paused"
		}
		r.plans = append(r.plans, intakeRow{key: p.ID, tab: plansTab, plan: p, title: p.Name, body: reportFrequency(c, *p), owner: p.Bot, source: scope(p.Project), at: p.Next, status: status})
	}
	for i := range r.data.Deliveries {
		d := &r.data.Deliveries[i]
		status := "tasks_delivery_pending"
		switch d.State {
		case "sent":
			status = "tasks_delivery_sent"
		case "failed":
			status = "tasks_delivery_failed"
		}
		r.history = append(r.history, intakeRow{key: d.Event, tab: deliveriesTab, delivery: d, title: d.Name, body: d.Body, owner: d.Bot, source: scope(d.Project), at: d.At, status: status, day: dayKey(d.At)})
	}
}

// Poll only while this pane is mounted. A response started before a save
// cannot replace the result of the save or another window's selection.
func (v *intakeWindow) loadReports(c *ui.Context) {
	r := &v.reports
	if r.locale != c.Locale() {
		v.indexReports(c)
	}
	const expiry = 15 * time.Second
	c.After(expiry)
	if r.loading || r.busy || time.Since(r.updated) < expiry {
		return
	}
	s := v.b.getServices()
	gen := r.generation
	r.loading = true
	apply := func(c *ui.Context, data service.ProjectReports, err error) {
		if gen != r.generation {
			return
		}
		r.loading = false
		r.updated = time.Now()
		r.problem = ""
		if err != nil {
			r.problem = err.Error()
			return
		}
		r.data = data
		v.indexReports(c)
	}
	fetch := func() (service.ProjectReports, error) {
		return callTasksModule[service.ProjectReports](s, context.Background(), "project_reports", protocol.ProjectID{}, nil)
	}
	if s.Async == nil || s.Post == nil {
		data, err := fetch()
		apply(c, data, err)
	} else if !s.Async(func() {
		data, err := fetch()
		s.Post(func(c *ui.Context) { apply(c, data, err); c.Invalidate() })
	}) {
		r.loading = false
		r.updated = time.Now()
		r.problem = i18n.T(c, "tasks_plan_unavailable")
	}
}

func (v *intakeWindow) reportBots() []kit.SelectOption {
	var opts []kit.SelectOption
	for _, role := range v.b.liveCatalog().roles {
		opts = append(opts, kit.SelectOption{Value: "role:" + role.ID.String(), Label: role.Name})
	}
	return opts
}

func (v *intakeWindow) reportFilters(c *ui.Context) {
	search := i18n.T(c, "tasks_plan_search")
	ui.TextInput(c.Key("report-search"), &v.query).Placeholder(search).Label(search).Width(200).Shrink(1).MinWidth(0)
	label := i18n.T(c, "tasks_plan_all_bots")
	opts := append([]kit.SelectOption{{Label: label}}, v.reportBots()...)
	el, _ := kit.SelectField(c.Key("report-filter"), "report-filter", &v.filterOwner, kit.SelectProps{Label: label, Options: opts, Placeholder: label})
	el.Width(134).Shrink(1)
}

func (v *intakeWindow) reportControls(c *ui.Context, width float32) {
	if width >= 540 {
		v.reportFilters(c)
	}
	if v.tab == plansTab {
		kit.IconButton(c.Key("new-report"), icons.Plus, i18n.T(c, "tasks_plan_new"), 32, false).Disabled(v.reports.busy || !v.b.canWriteTasks()).OnClick(func() { v.newReport(c) })
	}
}

type reportTemplate struct {
	key                          string
	hour, minute, weekday, hours int
}

var reportTemplates = []reportTemplate{
	{key: "tasks_template_brief", hour: 9},
	{key: "tasks_template_recap", hour: 18},
	{key: "tasks_template_weekly", weekday: 5, hour: 17},
	{key: "tasks_template_todo", hour: 10},
	{key: "tasks_template_risks", hours: 4},
	{key: "tasks_template_review", hour: 17, minute: 30},
	{key: "tasks_template_feedback", hour: 10, minute: 30},
	{key: "tasks_template_overview", weekday: 1, hour: 9},
	{key: "tasks_template_custom", hour: 9},
}

func (d *reportEditor) applyTemplate(t reportTemplate, tr func(string) string) {
	p := &d.draft
	if p.ID != "" || d.template == t.key {
		return
	}
	d.template, d.problem = t.key, ""
	p.Name, p.Instructions = "", ""
	if t.key != "tasks_template_custom" {
		p.Name, p.Instructions = tr(t.key), tr(t.key+"_instructions")
	}
	p.Hour, p.Minute, p.Weekday, p.Hours = t.hour, t.minute, max(1, t.weekday), cmp.Or(t.hours, 2)
	p.Frequency = "daily"
	if t.weekday != 0 {
		p.Frequency = "weekly"
	} else if t.hours != 0 {
		p.Frequency = "interval"
	}
	d.syncFrequency()
}

func (v *intakeWindow) newReport(c *ui.Context) {
	p := service.ReportPlan{Timezone: localIANATimezone(), Bot: v.filterOwner}
	if bots := v.reportBots(); p.Bot == "" && len(bots) > 0 {
		p.Bot = bots[0].Value
	}
	v.openReport(p, false)
	v.reports.editor.applyTemplate(reportTemplates[0], func(key string) string { return i18n.T(c, key) })
}

func (v *intakeWindow) openReport(p service.ReportPlan, deleting bool) {
	d := &reportEditor{draft: p, deleting: deleting}
	d.syncFrequency()
	v.reports.editor = d
}

func (d *reportEditor) syncFrequency() {
	d.interval = strconv.Itoa(max(1, d.draft.Hours))
	d.frequency = 0
	switch d.draft.Frequency {
	case "weekly":
		d.frequency = 1
	case "interval":
		d.frequency = 2
	}
}

func (v *intakeWindow) saveReport(p service.ReportPlan, deleting bool) {
	r := &v.reports
	if r.busy {
		return
	}
	r.busy = true
	r.generation++
	r.loading = false
	action := "project_report_save"
	if deleting {
		action = "project_report_delete"
	}
	var saved service.ReportPlan
	v.b.runAsyncMutation(func(s view.Services) error {
		var err error
		saved, err = callTasksModule[service.ReportPlan](s, context.Background(), action, protocol.ProjectID{}, p)
		return err
	}, func(err error) {
		r.busy = false
		r.updated = time.Time{}
		if err != nil {
			if r.editor != nil {
				r.editor.problem = err.Error()
			} else {
				v.b.postFailedToast(err.Error())
			}
			return
		}
		if v.tab == plansTab && !deleting {
			v.selected = saved.ID
			if r.editor != nil {
				v.query, v.filterOwner = "", ""
			}
		}
		r.editor = nil
		v.b.invalidate()
	})
}

func (v *intakeWindow) reportDialog(c *ui.Context) {
	r := &v.reports
	d := r.editor
	if d == nil {
		return
	}
	p := &d.draft
	title, action := "tasks_plan_new", "tasks_plan_create"
	if p.ID != "" {
		title, action = "tasks_plan_edit", "tasks_charter_save"
	}
	if d.deleting {
		title, action = "tasks_plan_delete", "tasks_sources_delete"
	}
	locked := r.busy || !v.b.canWriteTasks()
	open := true
	closeDialog := func() {
		if !r.busy {
			r.editor = nil
		}
	}
	w, h := c.Size()
	kit.Dialog(c.Key("report-dialog"), &open, func() {
		kit.DialogHeader(c, i18n.T(c, title))
		valid := true
		if d.deleting {
			ui.Text(c, p.Name).FillWidth().FontSize(kit.RowFont)
			ui.Text(c, i18n.T(c, "tasks_plan_delete_hint")).FillWidth().FontSize(kit.RowFont).TextColor(theme.Of(c).MutedForeground)
		} else {
			ui.Scroll(c.Key("body")).FillWidth().MaxHeight(max(180, h-190)).Children(func() {
				ui.Column(c.Key("fields")).FillWidth().Gap(16).Children(func() {
					valid = v.reportFields(c, d, locked)
				})
			})
		}
		if d.problem != "" {
			ui.Text(c, d.problem).FillWidth().FontSize(kit.RowFont).TextColor(theme.Of(c).Danger)
		}
		kit.DialogFooter(c, func() {
			kit.Secondary(c.Key("cancel"), i18n.T(c, "tasks_charter_cancel")).Disabled(r.busy).OnClick(closeDialog)
			kit.PrimaryBusy(c.Key("save"), i18n.T(c, action), locked || !valid, r.busy).OnClick(func() { v.saveReport(*p, d.deleting) })
		})
	}, kit.DialogOptions{Close: closeDialog}).Width(min(520, w-32)).Label(i18n.T(c, title))
	if !open {
		closeDialog()
	}
}

func (v *intakeWindow) reportFields(c *ui.Context, d *reportEditor, locked bool) bool {
	p := &d.draft
	field := func(key string, body func(string)) {
		label := i18n.T(c, key)
		renderStackedField(c, key, label, false, func() { body(label) })
	}
	if p.ID == "" {
		field("tasks_plan_template", func(label string) {
			tr := func(key string) string { return i18n.T(c, key) }
			shown := tr(d.template)
			kit.SelectField(c.Key("template"), "report-template", &shown, kit.SelectProps{
				Label: label, Disabled: locked, Footer: func(m *kit.Menu) {
					for _, t := range reportTemplates {
						if t.key == "tasks_template_custom" {
							m.Separator()
						}
						if m.Item(tr(t.key)).Description(tr(t.key+"_hint")).Checked(d.template == t.key).Chosen() && !locked {
							d.applyTemplate(t, tr)
						}
					}
				},
			})
		})
	}
	field("tasks_plan_name", func(label string) {
		ui.TextInput(c.Key("name"), &p.Name).Label(label).Placeholder(i18n.T(c, "tasks_plan_name_hint")).FillWidth().Disabled(locked)
	})
	bots := v.reportBots()
	all := i18n.T(c, "tasks_plan_all_projects")
	projects := []kit.SelectOption{{Label: all}}
	for _, proj := range v.b.liveCatalog().projects {
		projects = append(projects, kit.SelectOption{Value: proj.ID.String(), Label: proj.Name})
	}
	scope := ""
	if p.Project != (protocol.ProjectID{}) {
		scope = p.Project.String()
	}
	ui.Row(c.Key("pair")).FillWidth().Gap(14).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			field("tasks_plan_bot", func(label string) {
				kit.SelectField(c.Key("bot"), "report-bot", &p.Bot, kit.SelectProps{Options: bots, Label: label, Placeholder: i18n.T(c, "tasks_plan_choose_bot"), Disabled: locked})
			})
		})
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			field("tasks_queue_scope", func(label string) {
				if _, changed := kit.SelectField(c.Key("project"), "report-project", &scope, kit.SelectProps{Options: projects, Label: label, Placeholder: all, Disabled: locked}); changed {
					p.Project = protocol.ProjectID{}
					if scope != "" {
						p.Project, _ = protocol.ParseProjectID(scope)
					}
				}
			})
		})
	})
	field("tasks_plan_instructions", func(label string) {
		ui.TextArea(c.Key("instructions"), &p.Instructions).Label(label).Placeholder(i18n.T(c, "tasks_plan_instruction_hint")).FillWidth().Height(88).Disabled(locked)
	})
	field("tasks_plan_frequency", func(label string) {
		kit.Segmented(c, "frequency", &d.frequency, []string{i18n.T(c, "tasks_plan_daily"), i18n.T(c, "tasks_plan_weekly"), i18n.T(c, "tasks_plan_interval")}, kit.SegmentedProps{Block: true, Disabled: locked})
		p.Frequency = []string{"daily", "weekly", "interval"}[d.frequency]
		ui.Row(c.Key("time")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			if p.Frequency == "interval" {
				ui.TextInput(c.Key("hours"), &d.interval).Width(110).Label(label).Placeholder("1–168").Disabled(locked)
				p.Hours, _ = strconv.Atoi(d.interval)
				ui.Text(c, i18n.T(c, "tasks_plan_hours")).FontSize(kit.RowFont)
				return
			}
			if p.Frequency == "weekly" {
				var options []kit.SelectOption
				for i := 1; i <= 7; i++ {
					options = append(options, kit.SelectOption{Value: strconv.Itoa(i), Label: weekdayShortLabel(c, i)})
				}
				day := strconv.Itoa(max(p.Weekday, 1))
				el, _ := kit.SelectField(c.Key("day"), "report-day", &day, kit.SelectProps{Options: options, Label: i18n.T(c, "tasks_schedule_days"), Disabled: locked, Placeholder: weekdayShortLabel(c, 1)})
				el.Width(88)
				p.Weekday, _ = strconv.Atoi(day)
			}
			renderScheduleTime(c, "time", &p.Hour, &p.Minute, locked)
			renderScheduleTimezone(c, "report-zone", &p.Timezone, locked)
			if p.Timezone == "" {
				p.Timezone = localIANATimezone()
			}
		})
	})
	meta, found := v.b.executorInfo(p.Bot)
	hint := i18n.T(c, "tasks_plan_choose_bot")
	if found {
		hint = i18n.T(c, "tasks_plan_private", "bot", meta.Name)
	}
	ui.Text(c, hint).FillWidth().FontSize(kit.RowFont).TextColor(theme.Of(c).MutedForeground)
	return found && slices.ContainsFunc(projects, func(o kit.SelectOption) bool { return o.Value == scope }) && strings.TrimSpace(p.Name) != "" && strings.TrimSpace(p.Instructions) != "" && (p.Frequency != "interval" || p.Hours >= 1 && p.Hours <= 168)
}

func (v *intakeWindow) reportDetails(c *ui.Context, row *intakeRow) {
	pal := theme.Of(c)
	p := row.plan
	locked := v.reports.busy || !v.b.canWriteTasks()
	ui.Column(c.Key(row.key)).Fill().MinWidth(0).Children(func() {
		ui.Row(c.Key("header")).FillWidth().PaddingX(kit.PanelInset).Height(52).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, i18n.T(c, "tasks_queue_detail")).FontSize(kit.RowFont).Grow(1)
			intakeTag(c, row.status)
		})
		div := func() { ui.Box(c).Height(1).MarginX(kit.PanelInset).Background(pal.Separator()) }
		div()
		ui.Scroll(c.Key("content")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Padding(kit.PanelInset).Gap(13).Children(func() {
				ui.Text(c, row.title).FontSize(kit.DialogTitleFont).FillWidth()
				keys := []string{"tasks_plan_bot", "tasks_queue_scope", "tasks_delivery_time"}
				if p != nil {
					keys = append(keys, "tasks_plan_frequency", "tasks_plan_next", "tasks_schedule_timezone")
				}
				var labelWidth float32
				for _, key := range keys {
					width, _ := c.MeasureText(0, ui.Span{Text: i18n.T(c, key), Size: kit.RowFont})
					labelWidth = max(labelWidth, width)
				}
				field := func(key, val string) {
					ui.Row(c.Key(key)).FillWidth().Gap(8).Children(func() {
						ui.Text(c, i18n.T(c, key)).Width(labelWidth + 1).Shrink(0).FontSize(kit.RowFont).TextColor(pal.MutedForeground)
						ui.Text(c, val).Grow(1).MinWidth(0).FontSize(kit.RowFont)
					})
				}
				meta, _ := v.b.executorInfo(row.owner)
				field("tasks_plan_bot", cmp.Or(meta.Name, i18n.T(c, "tasks_plan_unavailable")))
				field("tasks_queue_scope", row.source)
				delivery := row.delivery
				if p != nil {
					field("tasks_plan_frequency", row.body)
					if p.Next > 0 {
						field("tasks_plan_next", reportStamp(p.Next, p))
					}
					if p.Frequency != "interval" {
						field("tasks_schedule_timezone", p.Timezone)
					}
					ui.Divider(c).FillWidth().Background(pal.Separator())
					ui.Text(c, i18n.T(c, "tasks_plan_instructions")).FontSize(kit.RowFont)
					ui.Text(c, p.Instructions).FillWidth().FontSize(kit.RowFont).TextColor(pal.MutedForeground).LineHeight(1.65)
					for _, item := range v.reports.history {
						if item.delivery.PlanID == p.ID {
							delivery = item.delivery
							break
						}
					}
				}
				if delivery == nil {
					return
				}
				if p != nil {
					ui.Divider(c).FillWidth().Background(pal.Separator())
				}
				field("tasks_delivery_time", reportStamp(delivery.At, nil))
				if p != nil && delivery.State != "sent" {
					intakeTag(c, "tasks_delivery_"+delivery.State)
				}
				if delivery.Body != "" {
					if p == nil {
						ui.Divider(c).FillWidth().Background(pal.Separator())
					}
					if delivery.State == "sent" {
						v.reportMarkdown(c, delivery, p != nil)
					} else {
						ui.Text(c, delivery.Body).FillWidth().FontSize(kit.RowFont).LineHeight(1.65)
					}
				}
				if delivery.Session != (protocol.SessionID{}) {
					label := i18n.T(c, "tasks_plan_chat")
					services := v.b.getServices()
					ui.ButtonBase(c.Key("chat")).Label(label).Height(32).Gap(6).AlignSelf(ui.Start).Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer).TextColor(pal.Primary).Disabled(services.OpenSession == nil).OnClick(func() { services.OpenSession(services.Node, delivery.Session) }).Children(func() {
						ui.Text(c, label).FontSize(kit.RowFont)
						ui.Icon(c, icons.ChevronRight).FontSize(15)
					})
				}
			})
		})
		if p != nil {
			div()
			taskActions(c).Padding(kit.PanelInset).Children(func() {
				label := "tasks_plan_pause"
				if p.Paused {
					label = "tasks_plan_resume"
				}
				icon := icons.Square
				if p.Paused {
					icon = icons.Play
				}
				kit.IconButton(c.Key("delete"), icons.Trash, i18n.T(c, "tasks_plan_delete"), 32, false).Disabled(locked).OnClick(func() { v.openReport(*p, true) })
				ui.Spacer(c)
				kit.IconButton(c.Key("edit"), icons.Pencil, i18n.T(c, "tasks_plan_edit"), 32, false).Disabled(locked).OnClick(func() { v.openReport(*p, false) })
				kit.IconButton(c.Key("pause"), icon, i18n.T(c, label), 32, false).Disabled(locked).OnClick(func() { next := *p; next.Paused = !next.Paused; v.saveReport(next, false) })
			})
		}
	})
}

func (v *intakeWindow) reportMarkdown(c *ui.Context, d *service.ReportDelivery, preview bool) {
	props := v.b.router.markdownProps(c, v.b.getServices().Node)
	open := props.OnLink
	props.OnLink = func(dest string) {
		if target, ok := extractSchemeTarget(dest, "sailry-task"); ok {
			if id, ok := parseTaskToken(target); ok {
				v.modal = id
				return
			}
		}
		if open != nil {
			open(dest)
		}
	}
	body := d.Body
	if preview {
		if lines := strings.SplitN(body, "\n", 4); len(lines) > 3 {
			body = strings.TrimSpace(strings.Join(lines[:3], "\n")) + "…"
		}
	}
	kit.Markdown(c.Key(d.Event), body, props).FillWidth()
}
