package tasksnode

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	sdklogging "github.com/sailry/sailry-harness/sdk/logging"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// BoardService owns the Node-canonical Assistant Kanban store and feedback
// dispatcher for one Node profile. Local Desktop, remote Desktop/Mobile clients,
// Bot tools, and future third-party channel/issue adapters (Feishu, GitHub,
// Linear) all converge on this single service boundary.
type BoardService struct {
	profileDir             string
	host                   native.Host
	store                  *assistant.Store
	channels               *assistant.FeedbackDispatcher
	notices                *assistant.FeedbackDispatcher
	channelAdmission       sync.Mutex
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
	sourcePollLocks        map[string]*sync.Mutex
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

func (s *BoardService) beginApprovalReviewQueue() {
	if s == nil {
		return
	}
	s.approvalReviewMu.Lock()
	s.approvalReviewQueueing++
	s.approvalReviewMu.Unlock()
}

func (s *BoardService) finishApprovalReviewQueue(turn protocol.TurnID, pending pendingApprovalReview, err error) (native.TurnCompletionEvent, bool) {
	if s == nil {
		return native.TurnCompletionEvent{}, false
	}
	s.approvalReviewMu.Lock()
	defer s.approvalReviewMu.Unlock()
	if s.approvalReviewQueueing > 0 {
		s.approvalReviewQueueing--
	}
	now := time.Now()
	for tid, existing := range s.approvalReviewTurns {
		if !existing.QueuedAt.IsZero() && now.Sub(existing.QueuedAt) > 10*time.Minute {
			delete(s.approvalReviewTurns, tid)
		}
	}
	var early native.TurnCompletionEvent
	var done bool
	if err == nil && turn != (protocol.TurnID{}) && pending.Item != 0 {
		if ev, ok := s.approvalEarlyDone[turn]; ok {
			delete(s.approvalEarlyDone, turn)
			early, done = ev, true
		} else {
			if s.approvalReviewTurns == nil {
				s.approvalReviewTurns = make(map[protocol.TurnID]pendingApprovalReview)
			}
			if pending.QueuedAt.IsZero() {
				pending.QueuedAt = now
			}
			s.approvalReviewTurns[turn] = pending
		}
	}
	if s.approvalReviewQueueing == 0 && len(s.approvalEarlyDone) > 0 {
		clear(s.approvalEarlyDone)
	}
	return early, done
}

func (s *BoardService) popApprovalReviewTurn(ev native.TurnCompletionEvent) (pendingApprovalReview, bool) {
	if s == nil || ev.Turn == (protocol.TurnID{}) {
		return pendingApprovalReview{}, false
	}
	s.approvalReviewMu.Lock()
	defer s.approvalReviewMu.Unlock()
	if s.approvalReviewTurns != nil {
		if pending, ok := s.approvalReviewTurns[ev.Turn]; ok {
			delete(s.approvalReviewTurns, ev.Turn)
			return pending, true
		}
	}
	if s.approvalReviewQueueing > 0 {
		if s.approvalEarlyDone == nil {
			s.approvalEarlyDone = make(map[protocol.TurnID]native.TurnCompletionEvent)
		}
		s.approvalEarlyDone[ev.Turn] = ev
	}
	return pendingApprovalReview{}, false
}

func (s *BoardService) beginPreReviewQueue() {
	if s == nil {
		return
	}
	s.preReviewMu.Lock()
	s.preReviewQueueing++
	s.preReviewMu.Unlock()
}

func (s *BoardService) finishPreReviewQueue(turn protocol.TurnID, itemID uint64, err error) (native.TurnCompletionEvent, bool) {
	if s == nil {
		return native.TurnCompletionEvent{}, false
	}
	s.preReviewMu.Lock()
	defer s.preReviewMu.Unlock()
	if s.preReviewQueueing > 0 {
		s.preReviewQueueing--
	}
	var early native.TurnCompletionEvent
	var done bool
	if err == nil && turn != (protocol.TurnID{}) && itemID != 0 {
		if ev, ok := s.preReviewEarlyDone[turn]; ok {
			delete(s.preReviewEarlyDone, turn)
			early, done = ev, true
		} else {
			if s.preReviewTurns == nil {
				s.preReviewTurns = make(map[protocol.TurnID]uint64)
			}
			s.preReviewTurns[turn] = itemID
		}
	}
	if s.preReviewQueueing == 0 && len(s.preReviewEarlyDone) > 0 {
		clear(s.preReviewEarlyDone)
	}
	return early, done
}

func (s *BoardService) popPreReviewTurn(ev native.TurnCompletionEvent) (uint64, bool) {
	if s == nil || ev.Turn == (protocol.TurnID{}) {
		return 0, false
	}
	s.preReviewMu.Lock()
	defer s.preReviewMu.Unlock()
	if s.preReviewTurns != nil {
		if id, ok := s.preReviewTurns[ev.Turn]; ok {
			delete(s.preReviewTurns, ev.Turn)
			return id, true
		}
	}
	if s.preReviewQueueing > 0 {
		if s.preReviewEarlyDone == nil {
			s.preReviewEarlyDone = make(map[protocol.TurnID]native.TurnCompletionEvent)
		}
		s.preReviewEarlyDone[ev.Turn] = ev
	}
	return 0, false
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
		for _, provider := range []string{"github", "sentry", "gitlab", "gitee", "gitea", "bitbucket", "linear", "jira"} {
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

func (s *BoardService) emitFeedback(ctx context.Context, item assistant.Item, kind protocol.TaskFeedbackKind, summary, detail string, localNotice bool) bool {
	if s == nil {
		return false
	}
	var at int64
	if s.host != nil {
		at = s.host.Now().UnixMilli()
	}
	ev := assistant.BuildFeedbackEvent(item, kind, summary, detail, at)
	if s.channels != nil {
		_ = s.channels.Emit(ctx, ev)
	}
	if localNotice && s.notices != nil {
		return s.notices.Emit(ctx, ev) == nil
	}
	return false
}

// OnProjectTaskWorkReported keeps the Node-canonical board synchronized with
// execution reports before project_task_work_changed wakes Desktop clients, and
// owns board-aware notifications (such as distinguishing late delivery after
// manual Done from normal InReview delivery, or suppressing alerts on
// board-fenced/already-accepted cards) plus external channel fan-out.
func (s *BoardService) OnProjectTaskWorkReported(ctx context.Context, work protocol.ProjectTaskWork) bool {
	if s == nil || s.host == nil || s.store == nil {
		return false
	}
	before, after, effect, err := s.store.ImportNodeWorkDetailed(s.host.LocalNodeID(), work)
	if err != nil || after.ID == 0 {
		return false
	}
	if !effect.Changed {
		if after.WorkID == work.ID && after.WorkRevision == work.Revision && after.Status != assistant.Cancelled {
			switch work.State {
			case protocol.ProjectTaskWorkSubmitted:
				if after.Status == assistant.InReview && after.Delivery != "" {
					if after.PreReviewStatus == assistant.PreReviewPending {
						if _, owned := taskHasDeskOwner(after); owned {
							s.ensureOwnerPreReview(ctx, after)
							return true
						}
						return false
					}
					s.postSignedTaskDelivery(ctx, after, protocol.TaskFeedbackDelivered, after.Delivery)
				} else if after.Status == assistant.Done && after.PendingDelivery != "" {
					s.postSignedTaskDelivery(ctx, after, protocol.TaskFeedbackLateDelivery, after.PendingDelivery)
				}
			case protocol.ProjectTaskWorkNeedsInput:
				if after.NeedsInput != "" && after.Status != assistant.Done && after.Status != assistant.InReview {
					return s.handleTaskQuestion(ctx, after, work)
				}
			}
		}
		return false
	}
	reconcileInboxTransitionNotices(ctx, s.host, effect.InboxDelta, effect.AppliedLateDelivery)
	if before.NeedsInput != "" && !effect.AppliedNeedsInput && after.NeedsInput == "" {
		removeNeedsInputSchedulesForItem(ctx, s.host, after.ID, "")
	}
	if effect.Started {
		s.emitFeedback(ctx, after, protocol.TaskFeedbackStarted, "Execution started", "", false)
	}
	if effect.AppliedProgress {
		s.emitFeedback(ctx, after, protocol.TaskFeedbackProgress, "Progress updated", after.Progress, false)
	}
	if effect.AppliedNeedsInput {
		return s.handleTaskQuestion(ctx, after, work)
	}
	if effect.AppliedLateDelivery {
		_ = s.emitFeedback(ctx, after, protocol.TaskFeedbackLateDelivery, "New delivery, not yet accepted", after.PendingDelivery, false)
		s.postSignedTaskDelivery(ctx, after, protocol.TaskFeedbackLateDelivery, after.PendingDelivery)
		s.notifyOwnerIMTaskEvent(ctx, after, protocol.TaskFeedbackLateDelivery, after.PendingDelivery)
		s.maybePublishDeliveryLeadEvent(ctx, after)
		// Never fall back to Harness's generic "Ready for review" heading for a
		// late delivery after manual Done.
		return true
	}
	if effect.AppliedDelivery {
		_ = s.emitFeedback(ctx, after, protocol.TaskFeedbackDelivered, "Ready for review", after.Delivery, false)
		if _, hasDeskOwner := taskHasDeskOwner(after); hasDeskOwner {
			if after.PreReviewStatus != assistant.PreReviewPending {
				if started, perr := s.store.StartPreReview(after.ID, after.Revision); perr == nil {
					after = started
				}
			}
			s.ensureOwnerPreReview(ctx, after)
			return true
		}
		s.postSignedTaskDelivery(ctx, after, protocol.TaskFeedbackDelivered, after.Delivery)
		s.notifyOwnerIMTaskEvent(ctx, after, protocol.TaskFeedbackDelivered, after.Delivery)
		s.maybePublishDeliveryLeadEvent(ctx, after)
		return true
	}
	// Board authoritatively reconciled and fenced this report (e.g., already
	// formally accepted or manually fenced); suppress Harness's fallback notice.
	return true
}

func (s *BoardService) handleTaskQuestion(ctx context.Context, after assistant.Item, work protocol.ProjectTaskWork) bool {
	s.postSignedTaskDelivery(ctx, after, protocol.TaskFeedbackNeedsInput, formatTaskAskBlock(after, after.NeedsInput, after.NeedsInputOptions.Slice()))
	s.notifyOwnerIMTaskEvent(ctx, after, protocol.TaskFeedbackNeedsInput, after.NeedsInput)
	body := strings.TrimSpace(after.NeedsInput)
	if body == "" {
		body = strings.TrimSpace(work.Detail)
	}
	workRev := after.WorkRevision
	if workRev == 0 {
		workRev = work.Revision
	}
	if body != "" && after.Project != (protocol.ProjectID{}) {
		charter, hasCharter, readErr := s.store.ReadCharter(after.Project)
		now := nowOrWall(s.host)
		waitingOver30m := work.UpdatedAt > 0 && now.Sub(time.UnixMilli(work.UpdatedAt)) > needsInputWaitThreshold
		if readErr == nil && hasCharter && charter.Lead != "" {
			if charter.Autonomy == assistant.AutonomyObserve || waitingOver30m {
				removeNeedsInputSchedulesForItem(ctx, s.host, after.ID, "")
				if _, _, active := escalateNeedsInputBlockedInbox(ctx, s.host, s, charter, after.ID, workRev, after.Title, body, after.Assignment, now); active {
					_ = s.emitFeedback(ctx, after, protocol.TaskFeedbackNeedsInput, "Waiting for reply", after.NeedsInput, false)
					return true
				}
			} else {
				// L9: Schedule a one-off 30-minute escalation timer (works
				// even with heartbeat disabled) and publish deduped
				// lead.event so the project lead triages first.
				baseAtMs := work.UpdatedAt
				if baseAtMs <= 0 {
					baseAtMs = now.UnixMilli()
				}
				dueAtMs := baseAtMs + needsInputWaitThreshold.Milliseconds()
				schedErr := scheduleNeedsInputEscalation(ctx, s.host, after.Project, after.ID, workRev, dueAtMs)
				if schedErr != nil {
					sdklogging.Warn("tasks", "schedule_needs_input_escalation", sdklogging.ErrorDetail(schedErr))
					_, _ = s.store.SetCharterScheduleError(after.Project, sanitizeExternalError(schedErr))
				}
				wakeKey := needsInputTriageKey(after.ID, workRev)
				if handled, _ := s.store.HasWakeHandled(wakeKey, "needs_input_wake"); handled {
					return true
				}
				if err := publishLeadEventWake(ctx, s.host, after.Project, "needs_input", after.ID, workRev); err == nil {
					if schedErr == nil {
						_, _ = s.store.RecordWakeHandled(wakeKey, "needs_input_wake", now)
					}
					_ = s.emitFeedback(ctx, after, protocol.TaskFeedbackNeedsInput, "Waiting for reply", after.NeedsInput, false)
					return true
				}
			}
		} else if after.Project != (protocol.ProjectID{}) {
			// Even without a project charter, surface human-blocking questions in Inbox.
			_, _, _ = escalateNeedsInputBlockedInbox(ctx, s.host, s, assistant.Charter{Project: after.Project, Session: after.Session}, after.ID, workRev, after.Title, body, after.Assignment, now)
		}
	}
	return s.emitFeedback(ctx, after, protocol.TaskFeedbackNeedsInput, "Waiting for reply", after.NeedsInput, true)
}

func proposalWaitingRecipient(ctx context.Context, host native.Host, sessionID protocol.SessionID) string {
	if host == nil || sessionID == (protocol.SessionID{}) {
		return ""
	}
	sess, err := host.ReadSession(ctx, sessionID)
	if err != nil {
		return ""
	}
	if a := sess.Association; a != nil && a.Namespace == "sailry-code" {
		id := strings.TrimSpace(a.ID)
		switch a.Kind {
		case assistant.SquadDeskAssociation:
			if id != "" {
				return "team:" + id
			}
		case assistant.BotDeskAssociation:
			if id != "" {
				return "role:" + id
			}
		case protocol.GroupChatAssociationKind, "assistant":
			if id == "sailry" {
				return assistant.LeadBot
			}
		}
	}
	if sess.Roles.Team != nil && sess.Roles.Team.ID != (protocol.TeamID{}) {
		return "team:" + sess.Roles.Team.ID.String()
	}
	if sess.Roles.SelectedRole != (protocol.RoleID{}) {
		return "role:" + sess.Roles.SelectedRole.String()
	}
	return ""
}

func (s *BoardService) maybePublishDeliveryLeadEvent(ctx context.Context, item assistant.Item) {
	if s == nil || s.host == nil || s.store == nil || item.Project == (protocol.ProjectID{}) || item.ID == 0 {
		return
	}
	charter, hasCharter, err := s.store.ReadCharter(item.Project)
	if err != nil || !hasCharter || charter.Lead == "" || charter.Autonomy == assistant.AutonomyObserve {
		return
	}
	ver := item.WorkRevision
	if ver == 0 {
		ver = item.Revision
	}
	_ = publishLeadEventWake(ctx, s.host, item.Project, "delivery", item.ID, ver)
}

// resolveDeskDeliveryTargets resolves the active visible Bot/Group/Sailry
// conversation(s) that should receive new task reports or alerts. For Bot and
// Group tasks it always routes to the latest active directory session so that
// after a user starts a new Bot/Group session (archiving the old one), ongoing
// task reports land in the new active session rather than archived history.
func (s *BoardService) resolveDeskDeliveryTargets(ctx context.Context, item assistant.Item, isProgress bool) []protocol.SessionID {
	var targets []protocol.SessionID
	addTarget := func(id protocol.SessionID) {
		if id != (protocol.SessionID{}) && !slices.Contains(targets, id) {
			targets = append(targets, id)
		}
	}
	resolveDirectory := func(kind, identity string, fallback protocol.SessionID, fallbackArchived bool) {
		if latest, err := s.host.LatestDirectorySession(ctx, "sailry-code", kind, identity); err == nil && latest != (protocol.SessionID{}) {
			addTarget(latest)
			return
		}
		if fallback != (protocol.SessionID{}) && !fallbackArchived {
			addTarget(fallback)
		}
	}

	groupKey := strings.TrimSpace(item.SourceGroup)
	if groupKey == "" && item.Session == (protocol.SessionID{}) && strings.HasPrefix(item.ContactExecutor(), "team:") {
		groupKey = item.ContactExecutor()
	}
	if strings.HasPrefix(groupKey, "team:") {
		resolveDirectory(assistant.SquadDeskAssociation, strings.TrimPrefix(groupKey, "team:"), protocol.SessionID{}, true)
	}
	if item.Session != (protocol.SessionID{}) {
		if sess, err := s.host.ReadSession(ctx, item.Session); err == nil && sess.Association != nil && sess.Association.Channel == nil {
			switch {
			case sess.Association.Kind == assistant.SquadDeskAssociation:
				resolveDirectory(assistant.SquadDeskAssociation, sess.Association.ID, item.Session, sess.Archived)
			case sess.Association.Kind == assistant.BotDeskAssociation:
				resolveDirectory(assistant.BotDeskAssociation, sess.Association.ID, item.Session, sess.Archived)
			case !sess.Archived && (!isProgress) && activeSailryDiscussion(sess):
				// Sailry hears what needs the owner, not every step of every project.
				addTarget(item.Session)
			}
		}
	}
	if len(targets) == 0 {
		if owner := strings.TrimSpace(item.Owner); strings.HasPrefix(owner, "role:") {
			resolveDirectory(assistant.BotDeskAssociation, strings.TrimPrefix(owner, "role:"), protocol.SessionID{}, true)
		}
	}
	return targets
}

func escapeMarkdownLinkLabel(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "[", "(")
	s = strings.ReplaceAll(s, "]", ")")
	return strings.TrimSpace(s)
}

func formatTaskHeaderTitle(item assistant.Item) string {
	head := fmt.Sprintf("[#T-%d](sailry-task://%d)", item.ID, item.ID)
	if title := strings.TrimSpace(item.Title); title != "" {
		if item.Assignment != (protocol.SessionID{}) {
			head += fmt.Sprintf(" [%s](sailry-session://%s)", escapeMarkdownLinkLabel(title), item.Assignment.String())
		} else {
			head += " " + title
		}
	}
	return head
}

const maxDeliveryArtifactLinks = 5

func (s *BoardService) formatTaskArtifactLinks(ctx context.Context, item assistant.Item, body string) string {
	if s == nil || s.host == nil || item.Assignment == (protocol.SessionID{}) {
		return ""
	}
	artifactHost, ok := s.host.(native.SessionArtifactHost)
	if !ok {
		return ""
	}
	artifacts, err := artifactHost.ListSessionArtifacts(ctx, item.Assignment)
	if err != nil || len(artifacts) == 0 {
		return ""
	}
	sessionStr := item.Assignment.String()
	links := make([]string, 0, min(len(artifacts), maxDeliveryArtifactLinks))
	for _, art := range artifacts {
		title := escapeMarkdownLinkLabel(art.Title)
		if title == "" || art.ID == (protocol.ArtifactID{}) {
			continue
		}
		dest := fmt.Sprintf("sailry-artifact://%s/%s", sessionStr, art.ID.String())
		if strings.Contains(body, dest) {
			continue
		}
		links = append(links, fmt.Sprintf("[%s](%s)", title, dest))
		if len(links) >= maxDeliveryArtifactLinks {
			break
		}
	}
	return strings.Join(links, "\n")
}

func (s *BoardService) postSignedTaskDelivery(ctx context.Context, item assistant.Item, kind protocol.TaskFeedbackKind, detail string) {
	if s == nil || s.host == nil || item.ID == 0 || kind == protocol.TaskFeedbackProgress {
		return
	}
	body := strings.TrimSpace(detail)
	waiting := (kind == protocol.TaskFeedbackDelivered || kind == protocol.TaskFeedbackLateDelivery) && item.NeedsOwnerReview()
	if ask := strings.TrimSpace(item.OwnerAsk); waiting && ask != "" && !strings.Contains(body, ask) {
		body = strings.TrimSpace(body + "\n\n" + ask)
	}
	if body == "" {
		return
	}
	if kind == protocol.TaskFeedbackDelivered || kind == protocol.TaskFeedbackLateDelivery || kind == protocol.TaskFeedbackNeedsInput {
		if artLinks := s.formatTaskArtifactLinks(ctx, item, body); artLinks != "" {
			body = body + "\n\n" + artLinks
		}
	}
	targets := s.resolveDeskDeliveryTargets(ctx, item, kind == protocol.TaskFeedbackProgress)
	if len(targets) == 0 {
		return
	}

	speaker, speakerRole := s.resolveTaskSpeaker(ctx, item)
	workRev := item.WorkRevision
	if workRev == 0 {
		workRev = item.Revision
	}
	version := fmt.Sprintf("w%d", workRev)
	head := formatTaskHeaderTitle(item)
	if waiting {
		head += fmt.Sprintf(" r%d", item.Revision)
		version += fmt.Sprintf(":r%d", item.Revision)
	} else if kind == protocol.TaskFeedbackNeedsInput {
		version += fmt.Sprintf(":r%d", item.Revision)
	}
	text := head + "\n\n" + body
	for _, target := range targets {
		key := fmt.Sprintf("item:%d:%s:%s:%s", item.ID, kind, version, target.String())
		if _, err := s.host.PostTaskDelivery(ctx, native.TaskDeliveryPost{
			Session:     target,
			DedupKey:    key,
			Speaker:     speaker,
			SpeakerRole: speakerRole,
			Text:        text,
		}); err != nil {
			sdklogging.Warn("tasks", "post_signed_delivery", sdklogging.Session(target.String()), sdklogging.ErrorDetail(err))
		}
	}
}

func (s *BoardService) postSignedTaskAlert(ctx context.Context, item assistant.Item, dedupeKey, detail string) {
	if s == nil || s.host == nil || item.ID == 0 {
		return
	}
	body := strings.TrimSpace(detail)
	if body == "" {
		return
	}
	targets := s.resolveDeskDeliveryTargets(ctx, item, false)
	if len(targets) == 0 {
		return
	}
	speaker, speakerRole := s.resolveTaskSpeaker(ctx, item)
	head := formatTaskHeaderTitle(item)
	text := head + "\n\n" + body
	for _, target := range targets {
		key := fmt.Sprintf("alert:%d:%s:%s", item.ID, dedupeKey, target.String())
		if _, err := s.host.PostTaskDelivery(ctx, native.TaskDeliveryPost{
			Session:     target,
			DedupKey:    key,
			Speaker:     speaker,
			SpeakerRole: speakerRole,
			Text:        text,
		}); err != nil {
			sdklogging.Warn("tasks", "post_signed_alert", sdklogging.Session(target.String()), sdklogging.ErrorDetail(err))
		}
	}
}

func (s *BoardService) handleTaskExecutionTurnCompleted(ctx context.Context, host native.Host, ev native.TurnCompletionEvent) {
	if s == nil || s.store == nil || host == nil || ev.Session == (protocol.SessionID{}) {
		return
	}
	item, found, err := s.localTaskBySession(host.LocalNodeID(), ev.Session)
	if err != nil {
		return
	}
	if closed, _ := s.store.ResolveSessionApprovalInbox(ev.Session, protocol.ApprovalID{}, nowOrWall(host).UnixMilli()); len(closed) > 0 {
		resolveInboxNotices(ctx, host, closed...)
	}
	if !found {
		return
	}
	if item.Status == assistant.Done || item.Status == assistant.Cancelled {
		return
	}
	if ev.Status == protocol.ConversationStatusCancelled || ev.Status == "stopped" {
		// User manually stopped the execution session: mark the task failed
		// (abnormal/stopped) silently without waking the owner Bot,
		// auto-restarting, or spamming the group chat.
		if item.Status != assistant.Failed {
			if failedItem, delta, ferr := s.store.MarkFailedWithDelta(item.ID, item.Revision, "Execution session stopped"); ferr == nil {
				reconcileInboxTransitionNotices(ctx, host, delta, false)
				if failedItem.BatchID != "" {
					s.maybeTriggerBatchSynthesis(ctx, host, failedItem)
				}
			}
		}
		return
	}
	if ev.Status == protocol.ConversationStatusCompleted {
		if item.Status == assistant.InReview || item.PreReviewStatus == assistant.PreReviewPending || item.PreReviewTurn != (protocol.TurnID{}) {
			// Harness CompleteProjectTaskTurn already synced the delivery and
			// scheduled owner pre-review via OnProjectTaskWorkReported.
			return
		}
		if (item.Status != assistant.InProgress && item.Status != assistant.Todo && item.Status != assistant.Failed) || strings.TrimSpace(item.NeedsInput) != "" {
			return
		}
		now := nowOrWall(host)
		dedupeKey := fmt.Sprintf("task-turn:%d:%s:completed", item.ID, ev.Turn.String())
		alreadyHandled, err := s.store.RecordWakeHandled(dedupeKey, "task_turn_event", now)
		if err != nil || alreadyHandled {
			return
		}
		reply := strings.TrimSpace(ev.ReplyText)
		if _, hasDeskOwner := taskHasDeskOwner(item); hasDeskOwner {
			if started, perr := s.startOwnerTurnReview(ctx, host, item, reply); perr == nil {
				item = started
			}
			if eventID, werr := publishOwnerTurnReviewWake(ctx, host, item, ev); werr == nil && eventID != (protocol.EventID{}) {
				return
			}
			s.fallbackFinalizePreReview(ctx, item, item.Delivery)
			return
		}
		if reply != "" {
			s.postSignedTaskDelivery(ctx, item, protocol.TaskFeedbackDelivered, reply)
			s.notifyOwnerIMTaskEvent(ctx, item, protocol.TaskFeedbackDelivered, reply)
		}
		return
	}
	if item.Status == assistant.InReview {
		return
	}
	var reason, heading string
	switch ev.Status {
	case protocol.ConversationStatusFailed:
		reason, heading = "failed", "Execution failed"
	case protocol.ConversationStatusInterrupted:
		reason, heading = "interrupted", "Execution interrupted"
	}
	if reason == "" {
		return
	}
	now := nowOrWall(host)
	dedupeKey := fmt.Sprintf("task-turn:%d:%s:%s", item.ID, ev.Turn.String(), reason)
	alreadyHandled, err := s.store.RecordWakeHandled(dedupeKey, "task_turn_event", now)
	if err != nil || alreadyHandled {
		return
	}
	snippet := compactLine(ev.Error, 240)
	if snippet == "" {
		snippet = compactLine(ev.ReplyText, 240)
	}
	detail := fmt.Sprintf("%s.", heading)
	if snippet != "" {
		detail += fmt.Sprintf("\n%s", snippet)
	}
	if item.Assignment != (protocol.SessionID{}) {
		detail += fmt.Sprintf("\n\n[Inspect session](sailry-session://%s)", item.Assignment.String())
	}
	if _, hasDeskOwner := taskHasDeskOwner(item); hasDeskOwner {
		if started, perr := s.startOwnerTurnReview(ctx, host, item, detail); perr == nil {
			item = started
		}
		if eventID, werr := publishOwnerTurnReviewWake(ctx, host, item, ev); werr == nil && eventID != (protocol.EventID{}) {
			return
		}
	}
	if failedItem, delta, ferr := s.store.MarkFailedWithDelta(item.ID, item.Revision, detail); ferr == nil {
		item = failedItem
		reconcileInboxTransitionNotices(ctx, host, delta, false)
	}
	workRev := item.WorkRevision
	if workRev == 0 {
		workRev = item.Revision
	}
	if item.Project != (protocol.ProjectID{}) {
		title := fmt.Sprintf("#T-%d %s", item.ID, heading)
		if t := strings.TrimSpace(item.Title); t != "" {
			title = fmt.Sprintf("#T-%d %s %s", item.ID, compactLine(t, 80), heading)
		}
		if blockedItem, created, changed, uerr := s.store.UpsertTaskBlockedInbox(item.Project, item.ID, workRev, item.Assignment, title, detail, now.UnixMilli()); uerr == nil && (created || changed) && blockedItem.State == assistant.InboxOpen {
			publishInboxNotice(ctx, host, blockedItem)
		}
		if charter, hasCharter, cerr := s.store.ReadCharter(item.Project); cerr == nil && hasCharter && charter.Lead != "" && charter.Autonomy != assistant.AutonomyObserve {
			_ = publishLeadEventWake(ctx, host, item.Project, reason, item.ID, workRev)
		}
	}
	if reason == "failed" || reason == "interrupted" {
		s.postSignedTaskAlert(ctx, item, fmt.Sprintf("turn:%s:%s", ev.Turn.String(), reason), detail)
	}
	s.notifyOwnerIMTaskAlert(ctx, item, fmt.Sprintf("turn:%s:%s", ev.Turn.String(), reason), fmt.Sprintf("#T-%d %s", item.ID, heading), detail)
}

func (s *BoardService) handleTaskApprovalPending(ctx context.Context, host native.Host, ev native.ApprovalPendingEvent) {
	if s == nil || s.store == nil || host == nil || ev.Session == (protocol.SessionID{}) || ev.Approval.ID == (protocol.ApprovalID{}) {
		return
	}
	item, found, err := s.localTaskBySession(host.LocalNodeID(), ev.Session)
	if err != nil {
		return
	}
	if found && item.ID != 0 {
		if ownerKey, hasDeskOwner := taskHasDeskOwner(item); hasDeskOwner && s.resolveContactPermission(host, ownerKey) == protocol.PermissionSmart {
			if eventID, err := publishOwnerApprovalReviewWake(ctx, host, item, ev); err == nil && eventID != (protocol.EventID{}) {
				return
			}
		}
		s.escalateTaskApproval(ctx, host, item, ev)
		return
	}
	s.notifyOwnerIMApprovalPending(ctx, host, ev)
}

func (s *BoardService) escalateTaskApproval(ctx context.Context, host native.Host, item assistant.Item, ev native.ApprovalPendingEvent) {
	if s == nil || s.store == nil || host == nil {
		return
	}
	summary := summarizeApprovalTool(ev.Tool, ev.Arguments)
	riskLevel, riskAdvice := summarizeApprovalRisk(ev.Tool, ev.Arguments)
	if item.ID != 0 {
		now := nowOrWall(host)
		title := fmt.Sprintf("#T-%d awaiting permission approval", item.ID)
		if t := strings.TrimSpace(item.Title); t != "" {
			title = fmt.Sprintf("#T-%d %s awaiting permission approval", item.ID, compactLine(t, 80))
		}
		body := fmt.Sprintf("**Action**\n1. %s\n\n**Risk assessment**\n1. %s: %s", summary, riskLevel, riskAdvice)
		if ev.Session != (protocol.SessionID{}) {
			body += fmt.Sprintf("\n\n[Inspect execution session](sailry-session://%s)", ev.Session.String())
		}
		if item.Project != (protocol.ProjectID{}) {
			if approvalItem, created, changed, uerr := s.store.UpsertTaskApprovalInbox(item.Project, item.ID, ev.Session, ev.Approval.ID, title, body, now.UnixMilli()); uerr == nil && (created || changed) && approvalItem.State == assistant.InboxOpen {
				publishInboxNotice(ctx, host, approvalItem)
			}
		}
	}
	s.notifyOwnerIMApprovalPending(ctx, host, ev)
}

func (s *BoardService) resolveTaskSpeaker(ctx context.Context, item assistant.Item) (string, *protocol.RoleID) {
	// Resolve reporter by task Owner (Lead or explicitly @mentioned Bot) first,
	// not raw WorkExecutor.
	target := strings.TrimSpace(item.Owner)
	if target == "" || target == "human" {
		if group := strings.TrimSpace(item.SourceGroup); group != "" {
			target = group
		} else {
			target = strings.TrimSpace(item.WorkExecutor)
		}
	}
	roles, _ := s.host.ListRoles(ctx)
	var captured []protocol.RoleProfile
	if item.Assignment != (protocol.SessionID{}) && (executionNodeFor(item) == (protocol.NodeID{}) || executionNodeFor(item) == s.host.LocalNodeID()) {
		if execSess, err := s.host.ReadSession(ctx, item.Assignment); err == nil {
			captured = execSess.Roles.Profiles
		}
	}
	lookupRole := func(id protocol.RoleID) (string, *protocol.RoleID) {
		for _, r := range roles {
			if r.ID == id {
				copied := id
				return r.Name, &copied
			}
		}
		for _, r := range captured {
			if r.ID == id {
				copied := id
				return r.Name, &copied
			}
		}
		copied := id
		return "Bot", &copied
	}
	if rawID, ok := strings.CutPrefix(target, "role:"); ok && rawID != "" {
		for _, r := range captured {
			if r.ID.String() == rawID {
				copied := r.ID
				return r.Name, &copied
			}
		}
		for _, r := range roles {
			if r.ID.String() == rawID {
				copied := r.ID
				return r.Name, &copied
			}
		}
		return "Bot", nil
	}
	if rawTeamID, ok := strings.CutPrefix(target, "team:"); ok {
		teams, _ := s.host.ListTeams(ctx)
		for _, team := range teams {
			if team.ID.String() != rawTeamID {
				continue
			}
			if team.Lead != nil && *team.Lead != (protocol.RoleID{}) {
				return lookupRole(*team.Lead)
			}
			return team.Name, nil
		}
	}
	return "", nil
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
	nodeID := host.LocalNodeID()
	pinnedProject := call.ProjectID
	projectScoped := call.Scope != protocol.NativeModuleScopeProfile || pinnedProject != (protocol.ProjectID{})
	if projectScoped && pinnedProject == (protocol.ProjectID{}) {
		return nil, nil, permissionDenied("project scope is required")
	}

	changedEvents := func(changed bool) []protocol.Event {
		if !changed {
			return nil
		}
		return []protocol.Event{{Kind: "project_task_work_changed", Data: protocol.EventProjectTaskWorkChangedPayload{}}}
	}
	requireProject := func(id protocol.ProjectID, write bool) error {
		if projectScoped && id != pinnedProject {
			return permissionDenied("project does not match call scope")
		}
		if id == (protocol.ProjectID{}) {
			if !user.Local {
				return permissionDenied("projectless board items are restricted to the local user")
			}
			return nil
		}
		if write {
			if !user.Local {
				return permissionDenied("board writes are restricted to the local user")
			}
			return host.CheckProjectAccess(ctx, id, true)
		}
		if _, ok := allowed[id]; !ok {
			return permissionDenied("project access is unavailable")
		}
		return nil
	}
	requireItemProject := func(item assistant.Item, write bool) error {
		if item.ExecutionNode != (protocol.NodeID{}) && item.ExecutionNode != nodeID {
			// A routed report belongs to the desktop owner even while its
			// project is unreachable or has been removed from the directory.
			if !user.Local || projectScoped {
				return permissionDenied("work item is private to its controller")
			}
			return nil
		}
		return requireProject(item.Project, write)
	}
	requireItemAccess := func(id, expectedRev uint64, write bool) (assistant.Item, error) {
		item, found, err := s.store.Item(id)
		if err != nil {
			return assistant.Item{}, err
		}
		if !found {
			return assistant.Item{}, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "work item is unavailable"}
		}
		if item.Node != nodeID {
			return assistant.Item{}, permissionDenied("work item belongs to another Node")
		}
		if err := requireItemProject(item, write); err != nil {
			return assistant.Item{}, err
		}
		if expectedRev != 0 && item.Revision != expectedRev {
			return assistant.Item{}, &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: assistant.ErrRevisionConflict.Error()}
		}
		return item, nil
	}

	projectVisible := func(id protocol.ProjectID) bool {
		if projectScoped && id != pinnedProject {
			return false
		}
		if id == (protocol.ProjectID{}) {
			return user.Local
		}
		_, ok := allowed[id]
		return ok
	}
	requireFeedbackSource := func(project protocol.ProjectID, source string) error {
		if user.Local || source == "" {
			return nil
		}
		src, exists, err := s.store.ReadProjectSource(project, source)
		if err != nil {
			return err
		}
		if !exists || src.TargetRecipient != "" {
			return permissionDenied("feedback source is private")
		}
		return nil
	}
	inboxVisible := func(inb assistant.InboxItem, itemsByID map[uint64]assistant.Item) bool {
		if requireFeedbackSource(inb.Project, inb.SourceID) != nil {
			return false
		}
		if inb.Item == 0 {
			return projectVisible(inb.Project)
		}
		var linked assistant.Item
		var found bool
		if itemsByID != nil {
			linked, found = itemsByID[inb.Item]
		} else {
			var itemErr error
			linked, found, itemErr = s.store.Item(inb.Item)
			if itemErr != nil {
				return false
			}
		}
		return found && linked.Node == nodeID && linked.Project == inb.Project && requireItemProject(linked, false) == nil
	}
	requireInboxAccess := func(inb assistant.InboxItem, write bool) error {
		if err := requireFeedbackSource(inb.Project, inb.SourceID); err != nil {
			return err
		}
		if inb.Item == 0 {
			return requireProject(inb.Project, write)
		}
		linked, found, err := s.store.Item(inb.Item)
		if err != nil {
			return err
		}
		if !found || linked.Node != nodeID || linked.Project != inb.Project {
			return permissionDenied("feedback task is unavailable")
		}
		return requireItemProject(linked, write)
	}

	historyBots := func() (map[string]assistant.HistoricalBotIdentity, error) {
		if projectScoped {
			return nil, nil
		}
		return s.store.HistoricalBotIdentities(user.ID, allowed)
	}

	switch call.Action {
	case "desk_proposals":
		proposals, err := deskProposals(ctx, host, pinnedProject, projectVisible)
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(struct {
			Proposals []protocol.ProjectTaskProposal `json:"proposals"`
		}{proposals}, nil)

	case "task_report":
		item, err := s.linkedTask(call.Input, nodeID)
		if err != nil {
			return nil, nil, err
		}
		if err := requireItemProject(item, false); err != nil {
			return nil, nil, err
		}
		return encodeJSON(taskReportFor(item), nil)

	case "board_history":
		var req struct {
			Item  uint64   `json:"item"`
			Items []uint64 `json:"items,omitempty"`
			Limit int      `json:"limit,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || (req.Item == 0 && len(req.Items) == 0) {
			return nil, nil, invalidCall("item ID is required")
		}
		if len(req.Items) > 0 {
			itemsByID, err := s.store.ItemsByIDs(req.Items)
			if err != nil {
				return nil, nil, err
			}
			allowedIDs := make([]uint64, 0, len(req.Items))
			seen := make(map[uint64]bool, len(req.Items))
			for _, id := range req.Items {
				if id == 0 || seen[id] {
					continue
				}
				seen[id] = true
				item, found := itemsByID[id]
				if !found || item.Node != nodeID {
					continue
				}
				if err := requireItemProject(item, false); err != nil {
					continue
				}
				allowedIDs = append(allowedIDs, id)
			}
			records, err := s.store.HistoryBatch(allowedIDs, req.Limit)
			if err != nil {
				return nil, nil, err
			}
			return encodeJSON(struct {
				Records []assistant.TaskRecord `json:"records"`
			}{records}, nil)
		}
		if _, err := requireItemAccess(req.Item, 0, false); err != nil {
			return nil, nil, err
		}
		records, err := s.store.History(req.Item)
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(struct {
			Records []assistant.TaskRecord `json:"records"`
		}{records}, nil)

	case "card_create":
		var req struct {
			Title              string                 `json:"title"`
			Project            protocol.ProjectID     `json:"project,omitzero"`
			Session            protocol.SessionID     `json:"session,omitzero"`
			Description        string                 `json:"description,omitempty"`
			AcceptanceCriteria []string               `json:"acceptance_criteria,omitempty"`
			Owner              string                 `json:"owner,omitempty"`
			Acceptor           string                 `json:"acceptor,omitempty"`
			ExternalRefs       []protocol.ExternalRef `json:"external_refs,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil {
			return nil, nil, invalidCall("invalid card_create payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		if req.Session != (protocol.SessionID{}) {
			if err := host.CheckSessionAccess(ctx, req.Session); err != nil {
				return nil, nil, err
			}
		}
		if err := validateOwnerCatalog(ctx, host, req.Owner, ""); err != nil {
			return nil, nil, err
		}
		item, err := s.store.Create(assistant.Draft{
			Title: req.Title, Node: nodeID, Project: req.Project, Session: req.Session,
			Description: req.Description, AcceptanceCriteria: req.AcceptanceCriteria,
			Owner: req.Owner, CreatedBy: user.ID.String(), Acceptor: req.Acceptor, ExternalRefs: req.ExternalRefs,
		})
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if item.Owner != "" {
			s.emitFeedback(ctx, item, protocol.TaskFeedbackAssigned, "Assigned", "", false)
		}
		return encodeJSON(item, changedEvents(true))

	case "card_edit":
		var req struct {
			ExecutionNode      protocol.NodeID    `json:"execution_node,omitzero"`
			ExecutionName      string             `json:"execution_name,omitempty"`
			Item               uint64             `json:"item"`
			Revision           uint64             `json:"revision"`
			Title              string             `json:"title"`
			Project            protocol.ProjectID `json:"project,omitzero"`
			Description        string             `json:"description,omitempty"`
			AcceptanceCriteria []string           `json:"acceptance_criteria,omitempty"`
			Owner              string             `json:"owner,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_edit payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		if err := requireItemProject(assistant.Item{Project: req.Project, ExecutionNode: req.ExecutionNode}, true); err != nil {
			return nil, nil, err
		}
		if err := validateOwnerCatalog(ctx, host, req.Owner, before.Owner); err != nil {
			return nil, nil, err
		}
		item, delta, err := s.store.EditWithDelta(req.Item, req.Revision, assistant.Draft{ExecutionNode: req.ExecutionNode, ExecutionName: req.ExecutionName,
			Title: req.Title, Node: nodeID, Project: req.Project,
			Description: req.Description, AcceptanceCriteria: req.AcceptanceCriteria, Owner: req.Owner,
		})
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		changed := item.Revision != before.Revision
		if changed {
			reconcileInboxTransitionNotices(ctx, host, delta, false)
			if item.Owner != "" && item.Owner != before.Owner {
				s.emitFeedback(ctx, item, protocol.TaskFeedbackAssigned, "Owner updated", "", false)
			}
		}
		return encodeJSON(item, changedEvents(changed))

	case "card_claim":
		var req struct {
			Item     uint64             `json:"item"`
			Revision uint64             `json:"revision"`
			Project  protocol.ProjectID `json:"project,omitzero"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_claim payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		item, delta, err := s.store.ClaimWithDelta(req.Item, req.Revision, req.Project)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		changed := item.Revision != before.Revision
		if changed {
			reconcileInboxTransitionNotices(ctx, host, delta, false)
			removeNeedsInputSchedulesForItem(ctx, host, item.ID, "")
		}
		return encodeJSON(item, changedEvents(changed))

	case "card_move":
		var req struct {
			Item     uint64           `json:"item"`
			Revision uint64           `json:"revision"`
			Status   assistant.Status `json:"status"`
			Owner    *string          `json:"owner,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_move payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		var (
			item  assistant.Item
			delta assistant.InboxTransition
		)
		if req.Owner != nil {
			if err := validateOwnerCatalog(ctx, host, *req.Owner, before.Owner); err != nil {
				return nil, nil, err
			}
			item, delta, err = s.store.MoveOwnedWithDelta(req.Item, req.Revision, req.Status, *req.Owner)
		} else {
			item, delta, err = s.store.MoveWithDelta(req.Item, req.Revision, req.Status)
		}
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		changed := item.Revision != before.Revision
		if changed {
			if item.Owner != "" && item.Owner != before.Owner {
				s.emitFeedback(ctx, item, protocol.TaskFeedbackAssigned, "Owner updated", "", false)
			}
			if item.Status == assistant.Cancelled {
				item = s.finishCancellation(ctx, host, before, item, delta)
				return encodeJSON(item, changedEvents(true))
			}
			reconcileInboxTransitionNotices(ctx, host, delta, false)
			if item.NeedsInput == "" {
				removeNeedsInputSchedulesForItem(ctx, host, item.ID, "")
			}
			if before.Status != assistant.Done && item.Status == assistant.Done {
				s.emitFeedback(ctx, item, protocol.TaskFeedbackAccepted, "Accepted", item.ReviewNote, false)
			}
		}
		return encodeJSON(item, changedEvents(changed))

	case "card_answer":
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
			Answer   string `json:"answer"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_answer payload")
		}
		answer := strings.TrimSpace(req.Answer)
		if answer == "" {
			return nil, nil, invalidCall("answer is required")
		}
		if len(answer) > maxTaskAnswerBytes {
			return nil, nil, invalidCall(fmt.Sprintf("answer exceeds %d bytes", maxTaskAnswerBytes))
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		if before.NeedsInput == "" || before.Finished() || before.Status == assistant.InReview {
			return nil, nil, invalidCall(fmt.Sprintf("task #%d is not waiting for an answer", before.ID))
		}
		if before.Assignment == (protocol.SessionID{}) {
			return nil, nil, invalidCall("task has no active execution session")
		}
		updated, _, err := s.answerTaskQuestion(ctx, host, before, answer)
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(updated, changedEvents(true))

	case "card_cancel":
		// Cancelling ends the task where it stands: its run stops, what it
		// waited on closes, and the card leaves the active lists.
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_cancel payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		item, err := s.cancelOwnedTask(ctx, host, before, req.Revision, "")
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(item, changedEvents(true))

	case "card_delete":
		var req struct {
			IDs []uint64 `json:"ids"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || len(req.IDs) == 0 || slices.Contains(req.IDs, 0) {
			return nil, nil, invalidCall("invalid card_delete payload")
		}
		for _, id := range req.IDs {
			item, err := requireItemAccess(id, 0, true)
			if err != nil {
				return nil, nil, err
			}
			if !item.Finished() {
				return nil, nil, invalidCall("only finished tasks can be deleted; cancel the task first")
			}
		}
		removed, inbox, err := s.store.DeleteFinishedItems(req.IDs)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		resolveInboxNotices(ctx, host, inbox...)
		return encodeJSON(struct {
			Deleted int `json:"deleted"`
		}{len(removed)}, changedEvents(len(removed) > 0))

	case "report_prune":
		var req struct {
			Before int64 `json:"before"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Before <= 0 {
			return nil, nil, invalidCall("invalid report_prune payload")
		}
		if !user.Local || projectScoped {
			return nil, nil, permissionDenied("only the local owner can delete reports")
		}
		removed, err := s.store.DeleteReportsBefore(req.Before)
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(struct {
			Deleted int `json:"deleted"`
		}{removed}, changedEvents(removed > 0))

	case "card_reassign":
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
			Owner    string `json:"owner"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_reassign payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		if err := validateOwnerCatalog(ctx, host, req.Owner, before.Owner); err != nil {
			return nil, nil, err
		}
		item, err := s.store.Reassign(req.Item, req.Revision, req.Owner)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		changed := item.Revision != before.Revision
		if changed && item.Owner != "" && item.Owner != before.Owner {
			s.emitFeedback(ctx, item, protocol.TaskFeedbackAssigned, "Owner updated", "", false)
		}
		return encodeJSON(item, changedEvents(changed))

	case "card_deliver":
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
			Text     string `json:"text"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_deliver payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		if before.Owner != "" && before.Owner != "self" {
			return nil, nil, permissionDenied("agent-owned tasks must be delivered by their execution session")
		}
		commit, err := captureReviewCommit(ctx, host, before)
		if err != nil {
			return nil, nil, err
		}
		item, delta, err := s.store.DeliverAtCommitWithDelta(req.Item, req.Revision, req.Text, commit)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		changed := item.Revision != before.Revision
		if changed {
			reconcileInboxTransitionNotices(ctx, host, delta, false)
			removeNeedsInputSchedulesForItem(ctx, host, item.ID, "")
			s.emitFeedback(ctx, item, protocol.TaskFeedbackDelivered, "Ready for review", item.Delivery, false)
		}
		return encodeJSON(item, changedEvents(changed))

	case "card_return":
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
			Note     string `json:"note"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_return payload")
		}
		if strings.TrimSpace(req.Note) == "" {
			return nil, nil, invalidCall("return reason is required")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		item, _, err := s.returnTaskForRework(ctx, host, before, req.Note, false)
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(item, changedEvents(item.Revision != before.Revision))

	case "card_dismiss_late_delivery":
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_dismiss_late_delivery payload")
		}
		if _, err := requireItemAccess(req.Item, req.Revision, true); err != nil {
			return nil, nil, err
		}
		item, delta, err := s.store.DismissLateDeliveryWithDelta(req.Item, req.Revision, "")
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		reconcileInboxTransitionNotices(ctx, host, delta, false)
		return encodeJSON(item, changedEvents(true))

	case "card_accept":
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
			Note     string `json:"note,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_accept payload")
		}
		before, err := requireItemAccess(req.Item, 0, true)
		if err != nil {
			return nil, nil, err
		}
		item, err := s.acceptReviewedTask(ctx, host, before, req.Revision, req.Note)
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(item, changedEvents(item.Revision != before.Revision))

	case "task_merge_worktree":
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid task_merge_worktree payload")
		}
		before, err := requireItemAccess(req.Item, 0, true)
		if err != nil {
			return nil, nil, err
		}
		res, err := s.mergeTaskWorktree(ctx, host, before, req.Revision)
		if err != nil {
			return nil, nil, err
		}
		if res.Item.Status == assistant.Done {
			s.finalizeCompletedTaskFollowUps(ctx, host, res.Item)
		}
		return encodeJSON(res, changedEvents(res.Item.Revision != before.Revision))

	case "card_attach_external_ref":
		var req struct {
			Item     uint64               `json:"item"`
			Revision uint64               `json:"revision"`
			Ref      protocol.ExternalRef `json:"ref"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_attach_external_ref payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		item, err := s.store.AttachExternalRef(req.Item, req.Revision, req.Ref)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(item, changedEvents(item.Revision != before.Revision))

	case "command_center_list":
		var req struct {
			assistant.BoardCursor
			SummaryOnly  bool   `json:"summary_only,omitempty"`
			SinceVersion string `json:"since_version,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil {
			return nil, nil, invalidCall("invalid board cursor")
		}
		cursor := req.BoardCursor
		cacheable := !projectScoped
		var version assistant.BoardFileVersion
		var versionToken string
		if cacheable {
			version = s.store.BoardFileVersion()
			versionToken = s.boardVersionToken(version, nodeID, user.ID, user.Local, allowed, req.SummaryOnly)
			if req.SinceVersion != "" && cursor.Offset == 0 && cursor.Snapshot == "" && req.SinceVersion == versionToken {
				return encodeJSON(struct {
					Unchanged bool   `json:"unchanged"`
					Version   string `json:"version"`
				}{
					Unchanged: true,
					Version:   versionToken,
				}, nil)
			}
			if cursor.Offset > 0 {
				s.boardPageMu.Lock()
				cached := s.boardPage
				if req.SummaryOnly {
					cached = s.summaryBoardPage
				}
				s.boardPageMu.Unlock()
				if cached.owner == user.ID && cached.local == user.Local && version.Matches(cached.version) && time.Now().Before(cached.until) && maps.Equal(allowed, cached.projects) {
					page, err := cached.document.Page(cursor)
					return page, nil, err
				}
			}
		}
		state, err := s.store.ReadCommandCenterState(nowOrWall(host))
		if err != nil {
			return nil, nil, err
		}
		filteredItems := make([]assistant.Item, 0, len(state.Items))
		itemsByID := make(map[uint64]assistant.Item, len(state.Items))
		for _, it := range state.Items {
			itemsByID[it.ID] = it
			if it.Node != nodeID || requireItemProject(it, false) != nil {
				continue
			}
			filteredItems = append(filteredItems, it)
		}
		if req.SummaryOnly {
			compactItems := make([]assistant.Item, len(filteredItems))
			for i, it := range filteredItems {
				compactItems[i] = compactItemForSummary(it)
			}
			document, err := json.Marshal(commandCenterSummaryPayload{
				Version: versionToken,
				Items:   compactItems,
			})
			if err != nil {
				return nil, nil, err
			}
			snapshot := assistant.NewBoardDocument(document)
			if cacheable && cursor.Offset == 0 && len(document) > protocol.NativeModuleJSONLimit && len(document) <= 8<<20 {
				s.boardPageMu.Lock()
				s.summaryBoardPage = cachedBoardDocument{owner: user.ID, local: user.Local, projects: maps.Clone(allowed), version: version, until: time.Now().Add(time.Minute), document: snapshot}
				s.boardPageMu.Unlock()
			}
			page, err := snapshot.Page(cursor)
			return page, nil, err
		}
		visibleBindings := state.Bindings
		visibleGroups := state.Groups
		var visibleMinutes []assistant.MeetingMinutes
		if !user.Local || projectScoped {
			visibleBindings = nil
			visibleGroups = nil
		} else {
			visibleMinutes = state.Minutes
		}
		filteredCharters := make([]assistant.Charter, 0, len(state.Charters))
		for _, c := range state.Charters {
			if projectVisible(c.Project) {
				filteredCharters = append(filteredCharters, c)
			}
		}
		filteredReports := make([]assistant.Report, 0, len(state.Reports))
		for _, r := range state.Reports {
			if projectVisible(r.Project) {
				filteredReports = append(filteredReports, r)
			}
		}
		slices.SortStableFunc(filteredReports, compareReportsNewestFirst)
		filteredInbox := make([]assistant.InboxItem, 0, len(state.Inbox))
		for _, it := range state.Inbox {
			if inboxVisible(it, itemsByID) {
				filteredInbox = append(filteredInbox, it)
			}
		}
		slices.SortStableFunc(filteredInbox, compareInboxOpenNewestFirst)
		filteredWakeUsage := make(map[protocol.ProjectID]int)
		for pid, count := range state.WakeUsage {
			if projectVisible(pid) {
				filteredWakeUsage[pid] = count
			}
		}
		filteredSources := make([]assistant.ProjectSource, 0, len(state.Sources))
		for _, src := range state.Sources {
			if !projectVisible(src.Project) || src.TargetRecipient != "" && !user.Local {
				continue
			}
			filteredSources = append(filteredSources, redactClientSource(src, user.Local))
		}
		filteredTriage := make([]assistant.TriageItem, 0, len(state.TriageItems))
		for _, it := range state.TriageItems {
			if inboxVisible(assistant.InboxItem{Project: it.Project, Item: it.CardID, SourceID: it.SourceID}, nil) {
				filteredTriage = append(filteredTriage, it)
			}
		}
		var standingGrants []protocol.StandingApproval
		if user.Local {
			if rawGrants, grantErr := host.ListStandingApprovals(ctx, nil); grantErr == nil {
				nowMs := nowOrWall(host).UnixMilli()
				for _, g := range filterDispatchStandingGrants(rawGrants, nil, nowMs) {
					if g.Scope.Project != nil && !projectVisible(*g.Scope.Project) {
						continue
					}
					standingGrants = append(standingGrants, g)
				}
			}
		}
		bots := make([]assistant.Bot, 0, len(state.Bots))
		for _, b := range state.Bots {
			if b.VisibleTo(user.ID) {
				bots = append(bots, b)
			}
		}
		history, err := historyBots()
		if err != nil {
			return nil, nil, err
		}
		proposals, err := deskProposals(ctx, host, pinnedProject, projectVisible)
		if err != nil {
			return nil, nil, err
		}
		var visibleContactPermissions map[string]protocol.Permission
		var visibleSailryChat *assistant.SailryChat
		if user.Local && !projectScoped {
			visibleContactPermissions = state.ContactPermissions
			visibleSailryChat = state.SailryChat
		}
		document, err := json.Marshal(commandCenterListPayload{
			Version:            versionToken,
			Proposals:          proposals,
			HistoryBots:        history,
			Bots:               bots,
			Items:              filteredItems,
			Bindings:           visibleBindings,
			Groups:             visibleGroups,
			Charters:           filteredCharters,
			Reports:            filteredReports,
			Inbox:              filteredInbox,
			WakeUsage:          filteredWakeUsage,
			Minutes:            visibleMinutes,
			Sources:            filteredSources,
			Triage:             compactTriageForList(filteredTriage),
			StandingGrants:     standingGrants,
			ContactPermissions: visibleContactPermissions,
			SailryChat:         visibleSailryChat,
		})
		if err != nil {
			return nil, nil, err
		}
		snapshot := assistant.NewBoardDocument(document)
		if cacheable && cursor.Offset == 0 && len(document) > protocol.NativeModuleJSONLimit && len(document) <= 8<<20 {
			s.boardPageMu.Lock()
			s.boardPage = cachedBoardDocument{owner: user.ID, local: user.Local, projects: maps.Clone(allowed), version: version, until: time.Now().Add(time.Minute), document: snapshot}
			s.boardPageMu.Unlock()
		}
		page, err := snapshot.Page(cursor)
		return page, nil, err

	case "command_center_index":
		state, err := s.store.ReadCommandCenterState(nowOrWall(host))
		if err != nil {
			return nil, nil, err
		}
		itemsByID := make(map[uint64]assistant.Item, len(state.Items))
		visibleItems := make([]assistant.Item, 0, len(state.Items))
		for _, it := range state.Items {
			itemsByID[it.ID] = it
			if it.Node == nodeID && requireItemProject(it, false) == nil {
				visibleItems = append(visibleItems, it)
			}
		}
		charters := make([]assistant.Charter, 0, len(state.Charters))
		for _, c := range state.Charters {
			if projectVisible(c.Project) {
				charters = append(charters, c)
			}
		}
		openInbox := make([]assistant.InboxItem, 0, len(state.Inbox))
		for _, it := range state.Inbox {
			if it.State == assistant.InboxOpen && inboxVisible(it, itemsByID) {
				openInbox = append(openInbox, it)
			}
		}
		slices.SortStableFunc(openInbox, compareInboxOpenNewestFirst)
		openTriage := make([]assistant.TriageItem, 0, len(state.TriageItems))
		for _, it := range state.TriageItems {
			if it.Status == assistant.TriageOpen && projectVisible(it.Project) {
				openTriage = append(openTriage, it)
			}
		}
		proposals, err := deskProposals(ctx, host, pinnedProject, projectVisible)
		if err != nil {
			return nil, nil, err
		}
		waitingProposals := make([]assistant.WaitingProposal, len(proposals))
		for i, p := range proposals {
			waitingProposals[i] = assistant.WaitingProposal{
				Project:   p.Project,
				Session:   p.Session,
				Recipient: proposalWaitingRecipient(ctx, host, p.Session),
			}
		}
		waitingCounts := assistant.ComputeContactWaitingCounts(nodeID, visibleItems, charters, waitingProposals, openInbox, openTriage)
		return encodeJSON(struct {
			Proposals     []protocol.ProjectTaskProposal `json:"proposals,omitempty"`
			WaitingCounts map[string]int                 `json:"waiting_counts,omitempty"`
			Charters      []assistant.Charter            `json:"charters"`
			OpenInbox     []assistant.InboxItem          `json:"open_inbox"`
		}{proposals, waitingCounts, charters, openInbox}, nil)

	case "charter_save":
		var req struct {
			Project          protocol.ProjectID      `json:"project"`
			ExpectedRevision uint64                  `json:"expected_revision"`
			Lead             *string                 `json:"lead,omitempty"`
			Goal             string                  `json:"goal,omitempty"`
			Autonomy         assistant.Autonomy      `json:"autonomy,omitempty"`
			Brief            assistant.BriefSchedule `json:"brief,omitzero"`
			Heartbeat        int                     `json:"heartbeat,omitempty"`
			DailyWakeLimit   *int                    `json:"daily_wake_limit,omitempty"`
			// ExecutorModel is kept when absent; null or an empty provider or
			// model clears it.
			ExecutorModel json.RawMessage `json:"executor_model,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) {
			return nil, nil, invalidCall("invalid charter_save payload")
		}
		var executorModel *protocol.RoleModel
		executorModelSet := len(req.ExecutorModel) > 0
		if executorModelSet {
			if err := json.Unmarshal(req.ExecutorModel, &executorModel); err != nil {
				return nil, nil, invalidCall("invalid charter executor_model")
			}
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		dailyWakeLimit := 0
		var existingCharter assistant.Charter
		var hasExisting bool
		if req.ExpectedRevision > 0 {
			if existing, ok, readErr := s.store.ReadCharter(req.Project); readErr == nil && ok {
				existingCharter, hasExisting = existing, true
			}
		}
		lead := assistant.LeadBot
		if req.Lead != nil {
			if value := strings.TrimSpace(*req.Lead); value != "" {
				lead = value
			}
		} else if hasExisting {
			lead = existingCharter.Lead
		}
		if lead != assistant.LeadBot {
			if !strings.HasPrefix(lead, "team:") {
				return nil, nil, invalidCall("select a group to lead the project")
			}
			previousLead := ""
			if req.Lead == nil && hasExisting {
				previousLead = existingCharter.Lead
			}
			if err := validateOwnerCatalog(ctx, host, lead, previousLead); err != nil {
				return nil, nil, err
			}
		}
		if !executorModelSet && hasExisting {
			executorModel = existingCharter.ExecutorModel
		}
		if req.DailyWakeLimit != nil {
			dailyWakeLimit = *req.DailyWakeLimit
		} else if hasExisting {
			dailyWakeLimit = existingCharter.DailyWakeLimit
		}
		var minOrder uint64
		if req.ExpectedRevision == 0 || (hasExisting && existingCharter.Lead != lead) {
			watermark, wmErr := host.SessionCreationWatermark(ctx)
			if wmErr != nil {
				return nil, nil, wmErr
			}
			minOrder = watermark
			if hasExisting && existingCharter.Session != (protocol.SessionID{}) {
				if prevSess, sessErr := host.ReadSession(ctx, existingCharter.Session); sessErr == nil && prevSess.CreationOrder > minOrder {
					minOrder = prevSess.CreationOrder
				}
			}
		}
		saved, err := s.store.SaveCharter(assistant.Charter{
			Project:              req.Project,
			Lead:                 lead,
			LeadChangedAt:        nowOrWall(host).UnixMilli(),
			LeadMinCreationOrder: minOrder,
			Goal:                 req.Goal,
			Autonomy:             req.Autonomy,
			Brief:                req.Brief,
			Heartbeat:            req.Heartbeat,
			DailyWakeLimit:       dailyWakeLimit,
			ExecutorModel:        executorModel,
		}, req.ExpectedRevision)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		saved, _ = reconcileCharterAndRecordError(ctx, host, s.store, saved)
		return encodeJSON(saved, changedEvents(true))

	case "charter_bind_session":
		var req struct {
			Project protocol.ProjectID `json:"project"`
			Session protocol.SessionID `json:"session"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || req.Session == (protocol.SessionID{}) {
			return nil, nil, invalidCall("invalid charter_bind_session payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		charter, found, err := s.store.ReadCharter(req.Project)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if !found {
			return nil, nil, mapStoreErr(assistant.ErrCharterNotFound)
		}
		sess, err := host.ReadSession(ctx, req.Session)
		if err != nil {
			return nil, nil, err
		}
		if charter.Session == req.Session {
			if err := sessionMatchesBoundCharter(sess, charter); err != nil {
				return nil, nil, err
			}
		} else {
			if err := sessionEligibleForCharterBind(sess, charter); err != nil {
				return nil, nil, err
			}
		}
		saved, err := s.store.BindCharterSession(req.Project, req.Session, charter.LeadGeneration)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(saved, changedEvents(true))

	case "charter_delete":
		var req struct {
			Project          protocol.ProjectID `json:"project"`
			ExpectedRevision uint64             `json:"expected_revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || req.ExpectedRevision == 0 {
			return nil, nil, invalidCall("invalid charter_delete payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		dismissed, err := s.store.DeleteCharterDismissed(req.Project, req.ExpectedRevision)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if len(dismissed) > 0 {
			resolveInboxNotices(ctx, host, dismissed...)
		}
		if rmErr := errors.Join(
			reconcileCharterSchedules(ctx, host, assistant.Charter{Project: req.Project}),
			removeNeedsInputSchedulesForProject(ctx, host, req.Project),
		); rmErr != nil {
			sdklogging.Warn("tasks", "remove_charter_schedules", sdklogging.ErrorDetail(rmErr))
		}
		return encodeJSON(struct {
			Deleted bool `json:"deleted"`
		}{true}, changedEvents(true))

	case "report_list":
		var req struct {
			Project protocol.ProjectID `json:"project,omitzero"`
			Limit   int                `json:"limit,omitempty"`
		}
		if len(call.Input) > 0 {
			if err := json.Unmarshal(call.Input, &req); err != nil {
				return nil, nil, invalidCall("invalid report_list payload")
			}
		}
		if req.Limit < 0 {
			return nil, nil, invalidCall("invalid report_list limit")
		}
		targetProject := req.Project
		if targetProject != (protocol.ProjectID{}) {
			if err := requireProject(targetProject, false); err != nil {
				return nil, nil, err
			}
			reports, err := s.store.ListReports(targetProject, req.Limit)
			if err != nil {
				return nil, nil, err
			}
			return encodeJSON(struct {
				Reports []assistant.Report `json:"reports"`
			}{reports}, nil)
		}
		if projectScoped {
			if err := requireProject(pinnedProject, false); err != nil {
				return nil, nil, err
			}
			reports, err := s.store.ListReports(pinnedProject, req.Limit)
			if err != nil {
				return nil, nil, err
			}
			return encodeJSON(struct {
				Reports []assistant.Report `json:"reports"`
			}{reports}, nil)
		}
		all, err := s.store.ListReports(protocol.ProjectID{}, 0)
		if err != nil {
			return nil, nil, err
		}
		filtered := make([]assistant.Report, 0, len(all))
		for _, r := range all {
			if _, ok := allowed[r.Project]; !ok {
				continue
			}
			filtered = append(filtered, r)
			if req.Limit > 0 && len(filtered) >= req.Limit {
				break
			}
		}
		return encodeJSON(struct {
			Reports []assistant.Report `json:"reports"`
		}{filtered}, nil)

	case "inbox_detail":
		var req struct {
			ID uint64 `json:"id"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.ID == 0 {
			return nil, nil, invalidCall("invalid inbox_detail payload")
		}
		var detail struct {
			Inbox  *assistant.InboxItem  `json:"inbox,omitempty"`
			Triage *assistant.TriageItem `json:"triage,omitempty"`
		}
		row, found, err := s.readInboxItem(req.ID)
		if err != nil {
			return nil, nil, err
		}
		triageID := req.ID
		if found {
			if err := requireInboxAccess(row, false); err != nil {
				return nil, nil, err
			}
			detail.Inbox = &row
			triageID = row.TriageID
		}
		if triageID != 0 {
			triage, exists, err := s.store.ReadTriageItem(triageID)
			if err != nil {
				return nil, nil, err
			}
			if exists && (!found || triage.Project == row.Project && (row.SourceID == "" || row.SourceID == triage.SourceID)) {
				gate := requireInboxAccess(assistant.InboxItem{Project: triage.Project, Item: triage.CardID, SourceID: triage.SourceID}, false)
				if gate == nil {
					detail.Triage = &triage
				} else if !found {
					return nil, nil, gate
				}
			}
		}
		if !found && detail.Triage == nil {
			return nil, nil, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "feedback is unavailable"}
		}
		return encodeJSON(detail, nil)

	case "inbox_list":
		var req struct {
			Project       protocol.ProjectID `json:"project,omitzero"`
			IncludeClosed bool               `json:"include_closed,omitempty"`
		}
		if len(call.Input) > 0 {
			if err := json.Unmarshal(call.Input, &req); err != nil {
				return nil, nil, invalidCall("invalid inbox_list payload")
			}
		}
		if req.Project != (protocol.ProjectID{}) {
			if err := requireProject(req.Project, false); err != nil {
				return nil, nil, err
			}
			items, err := s.store.ListInbox(req.Project, req.IncludeClosed)
			if err != nil {
				return nil, nil, err
			}
			return encodeJSON(struct {
				Inbox []assistant.InboxItem `json:"inbox"`
			}{items}, nil)
		}
		if projectScoped {
			if err := requireProject(pinnedProject, false); err != nil {
				return nil, nil, err
			}
			items, err := s.store.ListInbox(pinnedProject, req.IncludeClosed)
			if err != nil {
				return nil, nil, err
			}
			return encodeJSON(struct {
				Inbox []assistant.InboxItem `json:"inbox"`
			}{items}, nil)
		}
		all, err := s.store.ListInbox(protocol.ProjectID{}, req.IncludeClosed)
		if err != nil {
			return nil, nil, err
		}
		filtered := make([]assistant.InboxItem, 0, len(all))
		for _, it := range all {
			if inboxVisible(it, nil) {
				filtered = append(filtered, it)
			}
		}
		return encodeJSON(struct {
			Inbox []assistant.InboxItem `json:"inbox"`
		}{filtered}, nil)

	case "inbox_resolve":
		var req struct {
			ID    uint64 `json:"id"`
			State string `json:"state,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.ID == 0 {
			return nil, nil, invalidCall("invalid inbox_resolve payload")
		}
		state := strings.TrimSpace(req.State)
		if state == "" {
			state = assistant.InboxResolved
		}
		all, err := s.store.ListInbox(protocol.ProjectID{}, true)
		if err != nil {
			return nil, nil, err
		}
		idx := slices.IndexFunc(all, func(it assistant.InboxItem) bool { return it.ID == req.ID })
		if idx < 0 {
			return nil, nil, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: fmt.Sprintf("inbox item %d not found", req.ID)}
		}
		if err := requireInboxAccess(all[idx], true); err != nil {
			return nil, nil, err
		}
		resolved, err := s.store.ResolveInboxItem(req.ID, state)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		resolveInboxNotices(ctx, host, resolved)
		return encodeJSON(resolved, changedEvents(true))

	case "inbox_delete":
		var req struct {
			IDs         []uint64 `json:"ids"`
			HandledOnly bool     `json:"handled_only"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || len(req.IDs) == 0 || slices.Contains(req.IDs, 0) {
			return nil, nil, invalidCall("invalid inbox_delete payload")
		}
		all, err := s.store.ListInbox(protocol.ProjectID{}, true)
		if err != nil {
			return nil, nil, err
		}
		for _, id := range req.IDs {
			idx := slices.IndexFunc(all, func(it assistant.InboxItem) bool { return it.ID == id })
			if idx < 0 {
				continue
			}
			if err := requireInboxAccess(all[idx], true); err != nil {
				return nil, nil, err
			}
		}
		removed, err := s.store.DeleteInboxItems(req.IDs, req.HandledOnly)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		// A deleted item's notification goes with it.
		resolveInboxNotices(ctx, host, removed...)
		return encodeJSON(struct {
			Deleted int `json:"deleted"`
		}{len(removed)}, changedEvents(len(removed) > 0))

	case "inbox_reopen":
		var req struct {
			ID uint64 `json:"id"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.ID == 0 {
			return nil, nil, invalidCall("invalid inbox_reopen payload")
		}
		all, err := s.store.ListInbox(protocol.ProjectID{}, true)
		if err != nil {
			return nil, nil, err
		}
		idx := slices.IndexFunc(all, func(it assistant.InboxItem) bool { return it.ID == req.ID })
		if idx < 0 {
			return nil, nil, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: fmt.Sprintf("inbox item %d not found", req.ID)}
		}
		if err := requireInboxAccess(all[idx], true); err != nil {
			return nil, nil, err
		}
		reopened, changed, err := s.store.ReopenInboxItem(req.ID)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if changed {
			publishInboxNotice(ctx, host, reopened)
		}
		return encodeJSON(reopened, changedEvents(changed))

	case "inbox_resolve_session":
		var req struct {
			Session protocol.SessionID    `json:"session"`
			Kinds   []assistant.InboxKind `json:"kinds,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Session == (protocol.SessionID{}) {
			return nil, nil, invalidCall("invalid inbox_resolve_session payload")
		}
		if !user.Local {
			return nil, nil, permissionDenied("inbox writes are restricted to the local user")
		}
		if err := host.CheckSessionAccess(ctx, req.Session); err != nil {
			return nil, nil, err
		}
		if projectScoped {
			all, err := s.store.ListInbox(protocol.ProjectID{}, false)
			if err != nil {
				return nil, nil, err
			}
			for _, it := range all {
				if it.Session == req.Session && it.Project != pinnedProject {
					return nil, nil, permissionDenied("session inbox items exceed call project scope")
				}
			}
		}
		resolved, err := s.store.ResolveSessionInbox(req.Session, req.Kinds...)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if len(resolved) > 0 {
			resolveInboxNotices(ctx, host, resolved...)
		}
		return encodeJSON(struct {
			Resolved []assistant.InboxItem `json:"resolved"`
		}{resolved}, changedEvents(len(resolved) > 0))

	case "source_accounts":
		if !user.Local {
			return nil, nil, permissionDenied("connector accounts are restricted to the local user")
		}
		accounts, err := host.ListConnectorAccounts(ctx)
		if err != nil {
			return nil, nil, err
		}
		if accounts == nil {
			accounts = []native.ConnectorAccountSummary{}
		}
		packages, err := host.EnabledPackageNamesForAction(ctx, sourcePackageAction)
		if err != nil {
			return nil, nil, err
		}
		if packages == nil {
			packages = []string{}
		}
		return encodeJSON(struct {
			Accounts []native.ConnectorAccountSummary `json:"accounts"`
			Packages []string                         `json:"packages"`
		}{accounts, packages}, nil)

	case "source_plugins":
		if !user.Local {
			return nil, nil, permissionDenied("work source plugins are restricted to the local user")
		}
		var plugins []native.WorkSourcePlugin
		var statuses []native.PluginWebSocketStatus
		if wsHost, ok := host.(native.WorkSourcePluginHost); ok {
			var err error
			plugins, err = wsHost.EnabledWorkSourcePlugins(ctx)
			if err != nil {
				return nil, nil, err
			}
			statuses = wsHost.PluginWebSocketStatuses()
		} else {
			names, err := host.EnabledPackageNamesForAction(ctx, sourcePackageAction)
			if err != nil {
				return nil, nil, err
			}
			ownerNames, _ := host.EnabledPackageNamesForAction(ctx, sourceOwnerCommandAction)
			for _, name := range names {
				plugins = append(plugins, native.WorkSourcePlugin{
					Package:           name,
					AllowOwnerCommand: slices.Contains(ownerNames, name),
				})
			}
		}
		if plugins == nil {
			plugins = []native.WorkSourcePlugin{}
		}
		if statuses == nil {
			statuses = []native.PluginWebSocketStatus{}
		}
		builtinIDs := make([]string, 0, len(assistant.ChannelDrivers))
		for _, d := range assistant.ChannelDrivers {
			builtinIDs = append(builtinIDs, d.ID)
		}
		wsStatuses := make([]sourceWSStatus, 0, len(statuses))
		for _, st := range statuses {
			wsStatuses = append(wsStatuses, sourceWSStatus{PluginWebSocketStatus: st})
		}
		return encodeJSON(struct {
			Builtin  []string                  `json:"builtin_drivers"`
			Plugins  []native.WorkSourcePlugin `json:"plugins"`
			Statuses []sourceWSStatus          `json:"statuses"`
		}{builtinIDs, plugins, wsStatuses}, nil)

	case "source_contact_list":
		if !user.Local {
			return nil, nil, permissionDenied("channel bindings are restricted to the local user")
		}
		var req struct {
			Recipient string `json:"recipient"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || strings.TrimSpace(req.Recipient) == "" {
			return nil, nil, invalidCall("invalid source_contact_list payload")
		}
		sources, err := s.store.ListContactSources(req.Recipient)
		if err != nil {
			return nil, nil, err
		}
		sources = slices.DeleteFunc(sources, func(src assistant.ProjectSource) bool { return !projectVisible(src.Project) })
		if sources == nil {
			sources = []assistant.ProjectSource{}
		}
		return encodeJSON(struct {
			Sources []assistant.ProjectSource `json:"sources"`
		}{redactClientSources(sources, user.Local)}, nil)

	case "source_save":
		var req struct {
			assistant.ProjectSource
			ExpectedRevision uint64 `json:"expected_revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil {
			return nil, nil, invalidCall("invalid source_save payload")
		}
		var rawOpts struct {
			AllowOwnerCommands *bool `json:"allow_owner_commands"`
		}
		_ = json.Unmarshal(call.Input, &rawOpts)
		var wxOwner string
		if req.Driver == "weixin" && len(req.Config) > 0 {
			wxOwner = strings.TrimSpace(req.Config["owner_external_id"])
			delete(req.Config, "owner_external_id")
		}
		if req.ExpectedRevision == 0 && wxOwner != "" && strings.TrimSpace(req.OwnerExternalID) == "" {
			req.OwnerExternalID = wxOwner
			if rawOpts.AllowOwnerCommands == nil {
				req.AllowOwnerCommands = true
			}
		}
		targetRecipient := strings.TrimSpace(req.TargetRecipient)
		if req.Kind == assistant.SourceKindFeishu {
			return nil, nil, invalidCall("select the Feishu channel driver in a group")
		}
		isLegacyChannel := func() bool {
			return strings.HasPrefix(targetRecipient, "role:") || targetRecipient == "" && (req.AllowOwnerCommands || strings.TrimSpace(req.OwnerExternalID) != "" || len(req.ExternalMembers) > 0)
		}
		if isLegacyChannel() && req.ExpectedRevision == 0 {
			return nil, nil, invalidCall("new channel bindings require a group")
		}
		if req.Project == (protocol.ProjectID{}) && (!req.Kind.Channel() || targetRecipient == "") {
			return nil, nil, invalidCall("invalid source_save payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		if targetRecipient != "" && !user.Local {
			return nil, nil, permissionDenied("channel bindings are restricted to the local user")
		}
		if req.ExpectedRevision > 0 {
			old, found, err := s.store.ReadSourceByID(req.ID)
			if err != nil {
				return nil, nil, err
			}
			if !found {
				return nil, nil, mapStoreErr(assistant.ErrSourceNotFound)
			}
			req.RetainChannelSecrets(old)
			if wxOwner != "" {
				curOwner := strings.TrimSpace(req.OwnerExternalID)
				if curOwner == "" || curOwner == strings.TrimSpace(old.OwnerExternalID) {
					req.OwnerExternalID = wxOwner
				}
			}
			if isLegacyChannel() && (old.TargetRecipient != targetRecipient || targetRecipient == "" && !old.AllowOwnerCommands && old.OwnerExternalID == "" && len(old.ExternalMembers) == 0) {
				return nil, nil, invalidCall("new channel bindings require a group")
			}
			if (old.TargetRecipient != "" || old.Project != req.Project) && !user.Local {
				return nil, nil, permissionDenied("channel bindings are restricted to the local user")
			}
			if old.Project != req.Project {
				if err := requireProject(old.Project, true); err != nil {
					return nil, nil, err
				}
			}
		}
		if targetRecipient != "" {
			switch {
			case strings.HasPrefix(targetRecipient, "role:"):
				roleIDText := strings.TrimSpace(strings.TrimPrefix(targetRecipient, "role:"))
				var roleID protocol.RoleID
				if err := roleID.UnmarshalText([]byte(roleIDText)); err != nil {
					return nil, nil, invalidCall("invalid target bot ID")
				}
				roles, err := host.ListRoles(ctx)
				if err != nil {
					return nil, nil, err
				}
				if !slices.ContainsFunc(roles, func(r protocol.RoleProfile) bool { return r.ID == roleID }) {
					return nil, nil, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "selected target bot does not exist"}
				}
			case strings.HasPrefix(targetRecipient, "team:"):
				teamIDText := strings.TrimSpace(strings.TrimPrefix(targetRecipient, "team:"))
				var teamID protocol.TeamID
				if err := teamID.UnmarshalText([]byte(teamIDText)); err != nil {
					return nil, nil, invalidCall("invalid target group ID")
				}
				teams, err := host.ListTeams(ctx)
				if err != nil {
					return nil, nil, err
				}
				if !slices.ContainsFunc(teams, func(t protocol.TeamProfile) bool { return t.ID == teamID }) {
					return nil, nil, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "selected target group does not exist"}
				}
			default:
				return nil, nil, invalidCall("target_recipient must start with role: or team:")
			}
		}
		if req.Kind == assistant.SourceKindPlugin && (req.Enabled || req.ExpectedRevision == 0) {
			packages, err := host.EnabledPackageNamesForAction(ctx, sourcePackageAction)
			if err != nil {
				return nil, nil, err
			}
			if !slices.Contains(packages, req.PackageID) {
				return nil, nil, invalidCall("select an enabled plugin with the work.sources action")
			}
			if req.AllowOwnerCommands {
				ownerPackages, err := host.EnabledPackageNamesForAction(ctx, sourceOwnerCommandAction)
				if err != nil {
					return nil, nil, err
				}
				if !slices.Contains(ownerPackages, req.PackageID) {
					return nil, nil, invalidCall("selected plugin does not grant work.sources.owner_command")
				}
			}
		}
		if req.Kind.Polled() && (req.Account != (protocol.ConnectorAccountID{}) || req.Kind != assistant.SourceKindRSSFeed) && (req.Enabled || req.ExpectedRevision == 0 || req.Kind == assistant.SourceKindRSSFeed) {
			accounts, err := host.ListConnectorAccounts(ctx)
			if err != nil {
				return nil, nil, err
			}
			var found *native.ConnectorAccountSummary
			for i := range accounts {
				if accounts[i].ID == req.Account {
					found = &accounts[i]
					break
				}
			}
			if found == nil {
				return nil, nil, invalidCall("selected connector account is unavailable")
			}
			if req.Kind == assistant.SourceKindRSSFeed && !assistant.FeedAccountAllowsURL(req.FeedURL, found.AllowedHosts) {
				return nil, nil, invalidCall("feed URL must match the connector account host")
			}
			if !connectorAccountMatchesSource(*found, req.Kind) {
				return nil, nil, invalidCall("selected connector account does not match source kind")
			}
		}
		req.TargetRecipient = targetRecipient
		saved, err := s.store.SaveProjectSource(req.ProjectSource, req.ExpectedRevision)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(redactClientSource(saved, user.Local), changedEvents(true))

	case "source_delete":
		var req struct {
			Project          protocol.ProjectID `json:"project"`
			ID               string             `json:"id"`
			ExpectedRevision uint64             `json:"expected_revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || strings.TrimSpace(req.ID) == "" || req.ExpectedRevision == 0 {
			return nil, nil, invalidCall("invalid source_delete payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		if err := s.store.DeleteProjectSource(req.Project, req.ID, req.ExpectedRevision); err != nil {
			return nil, nil, mapStoreErr(err)
		}
		s.deleteSourcePollLock(req.Project, req.ID)
		return encodeJSON(struct {
			Deleted bool `json:"deleted"`
		}{true}, changedEvents(true))

	case "source_poll_now":
		var req struct {
			Project  protocol.ProjectID `json:"project"`
			SourceID string             `json:"source_id,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) {
			return nil, nil, invalidCall("invalid source_poll_now payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		pollRes := pollProjectSources(ctx, host, s, req.Project, nowOrWall(host), req.SourceID)
		sources, err := s.store.ListProjectSources(req.Project)
		if err != nil {
			return nil, nil, err
		}
		triage, err := s.store.ListTriageItems(req.Project, true)
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(struct {
			Polled       int                       `json:"polled"`
			NewOrChanged int                       `json:"new_or_changed"`
			Sources      []assistant.ProjectSource `json:"sources"`
			Triage       []assistant.TriageItem    `json:"triage"`
			Errors       map[string]string         `json:"errors,omitempty"`
		}{
			Polled:       pollRes.Polled,
			NewOrChanged: len(pollRes.NewOrChanged),
			Sources:      redactClientSources(slices.DeleteFunc(sources, func(src assistant.ProjectSource) bool { return !user.Local && src.TargetRecipient != "" }), user.Local),
			Triage:       triage,
			Errors:       pollRes.Errors,
		}, changedEvents(pollRes.Polled > 0))

	case "triage_promote":
		var req struct {
			Project            protocol.ProjectID `json:"project"`
			ID                 uint64             `json:"id"`
			Title              string             `json:"title,omitempty"`
			Description        string             `json:"description,omitempty"`
			AcceptanceCriteria []string           `json:"acceptance_criteria,omitempty"`
			Owner              string             `json:"owner,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || req.ID == 0 {
			return nil, nil, invalidCall("invalid triage_promote payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		if err := validateOwnerCatalog(ctx, host, req.Owner, ""); err != nil {
			return nil, nil, err
		}
		triageItem, card, err := s.store.PromoteTriageItem(req.Project, req.ID, nodeID, req.Owner, user.ID.String(), req.Title, req.Description, req.AcceptanceCriteria)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if card.Owner != "" {
			s.emitFeedback(ctx, card, protocol.TaskFeedbackAssigned, "Assigned", "", false)
		}
		return encodeJSON(struct {
			Triage assistant.TriageItem `json:"triage"`
			Item   assistant.Item       `json:"item"`
		}{triageItem, card}, changedEvents(true))

	case "triage_dismiss":
		var req struct {
			Project protocol.ProjectID `json:"project"`
			ID      uint64             `json:"id"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || req.ID == 0 {
			return nil, nil, invalidCall("invalid triage_dismiss payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		dismissed, err := s.store.DismissTriageItem(req.Project, req.ID)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(dismissed, changedEvents(true))

	case "triage_dismiss_open":
		var req struct {
			Project protocol.ProjectID `json:"project"`
			IDs     []uint64           `json:"ids"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || len(req.IDs) == 0 || len(req.IDs) > 1000 {
			return nil, nil, invalidCall("invalid triage_dismiss_open payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		dismissed, err := s.store.DismissOpenTriageItems(req.Project, req.IDs)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(struct {
			Dismissed int `json:"dismissed"`
		}{len(dismissed)}, changedEvents(len(dismissed) > 0))

	case "triage_handoff":
		var req struct {
			Project protocol.ProjectID `json:"project"`
			ID      uint64             `json:"id"`
			Locale  string             `json:"locale,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || req.ID == 0 {
			return nil, nil, invalidCall("invalid triage_handoff payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		turn, err := s.handoffTriage(ctx, host, req.Project, req.ID, req.Locale, requestID)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(struct {
			Turn protocol.TurnID `json:"turn"`
		}{turn}, nil)

	case "triage_detail":
		var req struct {
			Project protocol.ProjectID `json:"project"`
			ID      uint64             `json:"id"`
			Refresh bool               `json:"refresh,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || req.ID == 0 {
			return nil, nil, invalidCall("invalid triage_detail payload")
		}
		if err := requireProject(req.Project, false); err != nil {
			return nil, nil, err
		}
		detail, warning, err := s.ReadTriageDetail(ctx, host, req.Project, req.ID, req.Refresh)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(struct {
			Detail  assistant.TriageDetail `json:"detail"`
			Warning string                 `json:"warning,omitempty"`
		}{Detail: detail, Warning: warning}, nil)

	case "set_contact_permission":
		if !user.Local || projectScoped {
			return nil, nil, permissionDenied("only the local owner can change dispatched session permissions")
		}
		var req struct {
			Target     string              `json:"target"`
			Permission protocol.Permission `json:"permission"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil {
			return nil, nil, invalidCall("invalid set_contact_permission payload")
		}
		if !assistant.ValidContactPermissionTarget(req.Target) {
			return nil, nil, invalidCall("invalid contact permission target")
		}
		switch req.Permission {
		case protocol.PermissionAsk, protocol.PermissionSmart, protocol.PermissionFull:
		case protocol.PermissionProject:
			req.Permission = protocol.PermissionSmart
		default:
			return nil, nil, invalidCall("invalid contact permission")
		}
		return nil, nil, invalidCall("update the contact permission in Bot or Group settings")

	default:
		return nil, nil, invalidCall(fmt.Sprintf("unsupported assistant action %q", call.Action))
	}
}

func normalizeBotPermission(perm protocol.Permission) protocol.Permission {
	switch perm {
	case protocol.PermissionAsk, protocol.PermissionSmart, protocol.PermissionFull:
		return perm
	default:
		return protocol.PermissionAsk
	}
}

func (s *BoardService) resolveContactPermission(host native.Host, target string) protocol.Permission {
	perm, _ := readTaskContactPermission(context.Background(), host, target)
	return perm // Dispatch defaults to Ask when no authority is available.
}

func readTaskContactPermission(ctx context.Context, host native.Host, target string) (protocol.Permission, error) {
	if target == assistant.LeadBot {
		target = "bot:" + bot.DefaultBotID
	}
	key := bot.NormalizeContactKey(target)
	if host == nil || key == "" {
		return protocol.PermissionAsk, permissionDenied("invalid task permission authority")
	}
	authority, ok := native.ServiceFor(host, bot.ModuleID)
	if !ok || authority == nil {
		return protocol.PermissionAsk, permissionDenied("task permission authority is unavailable")
	}
	// The scalar SDK getter returns Smart on storage failures. Only a readable
	// authority snapshot can distinguish an unset preference from loss of authority.
	raw, err := authority.Call(ctx, host.LocalNodeID(), protocol.NewRequestID(), protocol.NativeModuleCall{Module: bot.ModuleID, Scope: protocol.NativeModuleScopeProfile, Action: "get_state", ReadOnly: true})
	var state struct {
		Permissions map[string]protocol.Permission `json:"contact_permissions"`
	}
	if err != nil || json.Unmarshal(raw, &state) != nil || state.Permissions == nil {
		return protocol.PermissionAsk, permissionDenied("task permission authority is unavailable")
	}
	if perm, ok := state.Permissions[key]; ok {
		if normalizeBotPermission(perm) != perm {
			return protocol.PermissionAsk, permissionDenied("invalid task execution permission")
		}
		return perm, nil
	}
	return protocol.PermissionSmart, nil
}

func (s *BoardService) executorPermissionForContact(host native.Host, target string) func(protocol.ProjectID) *protocol.Permission {
	if s == nil || s.store == nil {
		return nil
	}
	return func(protocol.ProjectID) *protocol.Permission {
		perm := s.resolveContactPermission(host, target)
		return &perm
	}
}

// resolveOwnerCatalog normalizes a work item owner supplied by a tool call:
// it preserves "self" as the canonical local human owner, accepts canonical
// "role:<uuid>" / "team:<uuid>", bare role/team UUIDs, or unambiguous
// case-insensitive display names while respecting Bot/Squad desk scope.
func resolveOwnerCatalog(ctx context.Context, host native.Host, inv *native.AgentInvocation, raw string) (string, error) {
	owner := strings.TrimSpace(raw)
	if owner == "" {
		return "", nil
	}
	if strings.EqualFold(owner, "self") {
		return "self", nil
	}
	roles, err := host.ListRoles(ctx)
	if err != nil {
		return "", err
	}
	teams, err := host.ListTeams(ctx)
	if err != nil {
		return "", err
	}
	inDeskScope := func(candidate string) error {
		if inv == nil || inv.Session.Association == nil {
			return nil
		}
		assoc := inv.Session.Association
		switch assoc.Kind {
		case assistant.BotDeskAssociation:
			if candidate != "role:"+assoc.ID {
				return permissionDenied("this Bot can only assign work to itself or the owner")
			}
		case assistant.SquadDeskAssociation:
			if candidate == "team:"+assoc.ID {
				return nil
			}
			for _, t := range teams {
				if t.ID.String() != assoc.ID {
					continue
				}
				for _, mid := range t.Members {
					if candidate == "role:"+mid.String() {
						return nil
					}
				}
				break
			}
			return permissionDenied("group triage items can only be assigned to this group, its members, or the owner")
		}
		return nil
	}
	if strings.HasPrefix(owner, "role:") || strings.HasPrefix(owner, "team:") {
		if err := validateOwnerCatalog(ctx, host, owner, ""); err != nil {
			return "", err
		}
		if err := inDeskScope(owner); err != nil {
			return "", err
		}
		return owner, nil
	}
	// Bare UUID lookup across roles and teams.
	for _, r := range roles {
		if r.ID.String() == owner {
			cand := "role:" + r.ID.String()
			if err := inDeskScope(cand); err != nil {
				return "", err
			}
			return cand, nil
		}
	}
	for _, t := range teams {
		if t.ID.String() == owner {
			cand := "team:" + t.ID.String()
			if err := inDeskScope(cand); err != nil {
				return "", err
			}
			return cand, nil
		}
	}
	matchName := func(candidate, target string) bool {
		name := strings.TrimSpace(target)
		if strings.EqualFold(name, candidate) {
			return true
		}
		if stripped, hasAt := strings.CutPrefix(candidate, "@"); hasAt {
			stripped = strings.TrimSpace(stripped)
			return stripped != "" && strings.EqualFold(name, stripped)
		}
		return false
	}
	// Restrict name resolution to the active desk's scope when in a Bot or Squad desk.
	if inv != nil && inv.Session.Association != nil {
		assoc := inv.Session.Association
		switch assoc.Kind {
		case assistant.BotDeskAssociation:
			for _, r := range roles {
				if r.ID.String() == assoc.ID && matchName(owner, r.Name) {
					return "role:" + r.ID.String(), nil
				}
			}
			return "", invalidCall("invalid work item owner")
		case assistant.SquadDeskAssociation:
			roleByID := make(map[protocol.RoleID]protocol.RoleProfile, len(roles))
			for _, r := range roles {
				roleByID[r.ID] = r
			}
			var matches []string
			for _, t := range teams {
				if t.ID.String() != assoc.ID {
					continue
				}
				if matchName(owner, t.Name) {
					matches = append(matches, "team:"+t.ID.String())
				}
				for _, mid := range t.Members {
					if r, ok := roleByID[mid]; ok && matchName(owner, r.Name) {
						matches = append(matches, "role:"+r.ID.String())
					}
				}
				break
			}
			if len(matches) == 1 {
				return matches[0], nil
			}
			if len(matches) > 1 {
				return "", invalidCall("ambiguous work item owner; pass the exact role:<id> or team:<id>")
			}
			return "", invalidCall("invalid work item owner")
		}
	}
	var matches []string
	for _, r := range roles {
		if matchName(owner, r.Name) {
			matches = append(matches, "role:"+r.ID.String())
		}
	}
	for _, t := range teams {
		if matchName(owner, t.Name) {
			matches = append(matches, "team:"+t.ID.String())
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return "", invalidCall("ambiguous work item owner; pass the exact role:<id> or team:<id>")
	}
	return "", invalidCall("invalid work item owner")
}

func validateOwnerCatalog(ctx context.Context, host native.Host, owner, previous string) error {
	owner = strings.TrimSpace(owner)
	if owner == "" || owner == "self" || owner == previous {
		return nil
	}
	kind, id, ok := strings.Cut(owner, ":")
	if !ok || id == "" {
		return invalidCall("invalid work item owner")
	}
	switch kind {
	case "team":
		teams, err := host.ListTeams(ctx)
		if err != nil {
			return err
		}
		for _, t := range teams {
			if t.ID.String() == id {
				return nil
			}
		}
		return invalidCall("selected team owner is unavailable")
	case "role":
		roles, err := host.ListRoles(ctx)
		if err != nil {
			return err
		}
		for _, r := range roles {
			if r.ID.String() == id {
				return nil
			}
		}
		return invalidCall("selected role owner is unavailable")
	default:
		return invalidCall("invalid work item owner")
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

func redactClientSource(src assistant.ProjectSource, local bool) assistant.ProjectSource {
	if !local {
		src.Config, src.ConfiguredSecrets, src.ExternalMembers, src.OwnerExternalID = nil, nil, nil, ""
		return src
	}
	return src.PublicChannel()
}

func redactClientSources(sources []assistant.ProjectSource, local bool) []assistant.ProjectSource {
	out := make([]assistant.ProjectSource, len(sources))
	for i, src := range sources {
		out[i] = redactClientSource(src, local)
	}
	return out
}

type commandCenterListPayload struct {
	Version            string                                     `json:"version,omitempty"`
	Proposals          []protocol.ProjectTaskProposal             `json:"proposals,omitempty"`
	HistoryBots        map[string]assistant.HistoricalBotIdentity `json:"history_bots,omitempty"`
	Bots               []assistant.Bot                            `json:"bots"`
	Items              []assistant.Item                           `json:"items"`
	Bindings           []assistant.Binding                        `json:"bindings,omitempty"`
	Groups             []assistant.Group                          `json:"groups"`
	Charters           []assistant.Charter                        `json:"charters"`
	Reports            []assistant.Report                         `json:"reports"`
	Inbox              []assistant.InboxItem                      `json:"inbox"`
	WakeUsage          map[protocol.ProjectID]int                 `json:"wake_usage,omitempty"`
	Minutes            []assistant.MeetingMinutes                 `json:"minutes,omitempty"`
	Sources            []assistant.ProjectSource                  `json:"sources,omitempty"`
	Triage             []assistant.TriageItem                     `json:"triage,omitempty"`
	StandingGrants     []protocol.StandingApproval                `json:"standing_grants,omitempty"`
	ContactPermissions map[string]protocol.Permission             `json:"contact_permissions,omitempty"`
	SailryChat         *assistant.SailryChat                      `json:"sailry_chat,omitempty"`
}

type commandCenterSummaryPayload struct {
	Version string           `json:"version,omitempty"`
	Items   []assistant.Item `json:"items"`
}

const summaryPreviewMaxRunes = 240

func (s *BoardService) boardVersionToken(
	version assistant.BoardFileVersion,
	nodeID protocol.NodeID,
	userID protocol.UserID,
	local bool,
	allowed map[protocol.ProjectID]string,
	summaryOnly bool,
) string {
	exists := version.Matches(version)
	s.boardPageMu.Lock()
	if s.boardVersionEpoch == "" {
		var raw [8]byte
		if _, err := rand.Read(raw[:]); err == nil {
			s.boardVersionEpoch = hex.EncodeToString(raw[:])
		} else {
			s.boardVersionEpoch = strconv.FormatInt(time.Now().UnixNano(), 16)
		}
	}
	if !s.boardVersionKnown {
		s.boardVersionKnown = true
		s.boardVersionExists = exists
		s.boardVersion = version
		s.boardVersionGen = 1
	} else if exists != s.boardVersionExists || (exists && !version.Matches(s.boardVersion)) {
		s.boardVersionExists = exists
		s.boardVersion = version
		s.boardVersionGen++
	}
	epoch := s.boardVersionEpoch
	gen := s.boardVersionGen
	s.boardPageMu.Unlock()

	h := sha256.New()
	writePart := func(v string) {
		_, _ = h.Write([]byte(v))
		_, _ = h.Write([]byte{0})
	}
	writePart(epoch)
	writePart(strconv.FormatUint(gen, 10))
	writePart(nodeID.String())
	writePart(userID.String())
	if local {
		writePart("1")
	} else {
		writePart("0")
	}
	if summaryOnly {
		writePart("1")
	} else {
		writePart("0")
	}
	if len(allowed) > 0 {
		ids := make([]string, 0, len(allowed))
		for pid := range allowed {
			ids = append(ids, pid.String())
		}
		slices.Sort(ids)
		for _, id := range ids {
			writePart(id)
		}
	}
	sum := h.Sum(nil)
	return hex.EncodeToString(sum[:16])
}

func compactSummaryPreview(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if s == "" || maxRunes <= 0 {
		return ""
	}
	collapsed := strings.Join(strings.Fields(s), " ")
	runes := []rune(collapsed)
	if len(runes) <= maxRunes {
		return collapsed
	}
	return strings.TrimSpace(string(runes[:maxRunes]))
}

func compactItemForSummary(it assistant.Item) assistant.Item {
	it.Description = compactSummaryPreview(it.Description, summaryPreviewMaxRunes)
	it.Delivery = compactSummaryPreview(it.Delivery, summaryPreviewMaxRunes)
	it.Progress = compactSummaryPreview(it.Progress, summaryPreviewMaxRunes)
	it.FailureReason = compactSummaryPreview(it.FailureReason, summaryPreviewMaxRunes)
	it.ReviewNote = compactSummaryPreview(it.ReviewNote, summaryPreviewMaxRunes)
	it.PreReviewNote = compactSummaryPreview(it.PreReviewNote, summaryPreviewMaxRunes)
	it.OwnerAsk = compactSummaryPreview(it.OwnerAsk, summaryPreviewMaxRunes)
	it.NeedsInput = compactSummaryPreview(it.NeedsInput, summaryPreviewMaxRunes)
	it.AcceptanceCriteria = ""
	it.ReportSections = ""
	// The mobile review queue needs presence, not the late delivery's contents.
	if it.Status == assistant.Done && it.NeedsOwnerReview() {
		it.PendingDelivery = "…"
	} else {
		it.PendingDelivery = ""
	}
	it.PendingStart = ""
	return it
}

func compactTriageForList(items []assistant.TriageItem) []assistant.TriageItem {
	if len(items) == 0 {
		return items
	}
	out := make([]assistant.TriageItem, len(items))
	for i, it := range items {
		compact := assistant.TriageItem{
			ID:       it.ID,
			Key:      it.Key,
			Project:  it.Project,
			SourceID: it.SourceID,
			Ref: protocol.ExternalRef{
				Provider: it.Ref.Provider,
				Kind:     it.Ref.Kind,
				ID:       it.Ref.ID,
				Key:      it.Ref.Key,
			},
			Title:       assistant.TruncateUTF8Bytes(it.Title, 200),
			Status:      it.Status,
			CIState:     it.CIState,
			CardID:      it.CardID,
			FirstSeenAt: it.FirstSeenAt,
			UpdatedAt:   it.UpdatedAt,
			UpdatedSeq:  it.UpdatedSeq,
		}
		compact.Summary = assistant.TruncateUTF8Bytes(it.Summary, 200)
		if link, err := url.Parse(it.Ref.URL); err == nil && (link.Scheme == "http" || link.Scheme == "https") && link.Hostname() != "" && link.User == nil {
			compact.Ref.URL = it.Ref.URL
		}
		out[i] = compact
	}
	return out
}
