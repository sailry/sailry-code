//go:build !mygo1

package viewport

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sailry/sailry-code/internal/reportblock"
)

func markdownOptions(th *markdown.Theme) *markdown.Options {
	return &markdown.Options{Theme: th, WrapCode: true, Code: map[string]func(*ui.Context, *markdown.CodeBlockView){
		"report": func(c *ui.Context, block *markdown.CodeBlockView) {
			report, ok := reportblock.Parse(block.Code())
			if !ok {
				markdown.DefaultCodeBlock(c, block)
				return
			}
			renderLeadReport(c, report)
		},
	}, CodeBlock: func(c *ui.Context, block *markdown.CodeBlockView) {
		box := ui.Column(c).FillWidth().Direction(ui.LeftToRight).Background(th.CodeBlockBackground).
			Border(1, th.CodeBlockBorder).Radius(th.CodeBlockRadius).Clip().Role(ui.RoleGroup)
		if block.Language != "" {
			box.Label(block.Language)
		}
		box.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(0, 6, 0, th.FontSize*th.CodeBlockPadding).Gap(6).Children(func() {
				ui.Text(c, block.Language).Grow(1).Basis(0).MinWidth(0).SingleLine().Ellipsis("…").FontSize(14).TextColor(th.Muted).Unselectable()
				block.CopyButton(c).MinHeight(44).MinWidth(44).Shrink(0)
			})
			block.Body(c)
		})
	}}
}

func renderLeadReport(c *ui.Context, report reportblock.Report) {
	t := c.Theme()
	ui.Column(c.Key("lead-report")).FillWidth().Gap(10).Children(func() {
		for i, project := range report.Projects {
			if i > 0 {
				ui.Box(c.Key(fmt.Sprintf("divider-%d", i))).FillWidth().Height(1).Background(t.Border)
			}
			ui.Column(c.Key(fmt.Sprintf("project-%d", i))).FillWidth().Gap(6).Children(func() {
				ui.Row(c.Key("heading")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c.Key("name"), reportName(project)).FontSize(15).TextColor(t.Text).Grow(1).MinWidth(0)
					if health := mobileReportHealth(project.Health); health != "" {
						ink := reportInk(t, project.Health)
						ui.Text(c.Key("health"), health).FontSize(14).SingleLine().TextColor(ink).Shrink(0)
					}
				})
				if summary := strings.TrimSpace(project.Summary); summary != "" {
					ui.Text(c.Key("summary"), summary).FillWidth().FontSize(15).LineHeight(1.45).TextColor(t.Text)
				}
				renderReportLists(c, project)
			})
		}
	})
}

func renderMobileReportList(c *ui.Context, key, title string, clean []string) {
	t := c.Theme()
	ui.Column(c.Key(key)).FillWidth().Gap(3).Children(func() {
		ui.Text(c.Key("label"), title).FontSize(14).TextColor(t.TextMuted)
		for i, item := range clean {
			ui.Text(c.Key(fmt.Sprintf("item-%d", i)), "• "+item).FillWidth().FontSize(15).LineHeight(1.4).TextColor(t.Text)
		}
	})
}
