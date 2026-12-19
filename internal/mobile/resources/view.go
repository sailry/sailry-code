// Package resources provides native worktree views for the mobile client.
package resources

import (
	"context"
	"errors"
	"path"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type object = wire.Object

var backIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M15 6l-6 6 6 6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
var refreshIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M20 10a8 8 0 1 0 0 5M20 4v6h-6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`))

type confirmation struct {
	title, detail, destructive, button string
	file, branch                       bool
	apply                              func()
}

// An empty request means the host cannot resolve the receipt. Keep the
// write gate closed until a user-initiated, read-only refresh succeeds.
type lookup struct {
	request, expected, submitted string
	apply                        func(object)
}

// View is owned by one project page. All state mutations run on the UI
// thread. Each request captures its own inputs before leaving that thread.
type View struct {
	signals                            *viewSignals
	rowsRevision, documentRevision     uint64
	Recovering                         func() bool
	Window                             *mygo.Window
	Links                              func(context.Context, string, string) document.Links
	OpenPreview                        func(document.Source)
	projectName, computer, toast, menu string
	sample                             object
	art                                []byte
	avatar                             func(*ui.Context, string, bool, float32)
	ctx                                context.Context
	cancel                             context.CancelFunc
	client                             wire.Client
	post                               func(func())
	exit                               func()
	project, tree, section             string
	trees                              []object
	list, commitList, diffList         listState
	busy, writing                      bool
	issue                              string
	ask                                *confirmation
	pending                            *lookup
	files
	git
	ports
}

func New(parent context.Context, client wire.Client, project wire.Object, section string, post func(func()), exit func()) *View {
	ctx, cancel := context.WithCancel(parent)
	v := &View{ctx: ctx, cancel: cancel, client: client, project: wire.String(project, "id"), tree: wire.String(project, "worktree"), section: section, exit: exit}
	v.post = func(update func()) {
		post(func() {
			update()
			v.publish()
		})
	}
	if section == "worktrees" {
		v.section, section, v.tab = "git", "git", 3
	}
	v.projectName = wire.String(project, "name")
	v.computer = wire.String(project, "computer")
	if client == nil {
		v.sample, _ = project["sample"].(object)
		v.art, _ = project["art"].([]byte)
		v.avatar, _ = project["avatar"].(func(*ui.Context, string, bool, float32))
	}
	known := wire.Objects(project, "worktrees")
	for _, tree := range known {
		v.register(tree)
	}
	if v.tree != "" && v.project != "" && len(known) > 0 {
		found := false
		for _, tree := range v.trees {
			if tree["id"] == v.tree {
				found = true
				break
			}
		}
		if !found {
			v.tree = ""
		}
	}
	switch {
	case client == nil:
		v.example()
	case section == "ports":
	case v.tree == "":
		v.issue = i18n.T("resource_project_workspace_unavailable")
	case section == "files":
		v.directory("", nil)
	case section == "git":
		v.inspect()
	}
	return v
}

func (v *View) Close() { v.cancel() }

// Back returns false when the caller should pop the project page.
func (v *View) Back() bool {
	defer v.publish()
	switch {
	case v.ask != nil:
		v.ask = nil
	case v.writing:
		return true
	case v.pending != nil:
		detail := i18n.T("resource_check_before_retry")
		if v.dirty() {
			detail = i18n.T("resource_leave_draft_warning")
		}
		v.confirm(i18n.T("resource_leave_without_checking"), detail, v.exit)
	case v.busy:
		return v.detailOpen() || len(v.mappings) != 0
	case v.menu == "file":
		v.menu = ""
	case v.file != nil:
		if v.dirty() {
			v.confirmRemoval(i18n.T("resource_discard_unsaved_edits"), v.path, i18n.T("git_discard"), v.leaveFile)
		} else if v.editing && v.markupFile() {
			// The original source, search hit and reading positions are still valid.
			v.editing = false
		} else if v.editing {
			v.readMode()
		} else {
			v.leaveFile()
		}
	case v.matches != nil:
		v.resetSearch()
		v.rowsRevision++
		v.list = listState{}
	case v.folder != "":
		v.directory(parentFolder(v.folder), nil)
	case v.section == "git":
		return v.backGit()
	case len(v.mappings) > 0 && (v.client != nil || v.sample != nil):
		v.confirmRemoval(i18n.T("resource_leave_port_forwarding"), i18n.T("resource_leave_forwarding_warning"), i18n.T("resource_stop_and_leave"), v.exit)
	default:
		return false
	}
	return true
}

func (v *View) confirm(title, detail string, action func()) {
	if !v.busy && v.ask == nil {
		v.ask = &confirmation{title: title, detail: detail, apply: action}
	}
}

func (v *View) confirmRemoval(title, detail, button string, action func()) {
	if !v.busy && v.ask == nil {
		v.ask = &confirmation{title: title, detail: detail, destructive: button, apply: action}
	}
}

func (v *View) run(command object, write bool, done func(object)) {
	if v.pending == nil {
		v.dispatch(command, write, done)
	}
}

// Only explicit verification reads can bypass run while a receipt is pending.
func (v *View) dispatch(command object, write bool, done func(object)) {
	if v.busy || v.client == nil || v.ctx.Err() != nil || write && v.pending != nil {
		return
	}
	expected := map[string]string{
		"read_file": "file_content", "search_files": "search_results", "list_directory": "directory",
		"write_file": "file_written", "trash_file": "entry_trashed", "create_managed_worktree": "worktree",
		"call_native_module": "native_module_result", "read_worktree_catalog": "project_catalog",
	}[wire.String(command, "kind")]
	v.request(write, expected, func() (object, error) { return v.client.Command(v.ctx, command) }, done)
}

func (v *View) request(write bool, expected string, work func() (object, error), done func(object)) {
	var submitted string
	if write && expected == "file_written" {
		submitted = v.draft
		if v.pending != nil {
			submitted = v.pending.submitted
		}
	}
	v.busy, v.writing, v.issue = true, write, ""
	go func() {
		out, err := work()
		if v.ctx.Err() != nil {
			return
		}
		v.post(func() {
			if v.ctx.Err() != nil {
				return
			}
			v.busy, v.writing = false, false
			if err != nil {
				v.issue = i18n.T("resource_request_failed")
				if v.pending != nil {
					v.issue = i18n.T("resource_check_result_failed")
				}
				var fault *wire.CommandError
				if errors.As(err, &fault) {
					if write && fault.Released {
						v.pending = nil
					}
					switch fault.Fault.Code {
					case "revision_conflict":
						if write {
							v.pending = nil
						}
						if write && expected == "file_written" && v.dirty() {
							v.editConflict()
						} else {
							v.issue = i18n.T("resource_changed")
						}
					case "outcome_unknown":
						if write {
							v.unknownResult(fault, expected, submitted, done)
						}
					case "unavailable":
						if write && fault.Released {
							v.issue = i18n.T("resource_action_not_submitted")
						}
					case "not_found":
						if expected == "directory" {
							v.issue = i18n.T("resource_project_folder_unavailable")
						} else if expected == "file_content" || expected == "file_written" || expected == "entry_trashed" {
							v.issue = i18n.T("file_not_found")
						}
					case "not_configured":
						v.issue = i18n.T("resource_feature_unavailable")
					case "permission_denied":
						v.issue = i18n.T("resource_permission_denied")
					}
				}
				return
			}
			data, _ := out["data"].(object)
			if out["kind"] == "native_module_result" {
				data, _ = data["output"].(object)
			}
			if data == nil || out["kind"] != expected || write && !v.validWriteReply(expected, data) {
				if write {
					v.unknownResult(nil, expected, submitted, done)
				} else {
					v.issue = i18n.T("resource_invalid_reply_from_computer")
				}
				return
			}
			if write {
				v.pending = nil
			}
			done(data)
		})
	}()
}

func (v *View) title() string {
	switch v.section {
	case "ports":
		return i18n.T("resource_port_forwarding")
	case "files":
		if v.matches != nil {
			return i18n.T("file_search_file_contents")
		}
		if v.folder != "" {
			return path.Base(v.folder)
		}
		return i18n.T("common_files")
	default:
		return "Git"
	}
}

func (v *View) detailTitle() string {
	switch {
	case v.pending != nil:
		return i18n.T("resource_result_unconfirmed")
	case v.file != nil:
		return path.Base(v.path)
	case v.section == "git":
		return v.gitTitle()
	}
	return ""
}

func (v *View) detailOpen() bool {
	return v.menu != "" || v.ask != nil || v.pending != nil || v.file != nil || v.diff != nil || v.commit != nil || v.branch != nil
}

// Details are overlays and do not trigger a horizontal page transition.
func (v *View) NavigationDepth() int {
	depth := 0
	if v.folder != "" {
		depth += 1 + strings.Count(v.folder, "/")
	}
	if v.matches != nil {
		depth++
	}
	return depth
}
