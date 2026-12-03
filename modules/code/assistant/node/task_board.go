package assistantnode

import (
	"context"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type taskBoard struct {
	svc           *BoardService
	leadProject   protocol.ProjectID
	heartbeatTurn bool
	contact       contactIdentity
}

func (b taskBoard) snapshotHeartbeatCursors(store *assistant.Store, project protocol.ProjectID) (uint64, uint64, bool) {
	if !b.heartbeatTurn || store == nil || project == (protocol.ProjectID{}) {
		return 0, 0, false
	}
	rec, inb, err := store.ProjectChangeCursors(project)
	if err != nil {
		return 0, 0, false
	}
	return rec, inb, true
}

func (b taskBoard) syncHeartbeatCursors(store *assistant.Store, project protocol.ProjectID, beforeRec, beforeInb uint64, ok bool) {
	if !ok || store == nil || project == (protocol.ProjectID{}) {
		return
	}
	_ = store.SyncHeartbeatCursorAfterSelfMutation(project, beforeRec, beforeInb)
}

func (b taskBoard) checkScope(project protocol.ProjectID, write bool) error {
	if write && b.contact.groupObserver {
		return permissionDenied("only the designated group participant can act on this message")
	}
	if b.leadProject != (protocol.ProjectID{}) && project != b.leadProject {
		return permissionDenied("task project does not match the project lead scope")
	}
	return nil
}

func (b taskBoard) storeFor(scope native.ProjectTaskBoardScope) *assistant.Store {
	if b.svc != nil && b.svc.store != nil {
		return b.svc.store
	}
	return assistant.NewStore(scope.ProfileDir)
}

func (b taskBoard) emit(ctx context.Context, itemID uint64, kind protocol.TaskFeedbackKind, summary, detail string) {
	if b.svc == nil || itemID == 0 {
		return
	}
	item, ok, err := b.svc.store.Item(itemID)
	if err != nil || !ok {
		return
	}
	b.svc.emitFeedback(ctx, item, kind, summary, detail, false)
}

func (b taskBoard) CheckStart(ctx context.Context, scope native.ProjectTaskBoardScope, task protocol.RequestID) (bool, error) {
	if err := b.checkScope(scope.Project, true); err != nil {
		return false, err
	}
	if !b.contact.empty() {
		var page assistant.ProjectTaskCards
		var err error
		if strings.HasPrefix(b.contact.key, "team:") {
			page, err = b.storeFor(scope).ReadGroupCards(ctx, scope.Node, b.contact.key, map[protocol.ProjectID]string{scope.Project: ""}, protocol.ReadProjectTaskInput{Task: &task})
		} else {
			page, err = b.storeFor(scope).ReadContactCards(ctx, scope.Node, b.contact.key, map[protocol.ProjectID]string{scope.Project: ""}, protocol.ReadProjectTaskInput{Task: &task})
		}
		if err != nil {
			return false, err
		}
		if len(page.Tasks) == 0 {
			return false, permissionDenied("the task is outside this contact's assignments")
		}
		if strings.HasPrefix(b.contact.key, "team:") && !b.contact.isGroupLead {
			card, ok, err := b.storeFor(scope).Item(page.Tasks[0].Item)
			if err != nil {
				return false, err
			}
			if !ok || !b.contact.ownsTask(card) {
				return false, permissionDenied("the task is outside this contact's assignments")
			}
		}
	}
	return b.storeFor(scope).CheckProjectTaskStart(ctx, scope.Node, scope.Project, task)
}

func (b taskBoard) CheckCardStart(ctx context.Context, scope native.ProjectTaskBoardScope, item, revision uint64, task *protocol.RequestID) (protocol.RequestID, error) {
	if err := b.checkScope(scope.Project, true); err != nil {
		return protocol.RequestID{}, err
	}
	if !b.contact.empty() {
		card, ok, err := b.storeFor(scope).Item(item)
		if err != nil {
			return protocol.RequestID{}, err
		}
		if !ok || card.Node != scope.Node || card.Project != scope.Project || !b.contact.ownsTask(card) {
			return protocol.RequestID{}, permissionDenied("the task is outside this contact's assignments")
		}
	}
	return b.storeFor(scope).CheckProjectTaskCardStart(ctx, scope.Node, scope.Project, item, revision, task)
}

func (b taskBoard) GuardCardStart(ctx context.Context, scope native.ProjectTaskBoardScope, item uint64) (context.Context, func(), error) {
	return b.storeFor(scope).GuardTask(ctx, item)
}

func (b taskBoard) BindCardStart(ctx context.Context, scope native.ProjectTaskBoardScope, item, revision uint64, work protocol.ProjectTaskWork) (bool, error) {
	if err := b.checkScope(scope.Project, true); err != nil {
		return false, err
	}
	store := b.storeFor(scope)
	beforeRec, beforeInb, track := b.snapshotHeartbeatCursors(store, scope.Project)
	changed, err := store.BindProjectTaskCardStart(ctx, scope.Node, scope.Project, item, revision, work)
	if err != nil {
		return false, err
	}
	if !changed {
		return false, nil
	}
	b.syncHeartbeatCursors(store, scope.Project, beforeRec, beforeInb, track)
	b.emit(ctx, item, protocol.TaskFeedbackStarted, "Execution started", "")
	return true, nil
}

func (b taskBoard) RecordStartedWork(ctx context.Context, scope native.ProjectTaskBoardScope, work protocol.ProjectTaskWork) (bool, error) {
	_, changed, err := b.RecordStartedWorkItem(ctx, scope, work)
	return changed, err
}

func (b taskBoard) RecordStartedWorkItem(ctx context.Context, scope native.ProjectTaskBoardScope, work protocol.ProjectTaskWork) (uint64, bool, error) {
	if err := b.checkScope(scope.Project, true); err != nil {
		return 0, false, err
	}
	if work.Project != scope.Project {
		return 0, false, permissionDenied("task belongs to a different project")
	}
	var (
		item   assistant.Item
		effect assistant.NodeWorkEffect
		err    error
	)
	if b.contact.isGroupLead && b.contact.speaker != "" {
		_, item, effect, err = b.storeFor(scope).ImportNodeWorkDetailedWithOwner(scope.Node, work, b.contact.speaker)
	} else {
		_, item, effect, err = b.storeFor(scope).ImportNodeWorkDetailed(scope.Node, work)
	}
	if err != nil {
		return 0, false, err
	}
	if effect.Started {
		b.emit(ctx, item.ID, protocol.TaskFeedbackStarted, "Execution started", "")
	}
	return item.ID, effect.Changed, nil
}

func (b taskBoard) CreateTodo(ctx context.Context, scope native.ProjectTaskBoardScope, input protocol.CreateProjectTodoInput) (any, error) {
	if err := b.checkScope(scope.Project, true); err != nil {
		return nil, err
	}
	input.Project = scope.Project
	store := b.storeFor(scope)
	beforeRec, beforeInb, track := b.snapshotHeartbeatCursors(store, scope.Project)
	sourceGroup := ""
	if strings.HasPrefix(b.contact.key, "team:") {
		sourceGroup = b.contact.key
	}
	card, err := store.CreateProjectTaskCardWithSourceGroup(ctx, scope.Node, input, sourceGroup)
	if err != nil {
		return nil, err
	}
	b.syncHeartbeatCursors(store, scope.Project, beforeRec, beforeInb, track)
	if card.Owner != "" {
		b.emit(ctx, card.Item, protocol.TaskFeedbackAssigned, "Assigned", "")
	}
	return card, nil
}

func (b taskBoard) AssignOwner(ctx context.Context, scope native.ProjectTaskBoardScope, input protocol.AssignProjectTaskOwnerInput) (any, error) {
	if err := b.checkScope(scope.Project, true); err != nil {
		return nil, err
	}
	input.Project = scope.Project
	store := b.storeFor(scope)
	beforeRec, beforeInb, track := b.snapshotHeartbeatCursors(store, scope.Project)
	card, err := store.AssignProjectTaskOwner(ctx, scope.Node, input)
	if err != nil {
		return nil, err
	}
	b.syncHeartbeatCursors(store, scope.Project, beforeRec, beforeInb, track)
	if card.Owner != "" && card.Revision != input.Revision {
		b.emit(ctx, card.Item, protocol.TaskFeedbackAssigned, "Owner updated", "")
	}
	return card, nil
}

func (b taskBoard) ReadProject(ctx context.Context, scope native.ProjectTaskBoardScope, input protocol.ReadProjectTaskInput) (any, error) {
	if err := b.checkScope(scope.Project, false); err != nil {
		return nil, err
	}
	input.Project = &scope.Project
	page, err := b.storeFor(scope).ReadProjectTaskCards(ctx, scope.Node, input)
	if err != nil {
		return nil, err
	}
	if b.svc != nil && b.svc.host != nil {
		enrichTaskCardsRuntime(ctx, b.svc.host, page.Tasks)
	}
	autonomy := assistant.AutonomyPropose
	if charter, ok, err := b.storeFor(scope).ReadCharter(scope.Project); err != nil {
		return nil, err
	} else if ok {
		autonomy = charter.Autonomy
	}
	return struct {
		assistant.ProjectTaskCards
		Autonomy assistant.Autonomy              `json:"autonomy"`
		Teams    []native.ProjectTaskOwnerChoice `json:"teams"`
		Roles    []native.ProjectTaskOwnerChoice `json:"roles"`
		Human    bool                            `json:"human"`
	}{page, autonomy, scope.Teams, scope.Roles, true}, nil
}

// directProjectTasks reports whether legacy Sailry conversations dispatch
// project work without a per-call prompt (unconfigured or explicit AutonomyAct).
func (s *BoardService) directProjectTasks(project protocol.ProjectID) (bool, error) {
	c, ok, err := s.store.ReadCharter(project)
	return err == nil && (!ok || c.Autonomy == assistant.AutonomyAct), err
}
