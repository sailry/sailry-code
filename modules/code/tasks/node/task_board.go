package tasksnode

import (
	"context"
	"slices"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type taskBoard struct {
	svc            *BoardService
	leadProject    protocol.ProjectID
	leadContact    string
	contact        contactIdentity
	sourceDispatch *sourceDispatch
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
	// Board tools hold the publication lock. Only external feedback is safe here.
	b.svc.emitChannelFeedback(ctx, item, kind, summary, detail)
}

func (b taskBoard) AfterProjectTaskBoardWrite(ctx context.Context, result any, previousRevision uint64) {
	card, ok := result.(assistant.ProjectTaskCard)
	if !ok || b.svc == nil || card.Owner == "" || card.Revision == previousRevision {
		return
	}
	item, found, err := b.svc.store.Item(card.Item)
	if err != nil || !found || item.Owner != card.Owner || item.Project != card.Project {
		return
	}
	summary := "Assigned"
	if previousRevision != 0 {
		summary = "Owner updated"
	}
	b.svc.postAssignment(ctx, item, summary)
}

func (s *BoardService) postAssignment(ctx context.Context, item assistant.Item, summary string) {
	if _, owned := item.HasDeskOwner(); owned {
		s.postSignedTaskDelivery(ctx, item, protocol.TaskFeedbackAssigned, summary)
	}
}

func (b taskBoard) readCards(ctx context.Context, scope native.ProjectTaskBoardScope, input protocol.ReadProjectTaskInput) (assistant.ProjectTaskCards, error) {
	input.Project = &scope.Project
	store := b.storeFor(scope)
	if b.contact.empty() {
		page, err := store.ReadProjectTaskCards(ctx, scope.Node, input)
		if err != nil || b.leadProject == (protocol.ProjectID{}) || !slices.ContainsFunc(page.Tasks, func(t assistant.ProjectTaskCard) bool { return t.Status == assistant.Todo }) {
			return page, err
		}
		inbox, err := store.ListInbox(scope.Project, true)
		if err != nil {
			return assistant.ProjectTaskCards{}, err
		}
		managed := map[uint64]bool{}
		for _, m := range inbox {
			if m.SourceStart() {
				managed[m.Item] = true
			}
		}
		page.Tasks = slices.DeleteFunc(page.Tasks, func(t assistant.ProjectTaskCard) bool { return t.Status == assistant.Todo && managed[t.Item] })
		return page, nil
	}
	return b.contact.readCards(ctx, store, scope.Node, map[protocol.ProjectID]string{scope.Project: ""}, input)
}

func (b taskBoard) CheckStart(ctx context.Context, scope native.ProjectTaskBoardScope, task protocol.RequestID) (bool, error) {
	if err := b.checkScope(scope.Project, true); err != nil {
		return false, err
	}
	if !b.contact.empty() {
		page, err := b.readCards(ctx, scope, protocol.ReadProjectTaskInput{Task: &task})
		if err != nil {
			return false, err
		}
		if len(page.Tasks) == 0 {
			return false, permissionDenied("the task is outside this contact's assignments")
		}
		if strings.HasPrefix(b.contact.key, "team:") && !b.contact.isGroupLead {
			if err := b.checkContactCard(scope, page.Tasks[0].Item); err != nil {
				return false, err
			}
		}
	}
	return b.storeFor(scope).CheckProjectTaskStart(ctx, scope.Node, scope.Project, task)
}

func (b taskBoard) checkContactCard(scope native.ProjectTaskBoardScope, item uint64) error {
	if b.contact.empty() && b.leadProject == (protocol.ProjectID{}) {
		return nil
	}
	card, ok, err := b.storeFor(scope).Item(item)
	if err != nil {
		return err
	}
	if b.leadProject != (protocol.ProjectID{}) && card.Status == assistant.Todo {
		// Queuing a handoff resolves the prompt before the Bot starts the card.
		if exists, _, err := b.storeFor(scope).HasInboxKey(assistant.SourceStartKey(item)); err != nil {
			return err
		} else if exists {
			return permissionDenied("this Inbox task belongs to its assigned contact")
		}
	}
	if b.contact.empty() {
		return nil
	}
	if !ok || card.Node != scope.Node || card.Project != scope.Project || !b.contact.ownsTask(card) {
		return permissionDenied("the task is outside this contact's assignments")
	}
	return nil
}

func (b taskBoard) CheckCardStart(ctx context.Context, scope native.ProjectTaskBoardScope, item, revision uint64, task *protocol.RequestID) (protocol.RequestID, error) {
	if err := b.checkScope(scope.Project, true); err != nil {
		return protocol.RequestID{}, err
	}
	if err := b.checkContactCard(scope, item); err != nil {
		return protocol.RequestID{}, err
	}
	if d := b.sourceDispatch; d != nil {
		if scope.Project != d.project || item != d.item || revision != d.revision || task != nil {
			return protocol.RequestID{}, permissionDenied("source dispatch does not match the selected card")
		}
		if err := d.check(b.svc, b.contact.key); err != nil {
			return protocol.RequestID{}, err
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
	changed, err := store.BindProjectTaskCardStart(ctx, scope.Node, scope.Project, item, revision, work)
	if err != nil {
		return false, err
	}
	if !changed {
		return false, nil
	}
	b.emit(ctx, item, protocol.TaskFeedbackStarted, "Execution started", "")
	return true, nil
}

func (b taskBoard) RecordStartedWork(ctx context.Context, scope native.ProjectTaskBoardScope, work protocol.ProjectTaskWork) (bool, error) {
	_, changed, err := b.RecordStartedWorkItem(ctx, scope, work)
	return changed, err
}

func (b taskBoard) sourceGroup() string {
	for _, key := range []string{b.contact.key, b.leadContact} {
		if strings.HasPrefix(key, "team:") {
			return key
		}
	}
	return ""
}

func (b taskBoard) RecordStartedWorkItem(ctx context.Context, scope native.ProjectTaskBoardScope, work protocol.ProjectTaskWork) (uint64, bool, error) {
	if err := b.checkScope(scope.Project, true); err != nil {
		return 0, false, err
	}
	if work.Project != scope.Project {
		return 0, false, permissionDenied("task belongs to a different project")
	}
	owner := ""
	if b.contact.isGroupLead {
		owner = b.contact.speaker
	}
	_, item, effect, err := b.storeFor(scope).ImportDeskWork(scope.Node, work, owner, b.sourceGroup())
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
	card, err := store.CreateProjectTaskCardWithSourceGroup(ctx, scope.Node, input, b.sourceGroup())
	if err != nil {
		return nil, err
	}
	if card.Owner != "" {
		b.emit(ctx, card.Item, protocol.TaskFeedbackAssigned, "Assigned", "")
	}
	return card, nil
}

func (b taskBoard) AssignOwner(ctx context.Context, scope native.ProjectTaskBoardScope, input protocol.AssignProjectTaskOwnerInput) (any, error) {
	if err := b.checkScope(scope.Project, true); err != nil {
		return nil, err
	}
	if err := b.checkContactCard(scope, input.Item); err != nil {
		return nil, err
	}
	input.Project = scope.Project
	store := b.storeFor(scope)
	card, err := store.AssignProjectTaskOwner(ctx, scope.Node, input)
	if err != nil {
		return nil, err
	}
	if card.Owner != "" && card.Revision != input.Revision {
		b.emit(ctx, card.Item, protocol.TaskFeedbackAssigned, "Owner updated", "")
	}
	return card, nil
}

func (b taskBoard) ReadProject(ctx context.Context, scope native.ProjectTaskBoardScope, input protocol.ReadProjectTaskInput) (any, error) {
	if err := b.checkScope(scope.Project, false); err != nil {
		return nil, err
	}
	page, err := b.readCards(ctx, scope, input)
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
