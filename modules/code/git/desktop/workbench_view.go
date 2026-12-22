package desktop

import (
	"maps"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// Keep the editor, tab control and shortcut scope mounted across status,
// operation and branch updates. Only switching views changes the body.
func (pr *repository) GitRepository(c *ui.Context, own, stacked bool, open, reveal func(string)) {
	b := pr.bindings()
	ui.Watch(b.view.Get, func(view, _ int) { pr.view.view = view })
	selectView := func(block bool) {
		kit.Segmented(c, "git-views", b.view, []string{i18n.T(c, "git_view_changes"), i18n.T(c, "git_view_history")}, kit.SegmentedProps{Block: block}).Style(s.Shrink(0))
	}
	checkpoint := func() bool { b.status.Get(); return pr.checkpointOnly() }
	vacant := func() bool { b.status.Get(); return pr.gitVacant() }
	changes := func() {
		// Status snapshots replace their backing slices even when no row,
		// staging permission or conflict changed.
		type navigator struct {
			rows      []*changeRow
			nav       changeNav
			writable  bool
			conflicts map[string]bool
		}
		var cache changeProjection
		visible := ui.NewMemoFunc(func() navigator {
			b.status.Get()
			nav := b.nav.Get()
			if pr.checkpointOnly() {
				nav.grouping = "none"
			}
			return navigator{cache.rowsFor(pr.Data.Changes, nav), nav, pr.gitWritable(), maps.Clone(pr.liveState().Conflicts)}
		}, func(a, b navigator) bool {
			return a.nav == b.nav && a.writable == b.writable && slices.Equal(a.rows, b.rows) && maps.Equal(a.conflicts, b.conflicts)
		})
		ui.Dynamic(func() {
			state := visible.Get()
			columns := pr.changesToolbar(c, func(path string) { open(path); pr.changed(gitSelection) })
			pr.changeList(c, state.rows, state.nav, columns, own, open, reveal)
		})
	}
	ui.Show(checkpoint, changes, func() {
		g := pr.menus(c)
		ui.Row().Key("git-header").Style(s.Height(barHeight), s.Shrink(0), s.Gap(4)).Children(func() {
			branch := ui.NewMemo(func() string {
				b.status.Get()
				b.refs.Get()
				if name := pr.Data.Repo.Branch; name != "" {
					return name
				}
				return i18n.T(c, "git_branches")
			})
			disabled := func() bool { b.status.Get(); return !pr.gitWritable() }
			button := kit.Ghost(c, branch.Peek(), false).Key("branch").Label(branch).Disabled(disabled).Style(s.Height(32), s.PaddingX(gitRowInset), s.Gap(6), s.Shrink(1), s.MinWidth(0), s.Justify(s.Start))
			button.Children(func() {
				ui.Icon(icons.Network).Style(s.FontSize(14), s.Shrink(0))
				ui.Text(branch).Style(s.FontSize(kit.RowFont), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
				ui.Icon(icons.ChevronDown).Style(s.FontSize(12), s.Shrink(0), s.TextColor(func() s.Color { return theme.Of(c).MutedForeground }))
			}).OnClick(func() { g.choose("git_checkout", g.checkout(), "git_checkout").run(c) })
			ui.Spacer()
			if stacked {
				ui.Show(func() bool { return !vacant() }, func() { selectView(false) })
			}
			kit.MenuButton(c, "git-actions-"+pr.ID, func(button ui.Element) {
				button.Key("actions").Disabled(disabled)
				kit.IconLook(c, button, icons.EllipsisVertical, i18n.T(c, "git_actions"), "", 32, false)
			}, func(m *kit.Menu) { fill(c, m, g.root()) }, kit.MenuOptions{At: s.AnchorBottomEnd, Self: s.AnchorTopEnd})
			ui.Show(func() bool { b.operations.Get(); return pr.gitBusy() }, func() { kit.Loader(c, 16) })
		})
		ui.Show(vacant, func() { ui.Dynamic(func() { b.status.Get(); b.inspection.Get(); pr.gitEmpty(c, true) }) }, func() {
			ui.Dynamic(func() {
				b.operations.Get()
				pending := slices.Concat(pr.view.switchPending, pr.pendingGitOperations())
				if len(pending) == 0 {
					return
				}
				ui.Row().Key("git-switch-pending").Style(s.Padding(8, gitRowInset), s.Gap(8)).Children(func() {
					for index, operation := range pending {
						kit.Secondary(c, i18n.T(c, operation.Label)).Key(index).OnClick(func() {
							if operation.Run != nil {
								operation.Run(c)
							}
						})
					}
				})
			})
			if !stacked {
				ui.Column().Key("views").Style(s.Padding(8, gitRowInset, 4, gitRowInset), s.Shrink(0)).Children(func() { selectView(true) })
			}
			ui.Show(func() bool { return b.view.Get() == 1 }, func() { pr.history(c, own) }, func() { changes(); pr.commitBox(c, stacked) })
		})
	})
}

func (pr *repository) changesToolbar(c *ui.Context, open func(string)) kit.ChangeColumns {
	entries := pr.Data.Changes
	add, del := 0, 0
	var staged, unstaged bool
	for _, e := range entries {
		staged = staged || e.Staged != ""
		unstaged = unstaged || pr.canStage(e, false)
		add += e.Added
		del += e.Removed
	}
	columns := kit.MeasureChangeColumns(c, add, del)
	key, kind := "git_unstage", "git_unstage_all"
	if unstaged {
		key, kind = "git_stage", "git_stage_all"
	}
	ui.Row().Key("git-toolbar").Style(s.PaddingEnd(gitRowInset), s.PaddingY(2), s.Gap(4), s.Align(s.Center), s.Shrink(0)).Children(func() {
		label := i18n.T(c, "git_diff")
		button := kit.Ghost(c, label, false).Key("diff").Style(s.Height(32), s.PaddingX(gitRowInset)).Disabled(len(entries) == 0)
		kit.Tooltip(c, button, i18n.T(c, "git_view_diff"))
		button.Children(func() { ui.Text(label).Style(s.FontSize(kit.RowFont)) }).OnClick(func() { open(allChanges) })
		columns.Draw(c, add, del)
		if pr.checkpointOnly() {
			return
		}
		ui.Spacer()
		kit.SplitButton(c, "git-stage-"+pr.ID, i18n.T(c, key), i18n.T(c, "more"), kit.SplitProps{Disabled: !staged && !unstaged}, func(m *kit.Menu) { fill(c, m, pr.menus(c).changes()[:2]) }).OnClick(func() { pr.dispatch(c, native.GitAction{Kind: kind}) })
	})
	return columns
}

func (pr *repository) commitBox(c *ui.Context, stacked bool) {
	b, v := pr.bindings(), &pr.view
	ui.Column().Key("git-commit").Style(s.Padding(8, gitRowInset), s.Gap(8), s.Shrink(0)).Children(func() {
		ui.Dynamic(func() {
			o := b.options.Get()
			if !o.amend && !o.signoff && !o.skip {
				return
			}
			ui.Row().Key("options").Style(s.Gap(8), s.TextColor(func() s.Color { return theme.Of(c).MutedForeground })).Children(func() {
				if o.amend {
					label := i18n.T(c, "git_amend")
					kit.Ghost(c, label, false).Key("amend").Style(s.Height(20), s.PaddingX(6)).Children(func() { ui.Text(label).Style(s.FontSize(kit.RowFont)) }).OnClick(pr.toggleAmend)
				}
				if o.signoff {
					ui.Text(i18n.T(c, "git_signoff")).Style(s.FontSize(kit.RowFont))
				}
				if o.skip {
					ui.Text(i18n.T(c, "git_skip_hooks")).Style(s.FontSize(kit.RowFont))
				}
			})
		})
		line := func() bool { return stacked && !b.tall.Get() }
		ui.Column().Key("entry").Style(s.Gap(8), s.When(line, s.Direction(s.Horizontal), s.Align(s.Center))).Children(func() {
			ui.Row().Key("message-box").Style(s.Align(s.Start), s.Dynamic(func() s.Attr {
				p := theme.Of(c)
				fill, shade := p.Tokens.FillTertiary.Over(p.Background), float32(.12)
				if p.Dark {
					shade = .28
				}
				if p.Variant != nil {
					fill = p.Variant.Composer.Background.Or(p.Muted)
				}
				return s.Of(s.Background(fill), s.FocusWithin(s.Background(fill.Mix(p.Primary, .035))), s.Radius(p.RadiusLg), s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Spread: -4, Color: p.Backdrop().Alpha(shade)}), s.When(line(), s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Radius(p.Radius)))
			})).Children(func() {
				label := i18n.T(c, "git_commit_message")
				input := ui.TextAreaBase(b.commit).Placeholder(label).OnChange(func() { v.commit = b.commit.Peek() })
				input.Key("message").Label(label).Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.PaddingStart(12), s.FontSize(kit.RowFont), s.PaddingY(12), s.When(line, s.PaddingY(6)), s.Height(func() float32 {
					switch {
					case line():
						return 32
					case stacked:
						return 120
					case b.tall.Get():
						return 220
					default:
						return 86
					}
				}))
				expand := ui.ButtonBase().Key("expand").Group().Label(i18n.T(c, "git_expand_commit")).Style(s.Width(32), s.Height(32), s.Align(s.Center), s.Justify(s.Center), s.Shrink(0), s.Cursor(s.CursorPointer), s.MarginTop(6), s.When(line, s.MarginTop(0)), s.MarginEnd(2))
				kit.Tooltip(c, expand, i18n.T(c, "git_expand_commit"))
				expand.Children(func() {
					ui.Box().PassThrough(true).Style(s.Width(24), s.Height(24), s.Align(s.Center), s.Justify(s.Center), s.Dynamic(func() s.Attr {
						p := theme.Of(c)
						return s.Of(s.Radius(p.Radius), s.GroupHover(s.Background(p.Hover)), s.GroupPressed(s.Background(p.Active)))
					})).Children(func() {
						ui.Icon(func() *ui.SVG {
							if b.tall.Get() {
								return icons.Minimize
							}
							return icons.Maximize
						}).PassThrough(true).Style(s.FontSize(kit.IconFont), s.TextColor(func() s.Color { return theme.Of(c).MutedForeground }))
					})
				}).OnClick(func() { v.tall = !v.tall; b.tall.Set(v.tall) })
			})
			ui.Dynamic(func() {
				kit.SplitButton(c, "git-commit-"+pr.ID, i18n.T(c, "git_commit"), i18n.T(c, "more"), kit.SplitProps{Icon: icons.Check, Fill: !line()}, func(m *kit.Menu) { fill(c, m, pr.menus(c).commitSplit()) }).Disabled(func() bool {
					b.operations.Get()
					b.status.Get()
					b.refs.Get()
					amend := b.options.Get().amend
					return !pr.gitCanCommit() || strings.TrimSpace(b.commit.Get()) == "" || amend && !pr.gitHasHead() || !amend && len(pr.Data.Changes) == 0
				}).DimDisabled(false).OnClick(func() { pr.commit(c, "auto", v.amend, v.signoff, v.after) })
			})
		})
	})
}
