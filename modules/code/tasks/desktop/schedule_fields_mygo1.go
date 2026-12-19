//go:build mygo1

package desktop

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func weekdayShortLabel(c *ui.Context, day int) string {
	return i18n.T(c, fmt.Sprintf("tasks_weekday_%d", day))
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

func scheduleChip(c *ui.Context, key, label string, selected, disabled bool, toggle func()) ui.Element {
	p := theme.Of(c)
	b := ui.ButtonBase().Key(key).Label(label).AccessSelected(selected).Disabled(disabled).
		Style(style.Height(30), style.PaddingX(6), style.Radius(p.Radius), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).FocusRingColor(p.Ring).OnClick(toggle)
	ink := p.Foreground
	if selected {
		b.Style(style.Background(p.ButtonPrimary), style.BorderWidth(1), style.BorderColor(style.Transparent), style.Hover(style.Background(p.ButtonPrimaryHi)), style.Pressed(style.Background(p.ButtonPrimaryActive)))
		ink = p.OnPrimary
	} else {
		b.Style(style.Background(p.Surface), style.BorderWidth(1), style.BorderColor(p.Border), style.Hover(style.Background(p.Hover)))
	}
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(kit.RowFont), style.TextColor(ink), style.SingleLine(true))
	})
	return b
}

func renderScheduleTime(c *ui.Context, id string, hour, minute *int, locked bool) {
	label := i18n.T(c, "tasks_schedule_time")
	row := ui.Row().Key(id).Style(style.Width(136), style.Shrink(0), style.Gap(2), style.Align(style.Center))
	open := ui.NewSignal(false)
	tm := ui.NewSignal(time.Date(2000, 1, 1, *hour, *minute, 0, 0, time.UTC))
	ui.Watch(tm.Get, func(next, prev time.Time) {
		if !locked && !prev.IsZero() {
			*hour, *minute = next.Hour(), next.Minute()
		}
	})
	row.Children(func() {
		ui.TimeInput(tm).Key("input").Label(label).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0)).Disabled(locked)
		trigger := kit.IconButton(c, icons.Clock, label, 24, false).Key("picker").Style(style.Shrink(0)).Disabled(locked)
		trigger.OnClick(func() { open.Set(!open.Peek()) })
		ui.Popover(trigger, open, func(ui.Element) {
			chosen := ui.NewSignal(-1)
			ui.Dynamic(func() {
				h := chosen.Get()
				if h < 0 {
					scheduleTimeGrid(c, 24, *hour, func(h int) string { return fmt.Sprintf("%02d:–", h) }, chosen.Set)
					return
				}
				selected := -1
				if h == *hour {
					selected = *minute
				}
				scheduleTimeGrid(c, 60, selected, func(m int) string { return fmt.Sprintf("%02d:%02d", h, m) }, func(m int) { tm.Set(time.Date(2000, 1, 1, h, m, 0, 0, time.UTC)); open.Set(false) })
			})
		})
	})
}

func scheduleTimeGrid(c *ui.Context, count, selected int, label func(int) string, pick func(int)) {
	ui.Column().Key("grid").Children(func() {
		for start := 0; start < count; start += 6 {
			ui.Row().Key(fmt.Sprint(start)).Children(func() {
				for v := start; v < min(start+6, count); v++ {
					text := label(v)
					scheduleChip(c, text, text, v == selected, false, func() { pick(v) }).Style(style.Width(52))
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
	value := ui.NewSignal(current)
	el := kit.SelectField(c, "tasks-"+id, value, kit.SelectProps{
		Label: i18n.T(c, "tasks_schedule_timezone"), Options: options, Disabled: locked,
	})
	el.Style(style.Grow(1), style.Shrink(1), style.MinWidth(0))
	ui.Watch(value.Get, func(next, prev string) {
		if next == current {
			return
		}
		current = next
		*zone = next
		if next == "" {
			*zone = local
		}
	})
}
