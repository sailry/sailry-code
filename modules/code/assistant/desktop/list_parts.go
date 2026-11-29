package desktop

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// dayGroup is the rows of one day under its heading: today, yesterday, or the date.
type dayGroup struct {
	key, label string
	rows       []int
}

// groupByDay splits rows, newest first, into days in local time.
func groupByDay[T any](c *ui.Context, rows []T, at func(T) int64) []dayGroup {
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	var out []dayGroup
	for i, r := range rows {
		ms := at(r)
		label, key := i18n.T(c, "assistant_day_earlier"), "earlier"
		if ms > 0 {
			t := time.UnixMilli(ms)
			d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
			key = d.Format("2006-01-02")
			switch {
			case d.Equal(today):
				label = i18n.T(c, "assistant_day_today")
			case d.Equal(today.AddDate(0, 0, -1)):
				label = i18n.T(c, "assistant_day_yesterday")
			case d.Year() == today.Year():
				label = i18n.T(c, "assistant_day_date", "month", int(d.Month()), "day", d.Day())
			default:
				label = key
			}
		}
		if len(out) == 0 || out[len(out)-1].key != key {
			out = append(out, dayGroup{key: key, label: label})
		}
		out[len(out)-1].rows = append(out[len(out)-1].rows, i)
	}
	return out
}

// clockStamp is a row's time within its day heading.
func clockStamp(ms int64) string {
	t := time.UnixMilli(ms)
	return fmt.Sprintf("%02d:%02d", t.Hour(), t.Minute())
}

// kindMark is a list row's 32 DIP leading circle: the kind's icon in its
// tone over the tone's tint.
func kindMark(c *ui.Context, icon *ui.SVG, tone ui.Color) {
	const size = 32
	ui.Box(c.Key("mark")).Size(size, size).Radius(size / 2).Background(tone.Alpha(0.14)).Shrink(0).Center().Children(func() {
		ui.Icon(c, icon).FontSize(16).TextColor(tone)
	})
}

// inboxKindTone is an inbox kind's color.
func inboxKindTone(p *theme.Palette, kind service.InboxKind) ui.Color {
	switch kind {
	case service.InboxDecision:
		return p.Primary
	case service.InboxBlocked:
		return p.Danger
	case service.InboxReview:
		return p.Success
	case service.InboxApproval:
		return p.Warning
	}
	return p.MutedForeground
}
