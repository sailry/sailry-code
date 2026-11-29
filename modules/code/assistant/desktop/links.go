package desktop

import (
	"bytes"
	"encoding/json"
	"slices"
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
	case (payload.Kind == string(service.InboxReview) || payload.Tab == "squad_flow") && payload.Item != 0:
		if projectID != (protocol.ProjectID{}) {
			if _, hasCharter := p.charterFor(projectID); hasCharter {
				p.selectedProject = projectID
				p.projectTab = projectTabBoard
				p.view, p.board = viewProject, false
				p.boardItem = payload.Item
				return
			}
		}
		if filter, filtered := p.projectByKey(p.boardFilter); filtered && projectID != (protocol.ProjectID{}) && filter.id != projectID {
			p.boardFilter = boardAllProjects
		}
		p.view, p.board = viewBoard, true
		p.boardItem = payload.Item

	case (payload.Kind == string(service.InboxBrief) || payload.Tab == "reports" || payload.Tab == string(projectTabActivity)) && projectID != (protocol.ProjectID{}):
		if _, hasCharter := p.charterFor(projectID); hasCharter {
			if p.selectedProject != projectID {
				p.opened = nil
			}
			p.selectedProject = projectID
			p.projectTab = projectTabActivity
			p.view, p.board = viewProject, false
			p.boardItem = 0
			return
		}
		p.view, p.board = viewInbox, false
		p.boardItem = 0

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
