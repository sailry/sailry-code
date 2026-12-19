//go:build mygo1

package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func (pr *repository) combined(c *ui.Context, narrow bool) {
	if len(pr.Data.Changes) == 0 {
		kit.Result(c, kit.ResultProps{Icon: icons.GitBranch, Title: i18n.T(c, "git_no_changes")}).Style(s.Grow(1), s.Justify(s.Center))
		return
	}
	add, del := 0, 0
	for _, ch := range pr.Data.Changes {
		add += ch.Added
		del += ch.Removed
	}
	columns := kit.MeasureChangeColumns(c, add, del)
	muted := func() s.Color { return theme.Of(c).MutedForeground }
	border := func() s.Color { return theme.Of(c).WorkspaceBorder() }
	native.GitFileList(c, "git-combined").Children(func() {
		for i := range pr.Data.Changes {
			ch := &pr.Data.Changes[i]
			initial, overridden := pr.view.diffOpen[ch.Path]
			if !overridden {
				initial = i < combinedAutoOpenLimit
			}
			open := ui.NewSignal(initial)
			ui.Column().Key(ch.Path).Style(s.Shrink(0), s.Radius(func() float32 { return theme.Of(c).Radius }), s.BorderWidth(1), s.BorderColor(border), s.Overflow(s.Clip)).Children(func() {
				head := ui.ButtonBase().Key("heading").Label(ch.Path).Expanded(open).Style(s.Height(32), s.PaddingX(gitRowInset), s.Gap(8), s.Cursor(s.CursorPointer), s.Dynamic(func() s.Attr { return s.Hover(s.Background(theme.Of(c).Hover)) }))
				head.Children(func() {
					ui.Icon(func() *ui.SVG {
						if open.Get() {
							return icons.ChevronDown
						}
						return icons.ChevronRight
					}).Style(s.FontSize(12), s.Shrink(0), s.TextColor(muted))
					ui.Row().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(8)).Children(func() {
						ui.Text(baseName(ch.Path)).Style(s.FontSize(kit.RowFont), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
						if dir := parentDir(ch.Path); dir != "" {
							ui.Text(dir).Style(s.FontSize(kit.RowFont), s.SingleLine(true), s.Shrink(1), s.MinWidth(0), s.TextColor(muted))
						}
					})
					columns.Draw(c, ch.Added, ch.Removed)
					if !pr.checkpointOnly() {
						kit.IconButton(c, icons.Undo, i18n.T(c, "turn_changes_undo"), 24, false).Key("undo").OnClick(func() {
							pr.openConfirm(confirm{open: true, title: i18n.T(c, "turn_changes_undo"), message: i18n.T(c, "git_discard_all_confirm"), target: ch.Path, run: func(c *ui.Context) {
								pr.dispatch(c, native.GitAction{Kind: "git_discard_all", Paths: []string{ch.Path}})
							}})
						})
					}
				}).OnClick(func() {
					if pr.view.diffOpen == nil {
						pr.view.diffOpen = make(map[string]bool)
					}
					pr.view.diffOpen[ch.Path] = !open.Peek()
					open.Set(pr.view.diffOpen[ch.Path])
				})
				ui.Show(open, func() {
					patch := pr.bindings().patch(ch.Path)
					pr.readVisibleDiff(ch.Path, "all")
					note := func(text string) { ui.Text(text).Style(s.FontSize(kit.RowFont), s.Padding(8, 12), s.TextColor(muted)) }
					ui.Show(func() bool { patch.Get(); return ch.Diff.Scope == "all" && ch.Diff.Binary }, func() {
						ui.Text(func() string { patch.Get(); return native.BinaryDiff(c, ch.Diff.Size) }).Style(s.FontSize(kit.RowFont), s.Padding(8, 12), s.TextColor(muted))
					}, func() {
						box := ui.Column().Key("diff").Style(s.BorderWidth(1, 0, 0, 0), s.BorderColor(border))
						texts := ui.NewMemo(func() [2]string { patch.Get(); old, next := native.DiffTexts(box, *ch); return [2]string{old, next} })
						kit.Diff(c, box, func() string { return texts.Get()[0] }, func() string { return texts.Get()[1] }, kit.DiffOptions{Language: editor.LanguageFor(ch.Path), Fit: true, SplitWhen: func() bool { return native.DiffSplit(c, narrow) }})
						ui.Show(func() bool { patch.Get(); return ch.Diff.Scope == "all" && ch.Diff.Partial }, func() { note(i18n.T(c, "git_diff_partial")) })
					})
				})
			})
		}
	})
	native.DiffStatus(c, i18n.T(c, "git_all_changes"), narrow, func() { columns.Draw(c, add, del) })
}
