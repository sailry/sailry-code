package desktop

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type contactMember struct {
	Row         recipientRow
	Description string
}

type contactInspector struct {
	Members []contactMember
	Memory  *contactMemoryRead
}

type recipientInfo struct {
	Identity recipientRow
	Contact  *contactInspector
}

type contactCardTab int

const (
	contactTabTasks contactCardTab = iota
	contactTabMembers
	contactTabProjects
)

// The card's layout follows plans/boss-mode/contact-card.html: a header
// (avatar, name, muted meta at the end, one line of description under the
// name), for Groups a full-width segmented switch, a scrolling body whose
// groups are set apart by their headings alone, and a footer of two equal
// buttons under the card's only rule.
const (
	cardPadX       = 16
	cardAvatar     = 30
	cardAvatarGap  = 10
	cardBodyInsetX = 8
)

// contactCardOverview builds the ConversationOverview spec for a Bot or Group
// chat, reusing Harness's three-tier overview card placement & width rules.
func (p *workbench) contactCardOverview(c *ui.Context, scope service.Scope, rec recipient, actions screenActions) *view.ConversationOverview {
	if rec.Group != "team" && rec.Group != "role" {
		return nil
	}
	waiting, abnormal, running, done := p.contactCardTasks(rec.Key, rec.Group == "team")
	waitingCount := p.contactWaitingCount(rec.Key, waiting)
	attentionCount := waitingCount + len(abnormal)
	badge := attentionCount
	if badge == 0 {
		badge = len(running)
	}
	return &view.ConversationOverview{
		Title:     rec.displayName(c),
		Icon:      icons.Tasks,
		Active:    len(running) > 0,
		Badge:     badge,
		Attention: attentionCount > 0,
		Render: func(c *ui.Context, closePopover func()) {
			p.renderContactCard(c, rec, waiting, abnormal, running, done, actions, closePopover)
		},
	}
}

func (p *workbench) contactWaitingCount(contactKey string, _ []service.Item) int {
	return p.contactWaitingCounts()[contactKey]
}

func (p *workbench) contactCardTasks(contactKey string, _ bool) (waiting, abnormal, running, recentDone []service.Item) {
	leadByProj := make(map[protocol.ProjectID]string, len(p.charters))
	for _, ch := range p.charters {
		if strings.TrimSpace(ch.Lead) != "" {
			leadByProj[ch.Project] = ch.Lead
		}
	}
	targetKey := cmp.Or(service.NormalizeContactKey(contactKey), contactKey)
	blockedItems := make(map[uint64]bool)
	for _, inb := range p.inbox {
		if inb.State == service.InboxOpen && inb.Item != 0 &&
			(inb.Kind == service.InboxBlocked || inb.Kind == service.InboxDecision || inb.Kind == service.InboxApproval) {
			blockedItems[inb.Item] = true
		}
	}
	for _, item := range p.items {
		if item.Node != p.services.Node {
			continue
		}
		if itemContactKey(item, leadByProj) != targetKey {
			continue
		}
		switch p.classifyTaskState(item, blockedItems[item.ID]) {
		case taskStateWaiting:
			waiting = append(waiting, item)
		case taskStateAbnormal:
			abnormal = append(abnormal, item)
		case taskStateRunning:
			running = append(running, item)
		case taskStateDone:
			recentDone = append(recentDone, item)
		}
	}
	byUpdatedDesc := func(a, b service.Item) int {
		return cmp.Or(cmp.Compare(b.UpdatedAt, a.UpdatedAt), cmp.Compare(b.ID, a.ID))
	}
	slices.SortFunc(waiting, byUpdatedDesc)
	slices.SortFunc(abnormal, byUpdatedDesc)
	slices.SortFunc(running, byUpdatedDesc)
	slices.SortFunc(recentDone, byUpdatedDesc)
	if len(recentDone) > 5 {
		recentDone = recentDone[:5]
	}
	return waiting, abnormal, running, recentDone
}

func (p *workbench) renderContactCard(
	c *ui.Context,
	rec recipient,
	waiting, abnormal, running, recentDone []service.Item,
	actions screenActions,
	closePopover func(),
) {
	pal := theme.Of(c)
	s := p.projection
	isGroup := rec.Group == "team"
	closeThen := func(run func()) func() {
		return func() {
			if closePopover != nil {
				closePopover()
			}
			run()
		}
	}

	root := ui.Column(c.Key("contact-card-" + rec.Key)).FillWidth().MinHeight(0)
	type cardState struct {
		tab contactCardTab
	}
	st := ui.Local(root, "tab", func() cardState { return cardState{} })

	root.Children(func() {
		// Header: avatar and name with the records and settings icon buttons at
		// the end, the description under the name.
		ui.Column(c.Key("head")).FillWidth().Shrink(0).Padding(14, 12, 10, cardPadX).Gap(2).Children(func() {
			ui.Row(c.Key("line")).FillWidth().Gap(cardAvatarGap).AlignItems(ui.Center).Children(func() {
				renderAvatarAt(c, rec.recipientRow, cardAvatar)
				ui.Text(c.Key("name"), rec.displayName(c)).FontSize(14).FontWeight(600).TextColor(pal.Foreground).
					SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				ui.Box(c.Key("gap")).Grow(1)
				ui.Row(c.Key("actions")).Shrink(0).Gap(2).AlignItems(ui.Center).Children(func() {
					kit.IconButton(c.Key("records"), recordsNavIcon, i18n.T(c, "assistant_timeline_title"), 28, false).
						TextColor(pal.HeadingInk()).OnClick(closeThen(func() { p.openContactTimelinePanel(c, rec.Key, recordStatusAll) }))
					settingsLabel, editKind := i18n.T(c, "assistant_card_bot_settings"), "bot"
					if isGroup {
						settingsLabel, editKind = i18n.T(c, "assistant_card_group_settings"), "group"
					}
					if rec.ID != "" && p.services.OpenRosterEditor != nil {
						kit.IconButton(c.Key("settings"), icons.Settings2, settingsLabel, 28, false).
							TextColor(pal.HeadingInk()).OnClick(closeThen(func() {
							p.services.OpenRosterEditor(p.desktopNode(), editKind, rec.ID)
						}))
					}
				})
			})
			if desc := p.contactCardDescription(rec); desc != "" {
				ui.Text(c.Key("desc"), desc).FontSize(14).TextColor(pal.MutedForeground).MaxLines(2).Ellipsis("…").
					FillWidth().Padding(0, 0, 0, cardAvatar+cardAvatarGap)
			}
		})

		// Groups switch between tasks, members and projects on a full-width segmented control.
		if isGroup {
			labels := []string{
				i18n.T(c, "assistant_card_tab_tasks"),
				i18n.T(c, "assistant_card_tab_members"),
				i18n.T(c, "assistant_card_tab_projects"),
			}
			tabIdx := int(st.tab)
			ui.Row(c.Key("tabs")).FillWidth().Shrink(0).Padding(0, cardPadX, 6, cardPadX).Children(func() {
				kit.Segmented(c.Key("seg"), "contact-card-tabs-"+rec.Key, &tabIdx, labels, kit.SegmentedProps{Block: true}).FillWidth()
			})
			st.tab = contactCardTab(tabIdx)
		}

		ui.Scroll(c.Key("body")).FillWidth().Shrink(1).MinHeight(0).Padding(0, cardBodyInsetX, 10, cardBodyInsetX).Children(func() {
			ui.Column(c.Key("sections")).FillWidth().Gap(4).Children(func() {
				if isGroup {
					switch st.tab {
					case contactTabMembers:
						renderGroupMembers(c, s, rec.recipientRow, p.contactMembersFor(rec), actions, func(member recipientRow) {
							closeThen(func() { p.mentionRecipient(member) })()
						})
					case contactTabProjects:
						p.renderContactCardProjects(c, s, rec.recipientRow, actions, closePopover)
					default:
						p.renderContactCardTaskSections(c, rec.Key, waiting, abnormal, running, recentDone, closePopover, true)
					}
					return
				}
				// Bots: one column of tasks and memories; empty groups are left out.
				hasTasks := p.renderContactCardTaskSections(c, rec.Key, waiting, abnormal, running, recentDone, closePopover, false)
				hasMem := false
				if s.Inspector != nil && s.Inspector.Contact != nil && s.Inspector.Identity.Key == rec.Key &&
					s.Inspector.Contact.Memory != nil && s.Inspector.Contact.Memory.done &&
					!s.Inspector.Contact.Memory.failed && len(s.Inspector.Contact.Memory.entries) > 0 {
					hasMem = true
					renderContactMemory(c, s, *s.Inspector, actions)
				}
				if !hasTasks && !hasMem {
					inspectorEmpty(c, i18n.T(c, "assistant_card_empty"))
				}
			})
		})

	})
}

func (p *workbench) renderContactCardTaskSections(c *ui.Context, contactKey string, waiting, abnormal, running, recentDone []service.Item, closePopover func(), showEmpty bool) bool {
	pal := theme.Of(c)
	openItem := func(it service.Item) {
		if closePopover != nil {
			closePopover()
		}
		p.openTaskDetailPanel(it.Node, it.ID)
	}
	openFilteredRecords := func(status recordStatusFilter) {
		if closePopover != nil {
			closePopover()
		}
		p.openContactTimelinePanel(c, contactKey, status)
	}
	// Each state is a collapsible group under its plain name, with a hover
	// shortcut icon beside the collapse chevron to open Records pre-filtered
	// to this contact and status.
	renderGroup := func(key, heading string, tone ui.Color, statusFilter recordStatusFilter, items []service.Item, detail func(service.Item) (note string, at int64)) {
		if len(items) == 0 {
			return
		}
		group := ui.Column(c.Key(key)).FillWidth().Padding(0, 0, 6, 0)
		open := ui.Local(group, "open", func() bool { return true })
		group.Children(func() {
			var parts ui.CollapsibleParts
			header := ui.Row(c.Key("head")).FillWidth().Height(30).Padding(0, 4, 0, 0).Radius(8).AlignItems(ui.Center).Gap(2)
			headerHovered := header.Hovered()
			header.Children(func() {
				parts = ui.CollapsibleBase(c, open)
				parts.Trigger.Label(heading).Grow(1).Shrink(1).MinWidth(0).Height(30).Padding(0, 4, 0, 8).Gap(6).Radius(8).AlignItems(ui.Center).
					Cursor(ui.CursorPointer).Children(func() {
					ui.Text(c.Key("title"), heading).FontSize(14).TextColor(pal.HeadingInk()).SingleLine().Shrink(1).MinWidth(0)
					ui.Box(c.Key("gap")).Grow(1)
				})
				jump := kit.IconButton(c.Key("records-jump"), recordsNavIcon, i18n.T(c, "assistant_card_view_in_records"), 24, false).
					TextColor(pal.HeadingInk()).OnClick(func() { openFilteredRecords(statusFilter) })
				chevron := ui.ButtonBase(c.Key("chevron-btn")).Label(heading).Size(24, 24).Center().Radius(6).Cursor(ui.CursorPointer).
					OnClick(func() { *open = !*open })
				if !headerHovered && !parts.Trigger.Hovered() && !jump.Hovered() && !chevron.Hovered() {
					jump.Opacity(0)
					chevron.Opacity(0)
				}
				chevron.Children(func() {
					ui.Icon(c.Key("chevron"), icons.ChevronDown).FontSize(12).TextColor(pal.HeadingInk()).Rotate(-90 * (1 - parts.Progress()))
				})
			})
			parts.Panel(func() {
				ui.Column(c.Key("rows")).FillWidth().Gap(2).Children(func() {
					for _, it := range items {
						item := it
						row := ui.ButtonBase(c.Key(item.ID)).Label(item.Title).FillWidth().MinWidth(0).Padding(7, 8).Radius(8).Gap(10).
							AlignItems(ui.Center).Cursor(ui.CursorPointer).OnClick(func() { openItem(item) })
						if row.Hovered() {
							row.Background(pal.Hover)
						}
						row.ContextMenu(func(m *ui.Menu) { p.taskMenu(c, m, item, closePopover) })
						row.Children(func() {
							ui.Row(c.Key("status-slot")).Size(14, 14).Center().Shrink(0).Children(func() {
								if statusFilter == recordStatusRunning && (p.itemHasRunningSession(item) || prereviewing(item) || item.PreReviewStatus == service.PreReviewPending) {
									kit.Loader(c, 12)
								} else {
									inspectorDot(c, "dot", 7, tone)
								}
							})
							ui.Column(c.Key("lines")).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
								ui.Row(c.Key("top")).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
									ui.Text(c.Key("t"), item.Title).FontSize(14).TextColor(pal.BodyInk()).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
									ui.Text(c.Key("id"), fmt.Sprintf("#%d", item.ID)).FontSize(14).FontFeatures("tnum").TextColor(pal.SecondaryInk()).SingleLine().Shrink(0)
								})
								note, at := detail(item)
								ownerKey := cmp.Or(item.ContactExecutor(), item.SourceGroup)
								ownerRec, hasOwnerRec := p.data.recipient(ownerKey)
								ownerName := p.itemExecutorName(c, item)
								if hasOwnerRec || ownerName != "" || note != "" || at > 0 {
									ui.Row(c.Key("meta")).FillWidth().MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
										if hasOwnerRec {
											renderAvatarAt(c, ownerRec.recipientRow, 16)
										}
										leftText := joinNonEmpty([]string{ownerName, note})
										if statusFilter == recordStatusWaiting {
											leftText = joinNonEmpty([]string{note, ownerName})
										}
										if leftText != "" {
											ui.Text(c.Key("b"), leftText).FontSize(14).TextColor(pal.SecondaryInk()).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
										} else {
											ui.Spacer(c)
										}
										if stamp := kit.FormatTimestampMs(at); stamp != "" {
											ui.Text(c.Key("at"), stamp).FontSize(12).FontFeatures("tnum").TextColor(pal.SecondaryInk()).SingleLine().Shrink(0)
										}
									})
								}
							})
						})
					}
				})
			})
		})
	}
	renderGroup("waiting", i18n.T(c, "assistant_card_waiting"), pal.Warning, recordStatusWaiting, waiting, func(it service.Item) (string, int64) {
		return cmp.Or(localizedOwnerAsk(c, it.OwnerAsk), strings.TrimSpace(it.NeedsInput)), it.UpdatedAt
	})
	renderGroup("abnormal", i18n.T(c, "assistant_card_abnormal"), pal.Danger, recordStatusAbnormal, abnormal, func(it service.Item) (string, int64) {
		return strings.TrimSpace(it.FailureReason), it.UpdatedAt
	})
	renderGroup("running", i18n.T(c, "assistant_card_running"), pal.Primary, recordStatusRunning, running, func(it service.Item) (string, int64) {
		if subRun, subTotal := p.itemSubagentCounts(it); subRun > 0 && subTotal > 0 {
			return i18n.T(c, "assistant_card_subagents_running", "running", subRun, "total", subTotal), it.CreatedAt
		}
		return "", it.CreatedAt
	})
	renderGroup("done", i18n.T(c, "assistant_card_recent_done"), pal.Success, recordStatusDone, recentDone, func(it service.Item) (string, int64) {
		return "", it.UpdatedAt
	})
	hasAny := len(waiting)+len(abnormal)+len(running)+len(recentDone) > 0
	if showEmpty && !hasAny {
		inspectorEmpty(c, i18n.T(c, "assistant_card_empty"))
	}
	return hasAny
}

// taskMenu is a task row's context menu: open it, mention it in the chat,
// answer what it waits on, watch its run, copy its number. done closes the
// surface the row is on before an action that leaves it.
func (p *workbench) taskMenu(c *ui.Context, m *ui.Menu, item service.Item, done func()) {
	run := func(action func()) {
		if done != nil {
			done()
		}
		action()
	}
	if m.Item(i18n.T(c, "assistant_task_menu_open")).Chosen() {
		run(func() { p.openTaskDetailPanel(item.Node, item.ID) })
	}
	if p.view == viewRecipient && p.projection.Conversation.InsertMention != nil &&
		m.Item(i18n.T(c, "assistant_task_menu_mention")).Chosen() {
		run(func() { p.mentionTask(item) })
	}
	hold, blocked := p.itemOpenInbox(item)
	switch {
	case item.Status == service.InReview && item.NeedsOwnerReview():
		actionKind := resolvedOwnerAction(item)
		if actionKind != service.OwnerActionReply {
			m.Separator()
			if actionKind == service.OwnerActionMerge {
				if m.Item(i18n.T(c, "assistant_boss_merge")).Chosen() {
					run(func() { p.mergeTaskWorktree(c, item) })
				}
			} else {
				if m.Item(i18n.T(c, "assistant_boss_confirm")).Chosen() {
					run(func() { p.sendConfirmShortcut(c, item, false) })
				}
			}
			if m.Item(i18n.T(c, "assistant_boss_rework")).Chosen() {
				run(func() { p.fillReworkShortcut(c, item, false) })
			}
		}
	case blocked && hold.Kind == service.InboxApproval && hold.Session != (protocol.SessionID{}):
		m.Separator()
		if m.Item(i18n.T(c, "assistant_boss_go_approve")).Chosen() {
			run(func() { p.openSessionLink(c, p.services.Node, hold.Session) })
		}
	}
	m.Separator()
	if item.Assignment != (protocol.SessionID{}) && p.services.OpenSession != nil &&
		m.Item(i18n.T(c, "assistant_boss_view_process")).Chosen() {
		run(func() { p.openSessionPanel(c, cmp.Or(item.ExecutionNode, item.Node), item.Assignment) })
	}
	if m.Item(i18n.T(c, "assistant_task_menu_copy_number")).Chosen() {
		c.WriteClipboard(itemNumber(item.ID))
	}
	if !item.Finished() && p.projection.CanWrite && item.Node == p.services.Node {
		m.Separator()
		if m.Item(i18n.T(c, "assistant_task_cancel")).Danger().Chosen() {
			run(func() { p.cancelTask(c, item) })
		}
	}
}

// mentionTask adds the task's reference to the chat's draft.
func (p *workbench) mentionTask(item service.Item) {
	if p.view != viewRecipient || p.projection.Conversation.InsertMention == nil {
		return
	}
	if p.openedActivity != (activityTarget{}) {
		p.openedActivity = activityTarget{}
		p.invalidate()
	}
	p.projection.Conversation.InsertMention("entity", fmt.Sprintf("task:%d", item.ID))
}

// itemExecutorName is the Bot or Group a task is handed to, by its display name.
func (p *workbench) itemExecutorName(c *ui.Context, item service.Item) string {
	key := item.ContactExecutor()
	if key == "" {
		return ""
	}
	if r, ok := p.data.recipient(key); ok {
		return r.displayName(c)
	}
	return ""
}

func joinNonEmpty(parts []string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
}

func (p *workbench) renderContactCardProjects(c *ui.Context, s screen, row recipientRow, actions screenActions, closePopover func()) {
	pal := theme.Of(c)
	tasks := taskUIOf(c)
	save := func(ch service.Charter, lead string) {
		if !s.CanWrite || actions.SaveCharter == nil {
			return
		}
		savedMsg := i18n.T(c, "assistant_charter_saved")
		ch.Lead = lead
		actions.SaveCharter(s.Host, ch, ch.Revision, func(err error) { tasks.finish(err, savedMsg) })
	}
	closeThen := func(run func()) {
		if closePopover != nil {
			closePopover()
		}
		run()
	}
	var bound []projectNavRow
	for _, proj := range s.CharterProjects {
		if proj.Charter.Lead == row.Key {
			bound = append(bound, proj)
		}
	}
	bind := func() {
		disabled := !s.CanWrite || !slices.ContainsFunc(s.CharterProjects, func(pr projectNavRow) bool { return pr.Charter.Lead != row.Key })
		label := i18n.T(c, "assistant_group_bind_project")
		kit.MenuButton(c.Key("bind-project"), "assistant-card-bind-"+row.Key, func(b ui.Element) {
			kit.IconLook(c, b.Disabled(disabled), icons.Plus, label, "", 24, false)
			b.TextColor(pal.HeadingInk())
		}, func(m *kit.Menu) {
			for _, proj := range s.CharterProjects {
				if proj.Charter.Lead != row.Key && m.Item(proj.Name).Chosen() {
					save(proj.Charter, row.Key)
				}
			}
		}, kit.MenuOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd, MaxHeight: 320})
	}
	inspectorSectionCount(c, "projects", i18n.T(c, "assistant_card_bound_projects"), "", bind, func() {
		for _, proj := range bound {
			project := proj
			renderInspectorRow(c, project.ProjectID.String(), inspectorRow{
				Leading: func() {
					ui.Icon(c.Key("folder"), icons.Folder).FontSize(16).TextColor(pal.HeadingInk())
				},
				Title: project.Name,
				Trailing: func() {
					sourceMoreMenu(c, project.ProjectID.String(), false, func(m *kit.Menu) {
						if m.Item(i18n.T(c, "assistant_records_type_feedback")).Chosen() {
							closeThen(func() {
								p.openProjectFeedbackPanel(c, project.ProjectID, row.Key)
							})
						}
						if m.Item(i18n.T(c, "assistant_contact_configure")).Chosen() && actions.OpenCharterDialog != nil {
							closeThen(func() { actions.OpenCharterDialog(project.ProjectID) })
						}
						if m.Item(i18n.T(c, "assistant_sources_title")).Chosen() && actions.OpenSourcesDialog != nil {
							closeThen(func() { actions.OpenSourcesDialog(project.ProjectID) })
						}
						m.Separator()
						if m.Item(i18n.T(c, "assistant_group_unbind")).Disabled(!s.CanWrite).Chosen() {
							save(project.Charter, service.LeadBot)
						}
					})
				},
			})
		}
		if len(bound) == 0 {
			inspectorEmpty(c, i18n.T(c, "assistant_card_no_projects"))
		}
	})
}

// contactCardDescription is the one line under the name: the contact's own description.
func (p *workbench) contactCardDescription(rec recipient) string {
	if rec.Group == "team" {
		return strings.TrimSpace(p.data.teamDetails[rec.Key].Description)
	}
	return strings.TrimSpace(p.data.roleDetails[rec.Key].Description)
}

func (p *workbench) contactMembersFor(rec recipient) []contactMember {
	if rec.Group != "team" {
		return nil
	}
	meta, ok := p.data.teamDetails[rec.Key]
	if !ok {
		return nil
	}
	var out []contactMember
	for _, m := range meta.Members {
		id := m.String()
		key := "role:" + id
		row := recipientRow{Key: key, ID: id, Group: "role", Name: id}
		if r, exists := p.data.recipient(key); exists {
			row = r.recipientRow
		}
		out = append(out, contactMember{Row: row, Description: strings.TrimSpace(p.data.roleDetails[key].Description)})
	}
	return out
}
