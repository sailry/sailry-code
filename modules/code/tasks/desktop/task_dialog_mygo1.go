//go:build mygo1

package desktop

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

const (
	taskDialogWidth      = 828
	taskDialogSplitWidth = 670
)

func wideTaskDialog(c *ui.Context) bool {
	w := c.Size().Get().Width
	return w-48 >= taskDialogSplitWidth
}

// The document and properties share the available height. Only the body
// scrolls, leaving the task identity and decision controls in place.
func renderTaskDialogBody(c *ui.Context, bv *boardView, item service.Item, project string, inset float32, body func()) {
	p := theme.Of(c)
	w := c.Size().Get().Width
	meta, known := bv.executorInfo(cmp.Or(item.ContactExecutor(), item.SourceGroup))
	hasOwner := known && meta.Name != ""
	hasProperties := hasOwner || project != "" || item.UpdatedAt > 0 || item.Branch != "" || item.ExternalRefs.Len() > 0
	split := wideTaskDialog(c)
	properties := func() {
		attrs := ui.Column().Key("properties").Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(16), style.Padding(18, 20))
		if !split {
			attrs.Style(style.Direction(style.Horizontal), style.Wrap(true), style.Align(style.Start), style.Padding(16, inset), style.BorderWidth(1, 0, 0, 0), style.BorderColor(p.WorkspaceBorder()), style.Background(p.Foreground.Alpha(.025)))
		}
		attrs.Children(func() {
			field := func(key string, value func()) {
				group := ui.Column().Key(key).Style(style.MinWidth(0), style.Gap(4))
				if !split && w >= 432 {
					group.Style(style.Width(style.Percent(46)))
				} else {
					group.Style(style.Width(style.Fill))
				}
				group.Children(func() {
					ui.Text(i18n.T(c, key)).Key("label").Style(style.FontSize(kit.RowFont), style.TextColor(p.SecondaryInk()), style.Width(style.Fill))
					value()
				})
			}
			row := func(key any, icon *ui.SVG, label, dest string) {
				ink := p.Foreground
				var line ui.Element
				if ui.SafeToOpen(dest) {
					ink = p.Primary
					line = ui.ButtonBase().Key(key).Label(label).Style(style.MinHeight(32), style.Justify(style.Start), style.Cursor(style.CursorPointer)).OnClick(func() { c.OpenURL(dest) })
					line.Style(style.Hover(style.Background(p.Hover), style.Radius(p.Radius)))
				} else {
					line = ui.Row().Key(key)
				}
				line.Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6), style.Align(style.Center)).Children(func() {
					if icon == nil {
						renderExecutorAvatar(c, meta, 18)
					} else {
						ui.Icon(icon).Style(style.FontSize(16), style.TextColor(ink), style.Shrink(0))
					}
					text := ui.Text(label).Style(style.FontSize(kit.RowFont), style.TextColor(ink), style.MinWidth(0), style.Grow(1), style.MaxLines(2), style.Ellipsis("…"))
					kit.Tooltip(c, text, cmp.Or(dest, label))
				})
			}
			if hasOwner {
				field("tasks_detail_owner", func() { row("owner", nil, meta.Name, "") })
			}
			if project != "" {
				field("tasks_detail_project", func() { row("project", icons.Folder, project, "") })
			}
			if item.Branch != "" {
				field("tasks_detail_branch", func() { row("branch", icons.GitBranch, item.Branch, "") })
			}
			if item.UpdatedAt > 0 {
				field("tasks_queue_updated", func() { row("at", icons.Clock, kit.FormatTimestampMs(item.UpdatedAt), "") })
			}
			if item.ExternalRefs.Len() > 0 {
				field("tasks_detail_sources", func() {
					for i := 0; i < item.ExternalRefs.Len(); i++ {
						ref := item.ExternalRefs.At(i)
						row(i, cmp.Or(icons.Brand(ref.Provider), icons.Inbox), cmp.Or(ref.Key, ref.ID), strings.TrimSpace(ref.URL))
					}
				})
			}
		})
	}
	heading := func() {
		title := strings.TrimSpace(item.Title)
		label := ui.Text(title).Key("dialog-title").Style(style.Width(style.Fill), style.MinWidth(0), style.FontSize(kit.PageTitleFont), style.LineHeight(1.45), style.TextColor(p.Foreground))
		if split {
			label.Style(style.MaxLines(2), style.Ellipsis("…"))
			kit.Tooltip(c, label, title)
		}
	}
	if !split {
		ui.ScrollView().Key("task-detail-scroll").Style(style.Width(style.Fill), style.MinHeight(0), style.Shrink(1)).Children(func() {
			ui.Column().Key("document").Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(18, inset, 22, inset)).Children(func() { heading(); body() })
			if hasProperties {
				properties()
			}
		})
		return
	}
	ui.Row().Key("columns").Style(style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Shrink(1), style.Align(style.Stretch)).Children(func() {
		ui.Column().Key("document").Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MinHeight(0)).Children(func() {
			ui.Column().Key("heading").Style(style.Width(style.Fill), style.Shrink(0), style.Padding(18, inset, 0, inset)).Children(heading)
			ui.ScrollView().Key("task-detail-scroll").Style(style.Width(style.Fill), style.MinHeight(0), style.Shrink(1), style.Padding(0, inset, 22, inset)).Children(body)
		})
		if hasProperties {
			ui.ScrollView().Key("aside").Style(style.Width(205), style.MinHeight(0), style.Shrink(0), style.BorderWidth(0, 0, 0, 1), style.BorderColor(p.WorkspaceBorder()), style.Background(p.Foreground.Alpha(.025))).Children(properties)
		}
	})
}

func renderDialogCriteria(c *ui.Context, items []string, props kit.MarkdownProps) {
	p := theme.Of(c)
	heading := i18n.T(c, "tasks_detail_criteria")
	ui.Column().Key("criteria").Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Margin(20, 0, 0, 0)).Children(func() {
		ui.Row().Key("heading").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(heading).Style(style.FontSize(kit.RowFont), style.TextColor(p.SecondaryInk()))
			kit.Tag(c, fmt.Sprint(len(items))).Style(style.Radius(5), style.Background(p.Secondary), style.TextColor(p.SecondaryInk()))
		})
		ui.Column().Key("criteria-list").Role(ui.RoleList).Label(fmt.Sprintf("%s %d", heading, len(items))).Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			for i, criterion := range items {
				ui.Row().Key(i).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(10), style.Align(style.Start)).Children(func() {
					ui.Box().Style(style.Width(5), style.Height(5), style.Radius(3), style.Background(p.SecondaryInk()), style.Margin(9, 2, 0, 2), style.Shrink(0))
					ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() { kit.Markdown(c, criterion, props).Key("text").Style(style.Width(style.Fill)) })
				})
			}
		})
	})
}
