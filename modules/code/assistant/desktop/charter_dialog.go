package desktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type charterDialogState struct {
	open             bool
	editing          bool
	lastSeq          uint64
	lastLifetime     uint64
	lastHost         protocol.NodeID
	projectKey       string
	expectedRevision uint64
	goal             string
	autonomy         service.Autonomy
	briefDays        [7]bool // index 0 = Mon (1) .. 6 = Sun (7)
	briefHour        int
	briefMinute      int
	briefTimezone    string
	scheduleError    string
	heartbeat        int
	dailyWakeLimit   int
	executorModel    *protocol.RoleModel
	advanced         bool
	initial          string // the draft the dialog opened with
	busy             bool
	problem          string
	attempt          int
}

type charterUIKey struct{}

func charterUIOf(c *ui.Context) *charterDialogState {
	return ui.Local(c.Root(), charterUIKey{}, func() charterDialogState { return charterDialogState{} })
}

func (f *charterDialogState) close() {
	f.open = false
	f.busy = false
	f.problem = ""
	f.attempt++
}

func selectedWeekdays(days [7]bool) []int {
	var out []int
	for i, on := range days {
		if on {
			out = append(out, i+1)
		}
	}
	return out
}

func weekdaysArray(days []int) [7]bool {
	var out [7]bool
	for _, d := range days {
		if d >= 1 && d <= 7 {
			out[d-1] = true
		}
	}
	return out
}

func renderWeekdayToggles(c *ui.Context, key string, days *[7]bool, disabled bool, onChange func()) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key(key)).FillWidth().Wrap().Gap(m.tight).AlignItems(ui.Center).Children(func() {
		for day := 1; day <= 7; day++ {
			idx := day - 1
			selected := days[idx]
			label := weekdayShortLabel(c, day)
			btn := kit.Ghost(c.Key(fmt.Sprintf("day-%d", day)), label, selected).AccessSelected(selected).
				Height(m.control + m.hair).PaddingX(m.item + m.tight).Radius(p.Radius).
				AlignItems(ui.Center).FocusRingColor(p.Ring).Disabled(disabled).OnClick(func() {
				days[idx] = !days[idx]
				if onChange != nil {
					onChange()
				}
			})
			ink := p.MutedForeground
			if selected || btn.Hovered() {
				ink = p.Foreground
			}
			btn.Children(func() {
				ui.Text(c, label).FontSize(kit.RowFont).TextColor(ink).SingleLine()
			})
		}
	})
}

func (f *charterDialogState) syncRequest(s screen) {
	if s.Host != f.lastHost {
		f.lastHost = s.Host
		if f.open {
			f.close()
		}
	}
	if s.PageLifetime != f.lastLifetime {
		f.lastLifetime = s.PageLifetime
		if f.busy {
			f.busy = false
			f.attempt++
		}
	}
	if s.CharterDialog.seq == 0 || s.CharterDialog.refreshing {
		if f.open {
			f.close()
		}
		return
	}
	if s.CharterDialog.seq == f.lastSeq {
		return
	}
	f.lastSeq = s.CharterDialog.seq
	f.open = true
	f.busy = false
	f.problem = ""
	f.attempt++
	f.advanced = s.CharterDialog.advanced
	defer func() { f.initial = charterDraftKey(f.draft()) }()

	if s.CharterDialog.project != (protocol.ProjectID{}) {
		for _, c := range s.Charters {
			if c.Project == s.CharterDialog.project {
				f.editing = true
				f.projectKey = c.Project.String()
				f.expectedRevision = c.Revision
				f.goal = c.Goal
				f.autonomy = c.Autonomy
				if f.autonomy != service.AutonomyAct {
					f.autonomy = service.AutonomyPropose
				}
				f.loadBrief(c.Brief)
				f.scheduleError = c.ScheduleError
				f.heartbeat = c.Heartbeat
				f.dailyWakeLimit = c.EffectiveDailyWakeLimit()
				f.executorModel = c.ExecutorModel
				return
			}
		}
	}

	// Create new charter: preserve requested project if provided, else default
	// to the first unchartered project on this Node.
	f.editing = false
	f.expectedRevision = 0
	f.projectKey = ""
	f.scheduleError = ""
	if s.CharterDialog.project != (protocol.ProjectID{}) {
		f.projectKey = s.CharterDialog.project.String()
	} else {
		chartered := make(map[string]bool, len(s.Charters))
		for _, c := range s.Charters {
			chartered[c.Project.String()] = true
		}
		for _, proj := range s.AvailableProjects {
			if !chartered[proj.Key] {
				f.projectKey = proj.Key
				break
			}
		}
	}
	f.goal = ""
	f.autonomy = service.AutonomyPropose
	f.briefDays = [7]bool{true, true, true, true, true, false, false}
	f.briefHour = 9
	f.briefMinute = 0
	f.briefTimezone = localIANATimezone()
	f.heartbeat = 0
	f.dailyWakeLimit = service.DefaultProjectDailyWakeLimit
	f.executorModel = nil
}

func (f *charterDialogState) loadBrief(b service.BriefSchedule) {
	f.briefTimezone = b.Timezone
	if b.Enabled {
		f.briefDays = weekdaysArray(b.Weekdays)
	} else {
		f.briefDays = [7]bool{}
	}
	if b.Enabled || b.Hour > 0 || b.Minute > 0 {
		f.briefHour = b.Hour
		f.briefMinute = b.Minute
	} else {
		f.briefHour = 9
		f.briefMinute = 0
	}
}

func (f *charterDialogState) buildBrief() service.BriefSchedule {
	days := selectedWeekdays(f.briefDays)
	return service.BriefSchedule{
		Enabled:  len(days) > 0,
		Weekdays: days,
		Hour:     f.briefHour,
		Minute:   f.briefMinute,
		Timezone: strings.TrimSpace(f.briefTimezone),
	}
}

func charterProjectSelectOptions(s screen, editing bool) []kit.SelectOption {
	chartered := make(map[string]bool, len(s.Charters))
	for _, ch := range s.Charters {
		chartered[ch.Project.String()] = true
	}
	var options []kit.SelectOption
	for _, proj := range s.AvailableProjects {
		if !editing && chartered[proj.Key] {
			continue
		}
		options = append(options, kit.SelectOption{
			Value: proj.Key,
			Label: proj.Name,
		})
	}
	return options
}

// charterDraft is what Save writes; the dialog compares it with the one it
// opened with, so Save stays off until something changed.
func (f *charterDialogState) draft() service.Charter {
	pid, _ := protocol.ParseProjectID(strings.TrimSpace(f.projectKey))
	return service.Charter{
		Project: pid, Lead: service.LeadBot, Goal: strings.TrimSpace(f.goal), Autonomy: f.autonomy,
		Brief: f.buildBrief(), Heartbeat: f.heartbeat, DailyWakeLimit: f.dailyWakeLimit, ExecutorModel: f.executorModel,
	}
}

func charterDraftKey(c service.Charter) string {
	model := ""
	if c.ExecutorModel != nil {
		model = c.ExecutorModel.Provider.String() + "/" + c.ExecutorModel.Model
	}
	return fmt.Sprint(c.Project, c.Lead, c.Goal, c.Autonomy, c.Brief.Enabled, c.Brief.Weekdays, c.Brief.Hour, c.Brief.Minute,
		c.Brief.Timezone, c.Heartbeat, c.DailyWakeLimit, model)
}

// briefTimeSelectOptions are the brief's times in 30 minute steps.
func briefTimeSelectOptions() []kit.SelectOption {
	out := make([]kit.SelectOption, 0, 48)
	for h := 0; h < 24; h++ {
		for _, mm := range []int{0, 30} {
			v := fmt.Sprintf("%02d:%02d", h, mm)
			out = append(out, kit.SelectOption{Value: v, Label: v})
		}
	}
	return out
}

// renderCharterDialog is project settings: a section list on the left and
// the chosen section's settings on the right, saved together. External
// sources save on their own, so they work once the project has a lead.
func renderCharterDialog(c *ui.Context, s screen, a screenActions) {
	f := charterUIOf(c)
	f.syncRequest(s)
	if !f.open {
		return
	}
	p, m := theme.Of(c), metricsOf(c)
	tasks := taskUIOf(c)
	heading := i18n.T(c, "assistant_project_settings")
	locked := f.busy || !s.CanWrite
	changed := charterDraftKey(f.draft()) != f.initial
	saveDisabled := locked || (f.editing && !changed) || f.projectKey == ""
	pid, _ := protocol.ParseProjectID(strings.TrimSpace(f.projectKey))
	projectLabel := ""
	if pid != (protocol.ProjectID{}) {
		key := pid.String()
		for _, proj := range s.AvailableProjects {
			if proj.Key == key {
				projectLabel = proj.Name
				break
			}
		}
		if projectLabel == "" && s.SelectedProject == pid {
			projectLabel = s.ProjectName
		}
	}

	cancel := func() {
		if !f.busy {
			f.close()
			sourcesUIOf(c).close()
			if a.CloseCharterDialog != nil {
				a.CloseCharterDialog(s.CharterDialog.seq)
			}
		}
	}
	submit := func() {
		if locked || (f.editing && !changed) || a.SaveCharter == nil {
			return
		}
		draft := f.draft()
		if draft.Project == (protocol.ProjectID{}) {
			f.problem = i18n.T(c, "assistant_charter_project_required")
			return
		}
		f.busy, f.problem = true, ""
		attempt := f.attempt
		a.SaveCharter(s.Host, draft, f.expectedRevision, func(err error) {
			if f.attempt != attempt {
				return
			}
			f.busy = false
			if err != nil {
				f.problem = err.Error()
				return
			}
			tasks.finish(c, nil, i18n.T(c, "assistant_charter_saved"))
			cancel()
		})
	}

	w, h := c.Size()
	width := min(w-40-2*taskDialogInset, c.Theme().Space(180))
	height := min(h-64, c.Theme().Space(150))
	open := true
	panel := kit.Dialog(c.Key("charter-dialog"), &open, func() {
		frame := ui.Column(c.Key("frame")).Width(width).Height(height).Shrink(1).MinHeight(0).Gap(m.section)
		frame.OnShortcut(ui.Cmd, ui.KeyEnter, func() {
			if src := sourcesUIOf(c); f.advanced && f.editing && src.sourceFormOpen() {
				return
			}
			submit()
		})
		frame.Children(func() {
			ui.Row(c.Key("head")).FillWidth().Shrink(0).MinHeight(m.control).AlignItems(ui.Center).
				Padding(0, taskDialogClear-taskDialogInset+m.item, 0, 0).Gap(m.item).Children(func() {
				ui.Text(c.Key("title"), heading).FontSize(m.heading).TextColor(p.PopoverForeground).
					SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				if f.editing && projectLabel != "" {
					kit.Tags(c.Key("project"), projectLabel).Shrink(0)
				}
			})
			ui.Scroll(c.Key("body")).FillWidth().Grow(1).MinHeight(0).Children(func() {
				ui.Column(c.Key("fields")).FillWidth().PaddingEnd(m.item).Gap(m.inset).Children(func() {
					renderAutonomy(c, f, locked)
					taskStackField(c, "goal", i18n.T(c, "assistant_charter_goal"), func() {
						taskTextArea(c, "goal-input", &f.goal, i18n.T(c, "assistant_charter_goal"), i18n.T(c, "assistant_charter_goal_placeholder"), locked)
					})
					parts := ui.CollapsibleBase(c, &f.advanced)
					parts.Trigger.Label(i18n.T(c, "assistant_charter_advanced")).Gap(m.tight).AlignItems(ui.Center).Cursor(ui.CursorPointer).Children(func() {
						ui.Icon(c, icons.ChevronDown).FontSize(m.caption).Rotate(-90 * (1 - parts.Progress()))
						ui.Text(c, i18n.T(c, "assistant_charter_advanced")).FontSize(kit.RowFont)
					})
					if parts.Trigger.Changed() && f.advanced && a.RefreshSourceAccounts != nil {
						a.RefreshSourceAccounts()
					}
					parts.Panel(func() {
						ui.Column(c.Key("advanced-fields")).FillWidth().Gap(m.inset).Children(func() {
							renderSettingsSchedule(c, s, f, locked, pid)
							if f.editing {
								renderSourcesPane(c, s, a, pid)
							}
						})
					})
				})
			})
			ui.Row(c.Key("actions")).FillWidth().Shrink(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
				if f.problem != "" {
					ui.Text(c.Key("problem"), f.problem).FontSize(kit.RowFont).TextColor(p.Danger).Grow(1).Shrink(1).MinWidth(0).MaxLines(2)
				} else {
					ui.Box(c.Key("gap")).Grow(1)
				}
				if src := sourcesUIOf(c); f.advanced && f.editing && src.sourceFormOpen() {
					renderSourceFormActions(c, src)
					return
				}
				kit.Secondary(c.Key("cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(f.busy).OnClick(cancel)
				kit.PrimaryBusy(c.Key("save"), i18n.T(c, "assistant_task_save"), saveDisabled, f.busy).OnClick(submit)
			})
		})
	})
	panel.Label(heading)
	if !open {
		cancel()
	}
}

func renderAutonomy(c *ui.Context, f *charterDialogState, locked bool) {
	p, m := theme.Of(c), metricsOf(c)
	taskStackField(c, "autonomy", i18n.T(c, "assistant_charter_autonomy"), func() {
		for _, choice := range []service.Autonomy{service.AutonomyPropose, service.AutonomyAct} {
			choice := choice
			on := f.autonomy == choice
			title := autonomyLabel(c, choice)
			row := kit.Ghost(c.Key(string(choice)), title, on).Role(ui.RoleRadio).AccessSelected(on).FillWidth().Justify(ui.Start).
				Padding(m.item, m.cardInset).FocusRingColor(p.Ring).Disabled(locked).OnClick(func() { f.autonomy = choice })
			row.Children(func() {
				ui.Column(c.Key("text")).Grow(1).Shrink(1).MinWidth(0).Gap(kit.TitleGap).Children(func() {
					ui.Text(c.Key("title"), title).FontSize(kit.RowFont).TextColor(p.Foreground).SingleLine()
					ui.Text(c.Key("desc"), i18n.T(c, "assistant_autonomy_"+string(choice)+"_hint")).FontSize(kit.RowFont).TextColor(p.Description())
				})
			})
		}

	})
}

func renderSettingsSchedule(c *ui.Context, s screen, f *charterDialogState, locked bool, pid protocol.ProjectID) {
	p, m := theme.Of(c), metricsOf(c)
	on := len(selectedWeekdays(f.briefDays)) > 0
	kit.Card(c, func() {
		if kit.SwitchRow(c, "brief", i18n.T(c, "assistant_charter_brief"), i18n.T(c, "assistant_charter_brief_hint"), &on) && !locked {
			if on {
				f.briefDays = [7]bool{true, true, true, true, true, false, false}
			} else {
				f.briefDays = [7]bool{}
			}
		}
	})
	if on {
		ui.Row(c.Key("brief-when")).FillWidth().Wrap().Gap(m.item).AlignItems(ui.Center).Children(func() {
			renderWeekdayToggles(c, "brief-days", &f.briefDays, locked, func() { f.problem = "" })
			at := fmt.Sprintf("%02d:%02d", f.briefHour, f.briefMinute)
			el, changed := kit.SelectField(c.Key("brief-at"), "assistant-charter-brief-at", &at, kit.SelectProps{
				Label: i18n.T(c, "assistant_brief_hour"), Options: briefTimeSelectOptions(), Disabled: locked,
			})
			el.MinWidth(c.Theme().Space(24))
			if changed {
				var hh, mm int
				if _, err := fmt.Sscanf(at, "%d:%d", &hh, &mm); err == nil {
					f.briefHour, f.briefMinute = hh, mm
				}
			}
		})
		ui.TextInput(c.Key("brief-tz"), &f.briefTimezone).Label(i18n.T(c, "assistant_digest_timezone")).
			Placeholder(i18n.T(c, "assistant_digest_timezone_placeholder")).FillWidth().Disabled(locked)
	}
	if f.scheduleError != "" {
		ui.Text(c.Key("schedule-error"), f.scheduleError).FillWidth().FontSize(kit.RowFont).TextColor(p.Danger)
	}
	taskStackField(c, "heartbeat", i18n.T(c, "assistant_charter_heartbeat"), func() {
		intervals := []int{0, 15, 30, 60, 120}
		if f.heartbeat > 0 && !slices.Contains(intervals, f.heartbeat) {
			intervals = append(intervals, f.heartbeat)
			slices.Sort(intervals)
		}
		options := make([]kit.SelectOption, len(intervals))
		for i, mins := range intervals {
			options[i] = kit.SelectOption{Value: fmt.Sprint(mins), Label: heartbeatIntervalLabel(c, mins)}
		}
		value := fmt.Sprint(f.heartbeat)
		el, changed := kit.SelectField(c.Key("heartbeat-dd"), "assistant-charter-heartbeat", &value, kit.SelectProps{
			Label: i18n.T(c, "assistant_charter_heartbeat"), Options: options, Disabled: locked,
		})
		el.FillWidth()
		if changed {
			fmt.Sscanf(value, "%d", &f.heartbeat)
		}
		ui.Text(c.Key("hint"), i18n.T(c, "assistant_charter_heartbeat_hint")).FontSize(kit.RowFont).TextColor(p.Description())
	})
	taskStackField(c, "wake-budget", i18n.T(c, "assistant_charter_wake_budget"), func() {
		limits := []int{6, 12, 24, 48}
		cur := f.dailyWakeLimit
		if cur <= 0 {
			cur = service.DefaultProjectDailyWakeLimit
		}
		if !slices.Contains(limits, cur) {
			limits = append(limits, cur)
			slices.Sort(limits)
		}
		options := make([]kit.SelectOption, len(limits))
		for i, n := range limits {
			options[i] = kit.SelectOption{Value: fmt.Sprint(n), Label: i18n.T(c, "assistant_charter_wake_cap", "count", fmt.Sprint(n))}
		}
		value := fmt.Sprint(cur)
		el, changed := kit.SelectField(c.Key("budget-dd"), "assistant-charter-budget", &value, kit.SelectProps{
			Label: i18n.T(c, "assistant_charter_wake_budget"), Options: options, Disabled: locked,
		})
		el.FillWidth()
		if changed {
			fmt.Sscanf(value, "%d", &f.dailyWakeLimit)
		}
		ui.Text(c.Key("usage"), i18n.T(c, "assistant_charter_wake_usage", "used", fmt.Sprint(s.WakeUsage[pid]), "limit", fmt.Sprint(cur))).
			FontSize(kit.RowFont).TextColor(p.Description())
	})
}
