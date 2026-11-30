package desktop

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// The Inbox is a list and the selected entry's detail beside it. The list
// only browses; every action is taken in the detail. Pending lists what
// needs the owner (open questions, blocks, reviews and approvals); Feedback
// lists open external issues, which the project leads triage; All is every
// entry by day, adding reports, briefs, task progress and handled issues.

// inboxSegment is the list's top switch.
type inboxSegment int

const (
	inboxPendingSegment inboxSegment = iota
	inboxFeedbackSegment
	inboxAllSegment
)

// inboxType is the Type filter's choice; inboxAnyType lists every type.
type inboxType string

const (
	inboxAnyType   inboxType = ""
	inboxDecisions inboxType = "decision"
	inboxBlocked   inboxType = "blocked"
	inboxReviews   inboxType = "review"
	inboxApprovals inboxType = "approval"
	inboxIssues    inboxType = "issues"
	inboxReports   inboxType = "reports"
	inboxProgress  inboxType = "progress"
)

var inboxTypes = []inboxType{inboxAnyType, inboxDecisions, inboxBlocked, inboxReviews, inboxApprovals, inboxIssues, inboxReports, inboxProgress}

// inboxPendingTypes are the types that can wait on the owner.
var inboxPendingTypes = []inboxType{inboxAnyType, inboxDecisions, inboxBlocked, inboxReviews, inboxApprovals}

// segmentTypes are the Type menu's choices in a segment; Feedback has none.
func segmentTypes(segment inboxSegment) []inboxType {
	switch segment {
	case inboxPendingSegment:
		return inboxPendingTypes
	case inboxFeedbackSegment:
		return nil
	}
	return inboxTypes
}

func inboxTypeLabel(c *ui.Context, t inboxType) string {
	switch t {
	case inboxDecisions:
		return inboxKindLabel(c, service.InboxDecision)
	case inboxBlocked:
		return inboxKindLabel(c, service.InboxBlocked)
	case inboxReviews:
		return inboxKindLabel(c, service.InboxReview)
	case inboxApprovals:
		return inboxKindLabel(c, service.InboxApproval)
	case inboxIssues:
		return i18n.T(c, "assistant_issues")
	case inboxReports:
		return i18n.T(c, "assistant_reports")
	case inboxProgress:
		return i18n.T(c, "assistant_contact_progress")
	}
	return i18n.T(c, "assistant_inbox_all_types")
}

func inboxRowType(kind service.InboxKind) inboxType {
	switch kind {
	case service.InboxDecision:
		return inboxDecisions
	case service.InboxBlocked:
		return inboxBlocked
	case service.InboxReview:
		return inboxReviews
	case service.InboxApproval:
		return inboxApprovals
	}
	return inboxReports
}

// inboxListMin and inboxDetailMin are the columns' widths: the list keeps
// its width, and a main area narrower than both shows one at a time.
const (
	inboxListWidth = 360
	inboxDetailMin = 360
)

type activityFocus struct {
	seq      uint64
	selected string
	project  string
	kind     inboxType
}

// focusActivity opens the Inbox's All list on one type, for a project.
func (p *workbench) focusActivity(project protocol.ProjectID, kind inboxType) {
	filter := boardAllProjects
	if project != (protocol.ProjectID{}) {
		filter = project.String()
	}
	p.activityProject = filter
	p.activityFocus = activityFocus{seq: p.activityFocus.seq + 1, project: filter, kind: kind}
	p.invalidate()
}

func (p *workbench) openFeedback(project protocol.ProjectID, key string) {
	p.showInbox()
	kind := inboxAnyType
	if strings.HasPrefix(key, "issue-") {
		kind = inboxIssues
	}
	p.focusActivity(project, kind)
	p.activityFocus.selected = key
}

// inboxFilterState is the page's list state: the segment, the filters, the
// selected entry and, in a narrow area, whether its detail is open.
type inboxFilterState struct {
	focusSeq   uint64
	segment    inboxSegment
	kind       inboxType
	project    string // "" or boardAllProjects means all projects
	selected   string
	detail     bool
	dismissAsk bool
	dismissing bool
}

type inboxFilterUIKey struct{}

func inboxRowKey(row inboxRow) string {
	if row.Proposal != "" {
		return "proposal-" + row.Proposal
	}
	if row.LiveApproval {
		return "approval-" + row.Session.String()
	}
	return fmt.Sprintf("inbox-%d", row.ID)
}

func inboxFilterOf(c *ui.Context) *inboxFilterState {
	return ui.Local(c.Root(), inboxFilterUIKey{}, func() inboxFilterState {
		return inboxFilterState{project: boardAllProjects}
	})
}

func normalizeInboxProjectFilter(filter *inboxFilterState, s screen) {
	if target := s.ActivityFocus; target.seq != 0 && target.seq != filter.focusSeq {
		filter.focusSeq, filter.project, filter.kind = target.seq, target.project, target.kind
		filter.segment, filter.selected, filter.detail = inboxAllSegment, target.selected, target.selected != ""
		if target.kind == inboxIssues {
			filter.segment, filter.kind = inboxFeedbackSegment, inboxAnyType
		}
	}
	if s.ActivityProject != "" {
		filter.project = s.ActivityProject
	}
	if filter.project == "" || filter.project == boardAllProjects {
		return
	}
	for _, pr := range s.AvailableProjects {
		if pr.Key == filter.project {
			return
		}
	}
	filter.project = boardAllProjects
}

// renderInboxTitle is the Shell header's title: the page's name.
func renderInboxTitle(c *ui.Context) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Text(c.Key("inbox-title"), i18n.T(c, "assistant_contact_activity")).FontSize(m.title).TextColor(p.Foreground).SingleLine().Shrink(0)
}

type workFeedEntry struct {
	at      int64
	project string
	kind    inboxType
	index   int
	inbox   bool
	receipt *inboxRow
}

// buildWorkFeed lists the Inbox's sources newest first. A brief's open
// notice is its report's receipt, not a second entry.
func buildWorkFeed(s screen) []workFeedEntry {
	var entries []workFeedEntry
	briefs := make(map[reportReference]int)
	for i, report := range s.ProjectReports {
		if report.ID != 0 && report.Kind == service.ReportKindBrief {
			briefs[reportReference{s.Host, report.Project, report.ID}] = len(entries)
		}
		entries = append(entries, workFeedEntry{at: report.At, project: report.Project.String(), kind: inboxReports, index: i})
	}
	if s.View == viewInbox {
		for i := range s.Inbox {
			row := &s.Inbox[i]
			if row.Kind == service.InboxBrief {
				host := row.Node
				if host == (protocol.NodeID{}) {
					host = s.Host
				}
				if report, exists := briefs[reportReference{host, row.Project, row.Report}]; exists && entries[report].receipt == nil {
					entries[report].receipt = row
					continue
				}
			}
			entries = append(entries, workFeedEntry{at: row.CreatedAt, project: row.Project.String(), kind: inboxRowType(row.Kind), index: i, inbox: true})
		}
		for i, issue := range s.ProjectTriage {
			entries = append(entries, workFeedEntry{at: issue.UpdatedAt, project: issue.Project.String(), kind: inboxIssues, index: i})
		}
	}
	if s.ProjectActivity != nil {
		for i, event := range s.ProjectActivity.Timeline {
			entries = append(entries, workFeedEntry{at: event.Record.At, project: event.Item.Project.String(), kind: inboxProgress, index: i})
		}
	}
	slices.SortStableFunc(entries, func(a, b workFeedEntry) int { return cmp.Compare(b.at, a.at) })
	return entries
}

// pending reports whether the entry needs the owner: what the navigation
// counts. Reports, briefs and task progress never do.
func (e workFeedEntry) pending(s screen) bool {
	switch {
	case e.inbox:
		return e.kind != inboxReports
	case e.kind == inboxIssues:
		return s.ProjectTriage[e.index].Status == service.TriageOpen
	}
	return false
}

// inboxEntry is one list row: a feed entry and, for task progress, the
// consecutive events of the same task it collapses (newest first).
type inboxEntry struct {
	key     string
	feed    workFeedEntry
	events  []int
	pending bool
}

func inboxEntryKey(s screen, e workFeedEntry) string {
	switch {
	case e.inbox:
		row := s.Inbox[e.index]
		return row.Node.String() + "/" + inboxRowKey(row)
	case e.kind == inboxIssues:
		issue := s.ProjectTriage[e.index]
		return fmt.Sprintf("issue-%s-%d", issue.Project, issue.ID)
	case e.kind == inboxReports:
		report := s.ProjectReports[e.index]
		return fmt.Sprintf("report-%s-%d", report.Project, report.ID)
	}
	event := s.ProjectActivity.Timeline[e.index]
	return fmt.Sprintf("task-%d-%d", event.Item.ID, event.Record.Revision)
}

// inboxLayout is the filtered list of the chosen segment, rebuilt when the
// feed or a filter changes, with the open counts its segment labels show.
type inboxLayout struct {
	first    *workFeedEntry
	size     int
	rows     []inboxEntry
	waiting  int
	feedback int
	list     ui.ListState
}

func (f *inboxLayout) update(s screen, segment inboxSegment, kind inboxType, project string) {
	var first *workFeedEntry
	if len(s.Feed) > 0 {
		first = &s.Feed[0]
	}
	if first == f.first && len(s.Feed) == f.size {
		return
	}
	f.first, f.size, f.rows, f.waiting, f.feedback = first, len(s.Feed), nil, 0, 0
	for _, entry := range s.Feed {
		if project != "" && project != boardAllProjects && project != entry.project {
			continue
		}
		pending, issue := entry.pending(s), entry.kind == inboxIssues
		switch {
		case pending && issue:
			f.feedback++
		case pending:
			f.waiting++
		}
		switch segment {
		case inboxPendingSegment:
			if !pending || issue {
				continue
			}
		case inboxFeedbackSegment:
			if !pending || !issue {
				continue
			}
		}
		if segment != inboxFeedbackSegment && kind != inboxAnyType && kind != entry.kind {
			continue
		}
		row := inboxEntry{feed: entry, pending: pending}
		if entry.kind == inboxProgress {
			// Consecutive changes of one task read as its latest state.
			if n := len(f.rows); n > 0 && f.rows[n-1].feed.kind == inboxProgress &&
				s.ProjectActivity.Timeline[f.rows[n-1].feed.index].Item.ID == s.ProjectActivity.Timeline[entry.index].Item.ID {
				f.rows[n-1].events = append(f.rows[n-1].events, entry.index)
				continue
			}
			row.events = []int{entry.index}
		}
		row.key = inboxEntryKey(s, entry)
		f.rows = append(f.rows, row)
	}
	if segment != inboxPendingSegment {
		return
	}
	// Live approvals lead the pending entries, as they block a running turn.
	slices.SortStableFunc(f.rows, func(a, b inboxEntry) int {
		la := a.feed.inbox && s.Inbox[a.feed.index].LiveApproval
		lb := b.feed.inbox && s.Inbox[b.feed.index].LiveApproval
		switch {
		case la == lb:
			return 0
		case la:
			return -1
		}
		return 1
	})
}

func renderInboxView(c *ui.Context, s screen, a screenActions) {
	filter := inboxFilterOf(c)
	normalizeInboxProjectFilter(filter, s)
	s.Project = filter.project
	triage := projectTriageUIOf(c)
	triage.syncHost(s.Host)
	triage.sync(triageTargetProject(s), s.PageLifetime)
	year, month, day := time.Now().Date()
	filterKey := struct {
		segment         inboxSegment
		kind            inboxType
		project, locale string
		year, day       int
		month           time.Month
	}{filter.segment, filter.kind, filter.project, c.Locale(), year, day, month}
	root := ui.Row(c.Key("inbox")).Fill().MinHeight(0).MinWidth(0).AlignItems(ui.Stretch)
	layout := ui.Local(root, filterKey, func() inboxLayout { return inboxLayout{} })
	layout.update(s, filter.segment, filter.kind, filter.project)
	rows := layout.rows
	selected := slices.IndexFunc(rows, func(r inboxEntry) bool { return r.key == filter.selected })
	width := root.Bounds().W
	narrow := width > 0 && width < inboxListWidth+inboxDetailMin
	if selected < 0 {
		filter.detail = false
		if !narrow && len(rows) > 0 {
			selected = 0
			filter.selected = rows[0].key
		}
	}
	showDetail := !narrow || filter.detail && selected >= 0
	move := func(i int) {
		if i >= 0 && i < len(rows) {
			filter.selected, filter.detail = rows[i].key, true
		}
	}
	var handle func()
	if selected >= 0 && s.CanWrite && a.ResolveInbox != nil {
		if id := inboxResolvable(s, rows[selected]); id != 0 {
			handle = func() {
				a.ResolveInbox(id, service.InboxResolved)
				if selected+1 < len(rows) {
					move(selected + 1)
				} else if selected > 0 {
					move(selected - 1)
				}
			}
			root.OnShortcut(0, ui.KeyE, handle)
		}
	}
	root.Children(func() {
		if !narrow || !showDetail {
			list := ui.Column(c.Key("list")).FillHeight().MinHeight(0).MinWidth(0)
			if narrow {
				list.Grow(1)
			} else {
				list.Width(inboxListWidth).Shrink(0).BorderWidth(0, 1, 0, 0).BorderColor(theme.Of(c).Border)
			}
			list.Children(func() {
				renderInboxFilters(c, s, a, filter, layout)
				renderInboxList(c, s, filter, layout, selected, move)
			})
		}
		if showDetail {
			ui.Column(c.Key("detail")).Grow(1).Basis(0).FillHeight().MinHeight(0).MinWidth(0).Children(func() {
				if selected < 0 {
					inboxEmpty(c, "assistant_inbox_select", "")
					return
				}
				renderInboxDetail(c, s, a, triage, rows, selected, narrow, func() { filter.detail = false }, handle)
			})
		}
	})
}

// openInboxIssues are the listed open external feedback.
func openInboxIssues(s screen, rows []inboxEntry) []service.TriageItem {
	var out []service.TriageItem
	for _, e := range rows {
		if e.feed.kind == inboxIssues && e.pending {
			out = append(out, s.ProjectTriage[e.feed.index])
		}
	}
	return out
}

// renderInboxFilters is the list's one control row: Pending, Feedback or
// All, the project and type menus, and, for Feedback, dismissing the listed
// feedback at once.
func renderInboxFilters(c *ui.Context, s screen, a screenActions, filter *inboxFilterState, layout *inboxLayout) {
	m := metricsOf(c)
	pending := i18n.T(c, "assistant_inbox_filter_pending")
	if layout.waiting > 0 {
		pending = i18n.T(c, "assistant_inbox_filter_pending_count", "count", strconv.Itoa(layout.waiting))
	}
	feedback := i18n.T(c, "assistant_inbox_filter_feedback")
	if layout.feedback > 0 {
		feedback = i18n.T(c, "assistant_inbox_filter_feedback_count", "count", strconv.Itoa(layout.feedback))
	}
	var issues []service.TriageItem
	if filter.segment == inboxFeedbackSegment {
		issues = openInboxIssues(s, layout.rows)
	}
	kinds := segmentTypes(filter.segment)
	hasFilters := len(s.AvailableProjects) > 0 || len(kinds) > 0
	ui.Column(c.Key("filters")).FillWidth().MinWidth(0).Gap(m.item).Padding(m.item+m.tight, m.inset, m.item, m.inset).Children(func() {
		ui.Row(c.Key("segments")).FillWidth().MinWidth(0).Gap(m.tight).AlignItems(ui.Center).Children(func() {
			selected := int(filter.segment)
			seg := kit.Segmented(c, "inbox-segment", &selected, []string{pending, feedback, i18n.T(c, "assistant_inbox_filter_all")}, kit.SegmentedProps{Block: true}).Grow(1).Shrink(1).MinWidth(0)
			if seg.Changed() {
				filter.segment, filter.selected, filter.detail = inboxSegment(selected), "", false
				if !slices.Contains(segmentTypes(filter.segment), filter.kind) {
					filter.kind = inboxAnyType
				}
			}
			if len(issues) > 0 && s.CanWrite && a.DismissTriageItems != nil {
				kit.IconButton(c.Key("dismiss-issues"), icons.CircleX, i18n.T(c, "assistant_triage_dismiss_all"), inboxControl(c), false).
					Disabled(filter.dismissing).OnClick(func() { filter.dismissAsk = true })
			}
		})
		if hasFilters {
			ui.Row(c.Key("menus")).FillWidth().MinWidth(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
				if len(s.AvailableProjects) > 0 {
					options := []inboxMenuOption{{key: boardAllProjects, label: i18n.T(c, "assistant_all_projects")}}
					for _, pr := range s.AvailableProjects {
						options = append(options, inboxMenuOption{key: pr.Key, label: cmp.Or(pr.Name, i18n.T(c, "assistant_no_project"))})
					}
					inboxFilterMenu(c, "assistant-inbox-project", i18n.T(c, "assistant_project"), options, cmp.Or(filter.project, boardAllProjects), boardAllProjects, func(key string) {
						filter.project, filter.selected, filter.detail = key, "", false
						if a.FilterActivityProject != nil {
							a.FilterActivityProject(key)
						}
					})
				}
				if len(kinds) > 0 {
					types := make([]inboxMenuOption, 0, len(kinds))
					for _, t := range kinds {
						types = append(types, inboxMenuOption{key: string(t), label: inboxTypeLabel(c, t)})
					}
					inboxFilterMenu(c, "assistant-inbox-type", i18n.T(c, "assistant_inbox_type"), types, string(filter.kind), string(inboxAnyType), func(key string) {
						filter.kind, filter.selected, filter.detail = inboxType(key), "", false
					})
				}
			})
		}
	})
	if filter.dismissAsk {
		choice := kit.Confirm(c.Key("dismiss-issues-confirm"), &filter.dismissAsk, kit.Confirmation{
			Title:       i18n.T(c, "assistant_triage_dismiss_all_title", "count", strconv.Itoa(len(issues))),
			Message:     i18n.T(c, "assistant_triage_dismiss_all_message"),
			Buttons:     []string{i18n.T(c, "assistant_group_cancel"), i18n.T(c, "assistant_triage_dismiss_all")},
			Default:     0,
			Cancel:      0,
			Destructive: []int{1},
		})
		if choice == 1 && !filter.dismissing && a.DismissTriageItems != nil {
			filter.dismissing = true
			tasks := taskUIOf(c)
			a.DismissTriageItems(issues, func(n int, err error) {
				filter.dismissing = false
				if err != nil {
					tasks.finish(c, err, "")
					return
				}
				filter.selected, filter.detail = "", false
				tasks.finish(c, nil, i18n.T(c, "assistant_triage_dismissed_all_toast", "count", strconv.Itoa(n)))
			})
		}
	}
}

type inboxMenuOption struct{ key, label string }

// inboxFilterMenu is a compact filter menu: it names its filter until an
// option other than any is chosen, then the option.
func inboxFilterMenu(c *ui.Context, id, name string, options []inboxMenuOption, selected, any string, pick func(string)) {
	p, m := theme.Of(c), metricsOf(c)
	shown := name
	for _, o := range options {
		if o.key == selected && o.key != any {
			shown = o.label
		}
	}
	kit.MenuButton(c.Key(id), id, func(b ui.Element) {
		open := kit.MenuOpen(c, id)
		kit.GhostLook(c, b.Label(name).Value(shown), open).MinWidth(0).Shrink(1).MaxWidth(c.Theme().Space(32)).
			MinHeight(inboxControl(c)).PaddingX(m.item + m.tight).Gap(m.tight).AlignItems(ui.Center).FocusRingColor(p.Ring)
		ink := p.MutedForeground
		if open || b.Hovered() || b.FocusVisible() || selected != any {
			ink = p.Foreground
		}
		b.Children(func() {
			ui.Text(c, shown).FontSize(m.title).TextColor(ink).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			ui.Icon(c, icons.ChevronDown).FontSize(m.title).TextColor(ink).Shrink(0)
		})
	}, func(menu *kit.Menu) {
		for _, o := range options {
			if menu.Item(o.label).Checked(o.key == selected).Chosen() && o.key != selected {
				pick(o.key)
			}
		}
	}, kit.MenuOptions{Fill: true, MaxHeight: 320, At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd})
}

// inboxListItem is one line of the virtual list: a section heading or a row.
type inboxListItem struct {
	heading string
	row     int
}

func renderInboxList(c *ui.Context, s screen, filter *inboxFilterState, layout *inboxLayout, selected int, move func(int)) {
	m := metricsOf(c)
	rows := layout.rows
	if len(rows) == 0 {
		switch {
		case filter.segment == inboxPendingSegment && filter.kind == inboxAnyType:
			inboxEmpty(c, "assistant_inbox_empty", "assistant_inbox_empty_hint")
		case filter.segment == inboxFeedbackSegment:
			inboxEmpty(c, "assistant_inbox_feedback_empty", "assistant_inbox_feedback_empty_hint")
		default:
			inboxEmpty(c, "assistant_inbox_nothing", "")
		}
		return
	}
	scope := inboxTagScope{
		kind:    filter.segment != inboxFeedbackSegment && filter.kind == inboxAnyType,
		project: filter.project == "" || filter.project == boardAllProjects,
	}
	var items []inboxListItem
	day := ""
	for i, row := range rows {
		if label := inboxDay(c, row.feed.at); label != day {
			day = label
			items = append(items, inboxListItem{heading: label})
		}
		items = append(items, inboxListItem{row: i})
	}
	ui.List(c.Key("inbox-list"), &layout.list, len(items), func(i int) {
		item := items[i]
		// 2 DIP under each line keeps neighboring rows' fills apart.
		ui.Column(c.Key(i)).FillWidth().MinWidth(0).Padding(0, m.item, 2, m.item).Children(func() {
			if item.heading != "" {
				p := theme.Of(c)
				ui.Text(c.Key("heading"), item.heading).FontSize(m.title).TextColor(headingInk(p)).SingleLine().Padding(m.edge, m.item+m.hair, m.tight, m.item+m.hair)
				return
			}
			renderInboxListRow(c, s, rows[item.row], scope, item.row == selected, func() { move(item.row) })
			// A rule between neighboring rows starts at the text column, so
			// the dots stand apart. Beside a selected fill it turns clear
			// rather than going, so selecting moves no row.
			if i+1 < len(items) && items[i+1].heading == "" {
				rule := ui.Transparent
				if item.row != selected && item.row+1 != selected {
					rule = theme.Of(c).Border
				}
				ui.Box(c.Key("rule")).Height(1).Margin(2, m.item+m.hair, 0, rowTextInset(m)).Background(rule)
			}
		})
	}).Fill().MinHeight(0)
}

// rowTextInset is where a row's texts start: its padding, the mark's
// column and the gap after it.
func rowTextInset(m metrics) float32 {
	return (m.item+m.hair)*2 + inboxMarkWidth
}

const inboxMarkWidth = 14

// inboxDay names the day an entry happened in: today, yesterday or earlier.
func inboxDay(c *ui.Context, ms int64) string {
	now := c.Now()
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	at := time.UnixMilli(ms)
	switch {
	case ms > 0 && !at.Before(today):
		return i18n.T(c, "assistant_inbox_day_today")
	case ms > 0 && !at.Before(today.AddDate(0, 0, -1)):
		return i18n.T(c, "assistant_inbox_day_yesterday")
	}
	return i18n.T(c, "assistant_inbox_day_earlier")
}

// inboxMark is an entry's mark: an issue's source brand, otherwise a 7 DIP
// status dot in its kind's or its report's health tone, a ring for task
// progress.
func inboxMark(c *ui.Context, s screen, e inboxEntry) {
	p := theme.Of(c)
	if e.feed.kind == inboxIssues {
		ref := s.ProjectTriage[e.feed.index].Ref
		mark := icons.Brand(ref.Provider)
		if mark == nil {
			mark = externalRefIcon(ref)
		}
		ink := p.Description()
		if e.pending {
			ink = p.Foreground
		}
		ui.Icon(c.Key("source"), mark).FontSize(inboxMarkWidth).TextColor(ink)
		return
	}
	const size = 7
	dot := ui.Box(c.Key("dot")).Size(size, size).Radius(size / 2).Shrink(0)
	switch e.feed.kind {
	case inboxProgress:
		dot.Size(size+1, size+1).Radius((size+1)/2).Border(1.5, p.MutedForeground)
	case inboxReports:
		tone := p.Description()
		if !e.feed.inbox {
			if h := s.ProjectReports[e.feed.index].Health; h == service.HealthAtRisk || h == service.HealthOffTrack {
				tone = p.Warning
			}
		}
		dot.Background(tone)
	default:
		dot.Background(inboxKindTone(p, s.Inbox[e.feed.index].Kind))
	}
}

// inboxEntryText is an entry's title, its kind label and its project.
func inboxEntryText(c *ui.Context, s screen, e inboxEntry) (title, kind, project string) {
	switch {
	case e.feed.inbox:
		row := s.Inbox[e.feed.index]
		return row.Title, inboxKindLabel(c, row.Kind), row.ProjectName
	case e.feed.kind == inboxIssues:
		issue := s.ProjectTriage[e.feed.index]
		return issue.Title, i18n.T(c, "assistant_issues"), screenProjectName(s, issue.Project)
	case e.feed.kind == inboxReports:
		report := s.ProjectReports[e.feed.index]
		kind = i18n.T(c, "assistant_report_kind_update")
		if report.Kind == service.ReportKindBrief {
			kind = i18n.T(c, "assistant_report_kind_brief")
		}
		return report.Summary, kind, screenProjectName(s, report.Project)
	}
	event := s.ProjectActivity.Timeline[e.events[0]]
	return event.Item.Title, taskRecordTitle(c, event.Record, s), screenProjectName(s, event.Item.Project)
}

// inboxTagScope says which tags the list's filters do not already say.
type inboxTagScope struct{ kind, project bool }

// inboxEntryTags are a row's second line: its kind (an issue's source mark
// says it), its project, task, host, an issue's type and reference and,
// for task progress, its count of changes.
func inboxEntryTags(c *ui.Context, s screen, e inboxEntry, scope inboxTagScope) []string {
	_, kind, project := inboxEntryText(c, s, e)
	var parts []string
	if scope.kind && e.feed.kind != inboxIssues {
		parts = append(parts, kind)
	}
	if scope.project && project != "" {
		parts = append(parts, project)
	}
	switch {
	case e.feed.inbox:
		row := s.Inbox[e.feed.index]
		if row.Item != 0 {
			parts = append(parts, itemNumber(row.Item))
		}
		if s.multiHost() {
			host := row.Host
			if !row.remote() {
				host = s.hostTag(s.Host)
			}
			if host != "" {
				parts = append(parts, host)
			}
		}
	case e.feed.kind == inboxIssues:
		issue := s.ProjectTriage[e.feed.index]
		if len(issue.Labels) > 0 {
			parts = append(parts, issue.Labels[0])
		}
		parts = append(parts, externalRefChipLabel(issue.Ref))
	case e.feed.kind == inboxReports:
		if h := s.ProjectReports[e.feed.index].Health; h != service.HealthUnknown {
			parts = append(parts, healthLabel(c, h))
		}
	case e.feed.kind == inboxProgress:
		parts = append(parts, itemNumber(s.ProjectActivity.Timeline[e.events[0]].Item.ID))
		if n := len(e.events); n > 1 {
			parts = append(parts, i18n.T(c, "assistant_inbox_changes", "count", strconv.Itoa(n)))
		}
	}
	return parts
}

// inboxStamp is a row's age: just now, then minutes, hours or days ago.
func inboxStamp(c *ui.Context, ms int64) string {
	if ms <= 0 {
		return ""
	}
	return i18n.Ago(c, time.UnixMilli(ms), c.Now())
}

// renderInboxListRow is one row: the mark, the title over the tags, and
// the relative time. It selects the entry; its actions are the detail's.
func renderInboxListRow(c *ui.Context, s screen, e inboxEntry, scope inboxTagScope, selected bool, open func()) {
	p, m := theme.Of(c), metricsOf(c)
	title, _, _ := inboxEntryText(c, s, e)
	b := ui.ButtonBase(c.Key(e.key)).Label(title).Cursor(ui.CursorPointer).FocusRingColor(p.Ring).OnClick(open).
		FillWidth().MinWidth(0).Padding(m.item+m.hair, m.item+m.hair).Radius(p.Radius).Gap(m.item + m.hair).AlignItems(ui.Start)
	// The sidebar's selection and hover fills, so a chosen entry reads as a
	// chosen conversation does.
	b.Background(p.SidebarItem(selected, b.Hovered()))
	b.Children(func() {
		ui.Box(c.Key("mark")).Size(inboxMarkWidth, 20).Shrink(0).Center().Children(func() { inboxMark(c, s, e) })
		ui.Column(c.Key("texts")).Grow(1).Shrink(1).MinWidth(0).Gap(m.tight).Children(func() {
			ui.Row(c.Key("line")).FillWidth().MinWidth(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
				ui.Text(c.Key("title"), title).FontSize(m.title).TextColor(p.Foreground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
				ui.Text(c.Key("time"), inboxStamp(c, e.feed.at)).FontSize(m.caption).TextColor(p.Description()).SingleLine().Shrink(0)
			})
			tags := inboxEntryTags(c, s, e, scope)
			leadRow, hasLead := projectLeadRow(s, inboxEntryProject(s, e))
			if len(tags) > 0 || hasLead {
				ui.Row(c.Key("meta-row")).FillWidth().MinWidth(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
					if len(tags) > 0 {
						kit.Tags(c.Key("meta"), tags...).Grow(1).Shrink(1).MinWidth(0).Clip()
					} else {
						ui.Box(c.Key("meta-spacer")).Grow(1)
					}
					if hasLead {
						ui.Box(c.Key("lead-avatar")).Shrink(0).Children(func() {
							renderAvatarAt(c, leadRow, 18)
						})
					}
				})
			}
		})
	})
}

func inboxEmpty(c *ui.Context, title, hint string) {
	m := metricsOf(c)
	props := kit.ResultProps{Icon: icons.Inbox, Title: i18n.T(c, title)}
	if hint != "" {
		props.SubTitle = i18n.T(c, hint)
	}
	ui.Column(c.Key("empty")).Fill().Center().Padding(m.pane).Children(func() { kit.Result(c, props) })
}

// inboxResolvable is the open notice that Mark as handled closes, if any:
// a stored item of this host, or a brief's receipt.
func inboxResolvable(s screen, e inboxEntry) uint64 {
	switch {
	case e.feed.inbox:
		row := s.Inbox[e.feed.index]
		if !row.LiveApproval && !row.remote() {
			return row.ID
		}
	case e.feed.receipt != nil && !e.feed.receipt.remote():
		return e.feed.receipt.ID
	}
	return 0
}

// inboxTask is the one task an entry is about, if any.
func inboxTask(s screen, e inboxEntry) uint64 {
	switch {
	case e.feed.inbox:
		if row := s.Inbox[e.feed.index]; !row.remote() {
			return row.Item
		}
	case e.feed.kind == inboxIssues:
		if issue := s.ProjectTriage[e.feed.index]; issue.Status == service.TriagePromoted {
			return issue.CardID
		}
	case e.feed.kind == inboxReports:
		if items := s.ProjectReports[e.feed.index].Items; len(items) == 1 {
			return items[0]
		}
	case e.feed.kind == inboxProgress:
		return s.ProjectActivity.Timeline[e.events[0]].Item.ID
	}
	return 0
}

func screenItem(s screen, id uint64) (service.Item, bool) {
	for _, items := range [][]service.Item{s.ProjectItems, s.Items} {
		if i := slices.IndexFunc(items, func(it service.Item) bool { return it.ID == id }); i >= 0 {
			return items[i], true
		}
	}
	return service.Item{}, false
}

// renderInboxDetail is the selected entry: the toolbar with its kind/project
// header and actions, then the title, facts, body and the actions of its type.
func renderInboxDetail(c *ui.Context, s screen, a screenActions, triage *projectTriageUIState, rows []inboxEntry, index int, narrow bool, back, handle func()) {
	p, m := theme.Of(c), metricsOf(c)
	e := rows[index]
	resolve := inboxResolvable(s, e)
	task := inboxTask(s, e)
	_, kind, project := inboxEntryText(c, s, e)
	if e.feed.kind == inboxProgress {
		kind = i18n.T(c, "assistant_contact_progress")
	}
	headerLine := kind
	if project != "" {
		headerLine += " · " + project
	}
	if e.feed.inbox && s.multiHost() {
		if row := s.Inbox[e.feed.index]; row.remote() && row.Host != "" {
			headerLine += " · " + row.Host
		}
	}
	entryProject := inboxEntryProject(s, e)
	leadRow, hasLead := projectLeadRow(s, entryProject)
	tasks := taskUIOf(c)
	ui.Column(c.Key("frame")).Fill().MinHeight(0).MinWidth(0).Children(func() {
		ui.Row(c.Key("toolbar")).FillWidth().MinWidth(0).Gap(m.tight).Padding(m.item+m.hair, m.inset).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			if narrow {
				kit.IconButton(c.Key("back"), iconArrowLeft, i18n.T(c, "assistant_inbox_back"), inboxControl(c), false).OnClick(back)
			}
			ui.Row(c.Key("kind")).Grow(1).Shrink(1).MinWidth(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
				inboxMark(c, s, e)
				ui.Text(c.Key("text"), headerLine).FontSize(m.title).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				if hasLead {
					ui.Row(c.Key("lead")).Shrink(0).Gap(m.tight).AlignItems(ui.Center).Children(func() {
						renderAvatarAt(c, leadRow, 18)
						ui.Text(c.Key("lead-name"), leadRow.displayName(c)).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine()
					})
				}
			})
			if e.feed.kind == inboxIssues {
				renderInboxIssueToolbarActions(c, s, a, triage, tasks, s.ProjectTriage[e.feed.index])
			}
			if task != 0 && a.OpenTaskByID != nil {
				kit.IconButton(c.Key("open-task"), icons.Tasks, i18n.T(c, "assistant_inbox_open_task"), inboxControl(c), false).
					OnClick(func() { a.OpenTaskByID(task) })
			}
			if e.feed.inbox && a.OpenInboxItem != nil {
				row := s.Inbox[e.feed.index]
				if !row.remote() && (row.Session != (protocol.SessionID{}) || row.Project != (protocol.ProjectID{})) {
					kit.IconButton(c.Key("open-conversation"), iconChat, i18n.T(c, "assistant_inbox_open_conversation"), inboxControl(c), false).
						OnClick(func() { a.OpenInboxItem(row) })
				}
			}
			if resolve != 0 && a.ResolveInbox != nil {
				label := i18n.T(c, "assistant_inbox_resolve")
				kit.IconButton(c.Key("resolve"), icons.Check, label+" (E)", inboxControl(c), false).
					Label(label).Disabled(!s.CanWrite).OnClick(handle)
			}
		})
		ui.Scroll(c.Key("body")).Fill().MinHeight(0).Children(func() {
			ui.Column(c.Key("content")).FillWidth().MaxWidth(1040).MinWidth(0).Padding(m.pane, m.pane+m.item).Gap(m.section + m.hair).Children(func() {
				renderInboxDetailBody(c, s, a, triage, e, resolve)
			})
		})
	})
}

// inboxControl is the default control height: a text input's, as the
// default Segmented beside the filter menus is.
func inboxControl(c *ui.Context) float32 { return c.Theme().Space(8) }

// inboxButton is a detail action with its icon before its label: the
// primary look for the entry's main action, the outline look otherwise.
func inboxButton(c *ui.Context, key any, icon *ui.SVG, label string, primary, disabled bool) ui.Element {
	// Kit's Primary is the look alone; the label is the caller's to draw.
	var b ui.Element
	if primary {
		b = kit.Primary(c.Key(key), label, disabled)
	} else {
		b = kit.SecondaryLook(c, ui.ButtonBase(c.Key(key)).Label(label)).Disabled(disabled)
	}
	return b.Children(func() {
		ui.Icon(c, icon).FontSize(16).PassThrough()
		ui.Text(c, label).FontSize(14).SingleLine()
	})
}

func renderInboxDetailBody(c *ui.Context, s screen, a screenActions, triage *projectTriageUIState, e inboxEntry, resolve uint64) {
	p, m := theme.Of(c), metricsOf(c)
	title, _, _ := inboxEntryText(c, s, e)
	ui.Text(c.Key("title"), title).FillWidth().FontSize(m.heading).FontWeight(600).LineHeight(1.4).TextColor(p.Foreground).Selectable()
	inboxFacts(c, s, e)
	tasks := taskUIOf(c)
	switch {
	case e.feed.inbox:
		renderInboxItemDetail(c, s, a, tasks, s.Inbox[e.feed.index], resolve)
	case e.feed.kind == inboxIssues:
		renderInboxIssueDetail(c, s, a, triage, tasks, s.ProjectTriage[e.feed.index])
	case e.feed.kind == inboxReports:
		renderInboxReportDetail(c, s, a, s.ProjectReports[e.feed.index], e.feed.receipt)
	default:
		records := make([]service.TaskRecord, 0, len(e.events))
		for _, i := range e.events {
			records = append(records, s.ProjectActivity.Timeline[i].Record)
		}
		renderTaskTimeline(c, i18n.T(c, "assistant_task_history"), records, s)
	}
}

func inboxProviderLabel(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "github":
		return "GitHub"
	case "sentry":
		return "Sentry"
	case "gitlab":
		return "GitLab"
	case "linear":
		return "Linear"
	case "jira":
		return "Jira"
	case "gitee":
		return "Gitee"
	case "gitea":
		return "Gitea"
	case "bitbucket":
		return "Bitbucket"
	case "rss":
		return "RSS"
	default:
		return strings.TrimSpace(provider)
	}
}

func inboxLabelTone(label string) kit.Tone {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "error", "fatal", "critical", "urgent":
		return kit.Negative
	case "warning", "warn", "high":
		return kit.Caution
	default:
		return kit.Neutral
	}
}

// inboxFacts is the detail's muted line: the task or external issue context
// and when it arrived.
func inboxFacts(c *ui.Context, s screen, e inboxEntry) {
	p, m := theme.Of(c), metricsOf(c)
	var facts []string
	if e.feed.kind == inboxIssues {
		item := s.ProjectTriage[e.feed.index]
		chip := externalRefChipLabel(item.Ref)
		if provider := inboxProviderLabel(item.Ref.Provider); provider != "" &&
			!strings.Contains(strings.ToLower(chip), strings.ToLower(provider)) {
			facts = append(facts, provider)
		}
		if chip != "" {
			facts = append(facts, chip)
		}
		if author := strings.TrimSpace(item.Author); author != "" {
			facts = append(facts, author)
		}
		if ci := strings.TrimSpace(item.CIState); ci != "" {
			facts = append(facts, ci)
		}
	}
	if id := inboxTask(s, e); id != 0 && e.feed.kind != inboxProgress {
		fact := itemNumber(id)
		if item, ok := screenItem(s, id); ok {
			fact += " " + item.Title
		}
		facts = append(facts, fact)
	}
	if e.feed.at > 0 {
		facts = append(facts, time.UnixMilli(e.feed.at).Local().Format(i18n.T(c, "assistant_card_date")))
	}
	if len(facts) == 0 {
		return
	}
	ui.Row(c.Key("facts")).FillWidth().MinWidth(0).Wrap().Gap(m.section).Children(func() {
		for i, fact := range facts {
			ui.Text(c.Key(i), fact).FontSize(m.title).TextColor(p.Description()).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		}
	})
}

func inboxBodyText(c *ui.Context, text string) {
	if text = strings.TrimSpace(text); text == "" {
		return
	}
	p, m := theme.Of(c), metricsOf(c)
	ui.Text(c.Key("body-text"), text).FillWidth().FontSize(m.title).LineHeight(1.7).TextColor(p.Foreground).Selectable()
}

func inboxActions(c *ui.Context, actions func()) {
	ui.Row(c.Key("actions")).FillWidth().Wrap().Gap(metricsOf(c).item).AlignItems(ui.Center).Children(actions)
}

type inboxDecisionDraftKey struct{}

type inboxDecisionDraft struct {
	host     protocol.NodeID
	lifetime uint64
	rowID    uint64
	attempt  int
	choice   string
	busy     bool
}

func inboxDecisionDraftOf(c *ui.Context, s screen, rowID uint64, options []string) *inboxDecisionDraft {
	st := ui.Local(c.Root(), inboxDecisionDraftKey{}, func() inboxDecisionDraft { return inboxDecisionDraft{} })
	if st.host != s.Host || st.lifetime != s.PageLifetime || st.rowID != rowID {
		st.host, st.lifetime, st.rowID = s.Host, s.PageLifetime, rowID
		st.attempt++
		st.choice, st.busy = "", false
	}
	if st.choice != "" && !slices.Contains(options, st.choice) {
		st.choice = ""
	}
	return st
}

func renderInboxItemDetail(c *ui.Context, s screen, a screenActions, tasks *taskBoardUI, row inboxRow, resolve uint64) {
	body := row.Body
	if row.LiveApproval && body == "" {
		body = i18n.T(c, "assistant_activity_approval")
	}
	inboxBodyText(c, body)
	if row.remote() {
		// Another host's item is handled there: opening it switches hosts.
		if a.OpenInboxOn != nil {
			inboxActions(c, func() {
				inboxButton(c, "open-on", iconExternal, i18n.T(c, "assistant_inbox_open_on", "host", row.Host), true, false).OnClick(func() { a.OpenInboxOn(row.Node) })
			})
		}
		return
	}
	open := func() {
		if a.OpenInboxItem != nil {
			a.OpenInboxItem(row)
		}
	}
	hasDecisionOptions := row.Kind == service.InboxDecision && len(row.Options) > 0
	var draft *inboxDecisionDraft
	if hasDecisionOptions {
		draft = inboxDecisionDraftOf(c, s, row.ID, row.Options)
		renderInboxOptions(c, s, a, row, draft)
	}
	inboxActions(c, func() {
		switch {
		case hasDecisionOptions:
			unavailable := i18n.T(c, "assistant_inbox_decision_unavailable")
			disabled := !s.CanWrite || a.ReplyInboxOption == nil || draft.choice == "" || draft.busy
			kit.PrimaryBusy(c.Key("confirm"), i18n.T(c, "assistant_inbox_confirm"), disabled, draft.busy).OnClick(func() {
				if disabled {
					return
				}
				chosen := draft.choice
				reply := formatDecisionOptionContext(c, row.Title, chosen)
				draft.attempt++
				attempt := draft.attempt
				draft.busy = true
				a.ReplyInboxOption(row, chosen, reply, func(err error) {
					if draft.attempt != attempt {
						return
					}
					draft.busy = false
					switch {
					case err == nil:
						draft.choice = ""
					case errors.Is(err, errInboxDecisionUnavailable):
						tasks.finish(c, errors.New(unavailable), "")
					default:
						tasks.finish(c, err, "")
					}
				})
			})
		case row.Kind == service.InboxReview:
			item, found := screenItem(s, row.Item)
			if found && item.Status == service.InReview && a.AcceptTask != nil {
				inboxButton(c, "accept", icons.Check, i18n.T(c, "assistant_task_accept"), true, !s.CanWrite).OnClick(func() {
					a.AcceptTask(item, func(err error) { tasks.finish(c, err, i18n.T(c, "assistant_task_accepted")) })
				})
			}
			if row.Item != 0 && a.OpenTaskByID != nil {
				// Returning asks for a note, which the task's own view takes.
				inboxButton(c, "return", icons.Undo, i18n.T(c, "assistant_inbox_return"), false, false).OnClick(func() { a.OpenTaskByID(row.Item) })
			}
		case row.Kind == service.InboxApproval:
			if a.OpenInboxItem != nil {
				inboxButton(c, "review", icons.Check, i18n.T(c, "assistant_contact_review"), true, false).OnClick(open)
			}
		default:
			if a.OpenInboxItem != nil && (row.Session != (protocol.SessionID{}) || row.Project != (protocol.ProjectID{})) {
				label := i18n.T(c, "assistant_inbox_open_conversation")
				if row.Kind == service.InboxBlocked {
					inboxButton(c, "open", iconChat, label, true, false).OnClick(open)
				} else {
					inboxButton(c, "open", iconChat, label, false, false).OnClick(open)
				}
			}
		}
		if resolve != 0 && a.ResolveInbox != nil {
			inboxButton(c, "dismiss", icons.CircleX, i18n.T(c, "assistant_inbox_dismiss"), false, !s.CanWrite || (draft != nil && draft.busy)).OnClick(func() {
				a.ResolveInbox(resolve, service.InboxDismissed)
			})
		}
	})
}

// renderInboxOptions lists a decision's options as selectable radio cards;
// the user confirms their choice explicitly via the Confirm button below.
func renderInboxOptions(c *ui.Context, s screen, a screenActions, row inboxRow, draft *inboxDecisionDraft) {
	p, m := theme.Of(c), metricsOf(c)
	disabled := !s.CanWrite || a.ReplyInboxOption == nil || draft.busy
	ui.Column(c.Key("options")).FillWidth().MinWidth(0).Gap(m.item).Children(func() {
		for i, option := range row.Options {
			opt := option
			selected := draft.choice == opt
			border := p.Border
			if selected {
				border = p.Foreground
			}
			b := ui.ButtonBase(c.Key(i)).Label(opt).AccessSelected(selected).Disabled(disabled).FocusRingColor(p.Ring).FillWidth().MinWidth(0).
				Padding(m.item+m.tight, m.inset-m.hair).Radius(p.RadiusLg).Border(1, border).Gap(m.edge).AlignItems(ui.Center)
			if selected {
				b.Background(p.Selected())
			}
			if !disabled {
				b.Cursor(ui.CursorPointer).OnClick(func() {
					draft.choice = opt
				})
				if !selected && b.Hovered() {
					b.Background(p.Hover)
				}
			}
			b.Children(func() {
				ringColor := p.MutedForeground
				if selected {
					ringColor = p.Foreground
				}
				ui.Box(c.Key("radio")).Size(14, 14).Radius(7).Border(1.5, ringColor).Center().Shrink(0).Children(func() {
					if selected {
						ui.Box(c.Key("dot")).Size(6, 6).Radius(3).Background(p.Foreground)
					}
				})
				ui.Text(c.Key("text"), opt).FontSize(m.title).TextColor(p.Foreground).Grow(1).Shrink(1).MinWidth(0)
			})
		}
	})
}

type inboxDetailStateKey struct{}

type inboxDetailEntry struct {
	revision string
	loading  bool
	loaded   bool
	detail   service.TriageDetail
	warning  string
	attempt  int
}

type inboxDetailState struct {
	host     protocol.NodeID
	lifetime uint64
	entries  map[uint64]*inboxDetailEntry
}

func inboxDetailStateOf(c *ui.Context, s screen) *inboxDetailState {
	st := ui.Local(c.Root(), inboxDetailStateKey{}, func() inboxDetailState {
		return inboxDetailState{entries: map[uint64]*inboxDetailEntry{}}
	})
	if st.host != s.Host || st.lifetime != s.PageLifetime {
		st.host, st.lifetime = s.Host, s.PageLifetime
		st.entries = map[uint64]*inboxDetailEntry{}
	}
	if st.entries == nil {
		st.entries = map[uint64]*inboxDetailEntry{}
	}
	return st
}

func inboxDetailTone(t service.TriageDetailTone) kit.Tone {
	switch t {
	case service.TriageDetailTonePositive:
		return kit.Positive
	case service.TriageDetailToneInfo:
		return kit.Info
	case service.TriageDetailToneCaution:
		return kit.Caution
	case service.TriageDetailToneNegative:
		return kit.Negative
	default:
		return kit.Neutral
	}
}

func renderInboxTriageSection(c *ui.Context, idx int, section service.TriageDetailSection) {
	p, m := theme.Of(c), metricsOf(c)
	key := section.ID
	if key == "" {
		key = strconv.Itoa(idx)
	}
	ui.Column(c.Key("sec-" + key)).FillWidth().MinWidth(0).Gap(m.item).Children(func() {
		if title := strings.TrimSpace(section.Title); title != "" {
			ui.Text(c.Key("title"), title).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).FillWidth().MinWidth(0)
		}
		switch section.Kind {
		case service.TriageDetailSectionMarkdown:
			if md := strings.TrimSpace(section.Markdown); md != "" {
				kit.Markdown(c.Key("md"), md, kit.MarkdownProps{Variant: kit.MarkdownDocument}).FillWidth().MinWidth(0)
			}
		case service.TriageDetailSectionCode:
			if codeText := strings.TrimSpace(section.Code); codeText != "" {
				fence := "```"
				if strings.Contains(codeText, "```") {
					fence = "````"
				}
				md := fence + strings.TrimSpace(section.Language) + "\n" + codeText + "\n" + fence
				kit.Markdown(c.Key("code"), md, kit.MarkdownProps{Variant: kit.MarkdownDocument}).FillWidth().MinWidth(0)
			}
		case service.TriageDetailSectionKV:
			if len(section.Items) > 0 {
				kit.Card(c.Key("kv"), func() {
					for i, kv := range section.Items {
						ui.Row(c.Key(i)).FillWidth().MinWidth(0).Padding(m.tight+2, m.item+4).Gap(m.inset).AlignItems(ui.Start).Children(func() {
							ui.Text(c.Key("k"), kv.Key).FontSize(kit.CaptionFont).TextColor(p.MutedForeground).Width(132).Shrink(0).SingleLine().Ellipsis("…")
							ui.Text(c.Key("v"), kv.Value).FontSize(kit.CaptionFont).TextColor(p.Foreground).Grow(1).Shrink(1).MinWidth(0).Selectable()
						})
					}
				})
			}
		case service.TriageDetailSectionTimeline:
			if len(section.Events) > 0 {
				kit.Card(c.Key("timeline"), func() {
					for i, ev := range section.Events {
						ui.Column(c.Key(i)).FillWidth().MinWidth(0).Padding(m.item, m.inset).Gap(m.tight).Children(func() {
							ui.Row(c.Key("head")).FillWidth().MinWidth(0).Gap(m.item).AlignItems(ui.Center).Wrap().Children(func() {
								if ev.Title != "" {
									ui.Text(c.Key("title"), ev.Title).FontSize(kit.CaptionFont).FontWeight(500).TextColor(p.Foreground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
								}
								if ev.Author != "" {
									ui.Text(c.Key("author"), ev.Author).FontSize(kit.CaptionFont).FontWeight(500).TextColor(p.Foreground).SingleLine().Shrink(0)
								}
								if ev.Kind != "" {
									kit.Badge(c.Key("kind"), ev.Kind, inboxDetailTone(ev.Tone))
								}
								if ev.Time != "" {
									ui.Text(c.Key("time"), ev.Time).FontSize(kit.CaptionFont).TextColor(p.Description()).SingleLine().Shrink(0)
								}
							})
							if body := strings.TrimSpace(ev.Body); body != "" {
								ui.Text(c.Key("body"), body).FontSize(kit.CaptionFont).LineHeight(1.5).TextColor(p.Foreground).FillWidth().MinWidth(0).Selectable()
							}
						})
					}
				})
			}
		}
	})
}

func inboxEntryProject(s screen, e inboxEntry) protocol.ProjectID {
	switch {
	case e.feed.inbox:
		return s.Inbox[e.feed.index].Project
	case e.feed.kind == inboxIssues:
		return s.ProjectTriage[e.feed.index].Project
	case e.feed.kind == inboxReports:
		return s.ProjectReports[e.feed.index].Project
	case e.feed.kind == inboxProgress && len(e.events) > 0:
		return s.ProjectActivity.Timeline[e.events[0]].Item.Project
	}
	return protocol.ProjectID{}
}

func projectLeadRow(s screen, project protocol.ProjectID) (recipientRow, bool) {
	if project == (protocol.ProjectID{}) {
		return recipientRow{}, false
	}
	for _, ch := range s.Charters {
		if ch.Project != project || ch.Lead == "" {
			continue
		}
		if ch.Lead == service.LeadBot {
			return sailryRow(s), true
		}
		for _, r := range s.Recipients {
			if r.Key == ch.Lead {
				return r, true
			}
		}
	}
	return recipientRow{}, false
}

// projectLeadName names the project's lead, "" when it has none.
func projectLeadName(c *ui.Context, s screen, project protocol.ProjectID) string {
	if row, ok := projectLeadRow(s, project); ok {
		return row.displayName(c)
	}
	return ""
}

func inboxToolbarButton(c *ui.Context, key any, icon *ui.SVG, label string, primary, disabled bool) ui.Element {
	var b ui.Element
	if primary {
		b = kit.Primary(c.Key(key), label, disabled)
	} else {
		b = kit.SecondaryLook(c, ui.ButtonBase(c.Key(key)).Label(label)).Disabled(disabled)
	}
	return b.Height(inboxControl(c)).Padding(0, 10).Gap(6).Children(func() {
		ui.Icon(c, icon).FontSize(14).PassThrough()
		ui.Text(c, label).FontSize(kit.CaptionFont).SingleLine()
	})
}

func renderInboxIssueToolbarActions(c *ui.Context, s screen, a screenActions, st *projectTriageUIState, tasks *taskBoardUI, item service.TriageItem) {
	locked := !s.CanWrite || st.busyID != 0
	link := safeExternalLink(item.Ref.URL)
	ui.Row(c.Key("issue-actions")).Shrink(0).Gap(metricsOf(c).tight).AlignItems(ui.Center).Children(func() {
		switch item.Status {
		case service.TriageOpen:
			if a.PromoteTriageItem != nil {
				inboxToolbarButton(c, "promote", icons.Plus, i18n.T(c, "assistant_triage_create_task"), true, locked).OnClick(func() {
					st.busyID = item.ID
					st.actionGen++
					gen := st.actionGen
					a.PromoteTriageItem(item.Project, item.ID, func(card service.Item, err error) {
						if st.actionGen != gen {
							return
						}
						st.busyID = 0
						if err != nil {
							tasks.finish(c, err, "")
							return
						}
						tasks.finish(c, nil, i18n.T(c, "assistant_triage_promoted_toast", "task", itemNumber(card.ID)))
					})
				})
			}
			if lead := projectLeadName(c, s, item.Project); lead != "" && a.HandoffTriageItem != nil {
				inboxToolbarButton(c, "handoff", iconSend, i18n.T(c, "assistant_triage_handoff"), false, locked).OnClick(func() {
					st.busyID = item.ID
					st.actionGen++
					gen := st.actionGen
					a.HandoffTriageItem(item.Project, item.ID, func(err error) {
						if st.actionGen != gen {
							return
						}
						st.busyID = 0
						if err != nil {
							tasks.finish(c, err, "")
							return
						}
						tasks.finish(c, nil, i18n.T(c, "assistant_triage_handoff_toast", "lead", lead))
					})
				})
			}
			if a.DismissTriageItem != nil {
				inboxToolbarButton(c, "dismiss", icons.CircleX, i18n.T(c, "assistant_triage_dismiss"), false, locked).OnClick(func() {
					st.busyID = item.ID
					st.actionGen++
					gen := st.actionGen
					a.DismissTriageItem(item.Project, item.ID, func(err error) {
						if st.actionGen != gen {
							return
						}
						st.busyID = 0
						if err != nil {
							tasks.finish(c, err, "")
							return
						}
						tasks.finish(c, nil, i18n.T(c, "assistant_triage_dismissed_toast"))
					})
				})
			}
		case service.TriagePromoted:
			label := i18n.T(c, "assistant_triage_promoted")
			if item.CardID != 0 {
				label += " " + itemNumber(item.CardID)
			}
			kit.Badge(c.Key("promoted"), label, kit.Positive)
		case service.TriageDismissed:
			kit.Badge(c.Key("dismissed"), i18n.T(c, "assistant_triage_dismissed"), kit.Neutral)
		}
		if link {
			inboxToolbarButton(c, "link", iconExternal, i18n.T(c, "assistant_triage_open_link"), false, false).OnClick(func() { c.OpenURL(item.Ref.URL) })
		}
	})
}

func renderInboxIssueDetail(c *ui.Context, s screen, a screenActions, st *projectTriageUIState, tasks *taskBoardUI, item service.TriageItem) {
	p, m := theme.Of(c), metricsOf(c)
	detailState := inboxDetailStateOf(c, s)
	rev := strings.TrimSpace(item.Ref.Revision)
	entry := detailState.entries[item.ID]
	if entry == nil || entry.revision != rev {
		entry = &inboxDetailEntry{revision: rev}
		detailState.entries[item.ID] = entry
	}
	requestDetail := func(refresh bool) {
		if a.ReadTriageDetail == nil {
			return
		}
		entry.loading = true
		entry.attempt++
		attempt := entry.attempt
		a.ReadTriageDetail(item.Project, item.ID, refresh, func(detail service.TriageDetail, warning string, err error) {
			if entry.attempt != attempt {
				return
			}
			entry.loading = false
			entry.loaded = true
			if err != nil {
				entry.warning = err.Error()
				return
			}
			entry.detail = detail
			entry.warning = strings.TrimSpace(warning)
		})
	}
	if !entry.loaded && !entry.loading && a.ReadTriageDetail != nil {
		requestDetail(false)
	}

	detail := service.FallbackTriageDetail(item)
	if entry.loaded {
		detail = entry.detail
	}

	seenLabel := make(map[string]bool, len(item.Labels))
	var uniqueFacts []service.TriageDetailFact
	for _, label := range item.Labels {
		if text := strings.ToLower(strings.TrimSpace(label)); text != "" {
			seenLabel[text] = true
		}
	}
	for _, fact := range detail.Facts {
		val := strings.TrimSpace(fact.Value)
		if val == "" || seenLabel[strings.ToLower(val)] {
			continue
		}
		uniqueFacts = append(uniqueFacts, fact)
	}
	if len(item.Labels) > 0 || len(uniqueFacts) > 0 {
		ui.Row(c.Key("meta-badges")).FillWidth().MinWidth(0).Wrap().Gap(m.tight).Children(func() {
			for i, label := range item.Labels {
				text := strings.TrimSpace(label)
				if text == "" {
					continue
				}
				kit.Badge(c.Key("lbl-"+strconv.Itoa(i)), text, inboxLabelTone(text))
			}
			for i, fact := range uniqueFacts {
				text := strings.TrimSpace(fact.Value)
				if lbl := strings.TrimSpace(fact.Label); lbl != "" {
					text = lbl + ": " + text
				}
				kit.Badge(c.Key("fact-"+strconv.Itoa(i)), text, inboxDetailTone(fact.Tone))
			}
		})
	}
	if entry.loading {
		ui.Row(c.Key("detail-loading")).FillWidth().MinWidth(0).Gap(m.tight).AlignItems(ui.Center).Children(func() {
			kit.Loader(c.Key("spin"), 14)
			ui.Text(c.Key("text"), i18n.T(c, "assistant_triage_detail_loading")).FontSize(kit.CaptionFont).TextColor(p.Description())
		})
	} else if entry.warning != "" {
		msg := i18n.T(c, "assistant_triage_detail_partial") + " · " + entry.warning
		kit.Alert(c, "detail-warning", kit.Caution, msg, func() {
			if a.ReadTriageDetail != nil {
				kit.Secondary(c.Key("retry"), i18n.T(c, "assistant_triage_detail_retry")).OnClick(func() {
					requestDetail(true)
				})
			}
		})
	}
	if md := strings.TrimSpace(detail.BodyMarkdown); md != "" {
		kit.Markdown(c.Key("body-md"), md, kit.MarkdownProps{Variant: kit.MarkdownDocument}).FillWidth().MinWidth(0)
	}
	for i, sec := range detail.Sections {
		renderInboxTriageSection(c, i, sec)
	}
}

func renderInboxReportDetail(c *ui.Context, s screen, a screenActions, report service.Report, receipt *inboxRow) {
	m := metricsOf(c)
	ui.Column(c.Key("report")).FillWidth().MinWidth(0).Gap(m.section).Children(func() {
		renderReportBulletSection(c, "done", i18n.T(c, "assistant_report_done"), report.Done)
		renderReportBulletSection(c, "doing", i18n.T(c, "assistant_report_doing"), report.Doing)
		renderReportBulletSection(c, "risks", i18n.T(c, "assistant_report_risks"), report.Risks)
		renderReportBulletSection(c, "next", i18n.T(c, "assistant_report_next"), report.Next)
	})
	source := report.Session
	if source == (protocol.SessionID{}) && receipt != nil {
		source = receipt.Session
	}
	inboxActions(c, func() {
		if a.OpenTaskByID != nil && len(report.Items) > 1 {
			for _, id := range report.Items {
				inboxButton(c, id, icons.Hash, itemNumber(id), false, false).OnClick(func() { a.OpenTaskByID(id) })
			}
		}
		if source != (protocol.SessionID{}) && a.OpenInboxItem != nil {
			inboxButton(c, "source", iconChat, i18n.T(c, "assistant_task_source"), false, false).OnClick(func() {
				a.OpenInboxItem(inboxRow{InboxItem: service.InboxItem{Project: report.Project, Session: source}})
			})
		}
	})
}
