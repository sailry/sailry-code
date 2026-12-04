package desktop

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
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
	ui.Row(c.Key(key)).FillWidth().MinWidth(0).Gap(10).AlignItems(ui.Start).Children(func() {
		ui.Text(c.Key("label"), label).Width(64).Shrink(0).Padding(6, 0, 0, 0).FontSize(kit.RowFont).TextColor(p.Description()).TextAlign(ui.Start).SingleLine()
		ui.Row(c.Key("controls")).Grow(1).Shrink(1).MinWidth(0).Wrap().Gap(8).AlignItems(ui.Center).Children(controls)
	})
}

func scheduleBlock(c *ui.Context, key string, rows func()) {
	ui.Column(c.Key(key)).FillWidth().Gap(10).Padding(0, 16, 14, 16).Children(rows)
}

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

func scheduleChip(c *ui.Context, key, label string, selected, disabled bool, toggle func()) ui.Element {
	p := theme.Of(c)
	radius := max(p.Radius-2, 6)
	b := ui.ButtonBase(c.Key(key)).Label(label).AccessSelected(selected).Disabled(disabled).
		Height(28).PaddingX(6).Radius(radius).
		Center().Cursor(ui.CursorPointer).FocusRingColor(p.Ring).OnClick(toggle)
	ink := p.MutedForeground
	weight := 400
	if selected {
		bg := p.TabActive
		switch {
		case b.Pressed() && !disabled:
			bg = p.Active
		case b.Hovered() && !disabled:
			bg = p.SecondaryHover
		}
		b.Background(bg).Border(1, p.Border)
		ink = p.Foreground
		weight = 600
	} else {
		b.Background(ui.Transparent).Border(1, ui.Transparent)
		if b.Hovered() && !disabled {
			b.Background(p.Hover)
			ink = p.Foreground
		}
	}
	b.Children(func() { ui.Text(c, label).FontSize(kit.RowFont).FontWeight(weight).TextColor(ink).SingleLine() })
	return b
}

func renderScheduleTime(c *ui.Context, id string, hour, minute *int, locked bool) {
	at := fmt.Sprintf("%02d:%02d", *hour, *minute)
	options := briefTimeSelectOptions()
	if !slices.ContainsFunc(options, func(o kit.SelectOption) bool { return o.Value == at }) {
		options = append(options, kit.SelectOption{Value: at, Label: at})
		slices.SortFunc(options, func(a, b kit.SelectOption) int { return strings.Compare(a.Value, b.Value) })
	}
	el, changed := kit.SelectField(c.Key(id), "tasks-"+id, &at, kit.SelectProps{
		Label: i18n.T(c, "tasks_schedule_time"), Options: options, Disabled: locked,
	})
	el.Width(112).Shrink(0)
	if changed {
		var hh, mm int
		if _, err := fmt.Sscanf(at, "%d:%d", &hh, &mm); err == nil {
			*hour, *minute = hh, mm
		}
	}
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
