package desktop

import (
	"slices"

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
	b := pr.bindings()
	type counts struct {
		columns  kit.ChangeColumns
		add, del int
	}
	type snapshot struct {
		paths []string
		index map[string]int
		total counts
	}
	// A fresh status replaces the slice and its entries. Keep the editor,
	// expansion state and hit target by path, and resolve the current file
	// whenever status or that file's patch changes.
	items := ui.NewMemoFunc(func() snapshot {
		b.status.Get()
		changes := pr.Data.Changes
		out := snapshot{paths: make([]string, len(changes)), index: make(map[string]int, len(changes))}
		for i, ch := range changes {
			out.paths[i], out.index[ch.Path] = ch.Path, i
			out.total.add += ch.Added
			out.total.del += ch.Removed
		}
		out.total.columns = kit.MeasureChangeColumns(c, out.total.add, out.total.del)
		return out
	}, nil)
	order := ui.NewMemoFunc(func() []string { return items.Get().paths }, slices.Equal[[]string])
	drawCounts := func(get func() counts) {
		values := ui.NewMemo(get)
		ui.Dynamic(func() { v := values.Get(); v.columns.Draw(c, v.add, v.del) })
	}
	muted := func() s.Color { return theme.Of(c).MutedForeground }
	border := func() s.Color { return theme.Of(c).WorkspaceBorder() }
	ui.Show(func() bool { return len(order.Get()) == 0 }, func() {
		kit.Result(c, kit.ResultProps{Icon: icons.GitBranch, Title: i18n.T(c, "git_no_changes")}).Style(s.Grow(1), s.Justify(s.Center))
	}, func() {
		native.GitFileList(c, "git-combined").Children(func() {
			ui.For(order.Get, func(path string) string { return path }, func(path string) {
				current := func() native.WorkspaceChange {
					if i, ok := items.Get().index[path]; ok && i < len(pr.Data.Changes) && pr.Data.Changes[i].Path == path {
						return pr.Data.Changes[i]
					}
					return native.WorkspaceChange{}
				}
				i := items.Peek().index[path]
				initial, overridden := pr.view.diffOpen[path]
				if !overridden {
					initial = i < combinedAutoOpenLimit
				}
				open := ui.NewSignal(initial)
				ui.Column().Key(path).Style(s.Shrink(0), s.Radius(func() float32 { return theme.Of(c).Radius }), s.BorderWidth(1), s.BorderColor(border), s.Overflow(s.Clip)).Children(func() {
					head := ui.ButtonBase().Key("heading").Label(path).Expanded(open).Style(s.Height(32), s.PaddingX(gitRowInset), s.Gap(8), s.Cursor(s.CursorPointer), s.Dynamic(func() s.Attr { return s.Hover(s.Background(theme.Of(c).Hover)) }))
					head.Children(func() {
						ui.Icon(func() *ui.SVG {
							if open.Get() {
								return icons.ChevronDown
							}
							return icons.ChevronRight
						}).Style(s.FontSize(12), s.Shrink(0), s.TextColor(muted))
						ui.Row().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(8)).Children(func() {
							ui.Text(baseName(path)).Style(s.FontSize(kit.RowFont), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
							if dir := parentDir(path); dir != "" {
								ui.Text(dir).Style(s.FontSize(kit.RowFont), s.SingleLine(true), s.Shrink(1), s.MinWidth(0), s.TextColor(muted))
							}
						})
						drawCounts(func() counts { ch := current(); return counts{items.Get().total.columns, ch.Added, ch.Removed} })
						ui.Show(func() bool { b.status.Get(); return !pr.checkpointOnly() }, func() {
							kit.IconButton(c, icons.Undo, i18n.T(c, "turn_changes_undo"), 24, false).Key("undo").OnClick(func() {
								pr.openConfirm(confirm{open: true, title: i18n.T(c, "turn_changes_undo"), message: i18n.T(c, "git_discard_all_confirm"), target: path, run: func(c *ui.Context) {
									pr.dispatch(c, native.GitAction{Kind: "git_discard_all", Paths: []string{path}})
								}})
							})
						})
					}).OnClick(func() {
						if pr.view.diffOpen == nil {
							pr.view.diffOpen = make(map[string]bool)
						}
						pr.view.diffOpen[path] = !open.Peek()
						open.Set(pr.view.diffOpen[path])
					})
					ui.Show(open, func() {
						patch := b.patch(path)
						ui.WatchFunc(b.status.Get, func(_, _ struct{}) {
							if _, ok := items.Peek().index[path]; ok {
								pr.readVisibleDiff(path, "all")
							}
						}, nil)
						note := func(text string) { ui.Text(text).Style(s.FontSize(kit.RowFont), s.Padding(8, 12), s.TextColor(muted)) }
						ui.Show(func() bool { patch.Get(); diff := current().Diff; return diff.Scope == "all" && diff.Binary }, func() {
							ui.Text(func() string { patch.Get(); return native.BinaryDiff(c, current().Diff.Size) }).Style(s.FontSize(kit.RowFont), s.Padding(8, 12), s.TextColor(muted))
						}, func() {
							box := ui.Column().Key("diff").Style(s.BorderWidth(1, 0, 0, 0), s.BorderColor(border))
							texts := ui.NewMemo(func() [2]string {
								patch.Get()
								old, next := native.DiffTexts(box, current())
								return [2]string{old, next}
							})
							kit.Diff(c, box, func() string { return texts.Get()[0] }, func() string { return texts.Get()[1] }, kit.DiffOptions{Language: editor.LanguageFor(path), Fit: true, SplitWhen: func() bool { return native.DiffSplit(c, narrow) }})
							ui.Show(func() bool { patch.Get(); diff := current().Diff; return diff.Scope == "all" && diff.Partial }, func() { note(i18n.T(c, "git_diff_partial")) })
						})
					})
				})
			})
		})
		native.DiffStatus(c, i18n.T(c, "git_all_changes"), narrow, func() { drawCounts(func() counts { return items.Get().total }) })
	})
}
