package resources

import (
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (v *View) branchName() string {
	if name := wire.String(v.status, "branch"); name != "" {
		return name
	}
	if head := short(wire.String(v.status, "head")); head != "" {
		return head
	}
	return "HEAD"
}

func (v *View) drawGit(c *ui.Context) {
	t := c.Theme()
	viewport.Segments(c, []string{i18n.T("git_changes"), i18n.T("git_history"), i18n.T("git_branches"), i18n.T("git_trees")}, v.tab, v.busy, v.selectTab)
	if v.tab == 3 && (v.status == nil || v.status["kind"] == "directory") {
		v.treeRows(c)
		return
	}
	if v.status == nil {
		return
	}
	if v.status["kind"] == "directory" {
		note(c, i18n.T("git_no_repository"))
		return
	}
	ui.Row(c).Height(44).Shrink(0).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
		label := v.branchName()
		ui.Row(c).Height(44).PaddingX(12).Radius(13).Gap(7).AlignItems(ui.Center).Background(t.Surface).MinWidth(0).
			Role(ui.RoleButton).Label(label).Disabled(v.busy).OnClick(func() { v.selectTab(2) }).Children(func() {
			glyph(c, branchIcon, 17, t.Text)
			text(c, label, 15, t.Text).Shrink(1).Ellipsis("…")
		})
		text(c, v.treeName(), 14, t.TextMuted).Grow(1).TextAlign(ui.End).Ellipsis("…")
	})
	switch v.tab {
	case 0:
		v.changes(c)
	case 1:
		v.historyRows(c)
	case 2:
		v.branchRows(c)
	case 3:
		v.treeRows(c)
	}
}

func gitLabel(c *ui.Context, label string, extra func()) {
	ui.Row(c).FillWidth().Height(50).PaddingX(16).AlignItems(ui.Center).Children(func() {
		text(c, label, 14, c.Theme().TextMuted).Grow(1).Basis(0).Ellipsis("…")
		if extra != nil {
			extra()
		}
	})
}

func gitCount(c *ui.Context, scope string, n int) {
	title := i18n.T("diff_unstaged")
	if scope == "staged" {
		title = i18n.T("diff_staged")
	}
	gitLabel(c, title, func() {
		badge(c, i18n.Count("git_file_count", n), c.Theme().TextMuted)
	})
}

func gitNumber(data object, key string) int {
	n, _ := strconv.Atoi(fmt.Sprint(data[key]))
	return max(0, n)
}

func gitStats(c *ui.Context, plus, minus int) {
	if plus > 0 {
		text(c, "+"+strconv.Itoa(plus), 14, c.Theme().Success).Shrink(0)
	}
	if minus > 0 {
		text(c, "−"+strconv.Itoa(minus), 14, c.Theme().Danger).Shrink(0)
	}
}

func gitChangeLabel(item object, scope string) string {
	if item["conflicted"] == true {
		return i18n.T("git_conflict")
	}
	if dir := parentFolder(wire.String(item, "path")); dir != "" {
		return dir
	}
	if item["untracked"] == true {
		return i18n.T("git_new")
	}
	switch item[scope] {
	case "deleted":
		return i18n.T("git_deleted")
	case "added":
		return i18n.T("git_added")
	case "renamed":
		return i18n.T("git_renamed")
	case "type_changed":
		return i18n.T("git_type_changed")
	}
	return i18n.T("git_modified")
}

// An aggregate diff cannot be apportioned to two sides of a partially
// staged file. Use it only on hosts that report a single changed side.
func gitChangeStats(item object, scope string) (int, int) {
	stats, _ := item[scope+"_diff"].(object)
	if stats == nil && (item["staged"] == nil || item["unstaged"] == nil && item["untracked"] != true && item["conflicted"] != true) {
		stats, _ = item["diff"].(object)
	}
	if stats == nil || stats["truncated"] == true {
		return 0, 0
	}
	return gitNumber(stats, "additions"), gitNumber(stats, "deletions")
}

func gitFile(c *ui.Context, item object, scope string, open func()) {
	t := c.Theme()
	name := wire.String(item, "path")
	row := ui.Row(c).FillWidth().Height(72).PaddingX(16).Gap(8).AlignItems(ui.Center)
	if open != nil {
		row.Role(ui.RoleButton).Label(name).OnClick(open)
	}
	row.Children(func() {
		fileGlyph(c, name, false)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(5).Children(func() {
			text(c, path.Base(name), 16, t.Text).Ellipsis("…")
			ink := t.TextMuted
			if item["conflicted"] == true {
				ink = t.Danger
			}
			text(c, gitChangeLabel(item, scope), 14, ink).Ellipsis("…")
		})
		plus, minus := gitChangeStats(item, scope)
		gitStats(c, plus, minus)
		if open != nil {
			arrow(c)
		}
	})
}

func (v *View) changes(c *ui.Context) {
	t := c.Theme()
	if partial(v.status) {
		note(c, i18n.T("git_partial_status"))
	}
	edit := len(v.staged) > 0 && !partial(v.status) && wire.String(v.status, "index_revision") != ""
	n := len(v.staged) + len(v.unstaged)
	if n == 0 {
		if !partial(v.status) {
			viewport.Frame(c).Center().Gap(10).Children(func() {
				tile(c, checkIcon, t.Success)
				text(c, i18n.T("git_working_tree_clean"), 16, t.Text)
				link(c, i18n.T("git_view_history"), t.Accent, v.busy, func() { v.selectTab(1) })
			})
		}
		return
	}
	if len(v.staged) > 0 {
		n++
	}
	if len(v.unstaged) > 0 {
		n++
	}
	if edit {
		n++
	}
	var input form.Fields
	viewport.CardList(c, &v.list, n, func(i int) {
		for _, group := range []struct {
			scope string
			files []object
		}{{"unstaged", v.unstaged}, {"staged", v.staged}} {
			count := len(group.files)
			if count == 0 {
				continue
			}
			if i > count {
				i -= count + 1
				continue
			}
			row := viewport.CardRow(c, i == 0, i == count)
			if i == 0 && group.scope == "staged" && len(v.unstaged) > 0 {
				row.MarginTop(viewport.CardGap)
			}
			row.Children(func() {
				if i == 0 {
					gitCount(c, group.scope, count)
					return
				}
				item := group.files[i-1]
				gitFile(c, item, group.scope, func() { v.change(wire.String(item, "path"), group.scope) })
				if i < count {
					divider(c)
				}
			})
			return
		}
		viewport.Card(c).MarginTop(viewport.CardGap).Children(func() { v.commitInput(c, &input) })
	})
	if edit {
		primary(c, i18n.T("git_commit_staged_changes")).FillWidth().Height(48).Shrink(0).Radius(16).
			KeepFocus().Disabled(!v.writable() || strings.TrimSpace(v.message) == "").OnClick(input.Guard(c, v.reviewCommit))
	}
}

func (v *View) commitInput(c *ui.Context, input *form.Fields) {
	t := c.Theme()
	label := i18n.T("git_commit_message")
	ui.Column(c).FillWidth().Padding(16).Gap(8).Children(func() {
		text(c, label, 14, t.TextMuted)
		input.Editor(c, &v.message, true).ReadOnly(v.writing || v.pending != nil).Label(label).Placeholder(i18n.T("git_summarize_your_changes")).
			FillWidth().Height(92).FontSize(15).Radius(15).Border(0, t.SurfaceHover).Background(t.SurfaceHover).Padding(14)
	})
}

func gitTime(item object, full bool) string {
	sec := gitNumber(item, "timestamp")
	if sec == 0 {
		return ""
	}
	when, now := time.Unix(int64(sec), 0), time.Now()
	if when.Year() != now.Year() {
		return when.Format("2006-01-02")
	}
	if when.YearDay() == now.YearDay() {
		if full {
			return i18n.With("common_today_at", "time", when.Format("15:04"))
		}
		return when.Format("15:04")
	}
	if full {
		return when.Format("01-02 15:04")
	}
	if now.YearDay() == when.YearDay()+1 {
		return i18n.T("common_yesterday")
	}
	return when.Format("01-02")
}

func (v *View) gitAvatar(c *ui.Context, entry object) {
	if id := wire.String(entry, "avatar"); v.client == nil && id != "" && v.avatar != nil {
		v.avatar(c, id, false, 36)
		return
	}
	t := c.Theme()
	first, _ := utf8.DecodeRuneInString(strings.TrimSpace(wire.String(entry, "author")))
	if first == utf8.RuneError {
		first = '?'
	}
	ui.Box(c).Size(36, 36).Radius(12).Shrink(0).Center().Background(t.Accent.Alpha(.11)).Children(func() {
		text(c, strings.ToUpper(string(first)), 16, t.Accent)
	})
}

func (v *View) historyRows(c *ui.Context) {
	t := c.Theme()
	entries := wire.Objects(v.history, "entries")
	v.rows(c, len(entries), func(i int) {
		item := entries[i]
		msg, _, _ := strings.Cut(wire.String(item, "message"), "\n")
		ui.Row(c).FillWidth().Height(72).PaddingX(16).Gap(9).AlignItems(ui.Center).
			Role(ui.RoleButton).Label(msg).OnClick(func() { v.openCommit(item) }).Children(func() {
			v.gitAvatar(c, item)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(5).Children(func() {
				text(c, msg, 16, t.Text).Ellipsis("…")
				ui.Row(c).Gap(10).Children(func() {
					text(c, wire.String(item, "author"), 14, t.TextMuted).Shrink(1).Ellipsis("…")
					text(c, short(wire.String(item, "id")), 14, t.TextMuted).Shrink(0)
				})
			})
			text(c, gitTime(item, false), 14, t.TextMuted).Shrink(0)
			arrow(c)
		})
	})
	if next := v.history["next"]; next != nil {
		link(c, i18n.T("file_load_more"), t.Accent, v.busy, func() { v.log(next) })
	}
}

func (v *View) openCommit(item object) {
	if v.busy || v.detailOpen() {
		return
	}
	id := wire.String(item, "id")
	show := func(data object) {
		meta, _ := data["entry"].(object)
		if id == "" || meta["id"] != id {
			v.issue = i18n.T("git_unexpected_commit")
			return
		}
		files := wire.Objects(data, "files")
		data["files"] = files
		v.commit, v.commitList = data, ui.ListState{}
		if len(files) > 0 {
			v.preparePatch(files[0])
		}
	}
	if v.client == nil && v.sample == nil {
		show(object{"entry": item, "files": []object{sampleDiff()}})
		return
	}
	v.gitCall("read_git_commit", false, object{"commit": id}, show)
}

func (v *View) branchRows(c *ui.Context) {
	t := c.Theme()
	if v.branches["truncated"] == true {
		note(c, i18n.T("file_showing_partial_results"))
	}
	n := 1 + len(v.local)
	if len(v.remote) > 0 {
		n += 1 + len(v.remote)
	}
	viewport.CardList(c, &v.list, n, func(i int) {
		remoteHeader := i == len(v.local)+1
		row := viewport.CardRow(c, i == 0 || remoteHeader, i == len(v.local) || i == n-1)
		if remoteHeader {
			row.MarginTop(viewport.CardGap)
		}
		row.Children(func() {
			switch {
			case i == 0:
				gitLabel(c, i18n.T("git_local_branches"), func() {
					if v.writable() && wire.String(v.status, "head") != "" {
						gitAdd(c, i18n.T("git_create_branch"), false, func() { v.menu = "gitBranch" })
					}
				})
			case i <= len(v.local):
				b := v.local[i-1]
				name := wire.String(b, "name")
				el := ui.Row(c).FillWidth().Height(70).PaddingX(16).Gap(12).AlignItems(ui.Center)
				allowed := v.writable() && b["current"] == false && b["remote"] == false
				if allowed {
					el.Role(ui.RoleButton).Label(name).OnClick(func() { v.branch = b })
				}
				el.Children(func() {
					glyph(c, branchIcon, 18, t.Text)
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
						text(c, name, 16, t.Text).Ellipsis("…")
						text(c, short(wire.String(b, "commit")), 14, t.TextMuted)
					})
					if b["current"] == true {
						badge(c, i18n.T("git_current"), t.Success)
					} else if allowed {
						arrow(c)
					}
				})
				if i < len(v.local) {
					divider(c)
				}
			case i == len(v.local)+1:
				gitLabel(c, i18n.T("git_remote"), nil)
			default:
				b := v.remote[i-len(v.local)-2]
				name := wire.String(b, "name")
				ui.Row(c).FillWidth().Height(50).PaddingX(16).Gap(10).AlignItems(ui.Center).Role(ui.RoleButton).Label(name).
					OnClick(v.openRemote).Children(func() {
					glyph(c, globeIcon, 19, t.Text)
					text(c, name, 16, t.Text).Grow(1).Basis(0).Ellipsis("…")
					text(c, short(wire.String(b, "commit")), 14, t.TextMuted)
					arrow(c)
				})
				if i < n-1 {
					divider(c)
				}
			}
		})
	})
}

func gitAdd(c *ui.Context, label string, wide bool, tap func()) {
	t := c.Theme()
	e := ui.Row(c).Height(44).Gap(6).Center().Role(ui.RoleButton).Label(label).OnClick(tap)
	if wide {
		e.FillWidth().Height(48).Radius(15).Background(t.Accent.Alpha(.1))
	}
	e.Children(func() {
		glyph(c, plusIcon, 16, t.Accent)
		text(c, label, 15, t.Accent)
	})
}
