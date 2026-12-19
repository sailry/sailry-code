//go:build !mygo1

package desktop

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// history is the commits, newest first, as a graph: the SDK's CommitGraph
// draws the lanes, the merges and each commit's line, and a row of ours
// over each takes the click, the selection and the right-click menu, which
// the graph's own rows do not. A history the graph cannot draw (a Node that
// sends no parents, a parent listed before its child) is the plain list.
// The Node reads it a page at a time and the list grows by Load more at
// its end: the graph draws a line only between commits of one list, so the
// lines run on from page to page.
func (pr *repository) history(c *ui.Context, own bool) {
	p := theme.Of(c)
	v := &pr.view
	if pr.logDirty {
		pr.readGitLog(nil)
	}
	repo := &pr.Data.Repo
	if pr.live() && v.log.Loading && len(repo.Commits) == 0 {
		ui.Column(c).Grow(1).Center().Children(func() { kit.Loader(c, 20) })
		return
	}
	if len(repo.Commits) == 0 {
		kit.Result(c, kit.ResultProps{Icon: icons.Clock, Title: i18n.T(c, "git_history_empty")}).Grow(1).Justify(ui.Center)
		return
	}
	ui.Scroll(c.Key("history")).TrackScroll(scroll(&v.history, own)).Grow(1).Padding(8, graphInset).Children(func() {
		if !pr.historyGraph(c) {
			pr.historyList(c)
		}
		if !pr.live() {
			return
		}
		if v.log.Partial {
			ui.Text(c, i18n.T(c, "git_history_partial")).FontSize(kit.RowFont).Padding(8).TextColor(p.MutedForeground)
		}
		switch {
		case v.log.Loading:
			ui.Row(c.Key("more")).FillWidth().Height(32).Center().Children(func() { kit.Loader(c, 16) })
		case v.log.Next:
			label := i18n.T(c, "files_load_more")
			kit.Ghost(c.Key("more"), label, false).FillWidth().Height(32).TextColor(p.MutedForeground).Children(func() {
				ui.Text(c, label).FontSize(kit.RowFont).SingleLine()
			}).OnClick(func() {
				if pr.host.Read != nil {
					pr.gitHistoryMore()
				} else if pr.Actions != nil && pr.Actions.GitHistory != nil {
					pr.Actions.GitHistory()
				}
			})
		}
	})
}

// commitRow makes b a commit's row: chosen by a click, with the commit's
// right-click menu, the system's.
func (pr *repository) commitRow(c *ui.Context, b ui.Element, cm native.WorkspaceCommit) ui.Element {
	g := pr.menus(c)
	return b.Cursor(ui.CursorPointer).AccessSelected(pr.view.commitID == cm.ID).
		ContextMenu(func(m *ui.Menu) { fillNative(c, m, g.commitActions(cm)) }).
		OnClick(func() { pr.pickCommit(cm.ID) })
}

func (pr *repository) drawGraph(c *ui.Context, commits []graphCommit, gutter float32, now time.Time) bool {
	p, v, repo := theme.Of(c), &pr.view, &pr.Data.Repo
	top, height := kit.CommitGraphRows(c)
	// The fills are painted under the graph, by the rows built over it, and
	// start after the lanes: a dot keeps the list's background around it,
	// which a fill under it would show as a ring.
	selected, hovered := -1, -1
	box := ui.Column(c.Key("graph")).FillWidth()
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		row := func(i int, fill ui.Color) {
			if i >= 0 {
				pt.Fill(ui.Rect{X: r.X + gutter - 6, Y: r.Y + top + float32(i)*height + 2, W: r.W - gutter + 6, H: height - 4}, fill, p.Radius)
			}
		}
		if hovered != selected {
			row(hovered, p.Hover)
		}
		row(selected, p.Selected())
	})
	built := false
	box.Children(func() {
		if _, built = kit.CommitGraph(c, i18n.T(c, "git_view_history"), commits); !built {
			return
		}
		// The rows are the options of a list to choose from; the graph under
		// them is the same commits as a list to read.
		ui.Column(c.Key("rows")).Absolute().Top(0).Left(0).Right(0).PaddingY(top).Role(ui.RoleListBox).Label(i18n.T(c, "git_view_history")).Children(func() {
			for i, cm := range repo.Commits {
				b := pr.commitRow(c, ui.ButtonBase(c.Key(cm.ID)).Role(ui.RoleOption).Label(commits[i].Message).FillWidth().Height(height).Radius(p.Radius), cm)
				kit.Tooltip(c, b, pr.commitTip(c, cm, now))
				if v.commitID == cm.ID {
					selected = i
				}
				if b.Hovered() {
					hovered = i
				}
			}
		})
	})
	return built
}

// historyList is the page as plain rows, where there is no graph to draw:
// a track with a dot, the subject, and the short ID, author and branch.
func (pr *repository) historyList(c *ui.Context) {
	p := theme.Of(c)
	v := &pr.view
	repo := &pr.Data.Repo
	for _, cm := range repo.Commits {
		subject, _, _ := strings.Cut(cm.Message, "\n")
		b := pr.commitRow(c, ui.ButtonBase(c.Key(cm.ID)).Role(ui.RoleOption).Label(subject).FillWidth().PaddingX(8).Gap(8).Radius(p.Radius).TextColor(p.MutedForeground), cm)
		switch {
		case v.commitID == cm.ID:
			b.Background(p.Selected()).TextColor(p.HoverForeground)
		case b.Hovered():
			b.TextColor(p.Foreground)
		}
		b.Children(func() {
			ui.Column(c.Key("track")).Width(12).MinHeight(40).AlignSelf(ui.Stretch).Shrink(0).Center().Children(func() {
				ui.Box(c).Absolute().Left(5.5).Top(0).Bottom(0).Width(1).Background(p.MutedForeground)
				ui.Box(c).Size(8, 8).Radius(4).Background(p.MutedForeground)
			})
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(kit.TitleGap).PaddingY(6).Children(func() {
				ui.Text(c, subject).FontSize(kit.RowFont).SingleLine()
				ui.Row(c).Gap(8).MinWidth(0).TextColor(p.MutedForeground).Children(func() {
					field := func(icon *ui.SVG, value string, shrink float32) {
						ui.Row(c).Gap(4).MinWidth(0).Shrink(shrink).Children(func() {
							ui.Icon(c, icon).FontSize(12).Shrink(0)
							ui.Text(c, value).FontSize(kit.RowFont).SingleLine().Shrink(1).MinWidth(0)
						})
					}
					field(icons.Hash, cm.ID[:min(8, len(cm.ID))], 0)
					field(icons.User, cm.Author, 1)
					if branch := commitBranch(cm, repo.Branch); branch != "" {
						field(icons.GitBranch, branch, 1)
					}
				})
			})
		})
	}
}
