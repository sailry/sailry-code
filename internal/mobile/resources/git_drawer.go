package resources

import (
	"path"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

var (
	pullIcon = outline("M20 12H4m7 7-7-7 7-7")
	pushIcon = outline("M12 20V4m-7 7 7-7 7 7")
)

func (v *View) openRemote() {
	if v.busy || v.detailOpen() {
		return
	}
	v.menu = "gitRemote"
	if v.status != nil && v.status["kind"] != "directory" && v.branches == nil {
		v.gitCall("list_git_branches", false, object{}, v.setBranches)
	}
}

func (v *View) gitTitle() string {
	switch v.menu {
	case "gitRemote":
		return i18n.T("git_remote_actions")
	case "gitBranch":
		return i18n.T("git_create_branch")
	case "gitTree":
		return i18n.T("git_create_worktree")
	case "gitFiles":
		return i18n.T("diff_changed_files")
	case "gitCommit":
		if v.review != nil {
			return v.review.title
		}
	}
	switch {
	case v.diff != nil:
		return path.Base(wire.String(v.diff, "path"))
	case v.commit != nil:
		return i18n.T("git_commit_details")
	case v.branch != nil:
		return wire.String(v.branch, "name")
	}
	return ""
}

func (v *View) backGit() bool {
	if v.busy {
		return v.detailOpen()
	}
	switch {
	case v.menu != "":
		if v.menu == "gitBranch" || v.menu == "gitTree" {
			v.newBranch = ""
		}
		v.menu, v.review = "", nil
	case v.diff != nil:
		v.showDiff(nil)
		if files := wire.Objects(v.commit, "files"); len(files) > 0 {
			v.preparePatch(files[0])
		}
	case v.commit != nil:
		v.commit, v.lines = nil, nil
		v.commitList, v.diffList = listState{}, listState{}
	case v.branch != nil:
		v.branch = nil
	default:
		return false
	}
	v.issue = ""
	return true
}

// Keep the payload captured by commitStaged, including its original guards.
// The review has a dedicated layout so all staged files can be checked.
func (v *View) reviewCommit() {
	if v.detailOpen() || len(v.staged) == 0 {
		return
	}
	v.commitStaged()
	if v.ask != nil {
		v.menu, v.review, v.ask = "gitCommit", v.ask, nil
		v.commitList = listState{}
	}
}

func (v *View) gitActionSheet() bool {
	return v.section == "git" && v.pending == nil && v.file == nil && (v.menu != "" || v.branch != nil)
}
