package assistant

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

var errProjectTaskUnavailable = &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "task is not in the selected project on this Node"}

type projectTaskScope struct {
	node    protocol.NodeID
	project protocol.ProjectID
}

func (s projectTaskScope) valid() bool {
	return s.node != (protocol.NodeID{}) && s.project != (protocol.ProjectID{})
}

func (s projectTaskScope) matches(item Item) bool {
	return s.node == item.Node && s.project == item.Project
}

// ProjectTaskCard is the bounded board view available to the Bot. Item and
// revision identify a board edit; Work identifies an independent dispatch.
// Never expose a prepared start or its private execution payload here.
type ProjectTaskCard struct {
	Item               uint64             `json:"item"`
	Revision           uint64             `json:"revision"`
	Project            protocol.ProjectID `json:"project"`
	Title              string             `json:"title"`
	Message            string             `json:"message,omitempty"`
	AcceptanceCriteria string             `json:"acceptance_criteria,omitempty"`
	Owner              string             `json:"owner,omitempty"`
	Status             Status             `json:"status"`
	Work               protocol.RequestID `json:"work_id,omitzero"`
	Executor           string             `json:"work_executor,omitempty"`
}

func taskCard(item Item) ProjectTaskCard {
	return ProjectTaskCard{
		Item: item.ID, Revision: item.Revision, Project: item.Project, Title: item.Title,
		Message: item.Description, AcceptanceCriteria: item.AcceptanceCriteria, Owner: item.Owner,
		Status: item.Status, Work: item.WorkID, Executor: item.WorkExecutor,
	}
}

type ProjectTaskCards struct {
	Tasks      []ProjectTaskCard `json:"tasks"`
	NextBefore *string           `json:"next_before,omitempty"`
}

// CreateProjectTaskCard records a task on the Bot's authorized local board. A
// stable work ID lets a later, separately approved dispatch reuse this card.
func (s *Store) CreateProjectTaskCard(ctx context.Context, node protocol.NodeID, input protocol.CreateProjectTodoInput) (ProjectTaskCard, error) {
	if err := ctx.Err(); err != nil {
		return ProjectTaskCard{}, err
	}
	if !(projectTaskScope{node, input.Project}).valid() || strings.TrimSpace(input.Title) == "" || strings.TrimSpace(input.Message) == "" {
		return ProjectTaskCard{}, invalidTaskBoard("a project, title and task brief are required")
	}
	owner, err := projectTaskOwner(input.OwnerSelection())
	if err != nil {
		return ProjectTaskCard{}, err
	}
	item, err := s.create(ctx, Draft{Node: node, Project: input.Project, Title: input.Title, Description: input.Message,
		AcceptanceCriteria: input.AcceptanceCriteria, Owner: owner}, protocol.NewRequestID())
	return taskCard(item), err
}

// AssignProjectTaskOwner uses the same owner-only transition as the board. The
// project and revision are checked in the same locked update as the change.
func (s *Store) AssignProjectTaskOwner(ctx context.Context, node protocol.NodeID, input protocol.AssignProjectTaskOwnerInput) (ProjectTaskCard, error) {
	if err := ctx.Err(); err != nil {
		return ProjectTaskCard{}, err
	}
	scope := projectTaskScope{node, input.Project}
	if !scope.valid() || input.Item == 0 || input.Revision == 0 {
		return ProjectTaskCard{}, invalidTaskBoard("a project, item and current revision are required")
	}
	owner, err := projectTaskOwner(input.OwnerSelection())
	if err != nil {
		return ProjectTaskCard{}, err
	}
	if owner == "" {
		return ProjectTaskCard{}, invalidTaskBoard("select a team, role or human owner")
	}
	item, err := s.reassign(ctx, input.Item, input.Revision, owner, &scope)
	if errors.Is(err, ErrRevisionConflict) {
		return ProjectTaskCard{}, &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "task changed; read it again before reassigning its owner"}
	}
	return taskCard(item), err
}

// ReadProjectTaskCards lists only cards belonging to the authorized Node and
// project. A task's board ID and revision come from this read, not its title.
func (s *Store) ReadProjectTaskCards(ctx context.Context, node protocol.NodeID, input protocol.ReadProjectTaskInput) (ProjectTaskCards, error) {
	page := ProjectTaskCards{Tasks: []ProjectTaskCard{}}
	if err := ctx.Err(); err != nil {
		return page, err
	}
	if input.Project == nil || !(projectTaskScope{node, *input.Project}).valid() {
		return page, invalidTaskBoard("a project is required")
	}
	scope := projectTaskScope{node, *input.Project}
	items, err := s.List()
	if err != nil {
		return page, err
	}
	if input.Item != nil {
		id := *input.Item
		if id == 0 || id > uint64(len(items)) || !scope.matches(items[id-1]) {
			return page, errProjectTaskUnavailable
		}
		page.Tasks = append(page.Tasks, taskCard(items[id-1]))
		return page, nil
	}
	limit, upper := 20, uint64(len(items))
	if input.Limit != nil {
		limit = int(*input.Limit)
		if limit < 1 || limit > 50 {
			return page, invalidTaskBoard("invalid project task list limit")
		}
	}
	if input.Before != nil {
		before, err := strconv.ParseUint(*input.Before, 10, 64)
		if err != nil || before == 0 || strconv.FormatUint(before, 10) != *input.Before {
			return page, invalidTaskBoard("invalid project task list cursor")
		}
		upper = min(upper, before-1)
	}
	for id := upper; id > 0; id-- {
		item := items[id-1]
		if scope.matches(item) {
			if len(page.Tasks) == limit {
				cursor := strconv.FormatUint(page.Tasks[len(page.Tasks)-1].Item, 10)
				page.NextBefore = &cursor
				break
			}
			card := taskCard(item)
			card.Message, card.AcceptanceCriteria = "", ""
			page.Tasks = append(page.Tasks, card)
		}
	}
	return page, nil
}

func (data *storeData) hasCreatedWorkID(item Item) bool {
	for _, record := range data.Records {
		if record.ItemID == item.ID && record.Kind == RecordCreated {
			return record.WorkID == item.WorkID
		}
	}
	return false
}

// CheckProjectTaskStart makes the stored project authoritative for a known
// work ID. Unknown IDs may still identify legacy Node execution records.
func (s *Store) CheckProjectTaskStart(ctx context.Context, node protocol.NodeID, project protocol.ProjectID, task protocol.RequestID) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	storeMu.Lock()
	defer storeMu.Unlock()
	data, err := s.load()
	if err != nil {
		return false, err
	}
	id := data.workIDs[nodeWorkKey{node, task}]
	if id == 0 {
		return false, nil
	}
	item := data.Items[id-1]
	if item.Project == (protocol.ProjectID{}) && item.WorkRevision != 0 {
		return false, nil // The legacy Node todo can choose its first project.
	}
	if item.Project != project {
		return false, errProjectTaskUnavailable
	}
	if item.PendingStart != "" {
		return false, &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "task has a pending start; inspect that start instead"}
	}
	if item.Assignment == (protocol.SessionID{}) && item.Status != Todo && item.Status != InProgress {
		return false, &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "task is no longer available to start"}
	}
	return true, nil
}

func projectTaskOwner(owner protocol.ProjectTaskOwnerSelection) (string, error) {
	if owner.Human {
		if owner.Team != nil || owner.Role != nil {
			return "", invalidTaskBoard("select only one primary owner")
		}
		return "self", nil
	}
	value, err := nodeWorkOwner(owner.Team, owner.Role)
	if err != nil {
		return "", invalidTaskBoard(err.Error())
	}
	return value, nil
}

func invalidTaskBoard(message string) error {
	return &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: message}
}
