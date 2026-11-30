package desktop

import (
	"fmt"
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
	bot              string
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
	f.bot = cfg.Bot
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
		Bot:      strings.TrimSpace(f.bot),
	}
}

// renderDigestDialog is the daily report: a switch, then while it is on
// the days with Weekdays and Every day presets, the time and zone, and
// when the next report goes out.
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
	width := min(w-40-2*taskDialogInset, c.Theme().Space(130))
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
				kit.Card(c, func() {
					if kit.SwitchRow(c, "enabled", i18n.T(c, "assistant_digest_enable"), i18n.T(c, "assistant_digest_hint"), &enabled) && !locked {
						f.days = [7]bool{}
						if enabled {
							f.days = [7]bool{true, true, true, true, true, false, false}
						}
						f.problem = ""
					}
					if !enabled {
						return
					}
					ui.Divider(c.Key("sep")).Background(p.Border)
					ui.Column(c.Key("when")).FillWidth().Gap(m.inset).Padding(m.item, m.cardInset, m.cardInset, m.cardInset).Children(func() {
						digestFormField(c, "bot", i18n.T(c, "assistant_digest_bot"), nil, func() {
							renderDigestBotPicker(c, "digest-bot", s, &f.bot, locked)
						})
						digestFormField(c, "days", i18n.T(c, "assistant_schedule_days"), func() {
							renderDayPresets(c, &f.days, locked)
						}, func() {
							renderDigestWeekdays(c, &f.days, locked, func() { f.problem = "" })
						})
						digestFormField(c, "time", i18n.T(c, "assistant_schedule_time"), nil, func() {
							ui.Row(c.Key("time-row")).FillWidth().Gap(m.tight).AlignItems(ui.Center).Children(func() {
								renderScheduleTime(c, "digest-at", &f.hour, &f.minute, locked)
								renderScheduleTimezone(c, "digest-tz", &f.timezone, locked)
							})
						})
					})
				})
				if at, ok := nextScheduled(f.days, f.hour, f.minute, f.timezone, time.Now()); enabled && ok {
					kit.Alert(c, "next", kit.Info, i18n.T(c, "assistant_digest_next", "when", scheduledLabel(c, at, f.timezone)), nil)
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

func renderDigestBotPicker(c *ui.Context, id string, s screen, bot *string, locked bool) {
	p, m := theme.Of(c), metricsOf(c)
	current := strings.TrimSpace(*bot)
	var bots []contactRow
	var selected *contactRow
	seen := map[string]bool{"": true}
	for _, contact := range s.Contacts {
		if contact.Node != s.Host || contact.Group != "role" || seen[contact.Key] {
			continue
		}
		seen[contact.Key] = true
		bots = append(bots, contact)
		if contact.Key == current {
			copied := contact
			selected = &copied
		}
	}
	menuID := "assistant-" + id
	kit.MenuButton(c.Key(id), menuID, func(b ui.Element) {
		open := kit.MenuOpen(c, menuID)
		b.Label(i18n.T(c, "assistant_digest_bot")).FillWidth().Height(36).PaddingX(12).Gap(8).Radius(p.Radius).
			Border(1, p.Border).Background(p.Surface).AlignItems(ui.Center).Disabled(locked)
		if !locked && (open || b.Hovered() || b.Pressed()) {
			b.Background(p.Hover)
		}
		b.Children(func() {
			switch {
			case selected != nil:
				renderAvatarAt(c, selected.recipientRow, 18)
				ui.Text(c, selected.displayName(c)).FontSize(m.title).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			case current != "":
				ui.Text(c, current).FontSize(m.title).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			default:
				ui.Text(c, i18n.T(c, "assistant_digest_bot_default")).FontSize(m.title).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			}
			ui.Icon(c, icons.ChevronDown).FontSize(14).Shrink(0).TextColor(p.MutedForeground)
		})
	}, func(menu *kit.Menu) {
		if menu.Item(i18n.T(c, "assistant_digest_bot_default")).Checked(current == "").Chosen() {
			*bot = ""
		}
		if len(bots) > 0 || (current != "" && selected == nil) {
			menu.Separator()
		}
		for _, contact := range bots {
			row := contact
			if menu.Item(row.displayName(c)).Mark(func() { renderAvatarAt(c, row.recipientRow, 16) }).Checked(row.Key == current).Chosen() {
				*bot = row.Key
			}
		}
		if current != "" && selected == nil {
			if menu.Item(current).Checked(true).Chosen() {
				*bot = current
			}
		}
	}, kit.MenuOptions{MaxHeight: 320, Match: true})
}

func digestFormField(c *ui.Context, key, label string, trailing, control func()) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key(key)).FillWidth().Gap(m.item).Children(func() {
		ui.Row(c.Key("head")).FillWidth().MinHeight(28).Gap(m.item).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("label"), label).FontSize(m.title).TextColor(p.Description()).SingleLine().Grow(1).Shrink(1).MinWidth(0)
			if trailing != nil {
				trailing()
			}
		})
		control()
	})
}

func renderDigestWeekdays(c *ui.Context, days *[7]bool, disabled bool, onChange func()) {
	p := theme.Of(c)
	ui.Row(c.Key("digest-days")).FillWidth().Padding(3).Gap(3).Radius(p.RadiusLg).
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
