package desktop

import (
	"context"
	"slices"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// hostInfo is a connected host the navigation lists.
type hostInfo struct {
	Node  protocol.NodeID
	Label string
	Local bool
}

// desktopNode owns the contact roster even while viewing an executor project.
func (p *workbench) desktopNode() protocol.NodeID {
	if p.hosts.base.Node != (protocol.NodeID{}) {
		return p.hosts.base.Node
	}
	return p.services.Node
}

// connectedHosts lists the local host first, then the connected peers in
// the window's order. Without peers it is the open host alone.
func connectedHosts(base view.Services) []hostInfo {
	label := func(id protocol.NodeID, fallback string) string {
		if base.NodeLabel != nil {
			if l := base.NodeLabel(id); l != "" {
				return l
			}
		}
		return fallback
	}
	var out []hostInfo
	if base.Nodes != nil {
		for _, n := range base.Nodes() {
			if !n.Connected && !n.Local && n.ID != base.Node {
				continue
			}
			out = append(out, hostInfo{Node: n.ID, Label: label(n.ID, n.Label), Local: n.Local})
		}
	}
	if !slices.ContainsFunc(out, func(h hostInfo) bool { return h.Node == base.Node }) {
		out = append([]hostInfo{{Node: base.Node, Label: label(base.Node, ""), Local: true}}, out...)
	}
	slices.SortStableFunc(out, func(a, b hostInfo) int {
		switch {
		case a.Local == b.Local:
			return 0
		case a.Local:
			return -1
		}
		return 1
	})
	return out
}

// hostServices binds the window's services to node: commands, snapshots and
// mounted conversations go to that host. The window's own host is base.
func hostServices(base view.Services, node protocol.NodeID) view.Services {
	if node == (protocol.NodeID{}) || node == base.Node || base.PrepareOn == nil || base.ExecuteOn == nil {
		return base
	}
	s := base
	s.Node = node
	s.Connected = func() bool {
		if base.Connected != nil && !base.Connected() {
			return false
		}
		return hostConnected(base, node)
	}
	s.Prepare = func(cmd protocol.Command) protocol.Request {
		req, _ := base.PrepareOn(node, cmd)
		return req
	}
	s.Execute = func(ctx context.Context, req protocol.Request) (protocol.Output, error) {
		return base.ExecuteOn(ctx, node, req)
	}
	if base.SettleOn != nil {
		s.Settle = func(ctx context.Context, req protocol.Request) (protocol.Output, error) {
			return base.SettleOn(ctx, node, req)
		}
	}
	if base.ResolveOn != nil {
		s.Resolve = func(ctx context.Context, req protocol.Request) (view.Receipt, error) {
			return base.ResolveOn(ctx, node, req)
		}
	}
	// The page reads no request outcomes; none may reach the wrong host.
	s.Outcome = nil
	if mount := base.MountConversation; mount != nil {
		s.MountConversation = func(spec view.ConversationSpec) view.Conversation {
			spec.Node = node
			return mount(spec)
		}
	}
	return s
}

func hostConnected(base view.Services, node protocol.NodeID) bool {
	if node == base.Node {
		return base.Connected == nil || base.Connected()
	}
	if base.Nodes == nil {
		return false
	}
	for _, n := range base.Nodes() {
		if n.ID == node {
			return n.Connected
		}
	}
	return false
}

// hostState is the workbench's view of the connected hosts.
type hostState struct {
	base       view.Services
	localStore *service.Store
	list       []hostInfo
}

// syncHosts refreshes the host list and falls back to this window's own host
// if the open peer host disconnected.
func (p *workbench) syncHosts() (switched bool) {
	h := &p.hosts
	if h.base.Node == (protocol.NodeID{}) {
		h.base, h.localStore = p.services, p.store
	}
	list := connectedHosts(h.base)
	if !slices.Equal(list, h.list) {
		h.list = list
	}
	if p.services.Node != h.base.Node && !slices.ContainsFunc(list, func(x hostInfo) bool { return x.Node == p.services.Node }) {
		p.switchHost(h.base.Node, nil)
		return true
	}
	return false
}

// switchHost opens node's Work state; then runs once that host is bound.
func (p *workbench) switchHost(node protocol.NodeID, then func()) {
	h := &p.hosts
	if node == (protocol.NodeID{}) {
		node = h.base.Node
	}
	if node == p.services.Node {
		if then != nil {
			then()
		}
		return
	}
	p.closeRecordTabs()
	p.closeTaskTabs()
	p.closeTimelineTabs()
	p.closeFeedbackTabs()
	p.closeSessionTabs()
	p.triageDetails = nil
	if p.active {
		p.hide()
	} else {
		p.workGen++
		p.reloadGen++
		p.mutateGen++
		p.reloading, p.mutating = false, false
		p.items, p.taskHistory = nil, nil
		p.data = catalog{}
		p.charters = nil
		p.setHistoryBots(nil)
	}
	for key, mounted := range p.conversations {
		if key.Node != node && (mounted.HasDraft == nil || !mounted.HasDraft()) {
			mounted.Close()
			delete(p.conversations, key)
		}
	}
	p.charterDialogReq = charterDialogRequest{}
	p.services = hostServices(h.base, node)
	p.setCurrentNode(node)
	p.store = nil
	if node == h.base.Node {
		p.store = h.localStore
	}
	p.selected, p.opened = sailry, nil
	p.view = viewRecords
	if then != nil {
		then()
	}
	p.invalidate()
}
