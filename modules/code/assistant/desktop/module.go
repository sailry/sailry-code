// Package desktop contributes Code's native assistant and work board page.
package desktop

import (
	"context"
	"slices"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const PageID native.Page = "page:code-assistant"

const boardAllProjects = "all-projects"

var assistantIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"><rect x="4.5" y="8" width="15" height="12" rx="3"/><path d="M12 4v4M9 14h.01M15 14h.01"/></svg>`))

// Module registers one rail entry. The Shell owns its navigation and details columns.
func Module(store *service.Store) native.Module {
	return func(assembly *native.Assembly) {
		assembly.WorkspacePages = append(assembly.WorkspacePages, native.NativePage{
			Page:       PageID,
			Feature:    native.Feature{ID: string(PageID), Icon: assistantIcon, Label: "code-assistant", DefaultPinned: true},
			BindWindow: func(binding native.WindowContext) native.WindowBinding { return bindWindow(binding, store) },
		})
		assembly.Locales = append(assembly.Locales, Locales)
	}
}

// recipientRow is one sidebar entry. Key is the page-local selection key
// ("team:<id>", "role:<id>" or Sailry's); ID is the team's or role's bare
// ID that Kit's avatars are seeded by.
type recipientRow struct {
	Key, ID, Name, Preview, Icon, Group string
	nameKey                             string
	Waiting                             bool
}

type projectRow struct{ Key, Name string }

type activityRow struct {
	Key, Title, Detail, Kind, Source string
	// Person is the team or role the conversation came from, resolved by its
	// stable recipient key; zero when the source is not a known recipient.
	Person            recipientRow
	ItemID            uint64
	Waiting, Selected bool
}

type screen struct {
	Board                       bool
	Recipients                  []recipientRow
	Identity                    recipientRow
	Selected, Error             string
	Projects                    []projectRow
	Project                     string
	LinkProject                 protocol.ProjectID
	Session                     protocol.SessionID
	Conversation                view.Conversation
	CanWrite, CanLink, ReadOnly bool
	Items                       []service.Item
	Task                        *boardTask
	CardMeta                    map[uint64]cardMeta
	Linked                      []service.Item
	AvailableLinks              map[uint64]bool
	Activities                  []activityRow
	ActivityOnline              bool
}

type screenActions struct {
	Select, SelectProject func(string)
	ShowBoard             func()
	Move                  func(service.Item, service.Status)
	Open, Link, Locate    func(service.Item)
	OpenActivity          func(string)
}

type workbench struct {
	ctx            context.Context
	visible        func() bool
	services       view.Services
	store          *service.Store
	unsubscribe    func()
	cancelReads    context.CancelFunc
	readContext    context.Context
	dirty          atomic.Bool
	active, closed bool

	selected        string
	project         protocol.ProjectID // role/team project; Sailry always uses no project
	board           bool
	boardFilter     string
	boardItem       uint64
	data            catalog
	bindings        []service.Binding
	items           []service.Item
	loaded, working bool
	err             error

	conversations   map[service.Scope]view.Conversation
	opened          *protocol.SessionID // nil uses the default; zero selects an unsent draft
	checkedLegacy   protocol.RequestID
	previews        map[protocol.SessionID]string
	previewVersions map[protocol.SessionID]previewKey
	previewBusy     bool
	projection      screen
}

func bindWindow(binding native.WindowContext, store *service.Store) native.WindowBinding {
	s, ok := view.WindowServices(binding.Context)
	if !ok {
		return native.WindowBinding{}
	}
	p := &workbench{
		ctx: binding.Context, visible: binding.Visible, services: s, store: store,
		selected: sailry, board: true, boardFilter: boardAllProjects,
		conversations: make(map[service.Scope]view.Conversation),
	}
	actions := screenActions{
		Select: p.selectRecipient, SelectProject: p.selectProject, ShowBoard: p.showBoard,
		Move: p.move, Open: p.openItem, Link: p.link, Locate: p.locateItem, OpenActivity: p.openActivity,
	}
	return native.WindowBinding{
		Sync: p.sync, Close: p.close,
		Render: func(c *ui.Context) { renderBody(c, p.projection, actions) },
		Slots: func() native.WorkspaceSlots {
			slots := native.WorkspaceSlots{
				PreferenceKey: string(PageID), MinNavigationWidth: 200, MinDetailsWidth: 360,
				Navigation: func(c *ui.Context) { renderNavigation(c, p.projection, actions) },
				Title:      func(c *ui.Context) { renderTitle(c, p.projection, actions) },
			}
			if !p.projection.Board {
				if header := p.projection.Conversation.Header; header != nil {
					scope := p.scope()
					slots.Header = func(c *ui.Context) {
						if p.active && p.visible() && !p.board && p.scope() == scope {
							header(c.Key(scope), "")
						}
					}
				}
				slots.DetailsLabel = "code-assistant-details"
				slots.Details = func(c *ui.Context) { renderDetails(c, p.projection, actions) }
			} else if task := p.projection.Task; task != nil {
				slots.DetailsLabel = "assistant_task_conversation"
				slots.DetailsHeader = func(c *ui.Context) { renderTaskHeader(c, task.item) }
				slots.Details = func(c *ui.Context) { p.renderTaskDetails(c, *task) }
			}
			return slots
		},
	}
}

func (p *workbench) sync() {
	if p.closed || p.ctx.Err() != nil || !p.visible() {
		if p.active {
			p.hide()
		}
		return
	}
	if !p.active {
		p.active = true
		p.readContext, p.cancelReads = context.WithCancel(p.ctx)
		if p.services.OnChange != nil {
			p.unsubscribe = p.services.OnChange(p.invalidate)
		}
		p.dirty.Store(true)
		p.reload()
	}
	if !p.dirty.Swap(false) {
		// Header selections are local to the mount; no Node change is required.
		if selected := p.projection.Conversation.SelectedSession; selected != nil && selected() != p.projection.Session {
			p.projectScreen()
		}
		return
	}
	// Conversation and activity state are independent of the board's card filter.
	wasConnected := p.data.connected
	p.data = readCatalog(p.services, p.scope().Project, p.bindings)
	if !wasConnected && p.data.connected {
		clear(p.previews)
		clear(p.previewVersions)
	}
	p.importAssignments()
	p.projectScreen()
	p.refreshPreviews()
	p.recoverLegacyBinding()
}

func (p *workbench) hide() {
	p.active = false
	if p.unsubscribe != nil {
		p.unsubscribe()
		p.unsubscribe = nil
	}
	p.cancelReads()
	p.readContext, p.cancelReads = nil, nil
	p.previewBusy, p.previews, p.previewVersions = false, nil, nil
	p.pruneConversations(service.Scope{}, false)
	p.checkedLegacy = protocol.RequestID{}
	p.data, p.projection = catalog{}, screen{}
	p.items, p.bindings, p.loaded = nil, nil, false
}

func (p *workbench) close() {
	p.closed = true
	if p.active {
		p.hide()
	}
	for key, mounted := range p.conversations {
		mounted.Close()
		delete(p.conversations, key)
	}
}

func (p *workbench) invalidate() {
	p.dirty.Store(true)
	if p.services.Wake != nil {
		p.services.Wake()
	}
}

func (p *workbench) scope() service.Scope { return p.scopeFor(p.selected) }

func (p *workbench) scopeFor(target string) service.Scope {
	scope := service.Scope{Node: p.services.Node, Target: target}
	if target != sailry {
		scope.Project = p.project
	}
	return scope
}

func (p *workbench) binding(scope service.Scope) service.Binding {
	if i := slices.IndexFunc(p.bindings, func(b service.Binding) bool { return b.Scope == scope }); i >= 0 {
		return p.bindings[i]
	}
	return service.Binding{Scope: scope}
}

func (p *workbench) projectByID(id protocol.ProjectID) (projectEntry, bool) {
	for _, project := range p.data.projects {
		if project.id == id {
			return project, true
		}
	}
	return projectEntry{}, false
}

func (p *workbench) projectByKey(key string) (projectEntry, bool) {
	for _, project := range p.data.projects {
		if project.Key == key {
			return project, true
		}
	}
	return projectEntry{}, false
}

func (p *workbench) projectScreen() {
	scope := p.scope()
	project, validProject := p.projectByID(scope.Project)
	s := screen{
		Board: p.board, Selected: p.selected,
		Project: project.Key, LinkProject: scope.Project, ActivityOnline: p.data.activityOnline,
	}
	var filter projectEntry
	var filtered bool
	if p.board {
		if p.boardFilter != boardAllProjects {
			filter, filtered = p.projectByKey(p.boardFilter)
			if !filtered {
				p.boardFilter = boardAllProjects
			}
		}
		s.Project = p.boardFilter
		s.Projects = append(s.Projects, projectRow{Key: boardAllProjects})
	}
	if p.board || scope.Target != sailry {
		for _, project := range p.data.projects {
			s.Projects = append(s.Projects, project.projectRow)
		}
	}
	if p.err != nil {
		s.Error = p.err.Error()
	}
	for _, r := range p.data.recipients {
		row := r.recipientRow
		if session, ok := p.conversationSession(p.scopeFor(r.Key)); ok {
			row.Preview = p.previews[session.ID]
			if row.Preview == "" {
				row.Preview = session.Activity.Title
			}
			row.Waiting = p.data.connected && session.Activity.Waiting != nil
		}
		s.Recipients = append(s.Recipients, row)
		if row.Key == p.selected {
			s.Identity = row
		}
	}
	r, validRecipient := p.data.recipient(p.selected)
	if p.opened != nil {
		s.Session = *p.opened
	} else if session, ok := p.conversationSession(scope); ok {
		s.Session = session.ID
	}
	// A pending global request blocks submission, not access to history.
	mount := !p.board && validProject && validRecipient && p.loaded && (scope.Target == sailry || p.binding(scope).Pending == nil)
	if mount {
		s.Conversation = p.mountConversation(scope, r, s.Session)
		if selected := s.Conversation.SelectedSession; selected != nil {
			s.Session = selected()
			if p.opened == nil || *p.opened != s.Session {
				id := s.Session
				p.opened = &id
			}
		}
	}
	p.pruneConversations(scope, mount)
	session, inScope := p.sessionInScope(scope, s.Session)
	legacy := !inScope && scope.Target == sailry && p.matchesLegacyBotHistory(session)
	ready := validRecipient && validProject && (inScope || legacy)
	if !p.board {
		if ready {
			s.Identity = s.Identity.forSession(&session)
		}
		s.Identity.Waiting = ready && p.data.connected && session.Activity.Waiting != nil
	}
	s.ReadOnly = p.store == nil || !p.loaded && !p.working || !p.data.connected || !p.board && (!validProject || legacy)
	s.CanWrite = !s.ReadOnly && !p.working
	s.CanLink = s.CanWrite && ready && inScope
	openCount := make(map[protocol.SessionID]int)
	for _, item := range p.items {
		if item.Node == p.services.Node && item.Status != service.Done {
			openCount[item.Session]++
		}
	}
	listed := make(map[protocol.SessionID]int)
	for _, entry := range p.data.activities {
		row := entry.activityRow
		if entry.node == p.services.Node {
			row.Selected = !p.board && ready && session.ID == entry.session
			listed[entry.session] = len(s.Activities)
		}
		s.Activities = append(s.Activities, row)
	}
	for _, item := range p.items {
		if item.Node != p.services.Node {
			continue
		}
		shown := p.board && (!filtered || item.Project == filter.id)
		if shown {
			s.Items = append(s.Items, item)
			if s.CardMeta == nil {
				s.CardMeta = make(map[uint64]cardMeta)
			}
			meta := p.cardMetadata(item)
			for i, person := range meta.People {
				if person.Key == sailry {
					meta.People[i] = person.forSession(p.cardParent(item))
				}
			}
			s.CardMeta[item.ID] = meta
			var taskSession protocol.SessionID
			if source := p.cardSource(item); source != nil && !source.Archived {
				taskSession = source.ID
				if s.AvailableLinks == nil {
					s.AvailableLinks = make(map[uint64]bool)
				}
				s.AvailableLinks[item.ID] = true
			}
			if item.ID == p.boardItem {
				s.Task = &boardTask{item: item, session: taskSession}
			}
		}
		linked, ok := p.linkedSession(item)
		if !ok {
			continue
		}
		if ready && item.Session == session.ID {
			s.Linked = append(s.Linked, item)
		}
		if !p.data.connected || item.Status == service.Done {
			continue
		}
		// A session-level wait belongs to the conversation. Only attach a card
		// reference when there is exactly one open work item in that session.
		if i, exists := listed[item.Session]; exists && openCount[item.Session] == 1 {
			s.Activities[i].ItemID = item.ID
			continue
		}
		key := itemActivityKey(item.ID)
		person, _ := p.data.sourceRecipient(item.Node, linked, p.bindings)
		if r, found := p.data.recipient(item.Target); found {
			person = r.recipientRow.forSession(&linked)
		}
		s.Activities = append(s.Activities, activityRow{Key: key, Kind: "following", Title: item.Title, Detail: linked.Activity.Title, Source: person.Name, Person: person, ItemID: item.ID, Selected: !p.board && ready && session.ID == item.Session})
	}
	if p.board && p.loaded && s.Task == nil {
		p.boardItem = 0
	}
	p.projection = s
}

func (p *workbench) importAssignments() {
	if !p.loaded || p.working || p.err != nil || len(p.data.assignments) == 0 {
		return
	}
	known := make(map[protocol.SessionID]bool, len(p.items))
	for _, item := range p.items {
		if item.Node == p.services.Node {
			known[item.Assignment] = true
		}
	}
	var missing []service.Assignment
	for _, assignment := range p.data.assignments {
		if !known[assignment.Child] {
			missing = append(missing, assignment)
		}
	}
	if len(missing) > 0 {
		p.run(func() error { return p.store.ImportAssignments(missing) })
	}
}

func itemActivityKey(id uint64) string { return "item/" + itemNumber(id) }

func (p *workbench) selectRecipient(key string) {
	if _, ok := p.data.recipient(key); ok {
		if p.selected != key {
			p.opened = nil
		}
		p.selected, p.board = key, false
		p.checkedLegacy = protocol.RequestID{}
		p.invalidate()
	}
}

func (p *workbench) selectProject(key string) {
	if !p.board && p.selected == sailry {
		return
	}
	project, found := p.projectByKey(key)
	if !found && !(p.board && key == boardAllProjects) {
		return
	}
	if p.board {
		p.boardFilter = key
	} else {
		p.changeProject(project.id)
	}
	p.invalidate()
}

func (p *workbench) changeProject(id protocol.ProjectID) {
	if p.project == id {
		return
	}
	p.project = id
	p.opened, p.checkedLegacy = nil, protocol.RequestID{}
	if p.cancelReads != nil {
		p.cancelReads()
		p.readContext, p.cancelReads = context.WithCancel(p.ctx)
	}
	p.previewBusy, p.previews, p.previewVersions = false, nil, nil
}

func (p *workbench) showBoard() {
	p.board = true
	p.boardItem = 0
	p.reload()
	p.invalidate()
}

func (p *workbench) locateItem(item service.Item) {
	if item.Node != p.services.Node {
		return
	}
	if filter, filtered := p.projectByKey(p.boardFilter); filtered && item.Project != filter.id {
		p.boardFilter = boardAllProjects
	}
	p.showBoard()
	p.openItem(item)
}

func (p *workbench) openActivity(key string) {
	for _, entry := range p.data.activities {
		if entry.Key == key {
			p.openSession(entry.node, entry.session)
			return
		}
	}
	for _, item := range p.items {
		if item.Status == service.Done || item.Node != p.services.Node || itemActivityKey(item.ID) != key {
			continue
		}
		if _, ok := p.linkedSession(item); ok {
			p.openSession(item.Node, item.Session)
			return
		}
	}
}

func (p *workbench) openSession(node protocol.NodeID, id protocol.SessionID) {
	if node == p.services.Node {
		session, ok := p.data.sessions[id]
		if !ok {
			return
		}
		if target := associatedRecipient(session); target != "" {
			scope := sessionScope(node, session, target)
			if p.ownsConversation(scope, session) {
				p.focusConversation(scope, id)
				return
			}
		}
		for _, b := range p.bindings {
			if b.Ready && b.Session == id && p.ownsConversation(b.Scope, session) {
				p.focusConversation(b.Scope, id)
				return
			}
		}
	}
	if p.services.OpenSession != nil {
		p.services.OpenSession(node, id)
	}
}

func (p *workbench) linkedSession(item service.Item) (view.Session, bool) {
	session, ok := p.data.sessions[item.Session]
	return session, item.Node == p.services.Node && ok && inProject(session, item.Project)
}

func (p *workbench) openItem(item service.Item) {
	if !p.board || item.Node != p.services.Node || item.ID == 0 {
		return
	}
	p.boardItem = item.ID
	if p.services.RevealDetails != nil {
		p.services.RevealDetails()
	}
	p.invalidate()
}

func (p *workbench) move(item service.Item, status service.Status) {
	if p.projection.CanWrite && item.Node == p.services.Node {
		p.run(func() error { _, err := p.store.Move(item.ID, item.Revision, status); return err })
	}
}

func (p *workbench) link(item service.Item) {
	scope, id := p.scope(), p.projection.Session
	if !p.projection.CanLink || item.Node != scope.Node || item.Project != scope.Project || p.opened != nil && *p.opened != id {
		return
	}
	if selected := p.conversations[scope].SelectedSession; selected != nil && selected() != id {
		return
	}
	if session, ok := p.sessionInScope(scope, id); ok {
		p.run(func() error { _, err := p.store.Link(item.ID, item.Revision, session.ID); return err })
	}
}

func (p *workbench) reload() { p.run(nil) }

func (p *workbench) run(work func() error) {
	if p.store == nil || p.working || p.services.Post == nil || p.services.Async == nil {
		return
	}
	p.working = true
	p.invalidate()
	if !p.services.Async(func() {
		var err error
		if work != nil {
			err = work()
		}
		items, bindings, readErr := p.store.Read()
		p.services.Post(func(*ui.Context) {
			if p.closed {
				return
			}
			p.working, p.loaded = false, p.active && readErr == nil
			if p.loaded {
				p.items, p.bindings = items, bindings
			} else {
				p.items, p.bindings = nil, nil
			}
			if err == nil {
				err = readErr
			}
			p.err = err
			if p.active {
				p.invalidate()
			}
		})
	}) {
		p.working = false
	}
}

func (p *workbench) refreshPreviews() {
	if p.previewBusy || !p.data.connected || p.services.Prepare == nil || p.services.Execute == nil || p.services.Async == nil || p.services.Post == nil {
		return
	}
	var ids []protocol.SessionID
	versions := make(map[protocol.SessionID]previewKey)
	for id := range p.previewVersions {
		if _, exists := p.data.previews[id]; !exists {
			delete(p.previewVersions, id)
			delete(p.previews, id)
		}
	}
	add := func(id protocol.SessionID) {
		key, ok := p.data.previews[id]
		if !ok || versions[id] == key || p.previewVersions[id] == key || len(ids) >= previewBatchSize {
			return
		}
		ids = append(ids, id)
		versions[id] = key
	}
	for _, item := range p.projection.Items {
		if source := p.cardSource(item); source != nil {
			add(source.ID)
		}
	}
	for _, recipient := range p.data.recipients {
		if session, ok := p.conversationSession(p.scopeFor(recipient.Key)); ok {
			add(session.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	ctx := p.readContext
	p.previewBusy = true
	if !p.services.Async(func() {
		texts, err := readPreviews(ctx, p.services, ids)
		p.services.Post(func(*ui.Context) {
			if p.readContext != ctx {
				return
			}
			p.previewBusy = false
			if p.previews == nil {
				p.previews, p.previewVersions = make(map[protocol.SessionID]string), make(map[protocol.SessionID]previewKey)
			}
			for id, key := range versions {
				if p.data.previews[id] != key {
					continue
				}
				p.previewVersions[id] = key
				if err == nil {
					p.previews[id] = texts[id]
				} else {
					delete(p.previews, id)
				}
			}
			p.invalidate()
		})
	}) {
		p.previewBusy = false
	}
}
