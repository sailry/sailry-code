package desktop

import (
	"fmt"
	"slices"
	"strings"
	"time"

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
	lead, savedLead  string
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
	section          settingsSection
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
	if s.CharterDialog.seq == 0 || s.CharterDialog.seq == f.lastSeq {
		return
	}
	f.lastSeq = s.CharterDialog.seq
	f.open = true
	f.busy = false
	f.problem = ""
	f.attempt++
	f.section = s.CharterDialog.section
	if f.section == "" {
		f.section = settingsBasics
	}
	defer func() { f.initial = charterDraftKey(f.draft()) }()

	if s.CharterDialog.project != (protocol.ProjectID{}) {
		for _, c := range s.Charters {
			if c.Project == s.CharterDialog.project {
				f.editing = true
				f.projectKey = c.Project.String()
				f.expectedRevision = c.Revision
				f.lead, f.savedLead = c.Lead, c.Lead
				f.goal = c.Goal
				f.autonomy = c.Autonomy
				if f.autonomy == "" {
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
	f.lead = service.LeadBot
	f.savedLead = ""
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

// charterLeadNewBot is the lead picker's last entry, which opens the Bot
// editor instead of choosing a lead.
const charterLeadNewBot = "\x00new-bot"

// charterLeadSelectOptions lists the Bots, the built-in one first. A legacy
// team or role lead stays listed while it is the saved lead, since Node
// accepts it only unchanged.
func charterLeadSelectOptions(c *ui.Context, s screen, current string) []kit.SelectOption {
	options := []kit.SelectOption{{Value: service.LeadBot, Label: i18n.T(c, assistantBotNameKey)}}
	for _, r := range s.Recipients {
		switch {
		case r.Key == sailry && r.nameKey == "":
			options[0].Label = r.Name
		case r.Group == botRecipientKind:
			options = append(options, kit.SelectOption{Value: r.Key, Label: r.displayName(c)})
		case r.Key == current && (r.Group == "team" || r.Group == "role"):
			options = append(options, kit.SelectOption{Value: r.Key, Label: r.displayName(c)})
		}
	}
	return append(options, kit.SelectOption{Value: charterLeadNewBot, Label: i18n.T(c, "assistant_bot_new_option")})
}

// settingsSection is one section of the project settings dialog.
type settingsSection string

const (
	settingsBasics   settingsSection = "basics"
	settingsLead     settingsSection = "lead"
	settingsSchedule settingsSection = "schedule"
	settingsSources  settingsSection = "sources"
	settingsExecute  settingsSection = "execute"
)

var settingsSections = []settingsSection{settingsBasics, settingsLead, settingsSchedule, settingsSources, settingsExecute}

// charterDraft is what Save writes; the dialog compares it with the one it
// opened with, so Save stays off until something changed.
func (f *charterDialogState) draft() service.Charter {
	pid, _ := protocol.ParseProjectID(strings.TrimSpace(f.projectKey))
	return service.Charter{
		Project: pid, Lead: strings.TrimSpace(f.lead), Goal: strings.TrimSpace(f.goal), Autonomy: f.autonomy,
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
	heading := i18n.T(c, "assistant_project_lead_setup")
	if f.editing {
		heading = i18n.T(c, "assistant_project_settings")
	}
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
		}
	}
	submit := func() {
		if locked || (f.editing && !changed) || a.SaveCharter == nil {
			return
		}
		draft := f.draft()
		if draft.Project == (protocol.ProjectID{}) {
			f.problem, f.section = i18n.T(c, "assistant_charter_project_required"), settingsBasics
			return
		}
		if !service.ValidLead(draft.Lead) {
			f.problem, f.section = i18n.T(c, "assistant_charter_lead_required"), settingsLead
			return
		}
		f.busy, f.problem = true, ""
		attempt := f.attempt
		a.SaveCharter(draft, f.expectedRevision, func(err error) {
			if f.attempt != attempt {
				return
			}
			f.busy = false
			if err != nil {
				f.problem = err.Error()
				return
			}
			tasks.finish(c, nil, i18n.T(c, "assistant_charter_saved"))
			f.close()
			sourcesUIOf(c).close()
		})
	}

	w, h := c.Size()
	width := min(w-40-2*taskDialogInset, c.Theme().Space(180))
	height := min(h-64, c.Theme().Space(150))
	open := true
	panel := kit.Dialog(c.Key("charter-dialog"), &open, func() {
		frame := ui.Column(c.Key("frame")).Width(width).Height(height).Shrink(1).MinHeight(0).Gap(m.section)
		frame.OnShortcut(ui.Cmd, ui.KeyEnter, func() {
			if src := sourcesUIOf(c); f.section == settingsSources && f.editing && src.sourceFormOpen() {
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
			ui.Row(c.Key("body")).FillWidth().Grow(1).MinHeight(0).Gap(m.section).AlignItems(ui.Start).Children(func() {
				ui.Column(c.Key("sections")).Width(c.Theme().Space(36)).Shrink(0).Gap(m.hair).Children(func() {
					for _, sec := range settingsSections {
						sec := sec
						label := i18n.T(c, "assistant_settings_"+string(sec))
						on := f.section == sec
						b := kit.Ghost(c.Key(string(sec)), label, on).AccessSelected(on).FillWidth().Justify(ui.Start).
							Height(m.control).PaddingX(m.item).FocusRingColor(p.Ring).OnClick(func() {
							prev := f.section
							f.section = sec
							if prev != settingsSources && sec == settingsSources && a.RefreshSourceAccounts != nil {
								a.RefreshSourceAccounts()
							}
						})
						ink := p.MutedForeground
						if on || b.Hovered() {
							ink = p.Foreground
						}
						b.Children(func() {
							ui.Text(c, label).FontSize(kit.RowFont).TextColor(ink).SingleLine()
						})
					}
				})
				ui.Scroll(c.Key("pane")).Grow(1).Shrink(1).FillHeight().MinWidth(0).MinHeight(0).Children(func() {
					ui.Column(c.Key(string(f.section))).FillWidth().Gap(m.inset).PaddingEnd(m.item).Children(func() {
						switch f.section {
						case settingsLead:
							renderSettingsLead(c, s, a, f, locked)
						case settingsSchedule:
							renderSettingsSchedule(c, s, f, locked, pid)
						case settingsSources:
							if !f.editing || pid == (protocol.ProjectID{}) {
								ui.Text(c.Key("later"), i18n.T(c, "assistant_settings_sources_later")).FontSize(kit.RowFont).TextColor(p.Description())
							} else {
								renderSourcesPane(c, s, a, pid)
							}
						case settingsExecute:
							renderSettingsExecute(c, s, f, locked)
						default:
							renderSettingsBasics(c, s, f, locked)
						}
					})
				})
			})
			ui.Row(c.Key("actions")).FillWidth().Shrink(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
				if f.problem != "" {
					ui.Text(c.Key("problem"), f.problem).FontSize(kit.RowFont).TextColor(p.Danger).Grow(1).Shrink(1).MinWidth(0).MaxLines(2)
				} else {
					ui.Box(c.Key("gap")).Grow(1)
				}
				if src := sourcesUIOf(c); f.section == settingsSources && f.editing && src.sourceFormOpen() {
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

func renderSettingsBasics(c *ui.Context, s screen, f *charterDialogState, locked bool) {
	taskStackField(c, "project", i18n.T(c, "assistant_project"), func() {
		el, changed := kit.SelectField(c.Key("project-dd"), "assistant-charter-project", &f.projectKey, kit.SelectProps{
			Label:       i18n.T(c, "assistant_project"),
			Placeholder: i18n.T(c, "assistant_charter_choose_project"),
			Options:     charterProjectSelectOptions(s, f.editing),
			Disabled:    locked || f.editing,
		})
		el.FillWidth()
		if changed {
			f.problem = ""
		}
	})
	taskStackField(c, "goal", i18n.T(c, "assistant_charter_goal"), func() {
		taskTextArea(c, "goal-input", &f.goal, i18n.T(c, "assistant_charter_goal"), i18n.T(c, "assistant_charter_goal_placeholder"), locked)
	})
}

func renderSettingsLead(c *ui.Context, s screen, a screenActions, f *charterDialogState, locked bool) {
	p, m := theme.Of(c), metricsOf(c)
	taskStackField(c, "lead", i18n.T(c, "assistant_charter_lead"), func() {
		ui.Row(c.Key("lead-row")).FillWidth().Gap(m.item).AlignItems(ui.Center).Children(func() {
			previousLead := f.lead
			el, changed := kit.SelectField(c.Key("lead-dd"), "assistant-charter-lead", &f.lead, kit.SelectProps{
				Label:       i18n.T(c, "assistant_charter_lead"),
				Placeholder: i18n.T(c, "assistant_charter_choose_lead"),
				Options:     charterLeadSelectOptions(c, s, f.savedLead),
				Disabled:    locked,
			})
			el.Grow(1).MinWidth(0)
			if changed && f.lead == charterLeadNewBot {
				f.lead = previousLead
				if a.OpenBotDialog != nil {
					a.OpenBotDialog("")
				}
			}
			if changed {
				f.problem = ""
			}
			if id, ok := service.LeadBotID(f.lead); ok && a.OpenBotDialog != nil {
				label := i18n.T(c, "assistant_bot_settings")
				kit.IconButton(c.Key("edit-bot"), icons.Settings2, label, m.control, false).Disabled(locked).
					OnClick(func() { a.OpenBotDialog(id) })
			}
		})
		ui.Text(c.Key("hint"), i18n.T(c, "assistant_charter_lead_hint")).FontSize(kit.RowFont).TextColor(p.Description())
	})
	taskStackField(c, "autonomy", i18n.T(c, "assistant_charter_autonomy"), func() {
		for _, choice := range []service.Autonomy{service.AutonomyObserve, service.AutonomyPropose, service.AutonomyAct} {
			choice := choice
			on := f.autonomy == choice
			title := autonomyLabel(c, choice)
			row := kit.Ghost(c.Key(string(choice)), title, on).AccessSelected(on).FillWidth().Justify(ui.Start).
				Padding(m.item, m.cardInset).FocusRingColor(p.Ring).Disabled(locked).OnClick(func() { f.autonomy = choice })
			row.Children(func() {
				ui.Column(c.Key("text")).Grow(1).Shrink(1).MinWidth(0).Gap(kit.TitleGap).Children(func() {
					ui.Text(c.Key("title"), title).FontSize(kit.RowFont).TextColor(p.Foreground).SingleLine()
					ui.Text(c.Key("desc"), i18n.T(c, "assistant_autonomy_"+string(choice)+"_hint")).FontSize(kit.RowFont).TextColor(p.Description())
				})
			})
		}
		if f.autonomy == service.AutonomyAct {
			pid, _ := protocol.ParseProjectID(strings.TrimSpace(f.projectKey))
			nowMs := s.StandingGrantsNowMs
			if nowMs == 0 {
				nowMs = time.Now().UnixMilli()
			}
			renderCharterStandingGrantStatus(c, matchingStandingDispatchGrants(s.StandingGrants, pid, nowMs))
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
		advanced := ui.Local(c.Root(), "charter-advanced", func() bool { return false })
		parts := ui.CollapsibleBase(c, advanced)
		parts.Trigger.Label(i18n.T(c, "assistant_charter_advanced")).Gap(m.tight).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).TextColor(p.MutedForeground).Children(func() {
			ui.Icon(c, icons.ChevronDown).FontSize(m.caption).Rotate(-90 * (1 - parts.Progress()))
			ui.Text(c, i18n.T(c, "assistant_charter_advanced")).FontSize(kit.RowFont)
		})
		parts.Panel(func() {
			ui.TextInput(c.Key("brief-tz"), &f.briefTimezone).Label(i18n.T(c, "assistant_digest_timezone")).
				Placeholder(i18n.T(c, "assistant_digest_timezone_placeholder")).FillWidth().Disabled(locked)
		})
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

// renderSettingsExecute is the project's default executor model: dispatched
// work whose team or role has no model of its own runs on it.
func renderSettingsExecute(c *ui.Context, s screen, f *charterDialogState, locked bool) {
	p := theme.Of(c)
	taskStackField(c, "executor", i18n.T(c, "assistant_charter_executor_model"), func() {
		var models []kit.ModelOption
		if s.ModelOptions != nil {
			for _, o := range s.ModelOptions() {
				o.Efforts, o.DefaultEffort = nil, ""
				models = append(models, o)
			}
		}
		chosen := ""
		if f.executorModel != nil {
			chosen = f.executorModel.Provider.String() + "/" + f.executorModel.Model
		}
		label := i18n.T(c, "assistant_charter_executor_model")
		kit.ModelSelect(c.Key("model"), kit.ModelSelectProps{
			Label: label, None: i18n.T(c, "assistant_charter_executor_follow"), Models: models, Model: chosen, Disabled: locked,
			OnChange: func(id, _ string) {
				f.executorModel = nil
				provider, model, ok := strings.Cut(id, "/")
				if !ok || model == "" {
					return
				}
				chosen := &protocol.RoleModel{Model: model}
				if chosen.Provider.UnmarshalText([]byte(provider)) != nil {
					return
				}
				f.executorModel = chosen
			},
		}).FillWidth()
		ui.Text(c.Key("hint"), i18n.T(c, "assistant_charter_executor_hint")).FontSize(kit.RowFont).TextColor(p.Description())
	})
}

func renderCharterStandingGrantStatus(c *ui.Context, grants []protocol.StandingApproval) {
	p, m := theme.Of(c), metricsOf(c)
	if len(grants) > 0 {
		ui.Column(c.Key("standing-grant-status")).FillWidth().Padding(m.item, m.cardInset).Gap(kit.TitleGap).
			Radius(p.Radius).Background(subtleSurfaceFill(p)).Border(1, p.Border).Children(func() {
			ui.Row(c.Key("head")).FillWidth().AlignItems(ui.Center).Children(func() {
				kit.Badge(c.Key("status"), i18n.T(c, "assistant_charter_grant_active"), kit.Positive)
			})
			kit.Tags(c.Key("detail"), standingGrantSummaryTags(c, grants[0], len(grants)-1)...)
		})
		return
	}
	ui.Column(c.Key("standing-grant-status")).FillWidth().Padding(m.item, m.cardInset).Gap(kit.TitleGap).
		Radius(p.Radius).Background(subtleSurfaceFill(p)).Border(1, p.Border).Children(func() {
		ui.Row(c.Key("head")).FillWidth().AlignItems(ui.Center).Children(func() {
			kit.Badge(c.Key("status"), i18n.T(c, "assistant_charter_grant_inactive"), kit.Caution)
		})
		ui.Text(c.Key("detail"), i18n.T(c, "assistant_charter_grant_hint")).FillWidth().FontSize(kit.RowFont).TextColor(p.MutedForeground)
	})
}
