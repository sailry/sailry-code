package desktop

import (
	"slices"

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
		choices := ui.NewMemoFunc(func() []native.WorkspaceBranch {
			b.refs.Get()
			return slices.Clone(pr.Data.Repo.Branches)
		}, func(a, b []native.WorkspaceBranch) bool {
			return slices.EqualFunc(a, b, func(x, y native.WorkspaceBranch) bool {
				return x.Name == y.Name && x.Remote == y.Remote && x.Commit == y.Commit
			})
		})
		showBranches := func(menu *kit.Menu) {
			branches := choices.Get()
			if !context.Draft {
				if len(branches) != 0 {
					menu.Submenu(i18n.T(c, "git_fork_from_branch"), func(m *kit.Menu) {
						for _, branch := range branches {
							if usableBranch(branch) && m.Item(branch.Name).Chosen() {
								context.ForkBase(c, branch.Name, branch.Commit)
							}
						}
					})
				}
				return
			}
			count, remote := 0, false
			for _, branch := range branches {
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
					for _, branch := range branches {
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
		}
		kit.MenuButton(c, "git-composer-branch/"+pr.host.Worktree.String(), func(button ui.Element) {
			native.ComposerContextButton(c, button.Disabled(!context.Enabled || !available), icons.Network, label, inMenu)
		}, func(menu *kit.Menu) {
			if !context.Draft && current != "" && menu.Item(i18n.T(c, "git_copy_branch")).Icon(icons.Copy).Chosen() {
				c.WriteClipboard(current)
			}
			if !context.Draft && context.ForkBase == nil {
				return
			}
			// Refs can arrive while the menu is open. Keep the trigger and
			// copy action mounted while the branch choices catch up.
			menu.DynamicTail(showBranches)
		}, kit.MenuOptions{At: s.AnchorTopStart, Self: s.AnchorBottomStart})
	})
}
