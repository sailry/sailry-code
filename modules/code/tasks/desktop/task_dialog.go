//go:build !mygo1

package desktop

import (
	"cmp"
	"fmt"
	"strings"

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
	w, _ := c.Size()
	return w-48 >= taskDialogSplitWidth
}

// The document and properties share the available height. Only the body
// scrolls, leaving the task identity and decision controls in place.
func renderTaskDialogBody(c *ui.Context, bv *boardView, item service.Item, project string, inset float32, body func()) {
	p := theme.Of(c)
	w, _ := c.Size()
	meta, known := bv.executorInfo(cmp.Or(item.ContactExecutor(), item.SourceGroup))
	hasOwner := known && meta.Name != ""
	hasProperties := hasOwner || project != "" || item.UpdatedAt > 0 || item.Branch != "" || item.ExternalRefs.Len() > 0
	split := wideTaskDialog(c)
	properties := func() {
		attrs := ui.Column(c.Key("properties")).FillWidth().MinWidth(0).Gap(16).Padding(18, 20)
		if !split {
			attrs.Row().Wrap().AlignItems(ui.Start).Padding(16, inset).BorderWidth(1, 0, 0, 0).BorderColor(p.WorkspaceBorder()).Background(p.Foreground.Alpha(.025))
		}
		attrs.Children(func() {
			field := func(key string, value func()) {
				group := ui.Column(c.Key(key)).MinWidth(0).Gap(4)
				if !split && w >= 432 {
					group.WidthPercent(46)
				} else {
					group.FillWidth()
				}
				group.Children(func() {
					ui.Text(c.Key("label"), i18n.T(c, key)).FontSize(kit.RowFont).TextColor(p.SecondaryInk()).FillWidth()
					value()
				})
			}
			row := func(key any, icon *ui.SVG, label, dest string) {
				ink := p.Foreground
				var line ui.Element
				if ui.SafeToOpen(dest) {
					ink = p.Primary
					line = ui.ButtonBase(c.Key(key)).Label(label).MinHeight(32).Justify(ui.Start).Cursor(ui.CursorPointer).OnClick(func() { c.OpenURL(dest) })
					if line.Hovered() {
						line.Background(p.Hover).Radius(p.Radius)
					}
				} else {
					line = ui.Row(c.Key(key))
				}
				line.FillWidth().MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
					if icon == nil {
						renderExecutorAvatar(c, meta, 18)
					} else {
						ui.Icon(c, icon).FontSize(16).TextColor(ink).Shrink(0)
					}
					text := ui.Text(c, label).FontSize(kit.RowFont).TextColor(ink).MinWidth(0).Grow(1).MaxLines(2).Ellipsis("…")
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
		label := ui.Text(c.Key("dialog-title"), title).FillWidth().MinWidth(0).FontSize(kit.PageTitleFont).LineHeight(1.45).TextColor(p.Foreground)
		if split {
			label.MaxLines(2).Ellipsis("…")
			kit.Tooltip(c, label, title)
		}
	}
	if !split {
		ui.Scroll(c.Key("task-detail-scroll")).FillWidth().MinHeight(0).Shrink(1).Children(func() {
			ui.Column(c.Key("document")).FillWidth().MinWidth(0).Padding(18, inset, 22, inset).Children(func() { heading(); body() })
			if hasProperties {
				properties()
			}
		})
		return
	}
	ui.Row(c.Key("columns")).FillWidth().MinWidth(0).MinHeight(0).Shrink(1).AlignItems(ui.Stretch).Children(func() {
		ui.Column(c.Key("document")).Grow(1).Basis(0).MinWidth(0).MinHeight(0).Children(func() {
			ui.Column(c.Key("heading")).FillWidth().Shrink(0).Padding(18, inset, 0, inset).Children(heading)
			ui.Scroll(c.Key("task-detail-scroll")).FillWidth().MinHeight(0).Shrink(1).Padding(0, inset, 22, inset).Children(body)
		})
		if hasProperties {
			ui.Scroll(c.Key("aside")).Width(205).MinHeight(0).Shrink(0).BorderWidth(0, 0, 0, 1).BorderColor(p.WorkspaceBorder()).Background(p.Foreground.Alpha(.025)).Children(properties)
		}
	})
}

func renderDialogCriteria(c *ui.Context, items []string, props kit.MarkdownProps) {
	p := theme.Of(c)
	heading := i18n.T(c, "tasks_detail_criteria")
	ui.Column(c.Key("criteria")).FillWidth().MinWidth(0).Gap(8).Margin(20, 0, 0, 0).Children(func() {
		ui.Row(c.Key("heading")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, heading).FontSize(kit.RowFont).TextColor(p.SecondaryInk())
			kit.Tag(c, fmt.Sprint(len(items))).Radius(5).Background(p.Secondary).TextColor(p.SecondaryInk())
		})
		ui.Column(c.Key("criteria-list")).Role(ui.RoleList).Label(fmt.Sprintf("%s %d", heading, len(items))).FillWidth().Gap(6).Children(func() {
			for i, criterion := range items {
				ui.Row(c.Key(i)).FillWidth().MinWidth(0).Gap(10).AlignItems(ui.Start).Children(func() {
					ui.Box(c).Size(5, 5).Radius(3).Background(p.SecondaryInk()).Margin(9, 2, 0, 2).Shrink(0)
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() { kit.Markdown(c.Key("text"), criterion, props).FillWidth() })
				})
			}
		})
	})
}
