package resources

import (
	"context"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type receiptResolver interface {
	Resolve(context.Context, string) (object, error)
}

func (v *View) validWriteReply(expected string, data object) bool {
	switch expected {
	case "file_written":
		return data["path"] == v.path && wire.String(data, "revision") != ""
	case "entry_trashed":
		return data["path"] == v.path
	case "worktree":
		return data["project"] == v.project && wire.String(data, "id") != ""
	}
	return true
}

// A released unknown request may have succeeded. Discard the private
// request and callback, never resolve or replay it under a new identity.
func (v *View) unknownResult(fault *wire.CommandError, expected, submitted string, done func(object)) {
	v.issue = ""
	if _, ok := v.client.(receiptResolver); ok && fault != nil && !fault.Released {
		if v.pending != nil {
			return // Continue to resolve only the original request.
		}
		if fault.Request != "" {
			v.pending = &lookup{request: fault.Request, expected: expected, submitted: submitted, apply: done}
			return
		}
	}
	v.pending = &lookup{expected: expected, submitted: submitted}
}

func (v *View) check() {
	p := v.pending
	if p == nil || v.busy || v.ask != nil || v.ctx.Err() != nil {
		return
	}
	if p.request != "" {
		if resolver, ok := v.client.(receiptResolver); ok {
			v.request(true, p.expected, func() (object, error) { return resolver.Resolve(v.ctx, p.request) }, p.apply)
		}
		return
	}
	// This path is reachable only by confirming the manual check. A failed
	// read, even one with its own released receipt, must not unlock writes.
	switch p.expected {
	case "file_written":
		v.dispatch(object{"kind": "read_file", "data": object{"path": v.path, "worktree": v.tree}}, false, v.verifyFile)
	case "entry_trashed":
		folder := parentFolder(v.path)
		v.dispatch(object{"kind": "list_directory", "data": object{"worktree": v.tree, "path": folder, "after": nil}}, false, func(data object) {
			if data["path"] != folder || data["entries"] == nil {
				v.issue = i18n.T("resource_cannot_verify_folder")
				return
			}
			v.leaveFile()
			v.folder, v.listing = folder, data
			v.resetSearch()
			v.list, v.pending = ui.ListState{}, nil
		})
	case "worktree":
		v.dispatch(object{"kind": "read_worktree_catalog", "data": object{"worktree": v.tree}}, false, func(data object) {
			trees := wire.Objects(data, "worktrees")
			if !slices.ContainsFunc(trees, func(tree object) bool { return tree["id"] == v.tree && tree["project"] == v.project }) {
				v.issue = i18n.T("resource_cannot_verify_worktrees")
				return
			}
			v.trees = nil
			for _, tree := range trees {
				v.register(tree)
			}
			// The project catalog supplies IDs, while Git supplies current
			// branch names. Never infer the result from the requested name.
			v.dispatch(v.moduleCommand("worktrees", "list_worktrees", false, object{}), false, func(data object) {
				labels := map[string]string{}
				for _, row := range wire.Objects(data, "entries") {
					labels[wire.String(row, "path")] = wire.String(row, "branch")
				}
				for _, tree := range v.trees {
					tree["branch"] = labels[wire.String(tree, "path")]
				}
				v.verifyGit()
			})
		})
	case "native_module_result":
		v.verifyGit()
	}
}

func (v *View) verifyGit() {
	v.dispatch(v.moduleCommand("git", "inspect_git", false, object{}), false, func(data object) {
		if data["kind"] != "ready" && data["kind"] != "unborn" || wire.String(data, "index_revision") == "" {
			v.issue = i18n.T("resource_cannot_verify_git_status")
			return
		}
		// Old diffs, action sheets, branch tips and index guards cannot be
		// reused. Keep only unsent drafts and the active tab.
		v.git = git{tab: v.tab, message: v.message, treeDrafts: v.treeDrafts}
		v.menu, v.pending = "", nil
		v.setStatus(data)
		v.selectTab(v.tab)
	})
}

func (v *View) verifyFile(data object) {
	remote, ok := data["text"].(string)
	if !ok || data["path"] != v.path || wire.String(data, "revision") == "" || data["truncated"] != false {
		v.issue = i18n.T("resource_cannot_verify_file")
		return
	}
	accept := func() {
		v.file, v.pending = data, nil
		v.updateFileSize(data)
		v.refreshMatches()
		if v.dirty() {
			v.editing = true
		} else {
			v.readMode()
		}
	}
	// Never silently rebase a draft on top of somebody else's edit.
	if remote != wire.String(v.file, "text") && remote != v.pending.submitted && remote != v.draft {
		v.confirmRemoval(i18n.T("file_changed_remotely"), i18n.T("resource_reload_warning"), i18n.T("resource_load_file"), func() {
			v.draft = remote
			accept()
		})
		return
	}
	accept()
}

func (v *View) recoveryActions(c *ui.Context) {
	label := i18n.T("resource_check_result")
	message := i18n.T("resource_check_without_repeating")
	manual := v.pending.request == ""
	if manual {
		label = i18n.T("resource_verified_refresh")
		message = i18n.T("resource_may_have_run")
	}
	viewport.Scroll(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
		if v.busy || v.issue != "" {
			v.statusLine(c)
		} else {
			note(c, message)
		}
	})
	ui.Row(c).FillWidth().Gap(10).Height(48).Shrink(0).Children(func() {
		if manual && v.dirty() {
			ui.Button(c, i18n.T("resource_copy_draft")).Grow(1).Basis(0).FillHeight().Radius(16).Disabled(v.busy).OnClick(func() { v.copyText(c, v.draft) })
		}
		primary(c, label).Grow(1).Basis(0).FillHeight().Radius(16).Disabled(v.busy).OnClick(v.check)
	})
}
