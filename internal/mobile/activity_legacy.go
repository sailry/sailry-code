//go:build !mygo1

package mobile

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func chevron(c *ui.Context, shown bool) {
	e := icon(c, arrow, 15, c.Theme().TextMuted)
	var angle float32
	if shown {
		angle = 90
	}
	e.Rotate(e.Animate("angle", angle, 165*time.Millisecond))
}

func (th *thread) checklist(c *ui.Context, m inbox.Message) bool {
	key := "steps:" + m.ID
	t := c.Theme()
	title, count, active := checklistSummary(m)
	ui.Column(c.Key(key)).FillWidth().Background(t.Surface).Radius(17).PaddingX(14).Children(func() {
		ui.Row(c).Height(44).Gap(8).AlignItems(ui.Center).Children(func() {
			icon(c, listIcon, 17, t.TextMuted)
			label(c, title, 15, t.Text).Grow(1).Basis(0)
			label(c, count, 14, t.TextMuted)
		})
		taskRows(c, m)
	})
	return active
}

func taskRows(c *ui.Context, m inbox.Message) {
	t := c.Theme()
	ui.Column(c.Key("items")).FillWidth().PaddingBottom(9).Children(func() {
		line(c, 0)
		ui.Box(c).Height(5)
		for i, step := range m.Steps {
			ui.Row(c.Key(i)).Gap(9).AlignItems(ui.Center).MinHeight(32).PaddingY(5).Children(func() {
				color := t.TextMuted
				switch {
				case step.State == "completed":
					icon(c, checkCircle, 16, t.Success)
				case step.State == "skipped":
					icon(c, arrow, 16, t.TextMuted)
				case step.State == "in_progress" && m.Running:
					color = t.Text
					ui.Spinner(c).Size(16, 16).TextColor(t.Accent).Label(i18n.T("common_in_progress"))
				default:
					ui.Box(c).Size(13, 13).Radius(7).MarginX(1.5).Border(1, t.TextMuted)
				}
				ui.Text(c, step.Description).FontSize(14).TextColor(color).Grow(1).Basis(0)
			})
		}
	})
}

// Keep settled summaries compact, but never put a spinner in front of a
// completed tool just because an adjacent tool is running.
func (th *thread) activityRow(c *ui.Context, m inbox.Message) bool {
	c = c.Key("work:" + m.ID)
	working := th.activityRunning(m)
	m.Running = working
	if !working || len(m.Activity) == 1 {
		toolRow(c, m)
	} else {
		for i, a := range m.Activity {
			if a.Count > 0 {
				toolRow(c.Key(i), inbox.Message{Running: true, Activity: m.Activity[i : i+1]})
			}
		}
	}
	return working
}

func toolRow(c *ui.Context, m inbox.Message) {
	t := c.Theme()
	title, working, failed := toolActivity(m)
	// Anchor the indicator to the first line and give every line the
	// full text column, including on narrow screens.
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(7).Padding(7, 3).Children(func() {
		ui.Box(c).Size(16, 20).Shrink(0).Center().Children(func() {
			switch {
			case working:
				ui.Spinner(c).Size(15, 15).TextColor(t.Accent).Label(i18n.T("common_in_progress"))
			case failed:
				icon(c, infoIcon, 16, t.Warning)
			case len(m.Activity) == 1 && m.Activity[0].Kind == "load_skill":
				icon(c, bookIcon, 16, t.TextMuted)
			default:
				icon(c, checkCircle, 16, t.TextMuted)
			}
		})
		ui.Text(c, title).FontSize(14).LineHeight(1.4).TextColor(t.TextMuted).
			MinWidth(0).Grow(1).Basis(0).MaxLines(2).Ellipsis("…")
	})
}
