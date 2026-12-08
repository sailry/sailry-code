package tasksnode

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	sdklogging "github.com/sailry/sailry-harness/sdk/logging"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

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
