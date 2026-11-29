package assistantnode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// BoardService owns the Node-canonical Assistant Kanban store and feedback
// dispatcher for one Node profile. Local Desktop, remote Desktop/Mobile clients,
// Bot tools, and future third-party channel/issue adapters (Feishu, GitHub,
// Linear) all converge on this single service boundary.
type BoardService struct {
	profileDir      string
	host            native.Host
	store           *assistant.Store
	channels        *assistant.FeedbackDispatcher
	notices         *assistant.FeedbackDispatcher
	sourcePollMu    sync.Mutex
	sourcePollLocks map[string]*sync.Mutex
}

func openBoardService(ctx context.Context, profilePath string) (*BoardService, error) {
	if strings.TrimSpace(profilePath) == "" {
		return nil, errors.New("assistant module requires a profile path")
	}
	host, _, _ := native.ModuleCallEnvironment(ctx)
	svc := &BoardService{
		profileDir: profilePath,
		host:       host,
		store:      assistant.NewStore(profilePath),
		channels:   assistant.NewFeedbackDispatcher(),
	}
	if err := svc.store.BackfillReviewInbox(); err != nil {
		slog.Warn("assistant store: review inbox backfill failed", "err", err)
	}
	if host != nil {
		svc.notices = assistant.NewFeedbackDispatcher(nodeNoticeSink{host: host})
		svc.RegisterChannelAdapter(newGitHubSourceAdapter(host, svc.store))
		svc.RegisterChannelAdapter(newSentrySourceAdapter(host, svc.store))
		migrateLegacyLeads(ctx, host, svc.store)
		if err := reconcileAllAssistantSchedules(ctx, host, svc.store); err != nil {
			slog.Warn("assistant wake: startup schedule reconcile failed", "err", err)
		}
	}
	return svc, nil
}

func (s *BoardService) lockSourcePoll(project protocol.ProjectID, sourceID string) func() {
	if s == nil {
		return func() {}
	}
	key := project.String() + ":" + sourceID
	s.sourcePollMu.Lock()
	if s.sourcePollLocks == nil {
		s.sourcePollLocks = make(map[string]*sync.Mutex)
	}
	mu, ok := s.sourcePollLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		s.sourcePollLocks[key] = mu
	}
	s.sourcePollMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func deliveryTriageKey(project protocol.ProjectID, itemID, version uint64) string {
	return fmt.Sprintf("%s:%d:%d", project.String(), itemID, version)
}

func needsInputTriageKey(itemID, workRevision uint64) string {
	return fmt.Sprintf("needs-input-triage:%d:%d", itemID, workRevision)
}

func (s *BoardService) AllowProfileScope() bool { return true }
func (s *BoardService) Close() error            { return nil }

// RegisterChannelAdapter attaches an external channel or issue-tracker adapter
// (for example Feishu Bot or GitHub Issues) to receive canonical deduplicated
// task feedback events without modifying core board state transitions.
func (s *BoardService) RegisterChannelAdapter(adapter native.ChannelAdapter) {
	if s == nil || s.channels == nil || adapter == nil {
		return
	}
	s.channels.Register(adapter)
}

func (s *BoardService) emitFeedback(ctx context.Context, item assistant.Item, kind protocol.TaskFeedbackKind, summary, detail string, localNotice bool) bool {
	if s == nil {
		return false
	}
	var at int64
	if s.host != nil {
		at = s.host.Now().UnixMilli()
	}
	ev := assistant.BuildFeedbackEvent(item, kind, summary, detail, at)
	if s.channels != nil {
		_ = s.channels.Emit(ctx, ev)
	}
	if localNotice && s.notices != nil {
		return s.notices.Emit(ctx, ev) == nil
	}
	return false
}

// OnProjectTaskWorkReported keeps the Node-canonical board synchronized with
// execution reports before project_task_work_changed wakes Desktop clients, and
// owns board-aware notifications (such as distinguishing late delivery after
// manual Done from normal InReview delivery, or suppressing alerts on
// board-fenced/already-accepted cards) plus external channel fan-out.
func (s *BoardService) OnProjectTaskWorkReported(ctx context.Context, work protocol.ProjectTaskWork) bool {
	if s == nil || s.host == nil || s.store == nil {
		return false
	}
	before, after, effect, err := s.store.ImportNodeWorkDetailed(s.host.LocalNodeID(), work)
	if err != nil || !effect.Changed || after.ID == 0 {
		return false
	}
	reconcileInboxTransitionNotices(ctx, s.host, effect.InboxDelta, effect.AppliedLateDelivery)
	if before.NeedsInput != "" && !effect.AppliedNeedsInput && after.NeedsInput == "" {
		removeNeedsInputSchedulesForItem(ctx, s.host, after.ID, "")
	}
	if effect.Started {
		s.emitFeedback(ctx, after, protocol.TaskFeedbackStarted, "Execution started", "", false)
	}
	if effect.AppliedProgress {
		s.emitFeedback(ctx, after, protocol.TaskFeedbackProgress, "Progress updated", after.Progress, false)
	}
	if effect.AppliedNeedsInput {
		body := strings.TrimSpace(after.NeedsInput)
		if body == "" {
			body = strings.TrimSpace(work.Detail)
		}
		workRev := after.WorkRevision
		if workRev == 0 {
			workRev = work.Revision
		}
		if body != "" && after.Project != (protocol.ProjectID{}) {
			charter, hasCharter, readErr := s.store.ReadCharter(after.Project)
			now := nowOrWall(s.host)
			waitingOver30m := work.UpdatedAt > 0 && now.Sub(time.UnixMilli(work.UpdatedAt)) > needsInputWaitThreshold
			if readErr == nil && hasCharter && charter.Lead != "" {
				if charter.Autonomy == assistant.AutonomyObserve || waitingOver30m {
					removeNeedsInputSchedulesForItem(ctx, s.host, after.ID, "")
					if _, _, active := escalateNeedsInputBlockedInbox(ctx, s.host, s, charter, after.ID, workRev, after.Title, body, after.Assignment, now); active {
						_ = s.emitFeedback(ctx, after, protocol.TaskFeedbackNeedsInput, "Waiting for reply", after.NeedsInput, false)
						return true
					}
				} else {
					// L9: Schedule a one-off 30-minute escalation timer (works
					// even with heartbeat disabled) and publish deduped
					// lead.event so the project lead triages first.
					baseAtMs := work.UpdatedAt
					if baseAtMs <= 0 {
						baseAtMs = now.UnixMilli()
					}
					dueAtMs := baseAtMs + needsInputWaitThreshold.Milliseconds()
					if schedErr := scheduleNeedsInputEscalation(ctx, s.host, after.Project, after.ID, workRev, dueAtMs); schedErr != nil {
						slog.Warn("assistant wake: schedule needs-input escalation failed", "project", after.Project.String(), "item", after.ID, "err", schedErr)
						_, _ = s.store.SetCharterScheduleError(after.Project, sanitizeExternalError(schedErr))
					}
					if err := publishLeadEventWake(ctx, s.host, after.Project, "needs_input", after.ID, workRev); err == nil {
						_ = s.emitFeedback(ctx, after, protocol.TaskFeedbackNeedsInput, "Waiting for reply", after.NeedsInput, false)
						return true
					}
				}
			}
		}
		return s.emitFeedback(ctx, after, protocol.TaskFeedbackNeedsInput, "Waiting for reply", after.NeedsInput, true)
	}
	if effect.AppliedLateDelivery {
		_ = s.emitFeedback(ctx, after, protocol.TaskFeedbackLateDelivery, "New delivery, not yet accepted", after.PendingDelivery, false)
		s.maybePublishDeliveryLeadEvent(ctx, after)
		// Never fall back to Harness's generic "Ready for review" heading for a
		// late delivery after manual Done.
		return true
	}
	if effect.AppliedDelivery {
		_ = s.emitFeedback(ctx, after, protocol.TaskFeedbackDelivered, "Ready for review", after.Delivery, false)
		s.maybePublishDeliveryLeadEvent(ctx, after)
		return true
	}
	// Board authoritatively reconciled and fenced this report (e.g., already
	// formally accepted or manually fenced); suppress Harness's fallback notice.
	return true
}

func (s *BoardService) maybePublishDeliveryLeadEvent(ctx context.Context, item assistant.Item) {
	if s == nil || s.host == nil || s.store == nil || item.Project == (protocol.ProjectID{}) || item.ID == 0 {
		return
	}
	charter, hasCharter, err := s.store.ReadCharter(item.Project)
	if err != nil || !hasCharter || charter.Lead == "" || charter.Autonomy == assistant.AutonomyObserve {
		return
	}
	ver := item.WorkRevision
	if ver == 0 {
		ver = item.Revision
	}
	_ = publishLeadEventWake(ctx, s.host, item.Project, "delivery", item.ID, ver)
}

func (s *BoardService) Call(ctx context.Context, caller protocol.NodeID, requestID protocol.RequestID, call protocol.NativeModuleCall) (json.RawMessage, error) {
	out, _, err := s.CallWithEvents(ctx, caller, requestID, call)
	return out, err
}

func isReadOnlyAssistantAction(action string) bool {
	switch action {
	case "board_list", "board_history", "command_center_list", "command_center_index",
		"report_list", "inbox_list", "digest_config_get", "minutes_list", "source_accounts":
		return true
	default:
		return false
	}
}

func (s *BoardService) CallWithEvents(ctx context.Context, _ protocol.NodeID, requestID protocol.RequestID, call protocol.NativeModuleCall) (json.RawMessage, []protocol.Event, error) {
	if call.ReadOnly && !isReadOnlyAssistantAction(call.Action) {
		return nil, nil, permissionDenied("read-only module calls cannot mutate assistant state")
	}
	host, _, ok := native.ModuleCallEnvironment(ctx)
	if !ok || host == nil {
		return nil, nil, permissionDenied("missing module call environment")
	}
	user, err := host.CurrentUser(ctx)
	if err != nil {
		return nil, nil, err
	}
	allowed, err := authorizedProjects(ctx, host)
	if err != nil {
		return nil, nil, err
	}
	nodeID := host.LocalNodeID()
	pinnedProject := call.ProjectID
	projectScoped := call.Scope != protocol.NativeModuleScopeProfile || pinnedProject != (protocol.ProjectID{})
	if projectScoped && pinnedProject == (protocol.ProjectID{}) {
		return nil, nil, permissionDenied("project scope is required")
	}

	changedEvents := func(changed bool) []protocol.Event {
		if !changed {
			return nil
		}
		return []protocol.Event{{Kind: "project_task_work_changed", Data: protocol.EventProjectTaskWorkChangedPayload{}}}
	}
	requireProject := func(id protocol.ProjectID, write bool) error {
		if projectScoped && id != pinnedProject {
			return permissionDenied("project does not match call scope")
		}
		if id == (protocol.ProjectID{}) {
			if !user.Local {
				return permissionDenied("projectless board items are restricted to the local user")
			}
			return nil
		}
		if write {
			if !user.Local {
				return permissionDenied("board writes are restricted to the local user")
			}
			return host.CheckProjectAccess(ctx, id, true)
		}
		if _, ok := allowed[id]; !ok {
			return permissionDenied("project access is unavailable")
		}
		return nil
	}
	requireItemAccess := func(id, expectedRev uint64, write bool) (assistant.Item, error) {
		item, found, err := s.store.Item(id)
		if err != nil {
			return assistant.Item{}, err
		}
		if !found {
			return assistant.Item{}, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "work item is unavailable"}
		}
		if item.Node != nodeID {
			return assistant.Item{}, permissionDenied("work item belongs to another Node")
		}
		if err := requireProject(item.Project, write); err != nil {
			return assistant.Item{}, err
		}
		if expectedRev != 0 && item.Revision != expectedRev {
			return assistant.Item{}, &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: assistant.ErrRevisionConflict.Error()}
		}
		return item, nil
	}

	switch call.Action {
	case "board_list":
		items, _, groups, err := s.store.ReadWithGroups()
		if err != nil {
			return nil, nil, err
		}
		filtered := make([]assistant.Item, 0, len(items))
		for _, it := range items {
			if it.Node != nodeID {
				continue
			}
			if projectScoped && it.Project != pinnedProject {
				continue
			}
			if it.Project == (protocol.ProjectID{}) {
				if !user.Local {
					continue
				}
			} else if _, ok := allowed[it.Project]; !ok {
				continue
			}
			filtered = append(filtered, it)
		}
		visibleGroups := groups
		if !user.Local || projectScoped {
			visibleGroups = nil
		}
		return encodeJSON(struct {
			Items  []assistant.Item  `json:"items"`
			Groups []assistant.Group `json:"groups"`
		}{filtered, visibleGroups}, nil)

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
				if err := requireProject(item.Project, false); err != nil {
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
			AcceptanceCriteria string                 `json:"acceptance_criteria,omitempty"`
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
			Item               uint64             `json:"item"`
			Revision           uint64             `json:"revision"`
			Title              string             `json:"title"`
			Project            protocol.ProjectID `json:"project,omitzero"`
			Description        string             `json:"description,omitempty"`
			AcceptanceCriteria string             `json:"acceptance_criteria,omitempty"`
			Owner              string             `json:"owner,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_edit payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		if err := validateOwnerCatalog(ctx, host, req.Owner, before.Owner); err != nil {
			return nil, nil, err
		}
		item, err := s.store.Edit(req.Item, req.Revision, assistant.Draft{
			Title: req.Title, Node: nodeID, Project: req.Project,
			Description: req.Description, AcceptanceCriteria: req.AcceptanceCriteria, Owner: req.Owner,
		})
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		changed := item.Revision != before.Revision
		if changed && item.Owner != "" && item.Owner != before.Owner {
			s.emitFeedback(ctx, item, protocol.TaskFeedbackAssigned, "Owner updated", "", false)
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
		item, err := s.store.Claim(req.Item, req.Revision, req.Project)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(item, changedEvents(item.Revision != before.Revision))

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
			reconcileInboxTransitionNotices(ctx, host, delta, false)
			if item.NeedsInput == "" {
				removeNeedsInputSchedulesForItem(ctx, host, item.ID, "")
			}
			if before.Status != assistant.Done && item.Status == assistant.Done {
				s.emitFeedback(ctx, item, protocol.TaskFeedbackAccepted, "Accepted", item.ReviewNote, false)
			}
		}
		return encodeJSON(item, changedEvents(changed))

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
		item, delta, err := s.store.DeliverWithDelta(req.Item, req.Revision, req.Text)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		changed := item.Revision != before.Revision
		if changed {
			reconcileInboxTransitionNotices(ctx, host, delta, false)
			removeNeedsInputSchedulesForItem(ctx, host, item.ID, "")
			s.emitFeedback(ctx, item, protocol.TaskFeedbackDelivered, "Ready for review", item.Delivery, false)
		}
		return encodeJSON(item, changedEvents(changed))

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
		item, delta, err := s.store.ReturnWithDelta(req.Item, req.Revision, req.Note)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		changed := item.Revision != before.Revision
		if changed {
			reconcileInboxTransitionNotices(ctx, host, delta, false)
			removeNeedsInputSchedulesForItem(ctx, host, item.ID, "")
			s.emitFeedback(ctx, item, protocol.TaskFeedbackReturned, "Returned for revision", item.ReviewNote, false)
		}
		return encodeJSON(item, changedEvents(changed))

	case "card_accept":
		var req struct {
			Item     uint64 `json:"item"`
			Revision uint64 `json:"revision"`
			Note     string `json:"note,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Item == 0 || req.Revision == 0 {
			return nil, nil, invalidCall("invalid card_accept payload")
		}
		before, err := requireItemAccess(req.Item, req.Revision, true)
		if err != nil {
			return nil, nil, err
		}
		item, delta, err := s.store.AcceptWithDelta(req.Item, req.Revision, req.Note)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		changed := item.Revision != before.Revision
		if changed {
			reconcileInboxTransitionNotices(ctx, host, delta, false)
			removeNeedsInputSchedulesForItem(ctx, host, item.ID, "")
			s.emitFeedback(ctx, item, protocol.TaskFeedbackAccepted, "Accepted", item.ReviewNote, false)
		}
		return encodeJSON(item, changedEvents(changed))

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

	case "command_center_list":
		state, err := s.store.ReadCommandCenterState(nowOrWall(host))
		if err != nil {
			return nil, nil, err
		}
		projectVisible := func(id protocol.ProjectID) bool {
			if projectScoped && id != pinnedProject {
				return false
			}
			if id == (protocol.ProjectID{}) {
				return user.Local
			}
			_, ok := allowed[id]
			return ok
		}
		filteredItems := make([]assistant.Item, 0, len(state.Items))
		for _, it := range state.Items {
			if it.Node != nodeID || !projectVisible(it.Project) {
				continue
			}
			filteredItems = append(filteredItems, it)
		}
		visibleBindings := state.Bindings
		visibleGroups := state.Groups
		var visibleDigest *assistant.OwnerDigestConfig
		var visibleMinutes []assistant.MeetingMinutes
		if !user.Local || projectScoped {
			visibleBindings = nil
			visibleGroups = nil
		} else {
			cfg := state.DigestConfig
			visibleDigest = &cfg
			visibleMinutes = state.Minutes
		}
		filteredCharters := make([]assistant.Charter, 0, len(state.Charters))
		for _, c := range state.Charters {
			if projectVisible(c.Project) {
				filteredCharters = append(filteredCharters, c)
			}
		}
		filteredReports := make([]assistant.Report, 0, len(state.Reports))
		for _, r := range state.Reports {
			if projectVisible(r.Project) {
				filteredReports = append(filteredReports, r)
			}
		}
		slices.SortStableFunc(filteredReports, compareReportsNewestFirst)
		filteredInbox := make([]assistant.InboxItem, 0, len(state.Inbox))
		for _, it := range state.Inbox {
			if projectVisible(it.Project) {
				filteredInbox = append(filteredInbox, it)
			}
		}
		slices.SortStableFunc(filteredInbox, compareInboxOpenNewestFirst)
		filteredWakeUsage := make(map[protocol.ProjectID]int)
		for pid, count := range state.WakeUsage {
			if projectVisible(pid) {
				filteredWakeUsage[pid] = count
			}
		}
		filteredSources := make([]assistant.ProjectSource, 0, len(state.Sources))
		for _, src := range state.Sources {
			if projectVisible(src.Project) {
				filteredSources = append(filteredSources, src)
			}
		}
		filteredTriage := make([]assistant.TriageItem, 0, len(state.TriageItems))
		for _, it := range state.TriageItems {
			if projectVisible(it.Project) {
				filteredTriage = append(filteredTriage, it)
			}
		}
		var standingGrants []protocol.StandingApproval
		if user.Local {
			if rawGrants, grantErr := host.ListStandingApprovals(ctx, nil); grantErr == nil {
				nowMs := nowOrWall(host).UnixMilli()
				for _, g := range filterDispatchStandingGrants(rawGrants, nil, nowMs) {
					if g.Scope.Project != nil && !projectVisible(*g.Scope.Project) {
						continue
					}
					standingGrants = append(standingGrants, g)
				}
			}
		}
		bots := make([]assistant.Bot, 0, len(state.Bots))
		for _, b := range state.Bots {
			if b.VisibleTo(user.ID) {
				bots = append(bots, b)
			}
		}
		return encodeJSON(struct {
			Bots           []assistant.Bot              `json:"bots"`
			Items          []assistant.Item             `json:"items"`
			Bindings       []assistant.Binding          `json:"bindings,omitempty"`
			Groups         []assistant.Group            `json:"groups"`
			Charters       []assistant.Charter          `json:"charters"`
			Reports        []assistant.Report           `json:"reports"`
			Inbox          []assistant.InboxItem        `json:"inbox"`
			DigestConfig   *assistant.OwnerDigestConfig `json:"digest_config,omitempty"`
			WakeUsage      map[protocol.ProjectID]int   `json:"wake_usage,omitempty"`
			Minutes        []assistant.MeetingMinutes   `json:"minutes,omitempty"`
			Sources        []assistant.ProjectSource    `json:"sources,omitempty"`
			Triage         []assistant.TriageItem       `json:"triage,omitempty"`
			StandingGrants []protocol.StandingApproval  `json:"standing_grants,omitempty"`
		}{bots, filteredItems, visibleBindings, visibleGroups, filteredCharters, filteredReports, filteredInbox, visibleDigest, filteredWakeUsage, visibleMinutes, filteredSources, filteredTriage, standingGrants}, nil)

	case "command_center_index":
		projectVisible := func(id protocol.ProjectID) bool {
			if projectScoped && id != pinnedProject {
				return false
			}
			if id == (protocol.ProjectID{}) {
				return user.Local
			}
			_, ok := allowed[id]
			return ok
		}
		allBots, err := s.store.ListBots()
		if err != nil {
			return nil, nil, err
		}
		bots := make([]assistant.Bot, 0, len(allBots))
		for _, b := range allBots {
			if b.VisibleTo(user.ID) {
				bots = append(bots, b)
			}
		}
		allCharters, err := s.store.ListCharters()
		if err != nil {
			return nil, nil, err
		}
		charters := make([]assistant.Charter, 0, len(allCharters))
		for _, c := range allCharters {
			if projectVisible(c.Project) {
				charters = append(charters, c)
			}
		}
		allInbox, err := s.store.ListInbox(protocol.ProjectID{}, false)
		if err != nil {
			return nil, nil, err
		}
		openInbox := make([]assistant.InboxItem, 0, len(allInbox))
		for _, it := range allInbox {
			if projectVisible(it.Project) {
				openInbox = append(openInbox, it)
			}
		}
		slices.SortStableFunc(openInbox, compareInboxOpenNewestFirst)
		return encodeJSON(struct {
			Bots      []assistant.Bot       `json:"bots"`
			Charters  []assistant.Charter   `json:"charters"`
			OpenInbox []assistant.InboxItem `json:"open_inbox"`
		}{bots, charters, openInbox}, nil)

	case "bot_save":
		var req struct {
			Bot              assistant.Bot `json:"bot"`
			ExpectedRevision uint64        `json:"expected_revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil {
			return nil, nil, invalidCall("invalid bot_save payload")
		}
		if projectScoped {
			return nil, nil, permissionDenied("bots are managed in profile scope")
		}
		draft := req.Bot
		if draft.ID == "" {
			// Any user may create a Bot; its creator owns it.
			draft.Owner = user.ID
		} else {
			current, found, err := s.store.ReadBot(draft.ID)
			if err != nil {
				return nil, nil, err
			}
			if !found || !current.VisibleTo(user.ID) {
				return nil, nil, mapStoreErr(assistant.ErrBotNotFound)
			}
			if !current.EditableBy(user.ID, user.Local) {
				return nil, nil, permissionDenied("only the bot's owner can edit it")
			}
			draft.Owner = current.Owner
			if draft.Visibility == "" {
				draft.Visibility = current.Visibility
			}
			if draft.Visibility != current.Visibility && !botOwnedBy(current, user) {
				return nil, nil, permissionDenied("only the bot's owner can change its visibility")
			}
		}
		if draft.Visibility == protocol.ProjectVisibilityPrivate && draft.ID != "" {
			if err := checkPrivateBotLeads(ctx, host, s.store, draft); err != nil {
				return nil, nil, err
			}
		}
		saved, err := s.store.SaveBot(draft, req.ExpectedRevision)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(saved, changedEvents(true))

	case "bot_delete":
		var req struct {
			ID               string `json:"id"`
			ExpectedRevision uint64 `json:"expected_revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.ID == "" || req.ExpectedRevision == 0 {
			return nil, nil, invalidCall("invalid bot_delete payload")
		}
		if projectScoped {
			return nil, nil, permissionDenied("bots are managed in profile scope")
		}
		current, found, err := s.store.ReadBot(req.ID)
		if err != nil {
			return nil, nil, err
		}
		if !found || !current.VisibleTo(user.ID) {
			return nil, nil, mapStoreErr(assistant.ErrBotNotFound)
		}
		if !current.EditableBy(user.ID, user.Local) {
			return nil, nil, permissionDenied("only the bot's owner can delete it")
		}
		if err := s.store.DeleteBot(req.ID, req.ExpectedRevision); err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(struct {
			Deleted bool `json:"deleted"`
		}{true}, changedEvents(true))

	case "charter_save":
		var req struct {
			Project          protocol.ProjectID      `json:"project"`
			ExpectedRevision uint64                  `json:"expected_revision"`
			Lead             string                  `json:"lead"`
			Goal             string                  `json:"goal,omitempty"`
			Autonomy         assistant.Autonomy      `json:"autonomy,omitempty"`
			Brief            assistant.BriefSchedule `json:"brief,omitzero"`
			Heartbeat        int                     `json:"heartbeat,omitempty"`
			DailyWakeLimit   *int                    `json:"daily_wake_limit,omitempty"`
			// ExecutorModel is kept when absent; null or an empty provider or
			// model clears it.
			ExecutorModel json.RawMessage `json:"executor_model,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) {
			return nil, nil, invalidCall("invalid charter_save payload")
		}
		var executorModel *protocol.RoleModel
		executorModelSet := len(req.ExecutorModel) > 0
		if executorModelSet {
			if err := json.Unmarshal(req.ExecutorModel, &executorModel); err != nil {
				return nil, nil, invalidCall("invalid charter executor_model")
			}
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		dailyWakeLimit := 0
		var existingCharter assistant.Charter
		var hasExisting bool
		if req.ExpectedRevision > 0 {
			if existing, ok, readErr := s.store.ReadCharter(req.Project); readErr == nil && ok {
				existingCharter, hasExisting = existing, true
			}
		}
		leadRev, err := validateLeadCatalog(ctx, host, s.store, req.Lead, existingCharter.Lead)
		if err != nil {
			return nil, nil, err
		}
		if !hasExisting || strings.TrimSpace(req.Lead) != existingCharter.Lead {
			if err := checkLeadBotVisible(ctx, host, s.store, user, req.Lead, req.Project); err != nil {
				return nil, nil, err
			}
		}
		if !executorModelSet && hasExisting {
			executorModel = existingCharter.ExecutorModel
		}
		if req.DailyWakeLimit != nil {
			dailyWakeLimit = *req.DailyWakeLimit
		} else if hasExisting {
			dailyWakeLimit = existingCharter.DailyWakeLimit
		}
		var minOrder uint64
		if req.ExpectedRevision == 0 || (hasExisting && strings.TrimSpace(req.Lead) != existingCharter.Lead) {
			watermark, wmErr := host.SessionCreationWatermark(ctx)
			if wmErr != nil {
				return nil, nil, wmErr
			}
			minOrder = watermark
			if hasExisting && existingCharter.Session != (protocol.SessionID{}) {
				if prevSess, sessErr := host.ReadSession(ctx, existingCharter.Session); sessErr == nil && prevSess.CreationOrder > minOrder {
					minOrder = prevSess.CreationOrder
				}
			}
		}
		saved, err := s.store.SaveCharter(assistant.Charter{
			Project:              req.Project,
			Lead:                 req.Lead,
			LeadRevision:         leadRev,
			LeadChangedAt:        nowOrWall(host).UnixMilli(),
			LeadMinCreationOrder: minOrder,
			Goal:                 req.Goal,
			Autonomy:             req.Autonomy,
			Brief:                req.Brief,
			Heartbeat:            req.Heartbeat,
			DailyWakeLimit:       dailyWakeLimit,
			ExecutorModel:        executorModel,
		}, req.ExpectedRevision)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		saved, _ = reconcileCharterAndRecordError(ctx, host, s.store, saved)
		return encodeJSON(saved, changedEvents(true))

	case "charter_bind_session":
		var req struct {
			Project protocol.ProjectID `json:"project"`
			Session protocol.SessionID `json:"session"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || req.Session == (protocol.SessionID{}) {
			return nil, nil, invalidCall("invalid charter_bind_session payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		charter, found, err := s.store.ReadCharter(req.Project)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if !found {
			return nil, nil, mapStoreErr(assistant.ErrCharterNotFound)
		}
		sess, err := host.ReadSession(ctx, req.Session)
		if err != nil {
			return nil, nil, err
		}
		if charter.Session == req.Session {
			if err := sessionMatchesBoundCharter(sess, charter); err != nil {
				return nil, nil, err
			}
		} else {
			if err := sessionEligibleForCharterBind(sess, charter); err != nil {
				return nil, nil, err
			}
		}
		saved, err := s.store.BindCharterSession(req.Project, req.Session)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(saved, changedEvents(true))

	case "charter_delete":
		var req struct {
			Project          protocol.ProjectID `json:"project"`
			ExpectedRevision uint64             `json:"expected_revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || req.ExpectedRevision == 0 {
			return nil, nil, invalidCall("invalid charter_delete payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		dismissed, err := s.store.DeleteCharterDismissed(req.Project, req.ExpectedRevision)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if len(dismissed) > 0 {
			resolveInboxNotices(ctx, host, dismissed...)
		}
		if rmErr := errors.Join(
			reconcileCharterSchedules(ctx, host, assistant.Charter{Project: req.Project}),
			removeNeedsInputSchedulesForProject(ctx, host, req.Project),
		); rmErr != nil {
			slog.Warn("assistant wake: failed removing schedules on charter delete", "project", req.Project.String(), "err", rmErr)
		}
		return encodeJSON(struct {
			Deleted bool `json:"deleted"`
		}{true}, changedEvents(true))

	case "report_list":
		var req struct {
			Project protocol.ProjectID `json:"project,omitzero"`
			Limit   int                `json:"limit,omitempty"`
		}
		if len(call.Input) > 0 {
			if err := json.Unmarshal(call.Input, &req); err != nil {
				return nil, nil, invalidCall("invalid report_list payload")
			}
		}
		if req.Limit < 0 {
			return nil, nil, invalidCall("invalid report_list limit")
		}
		targetProject := req.Project
		if targetProject != (protocol.ProjectID{}) {
			if err := requireProject(targetProject, false); err != nil {
				return nil, nil, err
			}
			reports, err := s.store.ListReports(targetProject, req.Limit)
			if err != nil {
				return nil, nil, err
			}
			return encodeJSON(struct {
				Reports []assistant.Report `json:"reports"`
			}{reports}, nil)
		}
		if projectScoped {
			if err := requireProject(pinnedProject, false); err != nil {
				return nil, nil, err
			}
			reports, err := s.store.ListReports(pinnedProject, req.Limit)
			if err != nil {
				return nil, nil, err
			}
			return encodeJSON(struct {
				Reports []assistant.Report `json:"reports"`
			}{reports}, nil)
		}
		all, err := s.store.ListReports(protocol.ProjectID{}, 0)
		if err != nil {
			return nil, nil, err
		}
		filtered := make([]assistant.Report, 0, len(all))
		for _, r := range all {
			if _, ok := allowed[r.Project]; !ok {
				continue
			}
			filtered = append(filtered, r)
			if req.Limit > 0 && len(filtered) >= req.Limit {
				break
			}
		}
		return encodeJSON(struct {
			Reports []assistant.Report `json:"reports"`
		}{filtered}, nil)

	case "inbox_list":
		var req struct {
			Project       protocol.ProjectID `json:"project,omitzero"`
			IncludeClosed bool               `json:"include_closed,omitempty"`
		}
		if len(call.Input) > 0 {
			if err := json.Unmarshal(call.Input, &req); err != nil {
				return nil, nil, invalidCall("invalid inbox_list payload")
			}
		}
		if req.Project != (protocol.ProjectID{}) {
			if err := requireProject(req.Project, false); err != nil {
				return nil, nil, err
			}
			items, err := s.store.ListInbox(req.Project, req.IncludeClosed)
			if err != nil {
				return nil, nil, err
			}
			return encodeJSON(struct {
				Inbox []assistant.InboxItem `json:"inbox"`
			}{items}, nil)
		}
		if projectScoped {
			if err := requireProject(pinnedProject, false); err != nil {
				return nil, nil, err
			}
			items, err := s.store.ListInbox(pinnedProject, req.IncludeClosed)
			if err != nil {
				return nil, nil, err
			}
			return encodeJSON(struct {
				Inbox []assistant.InboxItem `json:"inbox"`
			}{items}, nil)
		}
		all, err := s.store.ListInbox(protocol.ProjectID{}, req.IncludeClosed)
		if err != nil {
			return nil, nil, err
		}
		filtered := make([]assistant.InboxItem, 0, len(all))
		for _, it := range all {
			if it.Project == (protocol.ProjectID{}) {
				if !user.Local {
					continue
				}
			} else if _, ok := allowed[it.Project]; !ok {
				continue
			}
			filtered = append(filtered, it)
		}
		return encodeJSON(struct {
			Inbox []assistant.InboxItem `json:"inbox"`
		}{filtered}, nil)

	case "inbox_resolve":
		var req struct {
			ID    uint64 `json:"id"`
			State string `json:"state,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.ID == 0 {
			return nil, nil, invalidCall("invalid inbox_resolve payload")
		}
		state := strings.TrimSpace(req.State)
		if state == "" {
			state = assistant.InboxResolved
		}
		all, err := s.store.ListInbox(protocol.ProjectID{}, true)
		if err != nil {
			return nil, nil, err
		}
		idx := slices.IndexFunc(all, func(it assistant.InboxItem) bool { return it.ID == req.ID })
		if idx < 0 {
			return nil, nil, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: fmt.Sprintf("inbox item %d not found", req.ID)}
		}
		if err := requireProject(all[idx].Project, true); err != nil {
			return nil, nil, err
		}
		resolved, err := s.store.ResolveInboxItem(req.ID, state)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		resolveInboxNotices(ctx, host, resolved)
		return encodeJSON(resolved, changedEvents(true))

	case "inbox_reopen":
		var req struct {
			ID uint64 `json:"id"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.ID == 0 {
			return nil, nil, invalidCall("invalid inbox_reopen payload")
		}
		all, err := s.store.ListInbox(protocol.ProjectID{}, true)
		if err != nil {
			return nil, nil, err
		}
		idx := slices.IndexFunc(all, func(it assistant.InboxItem) bool { return it.ID == req.ID })
		if idx < 0 {
			return nil, nil, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: fmt.Sprintf("inbox item %d not found", req.ID)}
		}
		if err := requireProject(all[idx].Project, true); err != nil {
			return nil, nil, err
		}
		reopened, changed, err := s.store.ReopenInboxItem(req.ID)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if changed {
			publishInboxNotice(ctx, host, reopened)
		}
		return encodeJSON(reopened, changedEvents(changed))

	case "inbox_resolve_session":
		var req struct {
			Session protocol.SessionID    `json:"session"`
			Kinds   []assistant.InboxKind `json:"kinds,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Session == (protocol.SessionID{}) {
			return nil, nil, invalidCall("invalid inbox_resolve_session payload")
		}
		if !user.Local {
			return nil, nil, permissionDenied("inbox writes are restricted to the local user")
		}
		if err := host.CheckSessionAccess(ctx, req.Session); err != nil {
			return nil, nil, err
		}
		if projectScoped {
			all, err := s.store.ListInbox(protocol.ProjectID{}, false)
			if err != nil {
				return nil, nil, err
			}
			for _, it := range all {
				if it.Session == req.Session && it.Project != pinnedProject {
					return nil, nil, permissionDenied("session inbox items exceed call project scope")
				}
			}
		}
		resolved, err := s.store.ResolveSessionInbox(req.Session, req.Kinds...)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if len(resolved) > 0 {
			resolveInboxNotices(ctx, host, resolved...)
		}
		return encodeJSON(struct {
			Resolved []assistant.InboxItem `json:"resolved"`
		}{resolved}, changedEvents(len(resolved) > 0))

	case "group_create":
		if projectScoped || !user.Local {
			return nil, nil, permissionDenied("creating assistant groups requires local profile scope")
		}
		var draft assistant.GroupDraft
		if err := json.Unmarshal(call.Input, &draft); err != nil {
			return nil, nil, invalidCall("invalid group_create payload")
		}
		if err := validateGroupMembersCatalog(ctx, host, draft.Members); err != nil {
			return nil, nil, err
		}
		group, err := s.store.CreateGroup(draft)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(group, changedEvents(true))

	case "digest_config_get":
		if projectScoped || !user.Local {
			return nil, nil, permissionDenied("owner digest settings require local profile scope")
		}
		cfg, err := s.store.ReadOwnerDigestConfig()
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(cfg, nil)

	case "digest_config_save":
		if projectScoped || !user.Local {
			return nil, nil, permissionDenied("owner digest settings require local profile scope")
		}
		var req struct {
			ExpectedRevision uint64 `json:"expected_revision"`
			Enabled          bool   `json:"enabled"`
			Weekdays         []int  `json:"weekdays,omitempty"`
			Hour             int    `json:"hour"`
			Minute           int    `json:"minute"`
			Timezone         string `json:"timezone,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil {
			return nil, nil, invalidCall("invalid digest_config_save payload")
		}
		saved, err := s.store.SaveOwnerDigestConfig(assistant.OwnerDigestConfig{
			Enabled:  req.Enabled,
			Weekdays: req.Weekdays,
			Hour:     req.Hour,
			Minute:   req.Minute,
			Timezone: req.Timezone,
		}, req.ExpectedRevision)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if err := reconcileOwnerDigestSchedule(ctx, host, s.store); err != nil {
			slog.Warn("assistant wake: owner digest schedule reconcile failed", "err", err)
		}
		return encodeJSON(saved, changedEvents(true))

	case "group_end_meeting":
		if projectScoped || !user.Local {
			return nil, nil, permissionDenied("ending a group meeting requires local profile scope")
		}
		var req struct {
			Session  protocol.SessionID `json:"session"`
			GroupKey string             `json:"group_key,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Session == (protocol.SessionID{}) {
			return nil, nil, invalidCall("invalid group_end_meeting payload")
		}
		if err := host.CheckSessionAccess(ctx, req.Session); err != nil {
			return nil, nil, err
		}
		groupKey := strings.TrimSpace(req.GroupKey)
		if groupKey == "" {
			return nil, nil, invalidCall("group_key is required for end meeting")
		}
		// A meeting is a named group chat. The built-in Bot chat and owner
		// Bot chats are continuous offices with no meeting to end.
		if !assistant.IsGroupKey(groupKey) {
			return nil, nil, invalidCall("end meeting is only supported for named group chats")
		}
		_, bindings, groups, charters, _, _, err := s.store.ReadCommandCenter()
		if err != nil {
			return nil, nil, err
		}
		if !slices.ContainsFunc(groups, func(g assistant.Group) bool { return g.Key() == groupKey }) {
			return nil, nil, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "group chat not found"}
		}
		if sess, err := host.ReadSession(ctx, req.Session); err != nil {
			return nil, nil, err
		} else if !isNamedGroupChatAssociation(sess.Association) || sess.Association.ID != groupKey {
			return nil, nil, invalidCall("end meeting is only supported for named group chats")
		}
		// Reject known project lead sessions and non-group DM bindings.
		for _, c := range charters {
			if c.Session == req.Session {
				return nil, nil, invalidCall("end meeting is only supported for group chats")
			}
		}
		for _, b := range bindings {
			if b.Session == req.Session && b.Target != "sailry" && !assistant.IsGroupKey(b.Target) {
				return nil, nil, invalidCall("end meeting is only supported for group chats")
			}
		}
		input := protocol.DefaultConversationInput()
		input.Text = endMeetingPrompt()
		var idemKey string
		if requestID != (protocol.RequestID{}) {
			idemKey = truncateUTF8("end-meeting:"+req.Session.String()+":"+requestID.String(), 256)
		}
		turnID, err := host.QueueModuleTurn(ctx, native.ModuleTurn{
			Session:        req.Session,
			Message:        input,
			Origin:         endMeetingOrigin(),
			IdempotencyKey: idemKey,
			AutoStart:      true,
		})
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(struct {
			OK      bool               `json:"ok"`
			Session protocol.SessionID `json:"session"`
			Turn    protocol.TurnID    `json:"turn"`
		}{true, req.Session, turnID}, nil)

	case "minutes_list":
		if projectScoped || !user.Local {
			return nil, nil, permissionDenied("meeting minutes require local profile scope")
		}
		var req struct {
			Session       string `json:"session,omitempty"`
			IncludeClosed bool   `json:"include_closed,omitempty"`
		}
		if len(call.Input) > 0 {
			if err := json.Unmarshal(call.Input, &req); err != nil {
				return nil, nil, invalidCall("invalid minutes_list payload")
			}
		}
		var sessionID protocol.SessionID
		if raw := strings.TrimSpace(req.Session); raw != "" {
			if err := sessionID.UnmarshalText([]byte(raw)); err != nil || sessionID == (protocol.SessionID{}) {
				return nil, nil, invalidCall("invalid minutes_list session")
			}
			if err := host.CheckSessionAccess(ctx, sessionID); err != nil {
				return nil, nil, err
			}
		}
		minutes, err := s.store.ListMeetingMinutes(sessionID, req.IncludeClosed)
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(struct {
			Minutes []assistant.MeetingMinutes `json:"minutes"`
		}{minutes}, nil)

	case "minutes_confirm":
		if projectScoped || !user.Local {
			return nil, nil, permissionDenied("confirming meeting minutes requires local profile scope")
		}
		var req struct {
			ID             uint64   `json:"id"`
			TodoIDs        []uint64 `json:"todo_ids,omitempty"`
			DefaultProject string   `json:"default_project,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.ID == 0 {
			return nil, nil, invalidCall("invalid minutes_confirm payload")
		}
		var defaultProject protocol.ProjectID
		if raw := strings.TrimSpace(req.DefaultProject); raw != "" {
			parsed, err := protocol.ParseProjectID(raw)
			if err != nil || parsed == (protocol.ProjectID{}) {
				return nil, nil, invalidCall("invalid default project ID")
			}
			defaultProject = parsed
		}
		if defaultProject != (protocol.ProjectID{}) {
			if err := requireProject(defaultProject, true); err != nil {
				return nil, nil, err
			}
		}
		existing, found, err := s.store.ReadMeetingMinutes(req.ID)
		if err != nil {
			return nil, nil, err
		}
		if !found {
			return nil, nil, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: assistant.ErrMeetingMinutesNotFound.Error()}
		}
		selected := make(map[uint64]bool, len(req.TodoIDs))
		for _, tid := range req.TodoIDs {
			selected[tid] = true
		}
		for _, td := range existing.Todos {
			if !selected[td.ID] {
				continue
			}
			proj := td.Project
			if proj == (protocol.ProjectID{}) {
				proj = defaultProject
			}
			if err := requireProject(proj, true); err != nil {
				return nil, nil, err
			}
			if err := validateOwnerCatalog(ctx, host, td.Owner, ""); err != nil {
				return nil, nil, err
			}
		}
		confirmed, created, err := s.store.ConfirmMeetingMinutes(req.ID, nodeID, req.TodoIDs, defaultProject, user.ID.String())
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		for _, item := range created {
			if item.Owner != "" {
				s.emitFeedback(ctx, item, protocol.TaskFeedbackAssigned, "Assigned", "", false)
			}
		}
		return encodeJSON(struct {
			Minutes assistant.MeetingMinutes `json:"minutes"`
			Created []assistant.Item         `json:"created"`
		}{confirmed, created}, changedEvents(true))

	case "minutes_dismiss":
		if projectScoped || !user.Local {
			return nil, nil, permissionDenied("dismissing meeting minutes requires local profile scope")
		}
		var req struct {
			ID uint64 `json:"id"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.ID == 0 {
			return nil, nil, invalidCall("invalid minutes_dismiss payload")
		}
		dismissed, err := s.store.DismissMeetingMinutes(req.ID)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(dismissed, changedEvents(true))

	case "source_accounts":
		if !user.Local {
			return nil, nil, permissionDenied("connector accounts are restricted to the local user")
		}
		accounts, err := host.ListConnectorAccounts(ctx)
		if err != nil {
			return nil, nil, err
		}
		if accounts == nil {
			accounts = []native.ConnectorAccountSummary{}
		}
		return encodeJSON(struct {
			Accounts []native.ConnectorAccountSummary `json:"accounts"`
		}{accounts}, nil)

	case "source_save":
		var req struct {
			ID               string                      `json:"id,omitempty"`
			Project          protocol.ProjectID          `json:"project"`
			ExpectedRevision uint64                      `json:"expected_revision"`
			Kind             assistant.SourceKind        `json:"kind"`
			Account          protocol.ConnectorAccountID `json:"account"`
			Enabled          bool                        `json:"enabled"`
			Owner            string                      `json:"owner,omitempty"`
			Repo             string                      `json:"repo,omitempty"`
			Branch           string                      `json:"branch,omitempty"`
			IncludeIssues    bool                        `json:"include_issues,omitempty"`
			IncludePRs       bool                        `json:"include_prs,omitempty"`
			IncludeCI        bool                        `json:"include_ci,omitempty"`
			Labels           []string                    `json:"labels,omitempty"`
			SentryOrg        string                      `json:"sentry_org,omitempty"`
			SentryProject    string                      `json:"sentry_project,omitempty"`
			SentryQuery      string                      `json:"sentry_query,omitempty"`
			TwoWay           assistant.SourceTwoWay      `json:"two_way,omitzero"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) {
			return nil, nil, invalidCall("invalid source_save payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		if req.Enabled || req.ExpectedRevision == 0 {
			accounts, err := host.ListConnectorAccounts(ctx)
			if err != nil {
				return nil, nil, err
			}
			var found *native.ConnectorAccountSummary
			for i := range accounts {
				if accounts[i].ID == req.Account {
					found = &accounts[i]
					break
				}
			}
			if found == nil {
				return nil, nil, invalidCall("selected connector account is unavailable")
			}
			if !connectorAccountMatchesSource(*found, req.Kind) {
				return nil, nil, invalidCall("selected connector account does not match source kind")
			}
		}
		saved, err := s.store.SaveProjectSource(assistant.ProjectSource{
			ID:            req.ID,
			Project:       req.Project,
			Kind:          req.Kind,
			Account:       req.Account,
			Enabled:       req.Enabled,
			Owner:         req.Owner,
			Repo:          req.Repo,
			Branch:        req.Branch,
			IncludeIssues: req.IncludeIssues,
			IncludePRs:    req.IncludePRs,
			IncludeCI:     req.IncludeCI,
			Labels:        req.Labels,
			SentryOrg:     req.SentryOrg,
			SentryProject: req.SentryProject,
			SentryQuery:   req.SentryQuery,
			TwoWay:        req.TwoWay,
		}, req.ExpectedRevision)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(saved, changedEvents(true))

	case "source_delete":
		var req struct {
			Project          protocol.ProjectID `json:"project"`
			ID               string             `json:"id"`
			ExpectedRevision uint64             `json:"expected_revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || strings.TrimSpace(req.ID) == "" || req.ExpectedRevision == 0 {
			return nil, nil, invalidCall("invalid source_delete payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		if err := s.store.DeleteProjectSource(req.Project, req.ID, req.ExpectedRevision); err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(struct {
			Deleted bool `json:"deleted"`
		}{true}, changedEvents(true))

	case "source_poll_now":
		var req struct {
			Project  protocol.ProjectID `json:"project"`
			SourceID string             `json:"source_id,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) {
			return nil, nil, invalidCall("invalid source_poll_now payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		pollRes := pollProjectSources(ctx, host, s, req.Project, nowOrWall(host), req.SourceID)
		sources, err := s.store.ListProjectSources(req.Project)
		if err != nil {
			return nil, nil, err
		}
		triage, err := s.store.ListTriageItems(req.Project, true)
		if err != nil {
			return nil, nil, err
		}
		return encodeJSON(struct {
			Polled       int                       `json:"polled"`
			NewOrChanged int                       `json:"new_or_changed"`
			Sources      []assistant.ProjectSource `json:"sources"`
			Triage       []assistant.TriageItem    `json:"triage"`
			Errors       map[string]string         `json:"errors,omitempty"`
		}{
			Polled:       pollRes.Polled,
			NewOrChanged: len(pollRes.NewOrChanged),
			Sources:      sources,
			Triage:       triage,
			Errors:       pollRes.Errors,
		}, changedEvents(pollRes.Polled > 0))

	case "triage_promote":
		var req struct {
			Project            protocol.ProjectID `json:"project"`
			ID                 uint64             `json:"id"`
			Title              string             `json:"title,omitempty"`
			Description        string             `json:"description,omitempty"`
			AcceptanceCriteria string             `json:"acceptance_criteria,omitempty"`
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

	default:
		return nil, nil, invalidCall(fmt.Sprintf("unsupported assistant action %q", call.Action))
	}
}

// validateLeadCatalog accepts a Bot of this Node as a project lead. A legacy
// team or role lead is kept only while it is unchanged, until the Node
// migrates it to a Bot.
func validateLeadCatalog(ctx context.Context, host native.Host, store *assistant.Store, lead, previous string) (uint64, error) {
	lead = strings.TrimSpace(lead)
	if botID, ok := assistant.LeadBotID(lead); ok {
		if botID == assistant.DefaultBotID {
			return 0, nil
		}
		bot, found, err := store.ReadBot(botID)
		if err != nil {
			return 0, err
		}
		if !found {
			return 0, invalidCall("selected project lead bot is unavailable")
		}
		return bot.Revision, nil
	}
	if lead != previous {
		return 0, invalidCall("a project lead must be a bot")
	}
	kind, id, ok := strings.Cut(lead, ":")
	if !ok || id == "" {
		return 0, invalidCall("invalid project lead")
	}
	switch kind {
	case "team":
		teams, err := host.ListTeams(ctx)
		if err != nil {
			return 0, err
		}
		for _, t := range teams {
			if t.ID.String() == id {
				return t.Revision, nil
			}
		}
		return 0, invalidCall("selected project lead team is unavailable")
	case "role":
		roles, err := host.ListRoles(ctx)
		if err != nil {
			return 0, err
		}
		for _, r := range roles {
			if r.ID.String() == id {
				return r.Revision, nil
			}
		}
		return 0, invalidCall("selected project lead role is unavailable")
	default:
		return 0, invalidCall("invalid project lead")
	}
}

func validateOwnerCatalog(ctx context.Context, host native.Host, owner, previous string) error {
	owner = strings.TrimSpace(owner)
	if owner == "" || owner == "self" || owner == previous {
		return nil
	}
	kind, id, ok := strings.Cut(owner, ":")
	if !ok || id == "" {
		return invalidCall("invalid work item owner")
	}
	switch kind {
	case "team":
		teams, err := host.ListTeams(ctx)
		if err != nil {
			return err
		}
		for _, t := range teams {
			if t.ID.String() == id {
				return nil
			}
		}
		return invalidCall("selected team owner is unavailable")
	case "role":
		roles, err := host.ListRoles(ctx)
		if err != nil {
			return err
		}
		for _, r := range roles {
			if r.ID.String() == id {
				return nil
			}
		}
		return invalidCall("selected role owner is unavailable")
	default:
		return invalidCall("invalid work item owner")
	}
}

func validateGroupMembersCatalog(ctx context.Context, host native.Host, members []assistant.GroupMember) error {
	if len(members) == 0 {
		return nil
	}
	teams, err := host.ListTeams(ctx)
	if err != nil {
		return err
	}
	roles, err := host.ListRoles(ctx)
	if err != nil {
		return err
	}
	teamIDs := make(map[string]bool, len(teams))
	for _, t := range teams {
		teamIDs[t.ID.String()] = true
	}
	roleIDs := make(map[string]bool, len(roles))
	for _, r := range roles {
		roleIDs[r.ID.String()] = true
	}
	for _, m := range members {
		switch m.Kind {
		case assistant.GroupMemberTeam:
			if !teamIDs[m.ID] {
				return invalidCall("selected group team member is unavailable")
			}
		case assistant.GroupMemberRole:
			if !roleIDs[m.ID] {
				return invalidCall("selected group role member is unavailable")
			}
		default:
			return invalidCall("invalid group member kind")
		}
	}
	return nil
}

type authorizedProjectsLookup interface {
	authorizedProjects() map[protocol.ProjectID]string
}

func authorizedProjects(ctx context.Context, host native.Host) (map[protocol.ProjectID]string, error) {
	if lookup, ok := host.(authorizedProjectsLookup); ok {
		return lookup.authorizedProjects(), nil
	}
	catalog, err := host.ReadProjectCatalog(ctx)
	if err != nil {
		return nil, err
	}
	projects := make(map[protocol.ProjectID]string, len(catalog.Projects))
	for _, p := range catalog.Projects {
		projects[p.ID] = p.Name
	}
	return projects, nil
}

func encodeJSON(v any, events []protocol.Event) (json.RawMessage, []protocol.Event, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, nil, err
	}
	return raw, events, nil
}

func invalidCall(msg string) error {
	return &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: msg}
}

func permissionDenied(msg string) error {
	return &protocol.Fault{Code: protocol.ErrorCodePermissionDenied, Message: msg}
}

func mapStoreErr(err error) error {
	var fault *protocol.Fault
	if errors.As(err, &fault) {
		return err
	}
	switch {
	case errors.Is(err, assistant.ErrCharterNotFound), errors.Is(err, assistant.ErrMeetingMinutesNotFound), errors.Is(err, assistant.ErrBotNotFound),
		errors.Is(err, assistant.ErrSourceNotFound), errors.Is(err, assistant.ErrTriageItemNotFound):
		return &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: err.Error()}
	case errors.Is(err, assistant.ErrSourceLimitExceeded):
		return &protocol.Fault{Code: protocol.ErrorCodeLimitExceeded, Message: err.Error()}
	case errors.Is(err, assistant.ErrRevisionConflict), errors.Is(err, assistant.ErrAssignmentConflict), errors.Is(err, assistant.ErrExecutionProjectLocked),
		errors.Is(err, assistant.ErrBotLeadsProjects):
		return &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: err.Error()}
	default:
		return &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: err.Error()}
	}
}

// nodeNoticeSink delivers high-signal task feedback events as durable Node
// notifications so Desktop/Mobile users see actionable alerts without polling.
type nodeNoticeSink struct {
	host native.Host
}

func (s nodeNoticeSink) EmitTaskFeedback(ctx context.Context, ev protocol.TaskFeedbackEvent) error {
	var heading, zhHeading string
	var kind protocol.NotificationKind
	switch ev.Kind {
	case protocol.TaskFeedbackNeedsInput:
		heading, zhHeading, kind = "Waiting for reply", "等你回复", protocol.NotificationKindWarning
	case protocol.TaskFeedbackDelivered:
		heading, zhHeading, kind = "Ready for review", "待你验收", protocol.NotificationKindInfo
	case protocol.TaskFeedbackLateDelivery:
		heading, zhHeading, kind = "New delivery, not yet accepted", "有新交付，尚未验收", protocol.NotificationKindWarning
	default:
		return nil
	}
	msg := ev.Detail
	if msg == "" {
		msg = ev.Summary
	}
	if runes := []rune(msg); len(runes) > 200 {
		msg = string(runes[:200]) + "…"
	}
	title := strings.TrimSpace(ev.Title)
	if title == "" {
		title = heading
	}
	title = truncateUTF8(title, 512)
	if title == "" {
		title = heading
	}
	draft := protocol.NotificationDraft{
		Title:   title,
		Message: msg,
		Kind:    kind,
		Presentation: &protocol.NotificationPresentation{
			Heading: heading,
			Locales: map[string]string{"zh-CN": zhHeading},
		},
	}
	if ev.Session != (protocol.SessionID{}) {
		sess := ev.Session
		draft.Session = &sess
	}
	_, err := s.host.PublishNotification(ctx, draft)
	return err
}
