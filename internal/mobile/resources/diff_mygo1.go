//go:build mygo1

package resources

import (
	"path"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func compactPatch(c *ui.Context) bool {
	h := c.Size().Get().Height
	in := c.SafeArea().Get()
	top, bottom := in.Top, in.Bottom
	return h-top-bottom < 480
}

func (v *View) drawDiff(c *ui.Context, compact bool) {
	t := &s.Palette
	name, scope := wire.String(v.diff, "path"), wire.String(v.diff, "scope")
	dir := parentFolder(name)
	if dir == "" {
		dir = v.treeName()
	}
	intro := func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Shrink(0), s.Align(s.Center), s.Gap(6)).Children(func() {
			ref := v.branchName()
			label := i18n.T("file_read_only")
			ink := t.TextMuted
			switch {
			case v.commit != nil:
				entry, _ := v.commit["entry"].(object)
				ref = short(wire.String(entry, "id"))
			case v.hasIndex() && scope == "staged":
				label = i18n.T("diff_staged")
				ink = t.Success
			case v.hasIndex() && scope == "unstaged":
				label = i18n.T("diff_unstaged")
			}
			glyph(c, branchIcon, 16, t.Accent)
			text(c, ref, 14, t.Accent).Style(s.Shrink(1), s.Ellipsis("…"))
			arrow(c)
			text(c, dir, 14, t.TextMuted).Style(s.Grow(1), s.Ellipsis("…"))
			if compact {
				gitStats(c, v.additions, v.deletions)
			}
			badge(c, label, ink)
		})
	}
	v.patch(c, v.diff, false, compact, intro)
	if v.commit != nil {
		return
	}
	ui.Row().Style(s.Width(s.Fill), s.Height(48), s.Gap(10), s.Shrink(0)).Children(func() {
		deleted := v.diffEntry["unstaged"] == "deleted" || v.diffEntry["staged"] == "deleted" && v.diffEntry["unstaged"] == nil
		v.gitButton(c, fileIcon, i18n.T("diff_view_source"), false, func() bool { return v.signals.busy.Get() || deleted }, func() { v.openFile(name) })
		if v.hasIndex() && v.diff["truncated"] != true && (scope == "staged" || scope == "unstaged") {
			label, icon := i18n.T("diff_stage_file"), plusIcon
			if scope == "staged" {
				label, icon = i18n.T("diff_unstage"), pullIcon
			}
			v.gitButton(c, icon, label, true, v.signals.locked, v.stage)
		}
	})
}

func (v *View) gitButton[D ui.BoolValue](c *ui.Context, icon *ui.SVG, label string, primary bool, disabled D, tap func()) {
	t := &s.Palette
	colors := s.Of(s.Background(t.Surface), s.TextColor(t.Text))
	if primary {
		colors = primaryColors(c)
	}
	ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(s.Fill), centered, s.Gap(6), s.Radius(16), colors).Role(ui.RoleButton).Label(label).Disabled(disabled).OnClick(v.event(tap)).Children(func() {
		ui.Icon(icon).Style(s.Size(17), s.Shrink(0))
		ui.Text(label).Style(s.FontSize(15), s.MinWidth(0), s.SingleLine(true), s.Shrink(1), s.Ellipsis("…"))
	})
}

func (v *View) drawCommit(c *ui.Context, compact bool) {
	t := &s.Palette
	info, _ := v.commit["entry"].(object)
	id := wire.String(info, "id")
	intro := func() {
		sectionCard(c, func() {
			box := ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(10))
			if compact {
				box.Style(s.Padding(8, 14), s.Gap(4))
			}
			box.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					v.gitAvatar(c, info)
					ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(5)).Children(func() {
						text(c, wire.String(info, "author"), 15, t.Text).Style(s.Ellipsis("…"))
						text(c, gitTime(info, true), 14, t.TextMuted).Style(s.Ellipsis("…"))
					})
					ui.Row().Style(s.Align(s.Center), s.Height(44), s.Gap(5)).Role(ui.RoleButton).Label(i18n.T("diff_copy_commit_hash")).OnClick(v.event(func() { v.copyText(c, id) })).Children(func() {
						text(c, short(id), 14, t.Accent).Style(s.Font("monospace"))
						glyph(c, copyIcon, 16, t.Accent)
					})
				})
				ui.Text(strings.TrimSpace(wire.String(info, "message"))).Style(s.FontSize(17), s.Width(s.Fill), s.MaxLines(3), s.Ellipsis("…")).Selectable()
				if v.commit["truncated"] == true {
					note(c, i18n.T("diff_partial_commit"))
				}
			})
		})
	}
	files := wire.Objects(v.commit, "files")
	if len(files) == 0 {
		viewport.Scroll(c).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(intro)
		return
	}
	v.patch(c, files[0], true, compact, intro)
}

func (v *View) commitFiles(c *ui.Context) {
	files := wire.Objects(v.commit, "files")
	viewport.Frame(c).Children(func() {
		viewport.List(c, v.commitList.scroll(), len(files), func(i int) {
			item := files[i]
			name := wire.String(item, "path")
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				ui.Row().Style(s.Height(64), s.Width(s.Fill), s.PaddingX(16), s.Gap(8), s.Align(s.Center)).Role(ui.RoleButton).Label(name).OnClick(v.event(func() { v.menu = ""; v.showDiff(item) })).Children(func() {
					fileGlyph(c, name, false)
					text(c, name, 15, s.Palette.Text).Style(s.Grow(1), s.Basis(0), s.Ellipsis("…"))
					gitStats(c, gitNumber(item, "additions"), gitNumber(item, "deletions"))
					arrow(c)
				})
				if i+1 < len(files) {
					divider(c)
				}
			})
		}).Style(s.Size(s.Fill))
	})
}

func (v *View) patch(c *ui.Context, data object, inline, compact bool, intro func()) {
	t := &s.Palette
	name := wire.String(data, "path")
	header := func() {
		if inline || !compact {
			row := ui.Row().Style(s.Width(s.Fill), s.Height(66), s.Shrink(0), s.PaddingX(14), s.Gap(8), s.Align(s.Center))
			label := i18n.T("diff_file_changes")
			if inline {
				label = name
				row.Role(ui.RoleButton).Label(name).OnClick(v.event(func() { v.showDiff(data) }))
			}
			if compact {
				row.Style(s.Height(48))
			}
			row.Children(func() {
				fileGlyph(c, name, false)
				text(c, label, 15, t.Text).Style(s.Grow(1), s.Basis(0), s.Ellipsis("…"))
				gitStats(c, v.additions, v.deletions)
			})
		}
		if data["binary"] == true || data["truncated"] == true || len(v.lines) == 0 {
			msg := i18n.T("diff_no_text_changes")
			switch {
			case data["binary"] == true:
				msg = i18n.T("diff_binary_file")
			case data["truncated"] == true:
				msg = i18n.T("diff_partial_content")
			}
			text(c, msg, 14, t.TextMuted).Style(s.Padding(6, 16))
		}
	}
	var footer func()
	switch {
	case v.commit == nil:
		footer = func() { v.diffNavigation(c) }
	case len(wire.Objects(v.commit, "files")) > 1:
		footer = func() {
			v.link(c, i18n.T("diff_changed_files"), t.Accent, v.signals.busy, func() { v.menu = "gitFiles" })
		}
	}
	// Landscape phones and the IME leave little space between the header
	// and the action row. Let the metadata scroll with the patch there.
	if compact {
		count := 1 + len(v.lines)
		if footer != nil {
			count++
		}
		viewport.Frame(c).Children(func() {
			viewport.List(c, v.diffList.scroll(), count, func(i int) {
				switch {
				case i == 0:
					ui.Column().Style(s.Width(s.Fill)).Children(func() {
						if !inline {
							ui.Box().Style(s.Width(s.Fill), s.Padding(8, 14)).Children(intro)
						} else {
							intro()
						}
						header()
					})
				case i > len(v.lines):
					footer()
				default:
					v.patchRow(c, i-1)
				}
			}).Style(s.Size(s.Fill))
		})
		return
	}
	intro()
	viewport.Frame(c).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Shrink(0)).Children(header)
		viewport.List(c, v.diffList.scroll(), len(v.lines), func(i int) {
			v.patchRow(c, i)
		}).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0))
		if footer != nil {
			footer()
		}
	})
}

func (v *View) diffNavigation(c *ui.Context) {
	t := &s.Palette
	scope, next := wire.String(v.diff, "scope"), v.nextDiff
	ui.Row().Style(s.Width(s.Fill), s.Height(46), s.PaddingX(14), s.Gap(12), s.Align(s.Center), s.Shrink(0)).Children(func() {
		label := i18n.T("diff_change_list")
		ui.Row().Style(s.Height(44), s.Gap(5), s.Align(s.Center)).Role(ui.RoleButton).Label(label).Disabled(v.signals.busy).OnClick(func() { v.Back() }).Children(func() {
			glyph(c, backIcon, 16, t.TextMuted)
			text(c, label, 14, t.TextMuted)
		})
		if next != "" {
			ui.Row().Style(s.Height(44), s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(5), s.Align(s.Center), s.Justify(s.End)).Role(ui.RoleButton).Label(next).Disabled(v.signals.busy).OnClick(v.event(func() { v.change(next, scope) })).Children(func() {
				text(c, path.Base(next), 14, t.Accent).Style(s.Shrink(1), s.Ellipsis("…"))
				ui.Icon(backIcon).Style(s.Size(16, 16), s.Pose(s.Transform{Rotate: 180}), s.TextColor(t.Accent))
			})
		}
	})
}

func (v *View) patchRow(c *ui.Context, i int) {
	t := &s.Palette
	line := v.lines[i]
	bg, ink, mark := t.Surface, t.Text, t.TextMuted
	sign := ""
	switch line.mark {
	case '+':
		bg, mark, sign = t.Success.Alpha(.12), t.Success, "+"
	case '-':
		bg, mark, sign = t.Danger.Alpha(.10), t.Danger, "−"
	case 0:
		bg, ink = t.TextMuted.Alpha(.08), t.TextMuted
	}
	ui.Row().Style(s.Width(s.Fill), s.Background(bg), s.Gap(4), s.Padding(5, 10), s.MinHeight(29)).Children(func() {
		value := line.text
		if line.mark != 0 {
			for _, n := range []int{line.left, line.right} {
				label := ""
				if n > 0 {
					label = strconv.Itoa(n)
				}
				text(c, label, 14, t.TextMuted).Style(s.Width(v.gutter), s.Shrink(0), s.TextAlign(s.End))
			}
			if line.left > 0 || line.right > 0 {
				value = value[1:]
			} else {
				sign = ""
			}
			text(c, sign, 14, mark).Style(s.Width(12), s.Shrink(0), s.TextAlign(s.Center))
		}
		var spans []ui.Span
		if sign != "" {
			j := i + 1
			if line.mark == '+' {
				j = i - 1
			}
			if j >= 0 && j < len(v.lines) {
				other := v.lines[j]
				if other.mark == '+' && line.mark == '-' && other.right > 0 || other.mark == '-' && line.mark == '+' && other.left > 0 {
					spans = changedWords(value, other.text[1:], mark.Alpha(.21))
				}
			}
		}
		var el ui.Element
		if len(spans) > 0 {
			el = ui.RichText(func() { ui.Spans(spans) })
		} else {
			el = ui.Text(value)
		}
		el.Style(s.Font("monospace"), s.FontSize(14), s.TextColor(ink), s.Grow(1), s.Basis(0), s.MinWidth(0)).Selectable()
	})
}
