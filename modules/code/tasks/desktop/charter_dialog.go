package desktop

import (
	"cmp"
	"strconv"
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
	goal             string
	autonomy         service.Autonomy
	heartbeatText    string
	wakeLimitText    string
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
	d.goal = ch.Goal
	d.autonomy = cmp.Or(ch.Autonomy, service.AutonomyPropose)
	d.heartbeatText = ""
	if ch.Heartbeat > 0 {
		d.heartbeatText = strconv.Itoa(ch.Heartbeat)
	}
	d.wakeLimitText = ""
	if ch.DailyWakeLimit > 0 {
		d.wakeLimitText = strconv.Itoa(ch.DailyWakeLimit)
	}
	d.busy = false
	d.problem = ""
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
	width := min(w-64, float32(480))
	projName := cmp.Or(b.projectName(d.project), i18n.T(c, "tasks_no_project"))
	open := d.open
	closeDialog := func() {
		d.open = false
		d.busy = false
		d.problem = ""
	}
	save := func() {
		if !canWrite || d.busy {
			return
		}
		ch := b.charterFor(d.project)
		ch.Project = d.project
		ch.Lead = d.lead
		ch.Goal = strings.TrimSpace(d.goal)
		ch.Autonomy = d.autonomy
		ch.Heartbeat = 0
		if raw := strings.TrimSpace(d.heartbeatText); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 {
				d.problem = "Heartbeat must be a non-negative integer"
				return
			}
			ch.Heartbeat = n
		}
		ch.DailyWakeLimit = 0
		if raw := strings.TrimSpace(d.wakeLimitText); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 {
				d.problem = "Daily wake limit must be a non-negative integer"
				return
			}
			ch.DailyWakeLimit = n
		}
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
		ui.Column(c.Key("frame")).Width(width).MaxHeight(min(h-96, 560)).Gap(14).Children(func() {
			ui.Column(c.Key("head")).FillWidth().Gap(2).Children(func() {
				ui.Text(c.Key("title"), i18n.T(c, "tasks_charter_title")).FontSize(16).FontWeight(600).TextColor(pal.Foreground)
				ui.Text(c.Key("proj"), projName).FontSize(14).TextColor(pal.MutedForeground)
			})
			ui.Scroll(c.Key("body")).FillWidth().Shrink(1).MinHeight(0).Children(func() {
				ui.Column(c.Key("fields")).FillWidth().Gap(12).Children(func() {
					renderStackedField(c, "goal", i18n.T(c, "tasks_charter_goal"), false, func() {
						ui.TextInput(c.Key("in"), &d.goal).Label(i18n.T(c, "tasks_charter_goal")).
							Placeholder(i18n.T(c, "tasks_charter_goal_placeholder")).
							Multiline(true).MinHeight(72).FillWidth().Disabled(!canWrite || d.busy)
					})
					renderStackedField(c, "autonomy", i18n.T(c, "tasks_charter_autonomy"), false, func() {
						opts := []kit.SelectOption{
							{Value: string(service.AutonomyObserve), Label: i18n.T(c, "tasks_charter_autonomy_observe")},
							{Value: string(service.AutonomyPropose), Label: i18n.T(c, "tasks_charter_autonomy_propose")},
							{Value: string(service.AutonomyAct), Label: i18n.T(c, "tasks_charter_autonomy_act")},
						}
						val := string(d.autonomy)
						kit.SelectField(c.Key("sel"), "tasks-charter-autonomy", &val, kit.SelectProps{
							Options:  opts,
							Disabled: !canWrite || d.busy,
						})
						d.autonomy = service.Autonomy(val)
					})
					ui.Row(c.Key("schedule")).FillWidth().Gap(10).Children(func() {
						ui.Column(c.Key("hb")).Grow(1).Basis(0).MinWidth(0).Children(func() {
							renderStackedField(c, "hb-f", i18n.T(c, "tasks_charter_heartbeat"), false, func() {
								ui.TextInput(c.Key("in"), &d.heartbeatText).Label(i18n.T(c, "tasks_charter_heartbeat")).
									Placeholder("30").FillWidth().Disabled(!canWrite || d.busy)
							})
						})
						ui.Column(c.Key("wl")).Grow(1).Basis(0).MinWidth(0).Children(func() {
							renderStackedField(c, "wl-f", i18n.T(c, "tasks_charter_wake_limit"), false, func() {
								ui.TextInput(c.Key("in"), &d.wakeLimitText).Label(i18n.T(c, "tasks_charter_wake_limit")).
									Placeholder("12").FillWidth().Disabled(!canWrite || d.busy)
							})
						})
					})
					if d.problem != "" {
						ui.Text(c.Key("err"), d.problem).FontSize(14).TextColor(pal.Danger)
					}
				})
			})
			ui.Row(c.Key("foot")).FillWidth().Gap(8).Justify(ui.End).Children(func() {
				kit.Secondary(c.Key("cancel"), i18n.T(c, "tasks_charter_cancel")).Disabled(d.busy).OnClick(closeDialog)
				kit.PrimaryBusy(c.Key("save"), i18n.T(c, "tasks_charter_save"), !canWrite || d.busy, d.busy).OnClick(save)
			})
		})
	}, kit.DialogOptions{Close: closeDialog})
	if !open {
		closeDialog()
	}
}
