package tasksnode

import (
	"encoding/json"
	"fmt"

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
			Project            protocol.ProjectID `json:"project"`
			ID                 uint64             `json:"id"`
			Title              string             `json:"title,omitempty"`
			Description        string             `json:"description,omitempty"`
			AcceptanceCriteria []string           `json:"acceptance_criteria,omitempty"`
			Owner              string             `json:"owner,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || req.ID == 0 {
			return nil, nil, invalidCall("invalid triage_promote payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		if err := validateOwnerCatalog(ctx, host, req.Owner, ""); err != nil {
			return nil, nil, err
		}
		triageItem, card, err := s.store.PromoteTriageItem(req.Project, req.ID, nodeID, req.Owner, user.ID.String(), req.Title, req.Description, req.AcceptanceCriteria)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if card.Owner != "" {
			s.emitFeedback(ctx, card, protocol.TaskFeedbackAssigned, "Assigned", "", false)
		}
		return encodeJSON(struct {
			Triage assistant.TriageItem `json:"triage"`
			Item   assistant.Item       `json:"item"`
		}{triageItem, card}, changedEvents(true))

	case "triage_dismiss":
		var req struct {
			Project protocol.ProjectID `json:"project"`
			ID      uint64             `json:"id"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || req.ID == 0 {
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
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || len(req.IDs) == 0 || len(req.IDs) > 1000 {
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
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || req.ID == 0 {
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
