package desktop

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// The schedule parts shared by project briefs and the daily report: rows
// under a switch, each a short muted label before its controls, so the
// days, time and limits of both read as one aligned block.

// scheduleRow is one labeled line of a schedule.
func scheduleRow(c *ui.Context, key, label string, controls func()) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key(key)).FillWidth().MinWidth(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
		ui.Text(c.Key("label"), label).Width(44).Shrink(0).FontSize(kit.RowFont).TextColor(p.Description()).TextAlign(ui.Start).SingleLine()
		ui.Row(c.Key("controls")).Grow(1).Shrink(1).MinWidth(0).Wrap().Gap(m.tight).AlignItems(ui.Center).Children(controls)
	})
}

// scheduleBlock indents a switch row's settings under its text.
func scheduleBlock(c *ui.Context, key string, rows func()) {
	m := metricsOf(c)
	ui.Column(c.Key(key)).FillWidth().Gap(m.item).Padding(0, m.cardInset, m.cardInset, m.cardInset).Children(rows)
}

// renderScheduleTime is the 30 minute time select, keeping an earlier
// off-grid time selectable.
func renderScheduleTime(c *ui.Context, id string, hour, minute *int, locked bool) {
	at := fmt.Sprintf("%02d:%02d", *hour, *minute)
	options := briefTimeSelectOptions()
	if !slices.ContainsFunc(options, func(o kit.SelectOption) bool { return o.Value == at }) {
		options = append(options, kit.SelectOption{Value: at, Label: at})
		slices.SortFunc(options, func(a, b kit.SelectOption) int { return strings.Compare(a.Value, b.Value) })
	}
	el, changed := kit.SelectField(c.Key(id), "assistant-"+id, &at, kit.SelectProps{
		Label: i18n.T(c, "assistant_schedule_time"), Options: options, Disabled: locked,
	})
	el.Width(c.Theme().Space(24))
	if changed {
		var hh, mm int
		if _, err := fmt.Sscanf(at, "%d:%d", &hh, &mm); err == nil {
			*hour, *minute = hh, mm
		}
	}
}

// commonTimezones are offered beside the local zone; any saved zone stays.
var commonTimezones = []string{
	"UTC", "Asia/Shanghai", "Asia/Tokyo", "Asia/Singapore", "Europe/London",
	"Europe/Berlin", "America/New_York", "America/Los_Angeles",
}

// renderScheduleTimezone selects a zone. Empty is the Node's local zone.
func renderScheduleTimezone(c *ui.Context, id string, zone *string, locked bool) {
	local := localIANATimezone()
	options := []kit.SelectOption{{Value: "", Label: i18n.T(c, "assistant_timezone_local", "zone", local)}}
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
	el, changed := kit.SelectField(c.Key(id), "assistant-"+id, &current, kit.SelectProps{
		Label: i18n.T(c, "assistant_digest_timezone"), Options: options, Disabled: locked,
	})
	el.Width(c.Theme().Space(56)).Shrink(1).MinWidth(0)
	if changed {
		*zone = current
	}
}

// nextScheduled is the next time at or after now that falls on a selected
// day at hour:minute in zone (empty for local).
func nextScheduled(days [7]bool, hour, minute int, zone string, now time.Time) (time.Time, bool) {
	loc := time.Local
	if zone = strings.TrimSpace(zone); zone != "" {
		l, err := time.LoadLocation(zone)
		if err != nil {
			return time.Time{}, false
		}
		loc = l
	}
	now = now.In(loc)
	for offset := 0; offset <= 7; offset++ {
		day := now.AddDate(0, 0, offset)
		at := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, loc)
		weekday := (int(at.Weekday())+6)%7 + 1 // Mon=1 .. Sun=7
		if days[weekday-1] && !at.Before(now) {
			return at, true
		}
	}
	return time.Time{}, false
}

// scheduledLabel names a time from nextScheduled: its weekday, time and,
// for an explicit zone, the zone.
func scheduledLabel(c *ui.Context, at time.Time, zone string) string {
	label := weekdayShortLabel(c, (int(at.Weekday())+6)%7+1) + " " + at.Format("15:04")
	if zone = strings.TrimSpace(zone); zone != "" {
		label += " (" + zone + ")"
	}
	return label
}

// scheduleChip is a day or preset toggle as high as the selects beside
// it. A chosen day is filled in the brand color; a matching preset, which
// only describes the days, has the brand tint.
func scheduleChip(c *ui.Context, key, label string, selected, solid, disabled bool, toggle func()) {
	p, m := theme.Of(c), metricsOf(c)
	b := ui.ButtonBase(c.Key(key)).Label(label).AccessSelected(selected).Disabled(disabled).
		MinWidth(c.Theme().Space(10)).Height(c.Theme().Space(8)).PaddingX(m.item).Radius(p.Radius).
		Center().Cursor(ui.CursorPointer).FocusRingColor(p.Ring).OnClick(toggle)
	ink := p.MutedForeground
	switch {
	case selected && solid:
		b.Background(p.Primary).Border(1, p.Primary)
		ink = p.PrimaryForeground
	case selected:
		b.Background(p.Primary.Alpha(0.12)).Border(1, p.Primary.Alpha(0.12))
		ink = p.Primary
	default:
		b.Border(1, p.Border)
		if b.Hovered() && !disabled {
			b.Background(p.Hover)
			ink = p.Foreground
		}
	}
	b.Children(func() { ui.Text(c, label).FontSize(kit.RowFont).TextColor(ink).SingleLine() })
}

// renderDayPresets offers Weekdays and Every day for a day set, set off
// from the days by a rule.
func renderDayPresets(c *ui.Context, days *[7]bool, locked bool) {
	p, m := theme.Of(c), metricsOf(c)
	presets := []struct {
		key  string
		days [7]bool
	}{
		{"assistant_digest_weekdays", [7]bool{true, true, true, true, true, false, false}},
		{"assistant_digest_everyday", [7]bool{true, true, true, true, true, true, true}},
	}
	ui.Row(c.Key("presets")).Gap(m.tight).AlignItems(ui.Center).Children(func() {
		ui.Box(c.Key("rule")).Size(1, 16).Background(p.Border).Margin(0, m.tight)
		for _, preset := range presets {
			scheduleChip(c, preset.key, i18n.T(c, preset.key), *days == preset.days, false, locked, func() { *days = preset.days })
		}
	})
}
