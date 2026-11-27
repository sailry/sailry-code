// Package desktop contributes Code's native assistant and work board page.
package desktop

import (
	"context"
	"errors"
	"slices"
	"sync"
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

type screen struct {
	Board                       bool
	CanCreateGroup              bool
	Recipients                  []recipientRow
	Identity                    recipientRow
	Selected, Error             string
	Projects                    []projectRow
	Project                     string
	LinkProject                 protocol.ProjectID
	Session                     protocol.SessionID
	Conversation                view.Conversation
	CanWrite, CanLink, ReadOnly bool
	BoardReadOnly               bool // ReadOnly without the chat's legacy history
	Items                       []service.Item
	TaskHistory                 []service.TaskRecord
	Task                        *boardTask
	CardMeta                    map[uint64]cardMeta
	Linked                      []service.Item
	AvailableLinks              map[uint64]bool
	Activities                  []activityEntry
	ActivityCounts              [activityOther + 1]int
	ActivityView                *activityEntry
	ActivityOnline              bool
}

type screenActions struct {
	taskActions
	CreateGroup           func(string, []string, func(error))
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
	unwatchStore   func()
	storeDirty     atomic.Bool
	cancelReads    context.CancelFunc
	readContext    context.Context
	dirty          atomic.Bool
	active, closed bool

	selected         string
	board            bool
	boardFilter      string
	boardItem        uint64
	historyKey       [2]uint64
	taskHistory      []service.TaskRecord
	taskStopMu       sync.Mutex
	taskStopRequests map[taskStopTarget]protocol.Request
	taskStopInFlight map[taskStopTarget]bool
	nodeWorkDirty    atomic.Bool
	nodeWorkReading  bool
	data             catalog
	groups           []service.Group
	bindings         []service.Binding
	items            []service.Item
	loaded, working  bool
	err              error

	conversations   map[service.Scope]view.Conversation
	opened          *protocol.SessionID // nil uses the default; zero selects an unsent draft
	openedActivity  activityTarget
	revealed        bool   // the details column was asked to show the open chat
	chatLifetime    uint64 // advances when a chat closes or the page hides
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
		taskActions: p.taskActions(),
		CreateGroup: p.createGroup, Select: p.selectRecipient, SelectProject: p.selectProject, ShowBoard: p.showBoard,
		Move: p.move, Open: p.openItem, Link: p.link, Locate: p.locateItem, OpenActivity: p.openActivity,
	}
	return native.WindowBinding{
		Sync: p.sync, Close: p.close,
		// The board always owns the main area. Screen.Board reports whether a
		// recipient's chat is closed; an open chat lives only in the shell's
		// details column (chat_details.go), never in the main area as well.
		Render: func(c *ui.Context) {
			body := p.projection
			body.Board, body.ReadOnly = true, body.BoardReadOnly
			renderBody(c, body, actions)
			// The open task is a modal over the board, not the shell's
			// details column (renderTaskModal).
			if task := p.projection.Task; task != nil {
				p.renderTaskModal(c, *task)
			}
		},
		Slots: func() native.WorkspaceSlots {
			board := p.projection
			board.Board = true
			slots := native.WorkspaceSlots{
				PreferenceKey: string(PageID), MinNavigationWidth: 200, MinDetailsWidth: 360,
				Navigation: func(c *ui.Context) { renderNavigation(c, p.projection, actions) },
				Title:      func(c *ui.Context) { renderTitle(c, board, actions) },
			}
			if !p.projection.Board && p.projection.Identity.Key != "" {
				slots.DetailsLabel = "code-assistant-details"
				if activity := p.projection.ActivityView; activity != nil {
					slots.DetailsHeader = func(c *ui.Context) { renderActivityHeader(c, *activity, p.closeActivity) }
					slots.Details = func(c *ui.Context) {
						p.renderDetailsFrame(c, func(c *ui.Context) { p.renderActivityConversation(c, *activity) })
					}
				} else {
					scope := p.scope()
					slots.DetailsHeader = func(c *ui.Context) { p.renderChatHeader(c, scope, actions) }
					slots.Details = func(c *ui.Context) {
						p.renderDetailsFrame(c, func(c *ui.Context) { p.renderChat(c, actions) })
					}
				}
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
		if p.store != nil {
			p.unwatchStore = p.store.Subscribe(func() { p.storeDirty.Store(true); p.invalidate() })
		}
		p.storeDirty.Store(true)
		p.nodeWorkDirty.Store(true)
		p.dirty.Store(true)
	}
	if !p.working && p.storeDirty.Swap(false) {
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
	wasConnected, previousWorkCursor := p.data.connected, p.data.workCursor
	p.data = readCatalog(p.services, p.bindings, p.groups...)
	p.pruneTaskStops()
	if previousWorkCursor != p.data.workCursor || !wasConnected && p.data.connected {
		p.nodeWorkDirty.Store(true)
	}
	if !wasConnected && p.data.connected {
		clear(p.previews)
		clear(p.previewVersions)
	}
	p.importAssignments()
	p.projectScreen()
	p.refreshNodeWork()
	p.refreshPreviews()
	p.recoverLegacyBinding()
}

func (p *workbench) hide() {
	p.active = false
	if p.unsubscribe != nil {
		p.unsubscribe()
		p.unsubscribe = nil
	}
	if p.unwatchStore != nil {
		p.unwatchStore()
		p.unwatchStore = nil
	}
	p.cancelReads()
	p.readContext, p.cancelReads = nil, nil
	p.previewBusy, p.previews, p.previewVersions = false, nil, nil
	p.pruneConversations(service.Scope{}, false)
	p.checkedLegacy = protocol.RequestID{}
	p.openedActivity = activityTarget{}
	// The open chat stays the intent to restore; its frame's unmount belongs
	// to this lifetime, and the return reveals the column again.
	p.revealed = false
	p.chatLifetime++
	p.historyKey, p.taskHistory = [2]uint64{}, nil
	p.nodeWorkReading = false
	p.data, p.projection = catalog{}, screen{}
	p.items, p.bindings, p.groups, p.loaded = nil, nil, nil, false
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
	return service.Scope{Node: p.services.Node, Target: target}
}

func (p *workbench) binding(scope service.Scope) service.Binding {
	if i := slices.IndexFunc(p.bindings, func(b service.Binding) bool { return b.Scope == scope }); i >= 0 {
		return p.bindings[i]
	}
	return service.Binding{Scope: scope}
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
	s := screen{
		Board: p.board, Selected: p.selected,
		CanCreateGroup: p.loaded && !p.working && p.store != nil && p.data.connected,
		LinkProject:    scope.Project, ActivityOnline: p.data.activityOnline,
	}
	// The board stays in the main area while a chat is open beside it.
	var filter projectEntry
	var filtered bool
	if p.boardFilter != boardAllProjects {
		filter, filtered = p.projectByKey(p.boardFilter)
		if !filtered {
			p.boardFilter = boardAllProjects
		}
	}
	s.Project = p.boardFilter
	s.Projects = append(s.Projects, projectRow{Key: boardAllProjects})
	for _, project := range p.data.projects {
		s.Projects = append(s.Projects, project.projectRow)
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
	// A pending legacy request blocks submission, not access to history.
	mount := !p.board && validRecipient && p.loaded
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
	legacy := !inScope && p.matchesProjectHistory(scope, session)
	ready := validRecipient && (inScope || legacy)
	if !p.board {
		if ready {
			s.Identity = s.Identity.forSession(&session)
		}
		s.Identity.Waiting = ready && p.data.connected && session.Activity.Waiting != nil
	}
	// Legacy project history is read only in the chat; it does not lock the board.
	s.BoardReadOnly = p.store == nil || !p.loaded && !p.working || !p.data.connected
	s.ReadOnly = s.BoardReadOnly || !p.board && legacy
	s.CanWrite = !s.BoardReadOnly && !p.working
	s.CanLink = s.CanWrite && ready && inScope
	if !p.board && validRecipient {
		s.Activities = p.projectActivities(s.Session)
		for _, activity := range s.Activities {
			s.ActivityCounts[activity.group()]++
		}
		if p.openedActivity != (activityTarget{}) {
			if i := slices.IndexFunc(s.Activities, func(a activityEntry) bool { return a.CanOpen && a.target == p.openedActivity }); i >= 0 {
				s.ActivityView = &s.Activities[i]
			} else {
				p.openedActivity = activityTarget{}
			}
		}
	}
	for _, item := range p.items {
		if item.Node != p.services.Node {
			continue
		}
		shown := !filtered || item.Project == filter.id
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
				s.Task = &boardTask{item: item, session: taskSession, facts: p.taskPaneFacts(item)}
			}
		}
		if ready && item.Session == session.ID {
			if _, ok := p.linkedSession(item); ok {
				s.Linked = append(s.Linked, item)
			}
		}
	}
	if p.loaded && s.Task == nil {
		p.boardItem = 0
	}
	if s.Task != nil && p.historyKey == [2]uint64{s.Task.item.ID, s.Task.item.Revision} {
		s.TaskHistory = p.taskHistory
	}
	p.projection = s
	p.refreshTaskHistory()
	p.revealChat()
}

func (p *workbench) importAssignments() {
	if !p.loaded || !p.data.connected || p.working || p.err != nil || len(p.data.assignments) == 0 {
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
		if work := p.data.cardSessions[assignment.Child]; work != nil && work.ProjectTask != nil && work.ProjectTask.Task != nil {
			continue // Imported by stable work ID, including dispatches without a source discussion.
		}
		if assignment.Title != "" && !known[assignment.Child] {
			missing = append(missing, assignment)
		}
	}
	if len(missing) > 0 {
		slices.SortFunc(missing, compareAssignments)
		p.run(func() error { return p.store.ImportAssignments(missing) })
	}
}

func (p *workbench) selectRecipient(key string) {
	if _, ok := p.data.recipient(key); ok {
		if p.selected != key {
			p.opened = nil
		}
		p.selected, p.board = key, false
		p.openedActivity = activityTarget{}
		p.checkedLegacy = protocol.RequestID{}
		p.invalidate()
	}
}

func (p *workbench) selectProject(key string) {
	if _, found := p.projectByKey(key); !found && key != boardAllProjects {
		return
	}
	if key != p.boardFilter {
		// A filter change never leaves the previous task's modal behind.
		p.boardItem = 0
	}
	p.boardFilter = key
	p.invalidate()
}

// showBoard closes the chat beside the board. The board's filter and scroll
// are untouched: it never left the main area.
func (p *workbench) showBoard() {
	p.closeChat()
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
	if p.board || p.projection.Selected != p.selected || !p.data.connected {
		return
	}
	for _, row := range p.projection.Activities {
		if row.Key != key || !row.CanOpen || row.target.node != p.services.Node {
			continue
		}
		target := row.target
		session := p.data.cardSessions[target.session]
		if session == nil || session.Archived || !target.matches(*session) {
			return
		}
		if target.parent == (protocol.SessionID{}) && target.dispatch == (protocol.SessionID{}) && p.loaded &&
			p.ownsConversation(sessionScope(target.node, *session, p.selected), *session) {
			p.closeActivity()
			p.focusConversation(p.selected, session.ID)
			return
		}
		// The fixed mount in the details pane cannot select another recipient,
		// adopt the parent's draft, or fall back to the project's conversation.
		p.openedActivity = target
		p.invalidate()
		return
	}
}

func (p *workbench) closeActivity() {
	if p.openedActivity != (activityTarget{}) {
		p.openedActivity = activityTarget{}
		p.invalidate()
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
				p.focusConversation(target, id)
				return
			}
		}
		for _, b := range p.bindings {
			if b.Ready && b.Session == id && p.ownsConversation(b.Scope, session) {
				p.focusConversation(b.Target, id)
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
	if item.Node != p.services.Node || item.ID == 0 {
		return
	}
	// The task modal's composer and actions are admitted only while no chat
	// is open, so a task opened beside a chat closes the chat first.
	p.closeChat()
	p.boardItem = item.ID
	p.invalidate()
}

// closeItem closes the open task's modal. It leaves the shell's columns, the
// task's admitted work and its sessions as they are.
func (p *workbench) closeItem() {
	if p.boardItem != 0 {
		p.boardItem = 0
		p.invalidate()
	}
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

func (p *workbench) run(work func() error) { p.runAfter(work, nil) }

func (p *workbench) runAfter(work func() error, done func(error)) {
	if p.store == nil || p.working || p.services.Post == nil || p.services.Async == nil {
		if done != nil {
			done(errors.New("assistant workspace unavailable"))
		}
		return
	}
	p.working = true
	p.invalidate()
	if !p.services.Async(func() {
		var err error
		if work != nil {
			err = work()
		}
		items, bindings, groups, readErr := p.store.ReadWithGroups()
		p.services.Post(func(*ui.Context) {
			if p.closed {
				return
			}
			p.working, p.loaded = false, p.active && readErr == nil
			if p.loaded {
				p.items, p.bindings, p.groups = items, bindings, groups
			} else {
				p.items, p.bindings, p.groups = nil, nil, nil
			}
			if done != nil && p.active {
				done(err) // A read failure must not turn an admitted save into a retry.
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
		if done != nil {
			done(errors.New("assistant workspace unavailable"))
		}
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
