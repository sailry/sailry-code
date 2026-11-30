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
	focusSeq     uint64
	segment      inboxSegment
	kind         inboxType
	project      string // "" or boardAllProjects means all projects
	selected     string
	anchor       string
	selectedKeys map[string]bool
	detail       bool
	dismissing   bool
}

func (f *inboxFilterState) resetSelection() {
	f.selected = ""
	f.anchor = ""
	f.selectedKeys = nil
	f.detail = false
}

func (f *inboxFilterState) selectSingle(key string, openDetail bool) {
	f.selected = key
	f.anchor = key
	if key != "" {
		f.selectedKeys = map[string]bool{key: true}
	} else {
		f.selectedKeys = nil
	}
	f.detail = openDetail
}

func (f *inboxFilterState) pruneSelection(rows []inboxEntry) {
	if len(rows) == 0 {
		f.selectedKeys = nil
		f.anchor = ""
		return
	}
	present := make(map[string]bool, len(rows))
	for _, r := range rows {
		present[r.key] = true
	}
	for k := range f.selectedKeys {
		if !present[k] {
			delete(f.selectedKeys, k)
		}
	}
	if f.anchor != "" && !present[f.anchor] {
		f.anchor = ""
	}
	if f.selected != "" && present[f.selected] && len(f.selectedKeys) == 0 {
		f.selectedKeys = map[string]bool{f.selected: true}
		if f.anchor == "" {
			f.anchor = f.selected
		}
	}
}

func (f *inboxFilterState) isSelected(key string) bool {
	if len(f.selectedKeys) > 0 {
		return f.selectedKeys[key]
	}
	return key != "" && key == f.selected
}

func (f *inboxFilterState) clickRow(rows []inboxEntry, idx int, mods ui.Modifiers) {
	if idx < 0 || idx >= len(rows) {
		return
	}
	key := rows[idx].key
	toggle := mods&(ui.Super|ui.Ctrl) != 0
	shift := mods&ui.Shift != 0
	if shift {
		anchorIdx := slices.IndexFunc(rows, func(r inboxEntry) bool { return r.key == f.anchor })
		if anchorIdx < 0 {
			anchorIdx = slices.IndexFunc(rows, func(r inboxEntry) bool { return r.key == f.selected })
		}
		if anchorIdx < 0 {
			anchorIdx = idx
			f.anchor = key
		}
		if !toggle || f.selectedKeys == nil {
			f.selectedKeys = make(map[string]bool, absInt(idx-anchorIdx)+1)
		}
		lo, hi := min(anchorIdx, idx), max(anchorIdx, idx)
		for i := lo; i <= hi; i++ {
			f.selectedKeys[rows[i].key] = true
		}
		f.selected = key
		f.detail = true
		return
	}
	if toggle {
		if f.selectedKeys == nil {
			f.selectedKeys = map[string]bool{}
			if f.selected != "" {
				f.selectedKeys[f.selected] = true
			}
		}
		f.anchor = key
		if f.selectedKeys[key] {
			delete(f.selectedKeys, key)
			if f.selected == key {
				f.selected = ""
				for _, r := range rows {
					if f.selectedKeys[r.key] {
						f.selected = r.key
						break
					}
				}
			}
		} else {
			f.selectedKeys[key] = true
			f.selected = key
			f.detail = true
		}
		return
	}
	f.selectSingle(key, true)
}

func (f *inboxFilterState) stepSelection(rows []inboxEntry, delta int, extend bool) {
	if len(rows) == 0 {
		return
	}
	cur := slices.IndexFunc(rows, func(r inboxEntry) bool { return r.key == f.selected })
	var next int
	switch {
	case cur < 0 && delta > 0:
		next = 0
	case cur < 0:
		next = len(rows) - 1
	default:
		next = max(0, min(len(rows)-1, cur+delta))
	}
	if !extend {
		f.selectSingle(rows[next].key, true)
		return
	}
	anchorIdx := slices.IndexFunc(rows, func(r inboxEntry) bool { return r.key == f.anchor })
	if anchorIdx < 0 {
		if cur >= 0 {
			anchorIdx = cur
			f.anchor = rows[cur].key
		} else {
			anchorIdx = next
			f.anchor = rows[next].key
		}
	}
	lo, hi := min(anchorIdx, next), max(anchorIdx, next)
	f.selectedKeys = make(map[string]bool, hi-lo+1)
	for i := lo; i <= hi; i++ {
		f.selectedKeys[rows[i].key] = true
	}
	f.selected = rows[next].key
	f.detail = true
}

func (f *inboxFilterState) selectAll(rows []inboxEntry) {
	if len(rows) == 0 {
		return
	}
	f.selectedKeys = make(map[string]bool, len(rows))
	for _, r := range rows {
		f.selectedKeys[r.key] = true
	}
	if f.selected == "" {
		f.selected = rows[0].key
	}
	if f.anchor == "" {
		f.anchor = rows[0].key
	}
}

func (f *inboxFilterState) clearMulti() {
	if f.selected != "" {
		f.selectedKeys = map[string]bool{f.selected: true}
		f.anchor = f.selected
		return
	}
	f.selectedKeys = nil
	f.anchor = ""
}

func (f *inboxFilterState) selectedEntries(rows []inboxEntry) []inboxEntry {
	var out []inboxEntry
	for _, r := range rows {
		if f.isSelected(r.key) {
			out = append(out, r)
		}
	}
	return out
}

func (f *inboxFilterState) contextRows(rows []inboxEntry, clickedIdx int) []inboxEntry {
	if clickedIdx < 0 || clickedIdx >= len(rows) {
		return nil
	}
	if !f.isSelected(rows[clickedIdx].key) {
		f.selectSingle(rows[clickedIdx].key, true)
	}
	return f.selectedEntries(rows)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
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

// renderInboxHeader fills the Shell header's trailing slot with the project filter.
func renderInboxHeader(c *ui.Context, s screen, a screenActions) {
	if len(s.AvailableProjects) == 0 {
		return
	}
	filter := inboxFilterOf(c)
	normalizeInboxProjectFilter(filter, s)
	options := []inboxMenuOption{{key: boardAllProjects, label: i18n.T(c, "assistant_all_projects")}}
	for _, pr := range s.AvailableProjects {
		options = append(options, inboxMenuOption{key: pr.Key, label: cmp.Or(pr.Name, i18n.T(c, "assistant_no_project"))})
	}
	ui.Row(c.Key("inbox-header")).Shrink(0).Gap(metricsOf(c).item).AlignItems(ui.Center).Children(func() {
		inboxFilterMenu(c, "assistant-inbox-project", i18n.T(c, "assistant_project"), options, cmp.Or(filter.project, boardAllProjects), boardAllProjects, func(key string) {
			filter.project = key
			filter.resetSelection()
			if a.FilterActivityProject != nil {
				a.FilterActivityProject(key)
			}
		})
	})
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
			entries = append(entries, workFeedEntry{at: cmp.Or(issue.Ref.UpdatedAt, issue.UpdatedAt), project: issue.Project.String(), kind: inboxIssues, index: i})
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
			filter.selectSingle(rows[0].key, false)
		}
	}
	filter.pruneSelection(rows)
	showDetail := !narrow || filter.detail && selected >= 0
	move := func(i int) {
		if i >= 0 && i < len(rows) {
			filter.selectSingle(rows[i].key, true)
		}
	}
	if len(rows) > 0 {
		root.OnShortcut(0, ui.KeyUp, func() { filter.stepSelection(rows, -1, false) })
		root.OnShortcut(0, ui.KeyK, func() { filter.stepSelection(rows, -1, false) })
		root.OnShortcut(0, ui.KeyDown, func() { filter.stepSelection(rows, 1, false) })
		root.OnShortcut(0, ui.KeyJ, func() { filter.stepSelection(rows, 1, false) })
		root.OnShortcut(ui.Shift, ui.KeyUp, func() { filter.stepSelection(rows, -1, true) })
		root.OnShortcut(ui.Shift, ui.KeyDown, func() { filter.stepSelection(rows, 1, true) })
		root.OnShortcut(ui.Super, ui.KeyA, func() { filter.selectAll(rows) })
		root.OnShortcut(ui.Ctrl, ui.KeyA, func() { filter.selectAll(rows) })
		root.OnShortcut(0, ui.KeyEscape, func() {
			if len(filter.selectedKeys) > 1 {
				filter.clearMulti()
			}
		})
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
	tasks := taskUIOf(c)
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
				if len(filter.selectedKeys) > 1 {
					renderInboxSelectionBar(c, s, a, filter, tasks, rows)
				}
				renderInboxList(c, s, a, filter, triage, tasks, layout)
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

type inboxSegmentedMatch struct{ selected *int }

var (
	inboxSegmentEase  = ui.CubicBezier(0.215, 0.61, 0.355, 1)
	inboxSegmentPress = ui.Animation{Duration: 120 * time.Millisecond, Ease: inboxSegmentEase}
)

// renderInboxFilters is the segmented bar above the list with tag-style count pills.
func renderInboxFilters(c *ui.Context, _ screen, _ screenActions, filter *inboxFilterState, layout *inboxLayout) {
	p, m := theme.Of(c), metricsOf(c)
	type segmentTab struct {
		title       string
		accessLabel string
		count       int
	}
	pendingTitle := i18n.T(c, "assistant_inbox_filter_pending")
	pendingAccess := pendingTitle
	if layout.waiting > 0 {
		pendingAccess = i18n.T(c, "assistant_inbox_filter_pending_count", "count", strconv.Itoa(layout.waiting))
	}
	feedbackTitle := i18n.T(c, "assistant_inbox_filter_feedback")
	feedbackAccess := feedbackTitle
	if layout.feedback > 0 {
		feedbackAccess = i18n.T(c, "assistant_inbox_filter_feedback_count", "count", strconv.Itoa(layout.feedback))
	}
	allTitle := i18n.T(c, "assistant_inbox_filter_all")
	tabs := []segmentTab{
		{title: pendingTitle, accessLabel: pendingAccess, count: layout.waiting},
		{title: feedbackTitle, accessLabel: feedbackAccess, count: layout.feedback},
		{title: allTitle, accessLabel: allTitle},
	}

	ui.Row(c.Key("filters")).FillWidth().MinWidth(0).Padding(m.item+m.tight, m.inset, m.item, m.inset).AlignItems(ui.Center).Children(func() {
		selected := int(filter.segment)
		parts := ui.SegmentedBase(c.Key("inbox-segment"), &selected, len(tabs))
		const inset = 3
		inner := max(p.Radius-inset, 2)
		track := parts.Track.Padding(inset).Gap(4).Radius(p.Radius).Background(p.Muted).AlignSelf(ui.Stretch).FillWidth()
		slide := ui.ElementTransition{Duration: 240 * time.Millisecond, Ease: inboxSegmentEase, Match: inboxSegmentedMatch{&selected}}
		track.Children(func() {
			for i, tab := range tabs {
				active := i == selected
				seg := parts.Segment(i).Label(tab.accessLabel).PaddingY(4).PaddingX(10).Radius(inner).
					FontSize(14).FontWeight(500).Cursor(ui.CursorPointer).Center().Gap(6).Grow(1).Basis(0)
				text := p.MutedForeground
				switch {
				case active:
					text = p.Background
				case seg.Hovered():
					text = p.Foreground
				}
				pose := ui.Pose{}
				if seg.Pressed() {
					pose.Scale = 0.98
				}
				seg.TextColor(text).AnimatePose(pose, inboxSegmentPress).Children(func() {
					if active {
						ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).
							Radius(inner).Background(p.Foreground).ZIndex(-1).IgnoreInput(true).Transition(slide)
					}
					ui.Text(c.Key("lbl"), tab.title).SingleLine()
					if tab.count > 0 {
						badge := ui.Text(c.Key("cnt"), strconv.Itoa(tab.count)).FontSize(kit.CaptionFont).SingleLine().Padding(1, 6).Radius(999)
						if active {
							badge.FontWeight(600).Background(p.Background.Alpha(0.16)).TextColor(p.Background)
						} else {
							badge.FontWeight(500).Background(p.Foreground.Alpha(0.08)).TextColor(text)
						}
					}
				})
			}
		})
		if track.Changed() {
			filter.segment, filter.kind = inboxSegment(selected), inboxAnyType
			filter.resetSelection()
		}
	})
}

func splitInboxTargets(s screen, targets []inboxEntry) (openIssues []service.TriageItem, resolvableIDs []uint64) {
	for _, e := range targets {
		if e.feed.kind == inboxIssues {
			it := s.ProjectTriage[e.feed.index]
			if it.Status == service.TriageOpen {
				openIssues = append(openIssues, it)
			}
			continue
		}
		if id := inboxResolvable(s, e); id != 0 {
			resolvableIDs = append(resolvableIDs, id)
		}
	}
	return openIssues, resolvableIDs
}

func dismissSelectedIssues(c *ui.Context, a screenActions, filter *inboxFilterState, tasks *taskBoardUI, issues []service.TriageItem) {
	if len(issues) == 0 || filter.dismissing || a.DismissTriageItems == nil {
		return
	}
	filter.dismissing = true
	a.DismissTriageItems(issues, func(n int, err error) {
		filter.dismissing = false
		if err != nil {
			tasks.finish(c, err, "")
			return
		}
		filter.resetSelection()
		tasks.finish(c, nil, i18n.T(c, "assistant_triage_dismissed_all_toast", "count", strconv.Itoa(n)))
	})
}

func resolveSelectedInbox(a screenActions, filter *inboxFilterState, ids []uint64) {
	if len(ids) == 0 || a.ResolveInbox == nil {
		return
	}
	for _, id := range ids {
		a.ResolveInbox(id, service.InboxResolved)
	}
	filter.clearMulti()
}

func renderInboxSelectionBar(c *ui.Context, s screen, a screenActions, filter *inboxFilterState, tasks *taskBoardUI, rows []inboxEntry) {
	p, m := theme.Of(c), metricsOf(c)
	targets := filter.selectedEntries(rows)
	if len(targets) <= 1 {
		return
	}
	openIssues, resolvableIDs := splitInboxTargets(s, targets)
	ui.Row(c.Key("selection-bar")).FillWidth().MinWidth(0).Gap(m.tight).Padding(m.tight, m.inset).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
		ui.Text(c.Key("count"), i18n.T(c, "assistant_inbox_selected_count", "count", strconv.Itoa(len(targets)))).
			FontSize(kit.CaptionFont).TextColor(p.MutedForeground).SingleLine().Grow(1).Shrink(1).MinWidth(0)
		if len(openIssues) > 0 && s.CanWrite && a.DismissTriageItems != nil {
			kit.IconButton(c.Key("dismiss-selected"), icons.CircleX, i18n.T(c, "assistant_inbox_dismiss_selected", "count", strconv.Itoa(len(openIssues))), inboxControl(c), false).
				Disabled(filter.dismissing).OnClick(func() { dismissSelectedIssues(c, a, filter, tasks, openIssues) })
		}
		if len(resolvableIDs) > 0 && s.CanWrite && a.ResolveInbox != nil {
			kit.IconButton(c.Key("resolve-selected"), icons.Check, i18n.T(c, "assistant_inbox_resolve_selected", "count", strconv.Itoa(len(resolvableIDs))), inboxControl(c), false).
				OnClick(func() { resolveSelectedInbox(a, filter, resolvableIDs) })
		}
		kit.IconButton(c.Key("clear-selected"), icons.CloseFileSearch, i18n.T(c, "assistant_inbox_clear_selection"), inboxControl(c), false).
			OnClick(func() { filter.clearMulti() })
	})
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

func renderInboxList(c *ui.Context, s screen, a screenActions, filter *inboxFilterState, triage *projectTriageUIState, tasks *taskBoardUI, layout *inboxLayout) {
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
			renderInboxListRow(c, s, a, filter, triage, tasks, rows, item.row, scope)
			// A rule between neighboring rows starts at the text column, so
			// the dots stand apart. Beside a selected fill it turns clear
			// rather than going, so selecting moves no row.
			if i+1 < len(items) && items[i+1].heading == "" {
				rule := ui.Transparent
				if !filter.isSelected(rows[item.row].key) && !filter.isSelected(rows[item.row+1].key) {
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

func triggerPromoteTriage(c *ui.Context, a screenActions, st *projectTriageUIState, tasks *taskBoardUI, item service.TriageItem) {
	if a.PromoteTriageItem == nil {
		return
	}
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
}

func triggerHandoffTriage(c *ui.Context, a screenActions, st *projectTriageUIState, tasks *taskBoardUI, item service.TriageItem, lead string) {
	if a.HandoffTriageItem == nil {
		return
	}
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
}

func triggerDismissTriage(c *ui.Context, a screenActions, st *projectTriageUIState, tasks *taskBoardUI, item service.TriageItem) {
	if a.DismissTriageItem == nil {
		return
	}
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
}

func renderInboxRowContextMenu(
	c *ui.Context,
	m *ui.Menu,
	s screen,
	a screenActions,
	filter *inboxFilterState,
	triage *projectTriageUIState,
	tasks *taskBoardUI,
	rows []inboxEntry,
	rowIdx int,
) {
	targets := filter.contextRows(rows, rowIdx)
	if len(targets) == 0 {
		return
	}
	if len(targets) > 1 {
		openIssues, resolvableIDs := splitInboxTargets(s, targets)
		addedAction := false
		if len(openIssues) > 0 && a.DismissTriageItems != nil {
			addedAction = true
			if m.Item(i18n.T(c, "assistant_inbox_dismiss_selected", "count", strconv.Itoa(len(openIssues)))).
				Disabled(!s.CanWrite || filter.dismissing).Chosen() {
				dismissSelectedIssues(c, a, filter, tasks, openIssues)
			}
		}
		if len(resolvableIDs) > 0 && a.ResolveInbox != nil {
			addedAction = true
			if m.Item(i18n.T(c, "assistant_inbox_resolve_selected", "count", strconv.Itoa(len(resolvableIDs)))).
				Disabled(!s.CanWrite).Chosen() {
				resolveSelectedInbox(a, filter, resolvableIDs)
			}
		}
		if addedAction {
			m.Separator()
		}
		if len(targets) < len(rows) && m.Item(i18n.T(c, "assistant_inbox_select_all")).Chosen() {
			filter.selectAll(rows)
		}
		if m.Item(i18n.T(c, "assistant_inbox_clear_selection")).Chosen() {
			filter.clearMulti()
		}
		return
	}

	e := targets[0]
	added := false
	if e.feed.kind == inboxIssues {
		item := s.ProjectTriage[e.feed.index]
		locked := !s.CanWrite || triage.busyID != 0
		if item.Status == service.TriageOpen {
			if a.PromoteTriageItem != nil {
				added = true
				if m.Item(i18n.T(c, "assistant_triage_create_task")).Disabled(locked).Chosen() {
					triggerPromoteTriage(c, a, triage, tasks, item)
				}
			}
			if lead := projectLeadName(c, s, item.Project); lead != "" && a.HandoffTriageItem != nil {
				added = true
				if m.Item(i18n.T(c, "assistant_triage_handoff")).Disabled(locked).Chosen() {
					triggerHandoffTriage(c, a, triage, tasks, item, lead)
				}
			}
			if a.DismissTriageItem != nil {
				added = true
				if m.Item(i18n.T(c, "assistant_triage_dismiss")).Disabled(locked).Chosen() {
					triggerDismissTriage(c, a, triage, tasks, item)
				}
			}
		} else if item.Status == service.TriagePromoted && item.CardID != 0 && a.OpenTaskByID != nil {
			added = true
			if m.Item(i18n.T(c, "assistant_inbox_open_task")).Chosen() {
				a.OpenTaskByID(item.CardID)
			}
		}
		if safeExternalLink(item.Ref.URL) {
			if added {
				m.Separator()
			}
			added = true
			if m.Item(i18n.T(c, "assistant_triage_open_link")).Chosen() {
				c.OpenURL(item.Ref.URL)
			}
		}
	} else {
		if id := inboxResolvable(s, e); id != 0 && a.ResolveInbox != nil {
			added = true
			if m.Item(i18n.T(c, "assistant_inbox_resolve")).Disabled(!s.CanWrite).Chosen() {
				a.ResolveInbox(id, service.InboxResolved)
			}
		}
		if e.feed.inbox && a.OpenInboxItem != nil {
			row := s.Inbox[e.feed.index]
			if !row.remote() && (row.Session != (protocol.SessionID{}) || row.Project != (protocol.ProjectID{})) {
				added = true
				if m.Item(i18n.T(c, "assistant_inbox_open_conversation")).Chosen() {
					a.OpenInboxItem(row)
				}
			}
		}
		if task := inboxTask(s, e); task != 0 && a.OpenTaskByID != nil {
			added = true
			if m.Item(i18n.T(c, "assistant_inbox_open_task")).Chosen() {
				a.OpenTaskByID(task)
			}
		}
	}
	if len(rows) > 1 {
		if added {
			m.Separator()
		}
		if m.Item(i18n.T(c, "assistant_inbox_select_all")).Chosen() {
			filter.selectAll(rows)
		}
	}
}

func inboxIssueSeverityColor(p *theme.Palette, item service.TriageItem) ui.Color {
	for _, label := range item.Labels {
		switch strings.ToLower(strings.TrimSpace(label)) {
		case "fatal", "error", "critical", "urgent":
			return p.Danger
		case "warning", "warn", "high":
			return p.Warning
		}
	}
	switch strings.ToLower(strings.TrimSpace(item.CIState)) {
	case "failure", "failed", "error", "timed_out":
		return p.Danger
	case "pending", "in_progress", "queued", "cancelled":
		return p.Warning
	case "success", "passed":
		return p.Success
	}
	return p.Primary
}

// renderInboxLeadAvatars renders a squad's member avatars laid out flat
// horizontally (side-by-side) up to 4 portraits plus "+N", or a single
// Bot/Sailry portrait for individual leads.
func renderInboxLeadAvatars(c *ui.Context, entry recipientRow, size float32) {
	if entry.Group == "team" && len(entry.MemberAvatars) > 0 {
		const maxShown = 4
		p := theme.Of(c)
		ui.Row(c.Key("lead-avatars")).Shrink(0).Gap(3).AlignItems(ui.Center).Children(func() {
			limit := min(len(entry.MemberAvatars), maxShown)
			for i := 0; i < limit; i++ {
				kit.BotAvatar(c.Key(i), entry.MemberAvatars[i], size)
			}
			if more := len(entry.MemberAvatars) - limit; more > 0 {
				ui.Text(c.Key("more"), "+"+strconv.Itoa(more)).FontSize(kit.CaptionFont).TextColor(p.Description()).SingleLine()
			}
		})
		return
	}
	renderAvatarAt(c, entry, size)
}

// renderInboxListRow is one row: the mark, the title over clean metadata, and
// the relative time. Supports single-select, Cmd/Ctrl+click, Shift+click,
// and native right-click context menu.
func renderInboxListRow(c *ui.Context, s screen, a screenActions, filter *inboxFilterState, triage *projectTriageUIState, tasks *taskBoardUI, rows []inboxEntry, rowIdx int, scope inboxTagScope) {
	p, m := theme.Of(c), metricsOf(c)
	e := rows[rowIdx]
	selected := filter.isSelected(e.key)
	title, _, project := inboxEntryText(c, s, e)
	b := ui.ButtonBase(c.Key(e.key)).Label(title).AccessSelected(selected).Cursor(ui.CursorPointer).FocusRingColor(p.Ring).
		FillWidth().MinWidth(0).Padding(m.item+m.hair, m.item+m.hair).Radius(p.Radius).Gap(m.item + m.hair).AlignItems(ui.Start)
	if b.Clicked() {
		filter.clickRow(rows, rowIdx, b.ClickModifiers())
	}
	b.ContextMenu(func(menu *ui.Menu) {
		renderInboxRowContextMenu(c, menu, s, a, filter, triage, tasks, rows, rowIdx)
	})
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
			leadRow, hasLead := projectLeadRow(s, inboxEntryProject(s, e))
			if e.feed.kind == inboxIssues {
				issue := s.ProjectTriage[e.feed.index]
				chip := externalRefChipLabel(issue.Ref)
				ui.Row(c.Key("meta-row")).FillWidth().MinWidth(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
					ui.Row(c.Key("meta-left")).Grow(1).Shrink(1).MinWidth(0).Gap(m.tight + 2).AlignItems(ui.Center).Clip().Children(func() {
						ui.Box(c.Key("sev")).Size(6, 6).Radius(3).Background(inboxIssueSeverityColor(p, issue)).Shrink(0)
						if scope.project && project != "" {
							ui.Text(c.Key("proj"), project).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Shrink(0)
						}
						if chip != "" {
							ui.Text(c.Key("ref"), chip).Font("monospace").FontSize(m.caption).TextColor(p.Description()).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
						}
					})
					if hasLead {
						ui.Box(c.Key("lead-avatar")).Shrink(0).Children(func() {
							renderInboxLeadAvatars(c, leadRow, 16)
						})
					}
				})
			} else {
				tags := inboxEntryTags(c, s, e, scope)
				if len(tags) > 0 || hasLead {
					ui.Row(c.Key("meta-row")).FillWidth().MinWidth(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
						if len(tags) > 0 {
							ui.Row(c.Key("meta")).Grow(1).Shrink(1).MinWidth(0).Gap(m.item).AlignItems(ui.Center).Clip().Children(func() {
								for i, tag := range tags {
									ui.Text(c.Key(i), tag).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
								}
							})
						} else {
							ui.Box(c.Key("meta-spacer")).Grow(1)
						}
						if hasLead {
							ui.Box(c.Key("lead-avatar")).Shrink(0).Children(func() {
								renderInboxLeadAvatars(c, leadRow, 16)
							})
						}
					})
				}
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

// renderInboxDetail renders the selected entry in a single centered document
// canvas with a unified three-row header (title + actions, metadata subline,
// and compact status tags) and structured detail cards below.
func renderInboxDetail(c *ui.Context, s screen, a screenActions, triage *projectTriageUIState, rows []inboxEntry, index int, narrow bool, back, handle func()) {
	m := metricsOf(c)
	e := rows[index]
	resolve := inboxResolvable(s, e)
	task := inboxTask(s, e)
	tasks := taskUIOf(c)
	ui.Column(c.Key("frame")).Fill().MinHeight(0).MinWidth(0).Children(func() {
		ui.Scroll(c.Key("body")).Fill().MinHeight(0).Children(func() {
			ui.Column(c.Key("content-wrap")).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Column(c.Key("content")).FillWidth().MaxWidth(820).MinWidth(0).Padding(m.pane, m.pane+m.item).Gap(m.section).Children(func() {
					renderInboxDocHeader(c, s, a, triage, tasks, e, resolve, task, narrow, back, handle)
					renderInboxDetailBody(c, s, a, triage, tasks, e, resolve, narrow)
				})
			})
		})
	})
}

func renderInboxDocHeader(
	c *ui.Context,
	s screen,
	a screenActions,
	triage *projectTriageUIState,
	tasks *taskBoardUI,
	e inboxEntry,
	resolve, task uint64,
	narrow bool,
	back, handle func(),
) {
	p, m := theme.Of(c), metricsOf(c)
	title, kind, project := inboxEntryText(c, s, e)
	if e.feed.kind == inboxProgress {
		kind = i18n.T(c, "assistant_contact_progress")
	}
	remoteHost := ""
	if e.feed.inbox && s.multiHost() {
		if row := s.Inbox[e.feed.index]; row.remote() && row.Host != "" {
			remoteHost = row.Host
		}
	}
	leadRow, hasLead := projectLeadRow(s, inboxEntryProject(s, e))

	ui.Column(c.Key("doc-header")).FillWidth().MinWidth(0).Padding(0, 0, m.inset, 0).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Gap(m.item + m.hair).Children(func() {
		// Row 1: Hero Title on the left + icon actions on the far right.
		ui.Row(c.Key("doc-top")).FillWidth().MinWidth(0).Gap(m.inset).AlignItems(ui.Start).Children(func() {
			if narrow {
				kit.IconButton(c.Key("back"), iconArrowLeft, i18n.T(c, "assistant_inbox_back"), inboxControl(c), false).OnClick(back)
			}
			ui.Text(c.Key("title"), title).FontSize(m.heading + 2).FontWeight(600).LineHeight(1.35).
				TextColor(p.Foreground).Grow(1).Shrink(1).MinWidth(0).Selectable()
			ui.Row(c.Key("doc-actions")).Shrink(0).Gap(m.tight).AlignItems(ui.Center).Children(func() {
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
		})

		// Row 2: Source, project, monospace ref key (click to copy), timestamp, and owning group/Bot.
		ui.Row(c.Key("doc-meta")).FillWidth().MinWidth(0).Wrap().Gap(m.inset).AlignItems(ui.Center).Children(func() {
			sourceLabel := kind
			if e.feed.kind == inboxIssues {
				if prov := inboxProviderLabel(s.ProjectTriage[e.feed.index].Ref.Provider); prov != "" {
					sourceLabel = prov
				}
			}
			ui.Row(c.Key("type")).Shrink(0).Gap(m.tight).AlignItems(ui.Center).Children(func() {
				inboxMark(c, s, e)
				ui.Text(c.Key("kind-text"), sourceLabel).FontSize(kit.CaptionFont).TextColor(p.MutedForeground).SingleLine()
			})
			if project != "" {
				ui.Text(c.Key("project"), project).FontSize(kit.CaptionFont).FontWeight(500).TextColor(p.Foreground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			}
			if remoteHost != "" {
				ui.Text(c.Key("host"), remoteHost).FontSize(kit.CaptionFont).TextColor(p.MutedForeground).SingleLine().Shrink(0)
			}
			if e.feed.kind == inboxIssues {
				item := s.ProjectTriage[e.feed.index]
				if chip := externalRefChipLabel(item.Ref); chip != "" {
					btn := ui.ButtonBase(c.Key("ref-copy")).Label(chip).Cursor(ui.CursorPointer).FocusRingColor(p.Ring).
						Padding(2, 6).Radius(p.Radius).Gap(m.tight).AlignItems(ui.Center).Shrink(0)
					if btn.Hovered() {
						btn.Background(p.Hover)
					}
					btn.OnClick(func() {
						c.WriteClipboard(chip)
						tasks.finish(c, nil, i18n.T(c, "assistant_inbox_copied"))
					}).Children(func() {
						ui.Text(c.Key("text"), chip).Font("monospace").FontSize(kit.CaptionFont).TextColor(p.MutedForeground).SingleLine()
					})
				}
				if author := strings.TrimSpace(item.Author); author != "" {
					ui.Text(c.Key("author"), author).FontSize(kit.CaptionFont).TextColor(p.MutedForeground).SingleLine().Shrink(0)
				}
			}
			if task != 0 && e.feed.kind != inboxProgress {
				fact := itemNumber(task)
				if item, ok := screenItem(s, task); ok {
					fact += " " + item.Title
				}
				ui.Text(c.Key("task"), fact).FontSize(kit.CaptionFont).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			}
			if e.feed.at > 0 {
				ui.Text(c.Key("at"), time.UnixMilli(e.feed.at).Local().Format(i18n.T(c, "assistant_card_date"))).
					FontSize(kit.CaptionFont).TextColor(p.Description()).SingleLine().Shrink(0)
			}
			if hasLead {
				ui.Row(c.Key("lead")).Shrink(0).Gap(m.tight + 2).AlignItems(ui.Center).Children(func() {
					renderInboxLeadAvatars(c, leadRow, 18)
					ui.Text(c.Key("lead-name"), leadRow.displayName(c)).FontSize(kit.CaptionFont).TextColor(p.MutedForeground).SingleLine()
				})
			}
		})

		// Row 3: Compact status and severity badges below the metadata subline.
		if e.feed.kind == inboxIssues {
			item := s.ProjectTriage[e.feed.index]
			seen := make(map[string]bool, len(item.Labels)+1)
			var tags []string
			for _, label := range item.Labels {
				text := strings.TrimSpace(label)
				lower := strings.ToLower(text)
				if text == "" || seen[lower] || len(tags) >= 6 {
					continue
				}
				seen[lower] = true
				tags = append(tags, text)
			}
			if ci := strings.TrimSpace(item.CIState); ci != "" && !seen[strings.ToLower(ci)] && len(tags) < 6 {
				tags = append(tags, ci)
			}
			if len(tags) > 0 {
				ui.Row(c.Key("meta-badges")).FillWidth().MinWidth(0).Wrap().Gap(m.tight).Children(func() {
					for i, tag := range tags {
						kit.Badge(c.Key("lbl-"+strconv.Itoa(i)), tag, inboxLabelTone(tag))
					}
				})
			}
		}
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

func renderInboxDetailBody(c *ui.Context, s screen, a screenActions, triage *projectTriageUIState, tasks *taskBoardUI, e inboxEntry, resolve uint64, narrow bool) {
	switch {
	case e.feed.inbox:
		renderInboxItemDetail(c, s, a, tasks, s.Inbox[e.feed.index], resolve)
	case e.feed.kind == inboxIssues:
		renderInboxIssueDetail(c, s, a, triage, tasks, s.ProjectTriage[e.feed.index], narrow)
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
	case "error", "fatal", "critical", "urgent", "failure", "failed", "timed_out":
		return kit.Negative
	case "warning", "warn", "high", "pending", "in_progress", "queued", "cancelled":
		return kit.Caution
	case "success", "passed", "resolved", "open":
		return kit.Positive
	default:
		return kit.Neutral
	}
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
	revision  string
	loading   bool
	loaded    bool
	detail    service.TriageDetail
	warning   string
	attempt   int
	collapsed map[string]bool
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

func inboxDetailToneColor(p *theme.Palette, t service.TriageDetailTone) ui.Color {
	switch t {
	case service.TriageDetailTonePositive:
		return p.Success
	case service.TriageDetailToneInfo:
		return p.Primary
	case service.TriageDetailToneCaution:
		return p.Warning
	case service.TriageDetailToneNegative:
		return p.Danger
	default:
		return p.MutedForeground
	}
}

func inboxFactValueColor(p *theme.Palette, t service.TriageDetailTone) ui.Color {
	switch t {
	case service.TriageDetailTonePositive:
		return p.Success
	case service.TriageDetailToneCaution:
		return p.Warning
	case service.TriageDetailToneNegative:
		return p.Danger
	default:
		return p.Foreground
	}
}

func renderInboxFactsStrip(c *ui.Context, tasks *taskBoardUI, facts []service.TriageDetailFact, narrow bool) {
	if len(facts) == 0 {
		return
	}
	p, m := theme.Of(c), metricsOf(c)
	cols := 4
	if narrow {
		cols = 2
	}
	if len(facts) < cols {
		cols = len(facts)
	}
	ui.Column(c.Key("facts-strip")).FillWidth().MinWidth(0).Radius(p.RadiusLg).Border(1, p.Border).Background(p.Surface).Clip().Children(func() {
		for start := 0; start < len(facts); start += cols {
			end := min(start+cols, len(facts))
			row := ui.Row(c.Key(start)).FillWidth().MinWidth(0).AlignItems(ui.Stretch)
			if start > 0 {
				row.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
			}
			row.Children(func() {
				for col, fact := range facts[start:end] {
					cell := ui.Column(c.Key(col)).Grow(1).Basis(0).MinWidth(0).Padding(m.item+m.hair, m.inset).Gap(m.tight)
					if col > 0 {
						cell.BorderWidth(0, 0, 0, 1).BorderColor(p.Border)
					}
					cell.Children(func() {
						ui.Text(c.Key("lbl"), fact.Label).FontSize(kit.CaptionFont).TextColor(p.Description()).SingleLine().Ellipsis("…").FillWidth().MinWidth(0)
						ui.Row(c.Key("val-row")).FillWidth().MinWidth(0).Gap(m.tight).AlignItems(ui.Center).Children(func() {
							valEl := ui.Text(c.Key("val"), fact.Value).FontSize(kit.CaptionFont).FontWeight(500).
								TextColor(inboxFactValueColor(p, fact.Tone)).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0).Selectable()
							if fact.Mono {
								valEl.Font("monospace")
							}
							if sub := strings.TrimSpace(fact.SubValue); sub != "" {
								ui.Text(c.Key("sub"), sub).Font("monospace").FontSize(kit.CaptionFont).TextColor(p.Description()).SingleLine().Shrink(0)
							}
							if copyVal := strings.TrimSpace(fact.CopyValue); copyVal != "" {
								kit.IconButton(c.Key("copy"), icons.Copy, i18n.T(c, "assistant_inbox_copy"), 22, false).OnClick(func() {
									c.WriteClipboard(copyVal)
									tasks.finish(c, nil, i18n.T(c, "assistant_inbox_copied"))
								})
							}
						})
					})
				}
			})
		}
	})
}

func renderInboxCollapsibleHeader(c *ui.Context, entry *inboxDetailEntry, secKey, title, countLabel string) bool {
	p, m := theme.Of(c), metricsOf(c)
	if entry.collapsed == nil {
		entry.collapsed = map[string]bool{}
	}
	collapsed := entry.collapsed[secKey]
	chevron := icons.ChevronDown
	toggleLabel := i18n.T(c, "assistant_inbox_collapse")
	if collapsed {
		chevron = icons.ChevronRight
		toggleLabel = i18n.T(c, "assistant_inbox_expand")
	}
	btn := ui.ButtonBase(c.Key("toggle")).Label(title).Cursor(ui.CursorPointer).FocusRingColor(p.Ring).
		FillWidth().MinWidth(0).Padding(m.tight, m.tight).Radius(p.Radius).Gap(m.item).AlignItems(ui.Center)
	if btn.Hovered() {
		btn.Background(p.Hover)
	}
	btn.OnClick(func() {
		entry.collapsed[secKey] = !collapsed
	}).Children(func() {
		ui.Icon(c.Key("chev"), chevron).FontSize(14).TextColor(p.MutedForeground).Shrink(0)
		ui.Text(c.Key("title"), title).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		if countLabel != "" {
			kit.Badge(c.Key("count"), countLabel, kit.Neutral)
		}
		ui.Box(c.Key("spacer")).Grow(1)
		ui.Text(c.Key("action"), toggleLabel).FontSize(kit.CaptionFont).TextColor(p.Description()).SingleLine().Shrink(0)
	})
	return collapsed
}

func renderInboxTriageSection(c *ui.Context, entry *inboxDetailEntry, tasks *taskBoardUI, idx int, section service.TriageDetailSection, narrow bool) {
	p, m := theme.Of(c), metricsOf(c)
	key := section.ID
	if key == "" {
		key = strconv.Itoa(idx)
	}
	title := strings.TrimSpace(section.Title)
	ui.Column(c.Key("sec-" + key)).FillWidth().MinWidth(0).Gap(m.item).Children(func() {
		switch section.Kind {
		case service.TriageDetailSectionMarkdown:
			if title != "" {
				ui.Text(c.Key("title"), title).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).FillWidth().MinWidth(0)
			}
			if md := strings.TrimSpace(section.Markdown); md != "" {
				kit.Markdown(c.Key("md"), md, kit.MarkdownProps{Variant: kit.MarkdownDocument}).FillWidth().MinWidth(0)
			}
		case service.TriageDetailSectionCode:
			if len(section.Frames) > 0 {
				frameCount := 0
				for _, fr := range section.Frames {
					if fr.Folded > 0 {
						frameCount += fr.Folded
					} else {
						frameCount++
					}
				}
				ui.Row(c.Key("stack-head")).FillWidth().MinWidth(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
					ui.Row(c.Key("left")).Grow(1).Shrink(1).MinWidth(0).Gap(m.tight).AlignItems(ui.Center).Children(func() {
						if title != "" {
							ui.Text(c.Key("title"), title).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
						}
						kit.Badge(c.Key("count"), i18n.T(c, "assistant_triage_frames_count", "count", strconv.Itoa(frameCount)), kit.Neutral)
					})
					if copyCode := strings.TrimSpace(section.Code); copyCode != "" {
						copyLabel := i18n.T(c, "assistant_inbox_copy")
						copyBtn := ui.ButtonBase(c.Key("copy-stack")).Label(copyLabel).Cursor(ui.CursorPointer).FocusRingColor(p.Ring).
							Padding(4, 8).Radius(p.Radius).Gap(m.tight).AlignItems(ui.Center).Shrink(0)
						if copyBtn.Hovered() {
							copyBtn.Background(p.Hover)
						}
						copyBtn.OnClick(func() {
							c.WriteClipboard(copyCode)
							tasks.finish(c, nil, i18n.T(c, "assistant_inbox_copied"))
						}).Children(func() {
							ui.Icon(c.Key("icon"), icons.Copy).FontSize(13).TextColor(p.MutedForeground)
							ui.Text(c.Key("text"), copyLabel).FontSize(kit.CaptionFont).TextColor(p.MutedForeground).SingleLine()
						})
					}
				})
				ui.Column(c.Key("frames")).FillWidth().MinWidth(0).Radius(p.RadiusLg).Border(1, p.Border).Background(p.Surface).Clip().Children(func() {
					for i, fr := range section.Frames {
						if fr.Header != "" {
							hdr := ui.Row(c.Key("hdr-" + strconv.Itoa(i))).FillWidth().MinWidth(0).Padding(m.tight+2, m.inset).Background(p.Muted)
							if i > 0 {
								hdr.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
							}
							hdr.Children(func() {
								ui.Text(c.Key("text"), fr.Header).Font("monospace").FontSize(kit.CaptionFont).FontWeight(600).TextColor(p.Foreground).FillWidth().MinWidth(0).Selectable()
							})
						}
						row := ui.Row(c.Key(i)).FillWidth().MinWidth(0).AlignItems(ui.Stretch)
						if i > 0 || fr.Header != "" {
							row.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
						}
						if fr.Culprit {
							row.Background(p.Danger.Alpha(0.06))
						}
						row.Children(func() {
							if fr.Culprit {
								ui.Box(c.Key("accent")).Width(2).Background(p.Danger).Shrink(0)
							}
							ui.Column(c.Key("cell")).Grow(1).Shrink(1).MinWidth(0).Padding(m.tight+2, m.inset).Gap(m.tight).Children(func() {
								if fr.Folded > 0 {
									ui.Text(c.Key("folded"), i18n.T(c, "assistant_triage_folded_frames", "count", strconv.Itoa(fr.Folded))).
										Font("monospace").FontSize(kit.CaptionFont).TextColor(p.Description()).FillWidth().MinWidth(0)
									return
								}
								ui.Row(c.Key("line")).FillWidth().MinWidth(0).Gap(m.inset).AlignItems(ui.Center).Children(func() {
									fnInk := p.MutedForeground
									fnEl := ui.Text(c.Key("fn"), fr.Function).Font("monospace").FontSize(kit.CaptionFont).
										Grow(1).Shrink(1).MinWidth(0).SingleLine().Ellipsis("…").Selectable()
									if fr.InApp || fr.Culprit {
										fnInk = p.Foreground
										fnEl.FontWeight(600)
									}
									fnEl.TextColor(fnInk)
									if fr.Location != "" {
										ui.Text(c.Key("loc"), fr.Location).Font("monospace").FontSize(kit.CaptionFont).
											TextColor(p.Description()).SingleLine().Ellipsis("…").Shrink(1).Selectable()
									}
								})
								if fr.ContextLine != "" {
									ui.Text(c.Key("ctx"), fr.ContextLine).Font("monospace").FontSize(kit.CaptionFont).
										TextColor(p.Description()).FillWidth().MinWidth(0).Selectable()
								}
							})
						})
					}
				})
				return
			}
			if title != "" {
				ui.Text(c.Key("title"), title).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).FillWidth().MinWidth(0)
			}
			if codeText := strings.TrimSpace(section.Code); codeText != "" {
				fence := "```"
				if strings.Contains(codeText, "```") {
					fence = "````"
				}
				md := fence + strings.TrimSpace(section.Language) + "\n" + codeText + "\n" + fence
				kit.Markdown(c.Key("code"), md, kit.MarkdownProps{Variant: kit.MarkdownDocument}).FillWidth().MinWidth(0)
			}
		case service.TriageDetailSectionKV:
			if len(section.Items) == 0 {
				return
			}
			collapsed := false
			if title != "" {
				collapsed = renderInboxCollapsibleHeader(c, entry, key, title, i18n.T(c, "assistant_triage_items_count", "count", strconv.Itoa(len(section.Items))))
			}
			if collapsed {
				return
			}
			cols := 2
			if narrow || len(section.Items) == 1 {
				cols = 1
			}
			ui.Column(c.Key("kv")).FillWidth().MinWidth(0).Radius(p.RadiusLg).Border(1, p.Border).Background(p.Surface).Clip().Children(func() {
				for start := 0; start < len(section.Items); start += cols {
					row := ui.Row(c.Key(start)).FillWidth().MinWidth(0).AlignItems(ui.Stretch)
					if start > 0 {
						row.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
					}
					row.Children(func() {
						for col := 0; col < cols; col++ {
							idxItem := start + col
							cell := ui.Row(c.Key(col)).Grow(1).Basis(0).MinWidth(0).Padding(m.tight+3, m.inset).Gap(m.item).AlignItems(ui.Center)
							if col > 0 {
								cell.BorderWidth(0, 0, 0, 1).BorderColor(p.Border)
							}
							if idxItem >= len(section.Items) {
								continue
							}
							kv := section.Items[idxItem]
							cell.Children(func() {
								ui.Text(c.Key("k"), kv.Key).FontSize(kit.CaptionFont).TextColor(p.MutedForeground).Width(112).Shrink(0).SingleLine().Ellipsis("…")
								valEl := ui.Text(c.Key("v"), kv.Value).FontSize(kit.CaptionFont).TextColor(p.Foreground).Grow(1).Shrink(1).MinWidth(0).SingleLine().Ellipsis("…").Selectable()
								if kv.Mono {
									valEl.Font("monospace")
								}
								if kv.Copy {
									val := kv.Value
									kit.IconButton(c.Key("copy"), icons.Copy, i18n.T(c, "assistant_inbox_copy"), 22, false).OnClick(func() {
										c.WriteClipboard(val)
										tasks.finish(c, nil, i18n.T(c, "assistant_inbox_copied"))
									})
								}
							})
						}
					})
				}
			})
		case service.TriageDetailSectionTimeline:
			if len(section.Events) == 0 {
				return
			}
			collapsed := false
			if title != "" {
				collapsed = renderInboxCollapsibleHeader(c, entry, key, title, i18n.T(c, "assistant_triage_items_count", "count", strconv.Itoa(len(section.Events))))
			}
			if collapsed {
				return
			}
			ui.Column(c.Key("timeline")).FillWidth().MinWidth(0).Radius(p.RadiusLg).Border(1, p.Border).Background(p.Surface).Clip().Children(func() {
				for i, ev := range section.Events {
					row := ui.Row(c.Key(i)).FillWidth().MinWidth(0).Padding(m.item, m.inset).Gap(m.item).AlignItems(ui.Start)
					if i > 0 {
						row.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
					}
					row.Children(func() {
						ui.Box(c.Key("dot")).Size(8, 8).Radius(4).Margin(5, 0, 0, 0).Background(inboxDetailToneColor(p, ev.Tone)).Shrink(0)
						ui.Column(c.Key("ev-body")).Grow(1).Shrink(1).MinWidth(0).Gap(m.tight).Children(func() {
							ui.Row(c.Key("head")).FillWidth().MinWidth(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
								ui.Row(c.Key("left")).Grow(1).Shrink(1).MinWidth(0).Gap(m.tight).AlignItems(ui.Center).Wrap().Children(func() {
									if ev.Title != "" {
										ui.Text(c.Key("title"), ev.Title).FontSize(kit.CaptionFont).FontWeight(500).TextColor(p.Foreground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
									}
									if ev.Author != "" {
										ui.Text(c.Key("author"), ev.Author).FontSize(kit.CaptionFont).FontWeight(500).TextColor(p.Foreground).SingleLine().Shrink(0)
									}
									if ev.Kind != "" {
										kit.Badge(c.Key("kind"), ev.Kind, inboxDetailTone(ev.Tone))
									}
									if ev.Folded > 1 {
										kit.Badge(c.Key("folded"), i18n.T(c, "assistant_triage_folded_events", "count", strconv.Itoa(ev.Folded)), kit.Neutral)
									}
								})
								if ev.Time != "" {
									ui.Text(c.Key("time"), ev.Time).Font("monospace").FontSize(kit.CaptionFont).TextColor(p.Description()).SingleLine().Shrink(0)
								}
							})
							if body := strings.TrimSpace(ev.Body); body != "" {
								ui.Text(c.Key("body"), body).FontSize(kit.CaptionFont).LineHeight(1.5).TextColor(p.Foreground).FillWidth().MinWidth(0).Selectable()
							}
						})
					})
				}
			})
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

func renderInboxIssueToolbarActions(c *ui.Context, s screen, a screenActions, st *projectTriageUIState, tasks *taskBoardUI, item service.TriageItem) {
	locked := !s.CanWrite || st.busyID != 0
	link := safeExternalLink(item.Ref.URL)
	ui.Row(c.Key("issue-actions")).Shrink(0).Gap(metricsOf(c).tight).AlignItems(ui.Center).Children(func() {
		switch item.Status {
		case service.TriageOpen:
			if a.PromoteTriageItem != nil {
				kit.IconButton(c.Key("promote"), icons.Plus, i18n.T(c, "assistant_triage_create_task"), inboxControl(c), false).
					Disabled(locked).OnClick(func() { triggerPromoteTriage(c, a, st, tasks, item) })
			}
			if lead := projectLeadName(c, s, item.Project); lead != "" && a.HandoffTriageItem != nil {
				kit.IconButton(c.Key("handoff"), iconSend, i18n.T(c, "assistant_triage_handoff"), inboxControl(c), false).
					Disabled(locked).OnClick(func() { triggerHandoffTriage(c, a, st, tasks, item, lead) })
			}
			if a.DismissTriageItem != nil {
				kit.IconButton(c.Key("dismiss"), icons.CircleX, i18n.T(c, "assistant_triage_dismiss"), inboxControl(c), false).
					Disabled(locked).OnClick(func() { triggerDismissTriage(c, a, st, tasks, item) })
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
			kit.IconButton(c.Key("link"), iconExternal, i18n.T(c, "assistant_triage_open_link"), inboxControl(c), false).
				OnClick(func() { c.OpenURL(item.Ref.URL) })
		}
	})
}

const inboxSkeletonFade = 1600 * time.Millisecond

func inboxSkeletonBar(c *ui.Context, key any, width, height float32, secondary bool) ui.Element {
	p := theme.Of(c)
	color := p.Active
	if secondary {
		color = color.Alpha(0.55)
	}
	el := ui.Box(c.Key(key)).Height(height).Shrink(0).Unselectable()
	if width > 0 {
		el.Width(width)
	} else {
		el.FillWidth()
	}
	radius := min(height/2, p.Radius)
	reduceMotion := c.Preferences().ReduceMotion
	return el.Draw(func(pt *ui.Painter, r ui.Rect) {
		if reduceMotion {
			pt.Fill(r, color, radius)
			return
		}
		pt.AnimationFrameRate(30)
		t := float32(pt.Now().UnixMilli()%inboxSkeletonFade.Milliseconds()) / float32(inboxSkeletonFade.Milliseconds())
		pt.Fill(r, color.Alpha(1-0.48*ui.Bounce(ui.EaseInOut)(t)), radius)
	})
}

func renderInboxIssueSkeleton(c *ui.Context, narrow bool) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key("detail-skeleton")).FillWidth().MinWidth(0).Gap(m.section).Children(func() {
		// 1. Key-metric strip skeleton card.
		cols := 4
		if narrow {
			cols = 2
		}
		ui.Column(c.Key("sk-facts")).FillWidth().MinWidth(0).Radius(p.RadiusLg).Border(1, p.Border).Background(p.Surface).Clip().Children(func() {
			ui.Row(c.Key("row")).FillWidth().MinWidth(0).AlignItems(ui.Stretch).Children(func() {
				for col := 0; col < cols; col++ {
					cell := ui.Column(c.Key(col)).Grow(1).Basis(0).MinWidth(0).Padding(m.item+m.hair, m.inset).Gap(m.tight + 2)
					if col > 0 {
						cell.BorderWidth(0, 0, 0, 1).BorderColor(p.Border)
					}
					cell.Children(func() {
						inboxSkeletonBar(c, "lbl", 52, 10, true)
						inboxSkeletonBar(c, "val", 92, 13, false)
					})
				}
			})
		})

		// 2. Primary section (stack trace / body) skeleton card.
		ui.Column(c.Key("sk-stack")).FillWidth().MinWidth(0).Gap(m.item).Children(func() {
			inboxSkeletonBar(c, "head", 96, 14, false)
			ui.Column(c.Key("card")).FillWidth().MinWidth(0).Radius(p.RadiusLg).Border(1, p.Border).Background(p.Surface).Clip().Children(func() {
				widths := [][2]float32{{180, 120}, {150, 96}, {210, 110}, {140, 84}}
				for i, pair := range widths {
					row := ui.Row(c.Key(i)).FillWidth().MinWidth(0).Padding(m.item, m.inset).Gap(m.inset).AlignItems(ui.Center)
					if i > 0 {
						row.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
					}
					row.Children(func() {
						inboxSkeletonBar(c, "l", pair[0], 12, i > 0)
						ui.Box(c.Key("sp")).Grow(1)
						inboxSkeletonBar(c, "r", pair[1], 11, true)
					})
				}
			})
		})

		// 3. Context 2-column grid skeleton card.
		ui.Column(c.Key("sk-kv")).FillWidth().MinWidth(0).Gap(m.item).Children(func() {
			inboxSkeletonBar(c, "head", 116, 14, false)
			kvCols := 2
			if narrow {
				kvCols = 1
			}
			ui.Column(c.Key("card")).FillWidth().MinWidth(0).Radius(p.RadiusLg).Border(1, p.Border).Background(p.Surface).Clip().Children(func() {
				for r := 0; r < 3; r++ {
					row := ui.Row(c.Key(r)).FillWidth().MinWidth(0).AlignItems(ui.Stretch)
					if r > 0 {
						row.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
					}
					row.Children(func() {
						for col := 0; col < kvCols; col++ {
							cell := ui.Row(c.Key(col)).Grow(1).Basis(0).MinWidth(0).Padding(m.item, m.inset).Gap(m.inset).AlignItems(ui.Center)
							if col > 0 {
								cell.BorderWidth(0, 0, 0, 1).BorderColor(p.Border)
							}
							cell.Children(func() {
								inboxSkeletonBar(c, "k", 68, 11, true)
								inboxSkeletonBar(c, "v", 112, 12, false)
							})
						}
					})
				}
			})
		})
	})
}

func renderInboxIssueDetail(c *ui.Context, s screen, a screenActions, st *projectTriageUIState, tasks *taskBoardUI, item service.TriageItem, narrow bool) {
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
	if entry.loading && !entry.loaded {
		renderInboxIssueSkeleton(c, narrow)
		return
	}

	detail := service.FallbackTriageDetail(item)
	if entry.loaded {
		detail = entry.detail
	}

	seenLabel := make(map[string]bool, len(item.Labels)+1)
	for _, label := range item.Labels {
		if text := strings.ToLower(strings.TrimSpace(label)); text != "" {
			seenLabel[text] = true
		}
	}
	if ci := strings.ToLower(strings.TrimSpace(item.CIState)); ci != "" {
		seenLabel[ci] = true
	}
	var stripFacts []service.TriageDetailFact
	for _, fact := range detail.Facts {
		val := strings.TrimSpace(fact.Value)
		if val == "" {
			continue
		}
		lowerLbl := strings.ToLower(strings.TrimSpace(fact.Label))
		if (lowerLbl == "level" || lowerLbl == "platform" || lowerLbl == "ci") && seenLabel[strings.ToLower(val)] {
			continue
		}
		stripFacts = append(stripFacts, fact)
	}
	renderInboxFactsStrip(c, tasks, stripFacts, narrow)

	if entry.warning != "" {
		msg := i18n.T(c, "assistant_triage_detail_partial") + " · " + entry.warning
		kit.Alert(c, "detail-warning", kit.Caution, msg, func() {
			if a.ReadTriageDetail != nil {
				kit.Secondary(c.Key("retry"), i18n.T(c, "assistant_triage_detail_retry")).Disabled(entry.loading).OnClick(func() {
					requestDetail(true)
				})
			}
		})
	}
	if md := strings.TrimSpace(detail.BodyMarkdown); md != "" {
		kit.Markdown(c.Key("body-md"), md, kit.MarkdownProps{Variant: kit.MarkdownDocument}).FillWidth().MinWidth(0)
	}
	for i, sec := range detail.Sections {
		renderInboxTriageSection(c, entry, tasks, i, sec, narrow)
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
