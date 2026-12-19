package desktop

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

// allChanges is the item of the diff of every change (Diff, the git
// plugin's combined document); no path starts with ":".
const (
	allChanges            = ":changes"
	combinedAutoOpenLimit = 20

	// The host insets the Git viewport. Keep just one gutter for row content.
	gitRowInset = native.GitRowInset
)

// stagePaths are the paths Stage sends for entries. A conflicted file is
// staged only as the file of its own row, which records its resolution; a
// folder, a group and Stage all leave each conflict to be resolved by itself.
func (pr *repository) stagePaths(entries []native.WorkspaceChange, file bool) []string {
	var out []string
	for _, e := range entries {
		if pr.canStage(e, file) {
			out = append(out, e.Path)
		}
	}
	return out
}

func (pr *repository) canStage(e native.WorkspaceChange, file bool) bool {
	return (e.Unstaged != "" || e.Untracked) && (file || !pr.gitConflicted(e.Path))
}

// A frame needs only the checkbox state. Materialize the action paths on input.
func (pr *repository) stageState(row *changeRow) (checked, mixed, enabled bool) {
	hasConflicts := pr.live() && len(pr.liveState().Conflicts) > 0
	var staged, allStaged, stageable bool
	if !hasConflicts || row.entry != nil {
		// Conflict-free rows and individual file rows use the O(1) precomputed
		// bottom-up summary (a conflicted file is still stageable on its own row).
		staged = row.hasStaged
		allStaged = row.allStaged
		stageable = row.hasStageable
	} else {
		allStaged = row.allStaged
		staged = row.hasStaged
		row.visitChanges(func(e native.WorkspaceChange) bool {
			if pr.canStage(e, false) {
				stageable = true
				return false
			}
			return true
		})
	}
	scope := row.scope()
	checked = scope == "staged" || scope == "all" && allStaged
	mixed = scope == "all" && !checked && staged
	if checked {
		return checked, mixed, staged
	}
	return checked, mixed, stageable
}

// showChange opens a change's diff in scope.
func (pr *repository) showChange(path, scope string) {
	pr.Git.Show(path)
	pr.Git.SetScope(scope)
	pr.changed(gitSelection)
	pr.readVisibleDiff(path, scope)
}

// source opens a changed file by its path in the project's tree.
func (pr *repository) source(path string, reveal func(string)) {
	if pr.live() {
		pr.Project.FileOpen(path)
		reveal(path)
		return
	}
	if root := pr.Data.Files; root != nil {
		if full, found := pr.Project.ResolveFilePath(root.Path + "/" + path); found {
			pr.Files.Show(full)
			reveal(full)
		}
	}
}

// toggleAmend starts amending the last commit, its message replacing the
// draft, or stops, the draft back.
func (pr *repository) toggleAmend() {
	v := &pr.view
	if !pr.gitHasHead() {
		return
	}
	defer pr.changed(gitDraft)
	v.amend = !v.amend
	if v.amend {
		v.draft = v.commit
		if pr.live() {
			v.commit = pr.liveState().HeadMessage
		} else {
			v.commit = pr.Data.Repo.Commits[0].Message
		}
	} else {
		v.commit, v.draft = v.draft, ""
	}
}

// commit is actions.js commit: it sets the options; starting to amend
// fills the message, and without a message there is nothing to commit
// yet. Committing would write the repository.
func (pr *repository) commit(c *ui.Context, scope string, amend, signoff bool, after string) {
	if !pr.gitCanCommit() {
		return
	}
	v := &pr.view
	entering := amend && !v.amend
	if entering {
		pr.toggleAmend()
	}
	v.amend, v.signoff, v.after = amend, signoff, after
	pr.changed(gitDraft)
	if entering || strings.TrimSpace(v.commit) == "" {
		return
	}
	pr.dispatch(c, native.GitAction{Kind: "git_commit", Message: v.commit, Scope: scope, Amend: amend, Signoff: signoff, SkipHooks: v.skip, After: after})
}

// commitBranch is the local branch at a commit, the current one first.
func commitBranch(cm native.WorkspaceCommit, current string) string {
	if slices.Contains(cm.Refs, "heads/"+current) {
		return current
	}
	for _, r := range cm.Refs {
		if name, ok := strings.CutPrefix(r, "heads/"); ok {
			return name
		}
	}
	return ""
}
