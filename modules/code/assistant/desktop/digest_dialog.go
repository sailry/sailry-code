package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type digestDialogState struct {
	open             bool
	lastSeq          uint64
	lastLifetime     uint64
	lastHost         protocol.NodeID
	expectedRevision uint64
	days             [7]bool // index 0 = Mon (1) .. 6 = Sun (7)
	hour             int
	minute           int
	timezone         string
	busy             bool
	problem          string
	attempt          int
}

type digestUIKey struct{}

func digestUIOf(c *ui.Context) *digestDialogState {
	return ui.Local(c.Root(), digestUIKey{}, func() digestDialogState { return digestDialogState{} })
}

func (f *digestDialogState) close() {
	f.open = false
	f.busy = false
	f.problem = ""
	f.attempt++
}

func (f *digestDialogState) syncRequest(s screen) {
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
	if s.DigestDialogSeq == 0 || s.DigestDialogSeq == f.lastSeq {
		return
	}
	f.lastSeq = s.DigestDialogSeq
	f.open = true
	f.busy = false
	f.problem = ""
	f.attempt++

	cfg := s.DigestConfig
	f.expectedRevision = cfg.Revision
	f.timezone = cfg.Timezone
	if cfg.Enabled {
		f.days = weekdaysArray(cfg.Weekdays)
	} else {
		f.days = [7]bool{}
	}
	if cfg.Enabled || cfg.Hour > 0 || cfg.Minute > 0 {
		f.hour = cfg.Hour
		f.minute = cfg.Minute
	} else {
		f.hour = 9
		f.minute = 0
	}
}

func (f *digestDialogState) buildConfig() service.OwnerDigestConfig {
	days := selectedWeekdays(f.days)
	return service.OwnerDigestConfig{
		Enabled:  len(days) > 0,
		Weekdays: days,
		Hour:     f.hour,
		Minute:   f.minute,
		Timezone: strings.TrimSpace(f.timezone),
	}
}

func renderDigestDialog(c *ui.Context, s screen, a screenActions) {
	f := digestUIOf(c)
	f.syncRequest(s)
	if !f.open {
		return
	}
	p, m := theme.Of(c), metricsOf(c)
	tasks := taskUIOf(c)
	heading := i18n.T(c, "assistant_digest_settings")
	locked := f.busy || !s.CanWrite

	cancel := func() {
		if !f.busy {
			f.close()
		}
	}
	submit := func() {
		if locked || a.SaveDigestConfig == nil {
			return
		}
		f.busy = true
		f.problem = ""
		attempt := f.attempt
		draft := f.buildConfig()
		a.SaveDigestConfig(draft, f.expectedRevision, func(err error) {
			if f.attempt != attempt {
				return
			}
			f.busy = false
			if err != nil {
				f.problem = err.Error()
				return
			}
			tasks.finish(c, nil, i18n.T(c, "assistant_digest_saved"))
			f.close()
		})
	}

	w, _ := c.Size()
	width := min(w-40-2*taskDialogInset, c.Theme().Space(120))
	open := true
	panel := kit.Dialog(c.Key("digest-dialog"), &open, func() {
		frame := ui.Column(c.Key("frame")).Width(width).Shrink(1).MinHeight(0).Gap(m.section)
		frame.OnShortcut(ui.Cmd, ui.KeyEnter, submit)
		frame.Children(func() {
			ui.Row(c.Key("head")).FillWidth().Shrink(0).MinHeight(m.control).AlignItems(ui.Center).
				Padding(0, taskDialogClear-taskDialogInset+m.item, 0, 0).Children(func() {
				ui.Text(c.Key("title"), heading).FontSize(m.heading).TextColor(p.PopoverForeground).
					SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			})
			ui.Column(c.Key("fields")).FillWidth().Gap(m.inset).Children(func() {
				enabled := len(selectedWeekdays(f.days)) > 0
				taskStackField(c, "schedule", i18n.T(c, "assistant_digest_schedule"), func() {
					renderWeekdayToggles(c, "digest-days", &f.days, locked, func() { f.problem = "" })
					if enabled {
						ui.Row(c.Key("time-row")).FillWidth().Wrap().Gap(m.tight).AlignItems(ui.Center).Children(func() {
							hourVal := fmt.Sprintf("%02d", f.hour)
							hourEl, hourChanged := kit.SelectField(c.Key("digest-hour"), "assistant-digest-hour", &hourVal, kit.SelectProps{
								Label:       i18n.T(c, "assistant_brief_hour"),
								Placeholder: "09",
								Options:     briefHourSelectOptions(),
								Disabled:    locked,
							})
							hourEl.MinWidth(c.Theme().Space(20))
							if hourChanged {
								var h int
								if _, err := fmt.Sscanf(hourVal, "%d", &h); err == nil && h >= 0 && h <= 23 {
									f.hour = h
								}
							}
							ui.Text(c.Key("colon"), ":").FontSize(kit.RowFont).TextColor(p.MutedForeground).Shrink(0)
							minVal := fmt.Sprintf("%02d", f.minute)
							minEl, minChanged := kit.SelectField(c.Key("digest-min"), "assistant-digest-min", &minVal, kit.SelectProps{
								Label:       i18n.T(c, "assistant_brief_minute"),
								Placeholder: "00",
								Options:     briefMinuteSelectOptions(),
								Disabled:    locked,
							})
							minEl.MinWidth(c.Theme().Space(20))
							if minChanged {
								var mm int
								if _, err := fmt.Sscanf(minVal, "%d", &mm); err == nil && mm >= 0 && mm <= 59 {
									f.minute = mm
								}
							}
						})
					}
					ui.Text(c.Key("hint"), i18n.T(c, "assistant_digest_hint")).FontSize(kit.RowFont).TextColor(p.Description())
				})

				if enabled {
					taskStackField(c, "timezone", i18n.T(c, "assistant_digest_timezone"), func() {
						ui.TextInput(c.Key("tz-input"), &f.timezone).
							Label(i18n.T(c, "assistant_digest_timezone")).
							Placeholder(i18n.T(c, "assistant_digest_timezone_placeholder")).
							FillWidth().Disabled(locked).OnSubmit(submit)
					})
				}

				if f.problem != "" {
					ui.Text(c.Key("problem"), f.problem).FillWidth().FontSize(kit.RowFont).TextColor(p.Danger)
				}
			})
			ui.Row(c.Key("actions")).FillWidth().Shrink(0).Justify(ui.End).Gap(m.item).AlignItems(ui.Center).Children(func() {
				kit.Secondary(c.Key("cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(f.busy).OnClick(cancel)
				kit.PrimaryBusy(c.Key("save"), i18n.T(c, "assistant_task_save"), locked, f.busy).OnClick(submit)
			})
		})
	})
	panel.Label(heading)
	if !open {
		cancel()
	}
}

func briefHourSelectOptions() []kit.SelectOption {
	out := make([]kit.SelectOption, 24)
	for h := range 24 {
		v := fmt.Sprintf("%02d", h)
		out[h] = kit.SelectOption{Value: v, Label: v}
	}
	return out
}

func briefMinuteSelectOptions() []kit.SelectOption {
	var out []kit.SelectOption
	for _, mm := range []int{0, 15, 30, 45} {
		v := fmt.Sprintf("%02d", mm)
		out = append(out, kit.SelectOption{Value: v, Label: v})
	}
	return out
}
