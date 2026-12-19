package desktop

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func usableBranch(branch native.WorkspaceBranch) bool {
	return branch.Name != "" && len(branch.Name) <= 480 && !strings.ContainsFunc(branch.Name, unicode.IsControl)
}

func (pr *repository) selectConversationBranch(context native.GitComposerContext, branch native.WorkspaceBranch) {
	if !branch.Remote && context.SelectCheckout != nil && context.SelectCheckout(branch.Name) {
		return
	}
	if context.SelectBase != nil && branch.Commit != "" {
		context.SelectBase(branch.Name, "sailry/"+protocol.NewWorktreeID().String()[:8], branch.Commit)
	}
}

func (pr *repository) startConversationBranch(context native.GitComposerContext) {
	if pr.host.ShowOverlay == nil || pr.status.Head == nil {
		return
	}
	head := *pr.status.Head
	pr.showPickerOverlay(context.Current)
	pr.Prompt("git_new_branch", []string{"settings_name"}, []string{""}, func(values []string, done func(bool)) {
		branch := strings.TrimSpace(values[0])
		if branch == "" {
			done(false)
			return
		}
		done(context.SelectBase(branch, branch, head))
	})
}

func (pr *repository) openBranchPicker(c *ui.Context, current func() bool) {
	if pr.host.ShowOverlay == nil {
		return
	}
	pr.showPickerOverlay(current)
	menus := pr.menus(c)
	menus.choose("git_manage_branches", menus.management(), "git_manage_branches").run(c)
}

func (pr *repository) showPickerOverlay(current func() bool) {
	pr.host.ShowOverlay(func(c *ui.Context) bool {
		if current != nil && !current() {
			return false
		}
		pr.GitDialogs(c)
		pr.ActionDialog(c)
		return pr.view.picker.open || pr.view.confirm.open || pr.HasActionPrompt()
	}, func() { pr.view.picker, pr.view.confirm = picker{}, confirm{}; pr.changed(gitDialogs) })
}

func summarizeChanges(status protocol.GitStatus) *native.WorkspaceChanges {
	if status.Kind == protocol.RepositoryKindDirectory {
		return nil
	}
	value := &native.WorkspaceChanges{Files: len(status.Entries)}
	entries := slices.Clone(status.Entries)
	slices.SortStableFunc(entries, func(a, b protocol.GitEntry) int {
		var am, bm uint64
		if a.ModifiedMs != nil {
			am = *a.ModifiedMs
		}
		if b.ModifiedMs != nil {
			bm = *b.ModifiedMs
		}
		return cmp.Or(cmp.Compare(bm, am), cmp.Compare(a.Path, b.Path))
	})
	for _, entry := range entries {
		value.Added += int(entry.Diff.Additions)
		value.Removed += int(entry.Diff.Deletions)
	}
	for _, entry := range entries[:min(len(entries), native.RecentChanges)] {
		status := workspaceChange(entry.Unstaged)
		if status == "" {
			status = workspaceChange(entry.Staged)
		}
		if entry.Untracked {
			status = "A"
		}
		value.Recent = append(value.Recent, native.WorkspaceChangedFile{Path: entry.Path, Status: status, Added: int(entry.Diff.Additions), Removed: int(entry.Diff.Deletions)})
	}
	return value
}
