package resources

import (
	"maps"
	"path"
	"strings"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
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
		v.cancelRefresh()
		v.files = files{}
		v.git = git{tab: v.tab, exampleRepo: v.exampleRepo, treeDrafts: drafts, message: drafts[id]}
		v.rowsRevision++
		v.list = listState{}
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
