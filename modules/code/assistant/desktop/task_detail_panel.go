package desktop

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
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

const taskDetailPanelKind = "assistant-task"

type taskTabState struct {
	node   protocol.NodeID
	itemID uint64
	title  string
	busy   bool
}

func (p *workbench) taskDetailTabSpec(node protocol.NodeID, itemID uint64, item service.Item, found bool) view.PanelTabSpec {
	title := fmt.Sprintf("#%d", itemID)
	busy := false
	if found {
		if t := strings.TrimSpace(item.Title); t != "" {
			title = fmt.Sprintf("#%d %s", item.ID, t)
		}
		busy = p.itemHasRunningSession(item) || (item.Status == service.InProgress && item.Assignment == (protocol.SessionID{})) || prereviewing(item)
	}
	key := fmt.Sprintf("%s/%d", node.String(), itemID)
	return view.PanelTabSpec{
		Kind:  taskDetailPanelKind,
		Key:   key,
		Title: title,
		Icon:  icons.Tasks,
		Busy:  busy,
		Render: func(c *ui.Context) {
			cur, exists := p.findItem(node, itemID)
			if !exists {
				pal := theme.Of(c)
				ui.Column(c.Key("missing")).Fill().Center().Padding(24).Children(func() {
					ui.Text(c, i18n.T(c, "assistant_task_not_found")).FontSize(14).TextColor(pal.MutedForeground)
				})
				return
			}
			hist := p.taskHistoryFor(node, itemID)
			renderTaskDetail(c, p, cur, hist, false, nil)
		},
		OnClose: func() {
			if p.openTaskTabs != nil {
				delete(p.openTaskTabs, key)
			}
			if p.taskHistory != nil && !p.hasOpenTaskTab(node, itemID) {
				if cur, ok := p.findItem(node, itemID); ok {
					delete(p.taskHistory, taskHistoryKey{node: cur.Node, id: cur.ID})
				}
				delete(p.taskHistory, taskHistoryKey{node: node, id: itemID})
			}
		},
	}
}

// openTaskDetailPanel opens or focuses a task detail tab in the window's right
// panel without navigating away from the current chat or Records page.
func (p *workbench) openTaskDetailPanel(node protocol.NodeID, itemID uint64) bool {
	if itemID == 0 || p.services.OpenPanelTab == nil {
		return false
	}
	if node == (protocol.NodeID{}) {
		node = p.services.Node
	}
	item, found := p.findItem(node, itemID)
	if found {
		p.ensureTaskHistory(item)
	}
	spec := p.taskDetailTabSpec(node, itemID, item, found)
	ok := p.services.OpenPanelTab(spec)
	if ok {
		if p.openTaskTabs == nil {
			p.openTaskTabs = make(map[string]taskTabState)
		}
		p.openTaskTabs[spec.Key] = taskTabState{
			node:   node,
			itemID: itemID,
			title:  spec.Title,
			busy:   spec.Busy,
		}
	}
	return ok
}

func (p *workbench) syncTaskDetailTabs() {
	for key, tab := range p.openTaskTabs {
		item, found := p.findItem(tab.node, tab.itemID)
		if !found {
			if p.loaded && tab.busy {
				spec := p.taskDetailTabSpec(tab.node, tab.itemID, service.Item{}, false)
				if p.services.UpdatePanelTab != nil {
					p.services.UpdatePanelTab(spec)
				}
				tab.title, tab.busy = spec.Title, spec.Busy
				p.openTaskTabs[key] = tab
			}
			continue
		}
		spec := p.taskDetailTabSpec(tab.node, tab.itemID, item, true)
		if spec.Title != tab.title || spec.Busy != tab.busy {
			if p.services.UpdatePanelTab != nil {
				p.services.UpdatePanelTab(spec)
			}
			tab.title, tab.busy = spec.Title, spec.Busy
			p.openTaskTabs[key] = tab
		}
	}
}

func (p *workbench) closeTaskTabs() {
	tabs := p.openTaskTabs
	p.openTaskTabs = nil
	for key := range tabs {
		if p.services.ClosePanelTab != nil {
			p.services.ClosePanelTab(taskDetailPanelKind, key)
		}
	}
	for k := range p.taskHistory {
		if !p.hasOpenTaskTab(k.node, k.id) {
			delete(p.taskHistory, k)
		}
	}
}

func (p *workbench) findItem(node protocol.NodeID, itemID uint64) (service.Item, bool) {
	for _, it := range p.items {
		if it.ID == itemID && (node == (protocol.NodeID{}) || it.Node == node) {
			return it, true
		}
	}
	return service.Item{}, false
}

// contactSessionForItem resolves the active Group or Bot desk session that owns
// this task, along with its contact key, owner display name, and @mention ref.
func (p *workbench) contactSessionForItem(item service.Item) (contactKey string, sessionID protocol.SessionID, ownerName string, ref *view.MessageReference) {
	contactKey = strings.TrimSpace(item.SourceGroup)
	if contactKey == "" {
		contactKey = item.ContactExecutor()
	}
	if contactKey == "" {
		contactKey = sailry
	}
	ownerKey := item.ContactExecutor()
	if ownerKey == "" {
		ownerKey = contactKey
	}
	if r, ok := p.data.recipient(ownerKey); ok {
		ownerName = r.Name
		switch r.Group {
		case "role":
			ref = &view.MessageReference{Kind: "role", ID: r.ID, Label: r.Name}
		case "team":
			ref = &view.MessageReference{Kind: "team", ID: r.ID, Label: r.Name}
		}
	}
	if ownerName == "" {
		ownerName = strings.TrimPrefix(strings.TrimPrefix(ownerKey, "role:"), "team:")
	}
	// The chat the task came from comes first, so the owner answers in the
	// context it was dispatched in even after the boss opened a newer chat.
	if item.Session != (protocol.SessionID{}) && item.Session != item.Assignment {
		if s, ok := p.data.sessions[item.Session]; ok && !s.Archived && s.Project == nil && s.ProjectTask == nil && s.Delegation == nil {
			if target := cmp.Or(deskRecipient(s), associatedRecipient(s)); target != "" && p.ownsConversation(p.scopeFor(target), s) {
				sessionID = item.Session
			}
		}
	}
	scope := p.scopeFor(contactKey)
	if sessionID == (protocol.SessionID{}) {
		if mounted, ok := p.conversations[scope]; ok && mounted.SelectedSession != nil {
			if sid := mounted.SelectedSession(); sid != (protocol.SessionID{}) && sid != item.Assignment {
				if s, ok := p.sessionInScope(scope, sid); ok && !s.Archived {
					sessionID = sid
				}
			}
		}
	}
	if sessionID == (protocol.SessionID{}) {
		if s, ok := p.conversationSession(scope); ok && !s.Archived && s.ID != item.Assignment {
			sessionID = s.ID
		}
	}
	return contactKey, sessionID, ownerName, ref
}

// openItemChat opens the Group or Bot chat that waits on the boss's reply.
func (p *workbench) openItemChat(item service.Item) {
	if (p.visible == nil || !p.visible()) && p.services.OpenPage != nil {
		p.services.OpenPage(string(PageID))
	}
	contactKey, sessionID, _, _ := p.contactSessionForItem(item)
	if sessionID != (protocol.SessionID{}) {
		p.openSession(p.services.Node, sessionID)
		return
	}
	p.selectRecipient(contactKey)
}

func (p *workbench) ensureContactConversation(contactKey string, sessionID protocol.SessionID) (view.Conversation, bool) {
	scope := p.scopeFor(contactKey)
	if mounted, ok := p.conversations[scope]; ok {
		return mounted, true
	}
	rec, ok := p.data.recipient(contactKey)
	if !ok {
		return view.Conversation{}, false
	}
	mounted := p.mountConversation(scope, rec, sessionID)
	_, cached := p.conversations[scope]
	return mounted, cached || mounted.SendMessage != nil || mounted.FillPrompt != nil
}

// sendConfirmShortcut sends confirmation for a waiting delivery ("merge" vs
// general "confirm") into the task's Group/Bot session.
func (p *workbench) sendConfirmShortcut(c *ui.Context, item service.Item, merge bool) {
	contactKey, sessionID, ownerName, ref := p.contactSessionForItem(item)
	prefix := ""
	if ownerName != "" && contactKey != sailry {
		prefix = "@" + ownerName + " "
	}
	msgKey, toastKey := "assistant_boss_confirm_message", "assistant_boss_confirm_sent"
	if merge {
		msgKey, toastKey = "assistant_boss_merge_message", "assistant_boss_merge_sent"
	}
	text := fmt.Sprintf("%s#%d (r%d) %s", prefix, item.ID, item.Revision, i18n.T(c, msgKey))
	var refs []view.MessageReference
	if ref != nil {
		refs = append(refs, *ref)
	}
	refs = append(refs, view.MessageReference{
		Kind:  "entity",
		ID:    fmt.Sprintf("task:%d", item.ID),
		Label: fmt.Sprintf("#%d", item.ID),
	})
	req := view.SendMessageRequest{
		Text:       text,
		References: refs,
	}
	var ok bool
	if sessionID != (protocol.SessionID{}) && p.services.SendMessage != nil {
		ok = p.services.SendMessage(item.Node, sessionID, req)
	}
	if !ok {
		if _, hasRec := p.data.recipient(contactKey); hasRec {
			if sessionID == (protocol.SessionID{}) || p.activeView() != viewRecipient || p.scope() != p.scopeFor(contactKey) || (p.visible != nil && !p.visible()) {
				p.openItemChat(item)
			}
			if p.activeView() != viewRecipient || p.scope() != p.scopeFor(contactKey) {
				p.selectRecipient(contactKey)
			}
			if mounted, exists := p.ensureContactConversation(contactKey, sessionID); exists {
				if mounted.SendMessage != nil {
					ok = mounted.SendMessage(req)
				}
				if !ok && sessionID == (protocol.SessionID{}) && mounted.FillPrompt != nil && mounted.FillPrompt(req.Text) {
					return
				}
			}
		}
	}
	if !ok {
		kit.Toast(c, kit.Failed, i18n.T(c, "assistant_action_unavailable"))
		return
	}
	kit.Toast(c, kit.Done, i18n.T(c, toastKey))
}

func (p *workbench) sendMergeShortcut(c *ui.Context, item service.Item) {
	p.sendConfirmShortcut(c, item, true)
}

// sendContinueShortcut asks the task's owner Bot/group to inspect and resume
// an abnormal or interrupted task from its existing execution progress.
func (p *workbench) sendContinueShortcut(c *ui.Context, item service.Item) {
	contactKey, sessionID, ownerName, ref := p.contactSessionForItem(item)
	prefix := ""
	if ownerName != "" && contactKey != sailry {
		prefix = "@" + ownerName + " "
	}
	text := fmt.Sprintf("%s#%d %s", prefix, item.ID, i18n.T(c, "assistant_boss_continue_message"))
	var refs []view.MessageReference
	if ref != nil {
		refs = append(refs, *ref)
	}
	refs = append(refs, view.MessageReference{
		Kind:  "entity",
		ID:    fmt.Sprintf("task:%d", item.ID),
		Label: fmt.Sprintf("#%d", item.ID),
	})
	req := view.SendMessageRequest{
		Text:       text,
		References: refs,
	}
	var ok bool
	if sessionID != (protocol.SessionID{}) && p.services.SendMessage != nil {
		ok = p.services.SendMessage(item.Node, sessionID, req)
	}
	if !ok {
		if _, hasRec := p.data.recipient(contactKey); hasRec {
			if sessionID == (protocol.SessionID{}) || p.activeView() != viewRecipient || p.scope() != p.scopeFor(contactKey) || (p.visible != nil && !p.visible()) {
				p.openItemChat(item)
			}
			if p.activeView() != viewRecipient || p.scope() != p.scopeFor(contactKey) {
				p.selectRecipient(contactKey)
			}
			if mounted, exists := p.ensureContactConversation(contactKey, sessionID); exists {
				if mounted.SendMessage != nil {
					ok = mounted.SendMessage(req)
				}
				if !ok && mounted.FillPrompt != nil && mounted.FillPrompt(req.Text) {
					return
				}
			}
		}
	}
	if !ok {
		kit.Toast(c, kit.Failed, i18n.T(c, "assistant_action_unavailable"))
		return
	}
	kit.Toast(c, kit.Done, i18n.T(c, "assistant_boss_continue_sent"))
}

func (p *workbench) mergeTaskWorktree(c *ui.Context, item service.Item) {
	if !item.ManagedWorktree || item.Worktree == (protocol.WorktreeID{}) || strings.TrimSpace(item.Branch) == "" || !p.useNodeBoard() {
		p.sendConfirmShortcut(c, item, true)
		return
	}
	tasks := taskUIOf(c)
	branch := strings.TrimSpace(item.Branch)
	merged := i18n.T(c, "assistant_boss_worktree_merged", "branch", branch)
	retained := i18n.T(c, "assistant_boss_worktree_retained", "branch", branch)
	unavailable := i18n.T(c, "assistant_action_unavailable")
	message := merged
	services, ctx := p.services, p.ctx
	p.runAfter(func() error {
		result, err := callNodeBoard[struct {
			Merged          bool `json:"merged"`
			WorktreeRemoved bool `json:"worktree_removed"`
		}](services, ctx, "task_merge_worktree", protocol.ProjectID{}, map[string]any{
			"item":     item.ID,
			"revision": item.Revision,
		})
		if err != nil {
			return err
		}
		if !result.Merged {
			return errors.New(unavailable)
		}
		if !result.WorktreeRemoved {
			message = retained
		}
		return nil
	}, func(err error) {
		tasks.finish(err, message)
	})
}

// fillReworkShortcut fills "@owner #id 返工：" into the contact's composer
// draft and focuses the editor so the boss can add reasons.
func (p *workbench) fillReworkShortcut(c *ui.Context, item service.Item, _ bool) {
	contactKey, sessionID, ownerName, _ := p.contactSessionForItem(item)
	if contactKey != "" {
		p.openItemChat(item)
	}
	prefix := ""
	if ownerName != "" && contactKey != sailry {
		prefix = "@" + ownerName + " "
	}
	draft := fmt.Sprintf("%s#%d %s", prefix, item.ID, i18n.T(c, "assistant_boss_rework_prefix"))
	if sessionID != (protocol.SessionID{}) && p.services.FillSessionDraft != nil {
		if p.services.FillSessionDraft(item.Node, sessionID, draft) {
			return
		}
	}
	if mounted, ok := p.ensureContactConversation(contactKey, sessionID); ok && mounted.FillPrompt != nil {
		if mounted.FillPrompt(draft) {
			return
		}
	}
	kit.Toast(c, kit.Failed, i18n.T(c, "assistant_action_unavailable"))
}

// bossReportSections splits a structured Boss Mode completion report into
// summary, done items ("做了"), skipped items ("没做"), and next step ("下一步").
type bossReportSections struct {
	Summary string
	Done    []string
	Skipped []string
	Next    string
}

func parseBossReportSections(raw string) bossReportSections {
	var out bossReportSections
	text := strings.TrimSpace(raw)
	if text == "" {
		return out
	}
	const (
		secSummary = iota
		secDone
		secSkipped
		secNext
	)
	mode := secSummary
	var summaryLines, nextLines []string
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		cleanHead := strings.TrimRight(strings.TrimLeft(trimmed, "#* "), ":：")
		switch {
		case strings.EqualFold(cleanHead, "做了") || strings.EqualFold(cleanHead, "Done") || strings.EqualFold(cleanHead, "Completed"):
			mode = secDone
			continue
		case strings.EqualFold(cleanHead, "没做") || strings.EqualFold(cleanHead, "未做") || strings.EqualFold(cleanHead, "Skipped") || strings.EqualFold(cleanHead, "Not done"):
			mode = secSkipped
			continue
		case strings.EqualFold(cleanHead, "下一步") || strings.EqualFold(cleanHead, "Next") || strings.EqualFold(cleanHead, "Next step"):
			mode = secNext
			continue
		}
		item := trimListPrefix(trimmed)
		switch mode {
		case secDone:
			if item != "" {
				out.Done = append(out.Done, item)
			}
		case secSkipped:
			if item != "" {
				out.Skipped = append(out.Skipped, item)
			}
		case secNext:
			nextLines = append(nextLines, item)
		default:
			summaryLines = append(summaryLines, trimmed)
		}
	}
	out.Summary = strings.Join(summaryLines, "\n")
	out.Next = strings.Join(nextLines, "\n")
	return out
}

func trimListPrefix(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "* ") || strings.HasPrefix(s, "• ") {
		return strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(s, "- "), "* "), "• "))
	}
	digits := 0
	for i, r := range s {
		if r >= '0' && r <= '9' && digits < 4 {
			digits++
			continue
		}
		if digits > 0 && (r == '.' || r == ')' || r == '、') {
			return strings.TrimSpace(s[i+len(string(r)):])
		}
		break
	}
	return s
}

type taskDisplayState int

const (
	taskStateWaiting taskDisplayState = iota
	taskStateRunning
	taskStateAbnormal
	taskStateDone
	taskStateCancelled
)

// classifyTaskState maps a task and its live execution session into one of the
// canonical Boss Mode states: waiting (待处理), running (执行中), abnormal (异常),
// done (已完成), or cancelled (已取消).
func (p *workbench) classifyTaskState(item service.Item, blocked bool) taskDisplayState {
	if item.Status == service.Done {
		if item.NeedsOwnerReview() {
			return taskStateWaiting
		}
		return taskStateDone
	}
	if item.Status == service.Cancelled {
		return taskStateCancelled
	}
	if item.Status == service.Failed {
		if p != nil && p.itemHasRunningSession(item) {
			return taskStateRunning
		}
		return taskStateAbnormal
	}
	if itemNeedsOwnerAction(item) || blocked {
		return taskStateWaiting
	}
	if p != nil && p.itemHasRunningSession(item) {
		return taskStateRunning
	}
	if prereviewing(item) || item.PreReviewStatus == service.PreReviewPending {
		return taskStateRunning
	}
	if p != nil && item.Assignment != (protocol.SessionID{}) {
		if live, ok := p.lookupLiveSession(item.Assignment); ok {
			switch activityKind(live, true) {
			case "failed", "interrupted", "cancelled", "paused":
				return taskStateAbnormal
			case "approval", "input":
				return taskStateWaiting
			}
		}
	}
	if item.Status == service.InProgress || item.Status == service.InReview {
		return taskStateRunning
	}
	if item.Assignment != (protocol.SessionID{}) {
		return taskStateRunning
	}
	return taskStateWaiting
}

// bossTaskStatusBadge is a task's state pill. blocked marks a task held up
// by an open approval, decision or blocker of the owner's.
func (p *workbench) bossTaskStatusBadgeFor(c *ui.Context, item service.Item, blocked bool) (label string, fg, bg ui.Color) {
	pal := theme.Of(c)
	switch p.classifyTaskState(item, blocked) {
	case taskStateWaiting:
		return i18n.T(c, "assistant_status_waiting"), pal.Warning, pal.Warning.Alpha(0.14)
	case taskStateAbnormal:
		return i18n.T(c, "assistant_status_abnormal"), pal.Danger, pal.Danger.Alpha(0.14)
	case taskStateRunning:
		if prereviewing(item) || item.PreReviewStatus == service.PreReviewPending {
			return i18n.T(c, "assistant_boss_status_prereview"), pal.Primary, pal.Primary.Alpha(0.12)
		}
		return i18n.T(c, "assistant_status_in_progress"), pal.Primary, pal.Primary.Alpha(0.12)
	case taskStateDone:
		return i18n.T(c, "assistant_status_done"), pal.Success, pal.Success.Alpha(0.14)
	case taskStateCancelled:
		return i18n.T(c, "assistant_status_cancelled"), pal.MutedForeground, pal.Secondary
	default:
		return i18n.T(c, "assistant_status_waiting"), pal.Warning, pal.Warning.Alpha(0.14)
	}
}

func bossTaskStatusBadge(c *ui.Context, item service.Item, blocked bool) (label string, fg, bg ui.Color) {
	var p *workbench
	return p.bossTaskStatusBadgeFor(c, item, blocked)
}

const legacyEnglishPreReviewFallback = "Auto pre-review did not complete; please review before merging."

func resolvedOwnerAction(item service.Item) string {
	if strings.TrimSpace(item.OwnerAsk) == legacyEnglishPreReviewFallback {
		return service.OwnerActionReply
	}
	switch strings.ToLower(strings.TrimSpace(item.OwnerAction)) {
	case service.OwnerActionMerge:
		if item.ManagedWorktree && strings.TrimSpace(item.Branch) != "" {
			return service.OwnerActionMerge
		}
		return service.OwnerActionReply
	case service.OwnerActionReply:
		return service.OwnerActionReply
	default:
		if item.ManagedWorktree && strings.TrimSpace(item.Branch) != "" {
			return service.OwnerActionMerge
		}
		return service.OwnerActionConfirm
	}
}

func localizedOwnerAsk(c *ui.Context, raw string) string {
	s := strings.TrimSpace(raw)
	if s == legacyEnglishPreReviewFallback {
		return i18n.T(c, "assistant_boss_prereview_fallback")
	}
	return s
}

// prereviewing reports a delivery its Bot or Group still checks before
// asking the owner to accept it.
func prereviewing(item service.Item) bool {
	_, desk := item.HasDeskOwner()
	return item.Status == service.InReview && desk && !item.NeedsOwnerReview()
}

// itemOpenInbox is the newest open approval, decision or blocker holding up
// item.
func (p *workbench) itemOpenInbox(item service.Item) (service.InboxItem, bool) {
	var found service.InboxItem
	ok := false
	if item.Status == service.Done || item.Status == service.Cancelled {
		return found, false
	}
	for _, inb := range p.inbox {
		if inb.State != service.InboxOpen || inb.Item != item.ID ||
			inb.Kind != service.InboxBlocked && inb.Kind != service.InboxDecision && inb.Kind != service.InboxApproval {
			continue
		}
		if !ok || inb.CreatedAt > found.CreatedAt {
			found, ok = inb, true
		}
	}
	return found, ok
}

// renderTaskDetail renders the Boss Mode task detail body, shared between the
// right-panel tab and the Records page. Its layout follows
// plans/boss-mode/boss-flow.html (.td): a state pill with the task's number,
// the title, one muted line of who, where and when, the owner's ask, the
// summary, then ruled sections.
func renderTaskDetail(c *ui.Context, p *workbench, item service.Item, history []service.TaskRecord, fromRecords bool, _ func()) {
	pal := theme.Of(c)
	faint := pal.HeadingInk()
	hold, blocked := p.itemOpenInbox(item)
	ui.Scroll(c.Key(fmt.Sprintf("task-detail-%d", item.ID))).Fill().Children(func() {
		ui.Column(c.Key("body")).FillWidth().Padding(20, 22, 28, 22).Children(func() {
			ui.Row(c.Key("top")).FillWidth().MinHeight(28).AlignItems(ui.Center).Gap(8).Children(func() {
				taskState := p.classifyTaskState(item, blocked)
				label, fg, bg := p.bossTaskStatusBadgeFor(c, item, blocked)
				running := taskState == taskStateRunning && (p.itemHasRunningSession(item) || prereviewing(item) || item.PreReviewStatus == service.PreReviewPending)
				ui.Row(c.Key("status")).Height(24).PaddingX(9).Radius(12).Gap(6).Background(bg).AlignItems(ui.Center).Shrink(0).Children(func() {
					if running {
						kit.Loader(c, 12)
					} else {
						ui.Box(c.Key("dot")).Size(6, 6).Radius(3).Background(fg)
					}
					ui.Text(c, label).FontSize(14).TextColor(fg).SingleLine()
				})
				ui.Text(c.Key("id"), fmt.Sprintf("#%d", item.ID)).FontSize(14).Font("monospace").TextColor(faint).SingleLine().Shrink(0)
				ui.Spacer(c)
				if !item.Finished() && p.projection.CanWrite && item.Node == p.services.Node {
					sourceMoreMenu(c, "task-more", false, func(m *kit.Menu) {
						if m.Item(i18n.T(c, "assistant_task_cancel")).Danger().Chosen() {
							p.cancelTask(c, item)
						}
					})
				}
			})

			ui.Text(c.Key("title"), item.Title).FontSize(18).FontWeight(600).LineHeight(1.4).TextColor(pal.Foreground).FillWidth().Margin(10, 0, 0, 0)

			// Who, where and when on one muted line, parted by dots.
			ui.Row(c.Key("by")).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Margin(8, 0, 0, 0).Children(func() {
				sep := func(key string) { ui.Box(c.Key(key)).Size(3, 3).Radius(1.5).Background(faint) }
				first := true
				part := func(key string, draw func()) {
					if !first {
						sep(key + "-sep")
					}
					first = false
					draw()
				}
				ownerKey := cmp.Or(item.ContactExecutor(), item.SourceGroup)
				if r, ok := p.data.recipient(ownerKey); ok {
					part("owner", func() {
						ui.Row(c.Key("owner")).Gap(6).AlignItems(ui.Center).Children(func() {
							renderAvatarAt(c, r.recipientRow, 20)
							ui.Text(c, r.displayName(c)).FontSize(14).TextColor(faint).SingleLine()
						})
					})
				} else if name := p.recordContactDisplayName(c, ownerKey); name != "" {
					part("owner", func() {
						ui.Text(c.Key("owner"), name).FontSize(14).TextColor(faint).SingleLine()
					})
				}
				if projName := p.projectNameFor(item.Project); projName != "" {
					part("proj", func() { ui.Text(c.Key("proj"), projName).FontSize(14).TextColor(faint).SingleLine() })
				}
				if branch := strings.TrimSpace(item.Branch); branch != "" {
					part("branch", func() {
						ui.Row(c.Key("branch")).Gap(4).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, icons.GitBranch).FontSize(13).TextColor(faint)
							ui.Text(c, branch).FontSize(14).Font("monospace").TextColor(faint).SingleLine()
						})
					})
				}
				if item.UpdatedAt > 0 {
					part("at", func() {
						ui.Text(c.Key("at"), kit.FormatTimestampMs(item.UpdatedAt)).FontSize(14).FontFeatures("tnum").TextColor(faint).SingleLine()
					})
				}
			})

			if linked := p.linkedSessionsForItem(item); len(linked) > 0 {
				renderTaskLinkedSessionsCard(c, p, item, linked)
			}

			if parent, children := p.relatedHierarchyForItem(item); parent != nil || len(children) > 0 {
				renderTaskHierarchyCard(c, p, parent, children)
			}

			// Abnormal / stopped execution banner: explain what failed and let
			// the owner ask the responsible Bot to continue or inspect the session.
			if p.classifyTaskState(item, blocked) == taskStateAbnormal {
				reason := cmp.Or(strings.TrimSpace(item.FailureReason), i18n.T(c, "assistant_boss_abnormal_default"))
				ui.Column(c.Key("abnormal")).FillWidth().Padding(12, 14).Gap(6).Radius(12).Margin(18, 0, 0, 0).
					Background(pal.Danger.Alpha(0.06)).Border(1, pal.Danger.Alpha(0.35)).Children(func() {
					ui.Row(c.Key("abn-head")).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Icon(c.Key("icon"), icons.TriangleAlert).FontSize(14).TextColor(pal.Danger)
						ui.Text(c, i18n.T(c, "assistant_boss_abnormal_title")).FontSize(14).FontWeight(500).TextColor(pal.Danger).SingleLine()
					})
					ui.Text(c.Key("abn-body"), reason).FontSize(14).LineHeight(1.6).TextColor(pal.Foreground).FillWidth()
					ui.Row(c.Key("abn-actions")).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Margin(4, 0, 0, 0).Children(func() {
						primaryButton(c, "continue", i18n.T(c, "assistant_boss_continue_task")).
							OnClick(func() { p.sendContinueShortcut(c, item) })
						if item.Assignment != (protocol.SessionID{}) && p.services.OpenSession != nil {
							node, sid := cmp.Or(item.ExecutionNode, item.Node), item.Assignment
							kit.Secondary(c.Key("view-session"), i18n.T(c, "assistant_boss_view_session")).
								OnClick(func() { p.openSessionPanel(c, node, sid) })
						}
					})
				})
			} else if needs := itemNeedsOwnerAction(item); needs || blocked {
				ask := cmp.Or(localizedOwnerAsk(c, item.OwnerAsk), strings.TrimSpace(item.NeedsInput), i18n.T(c, "assistant_boss_waiting_default"))
				if !needs {
					ask = cmp.Or(strings.TrimSpace(hold.Body), strings.TrimSpace(hold.Title), ask)
				}
				actionKind := resolvedOwnerAction(item)
				ui.Column(c.Key("ask")).FillWidth().Padding(12, 14).Gap(4).Radius(12).Margin(18, 0, 0, 0).
					Background(pal.Warning.Alpha(0.06)).Border(1, pal.Warning.Alpha(0.35)).Children(func() {
					ui.Row(c.Key("ask-head")).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, askIcon).FontSize(14).TextColor(pal.Warning)
						head := i18n.T(c, "assistant_boss_needs_your_decision")
						if name := p.itemExecutorName(c, item); name != "" {
							head = i18n.T(c, "assistant_boss_waiting_on", "name", name)
							if !needs && hold.Kind == service.InboxApproval {
								head = i18n.T(c, "assistant_boss_waiting_approval", "name", name)
							}
						}
						ui.Text(c, head).FontSize(14).FontWeight(500).TextColor(pal.Warning).SingleLine()
					})
					if needs {
						ui.Text(c.Key("ask-body"), ask).FontSize(14).LineHeight(1.6).TextColor(pal.Foreground).FillWidth()
					} else {
						// A hold's body is Markdown; its link to the run is the button below.
						kit.Markdown(c.Key("ask-body"), plainEmphasis(flattenHeadings(withoutSessionLinks(ask))), kit.MarkdownProps{Variant: kit.MarkdownChat}).FillWidth()
					}
					// Action buttons follow the owner Bot's declared action kind:
					// merge -> [Merge][Rework], confirm -> [Confirm done][Rework],
					// reply -> [Reply] only.
					ui.Row(c.Key("ask-actions")).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Margin(8, 0, 0, 0).Children(func() {
						if item.Status == service.InReview && item.NeedsOwnerReview() {
							if actionKind == service.OwnerActionReply {
								kit.Secondary(c.Key("reply"), i18n.T(c, "assistant_boss_reply")).OnClick(func() { p.openItemChat(item) })
								return
							}
							if actionKind == service.OwnerActionMerge {
								primaryButton(c, "merge", i18n.T(c, "assistant_boss_merge")).
									OnClick(func() { p.mergeTaskWorktree(c, item) })
							} else {
								primaryButton(c, "confirm", i18n.T(c, "assistant_boss_confirm")).
									OnClick(func() { p.sendConfirmShortcut(c, item, false) })
							}
							kit.Secondary(c.Key("rework"), i18n.T(c, "assistant_boss_rework")).
								OnClick(func() { p.fillReworkShortcut(c, item, fromRecords) })
							ui.Spacer(c)
							reply := ui.ButtonBase(c.Key("reply")).Label(i18n.T(c, "assistant_boss_reply_in_chat")).Gap(2).AlignItems(ui.Center).
								Cursor(ui.CursorPointer).TextColor(pal.MutedForeground).OnClick(func() { p.openItemChat(item) })
							if reply.Hovered() {
								reply.TextColor(pal.Foreground)
							}
							reply.Children(func() {
								ui.Text(c, i18n.T(c, "assistant_boss_reply_in_chat")).FontSize(14).SingleLine()
								ui.Icon(c, icons.ChevronRight).FontSize(14)
							})
							return
						}
						if !needs && hold.Kind == service.InboxApproval && hold.Session != (protocol.SessionID{}) {
							node, sid := p.services.Node, hold.Session
							primaryButton(c, "approve", i18n.T(c, "assistant_boss_go_approve")).
								OnClick(func() { p.openSessionLink(c, node, sid) })
							return
						}
						kit.Secondary(c.Key("reply"), i18n.T(c, "assistant_boss_reply")).OnClick(func() { p.openItemChat(item) })
					})
				})
			} else if prereviewing(item) || item.PreReviewStatus == service.PreReviewPending {
				// Not the owner's turn yet: say who checks the delivery first.
				owner, _ := item.HasDeskOwner()
				name := p.recordContactDisplayName(c, owner)
				ui.Column(c.Key("prereview")).FillWidth().Margin(18, 0, 0, 0).Children(func() {
					kit.Alert(c, "prereview-alert", kit.Info, i18n.T(c, "assistant_boss_prereview_note", "name", name), nil)
				})
			}

			reportSource := cmp.Or(strings.TrimSpace(item.Delivery), strings.TrimSpace(item.Progress))
			if explicitSections := item.ReportSections.Items(); len(explicitSections) > 0 {
				renderStructuredTaskSections(c, "report-sections", explicitSections, true)
			} else {
				parsed := parseBossReportSections(reportSource)
				hasStructuredBossReport := len(parsed.Done) > 0 || len(parsed.Skipped) > 0 || parsed.Next != ""
				summaryText := parsed.Summary
				if summaryText == "" && !hasStructuredBossReport {
					summaryText = strings.TrimSpace(item.Description)
				}
				if !hasStructuredBossReport {
					if sections, ok := parseStructuredTaskSections(summaryText); ok {
						renderStructuredTaskSections(c, "structured-summary", sections, strings.TrimSpace(item.Delivery) != "")
					} else if summaryText != "" {
						ui.Column(c.Key("summary")).FillWidth().Margin(20, 0, 0, 0).Children(func() {
							kit.Markdown(c.Key("md"), flattenHeadings(summaryText), kit.MarkdownProps{Variant: kit.MarkdownChat}).FillWidth()
						})
					}
				} else {
					if summaryText != "" {
						ui.Column(c.Key("summary")).FillWidth().Margin(20, 0, 0, 0).Children(func() {
							kit.Markdown(c.Key("md"), flattenHeadings(summaryText), kit.MarkdownProps{Variant: kit.MarkdownChat}).FillWidth()
						})
					}
					if len(parsed.Done) > 0 {
						renderTaskDetailSection(c, "done", i18n.T(c, "assistant_boss_done_list"), len(parsed.Done), func() {
							renderNumberedList(c, "done-list", parsed.Done, false)
						})
					}
					if len(parsed.Skipped) > 0 {
						renderTaskDetailSection(c, "skipped", i18n.T(c, "assistant_boss_skipped_list"), len(parsed.Skipped), func() {
							renderNumberedList(c, "skipped-list", parsed.Skipped, true)
						})
					}
					if parsed.Next != "" {
						renderTaskDetailSection(c, "next", i18n.T(c, "assistant_boss_next_step"), 0, func() {
							ui.Text(c.Key("text"), parsed.Next).FontSize(14).LineHeight(1.6).TextColor(pal.Foreground).FillWidth()
						})
					}
				}
			}
			if critLines := item.AcceptanceCriteria.Items(); len(critLines) > 0 {
				renderTaskDetailSection(c, "criteria", i18n.T(c, "assistant_task_acceptance"), len(critLines), func() {
					renderNumberedList(c, "criteria-list", critLines, false)
				})
			}
			if visible := filterBossTaskTimeline(history); len(visible) > 0 {
				renderTaskTimeline(c, i18n.T(c, "assistant_boss_timeline"), p.classifyTaskState(item, blocked), visible)
			}
		})
	})
}

// primaryButton is Kit's primary button with its label drawn: Primary
// itself only names it.
func primaryButton(c *ui.Context, key, label string) ui.Element {
	return kit.Primary(c.Key(key), label, false).Children(func() { ui.Text(c, label).FontSize(14).SingleLine() })
}

type linkedTaskSession struct {
	node       protocol.NodeID
	id         protocol.SessionID
	title      string
	kind       string
	startedAt  int64
	finishedAt int64
	updatedAt  int64
	order      uint64
	isSubagent bool
	actor      recipientRow
	hasActor   bool
}

func isRunningActivityKind(kind string) bool {
	switch kind {
	case "running", "stopping", "queued", "background":
		return true
	default:
		return false
	}
}

func sessionLastActivityAt(s view.Session, fallback int64) int64 {
	if run := s.Activity.Run; run != nil {
		if run.FinishedMs != nil && *run.FinishedMs > 0 {
			return *run.FinishedMs
		}
		if run.StartedMs != nil && *run.StartedMs > 0 {
			return *run.StartedMs
		}
	}
	return fallback
}

func (p *workbench) lookupLiveSession(id protocol.SessionID) (view.Session, bool) {
	if id == (protocol.SessionID{}) {
		return view.Session{}, false
	}
	if s := p.data.cardSessions[id]; s != nil {
		return *s, true
	}
	if s, ok := p.data.sessions[id]; ok {
		return s, true
	}
	return view.Session{}, false
}

func (p *workbench) linkedSessionActor(item service.Item, s view.Session, isSubagent bool) (recipientRow, bool) {
	roleRow := func(id protocol.RoleID) (recipientRow, bool) {
		if id == (protocol.RoleID{}) {
			return recipientRow{}, false
		}
		if rec, ok := p.data.recipient("role:" + id.String()); ok {
			return rec.recipientRow, true
		}
		for _, prof := range s.Roles.Profiles {
			if prof.ID == id {
				row := recipientRow{Group: "role", ID: prof.ID.String(), Name: strings.TrimSpace(prof.Name)}
				if prof.Appearance != nil {
					row.Icon = prof.Appearance.Icon
				}
				if row.Icon == "" {
					row.Icon = kit.BotAvatarFor(prof.ID.String())
				}
				if row.Name == "" {
					row.nameKey = "assistant_boss_subagent_badge"
				}
				return row, true
			}
		}
		return recipientRow{
			Group:   "role",
			ID:      id.String(),
			Icon:    kit.BotAvatarFor(id.String()),
			nameKey: "assistant_boss_subagent_badge",
		}, true
	}
	if s.Delegation != nil && *s.Delegation != nil && (*s.Delegation).Role != nil {
		if row, ok := roleRow(*(*s.Delegation).Role); ok {
			return row, true
		}
	}
	if len(s.Roles.Profiles) == 1 {
		if row, ok := roleRow(s.Roles.Profiles[0].ID); ok {
			return row, true
		}
	}
	if s.Association != nil || p.data.origins[s.ID].Target != "" {
		if row, ok := p.speakerRow(s); ok && (!isSubagent || (row.Group != "team" && row.Group != groupRecipientKind)) {
			return row, true
		}
	}
	if isSubagent {
		if rec, ok := p.data.recipient(item.Target); ok && rec.Group != "team" && rec.Group != groupRecipientKind {
			return rec.recipientRow, true
		}
		return recipientRow{
			Group:   "role",
			ID:      s.ID.String(),
			Icon:    kit.BotAvatarFor(s.ID.String()),
			nameKey: "assistant_boss_subagent_badge",
		}, true
	}
	return recipientRow{}, false
}

func (p *workbench) linkedSessionsForItem(item service.Item) []linkedTaskSession {
	execNode := item.Node
	if item.ExecutionNode != (protocol.NodeID{}) {
		execNode = item.ExecutionNode
	}
	seen := make(map[protocol.SessionID]bool)
	var out []linkedTaskSession
	appendLive := func(s view.Session, isSubagent bool) {
		if s.ID == (protocol.SessionID{}) || seen[s.ID] {
			return
		}
		seen[s.ID] = true
		kind := activityKind(s, true)
		if kind == "" && item.Status == service.InProgress && !isSubagent && s.Activity.Run == nil {
			kind = "queued"
		}
		title := strings.TrimSpace(s.Activity.Title)
		actor, hasActor := p.linkedSessionActor(item, s, isSubagent)
		var startedAt, finishedAt int64
		if run := s.Activity.Run; run != nil {
			if run.StartedMs != nil && *run.StartedMs > 0 {
				startedAt = *run.StartedMs
			}
			if run.FinishedMs != nil && *run.FinishedMs > 0 {
				finishedAt = *run.FinishedMs
			}
		}
		out = append(out, linkedTaskSession{
			node:       execNode,
			id:         s.ID,
			title:      title,
			kind:       kind,
			startedAt:  startedAt,
			finishedAt: finishedAt,
			updatedAt:  sessionLastActivityAt(s, item.UpdatedAt),
			order:      s.CreationOrder,
			isSubagent: isSubagent,
			actor:      actor,
			hasActor:   hasActor,
		})
	}
	if item.Assignment != (protocol.SessionID{}) {
		if live, ok := p.lookupLiveSession(item.Assignment); ok {
			appendLive(live, false)
		} else {
			seen[item.Assignment] = true
			fallbackKind := ""
			switch item.Status {
			case service.InProgress:
				fallbackKind = "running"
			case service.Done:
				fallbackKind = "completed"
			case service.Cancelled:
				fallbackKind = "cancelled"
			}
			out = append(out, linkedTaskSession{
				node:      execNode,
				id:        item.Assignment,
				title:     strings.TrimSpace(item.Title),
				kind:      fallbackKind,
				updatedAt: item.UpdatedAt,
			})
		}
	}
	var extras []view.Session
	for _, s := range p.data.cardSessions {
		if s == nil || seen[s.ID] {
			continue
		}
		if item.Assignment != (protocol.SessionID{}) && s.Delegation != nil && *s.Delegation != nil && (*s.Delegation).Session == item.Assignment {
			extras = append(extras, *s)
			continue
		}
		if item.WorkID != (protocol.RequestID{}) && s.ProjectTask != nil && s.ProjectTask.Task != nil && *s.ProjectTask.Task == item.WorkID {
			extras = append(extras, *s)
		}
	}
	slices.SortFunc(extras, func(a, b view.Session) int {
		return cmp.Compare(a.CreationOrder, b.CreationOrder)
	})
	for _, s := range extras {
		appendLive(s, s.Delegation != nil && *s.Delegation != nil)
	}
	return out
}

func (p *workbench) itemHasRunningSession(item service.Item) bool {
	if item.Status == service.Done || item.Status == service.Cancelled {
		return false
	}
	for _, s := range p.linkedSessionsForItem(item) {
		if isRunningActivityKind(s.kind) {
			return true
		}
	}
	return false
}

func taskSessionStatusPresentation(c *ui.Context, kind string) (label string, tone ui.Color, spinning bool) {
	pal := theme.Of(c)
	switch kind {
	case "running", "stopping", "queued", "background":
		// The leading spinner already communicates live execution; omitting the
		// trailing "Running" label avoids text flicker during turn transitions.
		return "", pal.Primary, true
	case "approval", "input":
		return i18n.T(c, "assistant_session_status_waiting"), pal.Warning, false
	case "failed", "interrupted", "paused":
		return i18n.T(c, "assistant_session_status_failed"), pal.Danger, false
	case "completed":
		return i18n.T(c, "assistant_session_status_done"), pal.Success, false
	case "cancelled":
		return i18n.T(c, "assistant_session_status_stopped"), pal.MutedForeground, false
	default:
		return "", pal.MutedForeground, false
	}
}

func (p *workbench) itemSubagentCounts(item service.Item) (running, total int) {
	for _, s := range p.linkedSessionsForItem(item) {
		if !s.isSubagent {
			continue
		}
		total++
		if isRunningActivityKind(s.kind) {
			running++
		}
	}
	return running, total
}

func (p *workbench) relatedHierarchyForItem(item service.Item) (parent *service.Item, children []service.Item) {
	if p == nil {
		return nil, nil
	}
	for i := range p.items {
		cand := p.items[i]
		if cand.Node != item.Node || cand.ID == item.ID {
			continue
		}
		if item.ParentTask != (protocol.RequestID{}) && cand.WorkID == item.ParentTask {
			copied := cand
			parent = &copied
		}
		if item.WorkID != (protocol.RequestID{}) && cand.ParentTask == item.WorkID {
			children = append(children, cand)
		}
	}
	slices.SortFunc(children, func(a, b service.Item) int { return cmp.Compare(a.ID, b.ID) })
	return parent, children
}

func renderTaskHierarchyCard(c *ui.Context, p *workbench, parent *service.Item, children []service.Item) {
	pal := theme.Of(c)
	faint := pal.HeadingInk()
	renderRow := func(key string, it service.Item) {
		_, blocked := p.itemOpenInbox(it)
		_, tone, _ := p.bossTaskStatusBadgeFor(c, it, blocked)
		running := p.classifyTaskState(it, blocked) == taskStateRunning && p.itemHasRunningSession(it)
		row := ui.ButtonBase(c.Key(key)).Label(it.Title).FillWidth().MinWidth(0).
			Padding(6, 8).Radius(8).Gap(8).AlignItems(ui.Center).Cursor(ui.CursorPointer).
			OnClick(func() { p.openTaskDetailPanel(it.Node, it.ID) })
		if row.Hovered() {
			row.Background(pal.Hover)
		}
		row.Children(func() {
			ui.Row(c.Key("st")).Size(14, 14).Center().Shrink(0).Children(func() {
				if running {
					kit.Loader(c, 12)
				} else {
					ui.Box(c.Key("dot")).Size(7, 7).Radius(3.5).Background(tone)
				}
			})
			ui.Text(c.Key("id"), fmt.Sprintf("#%d", it.ID)).FontSize(12).Font("monospace").TextColor(faint).SingleLine().Shrink(0)
			ui.Text(c.Key("title"), it.Title).FontSize(14).TextColor(pal.Foreground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
			ui.Icon(c.Key("open"), icons.ChevronRight).FontSize(14).TextColor(faint).Shrink(0)
		})
	}
	ui.Column(c.Key("task-hierarchy")).FillWidth().Padding(10, 12).Gap(6).Radius(12).Margin(12, 0, 0, 0).
		Background(pal.Foreground.Alpha(0.03)).Border(1, pal.Border).Children(func() {
		if parent != nil {
			ui.Text(c.Key("parent-label"), i18n.T(c, "assistant_boss_parent_task")).FontSize(14).TextColor(faint).SingleLine()
			renderRow(fmt.Sprintf("parent-%d", parent.ID), *parent)
		}
		if len(children) > 0 {
			ui.Row(c.Key("children-head")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c.Key("children-label"), i18n.T(c, "assistant_boss_subtasks")).FontSize(14).TextColor(faint).SingleLine()
				ui.Text(c.Key("children-count"), fmt.Sprintf("%d", len(children))).FontSize(14).TextColor(faint).SingleLine()
			})
			ui.Column(c.Key("children-list")).FillWidth().Gap(2).Children(func() {
				for _, ch := range children {
					renderRow(fmt.Sprintf("child-%d", ch.ID), ch)
				}
			})
		}
	})
}

func renderTaskLinkedSessionsCard(c *ui.Context, p *workbench, item service.Item, sessions []linkedTaskSession) {
	pal := theme.Of(c)
	faint := pal.HeadingInk()
	ui.Column(c.Key("linked-sessions")).FillWidth().Padding(10, 12).Gap(6).Radius(12).Margin(14, 0, 0, 0).
		Background(pal.Foreground.Alpha(0.03)).Border(1, pal.Border).Children(func() {
		ui.Row(c.Key("head")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("label"), i18n.T(c, "assistant_boss_linked_sessions")).FontSize(14).TextColor(faint).SingleLine()
			if len(sessions) > 1 {
				ui.Text(c.Key("count"), fmt.Sprintf("%d", len(sessions))).FontSize(12).TextColor(faint).SingleLine()
			}
		})
		ui.Column(c.Key("list")).FillWidth().Gap(2).Children(func() {
			for i, s := range sessions {
				sess := s
				title := sess.title
				if title == "" {
					title = cmp.Or(strings.TrimSpace(item.Title), i18n.T(c, "assistant_session_tab"))
				}
				_, tone, spinning := taskSessionStatusPresentation(c, sess.kind)
				rowKey := fmt.Sprintf("sess-%d-%s", i, sess.id.String())
				row := ui.ButtonBase(c.Key(rowKey)).Label(title).FillWidth().MinWidth(0).
					Radius(8).Gap(10).AlignItems(ui.Center).Cursor(ui.CursorPointer).
					OnClick(func() { p.openSessionPanel(c, sess.node, sess.id) })
				if sess.isSubagent {
					row.Padding(6, 8, 6, 22)
				} else {
					row.Padding(7, 8)
				}
				if row.Hovered() {
					row.Background(pal.Hover)
				}
				row.Children(func() {
					ui.Row(c.Key("icon")).Size(16, 16).Center().Shrink(0).Children(func() {
						switch {
						case spinning:
							kit.Loader(c, 13)
						case sess.kind == "approval" || sess.kind == "input":
							ui.Icon(c, askIcon).FontSize(14).TextColor(tone)
						case sess.kind == "completed":
							ui.Icon(c, icons.Check).FontSize(14).TextColor(tone)
						case sess.kind == "failed" || sess.kind == "interrupted" || sess.kind == "paused":
							ui.Icon(c, icons.TriangleAlert).FontSize(14).TextColor(tone)
						default:
							ui.Box(c.Key("dot")).Size(7, 7).Radius(3.5).Background(tone)
						}
					})
					if sess.isSubagent && sess.hasActor {
						actor := sess.actor
						actorName := strings.TrimSpace(actor.displayName(c))
						ui.Row(c.Key("actor")).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
							renderAvatarAt(c, actor, 18)
							if actorName != "" {
								ui.Text(c.Key("name"), actorName).FontSize(14).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…").MaxWidth(104).Shrink(0)
							}
						})
					}
					ui.Text(c.Key("title"), title).FontSize(14).TextColor(pal.Foreground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
					if runtimeText := linkedSessionRuntime(sess); runtimeText != "" {
						ui.Text(c.Key("at"), runtimeText).FontSize(12).FontFeatures("tnum").TextColor(pal.SecondaryInk()).SingleLine().Shrink(0)
					}
					ui.Icon(c.Key("open"), icons.ChevronRight).FontSize(14).TextColor(faint).Shrink(0)
				})
			}
		})
	})
}

// plainEmphasis reads a line that is only bold as plain text: in the
// ask's narrow box a section name needs no accent.
func plainEmphasis(md string) string {
	lines := strings.Split(md, "\n")
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if len(t) > 4 && strings.HasPrefix(t, "**") && strings.HasSuffix(t, "**") && !strings.Contains(t[2:len(t)-2], "**") {
			lines[i] = t[2 : len(t)-2]
		}
	}
	return strings.Join(lines, "\n")
}

// withoutSessionLinks drops the lines that only link to a session.
func withoutSessionLinks(md string) string {
	lines := strings.Split(md, "\n")
	lines = slices.DeleteFunc(lines, func(line string) bool {
		line = strings.TrimSpace(line)
		return strings.HasPrefix(line, "[") && strings.HasSuffix(line, ")") && strings.Contains(line, "](sailry-session://")
	})
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// flattenHeadings keeps a report's Markdown headings at body size: a
// summary is read in a narrow panel, not as a document.
func flattenHeadings(md string) string {
	lines := strings.Split(md, "\n")
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " ")
		if strings.HasPrefix(trimmed, "#") {
			if text := strings.TrimSpace(strings.TrimLeft(trimmed, "#")); text != "" {
				lines[i] = "**" + text + "**"
			}
		}
	}
	return strings.Join(lines, "\n")
}

// filterBossTaskTimeline keeps the milestones of a task, newest first; the
// routine progress updates stay in the conversation.
func filterBossTaskTimeline(records []service.TaskRecord) []service.TaskRecord {
	out := make([]service.TaskRecord, 0, len(records))
	for _, r := range records {
		switch r.Kind {
		case service.RecordCreated, service.RecordMoved, service.RecordDelivered, service.RecordAccepted, service.RecordReturned, service.RecordNeedsInput, service.RecordInputAnswered:
			out = append(out, r)
		case service.RecordNodeWork:
			switch r.WorkState {
			case protocol.ProjectTaskWorkSubmitted, protocol.ProjectTaskWorkNeedsInput, protocol.ProjectTaskWorkFailed:
				out = append(out, r)
			case protocol.ProjectTaskWorkInProgress:
				if r.PreviousStatus == service.Todo && r.Status == service.InProgress {
					out = append(out, r)
				}
			}
		case service.RecordEdited:
			// Legacy MarkNeedsInputWithDelta records were stored as RecordEdited
			// with Status=InProgress and the waiting question in Text.
			if r.Status == service.InProgress && strings.TrimSpace(r.Text) != "" {
				out = append(out, r)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b service.TaskRecord) int { return cmp.Compare(b.At, a.At) })
	return deduplicateTimelineRecords(out)
}

func timelineRecordCategory(r service.TaskRecord) string {
	switch r.Kind {
	case service.RecordCreated:
		return "created"
	case service.RecordDelivered:
		return "delivered"
	case service.RecordAccepted:
		return "accepted"
	case service.RecordReturned:
		return "returned"
	case service.RecordNeedsInput:
		return "needs_input"
	case service.RecordInputAnswered:
		return "input_answered"
	case service.RecordEdited:
		if r.Status == service.InProgress && strings.TrimSpace(r.Text) != "" {
			return "needs_input"
		}
		return "updated"
	case service.RecordNodeWork:
		switch r.WorkState {
		case protocol.ProjectTaskWorkSubmitted:
			return "delivered"
		case protocol.ProjectTaskWorkNeedsInput:
			return "needs_input"
		case protocol.ProjectTaskWorkFailed:
			return "failed"
		case protocol.ProjectTaskWorkInProgress:
			return "started"
		default:
			return "updated"
		}
	case service.RecordMoved:
		return "moved:" + string(r.Status)
	default:
		return "updated"
	}
}

func timelineRecordNote(rec service.TaskRecord) string {
	var raw string
	switch rec.Kind {
	case service.RecordReturned, service.RecordNeedsInput, service.RecordInputAnswered:
		raw = rec.Text
	case service.RecordEdited:
		if rec.Status == service.InProgress {
			raw = rec.Text
		}
	case service.RecordMoved:
		if rec.Status == service.Failed {
			raw = rec.Text
		}
	case service.RecordNodeWork:
		if rec.WorkState == protocol.ProjectTaskWorkNeedsInput || rec.WorkState == protocol.ProjectTaskWorkFailed {
			raw = rec.Text
		}
	}
	return cleanTimelineNote(raw)
}

// deduplicateTimelineRecords collapses consecutive redundant milestones
// (such as double delivered/needs_input emissions or status moves redundant
// with an adjacent accept/return/deliver) while preserving distinct rounds.
func deduplicateTimelineRecords(sorted []service.TaskRecord) []service.TaskRecord {
	if len(sorted) <= 1 {
		return sorted
	}
	out := make([]service.TaskRecord, 0, len(sorted))
	for _, r := range sorted {
		cat := timelineRecordCategory(r)
		note := timelineRecordNote(r)
		if len(out) > 0 {
			prev := out[len(out)-1]
			prevCat := timelineRecordCategory(prev)
			prevNote := timelineRecordNote(prev)
			// Collapse consecutive identical categories when they carry no distinct note.
			if cat == prevCat && (note == "" || prevNote == "" || note == prevNote) {
				if prevNote == "" && note != "" {
					out[len(out)-1] = r
				}
				continue
			}
			// Drop a bare delivered milestone immediately preceding accepted in the same handoff.
			if prevCat == "accepted" && cat == "delivered" && note == "" {
				continue
			}
			// Drop a bare RecordMoved that echoes the immediately preceding milestone status.
			if r.Kind == service.RecordMoved && note == "" && sameTimelineStatus(r.Status, prevCat) {
				continue
			}
			if prev.Kind == service.RecordMoved && prevNote == "" && sameTimelineStatus(prev.Status, cat) {
				out[len(out)-1] = r
				continue
			}
		}
		out = append(out, r)
	}
	return out
}

func sameTimelineStatus(status service.Status, cat string) bool {
	switch status {
	case service.Done:
		return cat == "accepted"
	case service.InReview:
		return cat == "delivered"
	case service.InProgress:
		return cat == "started" || cat == "returned" || cat == "input_answered"
	case service.Failed:
		return cat == "failed"
	default:
		return false
	}
}

var (
	timelineMDLinkRe   = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	timelineFullSHARe  = regexp.MustCompile(`\b([0-9a-f]{40})\b`)
	timelineCodeSpanRe = regexp.MustCompile("`([^`]+)`")
	timelineBoldRe     = regexp.MustCompile(`\*\*([^*]+)\*\*`)
)

// cleanTimelineNote converts raw Markdown links, full 40-char commit SHAs,
// inline code fences, and multi-line whitespace into clean human-readable copy.
func cleanTimelineNote(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = timelineMDLinkRe.ReplaceAllString(s, "$1")
	s = timelineCodeSpanRe.ReplaceAllString(s, "$1")
	s = timelineBoldRe.ReplaceAllString(s, "$1")
	s = timelineFullSHARe.ReplaceAllStringFunc(s, func(sha string) string {
		if len(sha) > 7 {
			return sha[:7]
		}
		return sha
	})
	return strings.Join(strings.Fields(s), " ")
}

// renderTaskDetailSection is a section under a hairline: its muted heading
// with a faint count, then its body.
func renderTaskDetailSection(c *ui.Context, key, heading string, count int, body func()) {
	pal := theme.Of(c)
	ui.Column(c.Key(key)).FillWidth().Gap(8).Margin(18, 0, 0, 0).Padding(14, 0, 0, 0).
		BorderWidth(1, 0, 0, 0).BorderColor(pal.Border).Children(func() {
		ui.Row(c.Key("h")).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, heading).FontSize(14).FontWeight(500).TextColor(pal.MutedForeground).SingleLine()
			if count > 0 {
				ui.Text(c.Key("n"), fmt.Sprint(count)).FontSize(14).TextColor(pal.HeadingInk()).SingleLine()
			}
		})
		body()
	})
}

func renderNumberedList(c *ui.Context, key string, items []string, muted bool) {
	pal := theme.Of(c)
	ink := pal.Foreground.Alpha(0.86)
	if muted {
		ink = pal.MutedForeground
	}
	ui.Column(c.Key(key)).FillWidth().Gap(8).Children(func() {
		for i, line := range items {
			ui.Row(c.Key(i)).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
				ui.Box(c.Key("n")).Size(20, 20).Radius(6).Margin(1, 0, 0, 0).Background(pal.Foreground.Alpha(0.06)).Center().Shrink(0).Children(func() {
					ui.Text(c, fmt.Sprint(i+1)).FontSize(12).TextColor(pal.MutedForeground).SingleLine()
				})
				ui.Text(c.Key("t"), line).FontSize(14).LineHeight(1.6).TextColor(ink).Grow(1).Shrink(1).MinWidth(0)
			})
		}
	})
}

const timelineDefaultLimit = 5

// renderTaskTimeline renders the task's milestones inside a cohesive subtle
// card with a continuous vertical timeline rail and clean muted notes aligned
// directly under each milestone title.
func renderTaskTimeline(c *ui.Context, label string, currentState taskDisplayState, records []service.TaskRecord) {
	pal := theme.Of(c)
	faint := pal.HeadingInk()
	card := ui.Column(c.Key("timeline")).Role(ui.RoleList).Label(label).FillWidth().Shrink(0).
		Margin(18, 0, 0, 0).Padding(12, 14).Gap(10).Radius(12).
		Background(pal.Foreground.Alpha(0.025)).Border(1, pal.Border.Alpha(0.75))
	showAll := ui.Local(card, "show-all", func() bool { return false })
	visible := records
	folded := len(records) > timelineDefaultLimit
	if folded && !*showAll {
		visible = records[:timelineDefaultLimit]
	}
	card.Children(func() {
		ui.Row(c.Key("head")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("label"), label).FontSize(14).FontWeight(500).TextColor(faint).SingleLine()
			if len(records) > 1 {
				ui.Text(c.Key("count"), fmt.Sprint(len(records))).FontSize(12).TextColor(faint).SingleLine()
			}
		})
		ui.Column(c.Key("items")).FillWidth().Children(func() {
			for i, r := range visible {
				rec := r
				latest := i == 0
				last := i == len(visible)-1
				note := timelineRecordNote(rec)
				dotTone := pal.MutedForeground.Alpha(0.45)
				showHalo := false
				if latest {
					showHalo = currentState != taskStateCancelled
					switch currentState {
					case taskStateDone:
						dotTone = pal.Success
					case taskStateRunning:
						dotTone = pal.Primary
					case taskStateWaiting:
						dotTone = pal.Warning
					case taskStateAbnormal:
						dotTone = pal.Danger
					case taskStateCancelled:
						dotTone = pal.MutedForeground
					}
				} else if (rec.Kind == service.RecordNodeWork && rec.WorkState == protocol.ProjectTaskWorkFailed) || (rec.Kind == service.RecordMoved && rec.Status == service.Failed) {
					dotTone = pal.Danger.Alpha(0.55)
				}
				titleColor := pal.MutedForeground
				titleWeight := 400
				if latest {
					titleColor = pal.Foreground.Alpha(0.92)
					titleWeight = 500
				}
				ui.Row(c.Key(i)).Role(ui.RoleListItem).FillWidth().Shrink(0).Gap(10).AlignItems(ui.Stretch).Children(func() {
					ui.Column(c.Key("rail")).Width(14).Shrink(0).AlignItems(ui.Center).Children(func() {
						dotSlot := ui.Row(c.Key("dot-slot")).Size(14, 20).Center().Shrink(0)
						dotSlot.Children(func() {
							if showHalo {
								ui.Row(c.Key("halo")).Size(14, 14).Radius(7).Center().Background(dotTone.Alpha(0.16)).Children(func() {
									ui.Box(c.Key("dot")).Size(6, 6).Radius(3).Background(dotTone)
								})
							} else {
								ui.Box(c.Key("dot")).Size(5, 5).Radius(2.5).Background(dotTone)
							}
						})
						if !last {
							ui.Box(c.Key("line")).Width(1).Grow(1).Background(pal.Border.Alpha(0.7))
						}
					})
					pad := float32(12)
					if note != "" {
						pad = 14
					}
					if last {
						pad = 0
					}
					ui.Column(c.Key("content")).Grow(1).Shrink(1).MinWidth(0).Gap(4).Padding(0, 0, pad, 0).Children(func() {
						ui.Row(c.Key("row-head")).FillWidth().MinHeight(20).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c.Key("title"), bossRecordTitle(c, rec)).FontSize(14).FontWeight(titleWeight).TextColor(titleColor).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
							if rec.At > 0 {
								ui.Text(c.Key("at"), kit.FormatTimestampMs(rec.At)).FontSize(12).FontFeatures("tnum").TextColor(pal.SecondaryInk()).SingleLine().Shrink(0)
							}
						})
						if note != "" {
							noteBtn := ui.ButtonBase(c.Key("note-box")).Label(note).FillWidth().MinWidth(0).
								Justify(ui.Start).Cursor(ui.CursorPointer)
							expanded := ui.Local(noteBtn, "expanded", func() bool { return false })
							noteColor := pal.MutedForeground.Alpha(0.82)
							if noteBtn.Hovered() {
								noteColor = pal.Foreground.Alpha(0.88)
							}
							noteBtn.OnClick(func() { *expanded = !*expanded }).Children(func() {
								txt := ui.Text(c.Key("note"), note).FontSize(14).LineHeight(1.5).TextColor(noteColor).FillWidth()
								if !*expanded {
									txt.MaxLines(2).Ellipsis("…")
								}
							})
						}
					})
				})
			}
		})
		if folded {
			toggleLabel := i18n.T(c, "assistant_timeline_show_all", "count", fmt.Sprint(len(records)))
			chevron := icons.ChevronDown
			if *showAll {
				toggleLabel = i18n.T(c, "assistant_timeline_show_less")
				chevron = icons.ChevronUp
			}
			ui.Row(c.Key("toggle-row")).FillWidth().Padding(8, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(pal.Border.Alpha(0.5)).Children(func() {
				toggle := kit.Ghost(c.Key("toggle-all"), toggleLabel, false).Height(26).Padding(0, 6).Gap(4).AlignItems(ui.Center)
				toggle.OnClick(func() { *showAll = !*showAll }).Children(func() {
					ui.Text(c, toggleLabel).FontSize(14).TextColor(pal.MutedForeground).SingleLine()
					ui.Icon(c, chevron).FontSize(12).TextColor(pal.MutedForeground)
				})
			})
		}
	})
}

func linkedSessionRuntime(s linkedTaskSession) string {
	if s.startedAt <= 0 {
		return ""
	}
	if s.finishedAt >= s.startedAt {
		return kit.FormatDuration(time.Duration(s.finishedAt-s.startedAt) * time.Millisecond)
	}
	if isRunningActivityKind(s.kind) {
		return kit.FormatDuration(time.Since(time.UnixMilli(s.startedAt)))
	}
	return ""
}

var (
	viewProcessIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12z"/><circle cx="12" cy="12" r="3"/></svg>`))
	askIcon         = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M7.9 20A9 9 0 1 0 4 16.1L2 22z"/></svg>`))
)

func bossRecordTitle(c *ui.Context, r service.TaskRecord) string {
	switch r.Kind {
	case service.RecordCreated:
		return i18n.T(c, "assistant_task_record_created")
	case service.RecordDelivered:
		return i18n.T(c, "assistant_task_record_delivered")
	case service.RecordAccepted:
		return i18n.T(c, "assistant_task_record_accepted")
	case service.RecordReturned:
		return i18n.T(c, "assistant_task_record_returned")
	case service.RecordNeedsInput:
		return i18n.T(c, "assistant_task_record_needs_input")
	case service.RecordInputAnswered:
		return i18n.T(c, "assistant_task_record_input_answered")
	case service.RecordEdited:
		if r.Status == service.InProgress && strings.TrimSpace(r.Text) != "" {
			return i18n.T(c, "assistant_task_record_needs_input")
		}
		return i18n.T(c, "assistant_task_record_updated")
	case service.RecordNodeWork:
		switch r.WorkState {
		case protocol.ProjectTaskWorkSubmitted:
			return i18n.T(c, "assistant_task_record_delivered")
		case protocol.ProjectTaskWorkNeedsInput:
			return i18n.T(c, "assistant_task_record_needs_input")
		case protocol.ProjectTaskWorkFailed:
			return i18n.T(c, "assistant_task_record_failed")
		case protocol.ProjectTaskWorkInProgress:
			return i18n.T(c, "assistant_task_record_started")
		default:
			return i18n.T(c, "assistant_task_record_updated")
		}
	case service.RecordMoved:
		return i18n.T(c, "assistant_task_record_moved", "status", statusLabel(c, r.Status))
	default:
		return i18n.T(c, "assistant_task_record_updated")
	}
}
