package tasksnode

import (
	"encoding/json"
	"fmt"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (bc *boardCallCtx) callTriageAction() (json.RawMessage, []protocol.Event, error) {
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
	case "triage_promote":
		var req struct {
			Project            protocol.ProjectID         `json:"project"`
			ID                 uint64                     `json:"id"`
			Batch              []assistant.FeedbackTarget `json:"batch,omitempty"`
			Targets            []protocol.ProjectID       `json:"targets"`
			Link               uint64                     `json:"link"`
			Title              string                     `json:"title,omitempty"`
			Description        string                     `json:"description,omitempty"`
			AcceptanceCriteria []string                   `json:"acceptance_criteria,omitempty"`
			Owner              string                     `json:"owner,omitempty"`
			Dispatch           bool                       `json:"dispatch,omitempty"`
			Locale             string                     `json:"locale,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil {
			return nil, nil, invalidCall("invalid triage_promote payload")
		}
		if len(req.Batch) > 0 {
			if req.ID != 0 || len(req.Targets) == 0 || len(req.Batch) > assistant.MaxFeedbackBatch {
				return nil, nil, invalidCall("invalid promotion batch")
			}
		} else if req.ID == 0 || req.Project == (protocol.ProjectID{}) && len(req.Targets) == 0 {
			return nil, nil, invalidCall("invalid triage_promote payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		if req.Dispatch && req.Link == 0 {
			req.Owner = strings.TrimSpace(req.Owner)
			if req.Owner == "" || req.Owner == "self" {
				return nil, nil, invalidCall("dispatch requires a Bot or group")
			}
		}
		if err := validateOwnerCatalog(ctx, host, req.Owner, ""); err != nil {
			return nil, nil, err
		}
		single := req.Targets == nil && req.Link == 0
		type singleResult struct {
			Triage         assistant.TriageItem `json:"triage"`
			Item           assistant.Item       `json:"item"`
			DispatchFailed *int                 `json:"dispatch_failed,omitempty"`
		}
		if single && !req.Dispatch {
			triageItem, card, err := s.store.PromoteTriageItem(req.Project, req.ID, nodeID, req.Owner, user.ID.String(), req.Title, req.Description, req.AcceptanceCriteria)
			if err != nil {
				return nil, nil, mapStoreErr(err)
			}
			if card.Owner != "" {
				s.emitFeedback(ctx, card, protocol.TaskFeedbackAssigned, "Assigned", "", false)
			}
			return encodeJSON(singleResult{Triage: triageItem, Item: card}, changedEvents(true))
		}
		if single {
			req.Targets = []protocol.ProjectID{req.Project}
		}
		if len(req.Targets) == 0 || (req.Link == 0 && req.Owner == "") {
			return nil, nil, invalidCall("missing target or owner")
		}
		for _, pid := range req.Targets {
			if err := requireProject(pid, true); err != nil {
				return nil, nil, err
			}
		}
		if req.Link != 0 {
			if _, err := requireItemAccess(req.Link, 0, true); err != nil {
				return nil, nil, err
			}
		}
		batch := req.Batch
		draft := assistant.Draft{Owner: req.Owner, CreatedBy: user.ID.String()}
		if len(batch) > 0 {
			if !user.Local || projectScoped {
				return nil, nil, permissionDenied("batch promotion requires a local workspace")
			}
			checked := map[protocol.ProjectID]bool{}
			for _, ref := range batch {
				if !checked[ref.Project] {
					if err := requireProject(ref.Project, true); err != nil {
						return nil, nil, err
					}
					checked[ref.Project] = true
				}
			}
		} else {
			triage, exists, err := s.store.ReadTriageItem(req.ID)
			if err != nil || !exists || triage.Project != req.Project {
				return nil, nil, mapStoreErr(assistant.ErrTriageItemNotFound)
			}
			if err := requireFeedbackSource(req.Project, triage.SourceID); err != nil {
				return nil, nil, err
			}
			if single {
				if triage.Status == assistant.TriagePromoted && triage.CardID != 0 {
					card, err := requireItemAccess(triage.CardID, 0, true)
					if err != nil {
						return nil, nil, err
					}
					return encodeJSON(singleResult{triage, card, new(int)}, nil)
				}
				draft.Description, draft.AcceptanceCriteria = req.Description, req.AcceptanceCriteria
			}
			draft.Title = req.Title
			batch = []assistant.FeedbackTarget{{Project: req.Project, ID: req.ID}}
		}
		result, err := s.store.PromoteFeedback(batch, nodeID, req.Targets, draft, req.Link)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		// The promotion is durable. Keep failed decisions open for source_start
		// and continue admitting other cards from this same confirmation.
		var failed *int
		if req.Dispatch {
			count := 0
			for _, m := range result.Starts {
				if _, err := s.sendSourceTaskLocalized(ctx, host, m, nil, req.Locale); err != nil {
					count++
				}
			}
			failed = &count
		}
		if len(req.Batch) > 0 {
			return encodeJSON(struct {
				Promoted       int  `json:"promoted"`
				DispatchFailed *int `json:"dispatch_failed,omitempty"`
			}{len(req.Batch), failed}, changedEvents(true))
		}
		if single {
			return encodeJSON(singleResult{result.Triage, result.Cards[0], failed}, changedEvents(true))
		}
		return encodeJSON(struct {
			Triage         assistant.TriageItem `json:"triage"`
			Items          []assistant.Item     `json:"items"`
			DispatchFailed *int                 `json:"dispatch_failed,omitempty"`
		}{result.Triage, result.Cards, failed}, changedEvents(true))

	case "triage_dismiss":
		var req struct {
			Project protocol.ProjectID `json:"project"`
			ID      uint64             `json:"id"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.ID == 0 {
			return nil, nil, invalidCall("invalid triage_dismiss payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		dismissed, err := s.store.DismissTriageItem(req.Project, req.ID)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(dismissed, changedEvents(true))

	case "triage_dismiss_open":
		var req struct {
			Project protocol.ProjectID `json:"project"`
			IDs     []uint64           `json:"ids"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || len(req.IDs) == 0 || len(req.IDs) > assistant.MaxFeedbackBatch {
			return nil, nil, invalidCall("invalid triage_dismiss_open payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		dismissed, err := s.store.DismissOpenTriageItems(req.Project, req.IDs)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(struct {
			Dismissed int `json:"dismissed"`
		}{len(dismissed)}, changedEvents(len(dismissed) > 0))

	case "triage_handoff":
		var req struct {
			Project protocol.ProjectID `json:"project"`
			ID      uint64             `json:"id"`
			Locale  string             `json:"locale,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || req.ID == 0 {
			return nil, nil, invalidCall("invalid triage_handoff payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		turn, err := s.handoffTriage(ctx, host, req.Project, req.ID, req.Locale, requestID)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(struct {
			Turn protocol.TurnID `json:"turn"`
		}{turn}, nil)

	case "triage_detail":
		var req struct {
			Project protocol.ProjectID `json:"project"`
			ID      uint64             `json:"id"`
			Refresh bool               `json:"refresh,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.ID == 0 {
			return nil, nil, invalidCall("invalid triage_detail payload")
		}
		if err := requireProject(req.Project, false); err != nil {
			return nil, nil, err
		}
		detail, warning, err := s.ReadTriageDetail(ctx, host, req.Project, req.ID, req.Refresh)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(struct {
			Detail  assistant.TriageDetail `json:"detail"`
			Warning string                 `json:"warning,omitempty"`
		}{Detail: detail, Warning: warning}, nil)

	default:
		return nil, nil, invalidCall(fmt.Sprintf("unsupported assistant action %q", call.Action))
	}
}
