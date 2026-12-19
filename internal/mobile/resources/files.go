package resources

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type files struct {
	reader                     document.Reader
	preview                    *ui.Bitmap
	vector                     *ui.SVG
	source                     sourceRows
	highlight                  *regexp.Regexp
	matchQuery                 string
	stopRefresh                context.CancelFunc
	refreshFailed              bool
	editing                    bool
	chunks                     []string
	content                    ui.ListState
	folder, path, query, draft string
	listing, matches, file     object
}

func parentFolder(folder string) string {
	dir := path.Dir(folder)
	if dir == "." {
		return ""
	}
	return dir
}

func (v *View) fileCall(kind string, input object, done func(object)) {
	input["worktree"] = v.tree
	v.run(object{"kind": kind, "data": input}, kind == "write_file" || kind == "trash_file", done)
}

func (v *View) directory(dir string, after any) {
	if v.client == nil {
		v.list = ui.ListState{}
		v.folder = dir
		v.resetSearch()
		v.example()
		return
	}
	v.fileCall("list_directory", object{"path": dir, "after": after}, func(data object) {
		if data["path"] != dir {
			v.issue = i18n.T("file_unexpected_folder")
			return
		}
		if after != nil {
			data["entries"] = append(wire.Objects(v.listing, "entries"), wire.Objects(data, "entries")...)
		} else {
			v.list = ui.ListState{}
		}
		v.folder, v.listing = dir, data
		v.resetSearch()
	})
}

func (v *View) cancelRefresh() {
	if v.stopRefresh != nil {
		v.stopRefresh()
		v.stopRefresh = nil
	}
}

func (v *View) resetSearch() {
	v.cancelRefresh()
	v.refreshFailed = false
	v.query, v.matchQuery, v.matches, v.highlight = "", "", nil, nil
}

func searchCommand(tree, query string) object {
	options := object{"query": query, "regex": false, "case_sensitive": false, "globs": []string{}}
	return object{"kind": "search_files", "data": object{"worktree": tree, "options": options}}
}

func (v *View) search() {
	query := strings.TrimSpace(v.query)
	if query == "" {
		v.resetSearch()
		v.list = ui.ListState{}
		return
	}
	if v.busy {
		return
	}
	v.cancelRefresh()
	accept := func(data object) {
		if strings.TrimSpace(v.query) != query {
			return
		}
		v.refreshFailed = false
		v.matchQuery, v.matches = query, data
		v.highlight, _ = regexp.Compile("(?i)" + regexp.QuoteMeta(query))
		v.list = ui.ListState{}
	}
	if v.client == nil {
		accept(v.searchExample(query))
		return
	}
	v.run(searchCommand(v.tree, query), false, accept)
}

// Refresh the submitted search, not an unsubmitted change in the input. Leave
// the list mounted and the drawer dismissible while the host searches again.
func (v *View) refreshMatches() {
	if v.matches == nil || v.matchQuery == "" {
		return
	}
	if v.client == nil {
		v.matches = v.searchExample(v.matchQuery)
		return
	}
	v.cancelRefresh()
	v.refreshFailed = false
	ctx, cancel := context.WithCancel(v.ctx)
	v.stopRefresh = cancel
	client, cmd := v.client, searchCommand(v.tree, v.matchQuery)
	go func() {
		out, err := client.Command(ctx, cmd)
		if ctx.Err() != nil {
			return
		}
		v.post(func() {
			// A later save, a new search (even the same term), or Back may
			// have cancelled this refresh after its reply was queued.
			if ctx.Err() != nil {
				return
			}
			cancel()
			v.stopRefresh = nil
			data, _ := out["data"].(object)
			if err != nil || out["kind"] != "search_results" || data == nil {
				v.matches = object{}
				v.refreshFailed = true
				return
			}
			v.matches = data
		})
	}()
}

func (v *View) openFile(name string) { v.openFileAt(name, 0) }

func (v *View) openFileAt(name string, line int64) {
	if v.busy || v.pending != nil || !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\\x00") {
		return
	}
	if v.client == nil {
		v.openExampleAt(name, line)
		return
	}
	if v.openBinary(name) {
		return
	}
	v.fileCall("read_file", object{"path": name}, func(data object) {
		content, ok := data["text"].(string)
		if !ok || wire.String(data, "path") != name {
			v.issue = i18n.T("file_display_failed")
			return
		}
		v.file, v.path, v.draft = data, name, content
		v.readAt(line)
	})
}

func (v *View) leaveFile() {
	v.preview, v.vector = nil, nil
	v.reader = document.Reader{}
	v.menu = ""
	v.source = sourceRows{}
	v.editing = false
	v.chunks = nil
	v.content = ui.ListState{}
	v.file, v.path, v.draft, v.issue = nil, "", "", ""
}
func (v *View) dirty() bool { return v.file != nil && wire.String(v.file, "text") != v.draft }
func (v *View) editable() bool {
	return v.client != nil && v.file != nil && v.file["truncated"] == false && wire.String(v.file, "revision") != ""
}
func (v *View) reloadFiles() {
	switch {
	case v.dirty():
		v.confirm(i18n.T("file_reload_and_discard_edits"), v.path, func() { v.openFile(v.path) })
	case v.file != nil:
		v.openFile(v.path)
	case v.matches != nil:
		v.search()
	default:
		v.directory(v.folder, nil)
	}
}

func (v *View) save() {
	if !v.canEdit() || !v.dirty() || v.busy || v.pending != nil || v.ask != nil {
		return
	}
	submitted := v.draft
	if v.client == nil {
		key := v.samplePath(v.path)
		if v.sample["trash/"+key] == true {
			v.issue = i18n.T("file_not_found")
			return
		}
		if current, ok := v.sample[key].(string); ok && current != wire.String(v.file, "text") {
			v.editConflict()
			return
		}
		v.sample[key] = submitted
		v.file["text"] = submitted
		v.readMode()
		v.example()
		v.refreshMatches()
		v.toast = i18n.T("attachment_saved")
		return
	}
	v.fileCall("write_file", object{"path": v.path, "text": submitted, "expected_revision": v.file["revision"]}, func(data object) {
		v.file["text"], v.file["revision"] = submitted, data["revision"]
		if !v.dirty() {
			v.readMode()
			v.toast = i18n.T("attachment_saved")
		}
		v.updateFileSize(data)
		v.refreshMatches()
	})
}

func (v *View) updateFileSize(data object) {
	if data["size"] == nil {
		return
	}
	for _, row := range wire.Objects(v.listing, "entries") {
		if path.Join(v.folder, wire.String(row, "name")) == v.path {
			row["size"] = data["size"]
			break
		}
	}
}

func formatSize(value any) string {
	n, err := strconv.ParseUint(fmt.Sprint(value), 10, 64)
	if err != nil {
		return ""
	}
	if n < 1024 {
		return strconv.FormatUint(n, 10) + " B"
	}
	scaled := float64(n)
	for _, u := range []string{"KB", "MB", "GB", "TB", "PB", "EB"} {
		scaled /= 1024
		if scaled < 1024 {
			return strings.TrimSuffix(strconv.FormatFloat(scaled, 'f', 1, 64), ".0") + " " + u
		}
	}
	return ""
}

func (v *View) drawFiles(c *ui.Context) {
	if v.client != nil && v.tree != "" || v.sample != nil {
		t := c.Theme()
		ui.Row(c).FillWidth().Height(44).Shrink(0).Radius(14).ClipInset(0, 0, 0, 0, 14).AlignItems(ui.Center).Background(t.Surface).Children(func() {
			var inputs form.Fields
			ui.Box(c).Size(44, 44).Center().Role(ui.RoleButton).Label(i18n.T("common_search")).Disabled(v.busy).OnClick(inputs.Guard(c, v.search)).Children(func() { glyph(c, viewport.SearchIcon, 18, t.TextMuted) })
			label := i18n.T("file_search_file_contents")
			input := inputs.Editor(c, &v.query, false).Placeholder(label).Label(label).FontSize(15).Keyboard(ui.KeyboardSearch).ReturnKey(ui.ReturnSearch).Grow(1).Basis(0).Height(44).Border(0, t.Surface).Padding(0).Background(t.Surface).ReadOnly(v.busy)
			if input.Submitted() && !v.busy {
				inputs.Guard(c, v.search)()
			}
			if (v.query != "" || v.matches != nil) && !input.Composing() {
				viewport.ClearSearch(c, v.busy, func() {
					v.resetSearch()
					v.list = ui.ListState{}
				})
			}
		})
	}
	if v.matches != nil {
		v.matchRows(c)
		return
	}
	v.breadcrumb(c, v.folder)
	list := wire.Objects(v.listing, "entries")
	next := v.listing["next"]
	if next == nil && v.listing["truncated"] == true {
		note(c, i18n.T("file_showing_partial_results"))
	}
	v.rows(c, len(list), func(i int) {
		item := list[i]
		name := wire.String(item, "name")
		full := path.Join(v.folder, name)
		dir := item["kind"] == "directory"
		tag := ""
		if dir {
			tag = i18n.T("file_folder")
		} else if item["size"] != nil {
			tag = formatSize(item["size"])
		}
		fileRow(c, name, tag, dir, func() {
			if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "/\\") {
				return
			}
			switch {
			case dir:
				v.directory(full, nil)
			default:
				v.openFile(full)
			}
		})
	})
	if next != nil && ui.Button(c, i18n.T("file_load_more")).Height(44).Disabled(v.busy).Clicked() {
		v.directory(v.folder, next)
	}
}

func (v *View) editConflict() {
	if v.ask != nil || !v.dirty() || v.busy || v.pending != nil {
		return
	}
	name := v.path
	v.issue = ""
	v.ask = &confirmation{
		title:  i18n.T("file_changed_remotely"),
		detail: i18n.T("file_reload_warning"),
		button: i18n.T("file_reload"),
		apply: func() {
			if v.path == name {
				v.openFile(name)
			}
		},
	}
}

func (v *View) unavailableFiles(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).FillWidth().Grow(1).Center().Gap(12).Padding(0, 16, 84, 16).Children(func() {
		ui.Box(c).Size(54, 54).Radius(18).Background(t.Accent.Alpha(.09)).Center().Children(func() {
			glyph(c, folderIcon, 25, t.Accent)
		})
		ui.Text(c, i18n.T("file_cannot_read_files")).FontSize(16).TextColor(t.Text)
		ui.Text(c, v.issue).FontSize(14).TextAlign(ui.Center).TextColor(t.TextMuted)
		if v.client != nil && v.tree != "" && ui.Button(c, i18n.T("common_retry")).Height(44).Radius(14).Background(t.Accent.Alpha(.09)).Border(0, t.Surface).TextColor(t.Accent).Clicked() {
			v.directory(v.folder, nil)
		}
	})
}
