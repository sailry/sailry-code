package desktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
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
	lead             string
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
	tab              int    // charterGeneral, charterAutomation or charterSources
	sourcesRead      bool   // source accounts were refreshed for this opening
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

// renderWeekdayToggles is a week of day cells inside a unified inset track.
func renderWeekdayToggles(c *ui.Context, key string, days *[7]bool, disabled bool, onChange func()) {
	p := theme.Of(c)
	ui.Row(c.Key(key)).FillWidth().Padding(3).Gap(3).Radius(p.RadiusLg).
		Background(p.Surface).Border(1, p.Border).AlignItems(ui.Center).Children(func() {
		for day := 1; day <= 7; day++ {
			idx := day - 1
			scheduleChip(c, fmt.Sprintf("day-%d", day), weekdayShortLabel(c, day), days[idx], disabled, func() {
				days[idx] = !days[idx]
				if onChange != nil {
					onChange()
				}
			}).Grow(1).Basis(0).MinWidth(0)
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
	f.tab, f.sourcesRead = charterSettings, false
	if s.CharterDialog.advanced {
		f.tab = charterSources
	}
	defer func() { f.initial = charterDraftKey(f.draft()) }()

	if s.CharterDialog.project != (protocol.ProjectID{}) {
		for _, c := range s.Charters {
			if c.Project == s.CharterDialog.project {
				f.editing = true
				f.projectKey = c.Project.String()
				f.expectedRevision = c.Revision
				f.lead = c.Lead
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
	f.lead = service.LeadBot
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
		Project: pid, Lead: f.lead, Goal: strings.TrimSpace(f.goal), Autonomy: f.autonomy,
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

// Project settings' tabs. Sources exist only for a saved project.
const (
	charterSettings = iota
	charterSources
)

// renderCharterDialog is project settings: a compact auto-height modal with
// Settings (autonomy, brief, checks, wake budget, optional goal) and Sources.
func renderCharterDialog(c *ui.Context, s screen, a screenActions) {
	f := charterUIOf(c)
	f.syncRequest(s)
	if !f.open {
		sourcesUIOf(c).close()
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
	}
	var health service.Health
	for _, ch := range s.Charters {
		if ch.Project == pid {
			health = ch.Health
		}
	}
	tabs := []string{i18n.T(c, "assistant_charter_tab_settings")}
	if f.editing {
		tabs = append(tabs, i18n.T(c, "assistant_charter_tab_sources"))
	}
	f.tab = min(f.tab, len(tabs)-1)
	sourceForm := f.tab == charterSources && sourcesUIOf(c).sourceFormOpen()
	if f.tab == charterSources && !f.sourcesRead && a.RefreshSourceAccounts != nil {
		f.sourcesRead = true
		a.RefreshSourceAccounts()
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
	width := min(w-40-2*taskDialogInset, c.Theme().Space(150))
	maxHeight := min(h-64, c.Theme().Space(150))
	open := true
	panel := kit.Dialog(c.Key("charter-dialog"), &open, func() {
		frame := ui.Column(c.Key("frame")).Width(width).MaxHeight(maxHeight).Shrink(1).MinHeight(0).Gap(m.inset)
		frame.OnShortcut(ui.Cmd, ui.KeyEnter, func() {
			if !sourceForm {
				submit()
			}
		})
		frame.Children(func() {
			ui.Column(c.Key("header")).FillWidth().Shrink(0).Gap(m.item).Padding(0, 0, m.item, 0).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				ui.Row(c.Key("head")).FillWidth().Shrink(0).MinHeight(m.control).AlignItems(ui.Center).
					Padding(0, taskDialogClear-taskDialogInset+m.item, 0, 0).Gap(m.item).Children(func() {
					title, sub := heading, ""
					if f.editing && projectLabel != "" {
						title, sub = projectLabel, heading
					}
					ui.Column(c.Key("names")).Shrink(1).MinWidth(0).Gap(kit.TitleGap).Children(func() {
						ui.Text(c.Key("title"), title).FontSize(m.heading).TextColor(p.PopoverForeground).SingleLine().Ellipsis("…").MinWidth(0)
						if sub != "" {
							ui.Text(c.Key("sub"), sub).FontSize(kit.CaptionFont).TextColor(p.Description()).SingleLine()
						}
					})
					if f.editing && health != "" && health != service.HealthUnknown {
						inspectorPill(c, "health", healthLabel(c, health), healthTone(p, health))
					}
				})
				if len(tabs) > 1 {
					ui.Row(c.Key("tab-row")).Shrink(0).Children(func() {
						kit.Segmented(c.Key("tabs"), "charter-tabs", &f.tab, tabs, kit.SegmentedProps{}).Label(heading).Shrink(0)
					})
				}
			})
			ui.Scroll(c.Key("body")).FillWidth().Shrink(1).MinHeight(0).Children(func() {
				ui.Column(c.Key("fields")).FillWidth().PaddingEnd(m.item).Gap(m.inset).Children(func() {
					switch f.tab {
					case charterSettings:
						renderCharterSettings(c, s, f, locked, pid)
					case charterSources:
						renderSourcesPane(c, s, a, pid)
					}
				})
			})
			ui.Row(c.Key("actions")).FillWidth().Shrink(0).Gap(m.item).Padding(m.item, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).AlignItems(ui.Center).Children(func() {
				switch {
				case f.problem != "":
					ui.Text(c.Key("problem"), f.problem).FontSize(kit.CaptionFont).TextColor(p.Danger).Grow(1).Shrink(1).MinWidth(0).MaxLines(2)
				case f.editing && changed:
					ui.Text(c.Key("unsaved"), i18n.T(c, "assistant_charter_unsaved")).FontSize(kit.CaptionFont).TextColor(p.Description()).Grow(1).Shrink(1).MinWidth(0).SingleLine()
				default:
					ui.Box(c.Key("gap")).Grow(1)
				}
				if sourceForm {
					renderSourceFormActions(c, sourcesUIOf(c))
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

// renderCharterSettings puts autonomy, brief, check and daily wake limit into
// one unified settings card, with an optional compact project goal below.
func renderCharterSettings(c *ui.Context, s screen, f *charterDialogState, locked bool, pid protocol.ProjectID) {
	p := theme.Of(c)
	brief := len(selectedWeekdays(f.briefDays)) > 0
	check := f.heartbeat > 0
	kit.Card(c, func() {
		autonomyOptions := []kit.SelectOption{
			{Value: string(service.AutonomyPropose), Label: autonomyLabel(c, service.AutonomyPropose)},
			{Value: string(service.AutonomyAct), Label: autonomyLabel(c, service.AutonomyAct)},
		}
		autonomyVal := string(f.autonomy)
		if autonomyVal != string(service.AutonomyAct) {
			autonomyVal = string(service.AutonomyPropose)
		}
		kit.WideRow(c, "autonomy", i18n.T(c, "assistant_charter_autonomy"), i18n.T(c, "assistant_autonomy_"+autonomyVal+"_hint"), func() {
			el, changed := kit.SelectField(c.Key("autonomy-dd"), "assistant-charter-autonomy", &autonomyVal, kit.SelectProps{
				Label: i18n.T(c, "assistant_charter_autonomy"), Options: autonomyOptions, Disabled: locked,
			})
			el.Width(c.Theme().Space(36))
			if changed {
				f.autonomy = service.Autonomy(autonomyVal)
			}
		})
		if kit.SwitchRow(c, "brief", i18n.T(c, "assistant_charter_brief"), i18n.T(c, "assistant_charter_brief_hint"), &brief) && !locked {
			if brief {
				f.briefDays = [7]bool{true, true, true, true, true, false, false}
			} else {
				f.briefDays = [7]bool{}
			}
		}
		if brief {
			scheduleBlock(c, "brief-when", func() {
				scheduleRow(c, "days", i18n.T(c, "assistant_schedule_days"), func() {
					renderWeekdayToggles(c, "brief-days", &f.briefDays, locked, func() { f.problem = "" })
				})
				scheduleRow(c, "time", i18n.T(c, "assistant_schedule_time"), func() {
					renderScheduleTime(c, "brief-at", &f.briefHour, &f.briefMinute, locked)
					renderScheduleTimezone(c, "brief-tz", &f.briefTimezone, locked)
				})
				if f.scheduleError != "" {
					ui.Text(c.Key("schedule-error"), f.scheduleError).FillWidth().FontSize(kit.CaptionFont).TextColor(p.Danger)
				}
			})
		}
		if kit.SwitchRow(c, "heartbeat", i18n.T(c, "assistant_charter_heartbeat"), i18n.T(c, "assistant_charter_heartbeat_hint"), &check) && !locked {
			f.heartbeat = 0
			if check {
				f.heartbeat = 30
			}
		}
		if check {
			scheduleBlock(c, "heartbeat-when", func() {
				scheduleRow(c, "interval", i18n.T(c, "assistant_schedule_interval"), func() {
					intervals := []int{15, 30, 60, 120}
					if !slices.Contains(intervals, f.heartbeat) {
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
					el.Width(c.Theme().Space(32))
					if changed {
						fmt.Sscanf(value, "%d", &f.heartbeat)
					}
				})
			})
		}
		kit.WideRow(c, "wake-budget", i18n.T(c, "assistant_charter_wake_budget"), i18n.T(c, "assistant_charter_wake_usage", "used", fmt.Sprint(s.WakeUsage[pid]), "limit", fmt.Sprint(f.wakeLimit())), func() {
			limits := []int{6, 12, 24, 48}
			cur := f.wakeLimit()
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
			el.Width(c.Theme().Space(32))
			if changed {
				fmt.Sscanf(value, "%d", &f.dailyWakeLimit)
			}
		})
	})
	taskStackField(c, "goal", i18n.T(c, "assistant_charter_goal"), func() {
		ui.TextArea(c.Key("goal-input"), &f.goal).Label(i18n.T(c, "assistant_charter_goal")).
			Placeholder(i18n.T(c, "assistant_charter_goal_placeholder")).
			FillWidth().Shrink(0).MinHeight(c.Theme().Space(18)).MaxHeight(c.Theme().Space(32)).Disabled(locked)
	})
}

func (f *charterDialogState) wakeLimit() int {
	if f.dailyWakeLimit <= 0 {
		return service.DefaultProjectDailyWakeLimit
	}
	return f.dailyWakeLimit
}
