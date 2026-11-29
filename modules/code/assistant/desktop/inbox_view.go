package desktop

import (
	"errors"
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

type inboxFilterState struct {
	kind    service.InboxKind
	project string // "" or boardAllProjects means all projects
}

type inboxFilterUIKey struct{}

func inboxRowKey(row inboxRow) string {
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
	kinds := []service.InboxKind{"", service.InboxDecision, service.InboxReview, service.InboxBlocked, service.InboxBrief, service.InboxApproval}
	labels := make([]string, len(kinds))
	for i, kind := range kinds {
		labels[i] = i18n.T(c, "assistant_inbox_filter_all")
		if kind != "" {
			labels[i] = inboxKindLabel(c, kind)
		}
	}
	selected := max(0, slices.Index(kinds, filter.kind))
	seg := kit.Segmented(c, "inbox-tabs", &selected, labels, kit.SegmentedProps{}).Shrink(0)
	if seg.Changed() && selected < len(kinds) {
		filter.kind = kinds[selected]
	}
}

func normalizeInboxProjectFilter(filter *inboxFilterState, s screen) {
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
func renderInboxHeader(c *ui.Context, s screen) {
	filter := inboxFilterOf(c)
	normalizeInboxProjectFilter(filter, s)
	if len(s.AvailableProjects) < 2 {
		return
	}
	rows := append([]projectRow{{Key: boardAllProjects}}, s.AvailableProjects...)
	headerProjectPicker(c, "assistant-inbox-project", rows, filter.project, func(key string) { filter.project = key })
}

func renderInboxView(c *ui.Context, s screen, a screenActions) {
	m := metricsOf(c)
	root := ui.Column(c.Key("inbox-view")).FillWidth().Grow(1).Basis(0).MinHeight(0).MinWidth(0)
	filter := inboxFilterOf(c)
	normalizeInboxProjectFilter(filter, s)

	var filtered []inboxRow
	for _, row := range s.Inbox {
		if filter.project != "" && filter.project != boardAllProjects && row.Project.String() != filter.project {
			continue
		}
		if filter.kind != "" && row.Kind != filter.kind {
			continue
		}
		filtered = append(filtered, row)
	}

	root.Children(func() {

		if len(filtered) == 0 {
			ui.Column(c.Key("empty")).FillWidth().Grow(1).Justify(ui.Center).Padding(m.pane).Children(func() {
				kit.Result(c, kit.ResultProps{
					Icon:     icons.Inbox,
					Title:    i18n.T(c, "assistant_inbox_empty"),
					SubTitle: i18n.T(c, "assistant_inbox_empty_hint"),
				})
			})
			return
		}

		ui.Scroll(c.Key("list")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			ui.Column(c.Key("inner")).FillWidth().Padding(m.inset).AlignItems(ui.Center).Children(func() {
				ui.Column(c.Key("col")).FillWidth().MaxWidth(c.Theme().Space(220)).Gap(m.section).Children(func() {
					for _, day := range groupByDay(c, filtered, func(r inboxRow) int64 { return r.CreatedAt }) {
						day := day
						ui.Column(c.Key(day.key)).FillWidth().Children(func() {
							kit.ListHeading(c, day.label)
							kit.ListGroup(c, "rows", func() {
								for _, i := range day.rows {
									renderInboxListRow(c, s, a, filtered[i])
								}
							})
						})
					}
				})
			})
		})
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
	if row.remote() {
		// Another host's item is handled there: opening it switches hosts.
		props.Open = nil
		if a.OpenInboxOn != nil {
			props.Open = func() { a.OpenInboxOn(row.Node) }
		}
		kit.ListRow(c, fmt.Sprintf("%s-%s", row.Node, inboxRowKey(row)), props)
		return
	}
	if !row.LiveApproval && a.ResolveInbox != nil {
		locked := !s.CanWrite
		props.Actions = []kit.ListRowAction{
			{Icon: icons.Check, Label: i18n.T(c, "assistant_inbox_resolve"), Disabled: locked, Run: func() { a.ResolveInbox(row.ID, service.InboxResolved) }},
			{Icon: iconX, Label: i18n.T(c, "assistant_inbox_dismiss"), Disabled: locked, Run: func() { a.ResolveInbox(row.ID, service.InboxDismissed) }},
		}
	}
	if row.Kind == service.InboxDecision && len(row.Options) > 0 {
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
