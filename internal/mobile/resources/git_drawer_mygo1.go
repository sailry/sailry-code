//go:build mygo1

package resources

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (v *View) gitMore(c *ui.Context) {
	v.circleButton(c, moreIcon, i18n.T("common_more"), func() bool { return v.signals.busy.Get() || v.tree == "" && v.client != nil }, v.openRemote)
}
func (v *View) gitDetailAction(c *ui.Context) {
	if v.diff != nil && v.discardKind(v.diff) != "" && v.menu == "" {
		v.circleButton(c, moreIcon, i18n.T("common_more"), v.signals.busy, v.discard)
		return
	}
	ui.Box().Style(s.Width(44))
}

// Size action sheets to the visible rows plus the handle, header, gaps and
// safe area. A percentage alone clips the last button on shorter phones.
func (v *View) gitFraction(c *ui.Context) float32 {
	height := c.Size().Peek().Height
	bottom := c.SafeArea().Peek().Bottom
	sheet := func(content float32) float32 { return (92 + content + bottom) / max(1, height) }
	switch v.menu {
	case "gitRemote":
		if v.branches["sync"] == nil {
			return sheet(56)
		}
		if !v.hasIndex() {
			return sheet(78)
		}
		return sheet(78 + 10 + 3*56 + 2)
	case "gitTree", "gitBranch":
		return sheet(142 + 10 + 48)
	case "gitCommit":
		return min(.78, sheet(225+72*float32(max(0, len(v.staged)-1))))
	case "gitFiles":
		return .63
	}
	if v.branch != nil {
		return sheet(3*56 + 1 + 10)
	}
	return .77
}
func (v *View) gitDetail(c *ui.Context) {
	switch v.menu {
	case "gitCommit":
		v.drawCommitReview(c)
	case "gitRemote":
		v.remoteMenu(c)
	case "gitBranch", "gitTree":
		v.creationForm(c)
	case "gitFiles":
		v.commitFiles(c)
	default:
		switch {
		case v.diff != nil:
			ui.DynamicOn(func() bool { return compactPatch(c) }, func(compact bool) { v.drawDiff(c, compact) })
		case v.commit != nil:
			ui.DynamicOn(func() bool { return compactPatch(c) }, func(compact bool) { v.drawCommit(c, compact) })
		case v.branch != nil:
			v.branchMenu(c)
		}
	}
}

func (v *View) creationForm(c *ui.Context) {
	t := &s.Palette
	label := i18n.T("git_branch_name")
	var input form.Fields
	viewport.Scroll(c).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Background(t.Surface), s.Radius(22), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Height(24)).Children(func() {
				glyph(c, branchIcon, 18, t.Text)
				text(c, i18n.With("git_branch_base", "branch", v.branchName()), 16, t.Text).Style(s.Grow(1), s.Basis(0), s.Ellipsis("…"))
			})
			text(c, label, 14, t.TextMuted)
			input.Input(v.signals.branch).Placeholder("fix/mobile-login").OnChange(func() { v.newBranch = v.signals.branch.Peek() }).Label(label).Style(s.Height(46), s.Width(s.Fill)).Style(s.Background(t.SurfaceHover), s.BorderWidth(0), s.Radius(14), s.PaddingX(14), s.FontSize(15))
		})
	})
	submit := v.createBranch
	if v.menu == "gitTree" {
		submit = v.createWorktree
	}
	primary(c, v.gitTitle()).Style(s.Width(s.Fill), s.Height(48), s.Radius(16), s.Shrink(0)).KeepFocus().Disabled(func() bool { return strings.TrimSpace(v.signals.branch.Get()) == "" || v.signals.locked.Get() }).OnClick(input.Guard(c, v.event(submit)))
}

func (v *View) branchMenu(c *ui.Context) {
	viewport.Scroll(c).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			action := func(icon *ui.SVG, title, kind string) {
				v.actionRow(c, icon, title, v.signals.locked, kind == "delete", func() { v.branchAction(kind, title) })
			}
			sectionCard(c, func() {
				action(branchIcon, i18n.T("git_switch_branch"), "switch")
				divider(c)
				action(mergeIcon, i18n.T("git_merge_into_current_branch"), "merge")
			})
			sectionCard(c, func() { action(trashIcon, i18n.T("git_delete_branch"), "delete") })
		})
	})
}

func (v *View) remoteMenu(c *ui.Context) {
	t := &s.Palette
	sync, _ := v.branches["sync"].(object)
	upstream := wire.String(sync, "upstream")
	branch := wire.String(v.status, "branch")
	tracking := branch != "" && upstream != "" && branch == wire.String(v.branches, "current") && sync["operation"] == nil
	refresh := func() {
		v.menu = ""
		if v.client == nil {
			v.exampleGit()
		} else {
			v.inspect()
		}
	}
	viewport.Scroll(c).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			if sync != nil {
				sectionCard(c, func() {
					ui.Row().Style(s.Width(s.Fill), s.Height(78), s.PaddingX(16), s.Gap(12), s.Align(s.Center)).Children(func() {
						tile(c, globeIcon, t.Accent)
						ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(4)).Children(func() {
							title := strings.TrimSuffix(upstream, "/"+branch)
							if title == "" {
								title = i18n.T("git_no_upstream")
							}
							text(c, title, 16, t.Text).Style(s.Ellipsis("…"))
							text(c, v.branchName(), 14, t.TextMuted).Style(s.Ellipsis("…"))
						})
						if ahead, behind := gitNumber(sync, "ahead"), gitNumber(sync, "behind"); upstream != "" && (ahead > 0 || behind > 0) {
							text(c, fmt.Sprintf("↑ %d   ↓ %d", ahead, behind), 14, t.TextMuted)
						}
						v.circleButton(c, refreshIcon, i18n.T("common_refresh"), v.signals.busy, refresh)
					})
				})
			}
			if sync == nil {
				sectionCard(c, func() { v.actionRow(c, refreshIcon, i18n.T("common_refresh"), v.signals.busy, false, refresh) })
			} else if v.hasIndex() {
				sectionCard(c, func() {
					for i, op := range []struct {
						kind, title string
						icon        *ui.SVG
					}{
						{"fetch", i18n.T("git_fetch"), switchIcon},
						{"pull", i18n.T("git_pull"), pullIcon},
						{"push", i18n.T("git_push"), pushIcon},
					} {
						if i > 0 {
							divider(c)
						}
						v.actionRow(c, op.icon, op.title, func() bool { return v.signals.locked.Get() || op.kind != "fetch" && !tracking }, false, func() { v.syncBranch(op.kind, op.title) })
					}
				})
			}
		})
	})
}

func (v *View) drawCommitReview(c *ui.Context) {
	t := &s.Palette
	review := v.review
	if review == nil {
		return
	}
	viewport.Frame(c).Children(func() {
		viewport.List(c, v.commitList.scroll(), 1+len(v.staged), func(i int) {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				if i == 0 {
					ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(10)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
							glyph(c, branchIcon, 18, t.Text)
							text(c, v.branchName(), 16, t.Text).Style(s.Grow(1), s.Basis(0), s.Ellipsis("…"))
							badge(c, i18n.T("diff_staged"), t.Success)
						})
						ui.Text(review.detail).Style(s.FontSize(16), s.Width(s.Fill), s.TextColor(t.Text))
					})
				} else {
					v.gitFile(c, v.staged[i-1], "staged", nil)
				}
				if i < len(v.staged) {
					divider(c)
				}
			})
		}).Style(s.Size(s.Fill))
	})
	ui.Row().Style(s.Width(s.Fill), s.Height(48), s.Gap(10), s.Shrink(0)).Children(func() {
		ui.Button(i18n.T("common_cancel")).Style(s.Grow(1), s.Basis(0), s.Height(s.Fill), s.Radius(15)).Disabled(v.signals.busy).OnClick(func() { v.Back() })
		primary(c, i18n.T("git_confirm_commit")).Style(s.Grow(1), s.Basis(0), s.Height(s.Fill), s.PaddingX(6), s.Radius(15)).Disabled(v.signals.locked).OnClick(v.event(func() {
			if v.review != review || !v.writable() {
				return
			}
			v.menu, v.review = "", nil
			review.apply()
		}))
	})
}
