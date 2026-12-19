//go:build !mygo1

package resources

import (
	"strings"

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
	ui.Button(c, title+"  ▾").Grow(1).Basis(0).Height(44).MaxLines(1).Ellipsis("…").Disabled(v.busy || v.newBranch != "").Menu(func(m *ui.Menu) {
		for _, tree := range v.trees {
			id := wire.String(tree, "id")
			if m.Item(wire.String(tree, "path")).Checked(id == v.tree).Chosen() {
				v.switchTree(id)
			}
		}
	})
	if v.Recovering != nil && v.Recovering() {
		viewport.HeaderSpinner(c)
	}
}
func (v *View) treeRows(c *ui.Context) {
	t := c.Theme()
	n := len(v.trees) + 1
	if v.writable() && v.project != "" && wire.String(v.status, "head") != "" && !partial(v.status) {
		n++
	}
	viewport.CardList(c, &v.list, n, func(i int) {
		viewport.CardRow(c, i == 0, i == n-1).Children(func() {
			switch {
			case i == 0:
				gitLabel(c, i18n.T("worktree_project_list"), nil)
				if len(v.trees) == 0 {
					ui.Box(c).FillWidth().Padding(16).Children(func() { note(c, i18n.T("worktree_no_information")) })
				}
			case i > len(v.trees):
				ui.Column(c).FillWidth().Padding(12).Children(func() {
					gitAdd(c, i18n.T("git_create_worktree"), true, func() { v.menu = "gitTree" })
				})
			default:
				tree := v.trees[i-1]
				id, name := wire.String(tree, "id"), treeFolder(tree)
				current := id == v.tree
				ink := t.Accent
				if tree["main"] != true {
					ink = t.Accent.Mix(t.Danger, .28)
				}
				sub := wire.String(tree, "branch")
				if current {
					sub = v.branchName()
				}
				if sub == name || sub == "" && strings.HasSuffix(name, short(id)) {
					sub = ""
				} else if sub == "" {
					sub = wire.String(tree, "path")
				}
				ui.Row(c).FillWidth().Height(72).PaddingX(16).Gap(10).AlignItems(ui.Center).
					Role(ui.RoleButton).Label(name).AccessSelected(current).Disabled(v.busy).OnClick(func() {
					if current {
						v.selectTab(0)
						return
					}
					v.switchTree(id)
				}).Children(func() {
					tile(c, folderIcon, ink)
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
						text(c, name, 16, t.Text).Ellipsis("…")
						if sub != "" {
							text(c, sub, 14, t.TextMuted).Ellipsis("…")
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
