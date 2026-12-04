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
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const PageID native.Page = "page:code-assistant"

// assistantIcon identifies the Bot workspace using Lucide's bot-message-square icon (ISC, see NOTICE).
var assistantIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M12 6V2H8"/><path d="M15 11v2"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="M20 16a2 2 0 0 1-2 2H8.828a2 2 0 0 0-1.414.586l-2.202 2.202A.71.71 0 0 1 4 20.286V8a2 2 0 0 1 2-2h12a2 2 0 0 1 2 2z"/><path d="M9 11v2"/></svg>`))

// Module registers the standalone Bot workspace page and its deep links.
func Module(store *service.Store) native.Module {
	return func(assembly *native.Assembly) {
		router := &assistantLinkRouter{}
		router.register(assembly)
		registerChatTaskExtensions(assembly, router)
		registerContactTimelinePanelResource(assembly, router)
		registerFeedbackPanelResource(assembly, router)
		assembly.WorkspacePages = append(assembly.WorkspacePages, native.NativePage{
			Page:       PageID,
			Feature:    native.Feature{ID: string(PageID), Icon: assistantIcon, Label: "assistant_bots", DefaultPinned: true},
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
	ExecutionNode protocol.NodeID
	ExecutionName string
	Key, Name     string
	Appearance    protocol.ProjectsAppearance
}

type screen struct {
	View                  workspaceView
	Recipients            []recipientRow
	Contacts              []contactRow
	Identity              recipientRow
	Selected, Error       string
	ErrorSeq              uint64
	Projects              []projectRow
	AvailableProjects     []projectRow
	Charters              []service.Charter
	CharterProjects       []projectNavRow
	Sources               []service.ProjectSource
	PageLifetime          uint64
	SourcePackages        []string
	BuiltinDrivers        []string
	SourcePlugins         []workSourcePluginView
	SourceWSStatuses      []pluginWSStatusView
	SourceAccounts        []protocol.ConnectorAccountSummary
	SourceAccountsLoading bool
	SourceAccountsError   string
	CharterDialog         charterDialogRequest
	Host                  protocol.NodeID
	WakeUsage             map[protocol.ProjectID]int
	Session               protocol.SessionID
	Conversation          view.Conversation
	CanWrite, ReadOnly    bool
	BoardReadOnly         bool // ReadOnly without the chat's legacy history
	Items                 []service.Item
	Linked                []service.Item
	Activities            []activityEntry
	ActivityCounts        [activityOther + 1]int
	ActivityView          *activityEntry
	Inspector             *recipientInfo
}

type screenActions struct {
	Select                func(string)
	Mention               func(recipientRow)
	OpenRecords           func(string)
	OpenCharterDialog     func(protocol.ProjectID)
	SaveCharter           func(protocol.NodeID, service.Charter, uint64, func(error))
	CloseCharterDialog    func(uint64)
	OpenSourcesDialog     func(protocol.ProjectID)
	OpenConnectors        func()
	RefreshSourceAccounts func()
	SaveProjectSource     func(service.ProjectSource, uint64, func(error))
	DeleteProjectSource   func(protocol.ProjectID, string, uint64, func(error))
	StartChannelQR        func(driver string, done func(qrToken, qrURL string, err error)) context.CancelFunc
	PollChannelQR         func(driver, qrToken string, done func(status string, cfg map[string]string, err error)) context.CancelFunc
	PollProjectSources    func(protocol.ProjectID, string, func(int, error))
	PromoteTriageItem     func(protocol.ProjectID, uint64, func(service.Item, error))
	DismissTriageItem     func(protocol.ProjectID, uint64, func(error))
	OpenMemory            func(protocol.NodeID, view.MemoryFilter) bool
	Locate                func(service.Item)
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

	view                   workspaceView
	selected               string
	recordsFilterContact   string
	recordsFeedbackProject protocol.ProjectID
	recordsFilterStatus    recordStatusFilter
	// recordTabs are the Records rows open in the right panel; they belong
	// to the Records page and close when it is left.
	recordTabs               map[string]bool
	openTaskTabs             map[string]taskTabState
	openTimelineTabs         map[string]bool
	openFeedbackTabs         map[string]bool
	openSessionTabs          map[string]bool
	timelineStatusFilter     map[string]recordStatusFilter
	triageDetails            map[triageDetailKey]*triageDetailState
	triageDetailSeq          uint64
	actions                  screenActions
	pendingFocus             protocol.SessionID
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
	taskHistory              map[taskHistoryKey]taskHistoryEntry
	contactMemories          *contactMemoryRead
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
	// profileKey is the contact whose profile is open over the page.
	profileKey           string
	inbox                []service.InboxItem
	proposals            []deskProposal
	wakeUsage            map[protocol.ProjectID]int
	sources              []service.ProjectSource
	triage               []service.TriageItem
	contactPermissions   map[string]protocol.Permission
	locale               string
	loaded               bool
	reloading, mutating  bool
	workGen              uint64
	reloadGen, mutateGen uint64
	err                  error
	boardReadError       bool
	errSeq               uint64

	conversations   map[service.Scope]view.Conversation
	opened          *protocol.SessionID // nil uses the default; zero selects an unsent draft
	openedActivity  activityTarget
	chatLifetime    uint64 // advances when a chat closes or the page hides
	pageLifetime    uint64 // advances when the assistant page hides
	checkedLegacy   protocol.RequestID
	lastPalette     atomic.Pointer[theme.Palette]
	sidebarQuery    string
	sidebarFilter   botSidebarFilter
	sessionPreviews map[protocol.SessionID]sessionPreviewEntry
	previewFetchGen uint64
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
		view:          viewRecipient,
		selected:      "",
		conversations: make(map[service.Scope]view.Conversation),
	}
	p.hosts.base, p.hosts.localStore = s, store
	if router != nil {
		router.attach(p)
	}
	actions := screenActions{
		Select:            p.selectRecipient,
		Mention:           p.mentionRecipient,
		OpenRecords:       p.showRecords,
		OpenCharterDialog: p.openCharterDialog, CloseCharterDialog: p.closeCharterDialog, SaveCharter: p.saveCharter,
		OpenConnectors: func() {
			if p.services.OpenPage != nil {
				p.services.OpenPage("page:settings_connectors")
			}
		},
		OpenSourcesDialog: p.openSourcesDialog, RefreshSourceAccounts: p.refreshSourceAccounts,
		SaveProjectSource: p.saveProjectSource, DeleteProjectSource: p.deleteProjectSource,
		StartChannelQR: p.startChannelQR, PollChannelQR: p.pollChannelQR,
		PollProjectSources: p.pollProjectSources, PromoteTriageItem: p.promoteTriageItem, DismissTriageItem: p.dismissTriageItem,
		OpenMemory:   s.OpenMemory,
		Locate:       p.locateItem,
		OpenActivity: p.openActivity,
	}
	p.actions = actions
	return native.WindowBinding{
		Sync: p.sync, Close: p.close, SessionMenuEntry: p.sessionMenuEntry,
		Render: func(c *ui.Context) {
			p.locale = c.Locale()
			p.lastPalette.Store(theme.Of(c))
			s := p.projection
			switch s.View {
			case viewRecords:
				renderBody(c, s, func(c *ui.Context) {
					p.renderRecordsView(c, actions)
				})
			default:
				renderBody(c, s, func(c *ui.Context) {
					if activity := s.ActivityView; activity != nil {
						p.renderActivityConversation(c, *activity)
						return
					}
					p.renderChat(c, actions)
				})
			}
			// Charter setup/settings and Channel dialogs render over any view.
			renderCharterDialog(c, s, actions)
			renderChannelDialog(c, s, actions)
			p.renderContactProfile(c)
		},
		Slots: func() native.WorkspaceSlots {
			s := p.projection
			slots := native.WorkspaceSlots{
				PreferenceKey: string(PageID), MinNavigationWidth: 240, MinDetailsWidth: 320,
				Navigation: func(c *ui.Context) {
					p.lastPalette.Store(theme.Of(c))
					p.renderBotSidebar(c, actions)
				},
				// Records and each chat keep their own right panel.
				PanelScope: p.panelScope,
			}
			switch s.View {
			case viewRecords:
				slots.Title = p.renderRecordsTitle
				slots.Header = func(c *ui.Context) { renderRecordsHeader(c, p, actions) }
				return slots
			}
			if activity := s.ActivityView; activity != nil {
				slots.Title = func(c *ui.Context) { renderActivityHeader(c, *activity, p.closeActivity) }
			} else {
				scope := p.scope()
				slots.Title = func(c *ui.Context) { renderTitle(c, s) }
				slots.Header = func(c *ui.Context) { p.renderChatHeaderActions(c, scope, actions) }
			}
			return slots
		},
	}
}

// panelScope is the part of the page whose right panel shows: Records, an
// opened activity, or the chat with the selected contact.
func (p *workbench) panelScope() string {
	switch {
	case p.view == viewRecords:
		return "records"
	case p.openedActivity != (activityTarget{}):
		return "activity"
	}
	return chatPanelScope(p.scope())
}

func chatPanelScope(scope service.Scope) string {
	if scope.Target == "" {
		return ""
	}
	return "chat/" + scope.Node.String() + "/" + scope.Target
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
			p.openedActivity = activityTarget{}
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
			if p.useNodeBoard() || leadChanged || activeSessChanged {
				p.storeDirty.Store(true)
			}
		}
		if !p.reloading && !p.mutating && p.storeDirty.Swap(false) {
			p.reload()
		}
		p.applyPendingDeepLink()
		p.importAssignments()
		previousGroup := p.projection.Identity.Key
		p.projectScreen()
		if visible && p.projection.View == viewRecipient && p.projection.Identity.Group == "team" &&
			(previousGroup != p.projection.Identity.Key || previousWorkCursor != p.data.workCursor || !wasConnected && p.data.connected) {
			p.refreshSourceAccounts()
		}
		if visible {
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
	p.charterDialogReq = charterDialogRequest{}
	p.closeRecordTabs()
	if p.unsubscribe != nil {
		p.unsubscribe()
		p.unsubscribe = nil
	}
	if p.unwatchStore != nil {
		p.unwatchStore()
		p.unwatchStore = nil
	}
	if p.cancelReads != nil {
		p.cancelReads()
	}
	p.readContext, p.cancelReads = nil, nil
	p.pruneConversations(service.Scope{}, false)
	p.checkedLegacy = protocol.RequestID{}
	p.openedActivity = activityTarget{}
	p.pendingFocus = protocol.SessionID{}
	p.chatLifetime++
	p.pageLifetime++
	p.clearContactMemories()
	p.leadActivityKey = ""
	p.activeSessionActivityKey = ""
	p.lastUnread = 0
	p.projection = screen{}
	if len(p.openTaskTabs)+len(p.openTimelineTabs) == 0 {
		p.data = catalog{}
		p.items = nil
		p.taskHistory = nil
		p.charters = nil
		p.setHistoryBots(nil)
	} else {
		p.data.connected = false
	}
	p.bindings, p.groups, p.reports, p.inbox, p.loaded = nil, nil, nil, nil, false
	p.bots = nil
	p.wakeUsage = nil
	if len(p.openFeedbackTabs) == 0 {
		p.sources, p.triage, p.triageDetails = nil, nil, nil
	}
	p.contactPermissions = nil
	p.sourcePackages, p.sourceAccounts, p.sourceAccountsBusy, p.sourceAccountsErr = nil, nil, false, ""
	p.builtinDrivers, p.sourcePlugins, p.sourceWSStatuses = nil, nil, nil
	p.sourceAccountsGen++
	p.proposals = nil
	p.sessionPreviews = nil
	p.previewFetchGen++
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
	if p.router != nil {
		p.router.detach(p)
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
		p.data = catalog{}
		p.items = nil
		p.taskHistory = nil
		p.charters = nil
		p.setHistoryBots(nil)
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
			p.selected, p.view = sailry, viewRecords
			p.pendingFocus, p.opened, p.openedActivity = protocol.SessionID{}, nil, activityTarget{}
			p.services.OpenSession(p.services.Node, protocol.SessionID{})
		}
	}
	activeView := p.activeView()
	if p.view == viewRecords && activeView != viewRecords {
		p.closeRecordTabs()
	}
	p.view = activeView
	scope := p.scope()
	charterProjects := p.buildProjectNavRows()
	s := screen{
		View:                  activeView,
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
		CharterDialog:         p.charterDialogReq,
		Host:                  p.services.Node,
		WakeUsage:             p.wakeUsage,
	}
	s.Contacts = p.sidebarContacts()
	if activeView == viewRecipient && p.selected == "" && len(s.Contacts) > 0 {
		p.selected = s.Contacts[0].Key
		s.Selected = p.selected
		scope = p.scope()
	}
	p.refreshSessionPreviews(s.Contacts)
	p.syncTaskDetailTabs()
	p.refreshOpenTaskHistories()
	if p.visible != nil && !p.visible() {
		// Only navigation is mounted while an ordinary conversation is open.
		p.projection = s
		return
	}
	for _, project := range p.data.projects {
		s.Projects = append(s.Projects, project.projectRow)
		if project.id != (protocol.ProjectID{}) {
			s.AvailableProjects = append(s.AvailableProjects, project.projectRow)
		}
	}
	if p.err != nil && (!p.boardReadError || activeView != viewRecipient) {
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
	case viewRecords:
		s.ReadOnly = s.BoardReadOnly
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
	default:
		s.ReadOnly = s.BoardReadOnly
	}
	p.pruneConversations(activeScope, hasActiveMount)

	for _, item := range p.items {
		if item.Node != p.services.Node {
			continue
		}
		s.Items = append(s.Items, item)
		if ready && item.Session == session.ID {
			if _, ok := p.linkedSession(item); ok {
				s.Linked = append(s.Linked, item)
			}
		}
	}
	if activeView == viewRecipient {
		if rec, ok := p.data.recipient(p.selected); ok {
			s.Inspector = &recipientInfo{Identity: rec.recipientRow, Contact: &contactInspector{}}
		}
	}
	p.projectContactMemories(&s)
	p.projection = s
	p.stageHandoff()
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
	p.pendingFocus, p.opened = protocol.SessionID{}, nil
	p.selected, p.view = key, viewRecipient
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

func (p *workbench) locateItem(item service.Item) {
	if item.Node != p.services.Node {
		return
	}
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

func (p *workbench) isDeskSession(node protocol.NodeID, id protocol.SessionID) bool {
	if id == (protocol.SessionID{}) || node != p.services.Node {
		return false
	}
	session, ok := p.data.sessions[id]
	if !ok {
		return false
	}
	target := deskRecipient(session)
	if p.matchesProjectHistory(p.scopeFor(sailry), session) || target != "" && p.matchesProjectHistory(p.scopeFor(target), session) {
		return true
	}
	if assocTarget := associatedRecipient(session); assocTarget != "" && p.ownsConversation(sessionScope(node, session, assocTarget), session) {
		return true
	}
	for _, b := range p.bindings {
		if b.Ready && b.Session == id && p.ownsConversation(b.Scope, session) {
			return true
		}
	}
	return false
}

func (p *workbench) openSession(node protocol.NodeID, id protocol.SessionID) {
	if node == (protocol.NodeID{}) {
		node = p.services.Node
	}
	if p.isDeskSession(node, id) {
		p.focusConversation(id)
		return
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
	p.openTaskDetailPanel(item.Node, item.ID)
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
				p.wakeUsage = state.WakeUsage
				p.sources, p.triage = state.Sources, state.TriageItems
				p.contactPermissions = maps.Clone(state.ContactPermissions)
				p.retryFailedTaskHistories()
			} else {
				p.items, p.bindings, p.groups, p.charters, p.reports, p.inbox = nil, nil, nil, nil, nil, nil
				p.bots = nil
				p.setHistoryBots(nil)
				p.proposals = nil
				p.wakeUsage = nil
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
