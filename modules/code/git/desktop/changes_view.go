package desktop

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func (pr *repository) changeList(c *ui.Context, cache *changeProjection, nav changeNav, columns kit.ChangeColumns, own bool, open, reveal func(string)) {
	if len(pr.Data.Changes) == 0 {
		kit.Result(c, kit.ResultProps{Icon: icons.GitBranch, Title: i18n.T(c, "git_no_changes")}).Style(s.Grow(1), s.Justify(s.Center))
		return
	}
	b, v := pr.bindings(), &pr.view
	checkpoint := pr.checkpointOnly()
	if checkpoint {
		nav.grouping = "none"
	}
	rows := cache.rowsFor(pr.Data.Changes, nav)
	byID := make(map[string]*changeRow, len(pr.Data.Changes))
	var folders []string
	var hasFolders bool
	var index func([]*changeRow)
	index = func(items []*changeRow) {
		for _, r := range items {
			byID[r.id] = r
			if r.entry != nil {
				continue
			}
			if v.expanded[r.id] == nil {
				v.expanded[r.id] = new(true)
			}
			hasFolders = true
			if *v.expanded[r.id] {
				folders = append(folders, r.id)
			}
			index(r.children)
		}
	}
	index(rows)
	expanded := ui.NewSet(folders...)
	if hasFolders {
		ui.Effect(func() {
			for id, row := range byID {
				if row.entry == nil && v.expanded[id] != nil {
					*v.expanded[id] = expanded.Has(id)
				}
			}
		})
	}
	selected := ui.NewMemo(func() string {
		b.selection.Get()
		path := pr.Git.Change()
		for i := range pr.Data.Changes {
			if pr.Data.Changes[i].Path == path {
				return selectedID(&pr.Data.Changes[i], nav.grouping, pr.Git.Scope())
			}
		}
		return ""
	})
	shown := ui.NewSelector[string](selected)
	cursor := ui.NewSignal(selected.Peek())
	pick := func(r *changeRow) {
		v.current = r.id
		if r.entry != nil {
			open(r.entry.Path)
			pr.Git.SetScope(r.scope())
			pr.changed(gitSelection)
		}
	}
	// A keyboard move and a pointer choice share the tree's selection. Opening a
	// different tab moves the cursor without issuing another open request.
	ui.Watch(selected.Get, func(id, _ string) { cursor.Set(id) })
	ui.Watch(cursor.Get, func(id, _ string) {
		if r := byID[id]; r != nil && id != selected.Peek() {
			pick(r)
		}
	})
	label := func(r *changeRow) string {
		if r.entries != nil {
			return i18n.T(c, r.label)
		}
		return r.label
	}
	muted := func() s.Color { return theme.Of(c).MutedForeground }
	tree := ui.TreeBase(rows, func(r *changeRow) string { return r.id }, func(r *changeRow) []*changeRow { return r.children }, func(r *changeRow, item ui.TreeRow) {
		group := r.entries != nil
		depth := item.Depth()
		if nav.grouping != "none" {
			depth = max(depth-1, 0)
		}
		indent := 16 * float32(depth)
		row := item.Element().Key(r.id).Style(s.Direction(s.Horizontal), s.Align(s.Center), s.PaddingStart(gitRowInset+indent), s.PaddingEnd(gitRowInset), s.Gap(8), s.Cursor(s.CursorPointer), s.Dynamic(func() s.Attr {
			p := theme.Of(c)
			// TreeBase still paints the focused cursor in the full accent. Only
			// the open diff gets the sidebar tint; navigation stays neutral.
			neutral := s.Of(s.Background(p.SidebarItem(false, true)), s.TextColor(p.Foreground))
			return s.Of(s.Radius(p.Radius), s.TextColor(p.MutedForeground), s.Hover(neutral), s.When(item.Selected(), neutral),
				s.When(shown.Is(r.id) && !group, s.Background(p.SidebarItem(true, false)), s.TextColor(p.HoverForeground)))
		}))
		for level := range depth {
			ui.Box().Key(level).Style(s.Position(s.Absolute), s.InsetStart(gitRowInset+8+float32(level)*16), s.Top(0), s.Bottom(0), s.Width(1), s.Background(func() s.Color { return theme.Of(c).WorkspaceBorder() })).PassThrough(true)
		}
		if r.entry == nil {
			var mods ui.Modifiers
			row.OnPointer(func(e ui.PointerEvent) {
				if e.Kind == ui.PointerPress {
					mods = e.Mods
				}
			}).OnClick(func() {
				if mods == 0 {
					item.Toggle()
				}
			})
		} else {
			kit.Tooltip(c, row, r.entry.Path)
			// Regrouping can highlight the current file without changing its
			// all-changes scope. Clicking that same row leaves the cursor intact.
			row.OnClick(func() {
				if pr.Git.Change() != r.entry.Path || pr.Git.Scope() != r.scope() {
					pick(r)
				}
			})
		}
		if !checkpoint {
			row.ContextMenu(func(m *ui.Menu) {
				directory := ""
				if parts := strings.SplitN(r.id, "/", 3); len(parts) == 3 && parts[0] == "dir" {
					directory = parts[2]
				}
				fillNative(c, m, pr.menus(c).files(r.descendants(), r.entry == nil, directory, reveal))
			})
		}
		switch {
		case r.entry != nil:
			k := kind(*r.entry, r.scope())
			ui.Text(k).Style(s.FontSize(kit.CaptionFont), s.Width(12), s.TextAlign(s.Center), s.Shrink(0), s.TextColor(func() s.Color {
				p := theme.Of(c)
				switch k {
				case "A":
					return p.Success
				case "D":
					return p.Danger
				}
				return p.Warning
			}))
		case !group:
			ui.Icon(icons.Folder).Style(s.FontSize(16), s.Shrink(0))
		}
		ui.Row().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(label(r)).Style(s.FontSize(kit.RowFont), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.Shrink(1), s.MinWidth(0))
			if group {
				kit.Tag(c, strconv.Itoa(len(r.entries))).Key("count").Style(s.FontFeatures("tnum"), s.Shrink(0))
			}
			if r.entry != nil && !nav.hierarchical {
				if dir := parentDir(r.entry.Path); dir != "" {
					ui.Text(dir).Style(s.FontSize(kit.CaptionFont), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0), s.MaxWidth(s.Percent(40)), s.TextColor(muted))
				}
			}
		})
		if r.entry != nil {
			columns.Draw(c, r.entry.Added, r.entry.Removed)
		}
		if group {
			ui.Icon(func() *ui.SVG {
				if item.Expanded() {
					return icons.ChevronDown
				}
				return icons.ChevronRight
			}).Style(s.FontSize(12), s.Shrink(0))
		}
		if !checkpoint {
			pr.stageBox(c, r)
		}
	})
	tree.Expanded(expanded).Select(cursor).RowLabel(label).RowHeight(rowHeight).Style(s.Grow(1), s.MinHeight(0), s.Overflow(s.Scroll), s.PaddingBottom(8))
	tree.Key("files").TrackScroll(scroll(&v.list, own))
}

func (pr *repository) stageBox(c *ui.Context, r *changeRow) {
	checked, mixed, enabled := pr.stageState(r)
	state, label := ui.CheckOff, "git_stage"
	if checked {
		state, label = ui.CheckOn, "git_unstage"
	} else if mixed {
		state = ui.CheckMixed
	}
	value := ui.NewSignal(state)
	ui.CheckboxState(value, "").Key("check").Label(i18n.T(c, label)).Style(s.Shrink(0)).Disabled(!pr.gitWritable() || !enabled).OnChange(func() {
		// The index snapshot, not an optimistic click, owns the checkbox.
		value.Set(state)
		entries := r.descendants()
		var paths []string
		if checked {
			paths = unstagePaths(entries)
		} else {
			paths = pr.stagePaths(entries, r.entry != nil)
		}
		pr.dispatch(c, native.GitAction{Kind: label, Paths: paths})
	})
}
