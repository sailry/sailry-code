package tasks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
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
	AcceptanceCriteria Criteria               `json:"acceptance_criteria,omitzero"`
	Owner              string                 `json:"owner,omitempty"`
	Status             Status                 `json:"status"`
	Progress           string                 `json:"progress,omitempty"`
	NeedsInput         string                 `json:"needs_input,omitempty"`
	Delivery           string                 `json:"delivery,omitempty"`
	PendingDelivery    string                 `json:"pending_delivery,omitempty"`
	Work               protocol.RequestID     `json:"work_id,omitzero"`
	Session            protocol.SessionID     `json:"session,omitzero"`
	SessionStatus      string                 `json:"session_status,omitempty"`
	SessionRunning     *bool                  `json:"session_running,omitempty"`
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
		Work: item.WorkID, Session: item.Assignment, Executor: item.WorkExecutor, SourceGroup: item.SourceGroup,
		ParentTask: item.ParentTask, ExternalRefs: item.ExternalRefs.Slice(),
	}
}

type ProjectTaskCards struct {
	Tasks      []ProjectTaskCard `json:"tasks"`
	NextBefore *string           `json:"next_before,omitempty"`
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

// HasDeskOwner reports whether i is owned by a Group or Bot desk that runs
// automated background pre-review and approval triage.
func (i Item) HasDeskOwner() (string, bool) {
	if sg := strings.TrimSpace(i.SourceGroup); strings.HasPrefix(sg, "team:") {
		return sg, true
	}
	if owner := strings.TrimSpace(i.Owner); strings.HasPrefix(owner, "team:") || strings.HasPrefix(owner, "role:") {
		return owner, true
	}
	return "", false
}

// NeedsOwnerReview reports whether i requires human acceptance review right now.
func (i Item) NeedsOwnerReview() bool {
	_, hasDesk := i.HasDeskOwner()
	action := strings.ToLower(strings.TrimSpace(i.OwnerAction))
	explicit := action == OwnerActionConfirm || action == OwnerActionMerge || action == OwnerActionReply
	return (i.Status == InReview && i.PreReviewStatus != PreReviewPending && (!hasDesk || explicit || strings.TrimSpace(i.OwnerAsk) != "")) ||
		(i.Status == Done && strings.TrimSpace(i.PendingDelivery) != "")
}

// RequestedReviewAction includes older deliveries saved before owner_action
// was recorded. A managed checkout on those cards used the Merge action.
func (i Item) RequestedReviewAction() string {
	if i.Status == Done && strings.TrimSpace(i.PendingDelivery) != "" {
		return OwnerActionConfirm
	}
	if i.Status != InReview {
		return ""
	}
	switch action := strings.ToLower(strings.TrimSpace(i.OwnerAction)); action {
	case OwnerActionMerge, OwnerActionConfirm, OwnerActionReply:
		return action
	}
	if !i.NeedsOwnerReview() {
		return ""
	}
	if strings.TrimSpace(i.OwnerAsk) == "Auto pre-review did not complete; please review before merging." {
		return OwnerActionReply
	}
	if i.Status == InReview && i.ManagedWorktree && strings.TrimSpace(i.Branch) != "" {
		return OwnerActionMerge
	}
	return OwnerActionConfirm
}

// NeedsOwnerAction reports whether i is actively waiting on human input or confirmation.
func (i Item) NeedsOwnerAction() bool {
	return i.NeedsOwnerReview() ||
		(i.Status != Done && i.Status != Cancelled && strings.TrimSpace(i.NeedsInput) != "")
}

// WaitingProposal identifies an unconfirmed task proposal awaiting owner action.
type WaitingProposal struct {
	Project   protocol.ProjectID
	Session   protocol.SessionID
	Recipient string
}

// NormalizeContactKey normalizes raw contact or executor identifiers into
// canonical contact keys ("bot", "role:<id>", "team:<id>", "bot:<id>"), or ""
// when raw does not address a contact desk.
func NormalizeContactKey(raw string) string {
	s := strings.TrimSpace(raw)
	switch s {
	case "", "self", OwnerModel:
		return ""
	case "sailry", LeadBot, "bot:" + DefaultBotID:
		return LeadBot
	}
	if strings.HasPrefix(s, "team:") || strings.HasPrefix(s, "role:") || strings.HasPrefix(s, "bot:") {
		return s
	}
	return ""
}

// ComputeContactWaitingCounts aggregates deduplicated human-blocking items
// per contact key ("bot", "role:<id>", "team:<id>") across tasks, proposals,
// open inbox items, and open external triage projects.
func ComputeContactWaitingCounts(
	node protocol.NodeID,
	items []Item,
	charters []Charter,
	proposals []WaitingProposal,
	openInbox []InboxItem,
	openTriage []TriageItem,
) map[string]int {
	counts := make(map[string]int)
	leadByProj := make(map[protocol.ProjectID]string, len(charters))
	sessionContact := make(map[protocol.SessionID]string)
	for _, c := range charters {
		if c.Project == (protocol.ProjectID{}) {
			continue
		}
		if lead := NormalizeContactKey(c.Lead); lead != "" {
			leadByProj[c.Project] = lead
			if c.Session != (protocol.SessionID{}) {
				sessionContact[c.Session] = lead
			}
		}
	}

	itemContact := func(it Item) string {
		if sg := NormalizeContactKey(it.SourceGroup); sg != "" {
			return sg
		}
		if exec := NormalizeContactKey(it.ContactExecutor()); exec != "" {
			return exec
		}
		return leadByProj[it.Project]
	}

	itemsByID := make(map[uint64]int, len(items))
	countedItems := make(map[uint64]bool)
	for i, it := range items {
		if node != (protocol.NodeID{}) && it.Node != node {
			continue
		}
		itemsByID[it.ID] = i
		c := itemContact(it)
		if c != "" {
			if it.Assignment != (protocol.SessionID{}) {
				sessionContact[it.Assignment] = c
			}
			if it.Session != (protocol.SessionID{}) {
				if _, exists := sessionContact[it.Session]; !exists {
					sessionContact[it.Session] = c
				}
			}
		}
		if it.NeedsOwnerAction() && c != "" {
			countedItems[it.ID] = true
			counts[c]++
		}
	}

	proposalSessions := make(map[protocol.SessionID]bool, len(proposals))
	for _, p := range proposals {
		if p.Session != (protocol.SessionID{}) {
			if proposalSessions[p.Session] {
				continue
			}
			proposalSessions[p.Session] = true
		}
		c := NormalizeContactKey(p.Recipient)
		if c == "" {
			c = sessionContact[p.Session]
		}
		if c == "" {
			c = leadByProj[p.Project]
		}
		if c == "" {
			c = LeadBot
		}
		counts[c]++
	}

	for _, inb := range openInbox {
		if inb.State != "" && inb.State != InboxOpen {
			continue
		}
		if inb.Item != 0 && countedItems[inb.Item] {
			continue
		}
		switch inb.Kind {
		case InboxBrief:
			continue
		case InboxReview:
			linked, ok := itemsByID[inb.Item]
			if !ok || !items[linked].NeedsOwnerReview() {
				continue
			}
		case InboxApproval:
			if inb.Session != (protocol.SessionID{}) && proposalSessions[inb.Session] {
				continue
			}
		case InboxBlocked, InboxDecision:
		default:
			continue
		}
		c := NormalizeContactKey(inb.Recipient)
		if c == "" && inb.Item != 0 {
			if linked, ok := itemsByID[inb.Item]; ok {
				c = itemContact(items[linked])
			}
		}
		if c == "" && inb.Session != (protocol.SessionID{}) {
			c = sessionContact[inb.Session]
		}
		if c == "" {
			c = leadByProj[inb.Project]
		}
		if c != "" {
			counts[c]++
			if inb.Item != 0 {
				countedItems[inb.Item] = true
			}
		}
	}

	triageProjects := make(map[protocol.ProjectID]bool)
	for _, tr := range openTriage {
		if tr.Status != TriageOpen || tr.Project == (protocol.ProjectID{}) || triageProjects[tr.Project] {
			continue
		}
		triageProjects[tr.Project] = true
		if lead := leadByProj[tr.Project]; lead != "" {
			counts[lead]++
		}
	}
	return counts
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

// BelongsToBot reports whether a card is assigned to this Bot outside a
// group. Executing a group assignment does not make it a private assignment.
func (item Item) BelongsToBot(key string) bool {
	return key != "" && item.SourceGroup == "" && item.ContactExecutor() == key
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
		return visible && item.Node == node && item.BelongsToBot(owner) &&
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
	if input.Item != nil {
		item, found, err := s.Item(*input.Item)
		if err != nil {
			return page, err
		}
		if !found || !matches(item) {
			return page, errProjectTaskUnavailable
		}
		page.Tasks = append(page.Tasks, taskCard(item))
		return page, nil
	}
	items, err := s.List()
	if err != nil {
		return page, err
	}
	limit := 20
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
		index, _ := slices.BinarySearchFunc(items, before, func(item Item, id uint64) int { return cmp.Compare(item.ID, id) })
		items = items[:index]
	}
	for _, item := range slices.Backward(items) {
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
	if _, retired := data.retiredWork[nodeWorkKey{node, task}]; retired {
		return false, invalidTaskBoard("task work has been superseded by a newer execution")
	}
	id := data.workIDs[nodeWorkKey{node, task}]
	if id == 0 {
		return false, nil
	}
	item, err := data.item(id)
	if err != nil {
		return false, nil
	}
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
		// Reopening a cancelled or failed task with a fresh execution session is
		// allowed when the Bot explicitly re-dispatches the card (for example
		// after the prior session was archived or unrecoverable). Active tasks
		// must continue on their existing session via return_task_for_rework.
		if item.Status == Cancelled || item.Status == Failed {
			if task != nil {
				return protocol.RequestID{}, invalidTaskBoard("omit task_id when reopening a cancelled or failed card with a new execution session, or call return_task_for_rework to resume the existing session")
			}
			return protocol.RequestID{}, nil
		}
		return protocol.RequestID{}, invalidTaskBoard(fmt.Sprintf("task #%d already has an execution session; call return_task_for_rework to continue it", item.ID))
	}
	if item.Status != Todo && item.Status != InProgress && item.Status != Failed && item.Status != Cancelled {
		return protocol.RequestID{}, invalidTaskBoard("task is no longer available to start")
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
	data.guard = guardFromContext(ctx)
	bind, err := data.prepareCardBinding(scope, itemID, revision, work)
	if err != nil || !bind {
		return false, err
	}
	work.BoardItem, work.BoardRevision = 0, 0
	_, _, effect, err := data.mergeNodeWork(node, work)
	if err != nil || !effect.Changed {
		return false, err
	}
	if err := s.save(data); err != nil {
		return false, err
	}
	return true, nil
}

func (data *storeData) prepareCardBinding(scope projectTaskScope, itemID, revision uint64, work protocol.ProjectTaskWork) (bool, error) {
	item, err := data.item(itemID)
	if err != nil || !scope.matches(*item) {
		return false, errProjectTaskUnavailable
	}
	if item.Revision != revision {
		// An acknowledged start can be replayed after later user decisions.
		// Replaying a receipt may never reopen or replace an execution.
		if item.WorkID == work.ID && work.Session != nil && item.Assignment == *work.Session {
			return false, nil
		}
		return false, ErrRevisionConflict
	}
	// Idempotent replay: already bound to this exact work ID.
	if item.WorkID == work.ID {
		if (item.Status == Cancelled || item.Status == Failed) && item.Assignment == (protocol.SessionID{}) {
			item.Status = InProgress
			item.FailureReason = ""
			item.OwnerAsk = ""
			item.OwnerAction = ""
			item.NeedsInput = ""
			item.NeedsInputOptions = InputOptions{}
		}
		return true, nil
	}
	// Because SQLite has already committed the execution session, allow binding
	// whenever the card is open without an execution/pending start, OR when
	// reopening a cancelled/failed card onto a new execution session.
	reopening := item.Status == Cancelled || item.Status == Failed
	if !reopening && (item.Status == Done || item.Status == InReview || item.WorkID != (protocol.RequestID{}) || item.Assignment != (protocol.SessionID{}) || item.PendingStart != "") {
		return false, ErrAssignmentConflict
	}
	if reopening && item.PendingStart != "" {
		return false, ErrAssignmentConflict
	}
	key := nodeWorkKey{scope.node, work.ID}
	if existing := data.workIDs[key]; existing != 0 && existing != item.ID {
		return false, ErrAssignmentConflict
	}
	if _, retired := data.retiredWork[key]; retired {
		return false, ErrAssignmentConflict
	}
	if reopening && item.WorkID != (protocol.RequestID{}) && item.WorkID != work.ID {
		oldKey := nodeWorkKey{scope.node, item.WorkID}
		delete(data.workIDs, oldKey)
		if data.retiredWork == nil {
			data.retiredWork = make(map[nodeWorkKey]retiredWorkBinding)
		}
		data.retiredWork[oldKey] = retiredWorkBinding{itemID: item.ID, child: item.Assignment}
	}
	if reopening {
		item.Status = InProgress
		item.FailureReason = ""
		item.OwnerAsk = ""
		item.OwnerAction = ""
		item.NeedsInput = ""
		item.NeedsInputOptions = InputOptions{}
		item.Progress = ""
		item.Delivery = ""
		item.PendingDelivery = ""
		item.PendingDeliveryTurn = protocol.TurnID{}
		item.ReviewNote = ""
		item.ReviewCommit = ""
		item.PreReviewStatus = ""
		item.PreReviewNote = ""
		item.PreReviewTurn = protocol.TurnID{}
		item.RoutedReworkRevision = 0
		item.ReportSections = ""
		item.ExecutionState = ""
		item.ExecutionNode = protocol.NodeID{}
		item.ExecutionName = ""
		item.Worktree = protocol.WorktreeID{}
		item.Branch = ""
		item.ManagedWorktree = false
		item.Session = protocol.SessionID{}
		item.Assignment = protocol.SessionID{}
		item.WorkRevision = 0
		item.WorkExecutor = ""
		item.WorkTurn = protocol.TurnID{}
		item.WorkDeliveryTurn = protocol.TurnID{}
	}
	item.WorkID = work.ID
	data.workIDs[key] = item.ID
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
