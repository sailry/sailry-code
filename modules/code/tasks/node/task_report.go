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
	ID                 uint64              `json:"id"`
	Revision           uint64              `json:"revision"`
	Title              string              `json:"title"`
	Status             assistant.Status    `json:"status"`
	Owner              string              `json:"owner,omitempty"`
	Description        string              `json:"description,omitempty"`
	AcceptanceCriteria assistant.Criteria  `json:"acceptance_criteria,omitzero"`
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

func executionNodeFor(item assistant.Item) protocol.NodeID {
	if item.ExecutionNode != (protocol.NodeID{}) {
		return item.ExecutionNode
	}
	return item.Node
}

func taskReportFor(item assistant.Item) taskReport {
	return taskReport{
		ID: item.ID, Revision: item.Revision, Title: item.Title, Status: item.Status, Owner: item.Owner, Description: item.Description,
		AcceptanceCriteria: item.AcceptanceCriteria, PendingDelivery: item.PendingDelivery,
		Progress: item.Progress, Delivery: item.Delivery, Sections: item.ReportSections,
		OwnerAsk: item.OwnerAsk, OwnerAction: item.RequestedReviewAction(), NeedsOwnerReview: item.NeedsOwnerReview(),
		Failure: item.FailureReason, Session: item.Assignment,
		ExecutionNode: executionNodeFor(item), Project: item.Project, Worktree: item.Worktree,
	}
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
