package viewport

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// Markdown shares phone typography and wrapping across conversations, plans,
// attachments and repository previews. Leave copying and highlighting to MyGo.
func Markdown(t *ui.Theme) *markdown.Options {
	th := markdown.DefaultTheme(t)
	th.FontSize = 16
	th.StrongWeight, th.LinkWeight = 400, 400
	for i := range th.Headings {
		th.Headings[i].Weight = 400
	}
	return &markdown.Options{Theme: th, WrapCode: true, CodeBlock: func(c *ui.Context, block *markdown.CodeBlockView) {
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
