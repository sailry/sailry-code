package desktop

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const intakePageID native.Page = "page:task-inbox"
const (
	pendingTab   = "tasks_feedback_pending"
	confirmTab   = "tasks_queue_confirm"
	processedTab = "tasks_queue_processed"
	sourcesTab   = "tasks_sources_title"
)

type intakeRow struct {
	plan                                              *service.ReportPlan
	delivery                                          *service.ReportDelivery
	key, tab, title, body, owner, source, status, day string
	at                                                int64
	feedback                                          *service.TriageItem
	notice                                            *service.InboxItem
	feed                                              *service.ProjectSource
	task                                              *service.Item
	linked                                            []*service.Item
}

func (r intakeRow) linkedTasks() []*service.Item {
	if len(r.linked) == 0 && r.task != nil {
		return []*service.Item{r.task}
	}
	return r.linked
}

type intakeFilter struct {
	first                             *intakeRow
	tab, query, source, owner, locale string
}

type intakeWindow struct {
	selection                                    intakeSelection
	tabs, filters, foldChanged, selectionChanged revision
	modalChanged, dismissChanged, deleteChanged  revision
	app                                          *native.App
	reports                                      reportView
	filter                                       intakeFilter
	display                                      []int
	list                                         *ui.ScrollState
	groupsDirty                                  bool

	b                                               *boardView
	tab, selected, query, filterOwner, filterSource string
	opening                                         bool
	folded                                          map[string]bool
	rows                                            []intakeRow

	modal    uint64
	deleting *service.ProjectSource
}

func intakePage(b *boardView) native.NativePage {
	return native.NativePage{Page: intakePageID, HideRail: true, Feature: native.Feature{ID: string(intakePageID), Icon: icons.Inbox, Label: "tasks_project_feedback"},
		BindWindow: func(w native.WindowContext) native.WindowBinding {
			services, ok := view.WindowServices(w.Context)
			if !ok {
				return native.WindowBinding{}
			}
			v := &intakeWindow{b: b, app: w.App, tab: pendingTab, folded: make(map[string]bool)}
			// A new window binding owns a different open callback even on the same node.
			headerScope := fmt.Sprintf("%s/%p", services.Node, v)
			open := func(tab string) {
				v.switchTab(tab)
				v.query, v.filterSource, v.filterOwner = "", "", ""
				w.App.Navigate(intakePageID)
				w.App.Notify()
			}
			return native.WindowBinding{
				Render: v.render, Slots: func() native.WorkspaceSlots {
					label := "tasks_queue_detail"
					if v.tab == sourcesTab {
						label = "tasks_queue_settings"
					}
					slots := native.WorkspaceSlots{PreferenceKey: string(intakePageID), HideHeader: true, MinDetailsWidth: 320, DefaultDetailsWidth: 410, DetailsLabel: label}
					if v.hasSelection() {
						slots.Details = v.details
					}
					return slots
				},
				SidebarSections: func(c *ui.Context) []native.SidebarSection {
					b.attachSlotContext(services, nil)
					projection := b.observe(c)
					projection.data.read()
					v.tabs.read()
					b.router.attachApp(w.App)

					n, _ := b.intakeData("")
					label := i18n.T(c, "tasks_project_feedback")
					selected := v.tab != sourcesTab && !v.reporting()
					count := fmt.Sprint(n)
					sourcesLabel := i18n.T(c, sourcesTab)
					sourcesSelected := w.App.Page == intakePageID && v.tab == sourcesTab
					return []native.SidebarSection{{Key: "task-inbox", Top: true,
						// Delivery settings subscribe to binding, access and editor changes directly.
						HeaderActionsKey: fmt.Sprintf("%s/%t/%s", headerScope, sourcesSelected, sourcesLabel),
						HeaderActions: func(c *ui.Context, muted style.Color) {
							renderDeliverySettings(c, b, services.Node)
							kit.IconButton(c, icons.Plug, sourcesLabel, 32, sourcesSelected).Key("sources").OnClick(func() { open(sourcesTab) })
						},
						Rows: []native.SidebarSectionRow{{Key: "inbox", Title: label, Selected: selected, Description: label + " " + count,
							Open: func() { v.openInbox(); w.App.Notify() }, LeadingKey: "inbox", Leading: func(c *ui.Context) {
								ui.Box().Style(style.Width(24), style.Height(24), style.Align(style.Center), style.Justify(style.Center)).Children(func() { ui.Icon(icons.Inbox).Style(style.FontSize(19)) })
							},
							TrailingKey: count,
							Trailing: func(c *ui.Context) {
								if n > 0 {
									kit.Tag(c, count)
								}
							},
						}, {Key: "project-reports", Title: i18n.T(c, "tasks_project_reports"), Selected: v.reporting(),
							Open: func() { v.reports.updated = time.Time{}; open(plansTab) }, LeadingKey: "clock", Leading: func(c *ui.Context) {
								ui.Box().Style(style.Width(24), style.Height(24), style.Align(style.Center), style.Justify(style.Center)).Children(func() { ui.Icon(icons.Clock).Style(style.FontSize(19)) })
							}}},
					}}
				},
				Close: func() {
					v.reports.close()
					v.closeTask()
				},
			}
		}}
}

func (v *intakeWindow) openInbox() {
	v.switchTab(pendingTab)
	v.query, v.filterSource, v.filterOwner = "", "", ""
	v.opening = true
	v.resolveOpening()
}

// Wait for the first board read. Explicit tab choices always take precedence.
func (v *intakeWindow) resolveOpening() {
	if !v.opening {
		return
	}
	n, rows := v.b.intakeData(pendingTab)
	if n > 0 && len(rows) == 0 {
		v.switchTab(confirmTab)
		return
	}
	if n > 0 {
		v.opening = false
		return
	}
	v.b.mu.Lock()
	v.opening = v.b.fetchedAt.IsZero() && v.b.fetching
	v.b.mu.Unlock()
}

func (v *intakeWindow) hasSelection() bool {
	if v.query != "" || v.filterOwner != "" || v.filterSource != "" {
		return v.selected != ""
	}
	rows := v.currentRows()
	return slices.ContainsFunc(rows, func(r intakeRow) bool { return !v.folded[r.day] })
}

func (v *intakeWindow) closeTask() {
	if v.modal != 0 {
		v.b.releaseTaskDetail(v.modal)
		v.modal = 0
		v.modalChanged.bump()
	}
}

func (v *intakeWindow) switchTab(tab string) {
	v.opening = false
	v.tab = tab
	v.selectOne("")
	v.groupsDirty = true
	clear(v.folded)
	v.tabs.bump()
}

func noticeVisible(m service.InboxItem) bool {
	return m.TriageID == 0 && m.Kind != service.InboxBrief
}

func pendingCount(st service.CommandCenterState) int {
	n := 0
	for i := range st.TriageItems {
		if st.TriageItems[i].Status == service.TriageOpen {
			n++
		}
	}
	var owners map[uint64]string
	for i := range st.Inbox {
		m := &st.Inbox[i]
		if m.SourceStart() {
			if m.State != service.InboxOpen {
				continue
			}
			if owners == nil {
				owners = map[uint64]string{}
				for i := range st.Items {
					it := &st.Items[i]
					if it.Status == service.Todo {
						owners[it.ID] = it.Owner
					}
				}
			}
			if owner, ok := owners[m.Item]; !ok || owner != m.Recipient {
				continue
			}
		}
		if m.State == service.InboxOpen && noticeVisible(*m) {
			n++
		}
	}
	return n
}

func feedLabel(s *service.ProjectSource) string {
	if s == nil {
		return ""
	}
	return cmp.Or(s.Name, engineeringSourceTarget(*s), s.Kind.Provider(), s.ID)
}

// Keep a single immutable list per visited tab for the current board snapshot.
// The sidebar only needs the count, including when no inbox pane is mounted.
type intakeIndex struct {
	count int
	tabs  map[string][]intakeRow
}

func (b *boardView) intakeData(tab string) (int, []intakeRow) {
	b.snapshot()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.intake == nil {
		b.intake = &intakeIndex{count: pendingCount(b.state), tabs: map[string][]intakeRow{}}
	}
	rows, ok := b.intake.tabs[tab]
	if tab != "" && !ok {
		rows = intakeRows(b.state, tab)
		b.intake.tabs[tab] = rows
	}
	return b.intake.count, rows
}

func intakeRows(st service.CommandCenterState, tab string) []intakeRow {
	var out []intakeRow
	owners := map[protocol.ProjectID]string{}
	for _, ch := range st.Charters {
		owners[ch.Project] = service.NormalizeContactKey(ch.Lead)
	}
	feeds := map[string]*service.ProjectSource{}
	for i := range st.Sources {
		src := &st.Sources[i]
		if !src.TaskSource() {
			continue
		}
		feeds[src.ID] = src
		if tab != sourcesTab {
			continue
		}
		status := "tasks_queue_enabled"
		if !src.Enabled {
			status = "tasks_paused"
		} else if src.Cursor.LastError != "" {
			status = "tasks_queue_failed"
		} else if src.Cursor.LastPolledAt > 0 {
			status = "tasks_queue_synced"
		}
		out = append(out, intakeRow{key: src.ID, source: src.ID, feed: src, owner: cmp.Or(src.SubscriptionContact, owners[src.Project]), title: feedLabel(src), body: engineeringSourceTarget(*src), at: cmp.Or(src.Cursor.LastPolledAt, src.UpdatedAt), status: status, tab: tab})
	}
	if tab != sourcesTab {
		tasks := make(map[uint64]*service.Item)

		if tab != pendingTab {
			for i := range st.Items {
				it := &st.Items[i]
				tasks[it.ID] = it

			}
		}
		for i := range st.TriageItems {
			t := &st.TriageItems[i]
			if tab == confirmTab || (tab == pendingTab) != (t.Status == service.TriageOpen) {
				continue
			}
			src := feeds[t.SourceID]
			owner := t.SubscriptionContact
			if src != nil {
				owner = cmp.Or(owner, src.SubscriptionContact)
			}
			row := intakeRow{key: fmt.Sprintf("triage/%d", t.ID), title: t.Title, body: t.Summary, owner: cmp.Or(owner, owners[t.Project]), at: t.UpdatedAt, feedback: t, feed: src, source: t.SourceID, status: pendingTab, tab: tab}
			if t.Status == service.TriageDismissed {
				row.status = "tasks_queue_ignored"
			}
			if t.Status == service.TriagePromoted {
				row.status = "tasks_queue_linked"
				row.task = tasks[t.CardID]
				if row.task != nil {
					row.linked = append(row.linked, row.task)
					row.owner = cmp.Or(row.task.Owner, row.owner)
				}
				for _, id := range t.CardIDs {
					if it := tasks[id]; it != nil && id != t.CardID {
						row.linked = append(row.linked, it)
					}
				}
				if len(row.linked) > 1 {
					row.status = "tasks_queue_split"
				} else if row.task != nil && row.task.Status == service.Done {
					row.status = "tasks_queue_accepted"
				}
			}
			out = append(out, row)
		}
		for i := range st.Inbox {
			m := &st.Inbox[i]
			if !noticeVisible(*m) || tab == pendingTab || (m.State == service.InboxOpen) != (tab == confirmTab) {
				continue
			}
			it := tasks[m.Item]
			status := map[service.InboxKind]string{service.InboxDecision: "tasks_queue_decide", service.InboxReview: "tasks_queue_review", service.InboxApproval: "tasks_queue_authorize", service.InboxBlocked: "tasks_queue_blocked"}[m.Kind]
			if m.SourceStart() {
				if tab == processedTab || it == nil || it.Status != service.Todo || it.Owner != m.Recipient {
					continue
				}
				status = "tasks_start_pending"
			}
			if tab == processedTab {
				status = processedTab
				if m.State == service.InboxDismissed {
					status = "tasks_queue_ignored"
				} else if it != nil && it.Status == service.Done {
					status = "tasks_queue_accepted"
				}
			}
			owner := m.Recipient
			if it != nil {
				owner = cmp.Or(owner, it.Owner)
			}
			out = append(out, intakeRow{key: fmt.Sprintf("notice/%d", m.ID), title: m.Title, body: m.Body, owner: cmp.Or(owner, owners[m.Project]), source: m.SourceID, feed: feeds[m.SourceID], status: cmp.Or(status, confirmTab), notice: m, task: it, tab: tab, at: cmp.Or(m.ResolvedAt, m.CreatedAt)})
		}
	}
	slices.SortStableFunc(out, func(a, b intakeRow) int { return cmp.Compare(b.at, a.at) })
	for i := range out {
		if tab != sourcesTab {
			out[i].day = dayKey(out[i].at)
		}
	}
	return out
}

func (v *intakeWindow) choose(c *ui.Context) *intakeRow {
	v.tabs.read()
	v.filters.read()
	v.foldChanged.read()
	v.reports.rowsChanged.read()
	rows := v.currentRows()
	filter := intakeFilter{tab: v.tab, query: v.query, source: v.filterSource, owner: v.filterOwner, locale: c.Locale()}
	if len(rows) > 0 {
		filter.first = &rows[0]
	}
	if filter != v.filter {
		if v.filter.tab != v.tab || v.filter.query != v.query || v.filter.owner != v.filterOwner || v.filter.source != v.filterSource {
			v.list = ui.NewScrollState()
			v.selectOne("")
		}
		v.rows = rows
		v.filter = filter
		v.groupsDirty = true
		q := strings.ToLower(strings.TrimSpace(v.query))
		if q != "" || v.filterSource != "" || v.filterOwner != "" {
			v.rows = slices.DeleteFunc(slices.Clone(v.rows), func(r intakeRow) bool {
				if v.filterSource != "" && v.filterSource != r.source || v.filterOwner != "" && v.filterOwner != r.owner {
					return true
				}
				if q == "" {
					return false
				}
				info, _ := v.b.executorInfo(r.owner)
				if r.feedback != nil && strings.Contains(strings.ToLower(r.feedback.Ref.Key), q) {
					return false
				}
				return !strings.Contains(strings.ToLower(strings.Join([]string{r.title, r.body, feedLabel(r.feed), r.source, info.Name, i18n.T(c, r.status)}, " ")), q)
			})
		}
	}
	// Non-negative indices are content rows. A complemented index is a date header.
	if v.groupsDirty {
		v.selection.cached = nil
		v.display = v.display[:0]
		prev := ""
		for i, r := range v.rows {
			if r.day != prev {
				v.display = append(v.display, ^i)
				prev = r.day
			}
			if !v.folded[r.day] {
				v.display = append(v.display, i)
			}
		}
		if v.selection.keys != nil {
			visible := make(map[string]bool)
			for _, idx := range v.display {
				if idx >= 0 {
					visible[v.rows[idx].key] = true
				}
			}
			for k := range v.selection.keys {
				if !visible[k] {
					delete(v.selection.keys, k)
				}
			}
			if !visible[v.selection.anchor] {
				v.selection.anchor = ""
			}
			if !v.selection.keys[v.selected] {
				v.selected = ""
				for _, idx := range v.display {
					if idx >= 0 && v.selection.keys[v.rows[idx].key] {
						v.selected = v.rows[idx].key
						break
					}
				}
				if v.selected == "" {
					v.selection.keys = nil
				}
			}
		}
		v.groupsDirty = false
	}
	if v.selection.keys != nil && len(v.selection.keys) == 0 {
		return nil
	}
	for i := range v.rows {
		r := &v.rows[i]
		if r.key == v.selected && !v.folded[r.day] {
			return r
		}
	}
	v.selected = ""
	for i := range v.rows {
		if r := &v.rows[i]; !v.folded[r.day] {
			v.selectOne(r.key)
			return r
		}
	}
	return nil
}

func dayKey(ms int64) string { return time.UnixMilli(ms).Format("2006-01-02") }
