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
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type object = wire.Object

var backIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M15 6l-6 6 6 6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
var refreshIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M20 10a8 8 0 1 0 0 5M20 4v6h-6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`))

func circleButton(c *ui.Context, icon *ui.SVG, title string, disabled bool, tap func()) {
	t := c.Theme()
	ui.Box(c).Size(44, 44).Center().Radius(22).Background(t.Surface).KeepFocus().Role(ui.RoleButton).Label(title).Disabled(disabled).OnClick(tap).Children(func() {
		ui.Icon(c, icon).Size(21, 21).TextColor(t.Text)
	})
}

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
	list, commitList, diffList         ui.ListState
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
	v := &View{ctx: ctx, cancel: cancel, client: client, project: wire.String(project, "id"), tree: wire.String(project, "worktree"), section: section, post: post, exit: exit}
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
			// The original source and reading positions are still valid.
			v.editing = false
		} else if v.editing {
			v.readMode()
		} else {
			v.leaveFile()
		}
	case v.matches != nil:
		v.matches = nil
		v.query = ""
		v.list = ui.ListState{}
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

func (v *View) statusLine(c *ui.Context) {
	if v.issue != "" {
		ui.Text(c, v.issue).FontSize(14).TextColor(c.Theme().Danger)
	}
	if v.busy {
		note(c, i18n.T("resource_working"))
	}
}

func (v *View) Draw(c *ui.Context) {
	if v.toast != "" {
		c.Toast(v.toast)
		v.toast = ""
	}
	unavailable := v.section == "files" && v.listing == nil && v.matches == nil && v.issue != "" && !v.detailOpen()
	ui.Column(c).Fill().Padding(0, 16, 12, 16).Gap(10).Children(func() {
		ui.Row(c).Height(56).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
			circleButton(c, backIcon, i18n.T("common_back"), false, func() {
				if !v.Back() {
					v.exit()
				}
			})
			v.heading(c)
			switch {
			case v.section == "git":
				v.gitMore(c)
			case v.section == "files" && !unavailable && v.matches == nil && (v.client != nil && v.tree != "" || v.sample != nil):
				circleButton(c, refreshIcon, i18n.T("common_refresh"), v.busy, v.reloadFiles)
			default:
				ui.Box(c).Width(44)
			}
		})
		if unavailable {
			v.unavailableFiles(c)
			return
		}
		if !v.detailOpen() {
			v.statusLine(c)
		}
		switch v.section {
		case "files":
			v.drawFiles(c)
		case "git":
			v.drawGit(c)
		case "ports":
			v.drawPorts(c)
		}
	})
	// File edits and diffs stay mounted beneath their confirmation. Cancelling
	// must preserve the document, selection and the current scroll position.
	if v.detailOpen() && (v.ask == nil || v.pending == nil && (v.file != nil || v.diff != nil)) {
		fraction := float32(.765)
		if v.pending != nil {
			fraction = .36
		} else if v.section == "git" && v.file == nil {
			fraction = v.gitFraction(c)
		}
		back, body := func() { v.Back() }, func() { v.drawDetail(c) }
		if v.pending == nil && v.markupFile() {
			document.Page(c.Key(v.path), v.detailTitle(), back, body)
		} else {
			viewport.Drawer(c, v.detailTitle(), fraction, back, body)
		}
		if v.menu == "file" && v.ask == nil && v.pending == nil && v.file != nil {
			_, h := c.Size()
			_, _, bottom, _ := c.SafeArea()
			rows := float32(4)
			if v.client != nil {
				rows++
			}
			if !v.canEdit() {
				rows--
			}
			if !v.canTrash() {
				rows--
			}
			if !canShare && v.sample == nil {
				rows--
			}
			viewport.Drawer(c.Key("file-actions"), v.detailTitle(), (100+rows*57+bottom)/max(h, 1), func() { v.Back() }, func() {
				ui.Row(c).FillWidth().Height(44).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
					text(c, v.detailTitle(), 17, c.Theme().Text).Grow(1).Basis(0).Ellipsis("…")
					viewport.DrawerClose(c, i18n.T("resource_close_menu"), false, func() { v.Back() })
				})
				v.documentMenu(c)
			})
		}
	}
	if a := v.ask; a != nil {
		v.confirmationSheet(c, a)
	}
}

func (v *View) drawDetail(c *ui.Context) {
	t := c.Theme()
	var inputs form.Fields
	ui.Row(c).FillWidth().Height(46).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
		close := func() {
			viewport.DrawerClose(c, i18n.T("common_close"), v.writing, func() { v.Back() })
		}
		if v.gitActionSheet() {
			text(c, v.detailTitle(), 17, t.Text).Grow(1).Basis(0).Ellipsis("…")
			close()
			return
		}
		close()
		if v.file != nil && v.pending == nil {
			v.documentTitle(c)
			v.documentAction(c, &inputs)
			return
		}
		text(c, v.detailTitle(), 17, t.Text).Grow(1).Basis(0).TextAlign(ui.Center).Ellipsis("…")
		switch {
		case v.pending != nil:
			ui.Box(c).Width(44)
		case v.section == "git":
			v.gitDetailAction(c)
		default:
			ui.Box(c).Width(44)
		}
	})
	if v.pending != nil {
		v.recoveryActions(c)
		return
	}
	v.statusLine(c)
	if v.file != nil {
		v.document(c, &inputs)
	} else {
		v.gitDetail(c)
	}
}

func text(c *ui.Context, s string, size float32, color ui.Color) ui.Element {
	return ui.Text(c, s).FontSize(size).TextColor(color).MinWidth(0).SingleLine()
}
func note(c *ui.Context, s string) { ui.Text(c, s).FontSize(14).TextColor(c.Theme().TextMuted) }
func row(c *ui.Context, title, subtitle, tag string, tap func()) {
	t := c.Theme()
	e := ui.Row(c).Height(60).FillWidth().PaddingX(14).Gap(8).Background(t.Surface).AlignItems(ui.Center)
	if tap != nil {
		e.Role(ui.RoleButton).Label(title).OnClick(tap)
	}
	e.Children(func() {
		ui.Column(c).Grow(1).Basis(0).Gap(3).Children(func() {
			text(c, title, 16, t.Text)
			if subtitle != "" {
				text(c, subtitle, 14, t.TextMuted)
			}
		})
		if tag != "" {
			text(c, tag, 14, t.Accent)
		}
		if tap != nil {
			text(c, "›", 19, t.TextMuted)
		}
	})
}
func (v *View) rows(c *ui.Context, n int, draw func(int)) {
	viewport.Frame(c).Children(func() {
		if n == 0 {
			if !v.busy && v.issue == "" {
				ui.Box(c).Fill().Center().Children(func() { note(c, i18n.T("resource_no_items")) })
			}
			return
		}
		viewport.List(c, &v.list, n, func(i int) {
			ui.Column(c).FillWidth().Children(func() {
				draw(i)
				if i < n-1 {
					divider(c)
				}
			})
		}).Fill()
	})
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
