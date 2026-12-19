//go:build mygo1

package resources

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (v *View) heading(c *ui.Context) {
	if v.section == "git" || v.client == nil || len(v.trees) < 2 || !v.rootView() {
		viewport.PageTitle(c, v.title(), v.Recovering)
		return
	}
	title := v.title()
	for _, tree := range v.trees {
		if tree["id"] == v.tree {
			title += "  " + treeLabel(tree)
		}
	}
	ui.Button(title+"  ▾").Style(s.Grow(1), s.Basis(0), s.Height(44), s.MaxLines(1), s.Ellipsis("…")).Disabled(func() bool { return v.signals.busy.Get() || v.signals.branch.Get() != "" }).Menu(func(m *ui.Menu) {
		for _, tree := range v.trees {
			id := wire.String(tree, "id")
			m.Item(wire.String(tree, "path")).Checked(id == v.tree).OnClick(v.event(func() { v.switchTree(id) }))
		}
	})
	if v.Recovering != nil {
		ui.Show(v.Recovering, func() { viewport.HeaderSpinner(c) })
	}
}
func (v *View) treeRows(c *ui.Context) {
	t := &s.Palette
	n := len(v.trees) + 1
	if v.hasIndex() && v.project != "" && wire.String(v.status, "head") != "" && !partial(v.status) {
		n++
	}
	viewport.CardList(c, v.list.scroll(), n, func(i int) {
		viewport.CardRow(c, i == 0, i == n-1).Children(func() {
			switch {
			case i == 0:
				gitLabel(c, i18n.T("worktree_project_list"), nil)
				if len(v.trees) == 0 {
					ui.Box().Style(s.Width(s.Fill), s.Padding(16)).Children(func() { note(c, i18n.T("worktree_no_information")) })
				}
			case i > len(v.trees):
				ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
					v.gitAdd(c, i18n.T("git_create_worktree"), true, func() { v.menu = "gitTree" })
				})
			default:
				tree := v.trees[i-1]
				id, name := wire.String(tree, "id"), treeFolder(tree)
				current := id == v.tree
				sub := wire.String(tree, "branch")
				if current {
					sub = v.branchName()
				}
				if sub == name || sub == "" && strings.HasSuffix(name, short(id)) {
					sub = ""
				} else if sub == "" {
					sub = wire.String(tree, "path")
				}
				ui.Row().Style(s.Width(s.Fill), s.Height(72), s.PaddingX(16), s.Gap(10), s.Align(s.Center)).Role(ui.RoleButton).Label(name).AccessSelected(current).Disabled(v.signals.busy).OnClick(v.event(func() {
					if current {
						v.selectTab(0)
						return
					}
					v.switchTree(id)
				})).Children(func() {
					if tree["main"] == true {
						tile(c, folderIcon, t.Accent)
					} else {
						ui.DynamicOn(c.Theme, func(theme *ui.Theme) { tile(c, folderIcon, theme.Accent.Mix(theme.Danger, .28)) })
					}
					ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(4)).Children(func() {
						text(c, name, 16, t.Text).Style(s.Ellipsis("…"))
						if sub != "" {
							text(c, sub, 14, t.TextMuted).Style(s.Ellipsis("…"))
						}
					})
					if tree["main"] == true {
						badge(c, i18n.T("worktree_main"), t.Accent)
					} else if current {
						badge(c, i18n.T("git_current"), t.Success)
					}
					arrow(c)
				})
				if i < len(v.trees) {
					divider(c)
				}
			}
		})
	})
}
