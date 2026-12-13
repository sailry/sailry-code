package resources

import (
	"path"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (v *View) confirmationSheet(c *ui.Context, a *confirmation) {
	t := c.Theme()
	_, h := c.Size()
	_, _, bottom, _ := c.SafeArea()
	height := float32(202)
	switch {
	case a.file:
		height = 228
	case a.branch:
		height = 219
	case strings.Contains(a.detail, "\n") || len([]rune(a.detail)) > 32:
		height = 226
	}
	cancel := func() {
		if v.ask == a {
			v.ask = nil
		}
	}
	viewport.Drawer(c.Key("confirm"), a.title, (height+bottom)/max(h, 1), cancel, func() {
		viewport.DrawerHeader(c, a.title, "", cancel)
		viewport.Scroll(c).FillWidth().Grow(1).Basis(0).Children(func() {
			sectionCard(c, func() {
				switch {
				case a.file:
					ui.Row(c).FillWidth().Padding(13, 16).Gap(12).AlignItems(ui.Center).Children(func() {
						fileGlyph(c, a.detail, false)
						ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
							ui.Text(c, path.Base(a.detail)).FillWidth().FontSize(15).TextColor(t.Text)
							if parent := v.documentLocation(a.detail); parent != "" {
								ui.Text(c, parent).FillWidth().FontSize(14).TextColor(t.TextMuted)
							}
						})
					})
				case a.branch:
					ui.Row(c).FillWidth().Padding(13, 16).Gap(12).AlignItems(ui.Center).Children(func() {
						tile(c, branchIcon, t.Accent)
						ui.Text(c, a.detail).Font("monospace").FontSize(14).Grow(1).Basis(0).TextColor(t.Text)
					})
				default:
					ui.Text(c, a.detail).FontSize(15).TextColor(t.TextMuted).FillWidth().Padding(13, 16)
				}
			})
		})
		ui.Row(c).FillWidth().Gap(12).Height(48).Shrink(0).Children(func() {
			if ui.Button(c, i18n.T("common_cancel")).Grow(1).Basis(0).Height(48).Radius(16).Clicked() {
				cancel()
			}
			label := a.button
			if label == "" {
				label = i18n.T("common_confirm")
			}
			apply := func() {
				if v.ask == a {
					v.ask = nil
					a.apply()
				}
			}
			if a.destructive != "" {
				ui.Box(c).Grow(1).Basis(0).Height(48).Radius(16).Background(t.Danger.Alpha(.085)).
					Role(ui.RoleButton).Label(a.destructive).Center().OnClick(apply).Children(func() { text(c, a.destructive, 15, t.Danger).Ellipsis("…") })
			} else if primary(c, label).Grow(1).Basis(0).Height(48).Radius(16).Clicked() {
				apply()
			}
		})
	})
}

func (v *View) documentLocation(name string) string {
	parent := v.projectName
	if tree := v.treeName(); tree != "" && tree != parent {
		if parent != "" {
			parent += " / "
		}
		parent += tree
	}
	if dir := parentFolder(name); dir != "" {
		if parent != "" {
			parent += " / "
		}
		parent += dir
	}
	return parent
}
