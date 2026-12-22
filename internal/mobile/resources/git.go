package resources

import (
	"fmt"
	"strings"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type git struct {
	tab                                             int
	status, history, branches, branch, diff, commit object
	message, newBranch                              string
	treeDrafts                                      map[string]string
	lines                                           []patchLine
	additions, deletions                            int
	staged, unstaged                                []object
	local, remote                                   []object
	diffEntry                                       object
	nextDiff                                        string
	review                                          *confirmation
	exampleRepo                                     *gitExample
	gutter                                          float32
}

func (v *View) gitCall(action string, write bool, input object, done func(object)) {
	if v.client == nil {
		if v.sample != nil && v.exampleRepo != nil && v.ctx.Err() == nil && !v.busy && v.pending == nil {
			v.issue = ""
			v.exampleGitCall(action, input, done)
		}
		return
	}
	v.run(v.moduleCommand("git", action, write, input), write, done)
}

func (v *View) moduleCommand(module, action string, write bool, input object) object {
	input["worktree"] = v.tree
	return object{"kind": "call_native_module", "data": object{"module": module, "scope": "profile", "read_only": !write, "action": action, "input": input}}
}

func (v *View) inspect() {
	v.gitCall("inspect_git", false, object{}, func(data object) {
		v.setStatus(data)
		v.history = nil
		v.setBranches(nil)
		v.selectTab(v.tab)
	})
}

func (v *View) selectTab(tab int) {
	if v.busy || v.detailOpen() || tab < 0 || tab > 3 {
		return
	}
	// A repeated tap can retry a missing read, but it must not replace the
	// active list. Status, log and branch results publish their own rows.
	if tab != v.tab {
		v.rowsRevision++
		v.list = listState{}
		v.tab = tab
	}
	if v.status == nil || v.status["kind"] == "directory" {
		return
	}
	if tab == 1 && v.history == nil {
		v.log(nil)
	}
	if tab == 2 && v.branches == nil {
		v.gitCall("list_git_branches", false, object{}, v.setBranches)
	}
}

func (v *View) log(cursor any) {
	v.gitCall("read_git_log", false, object{"limit": 100, "cursor": cursor}, func(data object) {
		entries := wire.Objects(data, "entries")
		if cursor != nil {
			entries = append(wire.Objects(v.history, "entries"), entries...)
		}
		data["entries"] = entries
		v.rowsRevision++
		v.history = data
	})
}

// Cache the two filtered lists on receipt. A file can appear in both,
// each with its own statistics and its own diff.
func (v *View) setStatus(data object) {
	v.rowsRevision++
	v.status, v.staged, v.unstaged = data, nil, nil
	if data != nil && v.client != nil {
		for _, tree := range v.trees {
			if tree["id"] == v.tree {
				tree["branch"] = wire.String(data, "branch")
				break
			}
		}
	}
	for _, e := range wire.Objects(data, "entries") {
		if e["unstaged"] != nil || e["untracked"] == true || e["conflicted"] == true {
			v.unstaged = append(v.unstaged, e)
		}
		if e["staged"] != nil {
			v.staged = append(v.staged, e)
		}
	}
}

func (v *View) setBranches(data object) {
	// Opening the remote menu can fetch branches over a live commit editor.
	if v.tab == 2 {
		v.rowsRevision++
	}
	v.branches, v.local, v.remote = data, nil, nil
	for _, b := range wire.Objects(data, "entries") {
		if b["remote"] == true {
			v.remote = append(v.remote, b)
		} else {
			v.local = append(v.local, b)
		}
	}
}

func (v *View) showDiff(data object) {
	v.diff, v.diffEntry, v.nextDiff = data, nil, ""
	v.preparePatch(data)
	if data == nil || v.commit != nil {
		return
	}
	// Resolve navigation once, not for every frame of the scrolling diff.
	group := v.unstaged
	if data["scope"] == "staged" {
		group = v.staged
	}
	name := wire.String(data, "path")
	for i, entry := range group {
		if entry["path"] == name {
			v.diffEntry = entry
			if len(group) > 1 {
				v.nextDiff = wire.String(group[(i+1)%len(group)], "path")
			}
			break
		}
	}
}

func (v *View) change(name, scope string) {
	if v.client == nil && v.sample == nil {
		v.exampleDiff()
		return
	}
	v.gitCall("read_git_diff", false, object{"path": name, "scope": scope}, func(data object) {
		if data["path"] != name || data["scope"] != scope {
			v.issue = i18n.T("git_unexpected_diff")
			return
		}
		v.showDiff(data)
	})
}

func (v *View) hasIndex() bool {
	return (v.client != nil || v.sample != nil && v.exampleRepo != nil) && wire.String(v.status, "index_revision") != ""
}

func (v *View) writable() bool {
	return v.hasIndex() && !v.busy && v.pending == nil
}

func (v *View) guard() object {
	return object{"expected_head": v.status["head"], "expected_branch": v.status["branch"], "expected_index": v.status["index_revision"]}
}

// Bind every action to the state shown at review time, even if a second
// device updates the branch or the index while confirmation is visible.
func (v *View) mutation(title, detail, action string, payload object) {
	if !v.writable() {
		return
	}
	v.confirm(title, detail, func() { v.applyMutation(action, payload) })
}

func (v *View) applyMutation(action string, payload object) {
	v.gitCall(action, true, payload, func(data object) {
		if action == "create_git_commit" {
			v.message = ""
		}
		if action == "create_git_branch" {
			v.newBranch = ""
		}
		v.menu, v.branch, v.commit, v.review = "", nil, nil, nil
		v.showDiff(nil)
		v.setStatus(nil)
		v.inspect()
	})
}

// Only a complete worktree diff can be discarded. If the index also
// contains changes the user must unstage them and review the combined diff.
func (v *View) discardKind(diff object) string {
	name := wire.String(diff, "path")
	if v.commit != nil || !v.hasIndex() || partial(v.status) || name == "" || diff["scope"] != "unstaged" || diff["binary"] != false || diff["truncated"] != false || wire.String(diff, "text") == "" {
		return ""
	}
	e := v.diffEntry
	if e["path"] != name || e["conflicted"] != false || e["staged"] != nil {
		return ""
	}
	if e["untracked"] == true {
		return "trash"
	}
	if e["untracked"] == false && (e["unstaged"] == "modified" || e["unstaged"] == "deleted") && wire.String(v.status, "head") != "" {
		return "discard"
	}
	return ""
}

func (v *View) discard() {
	action := v.discardKind(v.diff)
	if !v.writable() || v.ask != nil || action == "" {
		return
	}
	name, original := wire.String(v.diff, "path"), wire.String(v.diff, "text")
	data := v.guard()
	data["action"] = object{action: object{"paths": []string{name}}}
	apply := func() {
		// The index guard does not cover edits made in the working tree while
		// the confirmation was open. Recheck this file before asking the host.
		v.gitCall("read_git_diff", false, object{"path": name, "scope": "unstaged"}, func(latest object) {
			if latest["path"] != name || latest["text"] != original || v.discardKind(latest) != action {
				v.issue = i18n.T("git_reopen_changed_diff")
				return
			}
			v.applyMutation("run_git_action", data)
		})
	}
	if action == "trash" {
		v.confirmTrash(name, apply)
	} else {
		v.confirmRemoval(i18n.T("git_discard_changes"), name+"\n"+i18n.T("git_restore_head_warning"), i18n.T("git_discard"), apply)
	}
}

func (v *View) stage() {
	name := wire.String(v.diff, "path")
	scope := wire.String(v.diff, "scope")
	if name == "" || v.commit != nil || v.diff["truncated"] == true || (scope != "staged" && scope != "unstaged") {
		return
	}
	action, title := "stage", i18n.T("git_stage")
	if scope == "staged" {
		action, title = "unstage", i18n.T("diff_unstage")
	}
	data := v.guard()
	delete(data, "expected_branch")
	data["operation"], data["paths"] = action, []string{name}
	v.mutation(title, name, "update_git_index", data)
}

func (v *View) commitStaged() {
	msg := strings.TrimSpace(v.message)
	if msg == "" || partial(v.status) {
		return
	}
	data := v.guard()
	data["message"], data["amend"] = msg, false
	data["options"] = object{"signoff": false, "skip_hooks": false, "tracked": false, "all": false, "after": "none", "push_remote": nil}
	v.mutation(i18n.With("git_commit_to", "branch", v.branchName()), msg, "create_git_commit", data)
}

func (v *View) createBranch() {
	name := strings.TrimSpace(v.newBranch)
	commit := wire.String(v.status, "head")
	if name != "" && commit != "" {
		v.mutation(i18n.T("git_create_branch"), name, "create_git_branch", object{"name": name, "commit": commit})
	}
}

func (v *View) branchAction(action, title string) {
	name, commit := wire.String(v.branch, "name"), wire.String(v.branch, "commit")
	if !v.writable() || v.ask != nil || v.branch["current"] != false || v.branch["remote"] != false || name == "" || commit == "" {
		return
	}
	data := v.guard()
	data["name"], data["commit"] = name, commit
	switch action {
	case "delete":
		delete(data, "expected_index")
	case "switch", "merge":
	default:
		return
	}
	detail := name + "  " + short(commit)
	apply := func() { v.applyMutation(action+"_git_branch", data) }
	switch action {
	case "merge":
		v.ask = &confirmation{
			title: title, detail: name + " → " + v.branchName(), branch: true,
			button: i18n.T("git_merge_branch"), apply: apply,
		}
	case "delete":
		detail += "\n" + i18n.T("git_keep_remote_branches")
		v.confirmRemoval(i18n.T("git_delete_local_branch"), detail, title, apply)
	case "switch":
		if len(v.staged)+len(v.unstaged) > 0 {
			detail += "\n" + i18n.T("git_dirty_tree_warning")
		}
		v.ask = &confirmation{title: i18n.T("git_confirm_switch"), detail: detail, button: title, apply: apply}
	}
}

func short(hash string) string {
	if len(hash) > 8 {
		return hash[:8]
	}
	return hash
}

func partial(status object) bool {
	return status["truncated"] == true || status["omitted_paths"] != nil && fmt.Sprint(status["omitted_paths"]) != "0"
}

func (v *View) syncBranch(action, title string) {
	sync, _ := v.branches["sync"].(object)
	upstream := wire.String(sync, "upstream")
	branch := wire.String(v.status, "branch")
	if action != "fetch" && (branch == "" || branch != wire.String(v.branches, "current") || upstream == "" || sync["operation"] != nil) {
		return
	}
	data := v.guard()
	var options object
	switch action {
	case "fetch":
		options = object{"remote": nil, "prune": false, "all": false}
	case "pull":
		options = object{"rebase": false, "remote": nil, "branch": nil}
	case "push":
		options = object{"remote": nil, "publish": false, "force": false}
	default:
		return
	}
	data["action"] = object{action: options}
	detail := branch + "  " + short(wire.String(v.status, "head"))
	switch action {
	case "pull":
		detail = upstream + " → " + branch
	case "push":
		detail = branch + " → " + upstream
	}
	if v.writable() && v.ask == nil {
		heading := i18n.T("git_confirm_fetch")
		switch action {
		case "pull":
			heading = i18n.T("git_confirm_pull")
		case "push":
			heading = i18n.T("git_confirm_push")
		}
		v.ask = &confirmation{
			title: heading, detail: detail, branch: true, button: title,
			apply: func() { v.applyMutation("run_git_action", data) },
		}
	}
}
