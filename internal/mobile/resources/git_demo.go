package resources

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// The preview owns a separate in-memory repository per project. Worktrees
// share branches and commits, but keep their staging areas independent.
type gitExample struct {
	trees, branches, history []object
	changes                  map[string][]object
	commits                  map[string][]object
	diffs                    map[string]object
	next                     int
}

func (v *View) exampleGit() {
	if v.client != nil {
		return
	}
	if v.sample == nil {
		v.setStatus(object{"branch": "main", "head": "b8ca7a31", "entries": []object{{"path": "README.md", "unstaged": "modified"}}})
		v.history = object{"entries": []object{{"message": i18n.T("demo_update_documentation"), "author": i18n.T("demo_chen"), "id": "b8ca7a31"}}}
		v.setBranches(object{"entries": []object{{"current": true, "name": "main", "commit": "b8ca7a31"}}})
		return
	}
	key := "git/" + v.project
	repo, _ := v.sample[key].(*gitExample)
	if repo == nil {
		repo = newGitExample(v.project)
		v.sample[key] = repo
	}
	v.exampleRepo = repo
	if v.tree == "" {
		v.tree = wire.String(repo.trees[0], "id")
	}
	for _, tree := range repo.trees {
		v.register(tree)
	}
	v.inspect()
}

func newGitExample(project string) *gitExample {
	root := map[string]string{"atlas": "harbor-api", "lumen": "lumen-web", "go": "sailry-go", "mobile": "mobile-ui"}[project]
	if root == "" {
		root = project
	}
	login := "internal/auth/login.go"
	tests := "internal/auth/login_test.go"
	// Generate the preview hunk from the same source shown in Files.
	before, after, _ := strings.Cut(loginSource, "    user, err := Load")
	changed := "    user, err := Load" + strings.TrimSuffix(after, "\n}\n")
	tail := strings.Split(strings.TrimSuffix(before, "\n"), "\n")
	offset := len(tail) - 2
	context := " " + strings.Join(tail[offset-1:], "\n ")
	loginPatch := fmt.Sprintf("@@ -%d,6 +%d,%d @@ func Login\n%s\n-    user := Load(email)\n-    return user.Check()\n+%s\n }", offset, offset, 5+strings.Count(changed, "\n"), context, strings.ReplaceAll(changed, "\n", "\n+"))
	testPatch := fmt.Sprintf("@@ -0,0 +1,%d @@\n+", strings.Count(loginTest, "\n")) + strings.ReplaceAll(strings.TrimSuffix(loginTest, "\n"), "\n", "\n+")
	repo := &gitExample{
		trees: []object{
			{"id": "root", "main": true, "project": project, "path": root, "branch": "main"},
			{"id": "login", "main": false, "project": project, "path": "login-ui", "branch": "fix/login"},
		},
		changes: map[string][]object{"root": {}},
		commits: map[string][]object{},
		diffs: map[string]object{
			"README.md": sampleDiff(),
			login:       {"path": login, "text": loginPatch},
			tests:       {"path": tests, "text": testPatch},
		},
	}
	for _, name := range []string{"README.md", login, tests} {
		diff := repo.diffs[name]
		_, plus, minus := parsePatch(wire.String(diff, "text"))
		diff["binary"], diff["truncated"], diff["additions"], diff["deletions"] = false, false, plus, minus
		scope, kind := "unstaged", "modified"
		if name == tests {
			scope, kind = "staged", "added"
		}
		entry := object{"path": name, "conflicted": false, "untracked": false, scope: kind, scope + "_diff": object{"additions": plus, "deletions": minus}}
		repo.changes["root"] = append(repo.changes["root"], entry)
	}
	now := time.Now()
	for i, h := range []struct {
		id, msg, name, avatar, branch, file string
		minutes                             int
	}{
		{"b8ca7a3", i18n.T("demo_update_instructions"), i18n.T("demo_chen"), "role:b", "main", "README.md", 24},
		{"3e989f2", i18n.T("demo_fix_login_focus_order"), i18n.T("demo_zhou"), "role:d", "fix/login", login, 158},
		{"8d791c5", i18n.T("demo_limit_login_retries"), i18n.T("demo_tang"), "role:c", "docs/quickstart", login, 316},
		{"f094c52", i18n.T("demo_add_session_tests"), i18n.T("demo_chen"), "role:b", "release/0.5", tests, 1440},
		{"fcfe61b", i18n.T("demo_organize_project_files"), i18n.T("demo_zhou"), "role:d", "", "README.md", 2880},
	} {
		repo.history = append(repo.history, object{"message": h.msg, "id": h.id, "author": h.name, "avatar": h.avatar, "timestamp": now.Add(-time.Duration(h.minutes) * time.Minute).Unix()})
		repo.commits[h.id] = []object{repo.diffs[h.file]}
		if h.branch != "" {
			repo.branches = append(repo.branches, object{"name": h.branch, "remote": false, "commit": h.id, "current": i == 0})
		}
	}
	repo.branches = append(repo.branches, object{"name": "origin/main", "remote": true, "commit": "b8ca7a3", "current": false})
	return repo
}

func (r *gitExample) branch(name string) object {
	for _, b := range r.branches {
		if b["name"] == name {
			return b
		}
	}
	return nil
}

func (v *View) exampleGitCall(action string, input object, done func(object)) {
	r := v.exampleRepo
	if r == nil || v.client != nil || v.sample == nil || v.ctx.Err() != nil {
		return
	}
	var tree object
	for _, candidate := range r.trees {
		if candidate["id"] == v.tree {
			tree = candidate
			break
		}
	}
	if tree == nil {
		v.issue = i18n.T("git_worktree_unavailable")
		return
	}
	branch := wire.String(tree, "branch")
	current := r.branch(branch)
	name := wire.String(input, "name")
	data := object{}
	switch action {
	case "inspect_git":
		data = object{"kind": "ready", "head": current["commit"], "branch": branch, "index_revision": fmt.Sprint(r.next), "entries": r.changes[v.tree]}
	case "read_git_log":
		data = object{"entries": r.history}
	case "list_git_branches":
		for _, b := range r.branches {
			b["current"] = b["name"] == branch
		}
		sync := object{}
		if branch == "main" {
			sync["upstream"] = "origin/main"
		}
		data = object{"current": branch, "sync": sync, "entries": r.branches}
	case "read_git_commit":
		id := wire.String(input, "commit")
		for _, row := range r.history {
			if row["id"] == id {
				data = object{"entry": row, "files": r.commits[id]}
				break
			}
		}
	case "read_git_diff":
		data = maps.Clone(r.diffs[wire.String(input, "path")])
		if data == nil {
			v.issue = i18n.T("git_change_unavailable")
			return
		}
		data["scope"] = input["scope"]
	case "update_git_index":
		paths, _ := input["paths"].([]string)
		from, to := "unstaged", "staged"
		if input["operation"] == "unstage" {
			from, to = to, from
		}
		for _, row := range r.changes[v.tree] {
			if !slices.Contains(paths, wire.String(row, "path")) || row[from] == nil {
				continue
			}
			row[to], row[to+"_diff"] = row[from], row[from+"_diff"]
			delete(row, from)
			delete(row, from+"_diff")
		}
		r.next++
	case "create_git_commit":
		var files []object
		r.changes[v.tree] = slices.DeleteFunc(r.changes[v.tree], func(row object) bool {
			if row["staged"] == nil {
				return false
			}
			files = append(files, r.diffs[wire.String(row, "path")])
			return true
		})
		if len(files) == 0 {
			v.issue = i18n.T("git_nothing_staged")
			return
		}
		r.next++
		id := fmt.Sprintf("%07x", 0xc7bc98d+r.next)
		current["commit"] = id
		r.history = append([]object{{"id": id, "author": i18n.T("common_self"), "timestamp": time.Now().Unix(), "message": input["message"]}}, r.history...)
		r.commits[id] = files
	case "create_git_branch", "create_managed_worktree":
		if action == "create_managed_worktree" {
			name = wire.String(input, "branch")
		}
		if name == "" || strings.ContainsAny(name, " \t\r\n") || r.branch(name) != nil {
			v.issue = i18n.T("git_invalid_or_existing_branch")
			return
		}
		r.branches = append(r.branches, object{"name": name, "remote": false, "current": false, "commit": current["commit"]})
		if action == "create_managed_worktree" {
			data = object{"id": "tree:" + name, "project": v.project, "branch": name, "path": path.Base(name), "main": false}
			r.trees = append(r.trees, data)
		}
	case "switch_git_branch", "delete_git_branch", "merge_git_branch":
		if target := r.branch(name); target == nil || target["remote"] != false || name == branch {
			v.issue = i18n.T("git_branch_unavailable")
			return
		}
		if action != "merge_git_branch" {
			for _, other := range r.trees {
				if other["branch"] == name {
					v.issue = i18n.T("git_branch_in_other_worktree")
					return
				}
			}
		}
		switch action {
		case "delete_git_branch":
			r.branches = slices.DeleteFunc(r.branches, func(b object) bool { return b["name"] == name })
		case "switch_git_branch":
			tree["branch"] = name
		case "merge_git_branch":
			v.toast = i18n.T("git_already_up_to_date")
		}
	case "run_git_action":
		ops, _ := input["action"].(object)
		if op, ok := ops["discard"].(object); ok {
			paths, _ := op["paths"].([]string)
			r.changes[v.tree] = slices.DeleteFunc(r.changes[v.tree], func(row object) bool { return slices.Contains(paths, wire.String(row, "path")) })
			r.next++
		} else if ops["push"] != nil {
			if upstream := r.branch("origin/" + branch); upstream != nil {
				upstream["commit"] = current["commit"]
			}
			v.toast = i18n.T("git_pushed_changes")
		} else {
			v.toast = i18n.T("git_already_up_to_date")
		}
	default:
		return
	}
	done(data)
}
