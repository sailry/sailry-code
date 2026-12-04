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
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type charterDialogState struct {
	open             bool
	lastSeq          uint64
	project          protocol.ProjectID
	lead             string
	expectedRevision uint64
	briefDays        [7]bool // index 0 = Mon (1) .. 6 = Sun (7)
	briefHour        int
	briefMinute      int
	briefTimezone    string
	scheduleError    string
	heartbeat        int
	initial          string
	busy             bool
	problem          string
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
	d.lastSeq = seq
	ch := b.charterFor(proj)
	d.open = true
	d.project = proj
	d.lead = cmp.Or(strings.TrimSpace(ch.Lead), service.LeadBot)
	d.expectedRevision = ch.Revision
	d.loadBrief(ch.Brief)
	d.scheduleError = ch.ScheduleError
	d.heartbeat = ch.Heartbeat
	d.busy = false
	d.problem = ""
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
	return fmt.Sprint(d.project, brief.Enabled, brief.Weekdays, brief.Hour, brief.Minute, brief.Timezone, d.heartbeat)
}

func renderStackedField(c *ui.Context, key, label string, required bool, body func()) {
	pal := theme.Of(c)
	ui.Column(c.Key(key)).FillWidth().Gap(4).Children(func() {
		ui.Row(c.Key("lbl")).Gap(2).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("t"), label).FontSize(14).FontWeight(500).TextColor(pal.Foreground)
			if required {
				ui.Text(c.Key("req"), "*").FontSize(14).TextColor(pal.Danger)
			}
		})
		body()
	})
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
	saveDisabled := locked || (d.expectedRevision > 0 && !changed)
	open := d.open
	closeDialog := func() {
		if d.busy {
			return
		}
		d.open = false
		d.problem = ""
	}
	save := func() {
		if saveDisabled {
			return
		}
		ch := b.charterFor(d.project)
		ch.Project = d.project
		ch.Lead = d.lead
		ch.Autonomy = service.AutonomyPropose
		ch.Brief = d.buildBrief()
		ch.Heartbeat = d.heartbeat
		d.busy = true
		d.problem = ""
		savedMsg := i18n.T(c, "tasks_charter_saved")
		b.saveCharter(ch, d.expectedRevision, func(err error) {
			d.busy = false
			if err != nil {
				d.problem = err.Error()
				return
			}
			d.open = false
			kit.Toast(c, kit.Done, savedMsg)
		})
	}

	kit.Dialog(c.Key("tasks-charter-dialog"), &open, func() {
		ui.Column(c.Key("frame")).Width(width).MaxHeight(min(h-96, 560)).Gap(0).Children(func() {
			kit.DialogHeader(c, i18n.T(c, "tasks_charter_title"))
			ui.Scroll(c.Key("body")).FillWidth().Shrink(1).MinHeight(0).Children(func() {
				ui.Column(c.Key("fields")).FillWidth().Gap(12).Children(func() {
					brief := len(selectedWeekdays(d.briefDays)) > 0
					check := d.heartbeat > 0
					kit.Card(c, func() {
						if kit.SwitchRow(c, "brief", i18n.T(c, "tasks_report_brief"), i18n.T(c, "tasks_report_brief_hint"), &brief) && !locked {
							if brief {
								d.briefDays = [7]bool{true, true, true, true, true, false, false}
							} else {
								d.briefDays = [7]bool{}
							}
						}
						if brief {
							scheduleBlock(c, "brief-when", func() {
								scheduleRow(c, "days", i18n.T(c, "tasks_schedule_days"), func() {
									renderWeekdayToggles(c, "brief-days", &d.briefDays, locked, func() { d.problem = "" })
								})
								scheduleRow(c, "time", i18n.T(c, "tasks_schedule_time"), func() {
									renderScheduleTime(c, "brief-at", &d.briefHour, &d.briefMinute, locked)
									renderScheduleTimezone(c, "brief-tz", &d.briefTimezone, locked)
								})
								if d.scheduleError != "" {
									ui.Text(c.Key("schedule-error"), d.scheduleError).FillWidth().FontSize(14).TextColor(pal.Danger)
								}
							})
						}
						if kit.SwitchRow(c, "heartbeat", i18n.T(c, "tasks_report_heartbeat"), i18n.T(c, "tasks_report_heartbeat_hint"), &check) && !locked {
							d.heartbeat = 0
							if check {
								d.heartbeat = 30
							}
						}
						if check {
							scheduleBlock(c, "heartbeat-when", func() {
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
									el.Width(140)
									if selChanged {
										fmt.Sscanf(value, "%d", &d.heartbeat)
									}
								})
							})
						}
					})
					if d.problem != "" {
						ui.Text(c.Key("err"), d.problem).FontSize(14).TextColor(pal.Danger)
					}
				})
			})
			kit.DialogFooter(c, func() {
				if d.expectedRevision > 0 && changed {
					ui.Text(c.Key("unsaved"), i18n.T(c, "tasks_charter_unsaved")).FontSize(14).TextColor(pal.Description()).Grow(1).Shrink(1).MinWidth(0).SingleLine()
				} else {
					ui.Box(c.Key("gap")).Grow(1)
				}
				kit.Secondary(c.Key("cancel"), i18n.T(c, "tasks_charter_cancel")).Disabled(d.busy).OnClick(closeDialog)
				kit.PrimaryBusy(c.Key("save"), i18n.T(c, "tasks_charter_save"), saveDisabled, d.busy).OnClick(save)
			})
		})
	}, kit.DialogOptions{Close: closeDialog})
	if !open {
		closeDialog()
	}
}
