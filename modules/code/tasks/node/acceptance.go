package tasksnode

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	sdklogging "github.com/sailry/sailry-harness/sdk/logging"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type acceptanceWorkers struct {
	mu     sync.Mutex
	wg     sync.WaitGroup
	closed bool
	active map[uint64]*acceptanceJob
}

type acceptanceJob struct {
	revision uint64
	version  uint64
	cancel   context.CancelFunc
	stopped  chan struct{}
}

// Wait for the command to leave the checkout before starting rework or
// removing the directory. A later delivery may already own a different job.
func (w *acceptanceWorkers) cancelThrough(item assistant.Item) {
	w.mu.Lock()
	job := w.active[item.ID]
	w.mu.Unlock()
	if job != nil && job.revision <= item.Revision {
		job.cancel()
		<-job.stopped
	}
}

func (w *acceptanceWorkers) stop() {
	w.mu.Lock()
	w.closed = true
	for _, job := range w.active {
		job.cancel()
	}
	w.mu.Unlock()
	w.wg.Wait()
}

type checkedCheckout struct{ dir, branch, commit string }

func deliveryCheckout(ctx context.Context, host native.Host, item assistant.Item) (checkedCheckout, error) {
	var zero checkedCheckout
	if host == nil || item.Project == (protocol.ProjectID{}) || item.ExecutionNode != (protocol.NodeID{}) && item.ExecutionNode != host.LocalNodeID() {
		return zero, errors.New("Delivery checks require a local project checkout.")
	}
	if host.CheckProjectAccess(ctx, item.Project, true) != nil {
		return zero, errors.New("Project access is unavailable for delivery checks.")
	}
	w, err := taskWorkspaceFor(host, item)
	if err != nil {
		return zero, errors.New("Workspace commands unavailable.")
	}
	id := item.Worktree
	if id == (protocol.WorktreeID{}) && !item.ManagedWorktree {
		id, err = w.main(ctx, item.Project)
	}
	if err != nil || id == (protocol.WorktreeID{}) {
		return zero, errors.New("No checkout for this delivery.")
	}
	page, err := w.catalog(ctx)
	if err != nil {
		return zero, errors.New("Cannot read project catalog.")
	}
	var root, path string
	for _, p := range page.Projects {
		if p.ID == item.Project {
			root = p.Path
			break
		}
	}
	for _, tree := range page.Worktrees {
		if tree.ID == id && tree.Project != nil && *tree.Project == item.Project && (!item.ManagedWorktree || !tree.Main) {
			path = tree.Path
			break
		}
	}
	dir, err := native.WorkspaceDirectory(path)
	if err != nil || root == "" || native.VerifyWorktreeMembership(ctx, root, dir) != nil {
		return zero, errors.New("Cannot verify this checkout belongs to the project.")
	}
	status, err := w.inspect(ctx, id)
	if err != nil || !cleanBranch(status) {
		return zero, errors.New("Delivery checks require a clean Git branch.")
	}
	commit := status.CleanBranchCommit(*status.Branch)
	if item.ManagedWorktree && (item.ReviewCommit != commit || item.Branch != *status.Branch) {
		return zero, errors.New("Checkout does not match the submitted commit and branch.")
	}
	return checkedCheckout{dir, *status.Branch, commit}, nil
}

func (s *BoardService) checkAcceptanceCurrent(ctx context.Context, host native.Host, item assistant.Item) error {
	charter, _, err := s.store.ReadProjectSettings(item.Project)
	if err != nil {
		return err
	}
	hash := assistant.AcceptanceRuleHash(charter.AcceptanceCommands)
	if !item.AcceptancePassed(hash) {
		return assistant.ErrAcceptanceRequired
	}
	if hash == "" {
		return nil
	}
	checkout, err := deliveryCheckout(ctx, host, item)
	if err != nil {
		return err
	}
	if checkout.commit != item.Acceptance.Commit {
		return assistant.ErrAcceptanceRequired
	}
	return nil
}

// A read-only report can use checkAcceptanceCurrent without writing. An
// attempted acceptance must also give every client a way to rerun stale checks.
func (s *BoardService) validateAcceptance(ctx context.Context, host native.Host, item assistant.Item) (assistant.Item, error) {
	err := s.checkAcceptanceCurrent(ctx, host, item)
	if err == nil || item.Acceptance.State != "passed" || ctx.Err() != nil {
		return item, err
	}
	updated, delta, saveErr := s.store.InvalidateAcceptance(ctx, item)
	if saveErr != nil {
		return item, saveErr
	}
	notifyCheckTransition(ctx, host, delta)
	return updated, err
}

func notifyCheckTransition(ctx context.Context, host native.Host, delta assistant.InboxTransition) {
	reconcileInboxTransitionNotices(ctx, host, delta, false)
	if pub, ok := host.(native.ProjectTaskWorkPublisher); ok {
		_ = pub.NotifyProjectTaskWorkChanged(ctx)
	}
}

func runDeliveryChecks(ctx context.Context, host native.Host, item assistant.Item, commands string) assistant.AcceptanceResult {
	return executeDeliveryChecks(ctx, host, item, commands, nil)
}

func executeDeliveryChecks(ctx context.Context, host native.Host, item assistant.Item, commands string, current func() bool) assistant.AcceptanceResult {
	result := item.Acceptance
	result.State = "blocked"
	argv, err := assistant.AcceptanceArgv(commands)
	if err != nil || len(argv) == 0 {
		result.Detail = "Review project delivery check settings."
		return result
	}
	before, err := deliveryCheckout(ctx, host, item)
	if err != nil {
		result.Detail = err.Error()
		return result
	}
	result.Commit = before.commit
	for i, args := range argv {
		if ctx.Err() != nil || current != nil && !current() {
			result.Detail = "Delivery changed during checks."
			return result
		}
		if err := runAcceptanceProcess(ctx, before.dir, args); err != nil {
			result.State = "failed"
			result.Detail = fmt.Sprintf("Check %d/%d: %v", i+1, len(argv), err)
			return result
		}
		after, err := deliveryCheckout(ctx, host, item)
		if err != nil || after != before {
			result.Detail = "Checkout changed during delivery checks."
			return result
		}
	}
	result.State = "passed"
	result.Detail = fmt.Sprintf("Passed %d/%d delivery checks.", len(argv), len(argv))
	return result
}

// A wake has a shorter lifetime than a test suite. Reserve the delivery
// synchronously, then continue review only after persisting a current result.
func (s *BoardService) queueAcceptance(ctx context.Context, host native.Host, item assistant.Item, payload ownerPreReviewPayload, retry bool) (assistant.Item, bool, error) {
	charter, _, err := s.store.ReadProjectSettings(item.Project)
	if err != nil {
		return item, false, err
	}
	hash := assistant.AcceptanceRuleHash(charter.AcceptanceCommands)
	if !retry && item.PendingDeliveryCheck() && hash != item.Acceptance.RuleHash {
		result := item.Acceptance
		result.State = "blocked"
		result.Detail = "Delivery checks changed. Review the project settings."
		updated, delta, err := s.store.FinishAcceptance(ctx, item, result)
		if err == nil {
			s.checks.cancelThrough(item)
			s.afterDeliveryCheck(ctx, host, updated, delta, payload)
		}
		return updated, true, err
	}
	if hash == "" || !retry && (item.AcceptancePassed(hash) || item.AcceptanceStopped()) {
		return item, false, nil
	}
	w := &s.checks
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return item, false, context.Canceled
	}
	var previous *acceptanceJob
	if job := w.active[item.ID]; job != nil {
		if item.Revision <= job.revision || (item.Acceptance.State == "running" && item.DeliveryVersion == job.version) {
			return item, true, nil
		}
		previous = job
	}
	running, delta, err := s.store.StartAcceptance(ctx, item, hash)
	if err != nil {
		return item, false, err
	}
	if previous != nil {
		previous.cancel()
	}
	if w.active == nil {
		w.active = make(map[uint64]*acceptanceJob)
	}
	work, cancel := context.WithCancel(context.WithoutCancel(ctx))
	job := &acceptanceJob{revision: running.Revision, version: running.DeliveryVersion, cancel: cancel, stopped: make(chan struct{})}
	w.active[item.ID] = job
	w.wg.Go(func() {
		defer cancel()
		if previous != nil {
			<-previous.stopped
		}
		var result assistant.AcceptanceResult
		if work.Err() == nil {
			notifyCheckTransition(work, host, delta)
			result = executeDeliveryChecks(work, host, running, charter.AcceptanceCommands, func() bool {
				return s.store.AcceptanceCurrent(running)
			})
		}
		close(job.stopped)
		if work.Err() != nil {
			w.release(item.ID, job)
			return
		}
		finish, stop := context.WithTimeout(work, time.Minute)
		defer stop()
		updated, changes, err := s.store.FinishAcceptance(finish, running, result)
		// A concurrent edit invalidates proof. Never leave a spinner on an
		// otherwise identical delivery or apply this result to a new one.
		if work.Err() == nil && errors.Is(err, assistant.ErrRevisionConflict) {
			if latest, found, loadErr := s.store.Item(item.ID); loadErr == nil && found && latest.Acceptance == running.Acceptance && latest.Status == running.Status {
				result.State = "blocked"
				result.Detail = "Task changed during delivery checks. Run the checks again."
				updated, changes, err = s.store.FinishAcceptance(finish, latest, result)
			}
		}
		w.release(item.ID, job)
		if err != nil {
			if work.Err() == nil {
				sdklogging.Warn("tasks", "finish_delivery_check", sdklogging.ErrorDetail(err))
			}
			return
		}
		s.afterDeliveryCheck(finish, host, updated, changes, payload)
	})
	return running, true, nil
}

func (w *acceptanceWorkers) release(id uint64, job *acceptanceJob) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.active[id] == job {
		delete(w.active, id)
	}
}

func (s *BoardService) afterDeliveryCheck(ctx context.Context, host native.Host, updated assistant.Item, delta assistant.InboxTransition, payload ownerPreReviewPayload) {
	notifyCheckTransition(ctx, host, delta)
	if updated.AcceptanceStopped() {
		if updated.BatchID != "" {
			s.maybeTriggerBatchSynthesis(ctx, host, updated)
			return
		}
		s.postSignedTaskDelivery(ctx, updated, protocol.TaskFeedbackDelivered, updated.Acceptance.Detail)
		s.notifyOwnerIMTaskEvent(ctx, updated, protocol.TaskFeedbackDelivered, updated.Acceptance.Detail)
		return
	}
	if _, desk := taskHasDeskOwner(updated); desk {
		if updated.PreReviewStatus == assistant.PreReviewPending {
			if err := s.dispatchPreReview(ctx, host, updated, payload); err != nil {
				s.fallbackFinalizePreReview(ctx, updated, updated.Delivery)
			}
		}
	} else {
		s.postSignedTaskDelivery(ctx, updated, protocol.TaskFeedbackDelivered, updated.Delivery)
		s.notifyOwnerIMTaskEvent(ctx, updated, protocol.TaskFeedbackDelivered, updated.Delivery)
		s.maybePublishDeliveryLeadEvent(ctx, updated)
	}
}
