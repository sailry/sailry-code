package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func projectMenu(c *ui.Context, menu *ui.Menu, project *native.Project, current func() bool) {
	pr := viewOf(project)
	if !pr.liveState().Known {
		pr.inspectGit()
	}
	if !pr.gitWritable() {
		return
	}
	menu.Item(i18n.T(c, "git_manage_branches")).OnClick(func() { pr.openBranchPicker(c, current) })
}

func (pr *repository) checkoutControl(c *ui.Context, inMenu bool, context native.GitComposerContext) {
	b := pr.bindings()
	type checkout struct {
		directory bool
		branch    string
	}
	ui.DynamicOn(func() checkout {
		b.status.Get()
		return checkout{pr.liveState().Kind == string(protocol.RepositoryKindDirectory), pr.Data.Repo.Branch}
	}, func(state checkout) {
		if state.directory {
			return
		}
		current := state.branch
		label := context.Base
		if label == "" {
			label = current
		}
		if label == "" {
			label = i18n.T(c, "git_detached")
		}
		available := context.Draft || current != ""
		kit.MenuButton(c, "git-composer-branch/"+pr.host.Worktree.String(), func(button ui.Element) {
			native.ComposerContextButton(c, button.Disabled(!context.Enabled || !available), icons.Network, label, inMenu)
		}, func(menu *kit.Menu) {
			b.refs.Get()
			if !context.Draft {
				if current != "" && menu.Item(i18n.T(c, "git_copy_branch")).Icon(icons.Copy).Chosen() {
					c.WriteClipboard(current)
				}
				if context.ForkBase != nil && len(pr.Data.Repo.Branches) != 0 {
					menu.Submenu(i18n.T(c, "git_fork_from_branch"), func(m *kit.Menu) {
						for _, branch := range pr.Data.Repo.Branches {
							if usableBranch(branch) && m.Item(branch.Name).Chosen() {
								context.ForkBase(c, branch.Name, branch.Commit)
							}
						}
					})
				}
				return
			}
			count, remote := 0, false
			for _, branch := range pr.Data.Repo.Branches {
				if !usableBranch(branch) {
					continue
				}
				if branch.Remote {
					remote = true
					continue
				}
				if count >= 100 && branch.Name != current && branch.Name != label {
					continue
				}
				count++
				if menu.Item(branch.Name).Checked(branch.Name == label).Chosen() {
					pr.selectConversationBranch(context, branch)
				}
			}
			if context.SelectBase == nil {
				return
			}
			if remote {
				menu.Submenu(i18n.T(c, "git_remote_branches"), func(m *kit.Menu) {
					count := 0
					for _, branch := range pr.Data.Repo.Branches {
						if !branch.Remote || !usableBranch(branch) || count >= 100 && branch.Name != label {
							continue
						}
						count++
						if m.Item(branch.Name).Checked(branch.Name == label).Chosen() {
							pr.selectConversationBranch(context, branch)
						}
					}
				})
			}
			menu.Separator()
			if menu.Item(i18n.T(c, "git_new_branch")).Icon(icons.Plus).Chosen() {
				pr.startConversationBranch(context)
			}
		}, kit.MenuOptions{At: s.AnchorTopStart, Self: s.AnchorBottomStart})
	})
}
