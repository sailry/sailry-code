package tasksnode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	sdklogging "github.com/sailry/sailry-harness/sdk/logging"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const wakeTopicRoutedRework = "task.routed_rework"
const wakeTopicRoutedStop = "task.routed_stop"
const routedRefusalPrefix = "Remote rework refused: "

func (s *BoardService) finishCancellation(ctx context.Context, host native.Host, before, item assistant.Item, delta assistant.InboxTransition) assistant.Item {
	s.checks.cancelThrough(before)
	s.deliverExecutionStops(ctx)
	reconcileInboxTransitionNotices(ctx, host, delta, false)
	removeNeedsInputSchedulesForItem(ctx, host, item.ID, "")
	removeReworkSchedulesForItem(ctx, host, item)
	closed, err := s.store.DismissOpenInboxForItem(item.ID)
	if err != nil {
		sdklogging.Warn("tasks", "close_cancelled_notices", sdklogging.ErrorDetail(err))
	} else {
		resolveInboxNotices(ctx, host, closed...)
	}
	if before.ExecutionNode != (protocol.NodeID{}) && before.ExecutionNode != host.LocalNodeID() {
		if item.BatchID != "" {
			s.maybeTriggerBatchSynthesis(ctx, host, item)
		}
		return item
	}
	if before.Assignment != (protocol.SessionID{}) {
		if err := host.StopSession(ctx, before.Assignment); err != nil {
			sdklogging.Warn("tasks", "stop_cancelled_session", sdklogging.ErrorDetail(err))
		}
	}
	if before.ManagedWorktree && s.cleanupManagedWorktreeBestEffort(ctx, host, before) {
		if fresh, found, err := s.store.Item(item.ID); err == nil && found {
			item = fresh
		}
	}
	if item.BatchID != "" {
		s.maybeTriggerBatchSynthesis(ctx, host, item)
	}
	return item
}

// The board change is already durable. If the controller store is temporarily
// busy, a wake retries its handoff while the desktop stays open.
func (s *BoardService) deliverExecutionStops(ctx context.Context) {
	if err := s.forwardExecutionStops(ctx); err != nil {
		pending, readErr := s.store.PendingExecutionStops()
		err = errors.Join(err, readErr)
		for _, stop := range pending {
			_, wakeErr := s.host.PublishWake(ctx, wakeTopicRoutedStop, json.RawMessage(`{}`), "stop:"+stop.Work.String()+":"+stop.Session.String())
			err = errors.Join(err, wakeErr)
		}
		sdklogging.Warn("tasks", "pending_executor_stop", sdklogging.ErrorDetail(err))
	}
}

func (s *BoardService) forwardExecutionStops(ctx context.Context) error {
	pending, err := s.store.PendingExecutionStops()
	if err != nil || len(pending) == 0 {
		return err
	}
	router, ok := s.host.(native.ProjectTaskStopHost)
	if !ok {
		return errors.New("executor task cancellation is unavailable")
	}
	for _, stop := range pending {
		if e := router.QueueProjectTaskStop(ctx, stop.Work, stop.Session); e != nil {
			err = errors.Join(err, e)
			continue
		}
		err = errors.Join(err, s.store.AcknowledgeExecutionStop(stop))
	}
	return err
}

type taskReworkWake struct {
	Item          uint64             `json:"item"`
	Work          protocol.RequestID `json:"work,omitzero"`
	WorkRevision  uint64             `json:"work_revision,omitempty"`
	LocalRevision uint64             `json:"local_revision,omitempty"`
	Session       protocol.SessionID `json:"session,omitzero"`
}

func (p taskReworkWake) scheduleKey() string {
	if p.LocalRevision != 0 {
		return fmt.Sprintf("rework/local/%d/%d", p.Item, p.LocalRevision)
	}
	return fmt.Sprintf("rework/%s/%d", p.Work, p.WorkRevision)
}

func removeReworkSchedulesForItem(ctx context.Context, host native.Host, item assistant.Item) {
	if host == nil || item.ID == 0 {
		return
	}
	prefixes := []string{fmt.Sprintf("rework/local/%d/", item.ID)}
	if item.WorkID != (protocol.RequestID{}) {
		prefixes = append(prefixes, fmt.Sprintf("rework/%s/", item.WorkID))
	}
	for _, prefix := range prefixes {
		schedules, err := host.ListWakeSchedules(ctx, prefix)
		if err != nil {
			sdklogging.Warn("tasks", "list_rework_schedules", sdklogging.ErrorDetail(err))
			continue
		}
		for _, s := range schedules {
			if err := host.RemoveWakeSchedule(ctx, s.Key, s.Revision); err != nil && !faultIs(err, protocol.ErrorCodeNotFound) {
				sdklogging.Warn("tasks", "remove_rework_schedule", sdklogging.ErrorDetail(err))
			}
		}
	}
}

func pendingRoutedRework(item assistant.Item) bool {
	return item.Status == assistant.InProgress &&
		item.RoutedReworkRevision != 0 && item.WorkRevision == item.RoutedReworkRevision
}

func publishTaskRework(ctx context.Context, host native.Host, item assistant.Item) (protocol.EventID, error) {
	p := taskReworkWake{Item: item.ID, Work: item.WorkID, WorkRevision: item.RoutedReworkRevision}
	if item.LocalReworkRevision != 0 {
		p.LocalRevision, p.Session = item.LocalReworkRevision, item.Assignment
	}
	payload, err := json.Marshal(p)
	if err != nil {
		return protocol.EventID{}, err
	}
	return host.PublishWake(ctx, wakeTopicRoutedRework, payload, strings.ReplaceAll(p.scheduleKey(), "/", ":"))
}

// A desktop may stop after saving the owner's decision and before publishing
// its wake. Replaying the same delivery revision keeps the executor turn unique.
func (s *BoardService) restoreRoutedRework(ctx context.Context) error {
	items, err := s.store.List()
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.Node == s.host.LocalNodeID() && routedRefused(item) {
			err = errors.Join(err, s.reconcileRoutedRefusal(ctx, item))
		}
		if (pendingRoutedRework(item) || item.LocalReworkRevision != 0) && item.Node == s.host.LocalNodeID() {
			_, publishErr := publishTaskRework(ctx, s.host, item)
			err = errors.Join(err, publishErr)
		}
	}
	return err
}

func routedRefused(item assistant.Item) bool {
	return item.Status == assistant.Failed && item.ExecutionNode != (protocol.NodeID{}) && item.ExecutionNode != item.Node && item.WorkID != (protocol.RequestID{}) && item.WorkRevision != 0 && item.RoutedReworkRevision == 0 && strings.HasPrefix(item.FailureReason, routedRefusalPrefix)
}

// The durable failure survives a crash between settling the marker and notifying.
// Every destination uses a stable work/revision key; never reopen a dismissed notice.
func (s *BoardService) reconcileRoutedRefusal(ctx context.Context, item assistant.Item) error {
	key := (taskReworkWake{Work: item.WorkID, WorkRevision: item.WorkRevision}).scheduleKey()
	alert, _, _, err := s.store.UpsertTaskBlockedInbox(item.Project, item.ID, item.WorkRevision, protocol.SessionID{}, fmt.Sprintf("#T-%d: Remote rework refused", item.ID), item.FailureReason, item.UpdatedAt)
	if err != nil || alert.State != assistant.InboxOpen {
		return err
	}
	publishInboxNotice(ctx, s.host, alert)
	s.postSignedTaskAlert(ctx, item, key, item.FailureReason)
	s.notifyOwnerIMTaskAlert(ctx, item, key, "Remote rework refused", item.FailureReason)
	return nil
}

func isolatedRoutedReworkUnavailable() error {
	return permissionDenied("the executor route cannot isolate a task follow-up from conversation guidance; the input was not queued")
}

// The probe carries no correction. The isolated protocol releases the body
// only after both peers reauthorize this delivery at execution time.
type isolatedProjectTaskFollowUpHost interface {
	CheckProjectTaskFollowUp(context.Context, protocol.RequestID, uint64) error
	SubmitIsolatedProjectTaskFollowUp(context.Context, protocol.RequestID, uint64, string) (protocol.TurnID, error)
}

// ProjectTaskFollowUpPermission is called on the controller for preflight,
// admission, and executor pull. The peer cannot nominate a card or an owner.
func (module) ProjectTaskFollowUpPermission(ctx context.Context, host native.Host, work protocol.RequestID, rev uint64, session protocol.SessionID) (protocol.Permission, error) {
	if host == nil {
		return "", permissionDenied("routed task authority is unavailable")
	}
	svc, ok := boardServiceFor(host)
	if !ok || svc == nil || svc.store == nil || work == (protocol.RequestID{}) || rev == 0 || session == (protocol.SessionID{}) {
		return "", permissionDenied("routed task authority is unavailable")
	}
	items, err := svc.store.List()
	if err != nil {
		return "", err
	}
	var match assistant.Item
	for _, it := range items {
		if it.Node != host.LocalNodeID() || it.WorkID != work {
			continue
		}
		if match.ID != 0 {
			return "", permissionDenied("ambiguous routed task")
		}
		match = it
	}
	// A route-state update can advance WorkRevision while the original
	// delivery still owns the pending correction. A new report clears it.
	review := match.Status == assistant.InReview && match.WorkRevision == rev && match.RoutedReworkRevision == 0
	pending := match.Status == assistant.InProgress && match.RoutedReworkRevision == rev && match.WorkRevision >= rev
	if match.ID == 0 || match.Assignment != session || match.ExecutionNode == (protocol.NodeID{}) || match.ExecutionNode == match.Node || (!review && !pending) || match.WorkDeliveryTurn == (protocol.TurnID{}) {
		return "", permissionDenied("no current routed delivery matches this correction")
	}
	records, err := svc.store.History(match.ID)
	if err != nil {
		return "", err
	}
	for _, r := range records {
		if r.Kind != assistant.RecordNodeWork || r.WorkID != work || r.WorkRevision != rev || r.WorkState != protocol.ProjectTaskWorkSubmitted || r.Assignment != session || r.Owner == "" || r.Owner != match.Owner {
			continue
		}
		delivery := r.ReportTurn
		if delivery == (protocol.TurnID{}) {
			delivery = match.WorkTurn
		}
		if delivery != match.WorkDeliveryTurn {
			break
		}
		for _, later := range records {
			if later.Revision > r.Revision && later.Kind == assistant.RecordReassigned {
				return "", permissionDenied("the submitted task's owner claim was replaced")
			}
		}
		perm, err := svc.boundTaskPermission(ctx, host, match)
		if err != nil {
			return "", err
		}
		current, found, err := svc.store.Item(match.ID)
		if err != nil {
			return "", err
		}
		if perm != "" && found && current.Revision == match.Revision {
			return perm, nil
		}
		break
	}
	return "", permissionDenied("the submitted delivery or its task authority is no longer available")
}

func checkRoutedRework(ctx context.Context, host native.Host, item assistant.Item, rev uint64) error {
	route, ok := host.(isolatedProjectTaskFollowUpHost)
	if !ok {
		return isolatedRoutedReworkUnavailable()
	}
	if _, err := (module{}).ProjectTaskFollowUpPermission(ctx, host, item.WorkID, rev, item.Assignment); err != nil {
		return err
	}
	return route.CheckProjectTaskFollowUp(ctx, item.WorkID, rev)
}

func handleRoutedReworkWake(ctx context.Context, host native.Host, event native.WakeEvent) error {
	var p taskReworkWake
	if err := json.Unmarshal(event.Payload, &p); err != nil || p.Item == 0 || p.WorkRevision == 0 && p.LocalRevision == 0 {
		return nil
	}
	svc, ok := boardServiceFor(host)
	if !ok || svc.store == nil {
		return errors.New("task store is unavailable")
	}
	item, found, err := svc.store.Item(p.Item)
	if err != nil {
		return err
	}
	if found && item.Node == host.LocalNodeID() && item.WorkID == p.Work && p.LocalRevision == 0 && p.WorkRevision == item.WorkRevision && routedRefused(item) {
		if err := svc.reconcileRoutedRefusal(ctx, item); err != nil {
			return err
		}
	}
	if found && item.Node == host.LocalNodeID() && item.WorkID == p.Work && item.Status == assistant.InProgress {
		switch {
		case p.LocalRevision != 0 && p.Session == item.Assignment && item.LocalReworkRevision == p.LocalRevision &&
			(item.ExecutionNode == (protocol.NodeID{}) || item.ExecutionNode == item.Node):
			_, err = svc.queueLocalRework(ctx, host, item)
		case p.LocalRevision == 0 && p.WorkRevision != 0 && item.ExecutionNode != (protocol.NodeID{}) && item.ExecutionNode != item.Node && pendingRoutedRework(item) && item.RoutedReworkRevision == p.WorkRevision:
			if err = checkRoutedRework(ctx, host, item, p.WorkRevision); err == nil {
				var admitted protocol.TurnID
				admitted, err = host.(isolatedProjectTaskFollowUpHost).SubmitIsolatedProjectTaskFollowUp(ctx, item.WorkID, p.WorkRevision, taskReworkInstruction(item))
				if err == nil && admitted == (protocol.TurnID{}) {
					err = invalidCall("executor returned no queued turn")
				}
			}
			if err != nil && !reworkRetryable(err) {
				delta, saveErr := svc.store.FinishRoutedRework(item.ID, item.WorkID, p.WorkRevision, routedRefusalPrefix+err.Error())
				if saveErr != nil {
					return saveErr
				}
				reconcileInboxTransitionNotices(ctx, host, delta, false)
				if failed, found, e := svc.store.Item(item.ID); e != nil {
					return e
				} else if found && routedRefused(failed) && failed.WorkRevision == p.WorkRevision && failed.WorkID == p.Work {
					if e = svc.reconcileRoutedRefusal(ctx, failed); e != nil {
						return e
					}
				}
				err = nil
			}
		}
	}
	retry := reworkRetryable(err)
	if !retry && event.Schedule == nil {
		return err
	}
	// Native wake jobs have a bounded retry count. Use a coalescing schedule
	// while disconnected so returning hours later still delivers the decision.
	key := p.scheduleKey()
	scheduleErr := reconcileSingleSchedule(ctx, host, key, func(rev uint64) (native.WakeSchedule, bool) {
		return native.WakeSchedule{Key: key, Revision: rev, Enabled: true, Topic: event.Topic, Payload: event.Payload,
			Timing: everyDispatchTiming(1, nowOrWall(host)), Missed: native.WakeMissedCoalesce}, retry
	})
	if retry {
		return scheduleErr
	}
	return errors.Join(err, scheduleErr)
}

func reworkRetryable(err error) bool {
	return err != nil && !faultIs(err, protocol.ErrorCodeExpired) && !faultIs(err, protocol.ErrorCodeNotConfigured) && !faultIs(err, protocol.ErrorCodePermissionDenied) && !faultIs(err, protocol.ErrorCodeNotFound) &&
		!faultIs(err, protocol.ErrorCodeConflict) && !faultIs(err, protocol.ErrorCodeRevisionConflict) && !faultIs(err, protocol.ErrorCodeInvalidRequest)
}
