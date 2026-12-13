package tasksnode

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (bc *boardCallCtx) callItemsAction() (json.RawMessage, []protocol.Event, error) {
	s := bc.s
	ctx := bc.ctx
	host := bc.host
	user := bc.user
	allowed := bc.allowed
	nodeID := bc.nodeID
	pinnedProject := bc.pinnedProject
	projectScoped := bc.projectScoped
	requestID := bc.requestID
	call := bc.call
	_, _, _, _, _, _, _, _, _, _ = s, ctx, host, user, allowed, nodeID, pinnedProject, projectScoped, requestID, call
	changedEvents := bc.changedEvents
	requireProject := bc.requireProject
	requireItemProject := bc.requireItemProject
	requireItemAccess := bc.requireItemAccess
	projectVisible := bc.projectVisible
	requireFeedbackSource := bc.requireFeedbackSource
	inboxVisible := bc.inboxVisible
	requireInboxAccess := bc.requireInboxAccess
	historyBots := bc.historyBots
	_, _, _, _, _, _, _, _, _ = changedEvents, requireProject, requireItemProject, requireItemAccess, projectVisible, requireFeedbackSource, inboxVisible, requireInboxAccess, historyBots

	switch call.Action {
	case "desk_proposals":
		proposals, err := deskProposals(ctx, host, pinnedProject, projectVisible)
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(struct {
			Proposals []protocol.ProjectTaskProposal `json:"proposals"`
		}{proposals}, nil)

	case "task_report":
		item, err := s.linkedTask(call.Input, nodeID)
		if err != nil {
			return nil, nil, err
		}
		if err := requireItemProject(item, false); err != nil {
			return nil, nil, err
		}
		report := bc.taskReport(item)
		// Older clients expect only the report. A mobile detail request can
		// opt into the unabridged question without changing board pagination.
		var options struct {
			IncludeQuestion bool `json:"include_question"`
		}
		if json.Unmarshal(call.Input, &options) == nil && options.IncludeQuestion {
			report.ReadOnly = requireItemProject(item, true) != nil
			return report.withQuestion(item)
		}
		return encodeJSON(report, nil)

	case "board_history":
		var req struct {
			Item  uint64   `json:"item"`
			Items []uint64 `json:"items,omitempty"`
			Limit int      `json:"limit,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || (req.Item == 0 && len(req.Items) == 0) {
			return nil, nil, invalidCall("item ID is required")
		}
		if len(req.Items) > 0 {
			itemsByID, err := s.store.ItemsByIDs(req.Items)
			if err != nil {
				return nil, nil, err
			}
			allowedIDs := make([]uint64, 0, len(req.Items))
			seen := make(map[uint64]bool, len(req.Items))
			for _, id := range req.Items {
				if id == 0 || seen[id] {
					continue
				}
				seen[id] = true
				item, found := itemsByID[id]
				if !found || item.Node != nodeID {
					continue
				}
				if err := requireItemProject(item, false); err != nil {
					continue
				}
				allowedIDs = append(allowedIDs, id)
			}
			records, err := s.store.HistoryBatch(allowedIDs, req.Limit)
			if err != nil {
				return nil, nil, err
			}
			return encodeJSON(struct {
				Records []assistant.TaskRecord `json:"records"`
			}{records}, nil)
		}
		if _, err := requireItemAccess(req.Item, 0, false); err != nil {
			return nil, nil, err
		}
		records, err := s.store.History(req.Item)
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(struct {
			Records []assistant.TaskRecord `json:"records"`
		}{records}, nil)

	case "card_create":
		var req struct {
			Title              string                 `json:"title"`
			Project            protocol.ProjectID     `json:"project,omitzero"`
			Session            protocol.SessionID     `json:"session,omitzero"`
			Description        string                 `json:"description,omitempty"`
			AcceptanceCriteria []string               `json:"acceptance_criteria,omitempty"`
			Owner              string                 `json:"owner,omitempty"`
			Acceptor           string                 `json:"acceptor,omitempty"`
			ExternalRefs       []protocol.ExternalRef `json:"external_refs,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil {
			return nil, nil, invalidCall("invalid card_create payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		if req.Session != (protocol.SessionID{}) {
			if err := host.CheckSessionAccess(ctx, req.Session); err != nil {
				return nil, nil, err
			}
		}
		if err := validateOwnerCatalog(ctx, host, req.Owner, ""); err != nil {
			return nil, nil, err
		}
		item, err := s.store.Create(assistant.Draft{
			Title: req.Title, Node: nodeID, Project: req.Project, Session: req.Session,
			Description: req.Description, AcceptanceCriteria: req.AcceptanceCriteria,
			Owner: req.Owner, CreatedBy: user.ID.String(), Acceptor: req.Acceptor, ExternalRefs: req.ExternalRefs,
		})
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if item.Owner != "" {
			s.emitFeedback(ctx, item, protocol.TaskFeedbackAssigned, "Assigned", "", false)
		}
		return encodeJSON(item, changedEvents(true))

	case "card_edit":
		var req struct {
			ExecutionNode      protocol.NodeID    `json:"execution_node,omitzero"`
			ExecutionName      string             `json:"execution_name,omitempty"`
			Item               uint64             `json:"item"`
			Revision           uint64             `json:"revision"`
			Title              string             `json:"title"`
			Project            protocol.ProjectID `json:"project,omitzero"`
			Description        string             `json:"description,omitempty"`
			AcceptanceCriteria []string           `json:"acceptance_criteria,omitempty"`
			Owner              string             `json:"owner,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_edit payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		if err := requireItemProject(assistant.Item{Project: req.Project, ExecutionNode: req.ExecutionNode}, true); err != nil {
			return nil, nil, err
		}
		if err := validateOwnerCatalog(ctx, host, req.Owner, before.Owner); err != nil {
			return nil, nil, err
		}
		item, delta, err := s.store.EditWithDelta(req.Item, req.Revision, assistant.Draft{ExecutionNode: req.ExecutionNode, ExecutionName: req.ExecutionName,
			Title: req.Title, Node: nodeID, Project: req.Project,
			Description: req.Description, AcceptanceCriteria: req.AcceptanceCriteria, Owner: req.Owner,
		})
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		changed := item.Revision != before.Revision
		if changed {
			reconcileInboxTransitionNotices(ctx, host, delta, false)
			if item.Owner != "" && item.Owner != before.Owner {
				s.emitFeedback(ctx, item, protocol.TaskFeedbackAssigned, "Owner updated", "", false)
			}
		}
		return encodeJSON(item, changedEvents(changed))

	case "card_claim":
		var req struct {
			Item     uint64             `json:"item"`
			Revision uint64             `json:"revision"`
			Project  protocol.ProjectID `json:"project,omitzero"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_claim payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		item, delta, err := s.store.ClaimWithDelta(req.Item, req.Revision, req.Project)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		changed := item.Revision != before.Revision
		if changed {
			reconcileInboxTransitionNotices(ctx, host, delta, false)
			removeNeedsInputSchedulesForItem(ctx, host, item.ID, "")
		}
		return encodeJSON(item, changedEvents(changed))

	case "card_move":
		var req struct {
			Item     uint64           `json:"item"`
			Revision uint64           `json:"revision"`
			Status   assistant.Status `json:"status"`
			Owner    *string          `json:"owner,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_move payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		if req.Status == assistant.Done && before.Status != assistant.Done {
			if _, err := s.validateAcceptance(ctx, host, before); err != nil {
				return nil, nil, mapStoreErr(err)
			}
		}
		var (
			item  assistant.Item
			delta assistant.InboxTransition
		)
		if req.Owner != nil {
			if err := validateOwnerCatalog(ctx, host, *req.Owner, before.Owner); err != nil {
				return nil, nil, err
			}
			item, delta, err = s.store.MoveOwnedWithDelta(req.Item, req.Revision, req.Status, *req.Owner)
		} else {
			item, delta, err = s.store.MoveWithDelta(req.Item, req.Revision, req.Status)
		}
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		changed := item.Revision != before.Revision
		if changed {
			if item.Owner != "" && item.Owner != before.Owner {
				s.emitFeedback(ctx, item, protocol.TaskFeedbackAssigned, "Owner updated", "", false)
			}
			if item.Status == assistant.Cancelled {
				item = s.finishCancellation(ctx, host, before, item, delta)
				return encodeJSON(item, changedEvents(true))
			}
			if item.Status != before.Status {
				s.checks.cancelThrough(before)
			}
			reconcileInboxTransitionNotices(ctx, host, delta, false)
			if item.NeedsInput == "" {
				removeNeedsInputSchedulesForItem(ctx, host, item.ID, "")
			}
			if before.Status != assistant.Done && item.Status == assistant.Done {
				s.emitFeedback(ctx, item, protocol.TaskFeedbackAccepted, "Accepted", item.ReviewNote, false)
			}
		}
		return encodeJSON(item, changedEvents(changed))

	case "card_answer":
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
			Answer   string `json:"answer"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_answer payload")
		}
		answer := strings.TrimSpace(req.Answer)
		if answer == "" {
			return nil, nil, invalidCall("answer is required")
		}
		if len(answer) > maxTaskAnswerBytes {
			return nil, nil, invalidCall(fmt.Sprintf("answer exceeds %d bytes", maxTaskAnswerBytes))
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		if before.NeedsInput == "" || before.Finished() || before.Status == assistant.InReview {
			return nil, nil, invalidCall(fmt.Sprintf("task #%d is not waiting for an answer", before.ID))
		}
		if before.Assignment == (protocol.SessionID{}) {
			return nil, nil, invalidCall("task has no active execution session")
		}
		updated, _, err := s.answerTaskQuestion(ctx, host, before, answer)
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(updated, changedEvents(true))

	case "card_cancel":
		// Cancelling ends the task where it stands: its run stops, what it
		// waited on closes, and the card leaves the active lists.
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_cancel payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		item, err := s.cancelOwnedTask(ctx, host, before, req.Revision, "")
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(item, changedEvents(true))

	case "card_delete":
		var req struct {
			IDs []uint64 `json:"ids"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || len(req.IDs) == 0 || slices.Contains(req.IDs, 0) {
			return nil, nil, invalidCall("invalid card_delete payload")
		}
		for _, id := range req.IDs {
			item, err := requireItemAccess(id, 0, true)
			if err != nil {
				return nil, nil, err
			}
			if !item.Finished() {
				return nil, nil, invalidCall("only finished tasks can be deleted; cancel the task first")
			}
		}
		removed, inbox, err := s.store.DeleteFinishedItems(req.IDs)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		resolveInboxNotices(ctx, host, inbox...)
		return encodeJSON(struct {
			Deleted int `json:"deleted"`
		}{len(removed)}, changedEvents(len(removed) > 0))

	case "report_prune":
		var req struct {
			Before int64 `json:"before"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Before <= 0 {
			return nil, nil, invalidCall("invalid report_prune payload")
		}
		if !user.Local || projectScoped {
			return nil, nil, permissionDenied("only the local owner can delete reports")
		}
		removed, err := s.store.DeleteReportsBefore(req.Before)
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(struct {
			Deleted int `json:"deleted"`
		}{removed}, changedEvents(removed > 0))

	case "card_reassign":
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
			Owner    string `json:"owner"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_reassign payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		if err := validateOwnerCatalog(ctx, host, req.Owner, before.Owner); err != nil {
			return nil, nil, err
		}
		item, err := s.store.Reassign(req.Item, req.Revision, req.Owner)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		changed := item.Revision != before.Revision
		if changed && item.Owner != "" && item.Owner != before.Owner {
			s.emitFeedback(ctx, item, protocol.TaskFeedbackAssigned, "Owner updated", "", false)
		}
		return encodeJSON(item, changedEvents(changed))

	case "card_deliver":
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
			Text     string `json:"text"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_deliver payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		if before.Owner != "" && before.Owner != "self" {
			return nil, nil, permissionDenied("agent-owned tasks must be delivered by their execution session")
		}
		commit, err := captureReviewCommit(ctx, host, before)
		if err != nil {
			return nil, nil, err
		}
		item, delta, err := s.store.DeliverAtCommitWithDelta(req.Item, req.Revision, req.Text, commit)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		changed := item.Revision != before.Revision
		if changed {
			reconcileInboxTransitionNotices(ctx, host, delta, false)
			removeNeedsInputSchedulesForItem(ctx, host, item.ID, "")
			s.emitFeedback(ctx, item, protocol.TaskFeedbackDelivered, "Ready for review", item.Delivery, false)
			if running, started, err := s.queueAcceptance(ctx, host, item, ownerPreReviewPayload{}, false); err == nil && started {
				item = running
			}
		}
		return encodeJSON(item, changedEvents(changed))

	case "card_recheck":
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_recheck payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		updated, started, err := s.queueAcceptance(ctx, host, before, ownerPreReviewPayload{}, true)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if !started {
			return nil, nil, invalidCall("no project delivery checks configured")
		}
		return encodeJSON(updated, changedEvents(true))
	case "card_return":
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
			Note     string `json:"note"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_return payload")
		}
		if strings.TrimSpace(req.Note) == "" {
			return nil, nil, invalidCall("return reason is required")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		item, _, err := s.returnTaskForRework(ctx, host, before, req.Note, false)
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(item, changedEvents(item.Revision != before.Revision))

	case "card_dismiss_late_delivery":
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_dismiss_late_delivery payload")
		}
		if _, err := requireItemAccess(req.Item, req.Revision, true); err != nil {
			return nil, nil, err
		}
		item, delta, err := s.store.DismissLateDeliveryWithDelta(req.Item, req.Revision, "")
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		reconcileInboxTransitionNotices(ctx, host, delta, false)
		return encodeJSON(item, changedEvents(true))

	case "card_accept":
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
			Note     string `json:"note,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_accept payload")
		}
		before, err := requireItemAccess(req.Item, 0, true)
		if err != nil {
			return nil, nil, err
		}
		item, err := s.acceptReviewedTask(ctx, host, before, req.Revision, req.Note)
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(item, changedEvents(item.Revision != before.Revision))

	case "task_merge_worktree":
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid task_merge_worktree payload")
		}
		before, err := requireItemAccess(req.Item, 0, true)
		if err != nil {
			return nil, nil, err
		}
		res, err := s.mergeTaskWorktree(ctx, host, before, req.Revision)
		if err != nil {
			return nil, nil, err
		}
		if res.Item.Status == assistant.Done {
			s.finalizeCompletedTaskFollowUps(ctx, host, res.Item)
		}
		return encodeJSON(res, changedEvents(res.Item.Revision != before.Revision))

	case "card_attach_external_ref":
		var req struct {
			Item     uint64               `json:"item"`
			Revision uint64               `json:"revision"`
			Ref      protocol.ExternalRef `json:"ref"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_attach_external_ref payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		item, err := s.store.AttachExternalRef(req.Item, req.Revision, req.Ref)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(item, changedEvents(item.Revision != before.Revision))

	default:
		return nil, nil, invalidCall(fmt.Sprintf("unsupported assistant action %q", call.Action))
	}
}
