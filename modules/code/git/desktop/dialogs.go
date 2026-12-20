package desktop

import (
	"strings"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

func (pr *repository) GitKeys(c *ui.Context, scope ui.Element) {
	v := &pr.view
	// ObserveInput cannot see keys outside this scope, including in overlays.
	// Drop the prefix both on focus exit and when the focused scope unmounts.
	ui.Watch(scope.FocusWithin, func(inside, _ bool) {
		if inside {
			ui.OnCleanup(func() { v.chord, v.second = false, false })
		}
	})
	// Capture the second key even when the tree or editor consumes it. Dispatch
	// only in the bubble phase, and never carry it into a later key event.
	scope.ObserveInput(func(ev ui.InputEvent) {
		if ev.Kind == ui.InputKeyDown && ev.Key != ui.KeyUnknown {
			v.second = v.chord && !ev.Repeat
			if !ev.Repeat {
				v.chord = false
			}
		}
	}).OnKey(func(k ui.KeyEvent) bool {
		if pr.checkpointOnly() {
			v.chord, v.second = false, false
			return false
		}
		switch {
		case k.Mods == ui.Cmd && k.Key == ui.KeyEnter:
			pr.commit(c, "auto", v.amend, v.signoff, v.after)
		case k.Mods == ui.Cmd|ui.Shift && k.Key == ui.KeyEnter:
			pr.toggleAmend()
		case k.Mods == ui.Cmd|ui.Shift && k.Key == ui.KeyK:
			pr.dispatch(c, native.GitAction{Kind: "git_push"})
		case k.Mods == ui.Ctrl && k.Key == ui.KeyG:
			if v.second {
				pr.dispatch(c, native.GitAction{Kind: "git_fetch_all_prune"})
			} else {
				v.chord = true
			}
		case v.second && k.Key == ui.KeyDown && (k.Mods == 0 || k.Mods == ui.Shift):
			kind := "git_pull"
			if k.Mods == ui.Shift {
				kind = "git_pull_rebase"
			}
			pr.dispatch(c, native.GitAction{Kind: kind})
		default:
			return false
		}
		return true
	})
}

func (pr *repository) GitDialogs(c *ui.Context) {
	b, v := pr.bindings(), &pr.view
	ui.Dynamic(func() {
		b.dialogs.Get()
		if pk := &v.picker; pk.open {
			open, query, index := ui.NewSignal(true), ui.NewSignal(pk.query), ui.NewSignal(pk.sel)
			ui.Watch(query.Get, func(q, _ string) { pk.query = q })
			ui.Watch(index.Get, func(i, _ int) { pk.sel = i })
			ui.Watch(open.Get, func(on, _ bool) {
				if !on {
					*pk = picker{}
					pr.changed(gitDialogs)
				}
			})
			matches := ui.NewMemoFunc(func() []action {
				b.refs.Get()
				q := strings.ToLower(strings.TrimSpace(query.Get()))
				var items []action
				for _, item := range pk.items {
					if q == "" || strings.Contains(strings.ToLower(item.label), q) {
						items = append(items, item)
					}
				}
				return items
			}, nil)
			kit.Command(c, "git-picker", open, query, index, func() []kit.CommandItem {
				var rows []kit.CommandItem
				for _, it := range matches.Get() {
					rows = append(rows, kit.CommandItem{Label: it.label, Detail: it.detail, Icon: it.icon, Group: it.group, Checked: it.checked, Disabled: it.disabled})
				}
				return rows
			}, kit.CommandProps{Placeholder: pk.title, Empty: i18n.T(c, "git_no_matches")}, func(i int) {
				it := matches.Peek()[i]
				*pk = picker{}
				pr.changed(gitDialogs)
				it.run(c)
			})
		}
		if cf := v.confirm; cf.open {
			open := ui.NewSignal(true)
			kit.AlertDialog(c, open, cf.title, cf.message+"\n"+cf.target, func(answer int) {
				v.confirm = confirm{}
				pr.changed(gitDialogs)
				if answer == 1 {
					if cf.run != nil {
						cf.run(c)
					} else {
						notice(c)
					}
				}
			}, i18n.T(c, "settings_cancel"), cf.title)
		}
	})
}
