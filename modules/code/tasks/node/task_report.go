package tasksnode

import (
	"encoding/json"
	"slices"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Read the full stored row, including closed history. ListInbox is unpaged on
// stores that predate the ID lookup and is not the client board projection.
func (s *BoardService) readInboxItem(id uint64) (assistant.InboxItem, bool, error) {
	if byID, ok := any(s.store).(interface {
		ReadInboxItem(uint64) (assistant.InboxItem, bool, error)
	}); ok {
		return byID.ReadInboxItem(id)
	}
	rows, err := s.store.ListInbox(protocol.ProjectID{}, true)
	if err != nil {
		return assistant.InboxItem{}, false, err
	}
	for _, row := range rows {
		if row.ID == id {
			return row, true, nil
		}
	}
	return assistant.InboxItem{}, false, nil
}

// A report link resolves against the board of the desktop that posted it.
// The owner can act on the reviewed revision and open its execution transcript.
type taskReport struct {
	ReadOnly          bool                   `json:"read_only,omitempty"`
	NeedsInput        string                 `json:"needs_input,omitempty"`
	NeedsInputOptions assistant.InputOptions `json:"needs_input_options,omitzero"`

	ID                 uint64              `json:"id"`
	Revision           uint64              `json:"revision"`
	Title              string              `json:"title"`
	Status             assistant.Status    `json:"status"`
	Owner              string              `json:"owner,omitempty"`
	Description        string              `json:"description,omitempty"`
	AcceptanceCriteria assistant.Criteria  `json:"acceptance_criteria,omitzero"`
	Acceptance         reportCheck         `json:"acceptance"`
	PendingDelivery    string              `json:"pending_delivery,omitempty"`
	Progress           string              `json:"progress,omitempty"`
	Delivery           string              `json:"delivery,omitempty"`
	Sections           assistant.Sections  `json:"sections,omitzero"`
	OwnerAsk           string              `json:"owner_ask,omitempty"`
	OwnerAction        string              `json:"owner_action,omitempty"`
	NeedsOwnerReview   bool                `json:"needs_owner_review"`
	Failure            string              `json:"failure,omitempty"`
	Session            protocol.SessionID  `json:"session,omitzero"`
	ExecutionNode      protocol.NodeID     `json:"execution_node,omitzero"`
	Project            protocol.ProjectID  `json:"project,omitzero"`
	Worktree           protocol.WorktreeID `json:"worktree,omitzero"`
}

func (report taskReport) withQuestion(item assistant.Item) (json.RawMessage, []protocol.Event, error) {
	if !report.ReadOnly && item.NeedsInput != "" && !item.Finished() && item.Status != assistant.InReview && item.Assignment != (protocol.SessionID{}) {
		full := report
		full.NeedsInput, full.NeedsInputOptions = item.NeedsInput, item.NeedsInputOptions
		raw, err := json.Marshal(full)
		if err == nil && (protocol.NativeModuleResult{Output: raw}).Validate() == nil {
			return raw, nil, nil
		}
	}
	return encodeJSON(report, nil)
}

// Report only the display result and the available action. The project rule
// and its proof stay on the controller that can run the checks. Keep an
// empty object when no checks apply so clients can clear older board data.
type reportCheck struct {
	State      string `json:"state,omitempty"`
	Detail     string `json:"detail,omitempty"`
	CanRecheck bool   `json:"can_recheck,omitempty"`
}

func executionNodeFor(item assistant.Item) protocol.NodeID {
	if item.ExecutionNode != (protocol.NodeID{}) {
		return item.ExecutionNode
	}
	return item.Node
}

func taskReportFor(item assistant.Item) taskReport {
	report := taskReport{
		ID: item.ID, Revision: item.Revision, Title: item.Title, Status: item.Status, Owner: item.Owner, Description: item.Description,
		AcceptanceCriteria: item.AcceptanceCriteria, PendingDelivery: item.PendingDelivery,
		Acceptance: reportCheck{State: item.Acceptance.State, Detail: item.Acceptance.Detail},
		Progress:   item.Progress, Delivery: item.Delivery, Sections: item.ReportSections,
		OwnerAsk: item.OwnerAsk, OwnerAction: item.RequestedReviewAction(), NeedsOwnerReview: item.NeedsOwnerReview(),
		Failure: item.FailureReason, Session: item.Assignment,
		ExecutionNode: executionNodeFor(item), Project: item.Project, Worktree: item.Worktree,
	}
	if item.Status == assistant.InReview && item.Acceptance.State != "" && item.Acceptance.State != "passed" {
		if item.AcceptanceStopped() && item.PreReviewStatus == assistant.PreReviewFailed && item.OwnerAsk == item.Acceptance.Detail {
			report.OwnerAsk = ""
			report.OwnerAction = ""
		}
		if report.OwnerAction != assistant.OwnerActionReply {
			report.NeedsOwnerReview, report.OwnerAction = false, ""
		}
	}
	return report
}

func (bc *boardCallCtx) taskReport(item assistant.Item) taskReport {
	if item.Status != assistant.InReview && !item.NeedsOwnerReview() {
		return taskReportFor(item)
	}
	if bc.requireItemProject(item, true) != nil {
		report := taskReportFor(item)
		report.NeedsOwnerReview, report.OwnerAction = false, ""
		return report
	}
	if item.Status != assistant.InReview || item.Acceptance.State == "running" {
		return taskReportFor(item)
	}
	charter, _, err := bc.s.store.ReadCharter(item.Project)
	if err != nil {
		item.Acceptance = assistant.AcceptanceResult{State: "blocked"}
		return taskReportFor(item)
	}
	hash := assistant.AcceptanceRuleHash(charter.AcceptanceCommands)
	if hash == "" {
		item.Acceptance = assistant.AcceptanceResult{}
		return taskReportFor(item)
	}
	if executionNodeFor(item) != bc.nodeID {
		item.Acceptance = assistant.AcceptanceResult{State: "blocked"}
		return taskReportFor(item)
	}
	if item.ManagedWorktree {
		// A pending merge has its own reconciliation path and fences rechecks.
		receipt, err := bc.s.store.TaskMerge(item.ID)
		if err != nil {
			item.Acceptance = assistant.AcceptanceResult{State: "blocked"}
			return taskReportFor(item)
		}
		if receipt.Pending() {
			return taskReportFor(item)
		}
	}
	// Only an explicit report read for a writable local delivery inspects Git.
	// Never run checks or mutate the stored proof while reading a report.
	if !item.NeedsDeliveryCheck(hash) && bc.s.checkAcceptanceCurrent(bc.ctx, bc.host, item) == nil {
		return taskReportFor(item)
	}
	if item.Acceptance.State == "" {
		item.Acceptance.State = "pending"
	} else if item.Acceptance.State == "passed" {
		item.Acceptance = assistant.AcceptanceResult{State: "blocked"}
	}
	report := taskReportFor(item)
	report.Acceptance.CanRecheck = item.PreReviewTurn == (protocol.TurnID{})
	return report
}

func (s *BoardService) linkedTask(input json.RawMessage, node protocol.NodeID) (assistant.Item, error) {
	var key struct {
		Item    uint64             `json:"item"`
		Work    protocol.RequestID `json:"work"`
		Session protocol.SessionID `json:"session"`
	}
	if err := json.Unmarshal(input, &key); err != nil {
		return assistant.Item{}, invalidCall("invalid task report link")
	}
	hasWork, hasSession := key.Work != (protocol.RequestID{}), key.Session != (protocol.SessionID{})
	missing := &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "task report is unavailable"}
	if key.Item != 0 && !hasWork && !hasSession {
		item, found, err := s.store.Item(key.Item)
		if err != nil {
			return assistant.Item{}, err
		}
		if !found || item.Node != node {
			return assistant.Item{}, missing
		}
		return item, nil
	}
	if key.Item != 0 || hasWork == hasSession {
		return assistant.Item{}, invalidCall("one task report identifier is required")
	}
	items, err := s.store.List()
	if err != nil {
		return assistant.Item{}, err
	}
	var match assistant.Item
	for _, item := range slices.Backward(items) {
		if item.Node == node && (hasWork && item.WorkID == key.Work || hasSession && item.Assignment == key.Session) {
			if hasSession && match.ID != 0 && executionNodeFor(match) != executionNodeFor(item) {
				return assistant.Item{}, invalidCall("ambiguous execution session; open the report by task ID")
			}
			if match.ID == 0 {
				match = item
			}
		}
	}
	if match.ID != 0 {
		return match, nil
	}
	return assistant.Item{}, missing
}
