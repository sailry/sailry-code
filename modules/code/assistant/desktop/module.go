// Package desktop contributes Code's native assistant and work board page.
package desktop

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const PageID native.Page = "page:code-assistant"

const boardAllProjects = "all-projects"

// assistantIcon identifies the workspace using Lucide's briefcase-business icon (ISC, see NOTICE).
var assistantIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M12 12h.01"/><path d="M16 6V4a2 2 0 0 0-2-2h-4a2 2 0 0 0-2 2v2"/><path d="M22 13a18.15 18.15 0 0 1-20 0"/><rect width="20" height="14" x="2" y="6" rx="2"/></svg>`))

// Module registers the workspace opened from the conversation sidebar and its deep links.
func Module(store *service.Store) native.Module {
	return func(assembly *native.Assembly) {
		router := &assistantLinkRouter{}
		router.register(assembly)
		registerChatTaskExtensions(assembly, router)
		assembly.WorkspacePages = append(assembly.WorkspacePages, native.NativePage{
			Page:       PageID,
			HideRail:   true,
			Feature:    native.Feature{ID: string(PageID), Icon: assistantIcon, Label: "code-assistant"},
			BindWindow: func(binding native.WindowContext) native.WindowBinding { return bindWindow(binding, store, router) },
		})
		assembly.Locales = append(assembly.Locales, Locales)
	}
}

// recipientRow is one participant or sidebar entry. Key is the page-local
// selection key ("team:<id>", "role:<id>", "group:<id>", or Sailry's); ID is
// the bare ID that Kit's avatars are seeded by.
type recipientRow struct {
	Key, ID, Name, Icon, Group string
	MemberAvatars              []string
	nameKey                    string
	Waiting                    bool
}

type projectRow struct {
	Key, Name  string
	Appearance protocol.ProjectsAppearance
}

type screen struct {
	View                        workspaceView
	Board                       bool
	LockedProject               bool
	Recipients                  []recipientRow
	Contacts                    []contactRow
	Identity                    recipientRow
	Selected, Error             string
	ErrorSeq                    uint64
	Projects                    []projectRow
	AvailableProjects           []projectRow
	Project                     string
	Charter                     *service.Charter
	Charters                    []service.Charter
	CharterProjects             []projectNavRow
	ProjectItems                []service.Item
	Feed                        []workFeedEntry
	ProjectActivity             *recipientInfo
	ProjectReports              []service.Report
	Sources                     []service.ProjectSource
	ProjectTriage               []service.TriageItem
	PageLifetime                uint64
	SourcePackages              []string
	BuiltinDrivers              []string
	SourcePlugins               []workSourcePluginView
	SourceWSStatuses            []pluginWSStatusView
	SourceAccounts              []protocol.ConnectorAccountSummary
	SourceAccountsLoading       bool
	SourceAccountsError         string
	Inbox                       []inboxRow
	OpenInboxCount              int
	BoardActiveCount            int
	ActivityFocus               activityFocus
	ActivityProject             string
	CharterDialog               charterDialogRequest
	ModelOptions                func() []kit.ModelOption // the open host's models
	OpenLink                    func(string)
	DecorateLink                func(*ui.Context, string) (*ui.SVG, ui.Color, string, bool)
	Hosts                       []hostInfo
	Host                        protocol.NodeID
	RemoteProjects              []remoteProject
	WakeUsage                   map[protocol.ProjectID]int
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
	Inspector                   *recipientInfo
}

type screenActions struct {
	taskActions
	Select, SelectProject func(string)
	FilterActivityProject func(string)
	Mention               func(recipientRow)
	ShowBoard             func()
	ShowInbox             func()
	OpenInboxOn           func(protocol.NodeID)
	OpenProject           func(protocol.ProjectID)
	OpenCharterDialog     func(protocol.ProjectID)
	SaveCharter           func(protocol.NodeID, service.Charter, uint64, func(error))
	CloseCharterDialog    func(uint64)
	OpenSourcesDialog     func(protocol.ProjectID)
	OpenPluginMarket      func()
	OpenFeedback          func(protocol.ProjectID, string)
	RefreshSourceAccounts func()
	SaveProjectSource     func(service.ProjectSource, uint64, func(error))
	DeleteProjectSource   func(protocol.ProjectID, string, uint64, func(error))
	StartChannelQR        func(driver string, done func(qrToken, qrURL string, err error))
	PollChannelQR         func(driver, qrToken string, done func(status string, cfg map[string]string, err error))
	PollProjectSources    func(protocol.ProjectID, string, func(int, error))
	PromoteTriageItem     func(protocol.ProjectID, uint64, func(service.Item, error))
	DismissTriageItem     func(protocol.ProjectID, uint64, func(error))
	DismissTriageItems    func([]service.TriageItem, func(int, error))
	HandoffTriageItem     func(protocol.ProjectID, uint64, func(error))
	ReadTriageDetail      func(protocol.ProjectID, uint64, bool, func(service.TriageDetail, string, error))
	OpenContactEditor     func(kind, id string)
	OpenMemory            func(protocol.NodeID, view.MemoryFilter) bool
	ResolveInbox          func(uint64, string)
	OpenInboxItem         func(inboxRow)
	ReplyInboxOption      func(inboxRow, string, string, func(error))
	OpenTaskByID          func(uint64)
	Move                  func(service.Item, service.Status)
	CancelTask            func(service.Item)
	Open, Link, Locate    func(service.Item)
	OpenActivity          func(string)
}

type workbench struct {
	ctx            context.Context
	visible        func() bool
	sidebarVisible func() bool
	showing        bool
	services       view.Services
	store          *service.Store
	unsubscribe    func()
	unwatchStore   func()
	storeDirty     atomic.Bool
	cancelReads    context.CancelFunc
	readContext    context.Context
	dirty          atomic.Bool
	active, closed bool

	view                     workspaceView
	selected                 string
	board                    bool
	boardFilter              string
	boardItem                uint64
	pendingFocus             protocol.SessionID
	activityFocus            activityFocus
	activityProject          string
	charterDialogSeq         uint64
	charterDialogReq         charterDialogRequest
	sourcePackages           []string
	builtinDrivers           []string
	sourcePlugins            []workSourcePluginView
	sourceWSStatuses         []pluginWSStatusView
	sourceAccounts           []protocol.ConnectorAccountSummary
	sourceAccountsGen        uint64
	sourceAccountsBusy       bool
	sourceAccountsErr        string
	historyKey               [2]uint64
	taskHistory              []service.TaskRecord
	inspectorHistoryKey      string
	inspectorHistory         []service.TaskRecord
	contactMemories          *contactMemoryRead
	taskStopMu               sync.Mutex
	taskStopRequests         map[taskStopTarget]protocol.Request
	taskStopInFlight         map[taskStopTarget]bool
	nodeWorkDirty            atomic.Bool
	nodeWorkReading          bool
	leadActivityKey          string
	activeSessionActivityKey string
	lastUnread               int
	router                   *assistantLinkRouter
	linkMu                   sync.Mutex
	linkNode                 protocol.NodeID
	pendingLink              *assistantDeepLink
	data                     catalog
	hosts                    hostState
	historyBots              map[string]service.HistoricalBotIdentity
	historyLeads             map[protocol.SessionID]string
	handoffs                 []*handoffDraft
	groups                   []service.Group
	bindings                 []service.Binding
	items                    []service.Item
	charters                 []service.Charter
	bots                     []service.Bot
	reports                  []service.Report
	inbox                    []service.InboxItem
	proposals                []deskProposal
	pendingDeskSession       protocol.SessionID
	wakeUsage                map[protocol.ProjectID]int
	minutes                  []service.MeetingMinutes
	sources                  []service.ProjectSource
	triage                   []service.TriageItem
	contactPermissions       map[string]protocol.Permission
	locale                   string
	autoChartered            map[protocol.ProjectID]bool
	loaded                   bool
	reloading, mutating      bool
	workGen                  uint64
	reloadGen, mutateGen     uint64
	err                      error
	boardReadError           bool
	errSeq                   uint64

	conversations   map[service.Scope]view.Conversation
	opened          *protocol.SessionID // nil uses the default; zero selects an unsent draft
	openedActivity  activityTarget
	revealed        bool   // the details column was asked to show the open chat
	chatLifetime    uint64 // advances when a chat closes or the page hides
	pageLifetime    uint64 // advances when the assistant page hides
	checkedLegacy   protocol.RequestID
	previews        map[protocol.SessionID]string
	previewVersions map[protocol.SessionID]previewKey
	previewBusy     bool
	projection      screen
}

func bindWindow(binding native.WindowContext, store *service.Store, router *assistantLinkRouter) native.WindowBinding {
	s, ok := view.WindowServices(binding.Context)
	if !ok {
		return native.WindowBinding{}
	}
	p := &workbench{
		ctx: binding.Context, visible: binding.Visible, sidebarVisible: binding.SidebarVisible, services: s, store: store, router: router,
		linkNode:      s.Node,
		view:          viewBoard,
		selected:      sailry,
		board:         true,
		boardFilter:   boardAllProjects,
		conversations: make(map[service.Scope]view.Conversation),
	}
	p.hosts.base, p.hosts.localStore = s, store
	if router != nil {
		router.attach(p)
	}
	actions := screenActions{
		taskActions: p.taskActions(),
		Select:      p.selectRecipient, SelectProject: p.selectProject, Mention: p.mentionRecipient,
		ShowBoard: p.showBoard, ShowInbox: p.showInbox, OpenInboxOn: p.openInboxOn,
		FilterActivityProject: func(project string) {
			if p.activityProject != project {
				p.activityProject = project
				p.invalidate()
			}
		},
		OpenProject:       p.openProject,
		OpenCharterDialog: p.openCharterDialog, CloseCharterDialog: p.closeCharterDialog, SaveCharter: p.saveCharter,
		OpenPluginMarket: func() {
			if p.services.OpenPage != nil {
				p.services.OpenPage("page:settings_plugins")
			}
		},
		OpenFeedback:      p.openFeedback,
		OpenSourcesDialog: p.openSourcesDialog, RefreshSourceAccounts: p.refreshSourceAccounts,
		SaveProjectSource: p.saveProjectSource, DeleteProjectSource: p.deleteProjectSource,
		StartChannelQR: p.startChannelQR, PollChannelQR: p.pollChannelQR,
		PollProjectSources: p.pollProjectSources, PromoteTriageItem: p.promoteTriageItem, DismissTriageItem: p.dismissTriageItem, ReadTriageDetail: p.readTriageDetail,
		DismissTriageItems: p.dismissTriageItems, HandoffTriageItem: p.handoffTriageItem,
		OpenContactEditor: func(kind, id string) {
			if p.services.OpenRosterEditor != nil {
				p.services.OpenRosterEditor(p.services.Node, kind, id)
			}
		},
		OpenMemory:   s.OpenMemory,
		ResolveInbox: p.resolveInbox, OpenInboxItem: p.openInboxItem, ReplyInboxOption: p.replyInboxOption,
		OpenTaskByID: p.openTaskByID,
		Move:         p.move, CancelTask: p.cancelBoardItem, Open: p.openItem, Link: p.link, Locate: p.locateItem, OpenActivity: p.openActivity,
	}
	return native.WindowBinding{
		Sync: p.sync, Close: p.close, SessionMenuEntry: p.sessionMenuEntry,
		SidebarSections: func(c *ui.Context) []native.SidebarSection { return p.chatSidebarSections(c, actions) },

		// The main area switches between the full-width work board, Inbox,
		// independent conversation.
		Render: func(c *ui.Context) {
			p.locale = c.Locale()
			s := p.projection
			switch s.View {
			case viewBoard:
				s.ReadOnly = s.BoardReadOnly
				renderBody(c, s, actions, nil)
			case viewInbox:
				s.ReadOnly = s.BoardReadOnly
				renderBody(c, s, actions, func(c *ui.Context) {
					renderInboxView(c, s, actions)
				})
			default:
				renderBody(c, s, actions, func(c *ui.Context) {
					if activity := s.ActivityView; activity != nil {
						p.renderActivityConversation(c, *activity)
						return
					}
					p.renderChat(c, actions)
				})
			}
			// Charter setup/settings dialog, Sources dialog and open task modal render over any view.
			renderCharterDialog(c, s, actions)
			renderChannelDialog(c, s, actions)
			if task := p.projection.Task; task != nil {
				p.renderTaskModal(c, *task)
			}
		},
		Slots: func() native.WorkspaceSlots {
			s := p.projection
			slots := native.WorkspaceSlots{
				PreferenceKey: string(PageID), MinDetailsWidth: 320,
			}
			switch s.View {
			case viewBoard:
				slots.Title = func(c *ui.Context) { renderTitle(c, s, actions) }
				slots.Header = func(c *ui.Context) { renderHeader(c, s, actions) }
				return slots
			case viewInbox:
				slots.Title = renderInboxTitle
				slots.Header = func(c *ui.Context) { renderInboxHeader(c, s, actions) }
				return slots
			}
			if activity := s.ActivityView; activity != nil {
				slots.Title = func(c *ui.Context) { renderActivityHeader(c, *activity, p.closeActivity) }
			} else {
				scope := p.scope()
				slots.Title = func(c *ui.Context) { renderTitle(c, s, actions) }
				slots.Header = func(c *ui.Context) { p.renderChatHeaderActions(c, scope, actions) }
			}
			if s.Inspector != nil {
				info := *s.Inspector
				slots.DetailsLabel = "code-assistant-details"
				slots.DetailsHeader = func(c *ui.Context) { renderInspectorHeader(c, info) }
				slots.Details = func(c *ui.Context) { renderChatInspector(c, s, actions) }
			}
			return slots
		},
	}
}

func (p *workbench) sync() {
	visible := p.visible()
	if p.closed || p.ctx.Err() != nil || (!visible && (p.sidebarVisible == nil || !p.sidebarVisible())) {
		if p.active {
			p.hide()
		}
		return
	}
	if p.showing != visible {
		p.showing = visible
		p.dirty.Store(true)
		if !visible {
			p.charterDialogReq = charterDialogRequest{}
			p.pruneConversations(service.Scope{}, false)
			p.revealed = false
			p.openedActivity = activityTarget{}
			p.boardItem = 0
			p.pageLifetime++
		}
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
	if p.dirty.Swap(false) {
		if p.syncHosts() {
			return
		}
		// Conversation and activity state are independent of the board's card filter.
		wasConnected, previousWorkCursor, previousNoticeKey, previousApprovals := p.data.connected, p.data.workCursor, p.data.noticeKey, p.data.deskApprovals
		p.data = readCatalog(p.services, p.bindings, p.groups...)
		p.data.addBots(p.bots)
		p.pruneTaskStops()
		nextLeadActivity := leadSessionsFingerprint(p.data.leadSessions)
		leadChanged := nextLeadActivity != p.leadActivityKey
		p.leadActivityKey = nextLeadActivity
		nextActiveSess := sessionActivityFingerprint(p.data.sessions, p.projection.Session)
		activeSessChanged := nextActiveSess != p.activeSessionActivityKey
		p.activeSessionActivityKey = nextActiveSess
		unread := p.unreadNoticeCount()
		noticesChanged := previousNoticeKey != p.data.noticeKey || unread != p.lastUnread || p.data.deskApprovals != previousApprovals
		p.lastUnread = unread
		if previousWorkCursor != p.data.workCursor || !wasConnected && p.data.connected || leadChanged || activeSessChanged || noticesChanged {
			p.nodeWorkDirty.Store(true)
			if p.useNodeBoard() || leadChanged || activeSessChanged {
				p.storeDirty.Store(true)
			}
		}
		if !wasConnected && p.data.connected {
			clear(p.previews)
			clear(p.previewVersions)
		}
		if !p.reloading && !p.mutating && p.storeDirty.Swap(false) {
			p.reload()
		}
		p.applyPendingDeepLink()
		if p.data.cardSessions != nil && p.pendingDeskSession != (protocol.SessionID{}) {
			id := p.pendingDeskSession
			p.pendingDeskSession = protocol.SessionID{}
			p.openSession(p.services.Node, id)
		}
		p.importAssignments()
		previousGroup := p.projection.Identity.Key
		p.projectScreen()
		if visible && p.projection.View == viewRecipient && p.projection.Identity.Group == "team" &&
			(previousGroup != p.projection.Identity.Key || previousWorkCursor != p.data.workCursor || !wasConnected && p.data.connected) {
			p.refreshSourceAccounts()
		}
		if p.visible() && p.view == viewBoard {
			if project, found := p.projectByKey(p.boardFilter); found {
				p.ensureDefaultCharter(project.id)
			}
		}
		p.refreshNodeWork()
		if visible {
			p.refreshPreviews()
			p.recoverLegacyBinding()
		}
		return
	}
	if !p.reloading && !p.mutating && p.storeDirty.Swap(false) {
		p.reload()
	}
	if p.hasPendingDeepLink() {
		p.applyPendingDeepLink()
		if !p.hasPendingDeepLink() {
			p.projectScreen()
		}
	}
	p.stageHandoff()
	// Header selections are local to the mount; no Node change is required.
	if selected := p.projection.Conversation.SelectedSession; selected != nil && selected() != p.projection.Session {
		p.projectScreen()
	}
}

func (p *workbench) hide() {
	p.active = false
	p.workGen++
	p.reloadGen++
	p.mutateGen++
	p.reloading, p.mutating = false, false
	p.hosts.gen++
	p.hosts.reading = false
	p.autoChartered = nil
	p.charterDialogReq = charterDialogRequest{}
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
	p.pendingFocus = protocol.SessionID{}
	// The open chat stays the intent to restore; its frame's unmount belongs
	// to this lifetime, and the return reveals the column again.
	p.revealed = false
	p.chatLifetime++
	p.pageLifetime++
	p.historyKey, p.taskHistory = [2]uint64{}, nil
	p.inspectorHistoryKey, p.inspectorHistory = "", nil
	p.clearContactMemories()
	p.nodeWorkReading = false
	p.leadActivityKey = ""
	p.activeSessionActivityKey = ""
	p.lastUnread = 0
	p.data, p.projection = catalog{}, screen{}
	p.items, p.bindings, p.groups, p.charters, p.reports, p.inbox, p.loaded = nil, nil, nil, nil, nil, nil, false
	p.wakeUsage, p.minutes = nil, nil
	p.sources, p.triage = nil, nil
	p.contactPermissions = nil
	p.sourcePackages, p.sourceAccounts, p.sourceAccountsBusy, p.sourceAccountsErr = nil, nil, false, ""
	p.builtinDrivers, p.sourcePlugins, p.sourceWSStatuses = nil, nil, nil
	p.sourceAccountsGen++
	p.proposals = nil
	p.activityProject = ""
	p.pendingDeskSession = protocol.SessionID{}
}

func (p *workbench) contactPermission(target string) protocol.Permission {
	key := service.NormalizeContactPermissionTarget(target)
	if perm, ok := p.contactPermissions[key]; ok {
		if perm == protocol.PermissionFull {
			return protocol.PermissionFull
		}
	}
	return protocol.PermissionProject
}

func (p *workbench) setContactPermission(target string, perm protocol.Permission) {
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	if !p.projection.CanWrite || !p.data.connected || p.mutating || (store == nil && !useNode) || services.Post == nil || services.Async == nil {
		return
	}
	key := service.NormalizeContactPermissionTarget(target)
	if p.contactPermission(key) == perm {
		return
	}
	prev, hadPrev := p.contactPermissions[key]
	if p.contactPermissions == nil {
		p.contactPermissions = map[string]protocol.Permission{}
	}
	if perm == protocol.PermissionProject {
		delete(p.contactPermissions, key)
	} else {
		p.contactPermissions[key] = perm
	}
	p.invalidate()
	p.runAfter(func() error {
		if useNode {
			_, err := callNodeBoard[struct{}](services, ctx, "set_contact_permission", protocol.ProjectID{}, map[string]any{
				"target":     key,
				"permission": perm,
			})
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		return store.SetContactPermission(key, perm)
	}, func(err error) {
		if err != nil {
			if hadPrev {
				if p.contactPermissions == nil {
					p.contactPermissions = map[string]protocol.Permission{}
				}
				p.contactPermissions[key] = prev
			} else {
				delete(p.contactPermissions, key)
			}
			p.setErr(err)
			p.invalidate()
		}
	})
}

func (p *workbench) close() {
	p.closed = true
	p.handoffs = nil
	p.workGen++
	p.reloadGen++
	p.mutateGen++
	p.reloading, p.mutating = false, false
	p.hosts.gen++
	p.hosts.reading = false
	if p.router != nil {
		p.router.detach(p)
	}
	if p.active {
		p.hide()
	}
	for key, mounted := range p.conversations {
		mounted.Close()
		delete(p.conversations, key)
	}
}

func (p *workbench) unreadNoticeCount() int {
	if p.services.Unread == nil {
		return 0
	}
	return p.services.Unread(string(PageID))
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
	if p.activeView() == viewRecipient && p.selected != "" && p.selected != sailry && p.data.connected && p.data.cardSessions != nil {
		if resolved, _, exists := resolveBotSchemeRecipient(p, p.selected); exists {
			p.selected = resolved
		} else if p.opened != nil && deskRecipient(p.data.sessions[*p.opened]) == p.selected {
			// Keep a selected transcript readable after its contact is removed.
			p.selected = sailry
			p.focusConversation(*p.opened)
		} else if p.services.OpenSession != nil && (p.visible == nil || p.visible()) {
			p.selected, p.view, p.board = sailry, viewBoard, true
			p.pendingFocus, p.opened, p.openedActivity = protocol.SessionID{}, nil, activityTarget{}
			p.services.OpenSession(p.services.Node, protocol.SessionID{})
		}
	}
	activeView := p.activeView()
	p.view = activeView
	p.board = activeView == viewBoard
	scope := p.scope()
	openInbox := p.buildCommandCenterInbox()
	charterProjects := p.buildProjectNavRows(openInbox)
	s := screen{
		View:                  activeView,
		ActivityFocus:         p.activityFocus,
		Board:                 activeView == viewBoard,
		Selected:              p.selected,
		Charters:              p.charters,
		CharterProjects:       charterProjects,
		Sources:               p.sources,
		PageLifetime:          p.pageLifetime,
		SourcePackages:        p.sourcePackages,
		BuiltinDrivers:        p.builtinDrivers,
		SourcePlugins:         p.sourcePlugins,
		SourceWSStatuses:      p.sourceWSStatuses,
		SourceAccounts:        p.sourceAccounts,
		SourceAccountsLoading: p.sourceAccountsBusy,
		SourceAccountsError:   p.sourceAccountsErr,
		Inbox:                 openInbox,
		OpenInboxCount:        pendingInboxCount(openInbox) + p.openIssueCount(),
		CharterDialog:         p.charterDialogReq,
		Hosts:                 p.hosts.list,
		Host:                  p.services.Node,
		ModelOptions:          p.modelOptions,
		OpenLink:              p.openInlineLink,
		DecorateLink: func(c *ui.Context, dest string) (*ui.SVG, ui.Color, string, bool) {
			return decorateInlineLink(c, p.router, p.services.Node, dest)
		},
		WakeUsage:             p.wakeUsage,
		LinkProject:           scope.Project,
		ActivityOnline:        p.data.activityOnline,
	}
	if p.activityProject != "" && p.activityProject != boardAllProjects {
		if _, found := p.projectByKey(p.activityProject); !found {
			p.activityProject = boardAllProjects
		}
	}
	s.ActivityProject = p.activityProject
	p.projectRemoteRows(&s)
	s.Contacts = p.sidebarContacts()
	if p.visible != nil && !p.visible() {
		// Only navigation is mounted while an ordinary conversation is open.
		for _, item := range p.items {
			if item.Node == s.Host && item.Status == service.InProgress {
				s.BoardActiveCount++
			}
		}
		p.projection = s
		return
	}
	// Preserve the board's project filter across switches between views.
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
		if project.id != (protocol.ProjectID{}) {
			s.AvailableProjects = append(s.AvailableProjects, project.projectRow)
		}
	}
	if p.err != nil && (!p.boardReadError || activeView != viewRecipient || p.boardItem != 0) {
		s.Error = p.err.Error()
		s.ErrorSeq = p.errSeq
	}
	for _, r := range p.data.recipients {
		row := r.recipientRow
		if session, ok := p.conversationSession(p.scopeFor(r.Key)); ok {
			row.Waiting = p.data.connected && session.Activity.Waiting != nil
		}
		s.Recipients = append(s.Recipients, row)
		if row.Key == p.selected {
			s.Identity = row
		}
	}

	hasBackend := p.store != nil || p.useNodeBoard()
	s.BoardReadOnly = !hasBackend || (!p.loaded && !p.reloading) || !p.data.connected
	s.CanWrite = hasBackend && p.loaded && p.data.connected && !p.mutating

	var activeScope service.Scope
	var hasActiveMount bool
	var ready, inScope, legacy bool
	var session view.Session

	switch activeView {
	case viewBoard:
		r, validRecipient := p.data.recipient(p.selected)
		if p.opened != nil {
			s.Session = *p.opened
		} else if sess, ok := p.conversationSession(scope); ok {
			s.Session = sess.ID
		}
		session, inScope = p.sessionInScope(scope, s.Session)
		legacy = !inScope && p.matchesProjectHistory(scope, session)
		ready = validRecipient && (inScope || legacy)
		s.ReadOnly = s.BoardReadOnly
		s.CanLink = s.CanWrite && ready && inScope && r.Key != "" && p.store != nil
	case viewRecipient:
		r, validRecipient := p.data.recipient(p.selected)
		if p.opened != nil {
			s.Session = *p.opened
		} else if sess, ok := p.conversationSession(scope); ok {
			s.Session = sess.ID
		}
		mount := validRecipient && (p.visible == nil || p.visible())
		if mount {
			s.Conversation = p.mountConversation(scope, r, s.Session)
			activeScope, hasActiveMount = scope, true
			p.syncMountedSession(&s.Session, s.Conversation)
		}
		session, inScope = p.sessionInScope(scope, s.Session)
		legacy = !inScope && p.matchesProjectHistory(scope, session)
		ready = validRecipient && (inScope || legacy)
		s.Identity.Waiting = ready && p.data.connected && session.Activity.Waiting != nil
		s.ReadOnly = !p.data.connected || legacy
		s.CanLink = s.CanWrite && ready && inScope && p.store != nil
		if validRecipient {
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
	case viewInbox:
		p.projectGlobalLists(&s)

	default:
		s.ReadOnly = s.BoardReadOnly
	}
	p.pruneConversations(activeScope, hasActiveMount)

	for _, item := range p.items {
		if item.Node != p.services.Node {
			continue
		}
		if item.Status == service.InProgress {
			s.BoardActiveCount++
		}
		if s.CardMeta == nil {
			s.CardMeta = make(map[uint64]cardMeta)
		}
		s.CardMeta[item.ID] = p.cardMetadata(item)
		var taskSession protocol.SessionID
		if source := p.cardSource(item); source != nil && !source.Archived {
			taskSession = source.ID
			if s.AvailableLinks == nil {
				s.AvailableLinks = make(map[uint64]bool)
			}
			s.AvailableLinks[item.ID] = true
		}
		if activeView == viewInbox && (p.activityProject == "" || p.activityProject == boardAllProjects || p.activityProject == item.Project.String()) {
			s.ProjectItems = append(s.ProjectItems, item)
		}
		shown := !filtered || item.Project == filter.id
		if shown {
			s.Items = append(s.Items, item)
		}
		if item.ID == p.boardItem {
			s.Task = &boardTask{item: item, session: taskSession, facts: p.taskPaneFacts(item)}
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
	if activeView == viewInbox {
		s.ProjectActivity = p.projectActivityHistory(s)
	} else if activeView == viewRecipient {
		s.Inspector = p.buildRecipientInfo(s)
	}
	if activeView == viewInbox {
		s.Feed = buildWorkFeed(s)
	}
	p.projectContactMemories(&s)
	p.projection = s
	p.stageHandoff()
	p.refreshTaskHistory()
	p.refreshInspectorHistory()
	if p.visible == nil || p.visible() {
		p.revealChat()
	}
}

func (p *workbench) importAssignments() {
	store := p.store
	if store == nil || !p.loaded || !p.data.connected || p.reloading || p.mutating || p.err != nil || len(p.data.assignments) == 0 {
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
		p.run(func() error { return store.ImportAssignments(missing) })
	}
}

func (p *workbench) syncMountedSession(sessionOut *protocol.SessionID, mounted view.Conversation) {
	if p.pendingFocus != (protocol.SessionID{}) {
		target := p.pendingFocus
		if mounted.SelectedSession != nil && mounted.SelectedSession() == target {
			p.pendingFocus = protocol.SessionID{}
			*sessionOut = target
			return
		}
		if mounted.FocusSession != nil && mounted.FocusSession(target) {
			if mounted.SelectedSession != nil && mounted.SelectedSession() == target {
				p.pendingFocus = protocol.SessionID{}
			}
			*sessionOut = target
			return
		}
		p.pendingFocus = protocol.SessionID{}
	}
	if selected := mounted.SelectedSession; selected != nil {
		*sessionOut = selected()
		if p.opened == nil || *p.opened != *sessionOut {
			id := *sessionOut
			p.opened = &id
		}
	}
}

func (p *workbench) selectRecipient(key string) {
	if resolved, current, ok := resolveBotSchemeRecipient(p, key); ok {
		key = resolved
		if deskAssociation(current) == nil {
			return
		}
		if mounted := p.conversations[p.scopeFor(key)]; mounted.ResumeConversation != nil {
			mounted.ResumeConversation()
		}
	}
	// A link or sidebar click may precede the roster or outlive a contact.
	// Reconcile the requested identity with the next connected snapshot.
	if p.selected != key || p.view != viewRecipient {
		p.revealed = false
	}
	p.pendingFocus, p.opened = protocol.SessionID{}, nil
	p.selected, p.view, p.board = key, viewRecipient, false
	p.openedActivity = activityTarget{}
	p.charterDialogReq = charterDialogRequest{}
	p.checkedLegacy = protocol.RequestID{}
	p.invalidate()
}

func (p *workbench) mentionRecipient(row recipientRow) {
	if p.view != viewRecipient || p.projection.Conversation.InsertMention == nil || row.ID == "" {
		return
	}
	if p.openedActivity != (activityTarget{}) {
		p.openedActivity = activityTarget{}
		p.invalidate()
	}
	p.projection.Conversation.InsertMention(row.Group, row.ID)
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

// showBoard returns the main workspace to the board, preserving its project filter.
func (p *workbench) showBoard() {
	p.view, p.board, p.revealed, p.opened = viewBoard, true, false, nil
	p.pendingFocus = protocol.SessionID{}
	p.chatLifetime++
	p.openedActivity = activityTarget{}
	p.checkedLegacy = protocol.RequestID{}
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
	inChat := p.view == viewRecipient && p.projection.Selected == p.selected
	if !inChat || !p.data.connected {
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
		if target.parent == (protocol.SessionID{}) && target.dispatch == (protocol.SessionID{}) &&
			(p.ownsConversation(sessionScope(target.node, *session, p.selected), *session) || p.matchesProjectHistory(p.scopeFor(sailry), *session)) {
			p.closeActivity()
			p.focusConversation(session.ID)
			return
		}
		// The fixed activity mount cannot select another recipient, adopt the
		// parent's draft, or fall back to the project's conversation.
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
	if session, ok := p.data.sessions[id]; node == p.services.Node && ok {
		target := deskRecipient(session)
		if p.matchesProjectHistory(p.scopeFor(sailry), session) || target != "" && p.matchesProjectHistory(p.scopeFor(target), session) {
			p.focusConversation(id)
			return
		}
		if target := associatedRecipient(session); target != "" {
			scope := sessionScope(node, session, target)
			if p.ownsConversation(scope, session) {
				p.focusConversation(id)
				return
			}
		}
		for _, b := range p.bindings {
			if b.Ready && b.Session == id && p.ownsConversation(b.Scope, session) {
				p.focusConversation(id)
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
		useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
		p.run(func() error {
			if useNode {
				_, err := callNodeBoard[service.Item](services, ctx, "card_move", item.Project, map[string]any{
					"item":     item.ID,
					"revision": item.Revision,
					"status":   status,
				})
				return err
			}
			if store == nil {
				return errors.New("assistant workspace unavailable")
			}
			_, err := store.Move(item.ID, item.Revision, status)
			return err
		})
	}
}

func (p *workbench) link(item service.Item) {
	scope, id := p.scope(), p.projection.Session
	store := p.store
	if store == nil || !p.projection.CanLink || item.Node != scope.Node || item.Project != scope.Project || p.opened != nil && *p.opened != id {
		return
	}
	if selected := p.conversations[scope].SelectedSession; selected != nil && selected() != id {
		return
	}
	if session, ok := p.sessionInScope(scope, id); ok {
		p.run(func() error { _, err := store.Link(item.ID, item.Revision, session.ID); return err })
	}
}

func (p *workbench) setErr(err error) {
	p.err = err
	p.boardReadError = false
	if err != nil {
		p.errSeq++
	}
}

func (p *workbench) reload() { p.run(nil) }

func (p *workbench) run(work func() error) { p.runAfter(work, nil) }

func (p *workbench) runAfter(work func() error, done func(error)) {
	useNode, services, store := p.useNodeBoard(), p.services, p.store
	readCtx := p.readContext
	isMutation := work != nil
	busy := p.reloading || p.mutating
	if isMutation {
		busy = p.mutating
	}
	if (store == nil && !useNode) || busy || services.Post == nil || services.Async == nil {
		if done != nil {
			done(errors.New("assistant workspace unavailable"))
		}
		return
	}
	var rgen, mgen uint64
	if isMutation {
		p.mutating = true
		p.workGen++
		p.mutateGen++
		mgen = p.mutateGen
	} else {
		p.reloading = true
		p.reloadGen++
		rgen = p.reloadGen
	}
	gen := p.workGen
	charterRequest := p.charterDialogReq.seq
	p.invalidate()
	if !services.Async(func() {
		var err error
		if work != nil {
			err = work()
		}
		state, readErr := readBoard(services, store, readCtx, useNode)
		services.Post(func(*ui.Context) {
			if p.closed {
				return
			}
			if isMutation {
				if p.mutateGen == mgen {
					p.mutating = false
				}
			} else if p.reloadGen == rgen {
				p.reloading = false
			}
			if p.workGen != gen {
				return
			}
			p.loaded = p.active && readErr == nil
			if p.loaded {
				if p.charterDialogReq.seq == charterRequest {
					p.charterDialogReq.refreshing = false
				}
				p.items, p.bindings, p.groups, p.charters, p.reports, p.inbox = state.Items, state.Bindings, state.Groups, state.Charters, state.Reports, state.Inbox
				p.bots = state.Bots
				p.setHistoryBots(state.HistoryBots)
				p.proposals = state.Proposals
				p.wakeUsage, p.minutes = state.WakeUsage, state.Minutes
				p.sources, p.triage = state.Sources, state.TriageItems
				p.contactPermissions = maps.Clone(state.ContactPermissions)
			} else {
				p.items, p.bindings, p.groups, p.charters, p.reports, p.inbox = nil, nil, nil, nil, nil, nil
				p.bots = nil
				p.setHistoryBots(nil)
				p.proposals = nil
				p.wakeUsage, p.minutes = nil, nil
				p.sources, p.triage = nil, nil
				p.contactPermissions = nil
			}
			if done != nil && p.active {
				done(err) // A read failure must not turn an admitted save into a retry.
			}
			if err == nil {
				p.setErr(readErr)
				p.boardReadError = readErr != nil
			} else if done == nil {
				p.setErr(err)
			}
			if p.active {
				p.invalidate()
			}
		})
	}) {
		if isMutation {
			if p.mutateGen == mgen {
				p.mutating = false
			}
		} else if p.reloadGen == rgen {
			p.reloading = false
		}
		if done != nil {
			done(errors.New("assistant workspace unavailable"))
		}
	}
}

func (p *workbench) refreshPreviews() {
	services := p.services
	if p.previewBusy || !p.data.connected || services.Prepare == nil || services.Execute == nil || services.Async == nil || services.Post == nil {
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
	if len(ids) == 0 {
		return
	}
	ctx := p.readContext
	node := services.Node
	p.previewBusy = true
	if !services.Async(func() {
		texts, err := readPreviews(ctx, services, ids)
		services.Post(func(*ui.Context) {
			if p.closed || p.readContext != ctx || p.services.Node != node {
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
