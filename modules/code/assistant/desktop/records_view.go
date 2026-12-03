package desktop

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type recordKind int

const (
	recordKindTask recordKind = iota
	recordKindReport
	recordKindApproval
	recordKindFeedback
)

type recordTimeRange int

const (
	recordTimeAll recordTimeRange = iota
	recordTimeToday
	recordTimeWeek
	recordTimeMonth
)

type recordStatusFilter int

const (
	recordStatusAll recordStatusFilter = iota
	recordStatusWaiting
	recordStatusRunning
	recordStatusAbnormal
	recordStatusDone
	recordStatusCancelled
)

type recordEntry struct {
	Key          string
	Kind         recordKind
	At           int64
	Title        string
	Subtitle     string
	ContactKey   string
	Contact      string
	Internal     bool
	InternalKind string
	InternalNote string
	Item         *service.Item
	Report       *service.Report
	Approval     *service.InboxItem
	Feedback     *service.TriageItem
	// Blocked marks a task held up by an open approval, decision or blocker.
	Blocked bool
}

type recordsViewState struct {
	timeRange    recordTimeRange
	showInternal bool
	search       string
}

var recordsNavIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M3 12a9 9 0 1 0 3-6.7L3 8"/><path d="M3 3v5h5"/><path d="M12 7v5l3 2"/></svg>`))

func (p *workbench) recordsTitle(c *ui.Context) string {
	if p.recordsFeedbackProject != (protocol.ProjectID{}) {
		title := i18n.T(c, "assistant_records_type_feedback")
		if name := p.projectNameFor(p.recordsFeedbackProject); name != "" {
			return name + " · " + title
		}
		return title
	}
	return i18n.T(c, "assistant_records_title")
}

func (p *workbench) renderRecordsTitle(c *ui.Context) {
	pal := theme.Of(c)
	ui.Text(c.Key("records-title"), p.recordsTitle(c)).FontSize(14).FontWeight(500).TextColor(pal.Foreground).SingleLine()
}

// renderRecordsHeader offers the page's cleanup: finished tasks, handled
// approvals and old reports are history the owner can let go of. Tasks still
// under way are cancelled, never deleted.
func renderRecordsHeader(c *ui.Context, p *workbench, _ screenActions) {
	if p.recordsFeedbackProject != (protocol.ProjectID{}) {
		return
	}
	finished, handled, oldReports := p.recordCleanupSets()
	label := i18n.T(c, "assistant_records_cleanup")
	empty := len(finished)+len(handled)+oldReports == 0
	kit.MenuButton(c.Key("records-cleanup"), "assistant-records-cleanup", func(b ui.Element) {
		kit.IconLook(c, b.Disabled(!p.projection.CanWrite || empty), icons.Trash, label, "", 28, false)
	}, func(m *kit.Menu) {
		if len(finished) > 0 && m.Item(i18n.T(c, "assistant_records_cleanup_finished", "count", len(finished))).Danger().Chosen() {
			p.deleteTaskRecords(c, finished)
		}
		if len(handled) > 0 && m.Item(i18n.T(c, "assistant_records_cleanup_handled", "count", len(handled))).Danger().Chosen() {
			p.deleteInboxRecords(c, handled, true)
		}
		if oldReports > 0 && m.Item(i18n.T(c, "assistant_records_cleanup_reports", "count", oldReports)).Danger().Chosen() {
			p.pruneReports(c)
		}
	}, kit.MenuOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd})
}

// deleteInboxRecords removes approval records for good in a single profile-scoped
// call and closes their open tabs.
func (p *workbench) deleteInboxRecords(c *ui.Context, items []service.InboxItem, handledOnly bool) {
	if !p.projection.CanWrite || len(items) == 0 {
		return
	}
	var ids []uint64
	for _, it := range items {
		if it.ID != 0 {
			ids = append(ids, it.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	p.runRecordCleanup(c, "inbox_delete", map[string]any{"ids": ids, "handled_only": handledOnly}, func(store *service.Store) (int, error) {
		removed, err := store.DeleteInboxItems(ids, handledOnly)
		return len(removed), err
	})
}

func (p *workbench) renderRecordsView(c *ui.Context, a screenActions) {
	pal := theme.Of(c)
	root := ui.Row(c.Key("records-page")).Fill().MinHeight(0).AlignItems(ui.Stretch)
	st := ui.Local(root, "state", func() recordsViewState { return recordsViewState{} })

	entries := p.collectRecordEntries(c, st)

	root.Children(func() {
		// Main scrollable list column (.rmain), its content capped and centered.
		ui.Scroll(c.Key("main-scroll")).Grow(1).Shrink(1).MinWidth(0).FillHeight().MinHeight(0).AlignItems(ui.Center).Children(func() {
			ui.Column(c.Key("rmain")).FillWidth().MaxWidth(recordsMaxWidth).Padding(24, 32, 32, 32).Gap(18).Children(func() {
				// Page header (.rhead)
				ui.Row(c.Key("rhead")).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
					ui.Column(c.Key("titles")).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c.Key("h1"), p.recordsTitle(c)).FontSize(20).FontWeight(600).TextColor(pal.Foreground).SingleLine()
						if p.recordsFeedbackProject == (protocol.ProjectID{}) {
							ui.Text(c.Key("sub"), i18n.T(c, "assistant_records_subtitle")).FontSize(14).TextColor(pal.MutedForeground).FillWidth()
						}
					})
				})

				ui.Row(c.Key("filters")).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					if p.recordsFeedbackProject == (protocol.ProjectID{}) {
						p.renderRecordsContactFilter(c)
						p.renderRecordsStatusFilter(c)
					}
					timeValue := fmt.Sprint(int(st.timeRange))
					var timeOptions []kit.SelectOption
					for _, tr := range []recordTimeRange{recordTimeAll, recordTimeToday, recordTimeWeek, recordTimeMonth} {
						timeOptions = append(timeOptions, kit.SelectOption{Value: fmt.Sprint(int(tr)), Label: recordTimeLabel(c, tr)})
					}
					field, changed := kit.SelectField(c.Key("time-filter"), "records-time", &timeValue, kit.SelectProps{Label: recordTimeLabel(c, recordTimeAll), Options: timeOptions})
					field.Width(140)
					if changed {
						fmt.Sscan(timeValue, (*int)(&st.timeRange))
					}
					ui.TextInput(c.Key("search"), &st.search).Label(i18n.T(c, "assistant_records_search")).
						Placeholder(i18n.T(c, "assistant_records_search")).Width(220)
					if p.recordsFeedbackProject != (protocol.ProjectID{}) {
						return
					}
					ui.Spacer(c)
					ui.Row(c.Key("internal")).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Switch(c.Key("internal-toggle"), &st.showInternal).Label(i18n.T(c, "assistant_records_show_internal"))
						ui.Text(c.Key("internal-label"), i18n.T(c, "assistant_records_show_internal")).FontSize(14).TextColor(pal.MutedForeground).SingleLine()
					})
				})

				// Day-grouped bordered list cards (.rday + .list)
				if len(entries) == 0 {
					ui.Column(c.Key("empty")).FillWidth().PaddingY(48).Center().Gap(8).
						Radius(12).Border(1, pal.Border).Background(recordsListFill(pal)).Children(func() {
						ui.Icon(c, recordsNavIcon).FontSize(22).TextColor(pal.MutedForeground)
						ui.Text(c, i18n.T(c, "assistant_records_empty")).FontSize(14).TextColor(pal.MutedForeground)
					})
				} else {
					type dayGroup struct {
						label   string
						entries []recordEntry
					}
					var groups []dayGroup
					for _, e := range entries {
						day := recordDayLabel(c, e.At)
						if len(groups) == 0 || groups[len(groups)-1].label != day {
							groups = append(groups, dayGroup{label: day})
						}
						groups[len(groups)-1].entries = append(groups[len(groups)-1].entries, e)
					}
					ui.Column(c.Key("days")).FillWidth().Gap(18).Children(func() {
						for _, g := range groups {
							group := g
							ui.Column(c.Key("day-" + group.label)).FillWidth().Gap(8).Children(func() {
								ui.Text(c.Key("label"), group.label).FontSize(14).TextColor(pal.MutedForeground).Padding(0, 4, 0, 4)
								ui.Column(c.Key("list")).FillWidth().Radius(12).Border(1, pal.Border).Background(recordsListFill(pal)).Clip().Children(func() {
									for i, entry := range group.entries {
										e := entry
										last := i == len(group.entries)-1
										isSelected := p.recordTabs[e.Key]
										row := ui.ButtonBase(c.Key(e.Key)).FillWidth().Padding(10, 14, 10, 14).Gap(12).
											AlignItems(ui.Center).Cursor(ui.CursorPointer).
											OnClick(func() { p.openRecordPanel(e, a) })
										if e.Kind == recordKindTask && e.Item != nil && !e.Internal {
											item := *e.Item
											row.ContextMenu(func(m *ui.Menu) {
												p.taskMenu(c, m, item, nil)
												if item.Finished() && p.projection.CanWrite {
													m.Separator()
													if m.Item(i18n.T(c, "assistant_records_delete")).Danger().Chosen() {
														p.deleteTaskRecords(c, []service.Item{item})
													}
												}
											})
										}
										if e.Kind == recordKindApproval && e.Approval != nil && e.Approval.ID != 0 && p.projection.CanWrite {
											ap := *e.Approval
											row.ContextMenu(func(m *ui.Menu) {
												if m.Item(i18n.T(c, "assistant_records_delete")).Danger().Chosen() {
													p.deleteInboxRecords(c, []service.InboxItem{ap}, false)
												}
											})
										}
										if e.Kind == recordKindFeedback && e.Feedback != nil {
											fb := *e.Feedback
											row.ContextMenu(func(m *ui.Menu) {
												p.feedbackContextMenu(c, m, fb, false)
											})
										}
										if !last {
											row.BorderWidth(0, 0, 1, 0).BorderColor(pal.Border)
										}
										if isSelected {
											row.Background(pal.Hover)
										} else if row.Hovered() {
											row.Background(pal.Hover.Alpha(0.55))
										}
										row.Children(func() {
											p.renderRecordRow(c, e)
										})
									}
								})
							})
						}
					})
				}

			})
		})

	})
}

func (p *workbench) renderRecordRow(c *ui.Context, e recordEntry) {
	pal := theme.Of(c)

	// The kind is a neutral glyph on a faint tile; color is left to the status.
	ui.Box(c.Key("kind-ic")).Size(22, 22).Radius(6).Background(pal.Foreground.Alpha(0.06)).Center().Shrink(0).Children(func() {
		ui.Icon(c, recordKindIcon(e)).FontSize(13).TextColor(pal.HeadingInk())
	})

	stamp := "--:--"
	if e.At > 0 {
		stamp = time.UnixMilli(e.At).Local().Format("15:04")
	}
	ui.Text(c.Key("at"), stamp).FontSize(14).TextColor(pal.HeadingInk()).Width(46).SingleLine().Shrink(0)

	ui.Row(c.Key("contact")).Width(140).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
		if r, ok := p.data.recipient(e.ContactKey); ok {
			renderAvatarAt(c, r.recipientRow, 22)
			ui.Text(c.Key("name"), r.displayName(c)).FontSize(14).TextColor(pal.Foreground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
		} else {
			name := p.recordContactDisplayName(c, e.ContactKey)
			if name == "" {
				name = cmp.Or(e.Contact, "—")
			}
			ui.Text(c.Key("name"), name).FontSize(14).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
		}
	})

	desc := e.Title
	if e.Internal && e.InternalKind != "" {
		desc = "[" + recordInternalLabel(c, e.InternalKind) + "] " + desc
	} else if e.Kind == recordKindTask && e.Item != nil {
		desc = fmt.Sprintf("#%d %s", e.Item.ID, e.Title)
	}
	ui.Text(c.Key("desc"), desc).FontSize(14).TextColor(pal.Foreground.Alpha(0.86)).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)

	statusLabel, statusTone, spinning := p.recordEntryStatusFor(c, e)
	if statusLabel != "" {
		ui.Row(c.Key("status")).Shrink(0).Gap(6).AlignItems(ui.Center).Children(func() {
			if spinning {
				kit.Loader(c, 12)
			} else {
				ui.Box(c.Key("dot")).Size(7, 7).Radius(3.5).Background(statusTone).Shrink(0)
			}
			ui.Text(c.Key("st"), statusLabel).FontSize(14).TextColor(pal.MutedForeground).SingleLine()
		})
	}
	ui.Icon(c.Key("chev"), icons.ChevronRight).FontSize(14).TextColor(pal.HeadingInk()).Shrink(0)
}

// recordKindIcon is a record's kind as a glyph.
func recordKindIcon(e recordEntry) *ui.SVG {
	switch e.Kind {
	case recordKindTask:
		return icons.Tasks
	case recordKindApproval:
		return icons.CircleCheck
	case recordKindFeedback:
		return icons.Inbox
	}
	return recordsNavIcon
}

// recordsMaxWidth caps the Records list so its rows stay readable on a wide window.
const recordsMaxWidth = 1040

// recordsListFill is the day lists' surface: a step above the page, below a card.
func recordsListFill(pal *theme.Palette) ui.Color { return pal.Foreground.Alpha(0.025) }

const recordPanelKind = "assistant-record"

// openRecordPanel shows a record in the window's right panel, as a tab of
// the Records page: reopening a row focuses its tab.
func (p *workbench) openRecordPanel(e recordEntry, a screenActions) {
	if p.services.OpenPanelTab == nil {
		return
	}
	key := e.Key
	node := p.services.Node
	title := e.Title
	if e.Kind == recordKindTask && e.Item != nil {
		title = fmt.Sprintf("#%d %s", e.Item.ID, e.Title)
		p.ensureTaskHistory(*e.Item)
	}
	if e.Kind == recordKindFeedback && e.Feedback != nil {
		p.ensureTriageDetail(*e.Feedback, false)
	}
	icon := recordKindIcon(e)
	if p.services.OpenPanelTab(view.PanelTabSpec{
		Kind: recordPanelKind, Key: key, Title: title, Icon: icon,
		Render: func(c *ui.Context) {
			cur := e
			if e.Feedback != nil {
				index := slices.IndexFunc(p.triage, func(item service.TriageItem) bool {
					return item.Project == e.Feedback.Project && item.ID == e.Feedback.ID
				})
				if node != p.services.Node || index < 0 {
					ui.Text(c, i18n.T(c, "assistant_records_empty")).FontSize(14).TextColor(theme.Of(c).MutedForeground)
					return
				}
				item := p.triage[index]
				charter, _ := p.charterFor(item.Project)
				cur = feedbackRecord(item, p.projectNameFor(item.Project), charter.Lead)
			}
			if e.Item != nil {
				if item, ok := p.findItem(e.Item.Node, e.Item.ID); ok {
					cur.Item = &item
				}
				_, cur.Blocked = p.itemOpenInbox(*cur.Item)
			}
			if e.Approval != nil {
				if e.Approval.ID != 0 {
					for i := range p.inbox {
						if p.inbox[i].ID == e.Approval.ID {
							inb := p.inbox[i]
							cur.Approval = &inb
							if inb.ResolvedAt > 0 {
								cur.At = inb.ResolvedAt
							}
							break
						}
					}
				} else {
					var stillPending *deskProposal
					for i := range p.proposals {
						prop := &p.proposals[i]
						propKey := "approval/proposal/" + cmp.Or(strings.TrimSpace(prop.Approval), prop.Session.String())
						if propKey == e.Key || (e.Key == "" && prop.Session != (protocol.SessionID{}) && prop.Session == e.Approval.Session) {
							stillPending = prop
							break
						}
					}
					if stillPending != nil {
						ap := *e.Approval
						if stillPending.Title != "" {
							ap.Title = stillPending.Title
						}
						ap.State = service.InboxOpen
						cur.Approval = &ap
					} else {
						var matched *service.InboxItem
						for i := range p.inbox {
							inb := &p.inbox[i]
							if inb.Kind != service.InboxApproval || inb.Session == (protocol.SessionID{}) || inb.Session != e.Approval.Session {
								continue
							}
							if inb.State == service.InboxOpen {
								matched = inb
								break
							}
							if matched == nil || inb.ResolvedAt >= matched.ResolvedAt {
								matched = inb
							}
						}
						if matched != nil {
							inb := *matched
							cur.Approval = &inb
							if inb.ResolvedAt > 0 {
								cur.At = inb.ResolvedAt
							}
						} else {
							ap := *e.Approval
							ap.State = service.InboxResolved
							cur.Approval = &ap
						}
					}
				}
			}
			p.renderRecordDetail(c, cur, a, nil)
		},
		OnClose: func() {
			if p.recordTabs != nil {
				delete(p.recordTabs, key)
			}
			if e.Kind == recordKindTask && e.Item != nil && p.taskHistory != nil && !p.hasOpenTaskTab(e.Item.Node, e.Item.ID) {
				delete(p.taskHistory, taskHistoryKey{node: e.Item.Node, id: e.Item.ID})
				delete(p.taskHistory, taskHistoryKey{node: node, id: e.Item.ID})
			}
			if e.Kind == recordKindFeedback && e.Feedback != nil && p.triageDetails != nil && !p.openFeedbackTabs["feedback-list/"+e.Feedback.Project.String()] {
				for k := range p.triageDetails {
					if k.project == e.Feedback.Project && k.id == e.Feedback.ID {
						delete(p.triageDetails, k)
					}
				}
			}
			p.invalidate()
		},
	}) {
		if p.recordTabs == nil {
			p.recordTabs = map[string]bool{}
		}
		p.recordTabs[key] = true
	}
}

// closeRecordTabs closes the Records page's tabs as the page is left.
func (p *workbench) closeRecordTabs() {
	tabs := p.recordTabs
	p.recordTabs = nil
	for key := range tabs {
		if p.services.ClosePanelTab != nil {
			p.services.ClosePanelTab(recordPanelKind, key)
		}
	}
}

func recordInternalLabel(c *ui.Context, kind string) string {
	switch kind {
	case "prereview":
		return i18n.T(c, "assistant_records_internal_prereview")
	case "rework":
		return i18n.T(c, "assistant_records_internal_rework")
	default:
		return i18n.T(c, "assistant_records_show_internal")
	}
}

func (p *workbench) recordEntryStatusFor(c *ui.Context, e recordEntry) (string, ui.Color, bool) {
	pal := theme.Of(c)
	switch e.Kind {
	case recordKindTask:
		if e.Internal {
			return recordInternalLabel(c, e.InternalKind), pal.MutedForeground, false
		}
		if e.Item != nil {
			lbl, fg, _ := p.bossTaskStatusBadgeFor(c, *e.Item, e.Blocked)
			spinning := p != nil && p.classifyTaskState(*e.Item, e.Blocked) == taskStateRunning &&
				(p.itemHasRunningSession(*e.Item) || prereviewing(*e.Item) || e.Item.PreReviewStatus == service.PreReviewPending)
			return lbl, fg, spinning
		}
	case recordKindReport:
		return i18n.T(c, "assistant_records_type_report"), pal.Primary, false
	case recordKindFeedback:
		if e.Feedback != nil {
			status := feedbackStatus(e.Feedback)
			tone := pal.MutedForeground
			if status == recordStatusWaiting {
				tone = pal.Warning
			}
			return recordStatusFilterLabel(c, status), tone, false
		}
	case recordKindApproval:
		if e.Approval != nil {
			switch e.Approval.State {
			case service.InboxResolved:
				return i18n.T(c, "assistant_records_approval_resolved"), pal.Success, false
			case service.InboxDismissed:
				return i18n.T(c, "assistant_records_approval_dismissed"), pal.MutedForeground, false
			default:
				return i18n.T(c, "assistant_records_approval_pending"), pal.Warning, false
			}
		}
	}
	return "", pal.MutedForeground, false
}

func recordEntryStatus(c *ui.Context, e recordEntry) (string, ui.Color) {
	var p *workbench
	lbl, fg, _ := p.recordEntryStatusFor(c, e)
	return lbl, fg
}

func (p *workbench) recordContactDisplayName(c *ui.Context, key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	if r, ok := p.data.recipient(key); ok {
		return r.displayName(c)
	}
	if bot, ok := p.data.bot(key); ok && strings.TrimSpace(bot.Name) != "" {
		return botRecipientRow(bot).displayName(c)
	}
	if id, ok := service.LeadBotID(key); ok {
		if hist, found := p.historyBots[id]; found && strings.TrimSpace(hist.Name) != "" {
			return strings.TrimSpace(hist.Name)
		}
	}
	trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(key, "role:"), "team:"), "bot:"), "group:"))
	if hist, found := p.historyBots[key]; found && strings.TrimSpace(hist.Name) != "" {
		return strings.TrimSpace(hist.Name)
	}
	if trimmed != "" {
		if hist, found := p.historyBots[trimmed]; found && strings.TrimSpace(hist.Name) != "" {
			return strings.TrimSpace(hist.Name)
		}
	}
	if strings.HasPrefix(key, "role:") && trimmed != "" {
		var bestName string
		var bestSession protocol.SessionID
		for sid, sess := range p.data.cardSessions {
			if sess == nil {
				continue
			}
			for _, prof := range sess.Roles.Profiles {
				if prof.ID.String() == trimmed && strings.TrimSpace(prof.Name) != "" {
					if bestName == "" || strings.Compare(sid.String(), bestSession.String()) > 0 {
						bestName = strings.TrimSpace(prof.Name)
						bestSession = sid
					}
				}
			}
		}
		if bestName == "" {
			for sid, sess := range p.data.sessions {
				for _, prof := range sess.Roles.Profiles {
					if prof.ID.String() == trimmed && strings.TrimSpace(prof.Name) != "" {
						if bestName == "" || strings.Compare(sid.String(), bestSession.String()) > 0 {
							bestName = strings.TrimSpace(prof.Name)
							bestSession = sid
						}
					}
				}
			}
		}
		if bestName != "" {
			return bestName
		}
		var bestBotID string
		for botID, hist := range p.historyBots {
			if hist.Role != (protocol.RoleID{}) && hist.Role.String() == trimmed && strings.TrimSpace(hist.Name) != "" {
				if bestName == "" || botID < bestBotID {
					bestName = strings.TrimSpace(hist.Name)
					bestBotID = botID
				}
			}
		}
		if bestName != "" {
			return bestName
		}
	}
	if grp, ok := p.data.groups[key]; ok && strings.TrimSpace(grp.Name) != "" {
		return strings.TrimSpace(grp.Name)
	}
	if strings.HasPrefix(key, "team:") || service.IsGroupKey(key) {
		if c != nil {
			return i18n.T(c, "assistant_deleted_squad")
		}
		if trimmed != "" {
			return trimmed
		}
		return key
	}
	if key == sailry || key == service.LeadBot {
		return sailryRow(p.projection).displayName(c)
	}
	if strings.HasPrefix(key, "role:") || strings.HasPrefix(key, "bot:") {
		if c != nil {
			return i18n.T(c, "assistant_deleted_bot")
		}
	}
	if trimmed != "" {
		return trimmed
	}
	return key
}

func (p *workbench) openApprovalRecord(inb service.InboxItem) {
	ck := strings.TrimSpace(inb.Recipient)
	if ck == "" {
		if ch, ok := p.charterFor(inb.Project); ok {
			ck = ch.Lead
		}
	}
	if ck == "" {
		ck = sailry
	}
	at := inb.ResolvedAt
	if at == 0 {
		at = inb.CreatedAt
	}
	sub := p.recordContactDisplayName(nil, ck)
	copyInb := inb
	entry := recordEntry{
		Key:        fmt.Sprintf("approval/inbox/%d", inb.ID),
		Kind:       recordKindApproval,
		At:         at,
		Title:      inb.Title,
		Subtitle:   sub,
		ContactKey: ck,
		Contact:    sub,
		Approval:   &copyInb,
	}
	p.showRecords("")
	p.openRecordPanel(entry, p.actions)
}

func feedbackRecord(feedback service.TriageItem, project, lead string) recordEntry {
	return recordEntry{
		Key:  fmt.Sprintf("feedback/%s/%d", feedback.Project, feedback.ID),
		Kind: recordKindFeedback, At: cmp.Or(feedback.UpdatedAt, feedback.FirstSeenAt), Title: feedback.Title,
		Subtitle: strings.TrimSpace(feedback.Ref.Key + " " + project), Contact: project, ContactKey: lead, Feedback: &feedback,
	}
}

func feedbackStatus(item *service.TriageItem) recordStatusFilter {
	switch item.Status {
	case service.TriagePromoted:
		return recordStatusDone
	case service.TriageDismissed:
		return recordStatusCancelled
	default:
		return recordStatusWaiting
	}
}

func (p *workbench) renderRecordsStatusFilter(c *ui.Context) {
	statusValue := fmt.Sprint(int(p.recordsFilterStatus))
	var options []kit.SelectOption
	for _, st := range []recordStatusFilter{
		recordStatusAll,
		recordStatusWaiting,
		recordStatusRunning,
		recordStatusAbnormal,
		recordStatusDone,
		recordStatusCancelled,
	} {
		options = append(options, kit.SelectOption{Value: fmt.Sprint(int(st)), Label: recordStatusFilterLabel(c, st)})
	}
	field, changed := kit.SelectField(c.Key("status-filter"), "records-status", &statusValue, kit.SelectProps{
		Label: recordStatusFilterLabel(c, recordStatusAll), Options: options,
	})
	field.Width(130)
	if changed {
		var next int
		if _, err := fmt.Sscan(statusValue, &next); err == nil {
			p.recordsFilterStatus = recordStatusFilter(next)
			p.invalidate()
		}
	}
}

func (p *workbench) recordEntryMatchesStatus(e recordEntry, filter recordStatusFilter) bool {
	if filter == recordStatusAll {
		return true
	}
	switch e.Kind {
	case recordKindTask:
		if e.Item == nil {
			return false
		}
		switch p.classifyTaskState(*e.Item, e.Blocked) {
		case taskStateWaiting:
			return filter == recordStatusWaiting
		case taskStateRunning:
			return filter == recordStatusRunning
		case taskStateAbnormal:
			return filter == recordStatusAbnormal
		case taskStateDone:
			return filter == recordStatusDone
		case taskStateCancelled:
			return filter == recordStatusCancelled
		}
	case recordKindApproval:
		if e.Approval == nil {
			return false
		}
		switch e.Approval.State {
		case service.InboxResolved:
			return filter == recordStatusDone
		case service.InboxDismissed:
			return filter == recordStatusCancelled
		default:
			return filter == recordStatusWaiting
		}
	case recordKindReport:
		if e.Report != nil && e.Report.Health == service.HealthOffTrack {
			return filter == recordStatusAbnormal
		}
		return filter == recordStatusDone
	case recordKindFeedback:
		return e.Feedback != nil && filter == feedbackStatus(e.Feedback)
	}
	return false
}

func (p *workbench) renderRecordsContactFilter(c *ui.Context) {
	options := []kit.SelectOption{{Value: "", Label: i18n.T(c, "assistant_records_all_contacts")}}
	for _, ct := range p.projection.Contacts {
		options = append(options, kit.SelectOption{Value: ct.Key, Label: ct.displayName(c)})
	}
	chosen := p.recordsFilterContact
	field, changed := kit.SelectField(c.Key("contact-filter"), "records-contact", &chosen, kit.SelectProps{
		Label: i18n.T(c, "assistant_records_all_contacts"), Options: options,
	})
	field.Width(180)
	if changed {
		p.recordsFilterContact = chosen
		p.invalidate()
	}
}

func (p *workbench) collectRecordEntries(c *ui.Context, st *recordsViewState) []recordEntry {
	now := time.Now()
	var cutoff int64
	switch st.timeRange {
	case recordTimeToday:
		y, m, d := now.Date()
		cutoff = time.Date(y, m, d, 0, 0, 0, 0, now.Location()).UnixMilli()
	case recordTimeWeek:
		cutoff = now.AddDate(0, 0, -7).UnixMilli()
	case recordTimeMonth:
		cutoff = now.AddDate(0, 0, -30).UnixMilli()
	}
	query := strings.ToLower(strings.TrimSpace(st.search))
	canonContact := func(raw string) string {
		raw = strings.TrimSpace(raw)
		if norm := service.NormalizeContactKey(raw); norm != "" {
			if norm == service.LeadBot {
				return sailry
			}
			return norm
		}
		return raw
	}
	contactFilter := canonContact(p.recordsFilterContact)

	matches := func(at int64, contactKey, title, sub string, internal bool) bool {
		if internal && !st.showInternal {
			return false
		}
		if cutoff > 0 && at > 0 && at < cutoff {
			return false
		}
		if contactFilter != "" && canonContact(contactKey) != contactFilter {
			return false
		}
		if query != "" {
			hay := strings.ToLower(title + " " + sub)
			if !strings.Contains(hay, query) {
				return false
			}
		}
		return true
	}

	contactName := func(key string) string {
		return p.recordContactDisplayName(c, key)
	}
	leadByProj := make(map[protocol.ProjectID]string, len(p.charters))
	for _, ch := range p.charters {
		if strings.TrimSpace(ch.Lead) != "" {
			leadByProj[ch.Project] = ch.Lead
		}
	}

	var out []recordEntry
	projects := make(map[protocol.ProjectID]string, len(p.data.projects))
	for _, project := range p.data.projects {
		projects[project.id] = project.Name
	}
	for _, item := range p.triage {
		if p.recordsFeedbackProject != (protocol.ProjectID{}) && (item.Project != p.recordsFeedbackProject || item.Status != service.TriageOpen) {
			continue
		}
		e := feedbackRecord(item, projects[item.Project], leadByProj[item.Project])
		if matches(e.At, e.ContactKey, e.Title, e.Subtitle, false) {
			out = append(out, e)
		}
	}
	if p.recordsFeedbackProject != (protocol.ProjectID{}) {
		return p.filterAndSortRecords(out)
	}
	{
		for i := range p.items {
			it := p.items[i]
			if it.Node != p.services.Node {
				continue
			}
			ck := itemContactKey(it, leadByProj)
			at := it.UpdatedAt
			if at == 0 {
				at = it.CreatedAt
			}
			sub := fmt.Sprintf("#%d", it.ID)
			if cname := contactName(ck); cname != "" {
				sub += " · " + cname
			}
			if matches(at, ck, it.Title, sub, false) {
				copyItem := it
				_, blocked := p.itemOpenInbox(it)
				out = append(out, recordEntry{
					Blocked:    blocked,
					Key:        fmt.Sprintf("task/%d", it.ID),
					Kind:       recordKindTask,
					At:         at,
					Title:      it.Title,
					Subtitle:   sub,
					ContactKey: ck,
					Contact:    contactName(ck),
					Item:       &copyItem,
				})
			}

			// Internal pre-review / auto-rework entries (visible only when showInternal == true)
			if it.PreReviewRound > 0 || strings.TrimSpace(it.PreReviewNote) != "" {
				note := strings.TrimSpace(it.PreReviewNote)
				if note == "" {
					note = fmt.Sprintf("Round %d", it.PreReviewRound)
				}
				if matches(at, ck, it.Title, sub+" "+note, true) {
					copyItem := it
					out = append(out, recordEntry{
						Key:          fmt.Sprintf("internal/prereview/%d", it.ID),
						Kind:         recordKindTask,
						At:           at,
						Title:        fmt.Sprintf("#%d %s", it.ID, it.Title),
						Subtitle:     note,
						ContactKey:   ck,
						Contact:      contactName(ck),
						Internal:     true,
						InternalKind: "prereview",
						InternalNote: note,
						Item:         &copyItem,
					})
				}
			}
			if reviewNote := strings.TrimSpace(it.ReviewNote); reviewNote != "" {
				if matches(at, ck, it.Title, sub+" "+reviewNote, true) {
					copyItem := it
					out = append(out, recordEntry{
						Key:          fmt.Sprintf("internal/rework/%d", it.ID),
						Kind:         recordKindTask,
						At:           at,
						Title:        fmt.Sprintf("#%d %s", it.ID, it.Title),
						Subtitle:     reviewNote,
						ContactKey:   ck,
						Contact:      contactName(ck),
						Internal:     true,
						InternalKind: "rework",
						InternalNote: reviewNote,
						Item:         &copyItem,
					})
				}
			}
		}
	}
	{
		for i := range p.reports {
			rep := p.reports[i]
			ck := ""
			if ch, ok := p.charterFor(rep.Project); ok {
				ck = ch.Lead
			}
			title := strings.TrimSpace(rep.Summary)
			if idx := strings.IndexByte(title, '\n'); idx >= 0 {
				title = title[:idx]
			}
			internal := rep.Kind == service.ReportKindUpdate && len(rep.Items) == 0 && len(rep.Done) == 0
			sub := contactName(ck)
			if !matches(rep.At, ck, title, sub+" "+rep.Summary, internal) {
				continue
			}
			copyRep := rep
			out = append(out, recordEntry{
				Key:        fmt.Sprintf("report/%d", rep.ID),
				Kind:       recordKindReport,
				At:         rep.At,
				Title:      title,
				Subtitle:   sub,
				ContactKey: ck,
				Contact:    sub,
				Internal:   internal,
				Report:     &copyRep,
			})
		}
	}
	{
		liveProposalSessions := make(map[protocol.SessionID]struct{}, len(p.proposals))
		for _, prop := range p.proposals {
			if prop.Session != (protocol.SessionID{}) {
				liveProposalSessions[prop.Session] = struct{}{}
			}
			ck := service.NormalizeContactKey(deskRecipient(p.data.sessions[prop.Session]))
			if ck == "" {
				ck = service.NormalizeContactKey(leadByProj[prop.Project])
			}
			if ck == "" || ck == service.LeadBot {
				ck = sailry
			}
			sub := contactName(ck)
			if !matches(prop.CreatedAt, ck, prop.Title, sub, false) {
				continue
			}
			keyID := strings.TrimSpace(prop.Approval)
			if keyID == "" {
				keyID = prop.Session.String()
			}
			ap := service.InboxItem{
				Kind:      service.InboxApproval,
				Recipient: ck,
				Project:   prop.Project,
				Session:   prop.Session,
				Title:     prop.Title,
				State:     service.InboxOpen,
				CreatedAt: prop.CreatedAt,
			}
			out = append(out, recordEntry{
				Key:        "approval/proposal/" + keyID,
				Kind:       recordKindApproval,
				At:         prop.CreatedAt,
				Title:      prop.Title,
				Subtitle:   sub,
				ContactKey: ck,
				Contact:    contactName(ck),
				Approval:   &ap,
			})
		}
		for i := range p.inbox {
			inb := p.inbox[i]
			if inb.Kind != service.InboxApproval {
				continue
			}
			if inb.State == service.InboxOpen && inb.Session != (protocol.SessionID{}) {
				if _, dup := liveProposalSessions[inb.Session]; dup {
					continue
				}
			}
			ck := strings.TrimSpace(inb.Recipient)
			if ck == "" {
				if ch, ok := p.charterFor(inb.Project); ok {
					ck = ch.Lead
				}
			}
			if ck == "" {
				ck = sailry
			}
			at := inb.ResolvedAt
			if at == 0 {
				at = inb.CreatedAt
			}
			sub := contactName(ck)
			if !matches(at, ck, inb.Title, sub+" "+inb.Body, false) {
				continue
			}
			copyInb := inb
			out = append(out, recordEntry{
				Key:        fmt.Sprintf("approval/inbox/%d", inb.ID),
				Kind:       recordKindApproval,
				At:         at,
				Title:      inb.Title,
				Subtitle:   sub,
				ContactKey: ck,
				Contact:    contactName(ck),
				Approval:   &copyInb,
			})
		}
	}
	return p.filterAndSortRecords(out)
}

func (p *workbench) filterAndSortRecords(out []recordEntry) []recordEntry {
	if p.recordsFilterStatus != recordStatusAll {
		out = slices.DeleteFunc(out, func(e recordEntry) bool {
			return !p.recordEntryMatchesStatus(e, p.recordsFilterStatus)
		})
	}
	slices.SortStableFunc(out, func(a, b recordEntry) int {
		return cmp.Or(cmp.Compare(b.At, a.At), strings.Compare(a.Key, b.Key))
	})
	return out
}

func (p *workbench) renderRecordDetail(c *ui.Context, e recordEntry, a screenActions, _ func()) {
	pal := theme.Of(c)
	if e.Kind == recordKindTask {
		if e.Item != nil {
			hist := p.taskHistoryFor(e.Item.Node, e.Item.ID)
			renderTaskDetail(c, p, *e.Item, hist, true, nil)
		}
		return
	}
	// Records are read, not acted on: reports and approvals share the task detail's layout: the
	// state pill, the title, one muted line of who and when, the body, then
	// the actions.
	var (
		title, body string
		sections    func()
	)
	switch {
	case e.Kind == recordKindReport && e.Report != nil:
		rep := *e.Report
		title, body = e.Title, rep.Summary
		sections = func() {
			if len(rep.Done) > 0 {
				renderTaskDetailSection(c, "rep-done", i18n.T(c, "assistant_boss_done_list"), len(rep.Done), func() {
					renderNumberedList(c, "rep-done-list", rep.Done, false)
				})
			}
			if len(rep.Risks) > 0 {
				renderTaskDetailSection(c, "rep-risks", i18n.T(c, "assistant_report_risks"), len(rep.Risks), func() {
					renderNumberedList(c, "rep-risks-list", rep.Risks, true)
				})
			}
			if len(rep.Next) > 0 {
				renderTaskDetailSection(c, "rep-next", i18n.T(c, "assistant_boss_next_step"), 0, func() {
					renderNumberedList(c, "rep-next-list", rep.Next, false)
				})
			}
		}
	case e.Kind == recordKindApproval && e.Approval != nil:
		ap := *e.Approval
		title, body = ap.Title, ap.Body
	case e.Kind == recordKindFeedback && e.Feedback != nil:
		p.renderFeedbackDetail(c, e, a)
		return
	default:
		return
	}
	faint := pal.HeadingInk()
	ui.Scroll(c.Key(e.Key)).Fill().Children(func() {
		ui.Column(c.Key("body")).FillWidth().Padding(20, 22, 28, 22).Children(func() {
			ui.Row(c.Key("top")).FillWidth().MinHeight(28).AlignItems(ui.Center).Gap(8).Children(func() {
				if label, tone := recordEntryStatus(c, e); label != "" {
					ui.Row(c.Key("status")).Height(24).PaddingX(9).Radius(12).Gap(6).Background(tone.Alpha(0.12)).AlignItems(ui.Center).Shrink(0).Children(func() {
						ui.Box(c.Key("dot")).Size(6, 6).Radius(3).Background(tone)
						ui.Text(c, label).FontSize(14).TextColor(tone).SingleLine()
					})
				}
				ui.Text(c.Key("kind"), recordKindLabel(c, e.Kind)).FontSize(14).TextColor(faint).SingleLine().Shrink(0)
			})
			ui.Text(c.Key("title"), title).FontSize(18).FontWeight(600).LineHeight(1.4).TextColor(pal.Foreground).FillWidth().Margin(10, 0, 0, 0)
			ui.Row(c.Key("by")).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Margin(8, 0, 0, 0).Children(func() {
				if e.Feedback != nil && e.Subtitle != "" {
					ui.Text(c.Key("source"), e.Subtitle).FontSize(14).TextColor(pal.MutedForeground)
				}
				if r, ok := p.data.recipient(e.ContactKey); ok {
					ui.Row(c.Key("who")).Gap(6).AlignItems(ui.Center).Children(func() {
						renderAvatarAt(c, r.recipientRow, 20)
						ui.Text(c, r.displayName(c)).FontSize(14).TextColor(pal.MutedForeground).SingleLine()
					})
					if e.At > 0 {
						ui.Box(c.Key("sep")).Size(3, 3).Radius(1.5).Background(faint)
					}
				} else if name := p.recordContactDisplayName(c, e.ContactKey); name != "" {
					ui.Text(c.Key("who"), name).FontSize(14).TextColor(pal.MutedForeground).SingleLine()
					if e.At > 0 {
						ui.Box(c.Key("sep")).Size(3, 3).Radius(1.5).Background(faint)
					}
				}
				if e.At > 0 {
					ui.Text(c.Key("at"), time.UnixMilli(e.At).Local().Format("01-02 15:04")).FontSize(14).TextColor(pal.MutedForeground).SingleLine()
				}
			})
			if body = strings.TrimSpace(body); body != "" {
				ui.Column(c.Key("text")).FillWidth().Margin(20, 0, 0, 0).Children(func() {
					kit.Markdown(c.Key("md"), flattenHeadings(body), kit.MarkdownProps{Variant: kit.MarkdownChat}).FillWidth()
				})
			}
			if sections != nil {
				sections()
			}
		})
	})
}

func recordTimeLabel(c *ui.Context, tr recordTimeRange) string {
	switch tr {
	case recordTimeToday:
		return i18n.T(c, "assistant_records_time_today")
	case recordTimeWeek:
		return i18n.T(c, "assistant_records_time_week")
	case recordTimeMonth:
		return i18n.T(c, "assistant_records_time_month")
	default:
		return i18n.T(c, "assistant_records_time_all")
	}
}

func recordStatusFilterLabel(c *ui.Context, st recordStatusFilter) string {
	switch st {
	case recordStatusWaiting:
		return i18n.T(c, "assistant_records_status_waiting")
	case recordStatusRunning:
		return i18n.T(c, "assistant_records_status_running")
	case recordStatusAbnormal:
		return i18n.T(c, "assistant_records_status_abnormal")
	case recordStatusDone:
		return i18n.T(c, "assistant_records_status_done")
	case recordStatusCancelled:
		return i18n.T(c, "assistant_records_status_cancelled")
	default:
		return i18n.T(c, "assistant_records_status_all")
	}
}

func recordKindLabel(c *ui.Context, k recordKind) string {
	switch k {
	case recordKindTask:
		return i18n.T(c, "assistant_records_type_task")
	case recordKindReport:
		return i18n.T(c, "assistant_records_type_report")
	case recordKindFeedback:
		return i18n.T(c, "assistant_records_type_feedback")
	default:
		return i18n.T(c, "assistant_records_type_approval")
	}
}

func recordDayLabel(c *ui.Context, at int64) string {
	if at <= 0 {
		return i18n.T(c, "assistant_records_day_earlier")
	}
	t := time.UnixMilli(at).Local()
	now := time.Now()
	ty, tm, td := t.Date()
	ny, nm, nd := now.Date()
	if ty == ny && tm == nm && td == nd {
		return i18n.T(c, "assistant_records_day_today")
	}
	yest := now.AddDate(0, 0, -1)
	yy, ym, yd := yest.Date()
	if ty == yy && tm == ym && td == yd {
		return i18n.T(c, "assistant_records_day_yesterday")
	}
	return t.Format("2006-01-02")
}
