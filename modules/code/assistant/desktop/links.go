package desktop

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type assistantDeepLink struct {
	node     protocol.NodeID
	payload  service.NoticePayload
	WorkID   protocol.RequestID
	switched bool
}

func (p *workbench) currentNode() protocol.NodeID {
	p.linkMu.Lock()
	node := p.linkNode
	p.linkMu.Unlock()
	return node
}

func (p *workbench) setCurrentNode(node protocol.NodeID) {
	p.linkMu.Lock()
	p.linkNode = node
	p.linkMu.Unlock()
}

// assistantLinkRouter routes LinkPage deep links targeting page:code-assistant
// to the active window's workbench, queueing targets that arrive before the
// page becomes visible or loaded.
type assistantLinkRouter struct {
	mu          sync.Mutex
	workbenches []*workbench
	pending     *assistantDeepLink
}

func (r *assistantLinkRouter) register(assembly *native.Assembly) {
	assembly.RegisterLinkHandler(native.LinkRoute{Kind: native.LinkPage, Name: string(PageID)}, r.handle)
	assembly.RegisterLinkHandler(native.LinkRoute{Kind: native.LinkScheme, Name: "sailry-task"}, r.handleTaskScheme)
	assembly.RegisterLinkHandler(native.LinkRoute{Kind: native.LinkScheme, Name: "sailry-inbox"}, r.handleInboxScheme)
	assembly.RegisterLinkHandler(native.LinkRoute{Kind: native.LinkScheme, Name: "sailry-bot"}, r.handleBotScheme)
	assembly.RegisterLinkHandler(native.LinkRoute{Kind: native.LinkScheme, Name: "sailry-session"}, r.handleSessionScheme)
	assembly.RegisterLinkHandler(native.LinkRoute{Kind: native.LinkReference, Name: "entity"}, r.handleEntityReference)
}

func (r *assistantLinkRouter) activeWorkbench() *workbench {
	if r == nil {
		return nil
	}
	var fallback *workbench
	r.mu.Lock()
	for i := len(r.workbenches) - 1; i >= 0; i-- {
		wb := r.workbenches[i]
		if wb == nil {
			continue
		}
		if wb.active && wb.visible != nil && wb.visible() {
			r.mu.Unlock()
			return wb
		}
		if fallback == nil {
			fallback = wb
		}
	}
	r.mu.Unlock()
	return fallback
}

func (r *assistantLinkRouter) workbenchFor(node protocol.NodeID) *workbench {
	if r == nil {
		return nil
	}
	var recipient *workbench
	r.mu.Lock()
	for i := len(r.workbenches) - 1; i >= 0; i-- {
		wb := r.workbenches[i]
		if wb == nil {
			continue
		}
		if node != (protocol.NodeID{}) && wb.currentNode() == node {
			recipient = wb
			break
		}
		if recipient == nil {
			recipient = wb
		}
	}
	r.mu.Unlock()
	return recipient
}

func (r *assistantLinkRouter) openTaskItem(node protocol.NodeID, itemID uint64, project string) {
	if itemID == 0 {
		return
	}
	wb := r.workbenchFor(node)
	wbVisible := wb != nil && wb.visible != nil && wb.visible()
	if wb != nil && wb.active && wbVisible && (node == (protocol.NodeID{}) || wb.services.Node == node) {
		for _, item := range wb.items {
			if item.ID == itemID && item.Node == wb.services.Node {
				wb.openItem(item)
				return
			}
		}
	}
	dl := assistantDeepLink{node: node, payload: service.NoticePayload{Item: itemID, Project: project}}
	if wb != nil {
		wb.queueDeepLink(dl)
		if !wbVisible && wb.services.OpenPage != nil {
			wb.services.OpenPage(string(PageID))
		}
		return
	}
	r.mu.Lock()
	copyDL := dl
	r.pending = &copyDL
	r.mu.Unlock()
}

func (r *assistantLinkRouter) handleTaskScheme(c *ui.Context, target native.LinkTarget, _ native.LinkActions) error {
	wb := r.workbenchFor(target.Node)
	if id, _, ok := resolveTaskSchemeItem(wb, target.Node, target.URL); ok && id != 0 {
		r.openTaskItem(target.Node, id, "")
		return nil
	}
	if uuidStr, ok := parseTaskSchemeUUID(target.URL); ok {
		var workID protocol.RequestID
		_ = workID.UnmarshalText([]byte(uuidStr))
		if wb != nil && (target.Node == (protocol.NodeID{}) || wb.currentNode() == target.Node) {
			var sid protocol.SessionID
			if err := sid.UnmarshalText([]byte(uuidStr)); err == nil && sid != (protocol.SessionID{}) {
				if _, exists := wb.data.sessions[sid]; exists || wb.data.cardSessions[sid] != nil {
					r.openSessionLink(c, target.Node, sid)
					return nil
				}
			}
		}
		if workID != (protocol.RequestID{}) && (wb == nil || !wb.active || !wb.loaded || (target.Node != (protocol.NodeID{}) && target.Node != wb.currentNode())) {
			dl := assistantDeepLink{node: target.Node, WorkID: workID}
			if wb != nil {
				wbVisible := wb.visible != nil && wb.visible()
				wb.queueDeepLink(dl)
				if !wbVisible && wb.services.OpenPage != nil {
					wb.services.OpenPage(string(PageID))
				}
				return nil
			}
			r.mu.Lock()
			copyDL := dl
			r.pending = &copyDL
			r.mu.Unlock()
			return nil
		}
	}
	return &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "invalid task link"}
}

func (r *assistantLinkRouter) openTriageItem(node protocol.NodeID, triageID uint64, project string) {
	if triageID == 0 {
		return
	}
	wb := r.workbenchFor(node)
	wbVisible := wb != nil && wb.visible != nil && wb.visible()
	if wb != nil && wb.active && wb.loaded && wbVisible && (node == (protocol.NodeID{}) || wb.services.Node == node) {
		var projectID protocol.ProjectID
		if raw := strings.TrimSpace(project); raw != "" {
			if parsed, err := protocol.ParseProjectID(raw); err == nil {
				projectID = parsed
			}
		}
		wb.routeTriageOrInboxID(triageID, projectID)
		return
	}
	dl := assistantDeepLink{node: node, payload: service.NoticePayload{Tab: "triage", Item: triageID, Project: project}}
	if wb != nil {
		wb.queueDeepLink(dl)
		if !wbVisible && wb.services.OpenPage != nil {
			wb.services.OpenPage(string(PageID))
		}
		return
	}
	r.mu.Lock()
	copyDL := dl
	r.pending = &copyDL
	r.mu.Unlock()
}

func (r *assistantLinkRouter) handleInboxScheme(_ *ui.Context, target native.LinkTarget, _ native.LinkActions) error {
	id, ok := parseInboxSchemeID(target.URL)
	if !ok {
		return &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "invalid inbox link"}
	}
	r.openTriageItem(target.Node, id, "")
	return nil
}

func (r *assistantLinkRouter) handleBotScheme(_ *ui.Context, target native.LinkTarget, _ native.LinkActions) error {
	key, ok := parseBotSchemeKey(target.URL)
	if !ok {
		return &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "invalid bot link"}
	}
	wb := r.workbenchFor(target.Node)
	if wb == nil {
		return nil
	}
	if base := wb.hosts.base.Node; base != (protocol.NodeID{}) && wb.services.Node != base {
		wb.switchHost(base, nil)
	}
	// On the page a link shows the contact's profile over the chat it was
	// read in; from elsewhere it opens the contact's chat.
	if wb.visible != nil && wb.visible() && wb.showContactProfile(key) {
		return nil
	}
	wb.selectRecipient(key)
	if (wb.visible == nil || !wb.visible()) && wb.services.OpenPage != nil {
		wb.services.OpenPage(string(PageID))
	}
	return nil
}

func (r *assistantLinkRouter) openSessionLink(c *ui.Context, node protocol.NodeID, sessionID protocol.SessionID) {
	if sessionID == (protocol.SessionID{}) {
		return
	}
	wb := r.workbenchFor(node)
	if wb == nil {
		return
	}
	wb.openSessionLink(c, node, sessionID)
}

func (p *workbench) openSessionLink(c *ui.Context, node protocol.NodeID, sessionID protocol.SessionID) {
	if sessionID == (protocol.SessionID{}) {
		return
	}
	if node == (protocol.NodeID{}) {
		node = p.services.Node
	}
	if p.isDeskSession(node, sessionID) {
		p.openSession(node, sessionID)
		if (p.visible == nil || !p.visible()) && p.services.OpenPage != nil {
			p.services.OpenPage(string(PageID))
		}
		return
	}
	if node == p.services.Node {
		if p.services.SessionExists != nil {
			if exists, known := p.services.SessionExists(node, sessionID); known && !exists {
				target := p.data.origins[sessionID].Target
				for _, binding := range p.bindings {
					if binding.Scope.Node == node && binding.Session == sessionID {
						target = binding.Scope.Target
						break
					}
				}
				if target == "" {
					for _, item := range p.items {
						if item.Node == node && item.Session == sessionID && item.Assignment != sessionID && item.SourceGroup != "" {
							target = item.SourceGroup
							break
						}
					}
				}
				if target != "" && p.focusContactSession(target, sessionID) {
					if (p.visible == nil || !p.visible()) && p.services.OpenPage != nil {
						p.services.OpenPage(string(PageID))
					}
					return
				}
			}
		}
		for _, item := range p.items {
			if item.Node == node && item.Assignment == sessionID && item.ExecutionNode != (protocol.NodeID{}) {
				node = item.ExecutionNode
				break
			}
		}
	}
	p.openSessionPanel(c, node, sessionID)
}

func (r *assistantLinkRouter) handleSessionScheme(c *ui.Context, target native.LinkTarget, _ native.LinkActions) error {
	id, ok := parseSessionSchemeID(target.URL)
	if !ok {
		return &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "invalid session link"}
	}
	r.openSessionLink(c, target.Node, id)
	return nil
}

func (r *assistantLinkRouter) handleEntityReference(_ *ui.Context, target native.LinkTarget, _ native.LinkActions) error {
	payload, ok := protocol.DataAs[protocol.ConversationReferenceTargetEntityPayload](target.Reference.Target.Data)
	if !ok {
		return &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "unsupported entity reference"}
	}
	id, err := strconv.ParseUint(strings.TrimSpace(payload.ID), 10, 64)
	if err != nil || id == 0 {
		return &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "invalid entity reference id"}
	}
	switch payload.Type {
	case "task":
		r.openTaskItem(target.Node, id, payload.Project)
		return nil
	case "triage":
		r.openTriageItem(target.Node, id, payload.Project)
		return nil
	default:
		return &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "unsupported entity reference"}
	}
}

func (r *assistantLinkRouter) attach(p *workbench) {
	if r == nil || p == nil {
		return
	}
	if p.currentNode() == (protocol.NodeID{}) && p.services.Node != (protocol.NodeID{}) {
		p.setCurrentNode(p.services.Node)
	}
	var deliver *assistantDeepLink
	r.mu.Lock()
	if !slices.Contains(r.workbenches, p) {
		r.workbenches = append(r.workbenches, p)
	}
	pNode := p.currentNode()
	if r.pending != nil && (r.pending.node == (protocol.NodeID{}) || pNode == (protocol.NodeID{}) || r.pending.node == pNode) {
		dl := *r.pending
		r.pending = nil
		deliver = &dl
	}
	r.mu.Unlock()
	if deliver != nil {
		p.queueDeepLink(*deliver)
	}
}

func (r *assistantLinkRouter) detach(p *workbench) {
	if r == nil || p == nil {
		return
	}
	r.mu.Lock()
	r.workbenches = slices.DeleteFunc(r.workbenches, func(cur *workbench) bool { return cur == p })
	r.mu.Unlock()
}

// handle decodes the notice payload without touching *ui.Context so OS
// notification clicks (which pass a nil context) route safely.
func (r *assistantLinkRouter) handle(_ *ui.Context, target native.LinkTarget, _ native.LinkActions) error {
	var payload service.NoticePayload
	if raw := bytes.TrimSpace(target.Payload); len(raw) > 0 {
		_ = json.Unmarshal(raw, &payload)
	}
	if strings.TrimSpace(payload.Session) == "" && strings.TrimSpace(target.Session) != "" {
		payload.Session = strings.TrimSpace(target.Session)
	}
	dl := assistantDeepLink{node: target.Node, payload: payload}

	var recipient *workbench
	r.mu.Lock()
	for i := len(r.workbenches) - 1; i >= 0; i-- {
		wb := r.workbenches[i]
		if wb == nil {
			continue
		}
		if target.Node != (protocol.NodeID{}) && wb.currentNode() == target.Node {
			recipient = wb
			break
		}
		if recipient == nil {
			recipient = wb
		}
	}
	if recipient == nil {
		copyDL := dl
		r.pending = &copyDL
	}
	r.mu.Unlock()

	if recipient != nil {
		recipient.queueDeepLink(dl)
	}
	return nil
}

func (p *workbench) queueDeepLink(dl assistantDeepLink) {
	p.linkMu.Lock()
	copyDL := dl
	p.pendingLink = &copyDL
	p.linkMu.Unlock()
	p.storeDirty.Store(true)
	p.invalidate()
}

func (p *workbench) hasPendingDeepLink() bool {
	p.linkMu.Lock()
	has := p.pendingLink != nil
	p.linkMu.Unlock()
	return has
}

func (p *workbench) takePendingDeepLink() (assistantDeepLink, bool) {
	p.linkMu.Lock()
	defer p.linkMu.Unlock()
	if p.pendingLink == nil {
		return assistantDeepLink{}, false
	}
	dl := *p.pendingLink
	p.pendingLink = nil
	return dl, true
}

func (p *workbench) applyPendingDeepLink() {
	if !p.hasPendingDeepLink() {
		return
	}
	// Wait for the initial or triggered command_center_list read to finish so
	// charters, reports, and board items are populated before routing.
	if p.reloading || p.mutating {
		return
	}
	if !p.loaded && p.err == nil && (p.store != nil || p.useNodeBoard()) {
		return
	}
	dl, ok := p.takePendingDeepLink()
	if !ok {
		return
	}
	p.applyDeepLink(dl)
}

func (p *workbench) focusTaskContact(itemID uint64, sessionID protocol.SessionID, recipientKey string, projectID protocol.ProjectID) {
	if sessionID != (protocol.SessionID{}) && p.isDeskSession(p.services.Node, sessionID) {
		p.openSession(p.services.Node, sessionID)
		return
	}
	ck := strings.TrimSpace(recipientKey)
	if item, ok := p.findItem(p.services.Node, itemID); ok {
		if item.Session != (protocol.SessionID{}) && item.Session != item.Assignment && p.isDeskSession(p.services.Node, item.Session) {
			p.openSession(p.services.Node, item.Session)
			return
		}
		if ck == "" {
			ck = cmp.Or(strings.TrimSpace(item.SourceGroup), item.ContactExecutor())
		}
		if projectID == (protocol.ProjectID{}) {
			projectID = item.Project
		}
	}
	if ck == "" && projectID != (protocol.ProjectID{}) {
		if ch, ok := p.charterFor(projectID); ok {
			lead := strings.TrimSpace(ch.Lead)
			if strings.HasPrefix(lead, "role:") || strings.HasPrefix(lead, "team:") {
				ck = lead
			}
		}
	}
	if ck != "" {
		if resolved, _, ok := resolveBotSchemeRecipient(p, ck); ok {
			p.selectRecipient(resolved)
		}
	}
}

func (p *workbench) routeTriageOrInboxID(id uint64, projectID protocol.ProjectID) {
	for _, tr := range p.triage {
		if tr.ID != id || projectID != (protocol.ProjectID{}) && tr.Project != projectID {
			continue
		}
		switch {
		case tr.CardID != 0 && tr.Status != service.TriageDismissed:
			p.focusTaskContact(tr.CardID, protocol.SessionID{}, "", tr.Project)
			p.openTaskDetailPanel(p.services.Node, tr.CardID)
		default:
			p.showRecords("")
			charter, _ := p.charterFor(tr.Project)
			p.openRecordPanel(feedbackRecord(tr, p.projectNameFor(tr.Project), charter.Lead), p.actions)
		}
		return
	}
	for _, inb := range p.inbox {
		if inb.ID != id || projectID != (protocol.ProjectID{}) && inb.Project != projectID {
			continue
		}
		switch {
		case inb.Item != 0:
			p.focusTaskContact(inb.Item, inb.Session, inb.Recipient, inb.Project)
			p.openTaskDetailPanel(p.services.Node, inb.Item)
		case inb.Session != (protocol.SessionID{}) && (inb.Kind != service.InboxApproval || inb.State == service.InboxOpen):
			p.openSessionLink(nil, p.services.Node, inb.Session)
		default:
			p.openApprovalRecord(inb)
		}
		return
	}
	p.showRecords("")
}

func (p *workbench) applyDeepLink(dl assistantDeepLink) {
	if dl.node != (protocol.NodeID{}) && dl.node != p.services.Node {
		if dl.switched || !hostConnected(p.hosts.base, dl.node) {
			return
		}
		dl.switched = true
		p.switchHost(dl.node, func() { p.queueDeepLink(dl) })
		return
	}
	payload := dl.payload
	var projectID protocol.ProjectID
	if raw := strings.TrimSpace(payload.Project); raw != "" {
		if parsed, err := protocol.ParseProjectID(raw); err == nil {
			projectID = parsed
		}
	}
	var sessionID protocol.SessionID
	if raw := strings.TrimSpace(payload.Session); raw != "" {
		var parsed protocol.SessionID
		if err := parsed.UnmarshalText([]byte(raw)); err == nil {
			sessionID = parsed
		}
	}
	if dl.WorkID != (protocol.RequestID{}) && payload.Item == 0 {
		uuidStr := dl.WorkID.String()
		for _, item := range p.items {
			if item.Node != p.services.Node {
				continue
			}
			if (item.WorkID != (protocol.RequestID{}) && item.WorkID == dl.WorkID) ||
				(item.Assignment != (protocol.SessionID{}) && item.Assignment.String() == uuidStr) {
				payload.Item = item.ID
				if projectID == (protocol.ProjectID{}) {
					projectID = item.Project
				}
				break
			}
		}
		if payload.Item == 0 && sessionID == (protocol.SessionID{}) {
			var sid protocol.SessionID
			if err := sid.UnmarshalText([]byte(uuidStr)); err == nil && sid != (protocol.SessionID{}) {
				if _, exists := p.data.sessions[sid]; exists || p.data.cardSessions[sid] != nil {
					sessionID = sid
				}
			}
		}
	}
	var recipientKey string
	var matchedInbox *service.InboxItem
	if payload.InboxID != 0 {
		for i := range p.inbox {
			if p.inbox[i].ID == payload.InboxID {
				matchedInbox = &p.inbox[i]
				break
			}
		}
		if matchedInbox != nil {
			if payload.Item == 0 && matchedInbox.Item != 0 {
				payload.Item = matchedInbox.Item
			}
			if sessionID == (protocol.SessionID{}) && matchedInbox.Session != (protocol.SessionID{}) &&
				(matchedInbox.Kind != service.InboxApproval || matchedInbox.State == service.InboxOpen) {
				sessionID = matchedInbox.Session
			}
			if strings.TrimSpace(matchedInbox.Recipient) != "" {
				recipientKey = strings.TrimSpace(matchedInbox.Recipient)
			}
			if projectID == (protocol.ProjectID{}) && matchedInbox.Project != (protocol.ProjectID{}) {
				projectID = matchedInbox.Project
			}
			if payload.Kind == "" && matchedInbox.Kind != "" {
				payload.Kind = string(matchedInbox.Kind)
			}
		}
	}
	p.openedActivity = activityTarget{}
	p.pendingFocus = protocol.SessionID{}

	switch {
	case payload.Tab == "triage" && payload.Item != 0:
		p.routeTriageOrInboxID(payload.Item, projectID)

	case payload.Item != 0:
		p.focusTaskContact(payload.Item, sessionID, recipientKey, projectID)
		p.openTaskDetailPanel(p.services.Node, payload.Item)

	case payload.Kind == string(service.InboxBrief) || payload.Tab == "reports" || payload.Tab == "activity":
		p.showRecords(recipientKey)

	case sessionID != (protocol.SessionID{}) && (matchedInbox == nil || matchedInbox.Kind != service.InboxApproval || matchedInbox.State == service.InboxOpen):
		p.openSessionLink(nil, p.services.Node, sessionID)

	case matchedInbox != nil && matchedInbox.Kind == service.InboxApproval && matchedInbox.State != service.InboxOpen:
		p.openApprovalRecord(*matchedInbox)

	case recipientKey != "":
		if resolved, _, ok := resolveBotSchemeRecipient(p, recipientKey); ok {
			p.selectRecipient(resolved)
		} else if matchedInbox != nil && matchedInbox.Kind == service.InboxApproval {
			p.openApprovalRecord(*matchedInbox)
		} else {
			p.showRecords("")
		}

	case projectID != (protocol.ProjectID{}):
		if charter, hasCharter := p.charterFor(projectID); hasCharter {
			lead := strings.TrimSpace(charter.Lead)
			if strings.HasPrefix(lead, "role:") || strings.HasPrefix(lead, "team:") {
				if resolved, _, ok := resolveBotSchemeRecipient(p, lead); ok {
					p.selectRecipient(resolved)
					return
				}
			}
			p.selectRecipient(sailry)
			return
		}
		p.showRecords("")

	default:
		if matchedInbox != nil && matchedInbox.Kind == service.InboxApproval {
			p.openApprovalRecord(*matchedInbox)
		} else {
			p.showRecords("")
		}
	}
}
