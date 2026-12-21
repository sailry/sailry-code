package desktop

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// A nil set follows the inspector's single selection. A non-nil empty set
// means the user explicitly deselected the last row.
type intakeSelection struct {
	keys    map[string]bool
	cached  []service.TriageItem
	anchor  string
	dismiss []service.TriageItem
	busy    bool
}

func (v *intakeWindow) picked(key string) bool {
	if v.selection.keys == nil {
		return v.selected == key
	}
	return v.selection.keys[key]
}

func (v *intakeWindow) selectOne(key string) {
	v.selection.cached = nil
	v.selected = key
	v.selection.anchor = key
	v.selection.keys = nil
}

func (v *intakeWindow) selectAll() {
	defer v.selectionChanged.bump()
	v.selection.cached = nil
	v.selection.keys = make(map[string]bool)
	v.selection.anchor = ""
	for _, i := range v.display {
		if i < 0 {
			continue
		}
		key := v.rows[i].key
		if v.selection.anchor == "" {
			v.selection.anchor = key
		}
		v.selection.keys[key] = true
	}
	if !v.picked(v.selected) {
		v.selected = v.selection.anchor
	}
}

func (v *intakeWindow) pick(key string, mods ui.Modifiers) {
	v.selection.cached = nil
	add := mods&(ui.Super|ui.Ctrl) != 0
	shift := mods&ui.Shift != 0
	if v.tab != pendingTab || !shift && !add {
		v.selectOne(key)
		return
	}
	s := &v.selection
	if s.keys == nil {
		s.keys = map[string]bool{v.selected: true}
	}
	if shift {
		if !add {
			clear(s.keys)
		}
		if s.anchor == "" {
			s.anchor = v.selected
		}
		start, end := -1, -1
		for j, i := range v.display {
			if i < 0 {
				continue
			}
			if v.rows[i].key == s.anchor {
				start = j
			}
			if v.rows[i].key == key {
				end = j
			}
		}
		if start < 0 || end < 0 {
			v.selectOne(key)
			return
		}
		for _, i := range v.display[min(start, end) : max(start, end)+1] {
			if i >= 0 {
				s.keys[v.rows[i].key] = true
			}
		}
		v.selected = key
	} else {
		s.anchor = key
		if s.keys[key] {
			delete(s.keys, key)
		} else {
			s.keys[key] = true
			v.selected = key
		}
		if !s.keys[v.selected] {
			v.selected = ""
			for _, i := range v.display {
				if i >= 0 && s.keys[v.rows[i].key] {
					v.selected = v.rows[i].key
					break
				}
			}
		}
	}
}

func (v *intakeWindow) selectedFeedback() []service.TriageItem {
	if v.selection.cached != nil {
		return v.selection.cached
	}
	items := make([]service.TriageItem, 0, max(1, len(v.selection.keys)))
	for _, i := range v.display {
		if i < 0 {
			continue
		}
		row := v.rows[i]
		if row.feedback != nil && row.feedback.Status == service.TriageOpen && v.picked(row.key) {
			items = append(items, *row.feedback)
		}
	}
	v.selection.cached = items
	return items
}

func (v *intakeWindow) copyIDs(c *ui.Context, ids []string) {
	c.WriteClipboardThen(strings.Join(ids, "\n"), func(err error) {
		if err != nil {
			kit.Toast(c, kit.Failed, i18n.T(c, "tasks_inbox_copy_failed"))
		} else {
			kit.Toast(c, kit.Done, i18n.T(c, "tasks_inbox_ids_copied"))
		}
	})
}

func (v *intakeWindow) inboxMenu(c *ui.Context, m *ui.Menu, row intakeRow) {
	// MyGo builds the menu in a read-only scope. Compute its target now,
	// then notify the list and inspector outside the menu builder.
	// macOS routes Ctrl-click through the context action instead of OnClick.
	if row.tab == pendingTab && c.Modifiers()&ui.Ctrl != 0 {
		v.pick(row.key, c.Modifiers())
		c.Post(v.selectionChanged.bump)
		return
	}
	if !v.picked(row.key) {
		v.selectOne(row.key)
		c.Post(v.selectionChanged.bump)
	}
	// Inbox keys are directly readable by read_inbox_detail, even for
	// external feedback that hasn't been converted to a task yet.
	m.Item(i18n.T(c, "tasks_inbox_copy_id")).OnClick(func() {
		ids := []string{row.key}
		if row.tab == pendingTab && len(v.selection.keys) > 1 {
			ids = ids[:0]
			for _, i := range v.display {
				if i >= 0 && v.picked(v.rows[i].key) {
					ids = append(ids, v.rows[i].key)
				}
			}
		}
		v.copyIDs(c, ids)
	})
	if row.tab != pendingTab {
		tasks := row.linkedTasks()
		if len(tasks) > 0 {
			m.Item(i18n.T(c, "tasks_menu_copy_number")).OnClick(func() {
				ids := make([]string, 0, len(tasks))
				for _, task := range tasks {
					ids = append(ids, fmt.Sprintf("#T-%d", task.ID))
				}
				v.copyIDs(c, ids)
			})
		}
		return
	}
	m.Separator()
	items := v.selectedFeedback()
	if len(items) == 0 {
		return
	}
	locked := !v.b.canWriteTasks() || v.selection.busy
	promote, link, dismiss := i18n.T(c, "tasks_feedback_promote"), i18n.T(c, "tasks_queue_link"), i18n.T(c, "tasks_feedback_dismiss")
	if len(items) > 1 {
		promote = i18n.T(c, "tasks_feedback_convert_many", "count", len(items))
		link = i18n.T(c, "tasks_feedback_link_many", "count", len(items))
		dismiss = i18n.T(c, "tasks_feedback_ignore_many", "count", len(items))
	}
	m.Item(promote).Disabled(locked).OnClick(func() {
		v.b.promoteSelection(c, items, false)
	})
	m.Item(link).Disabled(locked).OnClick(func() {
		v.b.promoteSelection(c, items, true)
	})
	m.Separator()
	m.Item(dismiss).Danger().Disabled(locked).OnClick(func() {
		v.dismissSelection(items)
	})
	m.Separator()
	m.Item(i18n.T(c, "tasks_feedback_all_rows")).OnClick(func() {
		v.selectAll()
	})
}

func (v *intakeWindow) dismissSelection(items []service.TriageItem) {
	if len(items) == 1 {
		v.b.dismissTriage(items[0].Project, items[0].ID, v.b.intakeResult)
		return
	}
	v.selection.dismiss = items
	v.dismissChanged.bump()
}

func (v *intakeWindow) confirmDismiss(c *ui.Context) {
	items := v.selection.dismiss
	if len(items) == 0 {
		return
	}
	binding := v.b.bindingID()
	open := ui.NewSignal(true)
	title := i18n.T(c, "tasks_feedback_ignore_many", "count", len(items))
	kit.Confirm(c, open, func() kit.Confirmation {
		return kit.Confirmation{Title: title, Message: i18n.T(c, "tasks_feedback_multi_hint"), Buttons: []string{i18n.T(c, "tasks_charter_cancel"), i18n.T(c, "tasks_feedback_dismiss")}, Default: 0, Cancel: 0}
	}, func(answer int) {
		if binding != v.b.bindingID() {
			return
		}
		v.selection.dismiss = nil
		v.dismissChanged.bump()
		if answer != 1 || v.selection.busy || !v.b.canWriteTasks() {
			return
		}
		v.selection.busy = true
		v.selectionChanged.bump()
		n := 0
		v.b.runAsyncMutation(func(s view.Services) error {
			for project, ids := range feedbackGroups(items) {
				for chunk := range slices.Chunk(ids, service.MaxFeedbackBatch) {
					res, err := callTasksModule[struct {
						Dismissed int `json:"dismissed"`
					}](s, context.Background(), "triage_dismiss_open", project, sourceInput(project, map[string]any{"ids": chunk}))
					if err != nil {
						return err
					}
					n += res.Dismissed
				}
			}
			return nil
		}, func(err error) {
			v.selection.busy = false
			v.selectionChanged.bump()
			if err != nil && n == 0 {
				v.b.intakeResult(err)
				return
			}
			if post := v.b.getServices().Post; post != nil {
				post(func(c *ui.Context) {
					if c == nil {
						return
					}
					if err != nil {
						kit.Toast(c, kit.Failed, i18n.T(c, "tasks_feedback_ignore_partial", "count", n, "reason", err.Error()))
					} else {
						kit.Toast(c, kit.Done, i18n.T(c, "tasks_feedback_ignored", "count", n))
					}
				})
			}
		})
	})
}

func feedbackGroups(items []service.TriageItem) map[protocol.ProjectID][]uint64 {
	groups := map[protocol.ProjectID][]uint64{}
	for _, item := range items {
		groups[item.Project] = append(groups[item.Project], item.ID)
	}
	return groups
}

func (v *intakeWindow) selectionDetails(c *ui.Context) {
	items := v.selectedFeedback()
	p := theme.Of(c)
	locked := !v.b.canWriteTasks() || v.selection.busy
	ui.Column().Key("selected-feedback").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.Padding(kit.PanelInset), style.Gap(12)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(i18n.T(c, "tasks_feedback_selected")).Style(style.FontSize(kit.RowFont))
			kit.Tag(c, fmt.Sprint(len(items)))
			ui.Spacer()
			kit.IconButton(c, icons.Close, i18n.T(c, "tasks_feedback_keep"), 32, false).Key("clear").OnClick(func() { v.selectOne(v.selected); v.selectionChanged.bump() })
		})
		ui.List(items, func(it service.TriageItem) uint64 { return it.ID }, func(it service.TriageItem, _ ui.ListRow) {
			ui.Text(it.Title).Style(style.FontSize(kit.RowFont), style.TextColor(p.MutedForeground), style.Width(style.Fill), style.SingleLine(true), style.Ellipsis("…"), style.PaddingY(6))
		}).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
		ui.Divider().Style(style.Width(style.Fill), style.Background(p.Separator()))
		taskActions(c).Children(func() {
			kit.IconButton(c, icons.CircleX, i18n.T(c, "tasks_feedback_dismiss"), 32, false).Key("dismiss").Disabled(locked).OnClick(func() { v.dismissSelection(items) })
			kit.IconButton(c, icons.ListChecks, i18n.T(c, "tasks_queue_link"), 32, false).Key("link").Disabled(locked).OnClick(func() { v.b.promoteSelection(c, items, true) })
			kit.PrimaryBusy(c, i18n.T(c, "tasks_feedback_promote"), locked, false).Key("convert").OnClick(func() { v.b.promoteSelection(c, items, false) })
		})
	})
}
