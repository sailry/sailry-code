package desktop

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func (pr *repository) history(c *ui.Context, own bool) {
	b, v := pr.bindings(), &pr.view
	ui.Watch(func() bool { b.log.Get(); return pr.logDirty }, func(dirty, _ bool) {
		if dirty {
			pr.readGitLog(nil)
		}
	})
	ui.Show(func() bool { b.log.Get(); return len(pr.Data.Repo.Commits) > 0 }, func() {
		list := ui.ScrollView().Key("history").TrackScroll(scroll(&v.history, own)).Style(s.Grow(1), s.MinHeight(0), s.Padding(8, graphInset))
		size := list.Size()
		// The first layout publishes a size even when the graph's available
		// width is unchanged. Keep the original hit targets in that case.
		width := ui.NewMemo(func() float32 {
			if measured := size.Get().Width; measured > 0 {
				return measured
			}
			return v.side
		})
		list.Children(func() {
			// A read publishes loading, pagination and rows on the same signal.
			// Only a different page or checked-out branch changes the graph.
			type page struct {
				fingerprint uint64
				branch      string
				live        bool
			}
			rows := ui.NewMemo(func() page {
				b.log.Get()
				b.refs.Get()
				repo := &pr.Data.Repo
				return page{commitsFingerprint(repo.Commits), repo.Branch, pr.live()}
			})
			clock := revision()
			ui.Dynamic(func() {
				state := rows.Get()
				clock.Get()
				if !pr.historyGraph(c, width.Get(), state.fingerprint) {
					pr.historyList(c)
				} else if state.live {
					if delay := nextHistoryAge(pr.Data.Repo.Commits, c.Now()); delay > 0 {
						ui.OnCleanup(c.After(delay, clock.Notify))
					}
				}
			})
			ui.DynamicOn(func() GitHistoryState {
				b.log.Get()
				if !pr.live() {
					return GitHistoryState{}
				}
				state := v.log
				state.Next = state.Next && !state.Loading
				return state
			}, func(state GitHistoryState) {
				muted := func() s.Color { return theme.Of(c).MutedForeground }
				if state.Partial {
					ui.Text(i18n.T(c, "git_history_partial")).Style(s.FontSize(kit.RowFont), s.Padding(8), s.TextColor(muted))
				}
				switch {
				case state.Loading:
					ui.Row().Key("more").Style(s.Width(s.Fill), s.Height(32), s.Align(s.Center), s.Justify(s.Center)).Children(func() { kit.Loader(c, 16) })
				case state.Next:
					label := i18n.T(c, "files_load_more")
					kit.Ghost(c, label, false).Key("more").Style(s.Width(s.Fill), s.Height(32), s.TextColor(muted)).Children(func() { ui.Text(label).Style(s.FontSize(kit.RowFont), s.SingleLine(true)) }).OnClick(func() {
						if pr.host.Read != nil {
							pr.gitHistoryMore()
						} else if pr.Actions != nil && pr.Actions.GitHistory != nil {
							pr.Actions.GitHistory()
						}
					})
				}
			})
		})
	}, func() {
		ui.Show(func() bool { b.log.Get(); return pr.live() && v.log.Loading }, func() {
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() { kit.Loader(c, 20) })
		}, func() {
			kit.Result(c, kit.ResultProps{Icon: icons.Clock, Title: i18n.T(c, "git_history_empty")}).Style(s.Grow(1), s.Justify(s.Center))
		})
	})
}

func (pr *repository) commitRow(c *ui.Context, cm native.WorkspaceCommit, subject string, selected *ui.Selector[string]) ui.Element {
	return ui.ButtonBase().Key(cm.ID).Role(ui.RoleOption).Label(subject).AccessSelected(func() bool { return selected.Is(cm.ID) }).Style(s.Width(s.Fill), s.Cursor(s.CursorPointer), s.Radius(func() float32 { return theme.Of(c).Radius })).ContextMenu(func(m *ui.Menu) { fillNative(c, m, pr.menus(c).commitActions(cm)) }).OnClick(func() { pr.pickCommit(cm.ID) })
}

func (pr *repository) drawGraph(c *ui.Context, commits []graphCommit, gutter float32, now time.Time) bool {
	top, height := kit.CommitGraphRows(c)
	selected := ui.NewSelector[string](pr.bindings().selectedCommit)
	built := false
	ui.Column().Key("graph").Style(s.Width(s.Fill)).Children(func() {
		var graph ui.Element
		if graph, built = kit.CommitGraph(c, i18n.T(c, "git_view_history"), commits); !built {
			return
		}
		// The graph paints the same rows as the interactive list above it.
		// Expose only the rows that own selection, tooltips and activation.
		graph.AccessHidden(true)
		ui.Column().Key("rows").Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(s.Fill), s.PaddingY(top)).Role(ui.RoleListBox).Label(i18n.T(c, "git_view_history")).Children(func() {
			for i, cm := range pr.Data.Repo.Commits {
				row := pr.commitRow(c, cm, commits[i].Message, selected).Style(s.Height(height), s.Shrink(0))
				kit.Tooltip(c, row, pr.commitTip(c, cm, now))
				var chosen bool
				ui.Watch(func() bool { return selected.Is(cm.ID) }, func(on, _ bool) {
					chosen = on
					row.Repaint()
				})
				row.Draw(func(pt *ui.Painter, r ui.Rect) {
					p := theme.Of(c)
					fill := p.Hover
					if chosen {
						fill = p.Selected()
					} else if !pt.Hovered() {
						return
					}
					pt.Fill(ui.Rect{X: r.X + gutter - 6, Y: r.Y + 2, W: r.W - gutter + 6, H: r.H - 4}, fill, p.Radius)
				})
			}
		})
	})
	return built
}

func (pr *repository) historyList(c *ui.Context) {
	selected := ui.NewSelector[string](pr.bindings().selectedCommit)
	muted := func() s.Color { return theme.Of(c).MutedForeground }
	for _, cm := range pr.Data.Repo.Commits {
		subject, _, _ := strings.Cut(cm.Message, "\n")
		row := pr.commitRow(c, cm, subject, selected).Style(s.PaddingX(8), s.Gap(8), s.Dynamic(func() s.Attr {
			p := theme.Of(c)
			return s.Of(s.TextColor(p.MutedForeground), s.Hover(s.TextColor(p.Foreground)), s.When(selected.Is(cm.ID), s.Background(p.Selected()), s.TextColor(p.HoverForeground)))
		}))
		row.Children(func() {
			ui.Column().Key("track").Style(s.Width(12), s.MinHeight(40), s.AlignSelf(s.Stretch), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Box().Style(s.Position(s.Absolute), s.Left(5.5), s.Top(0), s.Bottom(0), s.Width(1), s.Background(muted))
				ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(muted))
			})
			ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(kit.TitleGap), s.PaddingY(6)).Children(func() {
				ui.Text(subject).Style(s.FontSize(kit.RowFont), s.SingleLine(true))
				ui.Row().Style(s.Gap(8), s.MinWidth(0), s.TextColor(muted)).Children(func() {
					field := func(icon *ui.SVG, value string, shrink float32) {
						ui.Row().Style(s.Gap(4), s.MinWidth(0), s.Shrink(shrink)).Children(func() {
							ui.Icon(icon).Style(s.FontSize(12), s.Shrink(0))
							ui.Text(value).Style(s.FontSize(kit.RowFont), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
						})
					}
					field(icons.Hash, cm.ID[:min(8, len(cm.ID))], 0)
					field(icons.User, cm.Author, 1)
					if branch := commitBranch(cm, pr.Data.Repo.Branch); branch != "" {
						field(icons.GitBranch, branch, 1)
					}
				})
			})
		})
	}
}
