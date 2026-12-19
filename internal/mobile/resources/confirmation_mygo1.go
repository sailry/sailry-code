//go:build mygo1

package resources

import (
	"path"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (v *View) confirmationSheet(c *ui.Context, a *confirmation) {
	t := &s.Palette
	h := c.Size().Peek().Height
	bottom := c.SafeArea().Peek().Bottom
	height := float32(202)
	switch {
	case a.file:
		height = 228
	case a.branch:
		height = 219
	case strings.Contains(a.detail, "\n") || len([]rune(a.detail)) > 32:
		height = 226
	}
	cancel := v.event(func() {
		if v.ask == a {
			v.ask = nil
		}
	})
	viewport.Drawer(c, a.title, (height+bottom)/max(h, 1), cancel, func() {
		viewport.DrawerHeader(c, a.title, "", cancel)
		viewport.Scroll(c).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0)).Children(func() {
			sectionCard(c, func() {
				switch {
				case a.file:
					ui.Row().Style(s.Width(s.Fill), s.Padding(13, 16), s.Gap(12), s.Align(s.Center)).Children(func() {
						fileGlyph(c, a.detail, false)
						ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(4)).Children(func() {
							ui.Text(path.Base(a.detail)).Style(s.Width(s.Fill), s.FontSize(15), s.TextColor(t.Text))
							if parent := v.documentLocation(a.detail); parent != "" {
								ui.Text(parent).Style(s.Width(s.Fill), s.FontSize(14), s.TextColor(t.TextMuted))
							}
						})
					})
				case a.branch:
					ui.Row().Style(s.Width(s.Fill), s.Padding(13, 16), s.Gap(12), s.Align(s.Center)).Children(func() {
						tile(c, branchIcon, t.Accent)
						ui.Text(a.detail).Style(s.Font("monospace"), s.FontSize(14), s.Grow(1), s.Basis(0), s.TextColor(t.Text))
					})
				default:
					ui.Text(a.detail).Style(s.FontSize(15), s.TextColor(t.TextMuted), s.Width(s.Fill), s.Padding(13, 16))
				}
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Height(48), s.Shrink(0)).Children(func() {
			ui.Button(i18n.T("common_cancel")).Style(s.Grow(1), s.Basis(0), s.Height(48), s.Radius(16)).OnClick(cancel)
			label := a.button
			if label == "" {
				label = i18n.T("common_confirm")
			}
			apply := v.event(func() {
				if v.ask == a {
					v.ask = nil
					a.apply()
				}
			})
			if a.destructive != "" {
				ui.Box().Style(s.Grow(1), s.Basis(0), s.Height(48), s.Radius(16), s.Background(t.Danger.Alpha(.085))).Role(ui.RoleButton).Label(a.destructive).Style(centered).OnClick(apply).Children(func() { text(c, a.destructive, 15, t.Danger).Style(s.Ellipsis("…")) })
			} else {
				primary(c, label).Style(s.Grow(1), s.Basis(0), s.Height(48), s.Radius(16)).OnClick(apply)
			}
		})
	})
}
