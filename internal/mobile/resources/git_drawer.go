package resources

import (
	"fmt"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

var (
	pullIcon = outline("M20 12H4m7 7-7-7 7-7")
	pushIcon = outline("M12 20V4m-7 7 7-7 7 7")
)

func (v *View) gitMore(c *ui.Context) {
	circleButton(c, moreIcon, i18n.T("common_more"), v.busy || v.tree == "" && v.client != nil, v.openRemote)
}

func (v *View) openRemote() {
	if v.busy || v.detailOpen() {
		return
	}
	v.menu = "gitRemote"
	if v.status != nil && v.status["kind"] != "directory" && v.branches == nil {
		v.gitCall("list_git_branches", false, object{}, v.setBranches)
	}
}

func (v *View) gitDetailAction(c *ui.Context) {
	if v.diff != nil && v.discardKind(v.diff) != "" && v.menu == "" {
		circleButton(c, moreIcon, i18n.T("common_more"), v.busy, v.discard)
		return
	}
	ui.Box(c).Width(44)
}

func (v *View) gitTitle() string {
	switch v.menu {
	case "gitRemote":
		return i18n.T("git_remote_actions")
	case "gitBranch":
		return i18n.T("git_create_branch")
	case "gitTree":
		return i18n.T("git_create_worktree")
	case "gitFiles":
		return i18n.T("diff_changed_files")
	case "gitCommit":
		if v.review != nil {
			return v.review.title
		}
	}
	switch {
	case v.diff != nil:
		return path.Base(wire.String(v.diff, "path"))
	case v.commit != nil:
		return i18n.T("git_commit_details")
	case v.branch != nil:
		return wire.String(v.branch, "name")
	}
	return ""
}

// Size action sheets to the visible rows plus the handle, header, gaps and
// safe area. A percentage alone clips the last button on shorter phones.
func (v *View) gitFraction(c *ui.Context) float32 {
	_, height := c.Size()
	_, _, bottom, _ := c.SafeArea()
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

func (v *View) backGit() bool {
	if v.busy {
		return v.detailOpen()
	}
	switch {
	case v.menu != "":
		if v.menu == "gitBranch" || v.menu == "gitTree" {
			v.newBranch = ""
		}
		v.menu, v.review = "", nil
	case v.diff != nil:
		v.showDiff(nil)
		if files := wire.Objects(v.commit, "files"); len(files) > 0 {
			v.preparePatch(files[0])
		}
	case v.commit != nil:
		v.commit, v.lines = nil, nil
		v.commitList, v.diffList = ui.ListState{}, ui.ListState{}
	case v.branch != nil:
		v.branch = nil
	default:
		return false
	}
	v.issue = ""
	return true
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
			v.drawDiff(c)
		case v.commit != nil:
			v.drawCommit(c)
		case v.branch != nil:
			v.branchMenu(c)
		}
	}
}

func (v *View) creationForm(c *ui.Context) {
	t := c.Theme()
	label := i18n.T("git_branch_name")
	var input form.Fields
	viewport.Scroll(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Padding(16).Background(t.Surface).Radius(22).Gap(10).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(10).Height(24).Children(func() {
				glyph(c, branchIcon, 18, t.Text)
				text(c, i18n.With("git_branch_base", "branch", v.branchName()), 16, t.Text).Grow(1).Basis(0).Ellipsis("…")
			})
			text(c, label, 14, t.TextMuted)
			input.Editor(c, &v.newBranch, false).Height(46).FillWidth().Label(label).Placeholder("fix/mobile-login").
				Background(t.SurfaceHover).Border(0, t.SurfaceHover).Radius(14).PaddingX(14).FontSize(15)
		})
	})
	submit := v.createBranch
	if v.menu == "gitTree" {
		submit = v.createWorktree
	}
	primary(c, v.gitTitle()).FillWidth().Height(48).Radius(16).Shrink(0).KeepFocus().
		Disabled(strings.TrimSpace(v.newBranch) == "" || !v.writable()).OnClick(input.Guard(c, submit))
}

func (v *View) branchMenu(c *ui.Context) {
	viewport.Scroll(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			action := func(icon *ui.SVG, title, kind string) {
				actionRow(c, icon, title, !v.writable(), kind == "delete", func() { v.branchAction(kind, title) })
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
	t := c.Theme()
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
	viewport.Scroll(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			if sync != nil {
				sectionCard(c, func() {
					ui.Row(c).FillWidth().Height(78).PaddingX(16).Gap(12).AlignItems(ui.Center).Children(func() {
						tile(c, globeIcon, t.Accent)
						ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
							title := strings.TrimSuffix(upstream, "/"+branch)
							if title == "" {
								title = i18n.T("git_no_upstream")
							}
							text(c, title, 16, t.Text).Ellipsis("…")
							text(c, v.branchName(), 14, t.TextMuted).Ellipsis("…")
						})
						if ahead, behind := gitNumber(sync, "ahead"), gitNumber(sync, "behind"); upstream != "" && (ahead > 0 || behind > 0) {
							text(c, fmt.Sprintf("↑ %d   ↓ %d", ahead, behind), 14, t.TextMuted)
						}
						circleButton(c, refreshIcon, i18n.T("common_refresh"), v.busy, refresh)
					})
				})
			}
			if sync == nil {
				sectionCard(c, func() { actionRow(c, refreshIcon, i18n.T("common_refresh"), v.busy, false, refresh) })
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
						actionRow(c, op.icon, op.title, !v.writable() || op.kind != "fetch" && !tracking, false, func() { v.syncBranch(op.kind, op.title) })
					}
				})
			}
		})
	})
}

// Keep the payload captured by commitStaged, including its original guards.
// The review has a dedicated layout so all staged files can be checked.
func (v *View) reviewCommit() {
	if v.detailOpen() || len(v.staged) == 0 {
		return
	}
	v.commitStaged()
	if v.ask != nil {
		v.menu, v.review, v.ask = "gitCommit", v.ask, nil
		v.commitList = ui.ListState{}
	}
}

func (v *View) drawCommitReview(c *ui.Context) {
	t := c.Theme()
	review := v.review
	if review == nil {
		return
	}
	viewport.Frame(c).Children(func() {
		viewport.List(c, &v.commitList, 1+len(v.staged), func(i int) {
			ui.Column(c).FillWidth().Children(func() {
				if i == 0 {
					ui.Column(c).FillWidth().Padding(16).Gap(10).Children(func() {
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							glyph(c, branchIcon, 18, t.Text)
							text(c, v.branchName(), 16, t.Text).Grow(1).Basis(0).Ellipsis("…")
							badge(c, i18n.T("diff_staged"), t.Success)
						})
						ui.Text(c, review.detail).FontSize(16).FillWidth().TextColor(t.Text)
					})
				} else {
					gitFile(c, v.staged[i-1], "staged", nil)
				}
				if i < len(v.staged) {
					divider(c)
				}
			})
		}).Fill()
	})
	ui.Row(c).FillWidth().Height(48).Gap(10).Shrink(0).Children(func() {
		ui.Button(c, i18n.T("common_cancel")).Grow(1).Basis(0).FillHeight().Radius(15).Disabled(v.busy).OnClick(func() { v.Back() })
		primary(c, i18n.T("git_confirm_commit")).Grow(1).Basis(0).FillHeight().PaddingX(6).Radius(15).Disabled(!v.writable()).OnClick(func() {
			if v.review != review || !v.writable() {
				return
			}
			v.menu, v.review = "", nil
			review.apply()
		})
	})
}

func (v *View) gitActionSheet() bool {
	return v.section == "git" && v.pending == nil && v.file == nil && (v.menu != "" || v.branch != nil)
}
