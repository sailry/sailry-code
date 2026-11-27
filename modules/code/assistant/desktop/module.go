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

type recipientRow struct {
	Key, Name, Preview, Icon, Group string
	Waiting                         bool
}

type projectRow struct{ Key, Name string }

type activityRow struct {
	Key, Title, Detail string
	Waiting            bool
}

type screen struct {
	Board                                 bool
	Recipients                            []recipientRow
	Selected, Heading, Error              string
	Projects                              []projectRow
	Project                               string
	LinkProject                           protocol.ProjectID
	Conversation                          view.Conversation
	CanStart, Starting, CanWrite, CanLink bool
	CheckOutcome, ReadOnly                bool
	Items                                 []service.Item
	Linked                                []service.Item
	Located                               uint64
	AvailableLinks                        map[uint64]bool
	Activities                            []activityRow
	ItemDraft                             *string
}

type screenActions struct {
	Select, SelectProject func(string)
	ShowBoard, Start      func()
	Create                func(string)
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

	selected                  string
	project                   protocol.ProjectID
	board                     bool
	boardFilter               string
	located                   uint64
	drafts                    map[protocol.ProjectID]*string
	data                      catalog
	bindings                  []service.Binding
	items                     []service.Item
	loaded, working, starting bool
	err                       error

	mounted         view.Conversation
	mountedID       protocol.SessionID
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
		drafts: make(map[protocol.ProjectID]*string),
	}
	actions := screenActions{
		Select: p.selectRecipient, SelectProject: p.selectProject, ShowBoard: p.showBoard, Start: p.start,
		Create: p.create, Move: p.move, Open: p.openItem, Link: p.link, Locate: p.locateItem, OpenActivity: p.openActivity,
	}
	return native.WindowBinding{
		Sync: p.sync, Close: p.close,
		Render: func(c *ui.Context) { renderBody(c, p.projection, actions) },
		Slots: func() native.WorkspaceSlots {
			return native.WorkspaceSlots{
				PreferenceKey: string(PageID), MinNavigationWidth: 200, MinDetailsWidth: 360,
				DetailsLabel: "code-assistant-details",
				Navigation:   func(c *ui.Context) { renderNavigation(c, p.projection, actions) },
				Details:      func(c *ui.Context) { renderDetails(c, p.projection, actions) },
				Title:        func(c *ui.Context) { renderTitle(c, p.projection, actions) },
			}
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
		return
	}
	// Conversation and activity state are independent of the board's card filter.
	p.data = readCatalog(p.services, p.project)
	p.projectScreen()
	p.refreshPreviews()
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
	p.releaseConversation()
	p.data, p.projection = catalog{}, screen{}
	p.items, p.bindings, p.loaded = nil, nil, false
}

func (p *workbench) close() {
	p.closed = true
	if p.active {
		p.hide()
	}
}

func (p *workbench) invalidate() {
	p.dirty.Store(true)
	if p.services.Wake != nil {
		p.services.Wake()
	}
}

func (p *workbench) scope() service.Scope {
	return service.Scope{Node: p.services.Node, Project: p.project, Target: p.selected}
}

func (p *workbench) binding(scope service.Scope) service.Binding {
	if i := slices.IndexFunc(p.bindings, func(b service.Binding) bool { return b.Scope == scope }); i >= 0 {
		return p.bindings[i]
	}
	return service.Binding{Scope: scope}
}

func (p *workbench) selectedProject() (projectEntry, bool) {
	for _, project := range p.data.projects {
		if project.id == p.project {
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
	project, validProject := p.selectedProject()
	s := screen{
		Board: p.board, Selected: p.selected, Starting: p.starting, Located: p.located,
		Project: project.Key, LinkProject: p.project,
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
		if p.drafts[filter.id] == nil {
			p.drafts[filter.id] = new(string)
		}
		s.ItemDraft = p.drafts[filter.id]
	}
	for _, project := range p.data.projects {
		s.Projects = append(s.Projects, project.projectRow)
	}
	if p.err != nil {
		s.Error = p.err.Error()
	}
	for _, r := range p.data.recipients {
		row := r.recipientRow
		b := p.binding(service.Scope{Node: p.services.Node, Project: p.project, Target: r.Key})
		if session, ok := p.data.sessions[b.Session]; ok && b.Ready && inProject(session, b.Project) {
			row.Preview = p.previews[b.Session]
			if row.Preview == "" {
				row.Preview = session.Activity.Title
			}
			row.Waiting = p.data.connected && session.Activity.Waiting != nil
		}
		s.Recipients = append(s.Recipients, row)
	}
	r, validRecipient := p.data.recipient(p.selected)
	b := p.binding(p.scope())
	s.Heading = r.Name
	session, available := p.data.sessions[b.Session]
	ready := validRecipient && validProject && b.Ready && available && inProject(session, p.project) && configured(session, r)
	s.ReadOnly = p.store == nil || !p.loaded && !p.working || !p.data.connected || !p.board && !validProject
	s.CanWrite = !s.ReadOnly && !p.working
	s.CanLink = s.CanWrite && ready
	s.CanStart = s.CanWrite && validProject && validRecipient && !b.Ready && (b.Pending != nil || b.Session == (protocol.SessionID{}) || available)
	s.CheckOutcome = b.Pending != nil
	if !p.board && ready {
		p.mountConversation(session.ID)
		s.Conversation = p.mounted
	} else {
		p.releaseConversation()
	}
	listed := make(map[protocol.SessionID]bool)
	for _, entry := range p.data.activities {
		s.Activities = append(s.Activities, entry.activityRow)
		if entry.node == p.services.Node {
			listed[entry.session] = true
		}
	}
	for _, item := range p.items {
		if item.Node != p.services.Node {
			continue
		}
		shown := p.board && (!filtered || item.Project == filter.id)
		if shown {
			s.Items = append(s.Items, item)
		}
		linked, ok := p.linkedSession(item)
		if !ok {
			continue
		}
		if shown {
			if s.AvailableLinks == nil {
				s.AvailableLinks = make(map[uint64]bool)
			}
			s.AvailableLinks[item.ID] = true
		}
		if ready && item.Session == session.ID {
			s.Linked = append(s.Linked, item)
		}
		if p.data.connected && item.Status != service.Done && !listed[item.Session] {
			key := item.Node.String() + "/" + item.Session.String()
			s.Activities = append(s.Activities, activityRow{Key: key, Title: item.Title, Detail: linked.Activity.Title})
			listed[item.Session] = true
		}
	}
	p.projection = s
}

func (p *workbench) mountConversation(id protocol.SessionID) {
	if p.mountedID == id || p.services.MountConversation == nil {
		return
	}
	p.releaseConversation()
	project := p.project
	p.mounted = p.services.MountConversation(view.ConversationSpec{
		Match:  func(s view.Session) bool { return s.ID == id && inProject(s, project) },
		Config: func(config view.SessionConfig) view.SessionConfig { return config },
	})
	if p.mounted.Render != nil {
		p.mountedID = id
	}
}

func (p *workbench) releaseConversation() {
	if p.mounted.Close != nil {
		p.mounted.Close()
	}
	p.mounted, p.mountedID = view.Conversation{}, protocol.SessionID{}
}

func (p *workbench) selectRecipient(key string) {
	if _, ok := p.data.recipient(key); ok {
		p.selected, p.board = key, false
		p.invalidate()
	}
}

func (p *workbench) selectProject(key string) {
	project, found := p.projectByKey(key)
	if !found && !(p.board && key == boardAllProjects) {
		return
	}
	if p.board {
		p.boardFilter, p.located = key, 0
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
	p.located = 0
	if p.cancelReads != nil {
		p.cancelReads()
		p.readContext, p.cancelReads = context.WithCancel(p.ctx)
	}
	p.previewBusy, p.previews, p.previewVersions = false, nil, nil
}

func (p *workbench) showBoard() {
	p.board = true
	p.located = 0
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
	p.located = item.ID
}

func (p *workbench) openActivity(key string) {
	for _, entry := range p.data.activities {
		if entry.Key == key {
			p.openSession(entry.node, entry.session)
			return
		}
	}
	for _, item := range p.items {
		if item.Status == service.Done || item.Node != p.services.Node || item.Node.String()+"/"+item.Session.String() != key {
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
		for _, b := range p.bindings {
			r, valid := p.data.recipient(b.Target)
			if valid && b.Node == node && b.Ready && b.Session == id && inProject(session, b.Project) && configured(session, r) {
				p.changeProject(b.Project)
				p.selected, p.board = b.Target, false
				p.invalidate()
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
	if _, ok := p.linkedSession(item); ok {
		p.openSession(item.Node, item.Session)
	}
}

func (p *workbench) start() {
	if !p.projection.CanStart || p.services.Prepare == nil || p.services.Execute == nil || p.services.Resolve == nil {
		return
	}
	r, ok := p.data.recipient(p.selected)
	if !ok {
		return
	}
	b := p.binding(p.scope())
	session := p.data.sessions[b.Session]
	config := p.data.startup
	p.run(true, func() error { return advanceConversation(p.ctx, p.services, p.store, b, r, session, config) }, nil)
}

func (p *workbench) create(title string) {
	if !p.board || !p.projection.CanWrite {
		return
	}
	project, _ := p.projectByKey(p.boardFilter)
	draft := service.Draft{Title: title, Node: p.services.Node, Project: project.id}
	field := p.drafts[project.id]
	p.run(false, func() error { _, err := p.store.Create(draft); return err }, func() {
		if field != nil && *field == title {
			*field = ""
		}
	})
}

func (p *workbench) move(item service.Item, status service.Status) {
	if p.projection.CanWrite && item.Node == p.services.Node {
		p.run(false, func() error { _, err := p.store.Move(item.ID, item.Revision, status); return err }, nil)
	}
}

func (p *workbench) link(item service.Item) {
	if p.projection.CanLink && item.Node == p.services.Node && item.Project == p.project {
		b := p.binding(p.scope())
		session, ok := p.data.sessions[b.Session]
		if b.Ready && ok && inProject(session, p.project) {
			p.run(false, func() error { _, err := p.store.Link(item.ID, item.Revision, b.Session); return err }, nil)
		}
	}
}

func (p *workbench) reload() { p.run(false, nil, nil) }

func (p *workbench) run(starting bool, work func() error, onSuccess func()) {
	if p.store == nil || p.working || p.services.Post == nil || p.services.Async == nil {
		return
	}
	p.working, p.starting = true, starting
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
			if err == nil && onSuccess != nil {
				onSuccess()
			}
			p.working, p.starting, p.loaded = false, false, p.active && readErr == nil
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
		p.working, p.starting = false, false
	}
}

func (p *workbench) refreshPreviews() {
	if p.previewBusy || !p.data.connected || p.services.Prepare == nil || p.services.Execute == nil || p.services.Async == nil || p.services.Post == nil {
		return
	}
	var ids []protocol.SessionID
	versions := make(map[protocol.SessionID]previewKey)
	for _, b := range p.bindings {
		if b.Node != p.services.Node || b.Project != p.project || !b.Ready {
			continue
		}
		key, ok := p.data.previews[b.Session]
		if !ok || key.turn == "" {
			continue
		}
		if previous, ok := p.previewVersions[b.Session]; ok && previous == key {
			continue
		}
		if _, exists := versions[b.Session]; !exists {
			ids = append(ids, b.Session)
			versions[b.Session] = key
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
				p.previewVersions[id] = key
				if err == nil {
					p.previews[id] = texts[id]
				}
			}
			p.invalidate()
		})
	}) {
		p.previewBusy = false
	}
}
