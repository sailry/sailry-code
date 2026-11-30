package desktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// The schedule parts of a project's settings: rows under a switch, each a
// short muted label before its controls, so the days, time and limits of
// the brief and the heartbeat read as one aligned block.

// scheduleRow is one labeled line of a schedule.
func scheduleRow(c *ui.Context, key, label string, controls func()) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key(key)).FillWidth().MinWidth(0).Gap(m.item).AlignItems(ui.Start).Children(func() {
		ui.Text(c.Key("label"), label).Width(72).Shrink(0).Padding(6, 0, 0, 0).FontSize(kit.RowFont).TextColor(p.Description()).TextAlign(ui.Start).SingleLine()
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
	el.Width(c.Theme().Space(28)).Shrink(0)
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
		Label: i18n.T(c, "assistant_schedule_timezone"), Options: options, Disabled: locked,
	})
	el.Grow(1).Shrink(1).MinWidth(0)
	if changed {
		*zone = current
	}
}

// scheduleChip is a compact weekday cell nested inside a unified track. Chosen
// days elevate on the active tab surface with a subtle border; unselected days
// stay quiet on the track until hovered.
func scheduleChip(c *ui.Context, key, label string, selected, disabled bool, toggle func()) ui.Element {
	p, m := theme.Of(c), metricsOf(c)
	radius := max(p.Radius-2, 6)
	b := ui.ButtonBase(c.Key(key)).Label(label).AccessSelected(selected).Disabled(disabled).
		Height(28).PaddingX(m.item).Radius(radius).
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
