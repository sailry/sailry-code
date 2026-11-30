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
	Item               uint64                 `json:"item"`
	Revision           uint64                 `json:"revision"`
	Project            protocol.ProjectID     `json:"project"`
	Title              string                 `json:"title"`
	Message            string                 `json:"message,omitempty"`
	AcceptanceCriteria string                 `json:"acceptance_criteria,omitempty"`
	Owner              string                 `json:"owner,omitempty"`
	Status             Status                 `json:"status"`
	Progress           string                 `json:"progress,omitempty"`
	NeedsInput         string                 `json:"needs_input,omitempty"`
	Delivery           string                 `json:"delivery,omitempty"`
	PendingDelivery    string                 `json:"pending_delivery,omitempty"`
	Work               protocol.RequestID     `json:"work_id,omitzero"`
	Executor           string                 `json:"work_executor,omitempty"`
	SourceGroup        string                 `json:"source_group,omitempty"`
	ParentTask         protocol.RequestID     `json:"parent_task,omitzero"`
	ExternalRefs       []protocol.ExternalRef `json:"external_refs,omitempty"`
}

func taskCard(item Item) ProjectTaskCard {
	return ProjectTaskCard{
		Item: item.ID, Revision: item.Revision, Project: item.Project, Title: item.Title,
		Message: item.Description, AcceptanceCriteria: item.AcceptanceCriteria, Owner: item.Owner,
		Status: item.Status, Progress: item.Progress, NeedsInput: item.NeedsInput,
		Delivery: item.Delivery, PendingDelivery: item.PendingDelivery,
		Work: item.WorkID, Executor: item.WorkExecutor, SourceGroup: item.SourceGroup,
		ParentTask: item.ParentTask, ExternalRefs: item.ExternalRefs.Slice(),
	}
}

type ProjectTaskCards struct {
	Tasks      []ProjectTaskCard `json:"tasks"`
	NextBefore *string           `json:"next_before,omitempty"`
}

// OwnerTaskSummary is a compact read-only snapshot injected into an AI owner's
// discussion context so assigned teams/roles know their responsibilities without
// auto-starting execution sessions.
type OwnerTaskSummary struct {
	Item            uint64
	Revision        uint64
	Project         protocol.ProjectID
	ProjectName     string
	Title           string
	Status          Status
	Started         bool
	PendingStart    bool
	Executor        string
	Progress        string
	NeedsInput      string
	Delivery        string
	ReviewNote      string
	PendingDelivery string
}

// CreateProjectTaskCard records a task on the Bot's authorized local board. A
// stable work ID lets a later, separately approved dispatch reuse this card.
func (s *Store) CreateProjectTaskCard(ctx context.Context, node protocol.NodeID, input protocol.CreateProjectTodoInput) (ProjectTaskCard, error) {
	return s.CreateProjectTaskCardWithSourceGroup(ctx, node, input, "")
}

// CreateProjectTaskCardWithSourceGroup records a task card and optionally
// associates it with its originating group ("team:<id>").
func (s *Store) CreateProjectTaskCardWithSourceGroup(ctx context.Context, node protocol.NodeID, input protocol.CreateProjectTodoInput, sourceGroup string) (ProjectTaskCard, error) {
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
		AcceptanceCriteria: input.AcceptanceCriteria, Owner: owner, SourceGroup: sourceGroup}, protocol.NewRequestID())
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
	return s.readMatchingCards(input, scope.matches)
}

// ContactExecutor is the actual execution identity of a started card and the
// selected owner of an unstarted one. A reassigned board label cannot transfer
// access to another contact's execution conversation.
func (item Item) ContactExecutor() string {
	if item.Assignment != (protocol.SessionID{}) || item.WorkExecutor != "" {
		return item.WorkExecutor
	}
	return item.Owner
}

// BelongsToGroup reports whether item originated from or is assigned to
// groupKey ("team:<id>"). A member Bot's private DM tasks never match a group.
func (item Item) BelongsToGroup(groupKey string) bool {
	if !strings.HasPrefix(groupKey, "team:") {
		return false
	}
	if item.SourceGroup != "" {
		return item.SourceGroup == groupKey
	}
	return item.ContactExecutor() == groupKey
}

func (s *Store) ReadContactCards(ctx context.Context, node protocol.NodeID, owner string, projects map[protocol.ProjectID]string, input protocol.ReadProjectTaskInput) (ProjectTaskCards, error) {
	if err := ctx.Err(); err != nil {
		return ProjectTaskCards{}, err
	}
	return s.readMatchingCards(input, func(item Item) bool {
		_, visible := projects[item.Project]
		return visible && owner != "" && item.Node == node && item.ContactExecutor() == owner &&
			(input.Project == nil || *input.Project == item.Project) && (input.Task == nil || *input.Task == item.WorkID) && (input.Session == nil || *input.Session == item.Assignment)
	})
}

// ReadGroupCards returns deduplicated cards originated from or assigned to groupKey ("team:<id>").
func (s *Store) ReadGroupCards(ctx context.Context, node protocol.NodeID, groupKey string, projects map[protocol.ProjectID]string, input protocol.ReadProjectTaskInput) (ProjectTaskCards, error) {
	if err := ctx.Err(); err != nil {
		return ProjectTaskCards{}, err
	}
	return s.readMatchingCards(input, func(item Item) bool {
		_, visible := projects[item.Project]
		return visible && item.Node == node && item.BelongsToGroup(groupKey) &&
			(input.Project == nil || *input.Project == item.Project) && (input.Task == nil || *input.Task == item.WorkID) && (input.Session == nil || *input.Session == item.Assignment)
	})
}

func (s *Store) readMatchingCards(input protocol.ReadProjectTaskInput, matches func(Item) bool) (ProjectTaskCards, error) {
	page := ProjectTaskCards{Tasks: []ProjectTaskCard{}}
	items, err := s.List()
	if err != nil {
		return page, err
	}
	if input.Item != nil {
		id := *input.Item
		if id == 0 || id > uint64(len(items)) || !matches(items[id-1]) {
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
		if matches(item) {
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
	s.lock()
	defer s.unlock()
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
	if item.Status == Cancelled || (item.Assignment == (protocol.SessionID{}) && item.Status != Todo && item.Status != InProgress) {
		return false, &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "task is no longer available to start"}
	}
	return true, nil
}

// CheckProjectTaskCardStart validates starting an existing board card by
// (project, item, revision) without writing to the store, returning any work_id
// already reserved on that card.
func (s *Store) CheckProjectTaskCardStart(ctx context.Context, node protocol.NodeID, project protocol.ProjectID, itemID, revision uint64, task *protocol.RequestID) (protocol.RequestID, error) {
	if err := ctx.Err(); err != nil {
		return protocol.RequestID{}, err
	}
	scope := projectTaskScope{node, project}
	if !scope.valid() || itemID == 0 || revision == 0 {
		return protocol.RequestID{}, invalidTaskBoard("a project, item and current revision are required")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return protocol.RequestID{}, err
	}
	item, err := data.item(itemID)
	if err != nil || !scope.matches(*item) {
		return protocol.RequestID{}, errProjectTaskUnavailable
	}
	if item.Revision != revision {
		return protocol.RequestID{}, &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "task changed; read it again before starting it"}
	}
	if item.PendingStart != "" {
		return protocol.RequestID{}, &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "task has a pending start; inspect that start instead"}
	}
	if item.Assignment != (protocol.SessionID{}) {
		return protocol.RequestID{}, &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "task already has an execution session"}
	}
	if item.Status != Todo && item.Status != InProgress {
		return protocol.RequestID{}, &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "task is no longer available to start"}
	}
	if task != nil {
		if item.WorkID == (protocol.RequestID{}) || *task != item.WorkID {
			return protocol.RequestID{}, &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "task ID does not match the board card"}
		}
	}
	return item.WorkID, nil
}

// BindProjectTaskCardStart attaches a committed Node ProjectTaskWork record to
// an existing board card (including manually created cards that previously had
// no work_id), preventing duplicate cards on Bot dispatch.
func (s *Store) BindProjectTaskCardStart(ctx context.Context, node protocol.NodeID, project protocol.ProjectID, itemID, revision uint64, work protocol.ProjectTaskWork) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	scope := projectTaskScope{node, project}
	if !scope.valid() || itemID == 0 || revision == 0 || work.ID == (protocol.RequestID{}) {
		return false, invalidTaskBoard("invalid card start binding")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return false, err
	}
	item, err := data.item(itemID)
	if err != nil || !scope.matches(*item) {
		return false, errProjectTaskUnavailable
	}
	// Idempotent replay: already bound to this exact work ID.
	if item.WorkID == work.ID {
		_, _, effect, err := data.mergeNodeWork(node, work)
		if err != nil || !effect.Changed {
			return false, err
		}
		if err := s.save(data); err != nil {
			return false, err
		}
		return true, nil
	}
	// Because SQLite has already committed the execution session, allow binding
	// whenever the card is still open without an execution/pending start, even if
	// a non-execution metadata edit bumped Revision in the narrow window.
	if item.Status == Done || item.Status == InReview || item.Status == Cancelled || item.WorkID != (protocol.RequestID{}) || item.Assignment != (protocol.SessionID{}) || item.PendingStart != "" {
		return false, ErrAssignmentConflict
	}
	key := nodeWorkKey{node, work.ID}
	if existing := data.workIDs[key]; existing != 0 && existing != item.ID {
		return false, ErrAssignmentConflict
	}
	item.WorkID = work.ID
	data.workIDs[key] = item.ID
	if _, _, _, err := data.mergeNodeWork(node, work); err != nil {
		return false, err
	}
	if err := s.save(data); err != nil {
		return false, err
	}
	return true, nil
}

// ReadOwnerTaskSummary returns concise open cards assigned to owner within the
// caller's authorized projects (plus projectless cards only when includeProjectless
// is true, i.e., for local users) along with the total matching count.
func (s *Store) ReadOwnerTaskSummary(node protocol.NodeID, owner string, allowedProjects map[protocol.ProjectID]string, includeProjectless bool, limit int) ([]OwnerTaskSummary, int, error) {
	owner = strings.TrimSpace(owner)
	if node == (protocol.NodeID{}) || owner == "" {
		return nil, 0, nil
	}
	if limit <= 0 || limit > 20 {
		limit = 10
	}
	items, err := s.List()
	if err != nil {
		return nil, 0, err
	}
	var out []OwnerTaskSummary
	total := 0
	for i := len(items) - 1; i >= 0; i-- {
		item := items[i]
		if item.Node != node {
			continue
		}
		if strings.HasPrefix(owner, "team:") {
			if !item.BelongsToGroup(owner) && item.Owner != owner {
				continue
			}
		} else if item.Owner != owner {
			continue
		}
		if item.Status == Cancelled || (item.Status == Done && item.PendingDelivery == "") {
			continue
		}
		var projectName string
		if item.Project == (protocol.ProjectID{}) {
			if !includeProjectless {
				continue
			}
		} else {
			name, ok := allowedProjects[item.Project]
			if !ok {
				continue
			}
			projectName = name
		}
		total++
		if len(out) < limit {
			out = append(out, OwnerTaskSummary{
				Item:            item.ID,
				Revision:        item.Revision,
				Project:         item.Project,
				ProjectName:     projectName,
				Title:           item.Title,
				Status:          item.Status,
				Started:         item.Assignment != (protocol.SessionID{}),
				PendingStart:    item.PendingStart != "",
				Executor:        item.WorkExecutor,
				Progress:        item.Progress,
				NeedsInput:      item.NeedsInput,
				Delivery:        item.Delivery,
				ReviewNote:      item.ReviewNote,
				PendingDelivery: item.PendingDelivery,
			})
		}
	}
	return out, total, nil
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
