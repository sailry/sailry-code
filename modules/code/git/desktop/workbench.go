package desktop

import (
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// allChanges is the item of the diff of every change (Diff, the git
// plugin's combined document); no path starts with ":".
const (
	allChanges            = ":changes"
	combinedAutoOpenLimit = 20

	// The host insets the Git viewport. Keep just one gutter for row content.
	gitRowInset = native.GitRowInset
)

// GitRepository is the Git component's side column, as the git plugin's
// view.js details lays it out: the branch and actions menu;
// Changes | History; then the changes' toolbar, their list and the commit
// box, or the history. open shows a change's diff, source a file in
// Files. Above its document the column keeps its height
// for the rows: Changes | History joins the branch's bar and the commit box
// is one line beside Commit.
func (pr *repository) GitRepository(c *ui.Context, own, stacked bool, open, reveal func(path string)) {
	if pr.checkpointOnly() {
		columns := pr.changesToolbar(c, open)
		pr.changeList(c, columns, own, open, reveal)
		return
	}
	p := theme.Of(c)
	v := &pr.view
	g := pr.menus(c)
	ui.Row(c.Key("git-header")).Height(barHeight).Shrink(0).Gap(4).Children(func() {
		branch := pr.Data.Repo.Branch
		if branch == "" {
			branch = i18n.T(c, "git_branches")
		}
		b := kit.Ghost(c.Key("branch"), branch, false).Height(32).PaddingX(gitRowInset).Gap(6).Shrink(1).MinWidth(0).Justify(ui.Start).Disabled(!pr.gitWritable())
		b.Children(func() {
			ui.Icon(c, icons.Network).FontSize(14).Shrink(0)
			ui.Text(c, branch).FontSize(kit.RowFont).SingleLine().Shrink(1).MinWidth(0)
			ui.Icon(c, icons.ChevronDown).FontSize(12).Shrink(0).TextColor(p.MutedForeground)
		}).OnClick(func() { g.choose("git_checkout", g.checkout(), "git_checkout").run(c) })
		ui.Spacer(c)
		if stacked && !pr.gitVacant() {
			kit.Segmented(c, "git-views", &v.view, []string{i18n.T(c, "git_view_changes"), i18n.T(c, "git_view_history")},
				kit.SegmentedProps{}).Shrink(0)
		}
		kit.MenuButton(c.Key("actions"), "git-actions-"+pr.ID, func(b ui.Element) {
			b.Disabled(!pr.gitWritable())
			kit.IconLook(c, b, icons.EllipsisVertical, i18n.T(c, "git_actions"), "", 32, false)
		}, func(m *kit.Menu) { fill(c, m, g.root()) }, kit.MenuOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd})
		if pr.gitBusy() {
			kit.Loader(c, 16)
		}
	})
	if pr.gitEmpty(c, true) {
		return
	}
	pending := v.switchPending
	if len(pr.mutations) != 0 {
		pending = append(slices.Clone(pending), pr.pendingGitOperations()...)
	}
	if len(pending) > 0 {
		ui.Row(c.Key("git-switch-pending")).Padding(8, gitRowInset).Gap(8).Children(func() {
			for index, operation := range pending {
				kit.Secondary(c.Key(index), i18n.T(c, operation.Label)).OnClick(func() {
					if operation.Run != nil {
						operation.Run(c)
					}
				})
			}
		})
	}
	if !stacked {
		ui.Column(c.Key("views")).Padding(8, gitRowInset, 4, gitRowInset).Shrink(0).Children(func() {
			kit.Segmented(c, "git-views", &v.view, []string{i18n.T(c, "git_view_changes"), i18n.T(c, "git_view_history")},
				kit.SegmentedProps{Block: true})
		})
	}
	if v.view == 1 {
		pr.history(c, own)
	} else {
		columns := pr.changesToolbar(c, open)
		pr.changeList(c, columns, own, open, reveal)
		pr.commitBox(c, stacked)
	}
}

// changesToolbar is Diff, the changes' total +N −M, and Stage all or
// Unstage all with its menu. Its totals size the file list columns.
func (pr *repository) changesToolbar(c *ui.Context, open func(path string)) kit.ChangeColumns {
	entries := pr.Data.Changes
	add, del := 0, 0
	var staged, unstaged bool
	for _, e := range entries {
		staged = staged || e.Staged != ""
		unstaged = unstaged || pr.canStage(e, false)
		add, del = add+e.Added, del+e.Removed
	}
	columns := kit.MeasureChangeColumns(c, add, del)
	key := "git_unstage"
	if unstaged {
		key = "git_stage"
	}
	ui.Row(c.Key("git-toolbar")).PaddingEnd(gitRowInset).PaddingY(2).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
		label := i18n.T(c, "git_diff")
		b := kit.Ghost(c.Key("diff"), label, false).Height(32).PaddingX(gitRowInset).Disabled(len(entries) == 0)
		kit.Tooltip(c, b, i18n.T(c, "git_view_diff"))
		b.Children(func() { ui.Text(c, label).FontSize(kit.RowFont) }).OnClick(func() { open(allChanges) })
		columns.Draw(c, add, del)
		if pr.checkpointOnly() {
			return
		}
		ui.Spacer(c)
		g := pr.menus(c)
		kit.SplitButton(c.Key("stage"), "git-stage-"+pr.ID, i18n.T(c, key), i18n.T(c, "more"),
			kit.SplitProps{Small: true, Disabled: !staged && !unstaged}, func(m *kit.Menu) { fill(c, m, g.changes()[:2]) }).
			OnClick(func() {
				kind := "git_unstage_all"
				if unstaged {
					kind = "git_stage_all"
				}
				pr.dispatch(c, native.GitAction{Kind: kind})
			})
	})
	return columns
}

// stagePaths are the paths Stage sends for entries. A conflicted file is
// staged only as the file of its own row, which records its resolution; a
// folder, a group and Stage all leave each conflict to be resolved by itself.
func (pr *repository) stagePaths(entries []native.WorkspaceChange, file bool) []string {
	var out []string
	for _, e := range entries {
		if pr.canStage(e, file) {
			out = append(out, e.Path)
		}
	}
	return out
}

func (pr *repository) canStage(e native.WorkspaceChange, file bool) bool {
	return (e.Unstaged != "" || e.Untracked) && (file || !pr.gitConflicted(e.Path))
}

// A frame needs only the checkbox state. Materialize the action paths on input.
func (pr *repository) stageState(row *changeRow) (checked, mixed, enabled bool) {
	hasConflicts := pr.live() && len(pr.liveState().Conflicts) > 0
	var staged, allStaged, stageable bool
	if !hasConflicts || row.entry != nil {
		// Conflict-free rows and individual file rows use the O(1) precomputed
		// bottom-up summary (a conflicted file is still stageable on its own row).
		staged = row.hasStaged
		allStaged = row.allStaged
		stageable = row.hasStageable
	} else {
		allStaged = row.allStaged
		staged = row.hasStaged
		row.visitChanges(func(e native.WorkspaceChange) bool {
			if pr.canStage(e, false) {
				stageable = true
				return false
			}
			return true
		})
	}
	scope := row.scope()
	checked = scope == "staged" || scope == "all" && allStaged
	mixed = scope == "all" && !checked && staged
	if checked {
		return checked, mixed, staged
	}
	return checked, mixed, stageable
}

// statusColor is the color of a change's letter.
func statusColor(p *theme.Palette, st string) ui.Color {
	switch st {
	case "A":
		return p.Success
	case "D":
		return p.Danger
	}
	return p.Warning
}

// changeList is the working tree's changes as a tree (view.js changes):
// the groups as headings with their count, folders when hierarchical, a
// change's letter, name, folder when flat, +N −M and stage box. A click
// moves the cursor there and opens a change's diff, the keys moving it
// open theirs; a group or folder opens and closes. The change shown is
// selected. A row's right-click menu acts on every change in it.
func (pr *repository) changeList(c *ui.Context, columns kit.ChangeColumns, own bool, open, reveal func(path string)) {
	p := theme.Of(c)
	v := &pr.view
	if len(pr.Data.Changes) == 0 {
		kit.Result(c, kit.ResultProps{Icon: icons.GitBranch, Title: i18n.T(c, "git_no_changes")}).Grow(1).Justify(ui.Center)
		return
	}
	g := pr.menus(c)
	list := ui.Scroll(c.Key("files")).TrackScroll(scroll(&v.list, own)).Grow(1).PaddingBottom(8)
	checkpoint := pr.checkpointOnly()
	nav := v.nav
	if checkpoint {
		nav.grouping = "none"
	}
	rows := changeListRows(list, pr.Data.Changes, nav)
	var shown *native.WorkspaceChange
	for i := range pr.Data.Changes {
		if pr.Data.Changes[i].Path == pr.Git.Change() {
			shown = &pr.Data.Changes[i]
		}
	}
	selected := selectedID(shown, nav.grouping, pr.Git.Scope())
	skip := 1
	if nav.grouping == "none" {
		skip = 0
	}
	list.Children(func() {
		tree := ui.TreeBase(c)
		tree.Root.Gap(0).Children(func() {
			var node func(r *changeRow)
			node = func(r *changeRow) {
				c.Key(r.id)
				var folder *bool
				if r.entry == nil {
					if v.expanded[r.id] == nil {
						o := true
						v.expanded[r.id] = &o
					}
					folder = v.expanded[r.id]
				}
				item := tree.Item(folder)
				depth := max(item.Depth()-skip, 0)
				label := r.label
				group := r.entries != nil
				groupCount := ""
				if group {
					label = i18n.T(c, label)
					groupCount = strconv.Itoa(len(r.entries))
				}
				indent := 16 * float32(depth)
				row := item.Row.Height(rowHeight).MarginStart(indent).PaddingX(gitRowInset).Gap(8).Radius(p.Radius).
					Cursor(ui.CursorPointer).Label(label).TextColor(p.MutedForeground)
				switch {
				case r.id == selected && !group:
					row.Background(p.SidebarItem(true, false)).TextColor(p.HoverForeground).AccessSelected(true)
				case row.Hovered():
					row.Background(p.SidebarItem(false, true)).TextColor(p.Foreground)
				}
				pick := func() {
					v.current = r.id
					if r.entry != nil {
						open(r.entry.Path)
						pr.Git.SetScope(r.scope())
					}
				}
				if row.Clicked() {
					pick()
					if folder != nil && row.ClickModifiers() == 0 {
						*folder = !*folder
					}
				} else if row.FocusVisible() && v.current != r.id {
					pick()
				}
				if !checkpoint {
					row.ContextMenu(func(m *ui.Menu) {
						directory := ""
						if parts := strings.SplitN(r.id, "/", 3); len(parts) == 3 && parts[0] == "dir" {
							directory = parts[2]
						}
						fillNative(c, m, g.files(r.descendants(), r.entry == nil, directory, reveal))
					})
				}
				if r.entry != nil {
					kit.Tooltip(c, row, r.entry.Path)
				}
				row.Children(func() {
					switch {
					case r.entry != nil:
						k := kind(*r.entry, r.scope())
						ui.Text(c, k).FontSize(kit.CaptionFont).Width(12).TextAlign(ui.Center).Shrink(0).TextColor(statusColor(p, k))
					case !group:
						ui.Icon(c, icons.Folder).FontSize(16).Shrink(0).TextColor(p.MutedForeground)
					}
					ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, label).FontSize(kit.RowFont).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
						if groupCount != "" {
							kit.Tag(c.Key("count"), groupCount).FontFeatures("tnum").Shrink(0)
						}
						if r.entry != nil && !nav.hierarchical {
							if dir := parentDir(r.entry.Path); dir != "" {
								ui.Text(c, dir).FontSize(kit.CaptionFont).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0).MaxWidthPercent(40).TextColor(p.MutedForeground)
							}
						}
					})
					if r.entry != nil {
						columns.Draw(c, r.entry.Added, r.entry.Removed)
					}
					if group {
						arrow := icons.ChevronRight
						if *folder {
							arrow = icons.ChevronDown
						}
						ui.Icon(c, arrow).FontSize(12).Shrink(0)
					}
					if checkpoint {
						return
					}
					checked, mixed, enabled := pr.stageState(r)
					state, label := ui.CheckOff, "git_stage"
					switch {
					case checked:
						state, label = ui.CheckOn, "git_unstage"
					case mixed:
						state = ui.CheckMixed
					}
					box := ui.CheckboxState(c.Key("check"), &state, "").Label(i18n.T(c, label)).Shrink(0).Disabled(!pr.gitWritable() || !enabled)
					if box.Changed() {
						entries := r.descendants()
						kind := "git_stage"
						var paths []string
						if checked {
							kind, paths = "git_unstage", unstagePaths(entries)
						} else {
							paths = pr.stagePaths(entries, r.entry != nil)
						}
						pr.dispatch(c, native.GitAction{Kind: kind, Paths: paths})
					}
				})
				item.Group(func() {
					if !group {
						kit.SidebarTreeGuide(c, indent+gitRowInset+8)
					}
					for _, k := range r.children {
						node(k)
					}
				})
			}
			for _, r := range rows {
				node(r)
			}
		})
	})
}

// showChange opens a change's diff in scope.
func (pr *repository) showChange(path, scope string) {
	pr.Git.Show(path)
	pr.Git.SetScope(scope)
	pr.readVisibleDiff(path, scope)
}

// source opens a changed file by its path in the project's tree.
func (pr *repository) source(path string, reveal func(string)) {
	if pr.live() {
		pr.Project.FileOpen(path)
		reveal(path)
		return
	}
	if root := pr.Data.Files; root != nil {
		if full, found := pr.Project.ResolveFilePath(root.Path + "/" + path); found {
			pr.Files.Show(full)
			reveal(full)
		}
	}
}

// commitBox is the commit message and Commit (view.js commit): the
// amend, sign-off and skip-hooks options when on, the message with its
// expand button, and Commit with its menu.
func (pr *repository) commitBox(c *ui.Context, stacked bool) {
	p := theme.Of(c)
	v := &pr.view
	g := pr.menus(c)
	ui.Column(c.Key("git-commit")).Padding(8, gitRowInset).Gap(8).Shrink(0).Children(func() {
		if v.amend || v.signoff || v.skip {
			ui.Row(c.Key("options")).Gap(8).TextColor(p.MutedForeground).Children(func() {
				if v.amend {
					label := i18n.T(c, "git_amend")
					kit.Ghost(c.Key("amend"), label, false).Height(20).PaddingX(6).
						Children(func() { ui.Text(c, label).FontSize(kit.RowFont) }).OnClick(func() { pr.toggleAmend() })
				}
				if v.signoff {
					ui.Text(c, i18n.T(c, "git_signoff")).FontSize(kit.RowFont)
				}
				if v.skip {
					ui.Text(c, i18n.T(c, "git_skip_hooks")).FontSize(kit.RowFont)
				}
			})
		}
		// Beside the document the message is a box over Commit; above it,
		// one line beside Commit until it is expanded.
		line := stacked && !v.tall
		h := float32(86)
		switch {
		case line:
			h = 32
		case stacked:
			h = 120
		case v.tall:
			h = 220
		}
		entry := ui.Column(c.Key("entry")).Gap(8)
		if line {
			entry.Row().AlignItems(ui.Center)
		}
		entry.Children(func() {
			box := ui.Row(c.Key("message-box")).AlignItems(ui.Start)
			messageFill, shade := p.Tokens.FillTertiary.Over(p.Background), float32(0.12)
			if p.Dark {
				shade = 0.28
			}
			if p.Variant != nil {
				messageFill = p.Variant.Composer.Background.Or(p.Muted)
			}
			if box.FocusWithin() {
				messageFill = messageFill.Mix(p.Primary, 0.035)
			}
			box.Background(messageFill).Radius(p.RadiusLg).Shadow(0, 4, 12, -4, p.Backdrop().Alpha(shade))
			inset := float32(12)
			if line {
				inset = 6
				box.Grow(1).Shrink(1).MinWidth(0).Radius(p.Radius)
			}
			box.Children(func() {
				label := i18n.T(c, "git_commit_message")
				ui.TextAreaBase(c.Key("message"), &v.commit).Placeholder(label).Label(label).
					Grow(1).Shrink(1).MinWidth(0).Height(h).PaddingStart(12).PaddingY(inset).FontSize(kit.RowFont)
				// Keep the full hit target while insetting the hover surface.
				expand := ui.ButtonBase(c.Key("expand")).Size(32, 32).Center().Shrink(0).Cursor(ui.CursorPointer).
					Label(i18n.T(c, "git_expand_commit")).MarginTop(inset - 6).MarginEnd(2)
				kit.Tooltip(c, expand, i18n.T(c, "git_expand_commit"))
				expand.Children(func() {
					face := ui.Box(c).Size(24, 24).Center().Radius(p.Radius).PassThrough()
					switch {
					case expand.Pressed():
						face.Background(p.Active)
					case expand.Hovered():
						face.Background(p.Hover)
					}
					icon := icons.Maximize
					if v.tall {
						icon = icons.Minimize
					}
					face.Children(func() { ui.Icon(c, icon).FontSize(kit.IconFont).TextColor(p.MutedForeground).PassThrough() })
				}).OnClick(func() { v.tall = !v.tall })
			})
			head := pr.gitHasHead()
			can := pr.gitCanCommit() && strings.TrimSpace(v.commit) != "" && (v.amend && head || !v.amend && len(pr.Data.Changes) > 0)
			kit.SplitButton(c.Key("commit"), "git-commit-"+pr.ID, i18n.T(c, "git_commit"), i18n.T(c, "more"),
				kit.SplitProps{Icon: icons.Check, Disabled: !can, Fill: !line}, func(m *kit.Menu) { fill(c, m, g.commitSplit()) }).
				DimDisabled(false).OnClick(func() { pr.commit(c, "auto", v.amend, v.signoff, v.after) })
		})
	})
}

// toggleAmend starts amending the last commit, its message replacing the
// draft, or stops, the draft back.
func (pr *repository) toggleAmend() {
	v := &pr.view
	if !pr.gitHasHead() {
		return
	}
	v.amend = !v.amend
	if v.amend {
		v.draft = v.commit
		if pr.live() {
			v.commit = pr.liveState().HeadMessage
		} else {
			v.commit = pr.Data.Repo.Commits[0].Message
		}
	} else {
		v.commit, v.draft = v.draft, ""
	}
}

// commit is actions.js commit: it sets the options; starting to amend
// fills the message, and without a message there is nothing to commit
// yet. Committing would write the repository.
func (pr *repository) commit(c *ui.Context, scope string, amend, signoff bool, after string) {
	if !pr.gitCanCommit() {
		return
	}
	v := &pr.view
	entering := amend && !v.amend
	if entering {
		pr.toggleAmend()
	}
	v.amend, v.signoff, v.after = amend, signoff, after
	if entering || strings.TrimSpace(v.commit) == "" {
		return
	}
	pr.dispatch(c, native.GitAction{Kind: "git_commit", Message: v.commit, Scope: scope, Amend: amend, Signoff: signoff, SkipHooks: v.skip, After: after})
}

// GitKeys binds the Git component's shortcuts (main.js): Cmd+Enter commits,
// Cmd+Shift+Enter amends, Ctrl+G Ctrl+G fetches, Ctrl+G Down pulls,
// Ctrl+G Shift+Down pulls with rebase and Cmd+Shift+K pushes.
func (pr *repository) GitKeys(c *ui.Context, e ui.Element) {
	v := &pr.view
	if pr.checkpointOnly() {
		v.chord, v.second = false, false
		return
	}
	// Asking for a key applies the frame's input, the observer below with
	// it, so the chord's second key is read after one. Down is asked for
	// only while the chord waits for it: otherwise it is whoever's it was.
	armed := v.chord
	prefix := e.Shortcut(ui.Ctrl, ui.KeyG)
	second := v.second
	v.second = false
	pull := (armed || second) && e.Shortcut(0, ui.KeyDown)
	rebase := (armed || second) && e.Shortcut(ui.Shift, ui.KeyDown)
	switch {
	case e.Shortcut(ui.Cmd, ui.KeyEnter):
		pr.commit(c, "auto", v.amend, v.signoff, v.after)
	case e.Shortcut(ui.Cmd|ui.Shift, ui.KeyEnter):
		pr.toggleAmend()
	case e.Shortcut(ui.Cmd|ui.Shift, ui.KeyK):
		pr.dispatch(c, native.GitAction{Kind: "git_push"})
	case second && (prefix || pull || rebase):
		kind := "git_fetch_all_prune"
		if pull {
			kind = "git_pull"
		} else if rebase {
			kind = "git_pull_rebase"
		}
		pr.dispatch(c, native.GitAction{Kind: kind})
	case prefix:
		v.chord = true
	}
	// The key after Ctrl+G completes the chord or drops it, as the
	// reference's key sequence: a Down pressed later, or one a list or a
	// field took, does not pull.
	e.ObserveInput(func(ev ui.InputEvent) {
		// A modifier on its way to the second key is no key yet.
		if v.chord && ev.Kind == ui.InputKeyDown && ev.Key != ui.KeyUnknown && !ev.Repeat {
			v.chord, v.second = false, true
		}
	})
}

// commitBranch is the local branch at a commit, the current one first.
func commitBranch(cm native.WorkspaceCommit, current string) string {
	if slices.Contains(cm.Refs, "heads/"+current) {
		return current
	}
	for _, r := range cm.Refs {
		if name, ok := strings.CutPrefix(r, "heads/"); ok {
			return name
		}
	}
	return ""
}

// GitDialogs renders an open repository picker or confirmation.
func (pr *repository) GitDialogs(c *ui.Context) {
	v := &pr.view
	if pk := &v.picker; pk.open {
		q := strings.ToLower(strings.TrimSpace(pk.query))
		var items []action
		var rows []kit.CommandItem
		for _, it := range pk.items {
			if q == "" || strings.Contains(strings.ToLower(it.label), q) {
				items = append(items, it)
				rows = append(rows, kit.CommandItem{Label: it.label, Detail: it.detail, Icon: it.icon, Group: it.group,
					Checked: it.checked, Disabled: it.disabled})
			}
		}
		kit.Command(c, "git-picker", &pk.open, &pk.query, &pk.sel, rows, kit.CommandProps{
			Placeholder: pk.title, Empty: i18n.T(c, "git_no_matches"),
		}, func(i int) {
			it := items[i]
			*pk = picker{}
			it.run(c)
		})
	}
	if cf := &v.confirm; cf.open {
		// Destructive: the target named and the consequence said once.
		if kit.AlertDialog(c.Key("git-confirm"), &cf.open, cf.title, cf.message+"\n"+cf.target,
			i18n.T(c, "settings_cancel"), cf.title) == 1 {
			if cf.run != nil {
				cf.run(c)
			} else {
				notice(c)
			}
		}
	}
}

// combined is every change's diff (view.js combined): each file under a
// heading of its name, folder and +N −M, which closes it, with Undo.
func (pr *repository) combined(c *ui.Context, narrow bool) {
	p := theme.Of(c)
	v := &pr.view
	if len(pr.Data.Changes) == 0 {
		kit.Result(c, kit.ResultProps{Icon: icons.GitBranch, Title: i18n.T(c, "git_no_changes")}).Grow(1).Justify(ui.Center)
		return
	}
	add, del := 0, 0
	for _, ch := range pr.Data.Changes {
		add, del = add+ch.Added, del+ch.Removed
	}
	columns := kit.MeasureChangeColumns(c, add, del)
	native.GitFileList(c, "git-combined").Children(func() {
		for i := range pr.Data.Changes {
			ch := &pr.Data.Changes[i]
			open, overridden := v.diffOpen[ch.Path]
			if !overridden {
				open = i < combinedAutoOpenLimit
			}
			if open {
				pr.readVisibleDiff(ch.Path, "all")
			}
			ui.Column(c.Key(ch.Path)).Shrink(0).Radius(p.Radius).Border(1, p.WorkspaceBorder()).Clip().Children(func() {
				head := ui.ButtonBase(c.Key("heading")).Label(ch.Path).Height(32).PaddingX(gitRowInset).Gap(8).Cursor(ui.CursorPointer).
					Expanded(open)
				if head.Hovered() {
					head.Background(p.Hover)
				}
				head.Children(func() {
					arrow := icons.ChevronRight
					if open {
						arrow = icons.ChevronDown
					}
					ui.Icon(c, arrow).FontSize(12).Shrink(0).TextColor(p.MutedForeground)
					ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(8).Children(func() {
						ui.Text(c, baseName(ch.Path)).FontSize(kit.RowFont).SingleLine().Shrink(1).MinWidth(0)
						if dir := parentDir(ch.Path); dir != "" {
							ui.Text(c, dir).FontSize(kit.RowFont).SingleLine().Shrink(1).MinWidth(0).TextColor(p.MutedForeground)
						}
					})
					columns.Draw(c, ch.Added, ch.Removed)
					if pr.checkpointOnly() {
						return
					}
					kit.IconButton(c.Key("undo"), icons.Undo, i18n.T(c, "turn_changes_undo"), 24, false).OnClick(func() {
						v.confirm = confirm{open: true, title: i18n.T(c, "turn_changes_undo"), message: i18n.T(c, "git_discard_all_confirm"), target: ch.Path, run: func(c *ui.Context) {
							pr.dispatch(c, native.GitAction{Kind: "git_discard_all", Paths: []string{ch.Path}})
						}}
					})
				}).OnClick(func() {
					if v.diffOpen == nil {
						v.diffOpen = make(map[string]bool)
					}
					v.diffOpen[ch.Path] = !open
				})
				if open {
					metadata := ch.Diff
					if metadata.Scope == "all" && metadata.Binary {
						ui.Text(c, native.BinaryDiff(c, metadata.Size)).FontSize(kit.RowFont).Padding(8, 12).TextColor(p.MutedForeground)
					} else {
						box := ui.Column(c.Key("diff")).BorderWidth(1, 0, 0, 0).BorderColor(p.WorkspaceBorder())
						old, next := native.DiffTexts(box, *ch)
						kit.Diff(c, box, old, next,
							kit.DiffOptions{Language: editor.LanguageFor(ch.Path), Fit: true, Split: native.DiffSplit(c, narrow)})
						if metadata.Scope == "all" && metadata.Partial {
							ui.Text(c, i18n.T(c, "git_diff_partial")).FontSize(kit.RowFont).Padding(8, 12).TextColor(p.MutedForeground)
						}
					}
				}
			})
		}
	})
	native.DiffStatus(c, i18n.T(c, "git_all_changes"), narrow, func() { columns.Draw(c, add, del) })
}
