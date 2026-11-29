// Package desktop contributes Code's native assistant and work board page.
package desktop

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const PageID native.Page = "page:code-assistant"

const boardAllProjects = "all-projects"

// assistantIcon is the Work page's rail mark: Lucide's briefcase-business
// (ISC, see NOTICE). The Bot keeps its own head inside the page, so the rail
// and the Bot row no longer share one picture.
var assistantIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M12 12h.01"/><path d="M16 6V4a2 2 0 0 0-2-2h-4a2 2 0 0 0-2 2v2"/><path d="M22 13a18.15 18.15 0 0 1-20 0"/><rect width="20" height="14" x="2" y="6" rx="2"/></svg>`))

// Module registers one rail entry. The Shell owns its navigation and details columns.
func Module(store *service.Store) native.Module {
	return func(assembly *native.Assembly) {
		router := &assistantLinkRouter{}
		router.register(assembly)
		assembly.WorkspacePages = append(assembly.WorkspacePages, native.NativePage{
			Page:       PageID,
			Feature:    native.Feature{ID: string(PageID), Icon: assistantIcon, Label: "code-assistant", DefaultPinned: true},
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
	nameKey                    string
	Waiting                    bool
}

type projectRow struct{ Key, Name string }

type screen struct {
	View                        workspaceView
	Board                       bool
	LockedProject               bool
	CanCreateGroup              bool
	Recipients                  []recipientRow
	Identity                    recipientRow
	Selected, Error             string
	Projects                    []projectRow
	AvailableProjects           []projectRow
	Project                     string
	SelectedProject             protocol.ProjectID
	ProjectTab                  projectTab
	ProjectName                 string
	ProjectLead                 recipientRow
	Charter                     *service.Charter
	Charters                    []service.Charter
	CharterProjects             []projectNavRow
	ProjectItems                []service.Item
	ProjectReports              []service.Report
	Sources                     []service.ProjectSource
	ProjectSources              []service.ProjectSource
	ProjectTriage               []service.TriageItem
	OpenTriageCount             int
	GlobalList                  bool // Issues or Reports across projects; rows carry a project tag
	PageLifetime                uint64
	SourceAccounts              []protocol.ConnectorAccountSummary
	SourceAccountsLoading       bool
	SourceAccountsError         string
	StandingGrants              []protocol.StandingApproval
	StandingGrantsNowMs         int64
	OverviewPeriod              overviewUsagePeriod
	OverviewUsageLoading        bool
	OverviewUsageFailed         bool
	Inbox                       []inboxRow
	OpenInboxCount              int
	OpenIssueCount              int
	BoardActiveCount            int
	LeadSessionWaiting          bool
	CharterDialog               charterDialogRequest
	Bots                        []service.Bot
	BotDialog                   botDialogRequest
	ModelOptions                func() []kit.ModelOption // the open host's models
	Hosts                       []hostInfo
	Host                        protocol.NodeID
	RemoteProjects              []remoteProject
	RemoteBots                  []remoteBot
	DigestConfig                service.OwnerDigestConfig
	DigestDialogSeq             uint64
	WakeUsage                   map[protocol.ProjectID]int
	SessionMinutes              []service.MeetingMinutes
	ShowEndMeeting              bool
	CanEndMeeting               bool
	HideNewChat                 bool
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
	CreateGroup           func(string, []string, func(error))
	Select, SelectProject func(string)
	Mention               func(recipientRow)
	ShowBoard             func()
	ShowInbox             func()
	OpenInboxOn           func(protocol.NodeID)
	ShowOverview          func()
	ShowIssues            func()
	ShowReports           func()
	SelectOverviewPeriod  func(overviewUsagePeriod)
	OpenProject           func(protocol.ProjectID)
	SelectProjectTab      func(projectTab)
	OpenCharterDialog     func(protocol.ProjectID)
	SaveCharter           func(service.Charter, uint64, func(error))
	OpenBotDialog         func(string)
	OpenProjectOn         func(protocol.NodeID, protocol.ProjectID)
	SelectOn              func(protocol.NodeID, string)
	SaveBot               func(service.Bot, uint64, func(service.Bot, error))
	SaveBotOn             func(protocol.NodeID, service.Bot, func(service.Bot, error))
	DeleteBot             func(string, uint64, func(error))
	OpenSourcesDialog     func(protocol.ProjectID)
	RefreshSourceAccounts func()
	SaveProjectSource     func(service.ProjectSource, uint64, func(error))
	DeleteProjectSource   func(protocol.ProjectID, string, uint64, func(error))
	PollProjectSources    func(protocol.ProjectID, string, func(int, error))
	PromoteTriageItem     func(protocol.ProjectID, uint64, func(service.Item, error))
	DismissTriageItem     func(protocol.ProjectID, uint64, func(error))
	OpenDigestDialog      func()
	SaveDigestConfig      func(service.OwnerDigestConfig, uint64, func(error))
	EndMeeting            func(protocol.SessionID, string, func(error))
	ConfirmMinutes        func(uint64, []uint64, protocol.ProjectID, func(error))
	DismissMinutes        func(uint64, func(error))
	ResolveInbox          func(uint64, string)
	OpenInboxItem         func(inboxRow)
	ReplyInboxOption      func(inboxRow, string, string, func(error))
	OpenTaskByID          func(uint64)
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

	view                      workspaceView
	selected                  string
	board                     bool
	boardFilter               string
	boardItem                 uint64
	selectedProject           protocol.ProjectID
	projectTab                projectTab
	pendingFocus              protocol.SessionID
	charterDialogSeq          uint64
	charterDialogReq          charterDialogRequest
	botDialogSeq              uint64
	botDialogReq              botDialogRequest
	sourceAccounts            []protocol.ConnectorAccountSummary
	sourceAccountsGen         uint64
	sourceAccountsBusy        bool
	sourceAccountsErr         string
	standingGrants            []protocol.StandingApproval
	standingGrantsLoaded      bool
	standingGrantsLoading     bool
	standingGrantsObservedRev uint64
	standingGrantsFailed      bool
	standingGrantsFailedRev   uint64
	standingGrantsGen         uint64
	standingGrantsCancel      context.CancelFunc
	overviewPeriod            overviewUsagePeriod
	overviewUsage             map[protocol.ProjectID]projectUsageSummary
	overviewUsageLoaded       bool
	overviewUsageLoading      bool
	overviewUsageFailed       bool
	overviewUsageActiveKey    string
	overviewUsageFailedKey    string
	overviewUsageGen          uint64
	overviewUsageWatch        view.UsageWatch
	overviewUsageCancel       context.CancelFunc
	overviewUsageNow          func() time.Time
	digestDialogSeq           uint64
	historyKey                [2]uint64
	taskHistory               []service.TaskRecord
	inspectorHistoryKey       string
	inspectorHistory          []service.TaskRecord
	taskStopMu                sync.Mutex
	taskStopRequests          map[taskStopTarget]protocol.Request
	taskStopInFlight          map[taskStopTarget]bool
	nodeWorkDirty             atomic.Bool
	nodeWorkReading           bool
	leadActivityKey           string
	activeSessionActivityKey  string
	lastUnread                int
	router                    *assistantLinkRouter
	linkMu                    sync.Mutex
	linkNode                  protocol.NodeID
	pendingLink               *assistantDeepLink
	data                      catalog
	hosts                     hostState
	groups                    []service.Group
	bindings                  []service.Binding
	items                     []service.Item
	charters                  []service.Charter
	bots                      []service.Bot
	reports                   []service.Report
	inbox                     []service.InboxItem
	digestConfig              service.OwnerDigestConfig
	wakeUsage                 map[protocol.ProjectID]int
	minutes                   []service.MeetingMinutes
	sources                   []service.ProjectSource
	triage                    []service.TriageItem
	autoChartered             map[protocol.ProjectID]bool
	loaded                    bool
	reloading, mutating       bool
	workGen                   uint64
	reloadGen, mutateGen      uint64
	err                       error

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
	peek            sidebarPeek
}

func bindWindow(binding native.WindowContext, store *service.Store, router *assistantLinkRouter) native.WindowBinding {
	s, ok := view.WindowServices(binding.Context)
	if !ok {
		return native.WindowBinding{}
	}
	p := &workbench{
		ctx: binding.Context, visible: binding.Visible, services: s, store: store, router: router,
		linkNode:      s.Node,
		view:          viewBoard,
		selected:      sailry,
		board:         true,
		boardFilter:   boardAllProjects,
		projectTab:    projectTabLead,
		conversations: make(map[service.Scope]view.Conversation),
	}
	p.hosts.base, p.hosts.localStore = s, store
	if router != nil {
		router.attach(p)
	}
	actions := screenActions{
		taskActions: p.taskActions(),
		CreateGroup: p.createGroup, Select: p.selectRecipient, SelectProject: p.selectProject, Mention: p.mentionRecipient,
		ShowBoard: p.showBoard, ShowInbox: p.showInbox, OpenInboxOn: p.openInboxOn, ShowOverview: p.showOverview, ShowIssues: p.showIssues, ShowReports: p.showReports, SelectOverviewPeriod: p.selectOverviewPeriod,
		OpenProject: p.openProject, SelectProjectTab: p.selectProjectTab,
		OpenCharterDialog: p.openCharterDialog, SaveCharter: p.saveCharter,
		OpenBotDialog: p.openBotDialog, SaveBot: p.saveBot, SaveBotOn: p.saveBotOn, DeleteBot: p.deleteBot,
		OpenProjectOn: p.openProjectOn, SelectOn: p.selectRecipientOn,
		OpenSourcesDialog: p.openSourcesDialog, RefreshSourceAccounts: p.refreshSourceAccounts,
		SaveProjectSource: p.saveProjectSource, DeleteProjectSource: p.deleteProjectSource,
		PollProjectSources: p.pollProjectSources, PromoteTriageItem: p.promoteTriageItem, DismissTriageItem: p.dismissTriageItem,
		OpenDigestDialog: p.openDigestDialog, SaveDigestConfig: p.saveDigestConfig,
		EndMeeting: p.endMeeting, ConfirmMinutes: p.confirmMinutes, DismissMinutes: p.dismissMinutes,
		ResolveInbox: p.resolveInbox, OpenInboxItem: p.openInboxItem, ReplyInboxOption: p.replyInboxOption,
		OpenTaskByID: p.openTaskByID,
		Move:         p.move, Open: p.openItem, Link: p.link, Locate: p.locateItem, OpenActivity: p.openActivity,
	}
	return native.WindowBinding{
		Sync: p.sync, Close: p.close,
		SidebarSections: func(c *ui.Context) []native.SidebarSection { return p.chatSidebarSections(c, actions) },
		// The main area switches between the full-width work board, Inbox,
		// Overview, a project's Lead/Board/Reports workspace, or a recipient's
		// independent conversation.
		Render: func(c *ui.Context) {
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
			case viewOverview:
				s.ReadOnly = s.BoardReadOnly
				renderBody(c, s, actions, func(c *ui.Context) {
					renderOverviewView(c, s, actions)
				})
			case viewIssues:
				s.ReadOnly = s.BoardReadOnly
				renderBody(c, s, actions, func(c *ui.Context) {
					renderProjectTriage(c, s, actions)
				})
			case viewReports:
				s.ReadOnly = s.BoardReadOnly
				renderBody(c, s, actions, func(c *ui.Context) {
					renderProjectReports(c, s, actions)
				})
			case viewProject:
				switch s.ProjectTab {
				case projectTabBoard:
					projBoard := s
					projBoard.Items = s.ProjectItems
					projBoard.Project = s.SelectedProject.String()
					projBoard.LockedProject = true
					projBoard.ReadOnly = s.BoardReadOnly
					renderBody(c, projBoard, actions, nil)
				case projectTabTriage:
					s.ReadOnly = s.BoardReadOnly
					renderBody(c, s, actions, func(c *ui.Context) {
						renderProjectTriage(c, s, actions)
					})
				case projectTabReports:
					s.ReadOnly = s.BoardReadOnly
					renderBody(c, s, actions, func(c *ui.Context) {
						renderProjectReports(c, s, actions)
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
			default:
				renderBody(c, s, actions, func(c *ui.Context) {
					if activity := s.ActivityView; activity != nil {
						p.renderActivityConversation(c, *activity)
						return
					}
					p.renderChat(c, actions)
				})
			}
			// Charter setup/settings dialog, Sources dialog, Owner Digest dialog, and open task modal render over any view.
			renderCharterDialog(c, s, actions)
			renderBotDialog(c, s, actions)
			renderDigestDialog(c, s, actions)
			if task := p.projection.Task; task != nil {
				p.renderTaskModal(c, *task)
			}
		},
		Slots: func() native.WorkspaceSlots {
			s := p.projection
			slots := native.WorkspaceSlots{
				PreferenceKey: string(PageID), MinNavigationWidth: 200, MinDetailsWidth: 320,
				Navigation: func(c *ui.Context) { renderNavigation(c, s, actions) },
			}
			switch s.View {
			case viewBoard:
				slots.Title = func(c *ui.Context) { renderTitle(c, s, actions) }
				slots.Header = func(c *ui.Context) { renderHeader(c, s, actions) }
				return slots
			case viewInbox:
				slots.Title = func(c *ui.Context) { renderInboxTitle(c, s) }
				slots.Header = func(c *ui.Context) { renderInboxHeader(c, s) }
				return slots
			case viewOverview:
				slots.Title = func(c *ui.Context) { renderOverviewTitle(c, s, actions) }
				slots.Header = func(c *ui.Context) { renderOverviewHeader(c, s, actions) }
				return slots
			case viewIssues, viewReports:
				slots.Title = func(c *ui.Context) { renderGlobalTitle(c, s) }
				slots.Header = func(c *ui.Context) { renderGlobalHeader(c, s, actions) }
				return slots
			case viewProject:
				if activity := s.ActivityView; activity != nil && s.ProjectTab == projectTabLead {
					slots.Title = func(c *ui.Context) { renderActivityHeader(c, *activity, p.closeActivity) }
				} else {
					var leadScope service.Scope
					if s.Charter != nil {
						leadScope = p.leadScopeFor(s.Charter.Project, s.Charter.Lead)
					}
					slots.Title = func(c *ui.Context) { renderProjectTitle(c, s, actions) }
					slots.Header = func(c *ui.Context) { renderProjectHeader(c, p, leadScope, s, actions) }
				}
				if s.ProjectTab == projectTabLead && s.Inspector != nil {
					info := *s.Inspector
					slots.DetailsLabel = "code-assistant-details"
					slots.DetailsHeader = func(c *ui.Context) { renderInspectorHeader(c, info) }
					slots.Details = func(c *ui.Context) { renderChatInspector(c, s, actions) }
				}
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
	if p.closed || p.ctx.Err() != nil || !p.visible() {
		if p.active {
			p.hide()
		}
		if !p.closed && p.ctx.Err() == nil {
			p.peekSidebar()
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
	if p.dirty.Swap(false) {
		if p.syncHosts() {
			return
		}
		// Conversation and activity state are independent of the board's card filter.
		wasConnected, previousWorkCursor, previousNoticeKey, previousStandingRev := p.data.connected, p.data.workCursor, p.data.noticeKey, p.data.standingApprovalsRev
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
		noticesChanged := previousNoticeKey != p.data.noticeKey || unread != p.lastUnread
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
			p.standingGrantsFailed = false
		}
		if !p.reloading && !p.mutating && p.storeDirty.Swap(false) {
			p.reload()
		}
		if p.data.connected && !p.reloading && !p.mutating && p.standingGrantsLoaded && !p.standingGrantsLoading &&
			(previousStandingRev != p.data.standingApprovalsRev || p.standingGrantsObservedRev != p.data.standingApprovalsRev) &&
			!(p.standingGrantsFailed && p.standingGrantsFailedRev == p.data.standingApprovalsRev) {
			p.refreshStandingGrants(p.data.standingApprovalsRev)
		}
		p.applyPendingDeepLink()
		p.importAssignments()
		p.projectScreen()
		p.ensureOpenProjectCharter()
		p.refreshNodeWork()
		p.refreshPreviews()
		p.recoverLegacyBinding()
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
	// Header selections are local to the mount; no Node change is required.
	if selected := p.projection.Conversation.SelectedSession; selected != nil && selected() != p.projection.Session {
		p.projectScreen()
	}
}

func (p *workbench) hide() {
	p.seedPeek()
	p.peek.reading = false
	p.peek.gen++
	p.active = false
	p.workGen++
	p.reloadGen++
	p.mutateGen++
	p.reloading, p.mutating = false, false
	p.hosts.gen++
	p.hosts.reading = false
	p.autoChartered = nil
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
	p.nodeWorkReading = false
	p.leadActivityKey = ""
	p.activeSessionActivityKey = ""
	p.lastUnread = 0
	p.data, p.projection = catalog{}, screen{}
	p.items, p.bindings, p.groups, p.charters, p.reports, p.inbox, p.loaded = nil, nil, nil, nil, nil, nil, false
	p.digestConfig, p.wakeUsage, p.minutes = service.OwnerDigestConfig{}, nil, nil
	p.sources, p.triage = nil, nil
	p.sourceAccounts, p.sourceAccountsBusy, p.sourceAccountsErr = nil, false, ""
	p.sourceAccountsGen++
	p.stopStandingGrantsRead()
	p.standingGrants, p.standingGrantsLoaded, p.standingGrantsObservedRev = nil, false, 0
	p.standingGrantsFailed, p.standingGrantsFailedRev = false, 0
	p.stopOverviewUsage(true)
	p.overviewUsage, p.overviewUsageLoaded = nil, false
}

func (p *workbench) close() {
	p.closed = true
	p.workGen++
	p.reloadGen++
	p.mutateGen++
	p.reloading, p.mutating = false, false
	p.hosts.gen++
	p.hosts.reading = false
	p.peek.gen++
	p.peek.reading = false
	if p.router != nil {
		p.router.detach(p)
	}
	if p.active {
		p.hide()
	} else {
		p.stopStandingGrantsRead()
		p.stopOverviewUsage(true)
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
	activeView := p.activeView()
	p.view = activeView
	p.board = activeView == viewBoard
	scope := p.scope()
	openInbox := p.buildCommandCenterInbox()
	charterProjects := p.buildProjectNavRows(openInbox)
	s := screen{
		View:                  activeView,
		Board:                 activeView == viewBoard,
		Selected:              p.selected,
		SelectedProject:       p.selectedProject,
		ProjectTab:            p.projectTab,
		Charters:              p.charters,
		CharterProjects:       charterProjects,
		Sources:               p.sources,
		PageLifetime:          p.pageLifetime,
		SourceAccounts:        p.sourceAccounts,
		SourceAccountsLoading: p.sourceAccountsBusy,
		SourceAccountsError:   p.sourceAccountsErr,
		StandingGrants:        p.standingGrants,
		StandingGrantsNowMs:   p.nowTime().UnixMilli(),
		OverviewPeriod:        p.overviewPeriod,
		OverviewUsageLoading:  p.overviewUsageLoading,
		OverviewUsageFailed:   p.overviewUsageFailed,
		Inbox:                 openInbox,
		OpenInboxCount:        len(openInbox),
		OpenIssueCount:        p.openIssueCount(),
		CharterDialog:         p.charterDialogReq,
		Bots:                  p.bots,
		BotDialog:             p.botDialogReq,
		Hosts:                 p.hosts.list,
		Host:                  p.services.Node,
		ModelOptions:          p.modelOptions,
		DigestConfig:          p.digestConfig,
		DigestDialogSeq:       p.digestDialogSeq,
		WakeUsage:             p.wakeUsage,
		CanCreateGroup:        p.loaded && !p.mutating && (p.store != nil || p.useNodeBoard()) && (p.hosts.base.Node == (protocol.NodeID{}) || p.services.Node == p.hosts.base.Node) && p.data.connected,
		LinkProject:           scope.Project,
		ActivityOnline:        p.data.activityOnline,
	}
	p.projectRemoteRows(&s)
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
	if p.err != nil {
		s.Error = p.err.Error()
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
		mount := validRecipient && p.loaded
		if mount {
			s.Conversation = p.mountConversation(scope, r, s.Session)
			activeScope, hasActiveMount = scope, true
			p.syncMountedSession(&s.Session, s.Conversation)
		}
		session, inScope = p.sessionInScope(scope, s.Session)
		legacy = !inScope && p.matchesProjectHistory(scope, session)
		ready = validRecipient && (inScope || legacy)
		s.Identity.Waiting = ready && p.data.connected && session.Activity.Waiting != nil
		s.ReadOnly = s.BoardReadOnly || legacy
		s.CanLink = s.CanWrite && ready && inScope && p.store != nil
		s.HideNewChat = isLegacyTeamOrRoleChat(p.selected, s.Identity, session)
		if validRecipient {
			isGroupChat := r.Group == groupRecipientKind
			s.ShowEndMeeting = isGroupChat && !legacy
			s.CanEndMeeting = s.ShowEndMeeting && s.CanWrite && !s.ReadOnly && ready && inScope && s.Session != (protocol.SessionID{})
			if isGroupChat && s.Session != (protocol.SessionID{}) {
				for _, mm := range p.minutes {
					if mm.Session == s.Session {
						s.SessionMinutes = append(s.SessionMinutes, mm)
					}
				}
			}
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
	case viewIssues, viewReports:
		p.projectGlobalLists(&s)
	case viewProject:
		charter, hasCharter := p.charterFor(p.selectedProject)
		s.ProjectName = p.projectNameFor(p.selectedProject)
		if hasCharter {
			cc := charter
			s.Charter = &cc
			s.ProjectLead = p.leadRecipientRow(charter.Lead)
			for _, src := range p.sources {
				if src.Project == charter.Project {
					s.ProjectSources = append(s.ProjectSources, src)
				}
			}
			for _, it := range p.triage {
				if it.Project == charter.Project {
					s.ProjectTriage = append(s.ProjectTriage, it)
					if it.Status == service.TriageOpen {
						s.OpenTriageCount++
					}
				}
			}
			for _, rep := range p.reports {
				if rep.Project == charter.Project {
					s.ProjectReports = append(s.ProjectReports, rep)
				}
			}
			slices.SortStableFunc(s.ProjectReports, func(a, b service.Report) int {
				if a.At != b.At {
					if a.At > b.At {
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
			})
			if p.projectTab == projectTabLead && p.loaded {
				leadScope := p.leadScopeFor(charter.Project, charter.Lead)
				if p.opened != nil {
					if _, mounted := p.conversations[leadScope]; mounted || p.pendingFocus != (protocol.SessionID{}) {
						s.Session = *p.opened
					} else if sess, ok := p.data.sessions[*p.opened]; ok && isCurrentLeadSession(sess, charter) {
						s.Session = *p.opened
					} else {
						p.opened = nil
						if leadSess, ok := p.leadSessionFor(charter); ok {
							s.Session = leadSess.ID
						}
					}
				} else if leadSess, ok := p.leadSessionFor(charter); ok {
					s.Session = leadSess.ID
				}
				s.Conversation = p.mountLeadConversation(charter, s.ProjectName, s.ProjectLead, s.Session)
				activeScope, hasActiveMount = leadScope, true
				p.syncMountedSession(&s.Session, s.Conversation)
				var oldLead bool
				if sess, ok := p.data.sessions[s.Session]; ok && isProjectLeadSession(sess, charter.Project) {
					session = sess
					oldLead = !isCurrentLeadSession(sess, charter)
					s.LeadSessionWaiting = p.data.connected && sess.Activity.Waiting != nil
				}
				s.ReadOnly = s.BoardReadOnly || oldLead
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
			} else {
				s.ReadOnly = s.BoardReadOnly
			}
		} else {
			s.ReadOnly = s.BoardReadOnly
		}
	default:
		s.ReadOnly = s.BoardReadOnly
	}
	p.pruneConversations(activeScope, hasActiveMount)

	for _, item := range p.items {
		if item.Node != p.services.Node {
			continue
		}
		if item.Status != service.Done {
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
		if item.Project == p.selectedProject && p.selectedProject != (protocol.ProjectID{}) {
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
	s.Inspector = p.buildRecipientInfo(s)
	p.projection = s
	p.syncOverviewUsage()
	p.projection.OverviewUsageLoading = p.overviewUsageLoading
	p.projection.OverviewUsageFailed = p.overviewUsageFailed
	p.refreshTaskHistory()
	p.refreshInspectorHistory()
	p.revealChat()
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
		// Keep the explicitly opened session rather than overwriting it with a stale mount selection.
		*sessionOut = target
		return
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
	if _, bot := service.LeadBotID(key); key != sailry && !service.IsGroupKey(key) && !bot {
		return
	}
	if _, ok := p.data.recipient(key); ok {
		p.stopOverviewUsage(true)
		p.pendingFocus = protocol.SessionID{}
		if p.selected != key || p.view != viewRecipient {
			p.opened = nil
			p.revealed = false
		}
		p.selected, p.view, p.board = key, viewRecipient, false
		p.openedActivity = activityTarget{}
		p.checkedLegacy = protocol.RequestID{}
		p.invalidate()
		return
	}
	if !p.loaded {
		// Chosen from the Chat sidebar before the page read its data: the
		// Bot's chat opens once the read lands.
		p.stopOverviewUsage(true)
		p.pendingFocus, p.opened, p.revealed = protocol.SessionID{}, nil, false
		p.selected, p.view, p.board = key, viewRecipient, false
		p.invalidate()
	}
}

func (p *workbench) mentionRecipient(row recipientRow) {
	inChat := p.view == viewRecipient || (p.view == viewProject && p.projectTab == projectTabLead)
	if !inChat || p.projection.Conversation.InsertMention == nil || row.ID == "" {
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
	p.stopOverviewUsage(true)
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
	inChat := p.view == viewRecipient && p.projection.Selected == p.selected ||
		(p.view == viewProject && p.projectTab == projectTabLead)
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
		if target.parent == (protocol.SessionID{}) && target.dispatch == (protocol.SessionID{}) && p.loaded &&
			p.ownsConversation(sessionScope(target.node, *session, p.selected), *session) {
			p.closeActivity()
			p.focusConversation(p.selected, session.ID)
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
	if node == p.services.Node {
		session, ok := p.data.sessions[id]
		if !ok {
			return
		}
		if pid, isLead := session.Association.ProjectLeadID(); isLead {
			if charter, hasCharter := p.charterFor(pid); hasCharter {
				p.focusLeadSession(charter, id)
				return
			}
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

func (p *workbench) reload() { p.run(nil) }

func (p *workbench) run(work func() error) { p.runAfter(work, nil) }

func (p *workbench) runAfter(work func() error, done func(error)) {
	useNode, services, store := p.useNodeBoard(), p.services, p.store
	readCtx := p.readContext
	standingRevAtStart := p.data.standingApprovalsRev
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
				p.items, p.bindings, p.groups, p.charters, p.reports, p.inbox = state.Items, state.Bindings, state.Groups, state.Charters, state.Reports, state.Inbox
				p.bots = state.Bots
				p.digestConfig, p.wakeUsage, p.minutes = state.DigestConfig, state.WakeUsage, state.Minutes
				p.sources, p.triage = state.Sources, state.TriageItems
				if state.HasStandingGrants {
					p.stopStandingGrantsRead()
					p.standingGrants = state.StandingGrants
					p.standingGrantsLoaded = true
					p.standingGrantsFailed = false
					p.standingGrantsObservedRev = standingRevAtStart
				}
			} else {
				p.items, p.bindings, p.groups, p.charters, p.reports, p.inbox = nil, nil, nil, nil, nil, nil
				p.bots = nil
				p.digestConfig, p.wakeUsage, p.minutes = service.OwnerDigestConfig{}, nil, nil
				p.sources, p.triage = nil, nil
				p.stopStandingGrantsRead()
				p.standingGrants, p.standingGrantsLoaded = nil, false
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
