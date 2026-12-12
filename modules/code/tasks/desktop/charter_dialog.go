package desktop

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type charterDialogState struct {
	open               bool
	batch              []projectNavRow
	selected           map[protocol.ProjectID]bool
	contactName        string
	query              string
	lastSeq            uint64
	project            protocol.ProjectID
	lead               string
	expectedRevision   uint64
	briefDays          [7]bool // index 0 = Mon (1) .. 6 = Sun (7)
	briefHour          int
	briefMinute        int
	briefTimezone      string
	scheduleError      string
	heartbeat          int
	acceptanceCommands string
	initial            string
	busy               bool
	problem            string
}

type charterDialogKey struct{}

func charterDialogOf(c *ui.Context) *charterDialogState {
	return ui.Local(c.Root(), charterDialogKey{}, func() charterDialogState { return charterDialogState{} })
}

func (d *charterDialogState) sync(b *boardView) {
	seq, proj := b.pendingCharterDialog()
	if seq == 0 || seq == d.lastSeq || proj == (protocol.ProjectID{}) {
		return
	}
	*d = charterDialogState{lastSeq: seq}
	ch := b.charterFor(proj)
	d.open = true
	d.project = proj
	d.lead = cmp.Or(strings.TrimSpace(ch.Lead), service.LeadBot)
	d.expectedRevision = ch.Revision
	d.loadBrief(ch.Brief)
	d.scheduleError = ch.ScheduleError
	d.heartbeat = ch.Heartbeat
	d.acceptanceCommands = ch.AcceptanceCommands
	d.initial = d.draftKey()
}

func (d *charterDialogState) loadBrief(b service.BriefSchedule) {
	d.briefTimezone = b.Timezone
	if b.Enabled {
		d.briefDays = weekdaysArray(b.Weekdays)
	} else {
		d.briefDays = [7]bool{}
	}
	if b.Enabled || b.Hour > 0 || b.Minute > 0 {
		d.briefHour = b.Hour
		d.briefMinute = b.Minute
	} else {
		d.briefHour = 9
		d.briefMinute = 0
	}
}

func (d *charterDialogState) buildBrief() service.BriefSchedule {
	days := selectedWeekdays(d.briefDays)
	return service.BriefSchedule{
		Enabled:  len(days) > 0,
		Weekdays: days,
		Hour:     d.briefHour,
		Minute:   d.briefMinute,
		Timezone: strings.TrimSpace(d.briefTimezone),
	}
}

func (d *charterDialogState) draftKey() string {
	brief := d.buildBrief()
	return fmt.Sprint(d.project, brief.Enabled, brief.Weekdays, brief.Hour, brief.Minute, brief.Timezone, d.heartbeat, "\n", d.acceptanceCommands)
}

func renderStackedField(c *ui.Context, key, label string, required bool, body func()) {
	pal := theme.Of(c)
	ui.Column(c.Key(key)).FillWidth().Gap(kit.FormLabelGap).Children(func() {
		ui.Row(c.Key("lbl")).Gap(2).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("t"), label).FontSize(kit.RowFont).TextColor(pal.Foreground)
			if required {
				ui.Text(c.Key("req"), "*").FontSize(kit.RowFont).TextColor(pal.Danger)
			}
		})
		body()
	})
}

func renderReportToggleRow(c *ui.Context, key, title, hint string, on *bool, locked bool) bool {
	pal := theme.Of(c)
	changed := false
	ui.Row(c.Key(key)).FillWidth().Gap(16).AlignItems(ui.Center).Children(func() {
		ui.Column(c.Key("text")).Grow(1).Shrink(1).MinWidth(0).Gap(kit.TitleGap).Children(func() {
			ui.Text(c.Key("title"), title).FontSize(kit.RowFont).TextColor(pal.Foreground)
			if hint != "" {
				ui.Text(c.Key("hint"), hint).FontSize(kit.RowFont).TextColor(pal.Description())
			}
		})
		changed = ui.Switch(c.Key("switch"), on).Label(title).Disabled(locked).Changed()
	})
	return changed
}

func renderCharterDialog(c *ui.Context, b *boardView, canWrite bool) {
	d := charterDialogOf(c)
	d.sync(b)
	if !d.open {
		return
	}
	pal := theme.Of(c)
	w, h := c.Size()
	width := min(w-64, float32(520))
	locked := !canWrite || d.busy
	changed := d.draftKey() != d.initial
	saveDisabled := locked || (d.expectedRevision > 0 && !changed && d.scheduleError == "")
	saveLabel := i18n.T(c, "tasks_charter_save")
	if d.batch != nil {
		saveDisabled = locked || len(d.selected) == 0
		saveLabel = i18n.T(c, "tasks_inspection_apply", "count", len(d.selected))
	}
	open := d.open
	closeDialog := func() {
		if d.busy {
			return
		}
		d.open = false
		d.problem = ""
	}
	savedMsg := i18n.T(c, "tasks_charter_saved")
	save := func() {
		if saveDisabled {
			return
		}
		d.busy = true
		d.problem = ""
		done := func(err error) {
			d.busy = false
			if err != nil {
				d.problem = err.Error()
				return
			}
			d.open = false
			b.postToast(kit.Done, savedMsg)
		}
		if d.batch != nil {
			d.saveBatch(b, done)
			return
		}
		ch := b.charterFor(d.project)
		ch.Project = d.project
		ch = d.apply(ch)
		expected := d.expectedRevision
		var saved service.Charter
		b.runAsyncMutation(func(services view.Services) error {
			var err error
			saved, err = saveCharterWith(services, ch, expected)
			return err
		}, func(err error) {
			if saved.Revision != 0 {
				d.expectedRevision = saved.Revision
			}
			done(err)
		})
	}

	title := i18n.T(c, "tasks_charter_title")
	kit.Dialog(c.Key("tasks-charter-dialog"), &open, func() {
		kit.DialogHeaderRow(c, func() {
			ui.Text(c, title).FontSize(kit.DialogTitleFont).TextColor(pal.PopoverForeground)
			if target := d.contactName; target != "" {
				kit.Tag(c, target).TextColor(pal.MutedForeground).Background(pal.Secondary).Shrink(1).MinWidth(0).Ellipsis("…")
			}
		})
		ui.Scroll(c.Key("body")).FillWidth().MaxHeight(min(max(h-220, 220), 650)).Children(func() {
			ui.Column(c.Key("fields")).FillWidth().Gap(16).Children(func() {
				if d.batch != nil {
					d.renderProjects(c, b, locked)
				}
				brief := len(selectedWeekdays(d.briefDays)) > 0
				check := d.heartbeat > 0
				ui.Column(c.Key("brief-section")).FillWidth().Gap(12).Children(func() {
					if renderReportToggleRow(c, "brief", i18n.T(c, "tasks_report_brief"), i18n.T(c, "tasks_report_brief_hint"), &brief, locked) && !locked {
						if brief {
							d.briefDays = [7]bool{true, true, true, true, true, false, false}
						} else {
							d.briefDays = [7]bool{}
						}
					}
					if brief {
						ui.Column(c.Key("brief-when")).FillWidth().Gap(10).Children(func() {
							scheduleRow(c, "days", i18n.T(c, "tasks_schedule_days"), func() {
								renderWeekdayToggles(c, "brief-days", &d.briefDays, locked, func() { d.problem = "" })
							})
							scheduleRow(c, "time", i18n.T(c, "tasks_schedule_time"), func() {
								renderScheduleTime(c, "brief-at", &d.briefHour, &d.briefMinute, locked)
								renderScheduleTimezone(c, "brief-tz", &d.briefTimezone, locked)
							})
							if d.scheduleError != "" {
								ui.Text(c.Key("schedule-error"), d.scheduleError).FillWidth().FontSize(kit.RowFont).TextColor(pal.Danger)
							}
						})
					}
				})
				ui.Divider(c.Key("sep")).FillWidth().Background(pal.Separator())
				ui.Column(c.Key("heartbeat-section")).FillWidth().Gap(12).Children(func() {
					if renderReportToggleRow(c, "heartbeat", i18n.T(c, "tasks_report_heartbeat"), i18n.T(c, "tasks_report_heartbeat_hint"), &check, locked) && !locked {
						d.heartbeat = 0
						if check {
							d.heartbeat = 30
						}
					}
					if check {
						scheduleRow(c, "interval", i18n.T(c, "tasks_schedule_interval"), func() {
							intervals := []int{15, 30, 60, 120}
							if !slices.Contains(intervals, d.heartbeat) {
								intervals = append(intervals, d.heartbeat)
								slices.Sort(intervals)
							}
							options := make([]kit.SelectOption, len(intervals))
							for i, mins := range intervals {
								options[i] = kit.SelectOption{Value: fmt.Sprint(mins), Label: heartbeatIntervalLabel(c, mins)}
							}
							value := fmt.Sprint(d.heartbeat)
							el, selChanged := kit.SelectField(c.Key("heartbeat-dd"), "tasks-report-heartbeat", &value, kit.SelectProps{
								Label: i18n.T(c, "tasks_report_heartbeat"), Options: options, Disabled: locked,
							})
							el.Grow(1).MinWidth(0)
							if selChanged {
								fmt.Sscanf(value, "%d", &d.heartbeat)
							}
						})
					}
				})
				if d.batch == nil {
					ui.Divider(c.Key("checks-sep")).FillWidth().Background(pal.Separator())
					label := i18n.T(c, "tasks_charter_checks")
					renderStackedField(c, "checks", label, false, func() {
						ui.Text(c.Key("hint"), i18n.T(c, "tasks_charter_checks_hint")).FillWidth().FontSize(kit.RowFont).LineHeight(1.4).TextColor(pal.Description())
						ui.TextArea(c.Key("commands"), &d.acceptanceCommands).Label(label).Placeholder("go test ./...").
							Disabled(locked).FillWidth().Height(96)
					})
				}
				if d.problem != "" {
					ui.Text(c.Key("err"), d.problem).FontSize(kit.RowFont).TextColor(pal.Danger)
				}
			})
		})
		kit.DialogFooter(c, func() {
			if d.batch != nil && w >= 540 {
				ui.Text(c, i18n.T(c, "tasks_inspection_hint")).Grow(1).MinWidth(0).FontSize(kit.CaptionFont).TextColor(pal.SecondaryInk()).SingleLine().Ellipsis("…")
			}
			kit.Secondary(c.Key("cancel"), i18n.T(c, "tasks_charter_cancel")).Disabled(d.busy).OnClick(closeDialog)
			kit.PrimaryBusy(c.Key("save"), saveLabel, saveDisabled, d.busy).OnClick(save)
		})
	}, kit.DialogOptions{Close: closeDialog}).Width(width).Label(title)
	if !open {
		closeDialog()
	}
}
