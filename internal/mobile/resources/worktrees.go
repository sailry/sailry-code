package resources

import (
	"maps"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// Limit the selector to worktrees supplied by the current host and project.
func (v *View) register(tree object) bool {
	id := wire.String(tree, "id")
	if v.project == "" || id == "" || tree["project"] != v.project {
		return false
	}
	for _, existing := range v.trees {
		if existing["id"] == id {
			return false
		}
	}
	// Keep branch hints local. Overview rows may be shared with the live inbox.
	if v.client != nil {
		tree = maps.Clone(tree)
	}
	v.trees = append(v.trees, tree)
	return true
}

func (v *View) rootView() bool {
	return v.menu == "" && v.section != "ports" && v.file == nil && v.diff == nil && v.commit == nil && v.branch == nil && v.ask == nil && v.pending == nil
}

func treeLabel(tree object) string {
	if tree["main"] == true {
		return i18n.T("worktree_main")
	}
	return treeFolder(tree)
}

func (v *View) switchTree(id string) {
	if v.busy || v.newBranch != "" || !v.rootView() || v.tree == id || v.client == nil && v.sample == nil {
		return
	}
	for _, tree := range v.trees {
		if wire.String(tree, "id") != id || tree["project"] != v.project {
			continue
		}
		// Unstaging the last file hides the editor. An unfinished message
		// must not lock the user in that worktree or leak to a different one.
		drafts := v.treeDrafts
		if v.message != "" {
			if drafts == nil {
				drafts = make(map[string]string)
			}
			drafts[v.tree] = v.message
		} else {
			delete(drafts, v.tree)
		}
		v.tree = id
		v.files = files{}
		v.git = git{tab: v.tab, exampleRepo: v.exampleRepo, treeDrafts: drafts, message: drafts[id]}
		v.list = ui.ListState{}
		if v.section == "git" {
			if v.client == nil {
				v.exampleGit()
			} else {
				v.inspect()
			}
		} else {
			v.directory("", nil)
		}
		return
	}
}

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

func (v *View) createWorktree() {
	branch := strings.TrimSpace(v.newBranch)
	head := wire.String(v.status, "head")
	if branch == "" || head == "" || v.project == "" || !v.writable() || partial(v.status) {
		return
	}
	data := object{"source": v.tree, "project": v.project, "branch": branch, "expected_head": head, "expected_index": v.status["index_revision"], "include_changes": false}
	v.confirm(i18n.T("worktree_create_clean"), branch+"  "+short(head)+"\n"+i18n.T("worktree_keep_changes"), func() {
		created := func(tree object) {
			if !v.register(tree) {
				v.issue = i18n.T("worktree_check_on_computer")
				return
			}
			v.trees[len(v.trees)-1]["branch"] = branch
			v.newBranch, v.menu = "", ""
			v.inspect()
		}
		if v.client == nil {
			v.exampleGitCall("create_managed_worktree", data, created)
			return
		}
		v.run(object{"kind": "create_managed_worktree", "data": data}, true, created)
	})
}

func treeFolder(tree object) string {
	name := path.Base(strings.ReplaceAll(wire.String(tree, "path"), "\\", "/"))
	id := wire.String(tree, "id")
	if name == "" || name == "." || name == "/" || name == id {
		if branch := wire.String(tree, "branch"); branch != "" {
			return branch
		}
		return i18n.With("worktree_short_name", "id", short(id))
	}
	return name
}

func (v *View) treeName() string {
	for _, tree := range v.trees {
		if tree["id"] == v.tree {
			return treeFolder(tree)
		}
	}
	if v.sample != nil && v.project == "atlas" {
		return "harbor-api"
	}
	return v.projectName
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
