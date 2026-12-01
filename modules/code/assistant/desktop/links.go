package desktop

import (
	"bytes"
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

func (r *assistantLinkRouter) handleTaskScheme(_ *ui.Context, target native.LinkTarget, _ native.LinkActions) error {
	wb := r.workbenchFor(target.Node)
	if id, _, ok := resolveTaskSchemeItem(wb, target.Node, target.URL); ok && id != 0 {
		r.openTaskItem(target.Node, id, "")
		return nil
	}
	if uuidStr, ok := parseTaskSchemeUUID(target.URL); ok && wb != nil {
		var sid protocol.SessionID
		if err := sid.UnmarshalText([]byte(uuidStr)); err == nil && sid != (protocol.SessionID{}) {
			if _, exists := wb.data.sessions[sid]; exists || wb.data.cardSessions[sid] != nil {
				r.openSessionLink(target.Node, sid)
				return nil
			}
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
	if wb != nil && wb.active && wbVisible && (node == (protocol.NodeID{}) || wb.services.Node == node) {
		var projectID protocol.ProjectID
		if raw := strings.TrimSpace(project); raw != "" {
			if parsed, err := protocol.ParseProjectID(raw); err == nil {
				projectID = parsed
			}
		}
		if projectID == (protocol.ProjectID{}) {
			for _, item := range wb.triage {
				if item.ID == triageID {
					projectID = item.Project
					break
				}
			}
		}
		wb.openFeedback(projectID, "issue-"+strconv.FormatUint(triageID, 10))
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
	if target.Node != (protocol.NodeID{}) && target.Node != wb.services.Node {
		if !hostConnected(wb.hosts.base, target.Node) {
			return nil
		}
		wb.switchHost(target.Node, nil)
		if wb.services.Node != target.Node {
			return nil
		}
	}
	wb.selectRecipient(key)
	if (wb.visible == nil || !wb.visible()) && wb.services.OpenPage != nil {
		wb.services.OpenPage(string(PageID))
	}
	return nil
}

func (r *assistantLinkRouter) openSessionLink(node protocol.NodeID, sessionID protocol.SessionID) {
	if sessionID == (protocol.SessionID{}) {
		return
	}
	wb := r.workbenchFor(node)
	if wb == nil {
		return
	}
	if node == (protocol.NodeID{}) {
		node = wb.services.Node
	}
	if node == wb.services.Node {
		if session, ok := wb.data.sessions[sessionID]; ok {
			isDesk := false
			target := deskRecipient(session)
			if wb.matchesProjectHistory(wb.scopeFor(sailry), session) || target != "" && wb.matchesProjectHistory(wb.scopeFor(target), session) {
				isDesk = true
			} else if assocTarget := associatedRecipient(session); assocTarget != "" && wb.ownsConversation(sessionScope(node, session, assocTarget), session) {
				isDesk = true
			} else {
				for _, b := range wb.bindings {
					if b.Ready && b.Session == sessionID && wb.ownsConversation(b.Scope, session) {
						isDesk = true
						break
					}
				}
			}
			if isDesk {
				wb.openSession(node, sessionID)
				if (wb.visible == nil || !wb.visible()) && wb.services.OpenPage != nil {
					wb.services.OpenPage(string(PageID))
				}
				return
			}
		}
	}
	if wb.services.OpenSession != nil {
		wb.services.OpenSession(node, sessionID)
	}
}

func (r *assistantLinkRouter) handleSessionScheme(_ *ui.Context, target native.LinkTarget, _ native.LinkActions) error {
	id, ok := parseSessionSchemeID(target.URL)
	if !ok {
		return &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "invalid session link"}
	}
	r.openSessionLink(target.Node, id)
	return nil
}

func (p *workbench) openInlineLink(dest string) {
	dest = strings.TrimSpace(dest)
	if dest == "" {
		return
	}
	target := native.LinkTarget{Node: p.services.Node, URL: dest}
	switch {
	case strings.HasPrefix(strings.ToLower(dest), "sailry-task:"):
		if p.router != nil {
			_ = p.router.handleTaskScheme(nil, target, native.LinkActions{})
		}
	case strings.HasPrefix(strings.ToLower(dest), "sailry-inbox:"):
		if p.router != nil {
			_ = p.router.handleInboxScheme(nil, target, native.LinkActions{})
		}
	case strings.HasPrefix(strings.ToLower(dest), "sailry-bot:"):
		if p.router != nil {
			_ = p.router.handleBotScheme(nil, target, native.LinkActions{})
		}
	case strings.HasPrefix(strings.ToLower(dest), "sailry-session:"):
		if p.router != nil {
			_ = p.router.handleSessionScheme(nil, target, native.LinkActions{})
		}
	}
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
	p.openedActivity = activityTarget{}
	p.pendingFocus = protocol.SessionID{}
	p.revealed = false

	switch {
	case payload.Tab == "triage" && payload.Item != 0:
		if projectID == (protocol.ProjectID{}) {
			for _, item := range p.triage {
				if item.ID == payload.Item {
					projectID = item.Project
					break
				}
			}
		}
		p.openFeedback(projectID, "issue-"+strconv.FormatUint(payload.Item, 10))
	case payload.Kind == string(service.InboxReview) && payload.Item != 0:
		p.showBoard()
		if projectID != (protocol.ProjectID{}) {
			p.boardFilter = projectID.String()
		}
		p.boardItem = payload.Item
	case payload.Kind == string(service.InboxBrief) || payload.Tab == "reports" || payload.Tab == "activity":
		p.showInbox()
		p.focusActivity(projectID, inboxReports)

	case payload.Item != 0 && payload.Session == "":
		if p.visible != nil && p.visible() && p.activeView() != viewBoard {
			for _, item := range p.items {
				if item.ID == payload.Item && item.Node == p.services.Node {
					p.boardItem = payload.Item
					return
				}
			}
			return
		}
		p.showBoard()
		if projectID != (protocol.ProjectID{}) {
			p.boardFilter = projectID.String()
		}
		p.boardItem = payload.Item

	case projectID != (protocol.ProjectID{}):
		if charter, hasCharter := p.charterFor(projectID); hasCharter {
			p.focusLeadSession(charter, sessionID)
			return
		}
		if payload.Item != 0 {
			p.view, p.board = viewBoard, true
			p.boardItem = payload.Item
			return
		}
		p.view, p.board = viewInbox, false
		p.boardItem = 0

	case payload.Item != 0:
		p.view, p.board = viewBoard, true
		p.boardItem = payload.Item

	default:
		p.view, p.board = viewInbox, false
		p.boardItem = 0
	}
}
