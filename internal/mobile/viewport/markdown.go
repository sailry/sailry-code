package viewport

import (
	"fmt"
	"reflect"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sailry/sailry-code/internal/reportblock"
)

func markdownOptions(base *ui.Theme, th *markdown.Theme) *markdown.Options {
	origBG, origBorder, origMuted := th.CodeBlockBackground, th.CodeBlockBorder, th.Muted
	return &markdown.Options{Theme: th, WrapCode: true, Code: map[string]func(*markdown.CodeBlockView){
		"report": func(block *markdown.CodeBlockView) {
			// MyGo streams text into the mounted code block. Leave it in place
			// until the JSON forms a report, including across invalid chunks.
			parsed := ui.NewMemoFunc(func() reportblock.Report {
				raw := strings.TrimSpace(block.Code())
				if !strings.HasSuffix(raw, "}") {
					return reportblock.Report{}
				}
				report, _ := reportblock.Parse(raw)
				return report
			}, func(a, b reportblock.Report) bool {
				if len(a.Projects) == 0 || len(b.Projects) == 0 {
					return len(a.Projects) == len(b.Projects)
				}
				return reflect.DeepEqual(a, b)
			})
			ui.Dynamic(func() {
				if report := parsed.Get(); len(report.Projects) > 0 {
					renderReport(report, nil)
				} else {
					markdown.DefaultCodeBlock(block)
				}
			})
		},
	}, CodeBlock: func(block *markdown.CodeBlockView) {
		c := ui.Current()
		color := func(get func(*markdown.Theme) s.Color) func() s.Color {
			if c == nil {
				return func() s.Color { return get(th) }
			}
			return func() s.Color {
				cur := c.Theme()
				if th.CodeBlockBackground == origBG && th.CodeBlockBorder == origBorder && th.Muted == origMuted && cur != base {
					return get(Markdown(cur).Theme)
				}
				return get(th)
			}
		}
		box := ui.Column().Direction(ui.LeftToRight).Role(ui.RoleGroup).Style(s.Width(s.Fill),
			s.Background(color(func(t *markdown.Theme) s.Color { return t.CodeBlockBackground })),
			s.BorderWidth(1),
			s.BorderColor(color(func(t *markdown.Theme) s.Color { return t.CodeBlockBorder })),
			s.Radius(th.CodeBlockRadius), s.Overflow(s.Clip))
		if block.Language != "" {
			box.Label(block.Language)
		}
		box.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(0, 6, 0, th.FontSize*th.CodeBlockPadding), s.Gap(6)).Children(func() {
				ui.Text(block.Language).Style(flexColumn, singleLine, s.FontSize(14), s.TextColor(color(func(t *markdown.Theme) s.Color { return t.Muted }))).Unselectable()
				block.CopyButton().Style(s.MinHeight(44), s.MinWidth(44), s.Shrink(0))
			})
			block.Body()
		})
	}}
}

// RenderReport renders complete report fences and optionally exposes the
// mounted labels to the chat's text selector. Invalid or unfinished fences
// remain ordinary code until their JSON becomes a report.
func RenderReport(code string, onText func(ui.Element, string, s.Attr)) bool {
	report, ok := reportblock.Parse(code)
	if !ok {
		return false
	}
	renderReport(report, onText)
	return true
}

func renderReport(report reportblock.Report, observe reportText) {
	c := ui.Current()
	ui.Column().Key("lead-report").Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		for i, project := range report.Projects {
			if i > 0 {
				ui.Box().Key(fmt.Sprintf("divider-%d", i)).Style(s.Width(s.Fill), s.Height(1), s.Background(s.Palette.Border))
			}
			ui.Column().Key(fmt.Sprintf("project-%d", i)).Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.Row().Key("heading").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					observe.label("name", reportName(project), s.FontSize(15), s.Of(s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0)))
					if health := mobileReportHealth(project.Health); health != "" {
						observe.label("health", health, s.Of(s.FontSize(14), s.SingleLine(true)),
							s.Of(s.TextColor(func() s.Color { return reportInk(c.Theme(), project.Health) }), s.Shrink(0)))
					}
				})
				if summary := strings.TrimSpace(project.Summary); summary != "" {
					observe.label("summary", summary, s.Of(s.FontSize(15), s.LineHeight(1.45)), s.Of(s.Width(s.Fill), s.TextColor(s.Palette.Text)))
				}
				renderReportLists(observe, project)
			})
		}
	})
}

type reportText func(ui.Element, string, s.Attr)

// ShapeText requires constant typography. Only the mounted label binds
// reactive theme colors and participates in the surrounding layout.
func (observe reportText) label(key, text string, typography, view s.Attr) {
	el := ui.Text(text).Key(key).Style(typography, view)
	if observe != nil && text != "" {
		observe(el, text, typography)
	}
}

func renderMobileReportList(observe reportText, key, title string, clean []string) {
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
		observe.label("label", title, s.FontSize(14), s.TextColor(s.Palette.TextMuted))
		for i, item := range clean {
			observe.label(fmt.Sprintf("item-%d", i), "• "+item, s.Of(s.FontSize(15), s.LineHeight(1.4)), s.Of(s.Width(s.Fill), s.TextColor(s.Palette.Text)))
		}
	})
}
