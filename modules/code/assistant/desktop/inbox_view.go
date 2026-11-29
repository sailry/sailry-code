package desktop

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type inboxTab string

const (
	inboxAll      inboxTab = ""
	inboxPending  inboxTab = "pending"
	inboxIssues   inboxTab = "issues"
	inboxReports  inboxTab = "reports"
	inboxProgress inboxTab = "progress"
)

type activityFocus struct {
	seq     uint64
	project string
	kind    inboxTab
}

func (p *workbench) focusActivity(project protocol.ProjectID, kind inboxTab) {
	filter := boardAllProjects
	if project != (protocol.ProjectID{}) {
		filter = project.String()
	}
	p.activityProject = filter
	p.activityFocus = activityFocus{seq: p.activityFocus.seq + 1, project: filter, kind: kind}
	p.invalidate()
}

type inboxFilterState struct {
	focusSeq uint64
	kind     inboxTab
	project  string // "" or boardAllProjects means all projects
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

// renderInboxTitle is the Shell header's title: the kind tabs alone, as a
// segmented control; the navigation already names the page and its count.
func renderInboxTitle(c *ui.Context, s screen) {
	filter := inboxFilterOf(c)
	normalizeInboxProjectFilter(filter, s)
	kinds := []inboxTab{inboxAll, inboxPending, inboxIssues, inboxReports, inboxProgress}
	labels := []string{i18n.T(c, "assistant_inbox_filter_all"), i18n.T(c, "assistant_inbox_filter_pending"), i18n.T(c, "assistant_issues"), i18n.T(c, "assistant_reports"), i18n.T(c, "assistant_contact_progress")}
	selected := max(0, slices.Index(kinds, filter.kind))
	seg := kit.Segmented(c, "inbox-tabs", &selected, labels, kit.SegmentedProps{}).Shrink(0)
	if seg.Changed() && selected >= 0 && selected < len(kinds) {
		filter.kind = kinds[selected]
	}
}

func normalizeInboxProjectFilter(filter *inboxFilterState, s screen) {
	if target := s.ActivityFocus; target.seq != 0 && target.seq != filter.focusSeq {
		filter.focusSeq, filter.project, filter.kind = target.seq, target.project, target.kind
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

// renderInboxHeader fills the Shell header's trailing slot with the
// project filter.
func renderInboxHeader(c *ui.Context, s screen, a screenActions) {
	filter := inboxFilterOf(c)
	normalizeInboxProjectFilter(filter, s)
	ui.Row(c.Key("inbox-controls")).Shrink(0).AlignItems(ui.Center).Gap(metricsOf(c).item).Children(func() {
		if filter.kind == inboxIssues {
			s.Project = filter.project
			renderTriageHeader(c, s, a)
		}
		if len(s.AvailableProjects) > 0 {
			rows := append([]projectRow{{Key: boardAllProjects}}, s.AvailableProjects...)
			headerProjectPicker(c, "assistant-inbox-project", rows, filter.project, func(key string) {
				filter.project = key
				if a.FilterActivityProject != nil {
					a.FilterActivityProject(key)
				}
			})
		}
		if a.OpenDigestDialog != nil {
			kit.IconButton(c.Key("daily-report-settings"), icons.Settings2, i18n.T(c, "assistant_digest_settings"), metricsOf(c).control, false).OnClick(a.OpenDigestDialog)
		}
	})
}

func renderInboxView(c *ui.Context, s screen, a screenActions) {
	filter := inboxFilterOf(c)
	normalizeInboxProjectFilter(filter, s)
	renderWorkFeed(c, s, a, filter.kind, filter.project, false)
}

type workFeedEntry struct {
	at      int64
	project string
	kind    inboxTab
	index   int
	inbox   bool
	receipt *inboxRow
}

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
			kind := inboxPending
			if row.Kind == service.InboxBrief {
				host := row.Node
				if host == (protocol.NodeID{}) {
					host = s.Host
				}
				if report, exists := briefs[reportReference{host, row.Project, row.Report}]; exists && entries[report].receipt == nil {
					entries[report].receipt = row
					continue
				}
				kind = inboxReports
			}
			entries = append(entries, workFeedEntry{at: row.CreatedAt, project: row.Project.String(), kind: kind, index: i, inbox: true})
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

type workFeedGroup struct {
	day, label string
	part       int
	rows       []workFeedEntry
}

type workFeedLayout struct {
	first  *workFeedEntry
	groups []workFeedGroup
	list   ui.ListState
}

func (f *workFeedLayout) update(c *ui.Context, s screen, tab inboxTab, project string, closed bool) {
	var first *workFeedEntry
	if len(s.Feed) > 0 {
		first = &s.Feed[0]
	}
	if first == f.first {
		return
	}
	f.first, f.groups = first, nil
	var visible []workFeedEntry
	for _, entry := range s.Feed {
		pendingIssue := tab == inboxPending && entry.kind == inboxIssues && s.ProjectTriage[entry.index].Status == service.TriageOpen
		if (tab != inboxAll && tab != entry.kind && !pendingIssue) || (project != "" && project != boardAllProjects && project != entry.project) {
			continue
		}
		if entry.kind == inboxIssues && s.ProjectTriage[entry.index].Status != service.TriageOpen && (tab != inboxIssues || !closed) {
			continue
		}
		visible = append(visible, entry)
	}
	// A busy day can contain hundreds of records. Bound the work for one
	// virtual list item while retaining the day heading above its records.
	const rowsPerGroup = 16
	for _, day := range groupByDay(c, visible, func(row workFeedEntry) int64 { return row.at }) {
		for start := 0; start < len(day.rows); start += rowsPerGroup {
			begin := day.rows[start]
			end := begin + min(rowsPerGroup, len(day.rows)-start)
			g := workFeedGroup{day: day.key, part: start, rows: visible[begin:end]}
			if start == 0 {
				g.label = day.label
			}
			f.groups = append(f.groups, g)
		}
	}
}

func renderWorkFeed(c *ui.Context, s screen, a screenActions, tab inboxTab, project string, activity bool) {
	m := metricsOf(c)
	s.Project = project
	triage := projectTriageUIOf(c)
	triage.syncHost(s.Host)
	triage.sync(triageTargetProject(s), s.PageLifetime)
	tasks := taskUIOf(c)
	reports := ui.Local(c.Root(), projectReportsUIKey{}, func() projectReportsUIState {
		return projectReportsUIState{expanded: make(map[reportReference]bool)}
	})
	year, month, day := time.Now().Date()
	filterKey := struct {
		tab             inboxTab
		project, locale string
		closed          bool
		year, day       int
		month           time.Month
	}{tab, project, c.Locale(), triage.showClosed, year, day, month}
	body := ui.Column(c.Key(filterKey)).Fill().MinHeight(0)
	layout := ui.Local(body, "feed", func() workFeedLayout { return workFeedLayout{} })
	layout.update(c, s, tab, project, triage.showClosed)
	body.Children(func() {
		if len(layout.groups) == 0 {
			title := "assistant_inbox_empty"
			if activity {
				title = "assistant_project_activity_empty"
			}
			ui.Column(c.Key("empty")).Fill().Center().Padding(m.pane).Children(func() {
				kit.Result(c, kit.ResultProps{Icon: icons.Inbox, Title: i18n.T(c, title)})
			})
			return
		}
		renderGroup := func(i int) {
			group := layout.groups[i]
			ui.Column(c.Key(struct {
				day  string
				part int
			}{group.day, group.part})).FillWidth().Children(func() {
				if group.label != "" {
					kit.ListHeading(c, group.label)
				}
				kit.ListGroup(c, "rows", func() {
					for _, entry := range group.rows {
						switch {
						case entry.inbox:
							renderInboxListRow(c, s, a, s.Inbox[entry.index])
						case entry.kind == inboxIssues:
							renderTriageListRow(c, s, a, triage, tasks, s.ProjectTriage[entry.index])
						case entry.kind == inboxReports:
							report := s.ProjectReports[entry.index]
							key := reportReference{s.Host, report.Project, report.ID}
							open := reports.expanded[key]
							renderProjectReportRow(c, s, a, report, entry.receipt, open, func() { reports.expanded[key] = !open })
						default:
							event := s.ProjectActivity.Timeline[entry.index]
							kit.ListRow(c, fmt.Sprintf("event-%d-%d", event.Item.ID, event.Record.Revision), kit.ListRowProps{
								Title: event.Item.Title, Description: taskRecordTitle(c, event.Record, s),
								Meta: clockStamp(event.Record.At), Leading: func() { renderTaskRecordNode(c, event.Record, s, m.mark) },
								Open: func() {
									if a.OpenTaskByID != nil {
										a.OpenTaskByID(event.Item.ID)
									}
								},
							})
						}
					}
				})
			})
		}
		container := func(rows func()) {
			ui.Column(c.Key("inner")).FillWidth().Padding(m.inset).AlignItems(ui.Center).Children(func() {
				ui.Column(c.Key("rows")).FillWidth().MaxWidth(c.Theme().Space(220)).Gap(m.section).Children(rows)
			})
		}
		if len(layout.groups) == 1 {
			ui.Scroll(c.Key("work-feed")).Fill().MinHeight(0).Children(func() {
				container(func() { renderGroup(0) })
			})
			return
		}
		ui.List(c.Key("work-feed"), &layout.list, len(layout.groups), func(i int) {
			container(func() { renderGroup(i) })
		}).Fill().MinHeight(0)
	})
}

// renderInboxListRow is one inbox item: its kind's mark, the title with
// project and task tags and the time, the body under it, a decision's
// options below, and Handled / Dismiss on hover.
func renderInboxListRow(c *ui.Context, s screen, a screenActions, row inboxRow) {
	p, m := theme.Of(c), metricsOf(c)
	var tags []string
	if row.ProjectName != "" {
		tags = append(tags, row.ProjectName)
	}
	if row.Item != 0 {
		tags = append(tags, itemNumber(row.Item))
	}
	if s.multiHost() {
		host := row.Host
		if !row.remote() {
			host = s.hostTag(s.Host)
		}
		if host != "" {
			tags = append(tags, host)
		}
	}
	body := row.Body
	if row.LiveApproval && body == "" {
		body = i18n.T(c, "assistant_activity_approval")
	}
	open := func() {
		if a.OpenInboxItem != nil {
			a.OpenInboxItem(row)
		}
	}
	props := kit.ListRowProps{
		Title: row.Title, Tags: tags, Description: body, Open: open,
		Leading: func() { kindMark(c, inboxKindIcon(row.Kind), inboxKindTone(p, row.Kind)) },
	}
	if row.CreatedAt > 0 {
		props.Meta = clockStamp(row.CreatedAt)
	}
	if row.Proposal != "" {
		if a.OpenInboxItem != nil {
			props.Actions = []kit.ListRowAction{{Icon: icons.Check, Label: i18n.T(c, "assistant_contact_review"), Run: open}}
		}
		kit.ListRow(c, fmt.Sprintf("%s-%s", row.Node, inboxRowKey(row)), props)
		return
	}
	if row.remote() {
		// Another host's item is handled there: opening it switches hosts.
		props.Open = nil
		if a.OpenInboxOn != nil {
			props.Open = func() { a.OpenInboxOn(row.Node) }
		}
		kit.ListRow(c, fmt.Sprintf("%s-%s", row.Node, inboxRowKey(row)), props)
		return
	}
	if !row.LiveApproval {
		props.Actions = inboxResolutionActions(c, s, a, row.ID)
	}
	if row.FlowTask != nil {
		props.Below = func() { renderFlowSteps(c, *row.FlowTask, s, a.taskActions) }
	} else if row.Kind == service.InboxDecision && len(row.Options) > 0 {
		tasks := taskUIOf(c)
		unavailableMsg := i18n.T(c, "assistant_inbox_decision_unavailable")
		props.Below = func() {
			ui.Row(c.Key("options")).Wrap().Gap(m.item).AlignItems(ui.Center).Children(func() {
				for optIdx, opt := range row.Options {
					opt := opt
					ctxReply := formatDecisionOptionContext(c, row.Title, opt)
					kit.Secondary(c.Key(optIdx), opt).Disabled(!s.CanWrite || a.ReplyInboxOption == nil).OnClick(func() {
						a.ReplyInboxOption(row, opt, ctxReply, func(err error) {
							switch {
							case err == nil:
							case errors.Is(err, errInboxDecisionUnavailable):
								tasks.finish(c, errors.New(unavailableMsg), "")
							default:
								tasks.finish(c, err, "")
							}
						})
					})
				}
			})
		}
	}
	kit.ListRow(c, inboxRowKey(row), props)
}

func inboxResolutionActions(c *ui.Context, s screen, a screenActions, id uint64) []kit.ListRowAction {
	if a.ResolveInbox == nil || id == 0 {
		return nil
	}
	return []kit.ListRowAction{
		{Icon: icons.Check, Label: i18n.T(c, "assistant_inbox_resolve"), Disabled: !s.CanWrite, Run: func() { a.ResolveInbox(id, service.InboxResolved) }},
		{Icon: iconX, Label: i18n.T(c, "assistant_inbox_dismiss"), Disabled: !s.CanWrite, Run: func() { a.ResolveInbox(id, service.InboxDismissed) }},
	}
}
