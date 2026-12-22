package desktop

import (
	"cmp"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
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
	rowsChanged, busyChanged, editorChanged, refresh revision
	data                                             service.ProjectReports
	plans, history                                   []intakeRow
	updated                                          time.Time
	loading, busy                                    bool
	cancelRead                                       context.CancelFunc
	generation, binding                              uint64
	problem, locale                                  string
	editor                                           *reportEditor
}

type reportEditor struct {
	fields, validity revision
	draft            service.ReportPlan
	template         string
	frequency        int
	interval         string
	deleting         bool
	problem          string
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

func (r *reportView) stopRead() {
	if r.cancelRead != nil {
		r.cancelRead()
		r.cancelRead = nil
	}
	r.loading = false
}

func (r *reportView) close() {
	r.stopRead()
	r.generation++
	r.busy, r.editor = false, nil
}

func (v *intakeWindow) bindReports(binding uint64) {
	r := &v.reports
	if binding == r.binding {
		return
	}
	r.close()
	r.binding, r.updated, r.problem = binding, time.Time{}, ""
	r.data, r.plans, r.history = service.ProjectReports{}, nil, nil
	r.rowsChanged.bump()
	r.editorChanged.bump()
	r.busyChanged.bump()
}

func (v *intakeWindow) watchReports(c *ui.Context) {
	var cancel func()
	var poll func()
	poll = func() { v.loadReports(c); cancel = c.After(15*time.Second, poll) }
	ui.OnCleanup(func() {
		v.reports.stopRead()
		if cancel != nil {
			cancel()
		}
	})
	projection := v.b.observe(c)
	ui.Watch(func() [2]uint64 { return [2]uint64{projection.binding.read(), v.reports.refresh.read()} }, func(_, _ [2]uint64) {
		v.bindReports(v.b.bindingID())
		if cancel != nil {
			cancel()
		}
		poll()
	})
}

// Poll only while this pane is mounted. A response started before a save
// cannot replace the result of the save or another window's selection.
func (v *intakeWindow) loadReports(c *ui.Context) {
	r := &v.reports
	if r.locale != c.Locale() {
		v.indexReports(c)
	}
	const expiry = 15 * time.Second
	if r.loading || r.busy || time.Since(r.updated) < expiry {
		return
	}
	s, binding := v.b.boundServices()
	ctx, cancel := context.WithCancel(context.Background())
	r.cancelRead, r.loading = cancel, true
	fail := func(problem string) {
		changed := r.updated.IsZero() || r.problem != problem
		r.updated, r.problem = time.Now(), problem
		if changed {
			r.rowsChanged.bump()
		}
	}
	apply := func(c *ui.Context, data service.ProjectReports, err error) {
		if ctx.Err() != nil {
			return
		}
		r.stopRead()
		if binding != v.b.bindingID() {
			return
		}
		if err != nil {
			fail(err.Error())
			return
		}
		ready := !r.updated.IsZero() && r.problem == ""
		r.updated, r.problem = time.Now(), ""
		// Compare indexed rows so a project rename still updates its label
		// even when the report payload itself has not changed.
		previous, plans, history := r.data, r.plans, r.history
		r.data = data
		v.indexReports(c)
		if ready && reflect.DeepEqual(plans, r.plans) && reflect.DeepEqual(history, r.history) {
			r.data, r.plans, r.history = previous, plans, history
			return
		}
		r.rowsChanged.bump()
	}
	fetch := func() (service.ProjectReports, error) {
		if err := ctx.Err(); err != nil {
			return service.ProjectReports{}, err
		}
		return callTasksModule[service.ProjectReports](s, ctx, "project_reports", protocol.ProjectID{}, nil)
	}
	if s.Async == nil {
		data, err := fetch()
		apply(c, data, err)
	} else if !s.Async(func() {
		data, err := fetch()
		// The service dispatcher can belong to another, closing window.
		// Deliver only to the pane that owns this report and its locale.
		c.Post(func() { apply(c, data, err) })
	}) {
		r.stopRead()
		fail(i18n.T(c, "tasks_plan_unavailable"))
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
	ui.TextInput(draftField(&v.query, v.filters.bump)).Placeholder(search).Label(search).Style(style.Width(200), style.Shrink(1), style.MinWidth(0))
	label := i18n.T(c, "tasks_plan_all_bots")
	opts := append([]kit.SelectOption{{Label: label}}, v.reportBots()...)
	el := kit.SelectField(c, "report-filter", draftField(&v.filterOwner, v.filters.bump), kit.SelectProps{Label: label, Options: opts, Placeholder: label})
	el.Style(style.Width(134), style.Shrink(1))
}

func (v *intakeWindow) reportControls(c *ui.Context, stackFilters bool) {
	if !stackFilters {
		v.reportFilters(c)
	}
	if v.tab == plansTab {
		projection := v.b.observe(c)
		kit.IconButton(c, icons.Plus, i18n.T(c, "tasks_plan_new"), 32, false).Key("new-report").Disabled(func() bool {
			projection.access.read()
			v.reports.busyChanged.read()
			return v.reports.busy || !v.b.canWriteTasks()
		}).OnClick(func() { v.newReport(c) })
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
	v.reports.editorChanged.bump()
}

func (d *reportEditor) syncFrequency() {
	if d.draft.Frequency == "interval" && d.draft.Hours <= 0 {
		d.draft.Hours = 1
	}
	d.interval = strconv.Itoa(max(1, d.draft.Hours))
	d.frequency = 0
	switch d.draft.Frequency {
	case "weekly":
		d.frequency = 1
	case "interval":
		d.frequency = 2
	}
}

func (v *intakeWindow) saveReport(c *ui.Context, p service.ReportPlan, deleting bool) {
	r := &v.reports
	if r.busy || r.binding != v.b.bindingID() || !v.b.canWriteTasks() {
		return
	}
	r.busy = true
	r.busyChanged.bump()
	r.stopRead()
	r.generation++
	gen, editor := r.generation, r.editor
	action := "project_report_save"
	if deleting {
		action = "project_report_delete"
	}
	var saved service.ReportPlan
	apply := func(err error) {
		if gen != r.generation {
			return
		}
		r.busy = false
		defer r.busyChanged.bump()
		defer r.editorChanged.bump()
		defer r.refresh.bump()
		r.updated = time.Time{}
		if r.editor != editor {
			return
		}
		if err != nil {
			if r.editor != nil {
				r.editor.problem = err.Error()
			} else {
				kit.Toast(c, kit.Failed, err.Error())
			}
			return
		}
		// Publish the scheduler's revision before the next action is enabled.
		// The list refresh can finish after a second click (or fail entirely).
		i := slices.IndexFunc(r.data.Plans, func(plan service.ReportPlan) bool { return plan.ID == p.ID })
		switch {
		case deleting:
			if i >= 0 {
				r.data.Plans = slices.Delete(r.data.Plans, i, i+1)
			}
		case i >= 0:
			r.data.Plans[i] = saved
		default:
			r.data.Plans = append(r.data.Plans, saved)
		}
		v.indexReports(c)
		defer r.rowsChanged.bump()
		if v.tab == plansTab && !deleting {
			v.selected = saved.ID
			if r.editor != nil {
				v.query, v.filterOwner = "", ""
				v.tabs.bump()
			}
		}
		r.editor = nil
	}
	v.b.dispatchMutation(c, func(s view.Services) error {
		var err error
		saved, err = callTasksModule[service.ReportPlan](s, context.Background(), action, protocol.ProjectID{}, p)
		return err
	}, apply, nil)
}

func (v *intakeWindow) reportDialog(c *ui.Context) {
	projection := v.b.observe(c)
	ui.Watch(projection.binding.read, func(_, _ uint64) { v.bindReports(v.b.bindingID()) })
	r := &v.reports
	ui.Dynamic(func() {
		r.editorChanged.read()
		d := r.editor
		if d == nil {
			return
		}
		r.busyChanged.read()
		p := &d.draft
		title, action := "tasks_plan_new", "tasks_plan_create"
		if p.ID != "" {
			title, action = "tasks_plan_edit", "tasks_charter_save"
		}
		if d.deleting {
			title, action = "tasks_plan_delete", "tasks_sources_delete"
		}
		projection.access.read()
		locked := r.busy || !v.b.canWriteTasks()
		open := ui.NewSignal(true)
		closeDialog := func() {
			if !r.busy {
				r.editor = nil
				r.editorChanged.bump()
			}
		}
		ui.Watch(open.Get, func(show, _ bool) {
			if !show {
				closeDialog()
			}
		})
		size := c.Size()
		heading, cancel := i18n.T(c, title), i18n.T(c, "tasks_charter_cancel")
		deleteHint := i18n.T(c, "tasks_plan_delete_hint")
		kit.Dialog(c, open, func(panel ui.Element) {
			panel.Label(heading).Style(style.Width(func() float32 { return min(520, size.Get().Width-32) }))
			kit.DialogHeader(c, heading)
			if d.deleting {
				ui.Text(p.Name).Style(style.Width(style.Fill), style.FontSize(kit.RowFont))
				ui.Text(deleteHint).Style(style.Width(style.Fill), style.FontSize(kit.RowFont), style.TextColor(func() style.Color { return theme.Of(c).MutedForeground }))
			} else {
				ui.ScrollView().Key("body").Style(style.Width(style.Fill), style.MaxHeight(func() float32 { return max(180, size.Get().Height-190) })).Children(func() {
					ui.Column().Key("fields").Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
						ui.Dynamic(func() { d.fields.read(); v.reportFields(c, d, locked) })
					})
				})
			}
			if d.problem != "" {
				ui.Text(d.problem).Style(style.Width(style.Fill), style.FontSize(kit.RowFont), style.TextColor(func() style.Color { return theme.Of(c).Danger }))
			}
			kit.DialogFooter(c, func() {
				kit.Secondary(c, cancel).Key("cancel").Disabled(r.busy).OnClick(closeDialog)
				ui.Dynamic(func() {
					d.validity.read()
					valid := d.deleting || v.validReport(d)
					kit.PrimaryBusy(c, i18n.T(c, action), locked || !valid, r.busy).Key("save").OnClick(func() { v.saveReport(c, *p, d.deleting) })
				})
			})
		}, kit.DialogOptions{Close: closeDialog})
	})
}

func (v *intakeWindow) reportFields(c *ui.Context, d *reportEditor, locked bool) {
	p := &d.draft
	field := func(key string, body func(string)) {
		label := i18n.T(c, key)
		renderStackedField(c, key, label, false, func() { body(label) })
	}
	if p.ID == "" {
		field("tasks_plan_template", func(label string) {
			tr := func(key string) string { return i18n.T(c, key) }
			open := ui.NewSignal(false)
			menu := ui.MenuBase(open)
			menu.Trigger.Label(label).Disabled(locked).Style(style.Width(style.Fill), style.Padding(6, 10), style.MinHeight(28), style.Radius(theme.Of(c).Radius), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Background(style.Palette.Surface), style.Hover(style.BorderColor(style.Palette.BorderStrong)), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Cursor(style.CursorPointer)).Children(func() {
				ui.Text(tr(d.template)).Style(style.FontSize(kit.RowFont), style.SingleLine(true), style.Ellipsis("…"))
				ui.Icon(icons.ChevronDown).Style(style.FontSize(14), style.TextColor(theme.Of(c).MutedForeground), style.When(open, style.Rotate(180)))
			})
			pal := theme.Of(c)
			menu.Popup(func(panel ui.Element) {
				// Keep the right edge of each wide option clickable next to the scroll thumb.
				kit.Floating(c, panel).Style(style.Padding(4), style.Gap(2), style.Overflow(style.Scroll), style.MaxHeight(320)).ScrollbarStyle(ui.ScrollbarStyle{TrackWidth: 10})
				for _, t := range reportTemplates {
					if t.key == "tasks_template_custom" {
						menu.Separator().Style(style.Height(1), style.MarginY(4), style.Background(pal.Separator()))
					}
					var row ui.Element
					if d.template == t.key {
						row = menu.CheckItem(ui.NewSignal(true)).Style(style.Background(pal.SelectionAccent()))
					} else {
						row = menu.Item().Style(style.Focused(style.Background(pal.Hover)))
					}
					row.Label(tr(t.key)).Style(style.Width(style.Fill), style.Padding(6, 8), style.Gap(10), style.Align(style.Center), style.Shrink(0), style.Radius(pal.Radius)).OnClick(func() {
						if !locked && d.template != t.key {
							d.applyTemplate(t, tr)
							d.fields.bump()
							d.validity.bump()
						}
					}).Children(func() {
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							ui.Text(tr(t.key)).Style(style.FontSize(kit.RowFont), style.SingleLine(true))
							ui.Text(tr(t.key+"_hint")).Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground))
						})
						if d.template == t.key {
							ui.Icon(icons.Check).Style(style.FontSize(16), style.TextColor(pal.Primary))
						}
					})
				}
			}, ui.Placement{Side: ui.SideBottom, Align: style.Start, Offset: 4, MatchWidth: true})
		})

	}
	field("tasks_plan_name", func(label string) {
		ui.TextInput(draftField(&p.Name, d.validity.bump)).Placeholder(i18n.T(c, "tasks_plan_name_hint")).Label(label).Style(style.Width(style.Fill)).Disabled(locked)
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
	ui.Row().Key("pair").Style(style.Width(style.Fill), style.Gap(14)).Children(func() {
		ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() {
			field("tasks_plan_bot", func(label string) {
				kit.SelectField(c, "report-bot", draftField(&p.Bot, d.validity.bump), kit.SelectProps{Options: bots, Label: label, Placeholder: i18n.T(c, "tasks_plan_choose_bot"), Disabled: locked})
			})
		})
		ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() {
			field("tasks_queue_scope", func(label string) {
				project := ui.NewSignal(scope)
				kit.SelectField(c, "report-project", project, kit.SelectProps{Options: projects, Label: label, Placeholder: all, Disabled: locked})
				ui.Watch(project.Get, func(next, _ string) {
					if scope == next {
						return
					}
					scope = next
					defer d.validity.bump()
					p.Project = protocol.ProjectID{}
					if scope != "" {
						p.Project, _ = protocol.ParseProjectID(scope)
					}
				})
			})
		})
	})
	field("tasks_plan_instructions", func(label string) {
		ui.TextArea(draftField(&p.Instructions, d.validity.bump)).Placeholder(i18n.T(c, "tasks_plan_instruction_hint")).Label(label).Style(style.Width(style.Fill), style.Height(88)).Disabled(locked)
	})
	field("tasks_plan_frequency", func(label string) {
		frequency := draftField(&d.frequency, func() {
			p.Frequency = []string{"daily", "weekly", "interval"}[d.frequency]
			if p.Frequency == "interval" {
				p.Hours, _ = strconv.Atoi(d.interval)
			}
			d.validity.bump()
		})
		kit.Segmented(c, "frequency", frequency, []string{i18n.T(c, "tasks_plan_daily"), i18n.T(c, "tasks_plan_weekly"), i18n.T(c, "tasks_plan_interval")}, kit.SegmentedProps{Block: true, Disabled: locked})
		ui.Dynamic(func() {
			kind := []string{"daily", "weekly", "interval"}[frequency.Get()]
			ui.Row().Key("time").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				if kind == "interval" {
					interval := draftField(&d.interval, func() {
						n, _ := strconv.Atoi(d.interval)
						if p.Hours != n {
							p.Hours = n
							d.validity.bump()
						}
					})
					ui.TextInput(interval).Placeholder("1–168").Label(label).Style(style.Width(110)).Disabled(locked)
					ui.Text(i18n.T(c, "tasks_plan_hours")).Style(style.FontSize(kit.RowFont))
					return
				}
				if kind == "weekly" {
					var options []kit.SelectOption
					for i := 1; i <= 7; i++ {
						options = append(options, kit.SelectOption{Value: strconv.Itoa(i), Label: weekdayShortLabel(c, i)})
					}
					day := strconv.Itoa(max(p.Weekday, 1))
					weekday := ui.NewSignal(day)
					el := kit.SelectField(c, "report-day", weekday, kit.SelectProps{Options: options, Label: i18n.T(c, "tasks_schedule_days"), Disabled: locked, Placeholder: weekdayShortLabel(c, 1)})
					el.Style(style.Width(88))
					ui.Watch(weekday.Get, func(next, _ string) { p.Weekday, _ = strconv.Atoi(next) })
				}
				renderScheduleTime(c, "time", &p.Hour, &p.Minute, locked)
				renderScheduleTimezone(c, "report-zone", &p.Timezone, locked)
				if p.Timezone == "" {
					p.Timezone = localIANATimezone()
				}
			})
		})
	})
	ui.Dynamic(func() {
		d.validity.read()
		meta, found := v.b.executorInfo(p.Bot)
		hint := i18n.T(c, "tasks_plan_choose_bot")
		if found {
			hint = i18n.T(c, "tasks_plan_private", "bot", meta.Name)
		}
		ui.Text(hint).Style(style.Width(style.Fill), style.FontSize(kit.RowFont), style.TextColor(theme.Of(c).MutedForeground))
	})
}
func (v *intakeWindow) validReport(d *reportEditor) bool {
	p := &d.draft
	_, found := v.b.executorInfo(p.Bot)
	available := p.Project == (protocol.ProjectID{}) || slices.ContainsFunc(v.b.liveCatalog().projects, func(project protocol.Project) bool { return project.ID == p.Project })
	return found && available && strings.TrimSpace(p.Name) != "" && strings.TrimSpace(p.Instructions) != "" && (p.Frequency != "interval" || p.Hours >= 1 && p.Hours <= 168)

}

func (v *intakeWindow) reportDetails(c *ui.Context, row *intakeRow) {
	pal := theme.Of(c)
	p := row.plan
	locked := v.reports.busy || !v.b.canWriteTasks()
	ui.Column().Key(row.key).Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0)).Children(func() {
		ui.Row().Key("header").Style(style.Width(style.Fill), style.PaddingX(kit.PanelInset), style.Height(52), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(i18n.T(c, "tasks_queue_detail")).Style(style.FontSize(kit.RowFont), style.Grow(1))
			intakeTag(c, row.status)
		})
		div := func() {
			ui.Box().Style(style.Height(1), style.MarginX(kit.PanelInset), style.Background(pal.Separator()))
		}
		div()
		ui.ScrollView().Key("content").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(kit.PanelInset), style.Gap(13)).Children(func() {
				ui.Text(row.title).Style(style.FontSize(kit.DialogTitleFont), style.Width(style.Fill))
				keys := []string{"tasks_plan_bot", "tasks_queue_scope", "tasks_delivery_time"}
				if p != nil {
					keys = append(keys, "tasks_plan_frequency", "tasks_plan_next", "tasks_schedule_timezone")
				}
				var labelWidth float32
				for _, key := range keys {
					width := c.ShapeText(i18n.T(c, key), style.FontSize(kit.RowFont), 0).Width
					labelWidth = max(labelWidth, width)
				}
				field := func(key, val string) {
					ui.Row().Key(key).Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
						ui.Text(i18n.T(c, key)).Style(style.Width(labelWidth+1), style.Shrink(0), style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground))
						ui.Text(val).Style(style.Grow(1), style.MinWidth(0), style.FontSize(kit.RowFont))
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
					ui.Divider().Style(style.Width(style.Fill), style.Background(pal.Separator()))
					ui.Text(i18n.T(c, "tasks_plan_instructions")).Style(style.FontSize(kit.RowFont))
					ui.Text(p.Instructions).Style(style.Width(style.Fill), style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground), style.LineHeight(1.65))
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
					ui.Divider().Style(style.Width(style.Fill), style.Background(pal.Separator()))
				}
				field("tasks_delivery_time", reportStamp(delivery.At, nil))
				if p != nil && delivery.State != "sent" {
					intakeTag(c, "tasks_delivery_"+delivery.State)
				}
				if delivery.Body != "" {
					if p == nil {
						ui.Divider().Style(style.Width(style.Fill), style.Background(pal.Separator()))
					}
					if delivery.State == "sent" {
						v.reportMarkdown(c, delivery, p != nil)
					} else {
						ui.Text(delivery.Body).Style(style.Width(style.Fill), style.FontSize(kit.RowFont), style.LineHeight(1.65))
					}
				}
				if delivery.Session != (protocol.SessionID{}) {
					label := i18n.T(c, "tasks_plan_chat")
					services := v.b.getServices()
					ui.ButtonBase().Key("chat").Label(label).Style(style.Height(32), style.Gap(6), style.AlignSelf(style.Start), style.Justify(style.Start), style.Align(style.Center), style.Cursor(style.CursorPointer), style.TextColor(pal.Primary)).Disabled(services.OpenSession == nil).OnClick(func() { services.OpenSession(services.Node, delivery.Session) }).Children(func() {
						ui.Text(label).Style(style.FontSize(kit.RowFont))
						ui.Icon(icons.ChevronRight).Style(style.FontSize(15))
					})
				}
			})
		})
		if p != nil {
			div()
			taskActions(c).Style(style.Padding(kit.PanelInset)).Children(func() {
				label := "tasks_plan_pause"
				if p.Paused {
					label = "tasks_plan_resume"
				}
				icon := icons.Square
				if p.Paused {
					icon = icons.Play
				}
				kit.IconButton(c, icons.Trash, i18n.T(c, "tasks_plan_delete"), 32, false).Key("delete").Disabled(locked).OnClick(func() { v.openReport(*p, true) })
				ui.Spacer()
				kit.IconButton(c, icons.Pencil, i18n.T(c, "tasks_plan_edit"), 32, false).Key("edit").Disabled(locked).OnClick(func() { v.openReport(*p, false) })
				kit.IconButton(c, icon, i18n.T(c, label), 32, false).Key("pause").Disabled(locked).OnClick(func() { next := *p; next.Paused = !next.Paused; v.saveReport(c, next, false) })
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
				v.modalChanged.bump()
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
	kit.Markdown(c, body, props).Key(d.Event).Style(style.Width(style.Fill))
}
