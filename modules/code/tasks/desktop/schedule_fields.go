package desktop

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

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

func weekdayShortLabel(c *ui.Context, day int) string {
	return i18n.T(c, fmt.Sprintf("tasks_weekday_%d", day))
}

func heartbeatIntervalLabel(c *ui.Context, minutes int) string {
	if minutes >= 60 && minutes%60 == 0 {
		return i18n.T(c, "tasks_heartbeat_hours", "count", minutes/60)
	}
	return i18n.T(c, "tasks_heartbeat_minutes", "count", minutes)
}

func localIANATimezone() string {
	if tz := strings.TrimSpace(os.Getenv("TZ")); tz != "" && !strings.HasPrefix(tz, ":") {
		if _, err := time.LoadLocation(tz); err == nil {
			return tz
		}
	}
	if name := time.Local.String(); name != "" && name != "Local" {
		if _, err := time.LoadLocation(name); err == nil {
			return name
		}
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if _, after, ok := strings.Cut(target, "zoneinfo/"); ok && after != "" {
			if _, err := time.LoadLocation(after); err == nil {
				return after
			}
		}
	}
	return "UTC"
}

var commonTimezones = []string{
	"UTC", "Asia/Shanghai", "Asia/Tokyo", "Asia/Singapore", "Europe/London",
	"Europe/Berlin", "America/New_York", "America/Los_Angeles",
}

func scheduleRow(c *ui.Context, key, label string, controls func()) {
	p := theme.Of(c)
	ui.Row(c.Key(key)).FillWidth().MinWidth(0).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Text(c.Key("label"), label).Width(60).Shrink(0).FontSize(kit.RowFont).TextColor(p.Description()).TextAlign(ui.Start).SingleLine()
		ui.Row(c.Key("controls")).Grow(1).Shrink(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(controls)
	})
}

func renderWeekdayToggles(c *ui.Context, key string, days *[7]bool, disabled bool, onChange func()) {
	ui.Row(c.Key(key)).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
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

func scheduleChip(c *ui.Context, key, label string, selected, disabled bool, toggle func()) ui.Element {
	p := theme.Of(c)
	b := ui.ButtonBase(c.Key(key)).Label(label).AccessSelected(selected).Disabled(disabled).
		Height(30).PaddingX(6).Radius(p.Radius).
		Center().Cursor(ui.CursorPointer).FocusRingColor(p.Ring).OnClick(toggle)
	ink := p.Foreground
	if selected {
		bg := p.ButtonPrimary
		switch {
		case b.Pressed() && !disabled:
			bg = p.ButtonPrimaryActive
		case b.Hovered() && !disabled:
			bg = p.ButtonPrimaryHi
		}
		b.Background(bg).Border(1, ui.Transparent)
		ink = p.OnPrimary
	} else {
		bg := p.Surface
		if b.Hovered() && !disabled {
			bg = p.Hover
		}
		b.Background(bg).Border(1, p.Border)
	}
	b.Children(func() { ui.Text(c, label).FontSize(kit.RowFont).TextColor(ink).SingleLine() })
	return b
}

func renderScheduleTime(c *ui.Context, id string, hour, minute *int, locked bool) {
	label := i18n.T(c, "tasks_schedule_time")
	row := ui.Row(c.Key(id)).Width(136).Shrink(0).Gap(2).AlignItems(ui.Center)
	type picker struct {
		open bool
		hour int // -1 until an hour is chosen; commit only when a minute is chosen.
	}
	p := ui.Local(row, "picker", func() picker { return picker{} })
	if locked {
		p.open = false
	}
	row.Children(func() {
		tm := time.Date(2000, 1, 1, *hour, *minute, 0, 0, time.UTC)
		if ui.TimeInput(c.Key("input"), &tm).Label(label).Grow(1).Shrink(1).MinWidth(0).Disabled(locked).Changed() && !locked {
			*hour, *minute = tm.Hour(), tm.Minute()
		}
		trigger := kit.IconButton(c.Key("picker"), icons.Clock, label, 24, p.open).Shrink(0).Disabled(locked)
		if trigger.Clicked() && !locked {
			p.open, p.hour = !p.open, -1
		}
		ui.Popover(c.Key("choices"), trigger, &p.open, func() {
			if p.hour < 0 {
				scheduleTimeGrid(c, 24, *hour, func(h int) string { return fmt.Sprintf("%02d:–", h) }, func(h int) { p.hour = h })
				return
			}
			selected := -1
			if p.hour == *hour {
				selected = *minute
			}
			scheduleTimeGrid(c, 60, selected, func(m int) string { return fmt.Sprintf("%02d:%02d", p.hour, m) }, func(m int) {
				*hour, *minute, p.open = p.hour, m, false
			})
		})
	})
}

func scheduleTimeGrid(c *ui.Context, count, selected int, label func(int) string, pick func(int)) {
	ui.Column(c.Key("grid")).Children(func() {
		for start := 0; start < count; start += 6 {
			ui.Row(c.Key(fmt.Sprint(start))).Children(func() {
				for v := start; v < min(start+6, count); v++ {
					text := label(v)
					scheduleChip(c, text, text, v == selected, false, func() { pick(v) }).Width(52)
				}
			})
		}
	})
}

func renderScheduleTimezone(c *ui.Context, id string, zone *string, locked bool) {
	local := localIANATimezone()
	options := []kit.SelectOption{{Value: "", Label: i18n.T(c, "tasks_timezone_local", "zone", local)}}
	current := strings.TrimSpace(*zone)
	known := map[string]bool{"": true}
	for _, z := range append([]string{current}, commonTimezones...) {
		if !known[z] {
			known[z] = true
			options = append(options, kit.SelectOption{Value: z, Label: z})
		}
	}
	if current == local {
		current = ""
	}
	el, changed := kit.SelectField(c.Key(id), "tasks-"+id, &current, kit.SelectProps{
		Label: i18n.T(c, "tasks_schedule_timezone"), Options: options, Disabled: locked,
	})
	el.Grow(1).Shrink(1).MinWidth(0)
	if changed {
		*zone = current
	}
}
