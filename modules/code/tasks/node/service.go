package tasksnode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	sdklogging "github.com/sailry/sailry-harness/sdk/logging"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// BoardService owns the Node-canonical Assistant Kanban store and feedback
// dispatcher for one Node profile. Local Desktop, remote Desktop/Mobile clients,
// Bot tools, and future third-party channel/issue adapters (Feishu, GitHub,
// Linear) all converge on this single service boundary.
type BoardService struct {
	checks                 acceptanceWorkers
	profileDir             string
	host                   native.Host
	store                  *assistant.Store
	channels               *assistant.FeedbackDispatcher
	notices                *assistant.FeedbackDispatcher
	channelAdmission       sync.Mutex
	reportAdmission        sync.Mutex
	dispatchAdmission      sync.Mutex
	sourcePollMu           sync.Mutex
	detailCacheOnce        sync.Once
	detailCache            *triageDetailCache
	boardPageMu            sync.Mutex
	boardPage              cachedBoardDocument
	summaryBoardPage       cachedBoardDocument
	boardVersion           assistant.BoardFileVersion
	boardVersionGen        uint64
	boardVersionKnown      bool
	boardVersionExists     bool
	boardVersionEpoch      string
	webhooks               webhookReceiver
	sourcePollLocks        map[string]*sync.Mutex
	batchSynthesis         batchSynthesisTracker
	preReviewMu            sync.Mutex
	preReviewQueueing      int
	preReviewTurns         map[protocol.TurnID]uint64
	preReviewEarlyDone     map[protocol.TurnID]native.TurnCompletionEvent
	approvalReviewMu       sync.Mutex
	approvalReviewQueueing int
	approvalReviewTurns    map[protocol.TurnID]pendingApprovalReview
	approvalEarlyDone      map[protocol.TurnID]native.TurnCompletionEvent
}

type sourceWSStatus struct {
	native.PluginWebSocketStatus
	BotName string `json:"bot_name,omitempty"`
}

type cachedBoardDocument struct {
	owner    protocol.UserID
	local    bool
	projects map[protocol.ProjectID]string
	version  assistant.BoardFileVersion
	until    time.Time
	document assistant.BoardDocument
}

func hasMigratedTasksSQLite(profilePath string) bool {
	if strings.TrimSpace(profilePath) == "" {
		return false
	}
	candidates := []string{
		filepath.Join(profilePath, "assistant-work-items.json.migrated"),
		filepath.Join(profilePath, "storage", "modules", "sailry-code-tasks.turso"),
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

func openBoardService(ctx context.Context, profilePath string) (*BoardService, error) {
	if strings.TrimSpace(profilePath) == "" {
		return nil, errors.New("assistant module requires a profile path")
	}
	host, _, _ := native.ModuleCallEnvironment(ctx)
	var taskStore *assistant.Store
	if host != nil {
		db, err := host.OpenModuleDB(ctx, "sailry-code-tasks")
		if err != nil {
			if hasMigratedTasksSQLite(profilePath) {
				return nil, fmt.Errorf("open migrated tasks sqlite database: %w", err)
			}
			sdklogging.Warn("tasks", "open_module_db", sdklogging.ErrorDetail(err))
		} else if db != nil {
			taskStore = assistant.NewStoreWithDB(profilePath, db)
		}
	}
	if taskStore == nil {
		taskStore = assistant.NewStore(profilePath)
	}
	svc := &BoardService{
		profileDir: profilePath,
		host:       host,
		store:      taskStore,
		channels:   assistant.NewFeedbackDispatcher(),
	}
	if err := svc.store.BackfillReviewInbox(); err != nil {
		sdklogging.Warn("tasks", "backfill_review_inbox", sdklogging.ErrorDetail(err))
	}
	if host != nil {
		svc.notices = assistant.NewFeedbackDispatcher(nodeNoticeSink{host: host})
		for _, provider := range []string{"github", "sentry", "gitlab", "gitee", "gitea", "bitbucket", "linear", "jira", "bitable", "tencentdocs", "dingtable", "wecomtable"} {
			svc.RegisterChannelAdapter(&sourceChannelAdapter{provider: provider, host: host, store: svc.store})
		}
		if err := svc.store.MigrateWork(ctx, host); err != nil {
			// Old identities and their reserved role IDs survive an unavailable
			// provider or storage failure and are retried at the next startup.
			sdklogging.Error("tasks", "migrate_work", sdklogging.Reason("incomplete"), sdklogging.ErrorDetail(err))
		}
		if err := svc.store.MigrateGroups(ctx, host); err != nil {
			sdklogging.Error("tasks", "migrate_groups", sdklogging.Reason("incomplete"), sdklogging.ErrorDetail(err))
		}
		if err := svc.syncReceiver(); err != nil {
			sdklogging.Warn("tasks", "restore_webhook", sdklogging.ErrorDetail(err))
		}
		if err := svc.restoreSourceWakes(ctx); err != nil {
			sdklogging.Warn("tasks", "restore_source_wakes", sdklogging.ErrorDetail(err))
		}
		svc.deliverExecutionStops(ctx)
		if err := svc.restoreRoutedRework(ctx); err != nil {
			sdklogging.Warn("tasks", "restore_routed_rework", sdklogging.ErrorDetail(err))
		}
		svc.recoverPendingPreReviews(ctx)
		if err := reconcileAllAssistantSchedules(ctx, host, svc.store); err != nil {
			sdklogging.Warn("tasks", "reconcile_startup_schedules", sdklogging.ErrorDetail(err))
		}
	}
	return svc, nil
}

func (s *BoardService) lockSourcePoll(project protocol.ProjectID, sourceID string) func() {
	if s == nil {
		return func() {}
	}
	key := project.String() + ":" + sourceID
	s.sourcePollMu.Lock()
	if s.sourcePollLocks == nil {
		s.sourcePollLocks = make(map[string]*sync.Mutex)
	}
	mu, ok := s.sourcePollLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		s.sourcePollLocks[key] = mu
	}
	s.sourcePollMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func (s *BoardService) deleteSourcePollLock(project protocol.ProjectID, sourceID string) {
	if s == nil {
		return
	}
	key := project.String() + ":" + strings.TrimSpace(sourceID)
	s.sourcePollMu.Lock()
	delete(s.sourcePollLocks, key)
	s.sourcePollMu.Unlock()
}

func deliveryTriageKey(project protocol.ProjectID, itemID, version uint64) string {
	return fmt.Sprintf("%s:%d:%d", project.String(), itemID, version)
}

func needsInputTriageKey(itemID, workRevision uint64) string {
	return fmt.Sprintf("needs-input-triage:%d:%d", itemID, workRevision)
}

func (s *BoardService) AllowProfileScope() bool { return true }

var assistantSettingsCommands = map[string]native.CommandPolicy{
	"source_save":            {ConfigurationWrite: true},
	"source_delete":          {ConfigurationWrite: true},
	"channel_qr_start":       {},
	"channel_qr_status":      {},
	"set_contact_permission": {ConfigurationWrite: true},
}

var _ native.CommandPolicies = (*BoardService)(nil)

func (*BoardService) RegisteredCommands() map[string]native.CommandPolicy {
	return assistantSettingsCommands
}
func (s *BoardService) Close() error {
	if s != nil && s.store != nil {
		s.webhooks.stop()
		s.checks.stop()
		s.store.DetachDB()
	}
	return nil
}

// RegisterChannelAdapter attaches an external channel or issue-tracker adapter
// (for example Feishu Bot or GitHub Issues) to receive canonical deduplicated
// task feedback events without modifying core board state transitions.
func (s *BoardService) RegisterChannelAdapter(adapter native.ChannelAdapter) {
	if s == nil || s.channels == nil || adapter == nil {
		return
	}
	s.channels.Register(adapter)
}

func (s *BoardService) emitChannelFeedback(ctx context.Context, item assistant.Item, kind protocol.TaskFeedbackKind, summary, detail string) protocol.TaskFeedbackEvent {
	var at int64
	if s.host != nil {
		at = s.host.Now().UnixMilli()
	}
	ev := assistant.BuildFeedbackEvent(item, kind, summary, detail, at)
	if s.channels != nil {
		_ = s.channels.Emit(ctx, ev)
	}
	return ev
}

func (s *BoardService) emitFeedback(ctx context.Context, item assistant.Item, kind protocol.TaskFeedbackKind, summary, detail string, localNotice bool) bool {
	if s == nil {
		return false
	}
	ev := s.emitChannelFeedback(ctx, item, kind, summary, detail)
	if kind == protocol.TaskFeedbackAssigned {
		s.postAssignment(ctx, item, summary)
	}
	if localNotice && s.notices != nil {
		if s.host != nil {
			if targets := s.resolveDeskDeliveryTargets(ctx, item); len(targets) > 0 {
				ev.Session = targets[0]
			}
		}
		return s.notices.Emit(ctx, ev) == nil
	}
	return false
}

type boardCallCtx struct {
	s             *BoardService
	ctx           context.Context
	host          native.Host
	user          protocol.User
	allowed       map[protocol.ProjectID]string
	nodeID        protocol.NodeID
	pinnedProject protocol.ProjectID
	projectScoped bool
	requestID     protocol.RequestID
	call          protocol.NativeModuleCall
}

func (bc *boardCallCtx) changedEvents(changed bool) []protocol.Event {
	if !changed {
		return nil
	}
	return []protocol.Event{{Kind: "project_task_work_changed", Data: protocol.EventProjectTaskWorkChangedPayload{}}}
}

func (bc *boardCallCtx) requireProject(id protocol.ProjectID, write bool) error {
	if bc.projectScoped && id != bc.pinnedProject {
		return permissionDenied("project does not match call scope")
	}
	if id == (protocol.ProjectID{}) {
		if !bc.user.Local {
			return permissionDenied("projectless board items are restricted to the local user")
		}
		return nil
	}
	if write {
		if !bc.user.Local {
			return permissionDenied("board writes are restricted to the local user")
		}
		return bc.host.CheckProjectAccess(bc.ctx, id, true)
	}
	if _, ok := bc.allowed[id]; !ok {
		return permissionDenied("project access is unavailable")
	}
	return nil
}

func (bc *boardCallCtx) requireItemProject(item assistant.Item, write bool) error {
	if item.ExecutionNode != (protocol.NodeID{}) && item.ExecutionNode != bc.nodeID {
		// A routed report belongs to the desktop owner even while its
		// project is unreachable or has been removed from the directory.
		if !bc.user.Local || bc.projectScoped {
			return permissionDenied("work item is private to its controller")
		}
		return nil
	}
	return bc.requireProject(item.Project, write)
}

func (bc *boardCallCtx) requireItemAccess(id, expectedRev uint64, write bool) (assistant.Item, error) {
	item, found, err := bc.s.store.Item(id)
	if err != nil {
		return assistant.Item{}, err
	}
	if !found {
		return assistant.Item{}, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "work item is unavailable"}
	}
	if item.Node != bc.nodeID {
		return assistant.Item{}, permissionDenied("work item belongs to another Node")
	}
	if err := bc.requireItemProject(item, write); err != nil {
		return assistant.Item{}, err
	}
	if expectedRev != 0 && item.Revision != expectedRev {
		return assistant.Item{}, &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: assistant.ErrRevisionConflict.Error()}
	}
	return item, nil
}

func (bc *boardCallCtx) projectVisible(id protocol.ProjectID) bool {
	if bc.projectScoped && id != bc.pinnedProject {
		return false
	}
	if id == (protocol.ProjectID{}) {
		return bc.user.Local
	}
	_, ok := bc.allowed[id]
	return ok
}

func (bc *boardCallCtx) requireFeedbackSource(project protocol.ProjectID, source string) error {
	if bc.user.Local || source == "" {
		return nil
	}
	src, exists, err := bc.s.store.ReadProjectSource(project, source)
	if err != nil {
		return err
	}
	if !exists || src.TargetRecipient != "" {
		return permissionDenied("feedback source is private")
	}
	return nil
}

func (bc *boardCallCtx) inboxVisible(inb assistant.InboxItem, itemsByID map[uint64]assistant.Item) bool {
	if bc.requireFeedbackSource(inb.Project, inb.SourceID) != nil {
		return false
	}
	if inb.Item == 0 {
		return bc.projectVisible(inb.Project)
	}
	var linked assistant.Item
	var found bool
	if itemsByID != nil {
		linked, found = itemsByID[inb.Item]
	} else {
		var itemErr error
		linked, found, itemErr = bc.s.store.Item(inb.Item)
		if itemErr != nil {
			return false
		}
	}
	return found && linked.Node == bc.nodeID && linked.Project == inb.Project && bc.requireItemProject(linked, false) == nil
}

func (bc *boardCallCtx) requireInboxAccess(inb assistant.InboxItem, write bool) error {
	if err := bc.requireFeedbackSource(inb.Project, inb.SourceID); err != nil {
		return err
	}
	if inb.Item == 0 {
		return bc.requireProject(inb.Project, write)
	}
	linked, found, err := bc.s.store.Item(inb.Item)
	if err != nil {
		return err
	}
	if !found || linked.Node != bc.nodeID || linked.Project != inb.Project {
		return permissionDenied("feedback task is unavailable")
	}
	return bc.requireItemProject(linked, write)
}

func (bc *boardCallCtx) historyBots() (map[string]assistant.HistoricalBotIdentity, error) {
	if bc.projectScoped {
		return nil, nil
	}
	return bc.s.store.HistoricalBotIdentities(bc.user.ID, bc.allowed)
}

func (s *BoardService) Call(ctx context.Context, caller protocol.NodeID, requestID protocol.RequestID, call protocol.NativeModuleCall) (json.RawMessage, error) {
	out, _, err := s.CallWithEvents(ctx, caller, requestID, call)
	return out, err
}

func (s *BoardService) CallWithEvents(ctx context.Context, _ protocol.NodeID, requestID protocol.RequestID, call protocol.NativeModuleCall) (json.RawMessage, []protocol.Event, error) {
	if call.ReadOnly && !assistant.ReadOnlyAction(call.Action) {
		return nil, nil, permissionDenied("read-only module calls cannot mutate assistant state")
	}
	host, _, ok := native.ModuleCallEnvironment(ctx)
	if !ok || host == nil {
		return nil, nil, permissionDenied("missing module call environment")
	}
	user, err := host.CurrentUser(ctx)
	if err != nil {
		return nil, nil, err
	}
	allowed, err := authorizedProjects(ctx, host)
	if err != nil {
		return nil, nil, err
	}
	pinnedProject := call.ProjectID
	projectScoped := call.Scope != protocol.NativeModuleScopeProfile || pinnedProject != (protocol.ProjectID{})
	if projectScoped && pinnedProject == (protocol.ProjectID{}) {
		return nil, nil, permissionDenied("project scope is required")
	}
	bc := &boardCallCtx{
		s:             s,
		ctx:           ctx,
		host:          host,
		user:          user,
		allowed:       allowed,
		nodeID:        host.LocalNodeID(),
		pinnedProject: pinnedProject,
		projectScoped: projectScoped,
		requestID:     requestID,
		call:          call,
	}
	switch call.Action {
	case "project_reports", "project_report_save", "project_report_delete":
		return bc.projectReports()
	case "desk_proposals", "task_report", "board_history", "card_create", "card_edit", "card_claim", "card_move", "card_answer", "card_cancel", "card_delete", "report_prune", "card_reassign", "card_deliver", "card_recheck", "card_return", "card_dismiss_late_delivery", "card_accept", "task_merge_worktree", "card_attach_external_ref":
		return bc.callItemsAction()
	case "command_center_list", "command_center_index", "report_list", "inbox_detail", "inbox_list", "inbox_resolve", "inbox_delete", "inbox_reopen", "inbox_resolve_session":
		return bc.callInboxAction()
	case "delivery_checks_save", "charter_save", "charter_bind_session", "charter_delete", "set_contact_permission":
		return bc.callChartersAction()
	case "source_start":
		return bc.startSourceTask()
	case "source_webhook_url", "source_accounts", "source_plugins", "source_contact_list", "source_save", "source_delete", "source_poll_now":
		return bc.callSourcesAction()
	case "triage_promote", "triage_dismiss", "triage_dismiss_open", "triage_handoff", "triage_detail":
		return bc.callTriageAction()
	default:
		return nil, nil, invalidCall(fmt.Sprintf("unsupported assistant action %q", call.Action))
	}
}

type authorizedProjectsLookup interface {
	authorizedProjects() map[protocol.ProjectID]string
}

func authorizedProjects(ctx context.Context, host native.Host) (map[protocol.ProjectID]string, error) {
	if lookup, ok := host.(authorizedProjectsLookup); ok {
		return lookup.authorizedProjects(), nil
	}
	catalog, err := host.ReadProjectCatalog(ctx)
	if err != nil {
		return nil, err
	}
	projects := make(map[protocol.ProjectID]string, len(catalog.Projects))
	for _, p := range catalog.Projects {
		projects[p.ID] = p.Name
	}
	return projects, nil
}

func encodeJSON(v any, events []protocol.Event) (json.RawMessage, []protocol.Event, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, nil, err
	}
	return raw, events, nil
}

func invalidCall(msg string) error {
	return &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: msg}
}

func permissionDenied(msg string) error {
	return &protocol.Fault{Code: protocol.ErrorCodePermissionDenied, Message: msg}
}

func mapStoreErr(err error) error {
	var fault *protocol.Fault
	if errors.As(err, &fault) {
		return err
	}
	switch {
	case errors.Is(err, assistant.ErrCharterNotFound), errors.Is(err, assistant.ErrBotNotFound),
		errors.Is(err, assistant.ErrSourceNotFound), errors.Is(err, assistant.ErrTriageItemNotFound):
		return &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: err.Error()}
	case errors.Is(err, assistant.ErrSourceLimitExceeded):
		return &protocol.Fault{Code: protocol.ErrorCodeLimitExceeded, Message: err.Error()}
	case errors.Is(err, assistant.ErrRevisionConflict), errors.Is(err, assistant.ErrAssignmentConflict), errors.Is(err, assistant.ErrExecutionProjectLocked):
		return &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: err.Error()}
	default:
		return &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: err.Error()}
	}
}

// nodeNoticeSink delivers high-signal task feedback events as durable Node
// notifications so Desktop/Mobile users see actionable alerts without polling.
type nodeNoticeSink struct {
	host native.Host
}

func (s nodeNoticeSink) EmitTaskFeedback(ctx context.Context, ev protocol.TaskFeedbackEvent) error {
	var heading, zhHeading string
	var kind protocol.NotificationKind
	switch ev.Kind {
	case protocol.TaskFeedbackNeedsInput:
		heading, zhHeading, kind = "Waiting for reply", "等你回复", protocol.NotificationKindWarning
	case protocol.TaskFeedbackDelivered:
		heading, zhHeading, kind = "Ready for review", "待你验收", protocol.NotificationKindInfo
	case protocol.TaskFeedbackLateDelivery:
		heading, zhHeading, kind = "New delivery, not yet accepted", "有新交付，尚未验收", protocol.NotificationKindWarning
	default:
		return nil
	}
	msg := ev.Detail
	if msg == "" {
		msg = ev.Summary
	}
	if runes := []rune(msg); len(runes) > 200 {
		msg = string(runes[:200]) + "…"
	}
	title := strings.TrimSpace(ev.Title)
	if title == "" {
		title = heading
	}
	title = assistant.TruncateUTF8Bytes(title, 512)
	if title == "" {
		title = heading
	}
	draft := protocol.NotificationDraft{
		Title:   title,
		Message: msg,
		Kind:    kind,
		Presentation: &protocol.NotificationPresentation{
			Heading: heading,
			Locales: map[string]string{"zh-CN": zhHeading},
		},
	}
	if ev.Session != (protocol.SessionID{}) {
		sess := ev.Session
		draft.Session = &sess
	}
	_, err := s.host.PublishNotification(ctx, draft)
	return err
}
