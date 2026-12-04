package assistantnode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const wakeTopicRoutedRework = "task.routed_rework"
const wakeTopicRoutedStop = "task.routed_stop"

func (s *BoardService) finishCancellation(ctx context.Context, host native.Host, before, item assistant.Item, delta assistant.InboxTransition) assistant.Item {
	s.deliverExecutionStops(ctx)
	reconcileInboxTransitionNotices(ctx, host, delta, false)
	removeNeedsInputSchedulesForItem(ctx, host, item.ID, "")
	closed, err := s.store.DismissOpenInboxForItem(item.ID)
	if err != nil {
		slog.Warn("assistant: close notices for cancelled task", "item", item.ID, "err", err)
	} else {
		resolveInboxNotices(ctx, host, closed...)
	}
	if before.ExecutionNode != (protocol.NodeID{}) && before.ExecutionNode != host.LocalNodeID() {
		if item.BatchID != "" {
			s.maybeTriggerBatchSynthesis(ctx, host, item.BatchID)
		}
		return item
	}
	if before.Assignment != (protocol.SessionID{}) {
		if err := host.StopSession(ctx, before.Assignment); err != nil {
			slog.Warn("assistant: stop cancelled task session", "item", item.ID, "err", err)
		}
	}
	if before.ManagedWorktree && s.cleanupManagedWorktreeBestEffort(ctx, host, before) {
		if fresh, found, err := s.store.Item(item.ID); err == nil && found {
			item = fresh
		}
	}
	if item.BatchID != "" {
		s.maybeTriggerBatchSynthesis(ctx, host, item.BatchID)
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
		slog.Warn("assistant: pending executor stop", "err", err)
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
		if (pendingRoutedRework(item) || item.LocalReworkRevision != 0) && item.Node == s.host.LocalNodeID() {
			_, publishErr := publishTaskRework(ctx, s.host, item)
			err = errors.Join(err, publishErr)
		}
	}
	return err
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
	if found && item.Node == host.LocalNodeID() && item.WorkID == p.Work && item.Status == assistant.InProgress {
		switch {
		case p.LocalRevision != 0 && p.Session == item.Assignment && item.LocalReworkRevision == p.LocalRevision &&
			(item.ExecutionNode == (protocol.NodeID{}) || item.ExecutionNode == item.Node):
			_, err = svc.queueLocalRework(ctx, host, item)
		case p.WorkRevision != 0 && pendingRoutedRework(item) && item.RoutedReworkRevision == p.WorkRevision:
			router, ok := host.(native.ProjectTaskFollowUpHost)
			if !ok {
				return errors.New("executor task follow-up is unavailable")
			}
			_, err = router.SubmitProjectTaskFollowUp(ctx, item.WorkID, p.WorkRevision, taskReworkInstruction(item))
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
	return err != nil && !faultIs(err, protocol.ErrorCodePermissionDenied) && !faultIs(err, protocol.ErrorCodeNotFound) &&
		!faultIs(err, protocol.ErrorCodeConflict) && !faultIs(err, protocol.ErrorCodeRevisionConflict) && !faultIs(err, protocol.ErrorCodeInvalidRequest)
}
