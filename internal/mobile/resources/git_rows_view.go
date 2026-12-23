package resources

import (
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (v *View) drawGit(c *ui.Context) {
	owner := v.signals
	viewport.Segments(c, []string{i18n.T("git_changes"), i18n.T("git_history"), i18n.T("git_branches"), i18n.T("git_trees")}, owner.tab.Get, owner.busy, func(i int) {
		if v.signals == owner && v.ctx.Err() == nil {
			v.selectTab(i)
			v.publish()
		}
	})
	type layout struct {
		tree, label, branch, kind string
		tab, staged, unstaged     int
		partial, edit, ready      bool
		revision                  uint64
	}
	ui.DynamicOn(func() layout {
		revision := owner.rows.Get()
		if v.tab != 0 {
			return layout{tab: v.tab, revision: revision}
		}
		return layout{tree: v.tree, label: v.treeName(), branch: v.branchName(), kind: wire.String(v.status, "kind"),
			staged: len(v.staged), unstaged: len(v.unstaged), partial: partial(v.status), edit: wire.String(v.status, "index_revision") != "", ready: v.status != nil}
	}, func(layout) { v.gitRows(c) })
}
func (v *View) gitRows(c *ui.Context) {
	t := &s.Palette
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
	ui.Row().Style(s.Height(44), s.Shrink(0), s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
		label := v.branchName()
		ui.Row().Style(s.Height(44), s.PaddingX(12), s.Radius(13), s.Gap(7), s.Align(s.Center), s.Background(t.Surface), s.MinWidth(0)).Role(ui.RoleButton).Label(label).Disabled(v.signals.busy).OnClick(v.event(func() { v.selectTab(2) })).Children(func() {
			glyph(c, branchIcon, 17, t.Text)
			text(c, label, 15, t.Text).Style(s.Shrink(1), s.Ellipsis("…"))
		})
		text(c, v.treeName(), 14, t.TextMuted).Style(s.Grow(1), s.TextAlign(s.End), s.Ellipsis("…"))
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
	ui.Row().Style(s.Width(s.Fill), s.Height(50), s.PaddingX(16), s.Align(s.Center)).Children(func() {
		text(c, label, 14, s.Palette.TextMuted).Style(s.Grow(1), s.Basis(0), s.Ellipsis("…"))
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
		badge(c, i18n.Count("git_file_count", n), s.Palette.TextMuted)
	})
}

func gitStats(c *ui.Context, plus, minus int) {
	if plus > 0 {
		text(c, "+"+strconv.Itoa(plus), 14, s.Palette.Success).Style(s.Shrink(0))
	}
	if minus > 0 {
		text(c, "−"+strconv.Itoa(minus), 14, s.Palette.Danger).Style(s.Shrink(0))
	}
}

func (v *View) gitFile(c *ui.Context, item object, scope string, open func()) {
	t := &s.Palette
	name := wire.String(item, "path")
	row := ui.Row().Style(s.Width(s.Fill), s.Height(72), s.PaddingX(16), s.Gap(8), s.Align(s.Center))
	if open != nil {
		row.Role(ui.RoleButton).Label(name).OnClick(v.event(open))
	}
	row.Children(func() {
		fileGlyph(c, name, false)
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(5)).Children(func() {
			text(c, path.Base(name), 16, t.Text).Style(s.Ellipsis("…"))
			ink := t.TextMuted
			if item["conflicted"] == true {
				ink = t.Danger
			}
			text(c, gitChangeLabel(item, scope), 14, ink).Style(s.Ellipsis("…"))
		})
		plus, minus := gitChangeStats(item, scope)
		gitStats(c, plus, minus)
		if open != nil {
			arrow(c)
		}
	})
}

func (v *View) changes(c *ui.Context) {
	t := &s.Palette
	if partial(v.status) {
		note(c, i18n.T("git_partial_status"))
	}
	edit := len(v.staged) > 0 && !partial(v.status) && wire.String(v.status, "index_revision") != ""
	n := len(v.staged) + len(v.unstaged)
	if n == 0 {
		if !partial(v.status) {
			viewport.Frame(c).Style(centered, s.Gap(10)).Children(func() {
				tile(c, checkIcon, t.Success)
				text(c, i18n.T("git_working_tree_clean"), 16, t.Text)
				v.link(c, i18n.T("git_view_history"), t.Accent, v.signals.busy, func() { v.selectTab(1) })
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
	viewport.CardList(c, v.list.scroll(), n, func(i int) {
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
				row.Style(s.MarginTop(viewport.CardGap))
			}
			row.Children(func() {
				if i == 0 {
					gitCount(c, group.scope, count)
					return
				}
				v.changeRow(c, group.scope, i-1)
				if i < count {
					divider(c)
				}
			})
			return
		}
		viewport.Card(c).Style(s.MarginTop(viewport.CardGap)).Children(func() { v.commitInput(c, &input) })
	})
	if edit {
		primary(c, i18n.T("git_commit_staged_changes")).Style(s.Width(s.Fill), s.Height(48), s.Shrink(0), s.Radius(16)).KeepFocus().Disabled(func() bool { return v.signals.locked.Get() || strings.TrimSpace(v.signals.message.Get()) == "" }).OnClick(input.Guard(c, v.event(v.reviewCommit)))
	}
}

// A new index revision still supplies the guard for mutations, even
// when all visible paths and counters are unchanged.
func (v *View) changeRow(c *ui.Context, scope string, index int) {
	current := func() object {
		items := v.unstaged
		if scope == "staged" {
			items = v.staged
		}
		if index >= len(items) {
			return nil
		}
		return items[index]
	}
	type change struct {
		path, label    string
		conflict       bool
		added, deleted int
	}
	ui.DynamicOn(func() change {
		v.signals.rows.Get()
		item := current()
		added, deleted := gitChangeStats(item, scope)
		return change{wire.String(item, "path"), gitChangeLabel(item, scope), item["conflicted"] == true, added, deleted}
	}, func(row change) {
		v.gitFile(c, current(), scope, func() { v.change(row.path, scope) })
	})
}

func (v *View) commitInput(c *ui.Context, input *form.Fields) {
	t := &s.Palette
	label := i18n.T("git_commit_message")
	ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(8)).Children(func() {
		text(c, label, 14, t.TextMuted)
		input.TextArea(v.signals.message).ReadOnly(v.signals.frozen).Placeholder(i18n.T("git_summarize_your_changes")).OnChange(func() { v.message = v.signals.message.Peek() }).Label(label).Style(s.Width(s.Fill), s.Height(92), s.FontSize(15), s.Radius(15), s.BorderWidth(0), s.Background(t.SurfaceHover), s.Padding(14))
	})
}

func (v *View) gitAvatar(c *ui.Context, entry object) {
	if id := wire.String(entry, "avatar"); v.client == nil && id != "" && v.avatar != nil {
		v.avatar(c, id, false, 36)
		return
	}
	t := &s.Palette
	first, _ := utf8.DecodeRuneInString(strings.TrimSpace(wire.String(entry, "author")))
	if first == utf8.RuneError {
		first = '?'
	}
	ui.Box().Style(s.Size(36, 36), s.Radius(12), s.Shrink(0), centered, s.Background(t.Accent.Alpha(.11))).Children(func() {
		text(c, strings.ToUpper(string(first)), 16, t.Accent)
	})
}

func (v *View) historyRows(c *ui.Context) {
	t := &s.Palette
	entries := wire.Objects(v.history, "entries")
	v.rows(c, len(entries), func(i int) {
		item := entries[i]
		msg, _, _ := strings.Cut(wire.String(item, "message"), "\n")
		ui.Row().Style(s.Width(s.Fill), s.Height(72), s.PaddingX(16), s.Gap(9), s.Align(s.Center)).Role(ui.RoleButton).Label(msg).OnClick(v.event(func() { v.openCommit(item) })).Children(func() {
			v.gitAvatar(c, item)
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(5)).Children(func() {
				text(c, msg, 16, t.Text).Style(s.Ellipsis("…"))
				ui.Row().Style(s.Gap(10)).Children(func() {
					text(c, wire.String(item, "author"), 14, t.TextMuted).Style(s.Shrink(1), s.Ellipsis("…"))
					text(c, short(wire.String(item, "id")), 14, t.TextMuted).Style(s.Shrink(0))
				})
			})
			text(c, gitTime(item, false), 14, t.TextMuted).Style(s.Shrink(0))
			arrow(c)
		})
	})
	if next := v.history["next"]; next != nil {
		v.link(c, i18n.T("file_load_more"), t.Accent, v.signals.busy, func() { v.log(next) })
	}
}

func (v *View) branchRows(c *ui.Context) {
	t := &s.Palette
	if v.branches["truncated"] == true {
		note(c, i18n.T("file_showing_partial_results"))
	}
	n := 1 + len(v.local)
	if len(v.remote) > 0 {
		n += 1 + len(v.remote)
	}
	viewport.CardList(c, v.list.scroll(), n, func(i int) {
		remoteHeader := i == len(v.local)+1
		row := viewport.CardRow(c, i == 0 || remoteHeader, i == len(v.local) || i == n-1)
		if remoteHeader {
			row.Style(s.MarginTop(viewport.CardGap))
		}
		row.Children(func() {
			switch {
			case i == 0:
				gitLabel(c, i18n.T("git_local_branches"), func() {
					if v.hasIndex() && wire.String(v.status, "head") != "" {
						v.gitAdd(c, i18n.T("git_create_branch"), false, func() { v.menu = "gitBranch" })
					}
				})
			case i <= len(v.local):
				b := v.local[i-1]
				name := wire.String(b, "name")
				el := ui.Row().Style(s.Width(s.Fill), s.Height(70), s.PaddingX(16), s.Gap(12), s.Align(s.Center))
				allowed := v.hasIndex() && b["current"] == false && b["remote"] == false
				if allowed {
					el.Role(ui.RoleButton).Label(name).Disabled(v.signals.locked).OnClick(v.event(func() { v.branch = b }))
				}
				el.Children(func() {
					glyph(c, branchIcon, 18, t.Text)
					ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(4)).Children(func() {
						text(c, name, 16, t.Text).Style(s.Ellipsis("…"))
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
				ui.Row().Style(s.Width(s.Fill), s.Height(50), s.PaddingX(16), s.Gap(10), s.Align(s.Center)).Role(ui.RoleButton).Label(name).Disabled(v.signals.busy).OnClick(v.event(v.openRemote)).Children(func() {
					glyph(c, globeIcon, 19, t.Text)
					text(c, name, 16, t.Text).Style(s.Grow(1), s.Basis(0), s.Ellipsis("…"))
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

func (v *View) gitAdd(c *ui.Context, label string, wide bool, tap func()) {
	t := &s.Palette
	e := ui.Row().Style(s.Height(44), s.Gap(6), centered).Role(ui.RoleButton).Label(label).Disabled(v.signals.locked).OnClick(v.event(tap))
	if wide {
		e.Style(s.Width(s.Fill), s.Height(48), s.Radius(15), s.Background(t.Accent.Alpha(.1)))
	}
	e.Children(func() {
		glyph(c, plusIcon, 16, t.Accent)
		text(c, label, 15, t.Accent)
	})
}
