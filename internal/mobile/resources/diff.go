package resources

import (
	"path"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type patchLine struct {
	text        string
	left, right int
	mark        byte
}

func hunkStart(line string) (int, int, bool) {
	if !strings.HasPrefix(line, "@@ -") {
		return 0, 0, false
	}
	old, tail, ok := strings.Cut(line[4:], " +")
	if !ok {
		return 0, 0, false
	}
	next, _, ok := strings.Cut(tail, " @@")
	old, _, _ = strings.Cut(old, ",")
	next, _, _ = strings.Cut(next, ",")
	l, e := strconv.Atoi(old)
	r, f := strconv.Atoi(next)
	return l, r, ok && e == nil && f == nil && l >= 0 && r >= 0
}

// Number physical source lines, not wrapped display chunks or file headers.
func parsePatch(patch string) (lines []patchLine, added, removed int) {
	var l, r int
	active := false
	if patch == "" {
		return
	}
	for s := range strings.SplitSeq(strings.TrimSuffix(patch, "\n"), "\n") {
		row := patchLine{}
		switch {
		case strings.HasPrefix(s, "@@"):
			l, r, active = hunkStart(s)
		case active && len(s) > 0:
			switch s[0] {
			case '+':
				row.mark = '+'
				row.right = r
				r++
				added++
			case '-':
				row.mark = '-'
				row.left = l
				l++
				removed++
			case ' ':
				row.mark = ' '
				row.left, row.right = l, r
				l++
				r++
			case '\\':
			default:
				active = false
			}
		}
		if len(s) <= 1024 {
			row.text = s
			lines = append(lines, row)
			continue
		}
		for _, part := range displayLines(s) {
			row.text = part
			lines = append(lines, row)
			row.left, row.right = 0, 0
		}
	}
	return
}

// The card already identifies the file. Omit redundant paths and blob
// hashes from ordinary patches, but preserve mode, rename and binary changes.
func patchBody(raw string) string {
	if !strings.HasPrefix(raw, "diff --git ") {
		return raw
	}
	header, _, ok := strings.Cut(raw, "\n@@ ")
	if !ok {
		return raw
	}
	for line := range strings.SplitSeq(header, "\n") {
		if !strings.HasPrefix(line, "diff --git ") && !strings.HasPrefix(line, "index ") &&
			!strings.HasPrefix(line, "--- ") && !strings.HasPrefix(line, "+++ ") {
			return raw
		}
	}
	return raw[len(header)+1:]
}

func (v *View) preparePatch(data object) {
	v.lines, v.additions, v.deletions = parsePatch(patchBody(wire.String(data, "text")))
	v.diffList = ui.ListState{}
	highest := 0
	for _, line := range v.lines {
		highest = max(highest, line.left, line.right)
	}
	v.gutter = max(16, float32(len(strconv.Itoa(highest)))*9)
}

func compactPatch(c *ui.Context) bool {
	_, h := c.Size()
	top, _, bottom, _ := c.SafeArea()
	return h-top-bottom < 480
}

func (v *View) drawDiff(c *ui.Context) {
	t := c.Theme()
	name, scope := wire.String(v.diff, "path"), wire.String(v.diff, "scope")
	dir := parentFolder(name)
	if dir == "" {
		dir = v.treeName()
	}
	intro := func() {
		ui.Row(c).FillWidth().Height(30).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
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
			text(c, ref, 14, t.Accent).Shrink(1).Ellipsis("…")
			arrow(c)
			text(c, dir, 14, t.TextMuted).Grow(1).Ellipsis("…")
			if compactPatch(c) {
				gitStats(c, v.additions, v.deletions)
			}
			badge(c, label, ink)
		})
	}
	v.patch(c, v.diff, false, intro)
	if v.commit != nil {
		return
	}
	ui.Row(c).FillWidth().Height(48).Gap(10).Shrink(0).Children(func() {
		deleted := v.diffEntry["unstaged"] == "deleted" || v.diffEntry["staged"] == "deleted" && v.diffEntry["unstaged"] == nil
		gitButton(c, fileIcon, i18n.T("diff_view_source"), false, v.busy || deleted, func() { v.openFile(name) })
		if v.hasIndex() && v.diff["truncated"] != true && (scope == "staged" || scope == "unstaged") {
			label, icon := i18n.T("diff_stage_file"), plusIcon
			if scope == "staged" {
				label, icon = i18n.T("diff_unstage"), pullIcon
			}
			gitButton(c, icon, label, true, !v.writable(), v.stage)
		}
	})
}

func gitButton(c *ui.Context, icon *ui.SVG, label string, primary, disabled bool, tap func()) {
	t := c.Theme()
	bg, ink := t.Surface, t.Text
	if primary {
		bg, ink = viewport.Primary(t)
	}
	if disabled {
		ink = ink.Alpha(.5)
	}
	ui.Row(c).Grow(1).Basis(0).MinWidth(0).FillHeight().Center().Gap(6).Radius(16).Background(bg).
		Role(ui.RoleButton).Label(label).Disabled(disabled).OnClick(tap).Children(func() {
		glyph(c, icon, 17, ink)
		text(c, label, 15, ink).Shrink(1).Ellipsis("…")
	})
}

func (v *View) drawCommit(c *ui.Context) {
	t := c.Theme()
	info, _ := v.commit["entry"].(object)
	id := wire.String(info, "id")
	intro := func() {
		sectionCard(c, func() {
			box := ui.Column(c).FillWidth().Padding(16).Gap(10)
			if compactPatch(c) {
				box.Padding(8, 14).Gap(4)
			}
			box.Children(func() {
				ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					v.gitAvatar(c, info)
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(5).Children(func() {
						text(c, wire.String(info, "author"), 15, t.Text).Ellipsis("…")
						text(c, gitTime(info, true), 14, t.TextMuted).Ellipsis("…")
					})
					ui.Row(c).AlignItems(ui.Center).Height(44).Gap(5).Role(ui.RoleButton).Label(i18n.T("diff_copy_commit_hash")).OnClick(func() { v.copyText(c, id) }).Children(func() {
						text(c, short(id), 14, t.Accent).Font("monospace")
						glyph(c, copyIcon, 16, t.Accent)
					})
				})
				ui.Text(c, strings.TrimSpace(wire.String(info, "message"))).FontSize(17).FillWidth().MaxLines(3).Ellipsis("…").Selectable()
				if v.commit["truncated"] == true {
					note(c, i18n.T("diff_partial_commit"))
				}
			})
		})
	}
	files := wire.Objects(v.commit, "files")
	if len(files) == 0 {
		viewport.Scroll(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(intro)
		return
	}
	v.patch(c, files[0], true, intro)
}

func (v *View) commitFiles(c *ui.Context) {
	files := wire.Objects(v.commit, "files")
	viewport.Frame(c).Children(func() {
		viewport.List(c, &v.commitList, len(files), func(i int) {
			item := files[i]
			name := wire.String(item, "path")
			ui.Column(c).FillWidth().Children(func() {
				ui.Row(c).Height(64).FillWidth().PaddingX(16).Gap(8).AlignItems(ui.Center).Role(ui.RoleButton).
					Label(name).OnClick(func() { v.menu = ""; v.showDiff(item) }).Children(func() {
					fileGlyph(c, name, false)
					text(c, name, 15, c.Theme().Text).Grow(1).Basis(0).Ellipsis("…")
					gitStats(c, gitNumber(item, "additions"), gitNumber(item, "deletions"))
					arrow(c)
				})
				if i+1 < len(files) {
					divider(c)
				}
			})
		}).Fill()
	})
}

func (v *View) patch(c *ui.Context, data object, inline bool, intro func()) {
	t := c.Theme()
	name := wire.String(data, "path")
	compact := compactPatch(c)
	header := func() {
		if inline || !compact {
			row := ui.Row(c).FillWidth().Height(66).Shrink(0).PaddingX(14).Gap(8).AlignItems(ui.Center)
			label := i18n.T("diff_file_changes")
			if inline {
				label = name
				row.Role(ui.RoleButton).Label(name).OnClick(func() { v.showDiff(data) })
			}
			if compact {
				row.Height(48)
			}
			row.Children(func() {
				fileGlyph(c, name, false)
				text(c, label, 15, t.Text).Grow(1).Basis(0).Ellipsis("…")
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
			text(c, msg, 14, t.TextMuted).Padding(6, 16)
		}
	}
	var footer func()
	switch {
	case v.commit == nil:
		footer = func() { v.diffNavigation(c) }
	case len(wire.Objects(v.commit, "files")) > 1:
		footer = func() { link(c, i18n.T("diff_changed_files"), t.Accent, v.busy, func() { v.menu = "gitFiles" }) }
	}
	// Landscape phones and the IME leave little space between the header
	// and the action row. Let the metadata scroll with the patch there.
	if compact {
		count := 1 + len(v.lines)
		if footer != nil {
			count++
		}
		viewport.Frame(c).Children(func() {
			viewport.List(c, &v.diffList, count, func(i int) {
				switch {
				case i == 0:
					ui.Column(c).FillWidth().Children(func() {
						if !inline {
							ui.Box(c).FillWidth().Padding(8, 14).Children(intro)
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
			}).Fill()
		})
		return
	}
	intro()
	viewport.Frame(c).Children(func() {
		ui.Column(c).FillWidth().Shrink(0).Children(header)
		viewport.List(c, &v.diffList, len(v.lines), func(i int) {
			v.patchRow(c, i)
		}).FillWidth().Grow(1).Basis(0).MinHeight(0)
		if footer != nil {
			footer()
		}
	})
}

func (v *View) diffNavigation(c *ui.Context) {
	t := c.Theme()
	scope, next := wire.String(v.diff, "scope"), v.nextDiff
	ui.Row(c).FillWidth().Height(46).PaddingX(14).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
		label := i18n.T("diff_change_list")
		ui.Row(c).Height(44).Gap(5).AlignItems(ui.Center).Role(ui.RoleButton).Label(label).Disabled(v.busy).OnClick(func() { v.Back() }).Children(func() {
			glyph(c, backIcon, 16, t.TextMuted)
			text(c, label, 14, t.TextMuted)
		})
		if next != "" {
			ui.Row(c).Height(44).Grow(1).Basis(0).MinWidth(0).Gap(5).AlignItems(ui.Center).Justify(ui.End).Role(ui.RoleButton).
				Label(next).Disabled(v.busy).OnClick(func() { v.change(next, scope) }).Children(func() {
				text(c, path.Base(next), 14, t.Accent).Shrink(1).Ellipsis("…")
				ui.Icon(c, backIcon).Size(16, 16).Rotate(180).TextColor(t.Accent)
			})
		}
	})
}

func (v *View) patchRow(c *ui.Context, i int) {
	t := c.Theme()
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
	ui.Row(c).FillWidth().Background(bg).Gap(4).Padding(5, 10).MinHeight(29).Children(func() {
		s := line.text
		if line.mark != 0 {
			for _, n := range []int{line.left, line.right} {
				label := ""
				if n > 0 {
					label = strconv.Itoa(n)
				}
				text(c, label, 14, t.TextMuted).Width(v.gutter).Shrink(0).TextAlign(ui.End)
			}
			if line.left > 0 || line.right > 0 {
				s = s[1:]
			} else {
				sign = ""
			}
			text(c, sign, 14, mark).Width(12).Shrink(0).TextAlign(ui.Center)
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
					spans = changedWords(s, other.text[1:], mark.Alpha(.21))
				}
			}
		}
		var el ui.Element
		if len(spans) > 0 {
			el = ui.RichText(c, spans...)
		} else {
			el = ui.Text(c, s)
		}
		el.Font("monospace").FontSize(14).TextColor(ink).Grow(1).Basis(0).MinWidth(0).Selectable()
	})
}

// Highlight substitutions in adjacent replacement lines. Bound the number
// of spans for minified code and preserve the source's whitespace exactly.
func changedWords(line, other string, color ui.Color) []ui.Span {
	if len(line) == 0 || strings.Count(line, " ") > 64 {
		return nil
	}
	here, there := strings.Split(line, " "), strings.Split(other, " ")
	if len(here) != len(there) || len(here) < 2 {
		return nil
	}
	var spans []ui.Span
	start, pos := 0, 0
	for i, word := range here {
		if word != "" && word != there[i] {
			if start < pos {
				spans = append(spans, ui.Span{Text: line[start:pos]})
			}
			spans = append(spans, ui.Span{Text: word, Background: color, Radius: 3})
			start = pos + len(word)
		}
		pos += len(word) + 1
	}
	if len(spans) > 0 && start < len(line) {
		spans = append(spans, ui.Span{Text: line[start:]})
	}
	return spans
}
