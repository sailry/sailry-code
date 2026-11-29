package desktop

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// The Work page lists every connected host's projects and Bots, as the Chat
// sidebar lists projects. One host is open at a time: its board, chats and
// dialogs work as before, through services bound to that host. Opening a
// row of another host switches to it.

// hostInfo is a connected host the navigation lists.
type hostInfo struct {
	Node  protocol.NodeID
	Label string
	Local bool
}

// hostIndex is what the navigation needs from a host that is not open: its
// led projects and its Bots. The open host's come from the full board read.
type hostIndex struct {
	Projects []hostProject
	Bots     []service.Bot
	Inbox    int
	Items    []inboxRow // open items of led projects, newest first
}

type hostProject struct {
	ID      protocol.ProjectID
	Name    string
	Charter service.Charter
	LeadRow recipientRow
	Waiting bool
	Inbox   int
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

func compareInboxRows(a, b inboxRow) int {
	if a.LiveApproval != b.LiveApproval {
		if a.LiveApproval {
			return -1
		}
		return 1
	}
	if a.CreatedAt != b.CreatedAt {
		if a.CreatedAt > b.CreatedAt {
			return -1
		}
		return 1
	}
	if a.ID != b.ID {
		if a.ID > b.ID {
			return -1
		}
		return 1
	}
	return 0
}

type hostCommandCenterIndex struct {
	Bots      []service.Bot       `json:"bots"`
	Charters  []service.Charter   `json:"charters"`
	OpenInbox []service.InboxItem `json:"open_inbox"`
}

func remoteLeadRecipientRow(bots []service.Bot, teams, roles map[string]recipientRow, lead string) recipientRow {
	if lead == "" || lead == service.LeadBot {
		for _, b := range bots {
			if b.ID == service.DefaultBotID {
				return botRecipientRow(b)
			}
		}
		return recipientRow{Key: sailry, Name: "Assistant", nameKey: assistantBotNameKey}
	}
	if id, ok := service.LeadBotID(lead); ok {
		for _, b := range bots {
			if b.ID == id {
				return botRecipientRow(b)
			}
		}
		return recipientRow{Key: lead, ID: id, Group: botRecipientKind, Name: "Lead removed", nameKey: leadRemovedNameKey}
	}
	if kind, id, ok := strings.Cut(lead, ":"); ok && (kind == "team" || kind == "role") {
		if kind == "team" {
			if row, exists := teams[lead]; exists {
				return row
			}
		} else if row, exists := roles[lead]; exists {
			return row
		}
		return recipientRow{Key: lead, ID: id, Group: kind, Name: "Lead removed", nameKey: leadRemovedNameKey}
	}
	return recipientRow{Key: sailry, Name: "Assistant", nameKey: assistantBotNameKey}
}

func peerLeadSession(sessions []view.Session, charter service.Charter) (view.Session, bool) {
	var fallback *view.Session
	for i := range sessions {
		s := sessions[i]
		if !isCurrentLeadSession(s, charter) {
			continue
		}
		if charter.Session != (protocol.SessionID{}) {
			return s, true
		}
		if fallback == nil || s.CreationOrder > fallback.CreationOrder ||
			(s.CreationOrder == fallback.CreationOrder && s.ID.String() > fallback.ID.String()) {
			candidate := s
			fallback = &candidate
		}
	}
	if fallback != nil {
		return *fallback, true
	}
	return view.Session{}, false
}

// readHostIndex reads a peer's projects, Bots, and open inbox items for the
// navigation using the lightweight command_center_index RPC.
func readHostIndex(ctx context.Context, base view.Services, node protocol.NodeID) (hostIndex, error) {
	s := hostServices(base, node)
	res, err := callNodeBoard[hostCommandCenterIndex](s, ctx, "command_center_index", protocol.ProjectID{}, nil)
	if err != nil {
		return hostIndex{}, err
	}
	names := map[protocol.ProjectID]string{}
	type snapProj struct {
		id   protocol.ProjectID
		name string
	}
	var snapProjects []snapProj
	var snapSessions []view.Session
	teamRows := map[string]recipientRow{}
	roleRows := map[string]recipientRow{}
	if base.Snapshot != nil {
		if snap, ok := base.Snapshot(node); ok && snap != nil {
			snapSessions = snap.Sessions
			for _, pr := range snap.Projects {
				names[pr.ID] = pr.Name
				snapProjects = append(snapProjects, snapProj{id: pr.ID, name: pr.Name})
			}
			for _, tm := range snap.Teams {
				key := "team:" + tm.ID.String()
				row := recipientRow{Key: key, ID: tm.ID.String(), Group: "team", Name: tm.Name}
				if tm.Appearance != nil {
					row.Icon = tm.Appearance.Icon
				}
				teamRows[key] = row
			}
			for _, rl := range snap.Roles {
				key := "role:" + rl.ID.String()
				row := recipientRow{Key: key, ID: rl.ID.String(), Group: "role", Name: rl.Name}
				if rl.Appearance != nil {
					row.Icon = rl.Appearance.Icon
				}
				roleRows[key] = row
			}
		}
	}
	charterByProject := make(map[protocol.ProjectID]service.Charter, len(res.Charters))
	for _, c := range res.Charters {
		charterByProject[c.Project] = c
	}

	open := map[protocol.ProjectID]int{}
	waiting := map[protocol.ProjectID]bool{}
	var out hostIndex
	for _, c := range res.Charters {
		leadSess, ok := peerLeadSession(snapSessions, c)
		if !ok || leadSess.Activity.Waiting == nil || string(*leadSess.Activity.Waiting) != "approval" {
			continue
		}
		waiting[c.Project] = true
		open[c.Project]++
		out.Inbox++
		projName := names[c.Project]
		title := strings.TrimSpace(leadSess.Activity.Title)
		if title == "" {
			title = projName
		}
		if title == "" {
			title = c.Project.String()
		}
		var at int64
		if leadSess.Activity.Run != nil && leadSess.Activity.Run.StartedMs != nil {
			at = *leadSess.Activity.Run.StartedMs
		}
		out.Items = append(out.Items, inboxRow{
			InboxItem: service.InboxItem{
				Kind:      service.InboxApproval,
				Project:   c.Project,
				Session:   leadSess.ID,
				Title:     title,
				State:     service.InboxOpen,
				CreatedAt: at,
			},
			LiveApproval: true,
			ProjectName:  projName,
			WaitingKind:  "approval",
			Node:         node,
		})
	}
	for _, item := range res.OpenInbox {
		if item.State == service.InboxOpen {
			open[item.Project]++
			out.Inbox++
			out.Items = append(out.Items, inboxRow{InboxItem: item, ProjectName: names[item.Project], Node: node})
		}
	}
	slices.SortStableFunc(out.Items, compareInboxRows)

	if len(snapProjects) > 0 {
		for _, pr := range snapProjects {
			c, chartered := charterByProject[pr.id]
			if !chartered {
				c = defaultCharter(pr.id)
			}
			out.Projects = append(out.Projects, hostProject{
				ID:      pr.id,
				Name:    pr.name,
				Charter: c,
				LeadRow: remoteLeadRecipientRow(res.Bots, teamRows, roleRows, c.Lead),
				Waiting: waiting[pr.id],
				Inbox:   open[pr.id],
			})
		}
	} else {
		for _, c := range res.Charters {
			name, ok := names[c.Project]
			if !ok {
				continue
			}
			out.Projects = append(out.Projects, hostProject{
				ID:      c.Project,
				Name:    name,
				Charter: c,
				LeadRow: remoteLeadRecipientRow(res.Bots, teamRows, roleRows, c.Lead),
				Waiting: waiting[c.Project],
				Inbox:   open[c.Project],
			})
		}
	}
	slices.SortFunc(out.Projects, func(a, b hostProject) int {
		return strings.Compare(a.Name, b.Name)
	})
	out.Bots = res.Bots
	return out, nil
}

// hostState is the workbench's view of the other hosts.
type hostState struct {
	base       view.Services
	localStore *service.Store
	list       []hostInfo
	index      map[protocol.NodeID]hostIndex
	reading    bool
	dirty      bool
	gen        uint64
	readAt     time.Time
}

// hostIndexInterval spaces the peers' index reads; a host list change reads
// at once.
const hostIndexInterval = 5 * time.Second

// syncHosts refreshes the host list and, when it changed or a host's state
// may have, reads the peers' indexes in the background.
func (p *workbench) syncHosts() (switched bool) {
	h := &p.hosts
	if h.base.Node == (protocol.NodeID{}) {
		// A workbench built without its window's services is the open host's.
		h.base, h.localStore = p.services, p.store
	}
	list := connectedHosts(h.base)
	if !slices.Equal(list, h.list) {
		h.list, h.dirty = list, true
		for node := range h.index {
			if !slices.ContainsFunc(list, func(x hostInfo) bool { return x.Node == node }) {
				delete(h.index, node)
			}
		}
	}
	// The open host may have gone; fall back to this window's own host.
	if p.services.Node != h.base.Node && !slices.ContainsFunc(list, func(x hostInfo) bool { return x.Node == p.services.Node }) {
		p.switchHost(h.base.Node, nil)
		return true
	}
	if !h.dirty && time.Since(h.readAt) >= hostIndexInterval {
		h.dirty = true
	}
	if !h.dirty || h.reading || len(list) < 2 || p.services.Async == nil || p.services.Post == nil {
		return false
	}
	h.dirty, h.reading = false, true
	h.gen++
	gen, ctx, base := h.gen, p.readContext, h.base
	services := p.services
	open := services.Node
	listCopy := slices.Clone(list)
	if ctx == nil {
		ctx = p.ctx
	}
	if !services.Async(func() {
		index := map[protocol.NodeID]hostIndex{}
		for _, host := range listCopy {
			if host.Node == open {
				continue
			}
			if got, err := readHostIndex(ctx, base, host.Node); err == nil {
				index[host.Node] = got
			}
		}
		services.Post(func(*ui.Context) {
			if p.closed || !p.active || h.gen != gen {
				return
			}
			h.reading = false
			h.readAt = time.Now()
			if h.index == nil {
				h.index = make(map[protocol.NodeID]hostIndex, len(index))
			}
			for node, got := range index {
				if slices.ContainsFunc(h.list, func(x hostInfo) bool { return x.Node == node }) {
					h.index[node] = got
				}
			}
			p.projectScreen()
			p.invalidate()
		})
	}) {
		h.reading = false
	}
	return false
}

// switchHost opens node's Work state; then runs once that host is bound,
// with its rows to select (they appear after its board loads).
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
	wasActive := p.active
	if wasActive {
		p.hide()
	} else {
		p.workGen++
		p.reloadGen++
		p.mutateGen++
		p.reloading, p.mutating = false, false
		p.autoChartered = nil
	}
	for key, mounted := range p.conversations {
		if key.Node != node && (mounted.HasDraft == nil || !mounted.HasDraft()) {
			mounted.Close()
			delete(p.conversations, key)
		}
	}
	p.services = hostServices(h.base, node)
	p.setCurrentNode(node)
	p.store = nil
	if node == h.base.Node {
		p.store = h.localStore
	}
	h.gen++
	h.reading, h.dirty = false, true
	p.selectedProject, p.selected, p.opened = protocol.ProjectID{}, sailry, nil
	p.view, p.board, p.boardFilter, p.boardItem = viewBoard, true, boardAllProjects, 0
	if then != nil {
		then()
	}
	p.invalidate()
}

// openOnHost opens a project or a Bot chat of node.
func (p *workbench) openProjectOn(node protocol.NodeID, project protocol.ProjectID) {
	p.switchHost(node, func() { p.openProject(project) })
}

func (p *workbench) selectRecipientOn(node protocol.NodeID, key string) {
	p.switchHost(node, func() {
		if _, ok := p.data.recipient(key); ok {
			p.selectRecipient(key)
			return
		}
		// The Bot's row arrives with the host's board read.
		p.selected, p.view, p.board = key, viewRecipient, false
		p.invalidate()
	})
}

// remoteProject and remoteBot are a peer host's rows in the navigation.
type remoteProject struct {
	Node protocol.NodeID
	Host string
	hostProject
	Lead string // the lead Bot's name
}

type remoteBot struct {
	Node  protocol.NodeID
	Host  string
	Bot   service.Bot
	Leads int
}

// multiHost reports whether rows carry host tags.
func (s screen) multiHost() bool { return len(s.Hosts) > 1 }

// projectRemoteRows lists the peers' projects and Bots in host order.
func (p *workbench) projectRemoteRows(s *screen) {
	for _, host := range p.hosts.list {
		if host.Node == p.services.Node {
			continue
		}
		idx, ok := p.hosts.index[host.Node]
		if !ok {
			continue
		}
		names := map[string]string{}
		leads := map[string]int{}
		for _, b := range idx.Bots {
			names[service.BotLead(b.ID)] = b.Name
		}
		for _, pr := range idx.Projects {
			leads[pr.Charter.Lead]++
			s.RemoteProjects = append(s.RemoteProjects, remoteProject{Node: host.Node, Host: host.Label, hostProject: pr, Lead: names[pr.Charter.Lead]})
		}
		for _, b := range idx.Bots {
			if b.ID == service.DefaultBotID {
				continue
			}
			s.RemoteBots = append(s.RemoteBots, remoteBot{Node: host.Node, Host: host.Label, Bot: b, Leads: leads[service.BotLead(b.ID)]})
		}
		for _, item := range idx.Items {
			item.Host = host.Label
			s.Inbox = append(s.Inbox, item)
		}
		s.OpenInboxCount += len(idx.Items)
	}
	if len(s.Inbox) > 0 && s.multiHost() {
		// One list across hosts, newest first; live approvals stay on top.
		slices.SortStableFunc(s.Inbox, compareInboxRows)
	}
}

// openInboxOn opens another host's Inbox, where its item can be handled.
func (p *workbench) openInboxOn(node protocol.NodeID) {
	p.switchHost(node, p.showInbox)
}

// hostByKey finds a listed host by its ID's text.
func (s screen) hostByKey(key string) (protocol.NodeID, bool) {
	for _, h := range s.Hosts {
		if h.Node.String() == key {
			return h.Node, true
		}
	}
	return protocol.NodeID{}, false
}

// modelOptions are the open host's enabled models.
func (p *workbench) modelOptions() []kit.ModelOption {
	if p.services.ModelOptions == nil {
		return nil
	}
	return p.services.ModelOptions(p.services.Node)
}
