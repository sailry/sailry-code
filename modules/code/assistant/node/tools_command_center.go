package assistantnode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func decodeStrictArgs(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		trimmed = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return invalidCall("invalid tool arguments: " + err.Error())
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return invalidCall("invalid tool arguments: trailing data")
	}
	return nil
}

func toolFaultResult(err error) native.ToolResult {
	var fault *protocol.Fault
	if errors.As(err, &fault) {
		return native.ToolResult{Failure: fault}
	}
	return native.ToolResult{Failure: mapStoreErr(err).(*protocol.Fault)}
}

func requireLocalUser(ctx context.Context, host native.Host) error {
	if host == nil {
		return nil
	}
	user, err := host.CurrentUser(ctx)
	if err != nil {
		return err
	}
	if !user.Local {
		return permissionDenied("this action is restricted to the local user")
	}
	return nil
}

func buildPostProjectReportTool(
	spec native.ToolSpec,
	host native.Host,
	svc *BoardService,
	inv *native.AgentInvocation,
	projectID protocol.ProjectID,
) (native.Tool, error) {
	spec.ReadOnly = true
	spec.DiscussionAllowed = true
	return native.BuildCustomTool(spec, "", func(ctx context.Context, call native.ToolRequest) native.ToolResult {
		if svc == nil || svc.store == nil || host == nil {
			return toolFaultResult(permissionDenied("assistant command center is unavailable"))
		}
		if err := requireLocalUser(ctx, host); err != nil {
			return toolFaultResult(err)
		}
		if err := host.CheckProjectAccess(ctx, projectID, false); err != nil {
			return toolFaultResult(err)
		}
		var req struct {
			Kind    string   `json:"kind"`
			Health  string   `json:"health"`
			Summary string   `json:"summary"`
			Done    []string `json:"done"`
			Doing   []string `json:"doing"`
			Risks   []string `json:"risks"`
			Next    []string `json:"next"`
			Items   []uint64 `json:"items"`
		}
		if err := decodeStrictArgs(call.Arguments, &req); err != nil {
			return toolFaultResult(err)
		}
		nodeID := host.LocalNodeID()
		if len(req.Items) > 0 {
			itemsByID, err := svc.store.ItemsByIDs(req.Items)
			if err != nil {
				return toolFaultResult(err)
			}
			for _, itemID := range req.Items {
				it, found := itemsByID[itemID]
				if !found || it.Node != nodeID || it.Project != projectID {
					return toolFaultResult(invalidCall(fmt.Sprintf("task #%d does not belong to this project", itemID)))
				}
			}
		}
		kind := strings.TrimSpace(req.Kind)
		var (
			advanceCursor  bool
			cursorSnapshot *assistant.BriefCursorSnapshot
			wakeEventID    string
			wakeKind       string
		)
		if kind == assistant.ReportKindBrief && isBriefWakeTurn(inv) {
			advanceCursor = true
			wakeKind = wakeHandledKindBrief
			eventID := extractBriefWakeEventID(inv)
			var turnID protocol.TurnID
			if inv != nil {
				turnID = inv.Run.Turn
				if turnID == (protocol.TurnID{}) {
					turnID = inv.Turn.ID
				}
			}
			if pending, ok, lookupErr := svc.store.LookupPendingBriefWake(projectID, eventID, turnID); lookupErr == nil && ok {
				wakeEventID = pending.EventID
				cursorSnapshot = &assistant.BriefCursorSnapshot{
					RecordCursor: pending.RecordCursor,
					InboxCursor:  pending.InboxCursor,
				}
			} else if eventID != "" {
				wakeEventID = eventID
			}
		}
		report, charter, inboxItem, closedBriefs, _, err := svc.store.PostReportWithSnapshot(assistant.Report{
			Project: projectID,
			Kind:    kind,
			Health:  assistant.Health(strings.TrimSpace(req.Health)),
			Summary: req.Summary,
			Done:    req.Done,
			Doing:   req.Doing,
			Risks:   req.Risks,
			Next:    req.Next,
			Items:   req.Items,
			Session: inv.Session.ID,
			At:      host.Now().UnixMilli(),
		}, advanceCursor, cursorSnapshot, wakeEventID, wakeKind)
		if err != nil {
			return toolFaultResult(err)
		}
		if len(closedBriefs) > 0 {
			resolveInboxNotices(ctx, host, closedBriefs...)
		}
		if inboxItem != nil {
			publishInboxNotice(ctx, host, *inboxItem)
		}
		return native.ToolResult{Value: struct {
			Report  assistant.Report     `json:"report"`
			Charter assistant.Charter    `json:"charter"`
			Inbox   *assistant.InboxItem `json:"inbox,omitempty"`
		}{report, charter, inboxItem}}
	})
}

func buildEscalateToOwnerTool(
	spec native.ToolSpec,
	host native.Host,
	svc *BoardService,
	inv *native.AgentInvocation,
	projectID protocol.ProjectID,
) (native.Tool, error) {
	spec.ReadOnly = true
	spec.DiscussionAllowed = true
	return native.BuildCustomTool(spec, "", func(ctx context.Context, call native.ToolRequest) native.ToolResult {
		if svc == nil || svc.store == nil || host == nil {
			return toolFaultResult(permissionDenied("assistant command center is unavailable"))
		}
		if err := requireLocalUser(ctx, host); err != nil {
			return toolFaultResult(err)
		}
		if err := host.CheckProjectAccess(ctx, projectID, false); err != nil {
			return toolFaultResult(err)
		}
		var req struct {
			Kind    string   `json:"kind"`
			Title   string   `json:"title"`
			Body    string   `json:"body"`
			Options []string `json:"options"`
			Item    uint64   `json:"item"`
			Key     string   `json:"key"`
		}
		if err := decodeStrictArgs(call.Arguments, &req); err != nil {
			return toolFaultResult(err)
		}
		kind := assistant.InboxKind(strings.TrimSpace(req.Kind))
		if kind != assistant.InboxDecision && kind != assistant.InboxBlocked {
			return toolFaultResult(invalidCall("escalation kind must be decision or blocked"))
		}
		if req.Item != 0 {
			it, found, err := svc.store.Item(req.Item)
			if err != nil {
				return toolFaultResult(err)
			}
			if !found || it.Node != host.LocalNodeID() || it.Project != projectID {
				return toolFaultResult(invalidCall(fmt.Sprintf("task #%d does not belong to this project", req.Item)))
			}
		}
		var beforeRec, beforeInb uint64
		trackHeartbeat := isHeartbeatWakeTurn(inv)
		if trackHeartbeat {
			beforeRec, beforeInb, _ = svc.store.ProjectChangeCursors(projectID)
		}
		item, created, changed, err := svc.store.UpsertEscalation(assistant.InboxItem{
			Key:       req.Key,
			Kind:      kind,
			Project:   projectID,
			Item:      req.Item,
			Session:   inv.Session.ID,
			Title:     req.Title,
			Body:      req.Body,
			Options:   req.Options,
			CreatedAt: host.Now().UnixMilli(),
		})
		if err != nil {
			return toolFaultResult(err)
		}
		if trackHeartbeat {
			_ = svc.store.SyncHeartbeatCursorAfterSelfMutation(projectID, beforeRec, beforeInb)
		}
		if created || changed {
			publishInboxNotice(ctx, host, item)
		}
		return native.ToolResult{Value: struct {
			Item    assistant.InboxItem `json:"item"`
			Created bool                `json:"created"`
		}{item, created}}
	})
}

func isLeadResolvableKind(kind assistant.InboxKind) bool {
	return kind == assistant.InboxDecision || kind == assistant.InboxBlocked
}

func buildResolveEscalationTool(
	spec native.ToolSpec,
	host native.Host,
	svc *BoardService,
	inv *native.AgentInvocation,
	projectID protocol.ProjectID,
) (native.Tool, error) {
	spec.ReadOnly = true
	spec.DiscussionAllowed = true
	return native.BuildCustomTool(spec, "", func(ctx context.Context, call native.ToolRequest) native.ToolResult {
		if svc == nil || svc.store == nil || host == nil {
			return toolFaultResult(permissionDenied("assistant command center is unavailable"))
		}
		if err := requireLocalUser(ctx, host); err != nil {
			return toolFaultResult(err)
		}
		if err := host.CheckProjectAccess(ctx, projectID, false); err != nil {
			return toolFaultResult(err)
		}
		var req struct {
			ID  uint64 `json:"id"`
			Key string `json:"key"`
		}
		if err := decodeStrictArgs(call.Arguments, &req); err != nil {
			return toolFaultResult(err)
		}
		req.Key = strings.TrimSpace(req.Key)
		if req.ID == 0 && req.Key == "" {
			return toolFaultResult(invalidCall("id or key is required"))
		}
		var sessionID protocol.SessionID
		if inv != nil {
			sessionID = inv.Session.ID
		}
		scopedKey := ""
		if req.Key != "" {
			scopedKey = assistant.EscalationInboxKey(projectID, sessionID, req.Key)
		}
		allInbox, err := svc.store.ListInbox(protocol.ProjectID{}, true)
		if err != nil {
			return toolFaultResult(err)
		}
		if req.ID != 0 {
			idx := slices.IndexFunc(allInbox, func(it assistant.InboxItem) bool { return it.ID == req.ID })
			if idx < 0 {
				return toolFaultResult(&protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: fmt.Sprintf("inbox item %d not found", req.ID)})
			}
			target := allInbox[idx]
			if target.Project != projectID {
				return toolFaultResult(permissionDenied("inbox item does not belong to this project"))
			}
			if !isLeadResolvableKind(target.Kind) {
				return toolFaultResult(permissionDenied("leads can only resolve decision or blocked escalations"))
			}
			if req.Key != "" && target.Key != req.Key && target.Key != scopedKey {
				return toolFaultResult(invalidCall("inbox item key does not match id"))
			}
			resolved, err := svc.store.ResolveInboxItem(req.ID, assistant.InboxResolved)
			if err != nil {
				return toolFaultResult(err)
			}
			resolveInboxNotices(ctx, host, resolved)
			return native.ToolResult{Value: struct {
				Resolved []assistant.InboxItem `json:"resolved"`
			}{[]assistant.InboxItem{resolved}}}
		}

		var targetIDs []uint64
		var foreignMatch bool
		var disallowedKind bool
		for _, it := range allInbox {
			if it.State != assistant.InboxOpen {
				continue
			}
			exact := it.Key == req.Key
			scoped := it.Project == projectID && scopedKey != "" && it.Key == scopedKey
			if !exact && !scoped {
				continue
			}
			if it.Project != projectID {
				foreignMatch = true
				continue
			}
			if !isLeadResolvableKind(it.Kind) {
				disallowedKind = true
				continue
			}
			targetIDs = append(targetIDs, it.ID)
		}
		if len(targetIDs) == 0 {
			if disallowedKind {
				return toolFaultResult(permissionDenied("leads can only resolve decision or blocked escalations"))
			}
			if foreignMatch {
				return toolFaultResult(permissionDenied("inbox item does not belong to this project"))
			}
		}
		resolved := make([]assistant.InboxItem, 0, len(targetIDs))
		for _, id := range targetIDs {
			it, err := svc.store.ResolveInboxItem(id, assistant.InboxResolved)
			if err != nil {
				return toolFaultResult(err)
			}
			resolved = append(resolved, it)
		}
		if len(resolved) > 0 {
			resolveInboxNotices(ctx, host, resolved...)
		}
		return native.ToolResult{Value: struct {
			Resolved []assistant.InboxItem `json:"resolved"`
		}{resolved}}
	})
}

func buildMessageProjectLeadTool(
	spec native.ToolSpec,
	host native.Host,
	svc *BoardService,
	inv *native.AgentInvocation,
	scope projectScope,
) (native.Tool, error) {
	spec.ReadOnly = false
	spec.Concurrent = false
	spec.DiscussionAllowed = true
	tool, err := native.BuildCustomTool(spec, "", func(ctx context.Context, call native.ToolRequest) native.ToolResult {
		if svc == nil || svc.store == nil || host == nil {
			return toolFaultResult(permissionDenied("assistant command center is unavailable"))
		}
		if err := requireLocalUser(ctx, host); err != nil {
			return toolFaultResult(err)
		}
		var req struct {
			Project string `json:"project"`
			Message string `json:"message"`
		}
		if err := decodeStrictArgs(call.Arguments, &req); err != nil {
			return toolFaultResult(err)
		}
		projectID, err := protocol.ParseProjectID(strings.TrimSpace(req.Project))
		if err != nil || projectID == (protocol.ProjectID{}) {
			return toolFaultResult(invalidCall("invalid project ID"))
		}
		if !scope.allows(projectID) {
			return toolFaultResult(permissionDenied("this Bot does not lead that project"))
		}
		if err := host.CheckProjectAccess(ctx, projectID, true); err != nil {
			return toolFaultResult(err)
		}
		msg := strings.TrimSpace(req.Message)
		if msg == "" {
			return toolFaultResult(invalidCall("message is required"))
		}
		if len(msg) > maxBotLeadMessageBytes {
			return toolFaultResult(invalidCall(fmt.Sprintf("message exceeds %d bytes", maxBotLeadMessageBytes)))
		}
		charter, ok, err := svc.store.ReadCharter(projectID)
		if err != nil {
			return toolFaultResult(err)
		}
		if !ok || charter.Lead == "" {
			return toolFaultResult(&protocol.Fault{
				Code:    protocol.ErrorCodeNotFound,
				Message: "this project does not have a configured project lead yet",
			})
		}
		var turnStr string
		if inv != nil && inv.Run.Turn != (protocol.TurnID{}) {
			turnStr = inv.Run.Turn.String()
		}
		idemKey := truncateUTF8(fmt.Sprintf("bot-lead:%s:%s:%s", turnStr, strings.TrimSpace(call.ID), projectID.String()), 256)
		sessionID, turnID, err := queueLeadTurn(ctx, host, svc, charter, msg, botLeadOrigin(), idemKey)
		if err != nil {
			return toolFaultResult(err)
		}
		return native.ToolResult{Value: struct {
			OK      bool               `json:"ok"`
			Project protocol.ProjectID `json:"project"`
			Session protocol.SessionID `json:"session"`
			Turn    protocol.TurnID    `json:"turn"`
			Lead    string             `json:"lead"`
		}{
			OK:      true,
			Project: projectID,
			Session: sessionID,
			Turn:    turnID,
			Lead:    charter.Lead,
		}}
	})
	if err != nil {
		return native.Tool{}, err
	}
	// Keep ReadOnly=false so Harness treats this as a write tool (withheld from
	// read-only roles and never run concurrently), while skipping interactive
	// approval prompts in Bot discussions.
	tool.Approval = false
	return tool, nil
}

func buildProposeMeetingMinutesTool(
	spec native.ToolSpec,
	host native.Host,
	svc *BoardService,
	inv *native.AgentInvocation,
) (native.Tool, error) {
	spec.ReadOnly = true
	spec.DiscussionAllowed = true
	return native.BuildCustomTool(spec, "", func(ctx context.Context, call native.ToolRequest) native.ToolResult {
		if svc == nil || svc.store == nil || host == nil {
			return toolFaultResult(permissionDenied("assistant command center is unavailable"))
		}
		if err := requireLocalUser(ctx, host); err != nil {
			return toolFaultResult(err)
		}
		if inv == nil || inv.Session.ID == (protocol.SessionID{}) || !isNamedGroupChatAssociation(inv.Session.Association) {
			return toolFaultResult(permissionDenied("meeting minutes are available only in named group chats"))
		}
		var req struct {
			Title     string   `json:"title"`
			Summary   string   `json:"summary"`
			Decisions []string `json:"decisions"`
			Todos     []struct {
				Title              string `json:"title"`
				Description        string `json:"description"`
				AcceptanceCriteria string `json:"acceptance_criteria"`
				Project            string `json:"project"`
				Owner              string `json:"owner"`
			} `json:"todos"`
		}
		if err := decodeStrictArgs(call.Arguments, &req); err != nil {
			return toolFaultResult(err)
		}
		todos := make([]assistant.ProposedTodo, 0, len(req.Todos))
		for i, raw := range req.Todos {
			var projectID protocol.ProjectID
			if pStr := strings.TrimSpace(raw.Project); pStr != "" {
				parsed, err := protocol.ParseProjectID(pStr)
				if err != nil || parsed == (protocol.ProjectID{}) {
					return toolFaultResult(invalidCall(fmt.Sprintf("proposed todo %d has an invalid project ID", i+1)))
				}
				if err := host.CheckProjectAccess(ctx, parsed, false); err != nil {
					return toolFaultResult(err)
				}
				projectID = parsed
			}
			owner := strings.TrimSpace(raw.Owner)
			if owner != "" {
				if err := validateOwnerCatalog(ctx, host, owner, ""); err != nil {
					return toolFaultResult(err)
				}
			}
			todos = append(todos, assistant.ProposedTodo{
				Title:              raw.Title,
				Description:        raw.Description,
				AcceptanceCriteria: raw.AcceptanceCriteria,
				Project:            projectID,
				Owner:              owner,
			})
		}
		saved, err := svc.store.SaveMeetingMinutes(assistant.MeetingMinutes{
			Session:   inv.Session.ID,
			GroupKey:  inv.Session.Association.ID,
			Title:     req.Title,
			Summary:   req.Summary,
			Decisions: req.Decisions,
			Todos:     todos,
			CreatedAt: nowOrWall(host).UnixMilli(),
		})
		if err != nil {
			return toolFaultResult(err)
		}
		return native.ToolResult{Value: struct {
			Minutes              assistant.MeetingMinutes `json:"minutes"`
			AwaitingConfirmation bool                     `json:"awaiting_confirmation"`
		}{
			Minutes:              saved,
			AwaitingConfirmation: true,
		}}
	})
}

func buildListProjectReportsTool(
	spec native.ToolSpec,
	host native.Host,
	svc *BoardService,
	scope projectScope,
) (native.Tool, error) {
	spec.ReadOnly = true
	spec.Concurrent = true
	spec.DiscussionAllowed = true
	return native.BuildCustomTool(spec, "", func(ctx context.Context, call native.ToolRequest) native.ToolResult {
		if svc == nil || svc.store == nil || host == nil {
			return toolFaultResult(permissionDenied("assistant command center is unavailable"))
		}
		var req struct {
			Project string `json:"project"`
			Limit   int    `json:"limit"`
		}
		if err := decodeStrictArgs(call.Arguments, &req); err != nil {
			return toolFaultResult(err)
		}
		allowed, err := authorizedProjects(ctx, host)
		if err != nil {
			return toolFaultResult(err)
		}
		return readProjectReportsFor(svc, scope.filter(allowed), nowOrWall(host), req.Project, req.Limit)
	})
}

func readProjectReportsFor(
	svc *BoardService,
	allowed map[protocol.ProjectID]string,
	now time.Time,
	projectArg string,
	limit int,
) native.ToolResult {
	if limit == 0 {
		limit = 5
	}
	if limit < 1 || limit > 20 {
		return toolFaultResult(invalidCall("limit must be between 1 and 20"))
	}
	var filterProject protocol.ProjectID
	if p := strings.TrimSpace(projectArg); p != "" {
		parsed, err := protocol.ParseProjectID(p)
		if err != nil || parsed == (protocol.ProjectID{}) {
			return toolFaultResult(invalidCall("invalid project ID"))
		}
		if _, ok := allowed[parsed]; !ok {
			return toolFaultResult(permissionDenied("project access is unavailable"))
		}
		filterProject = parsed
	}

	_, _, _, charters, reports, inbox, err := svc.store.ReadCommandCenter()
	if err != nil {
		return toolFaultResult(err)
	}

	type projectReportView struct {
		Project        protocol.ProjectID `json:"project"`
		Name           string             `json:"name"`
		Charter        *assistant.Charter `json:"charter,omitempty"`
		OpenInboxCount int                `json:"open_inbox_count"`
		Reports        []assistant.Report `json:"reports"`
	}

	byProject := make(map[protocol.ProjectID]*projectReportView)
	order := make([]protocol.ProjectID, 0, len(charters))
	ensure := func(pid protocol.ProjectID) *projectReportView {
		if v, ok := byProject[pid]; ok {
			return v
		}
		v := &projectReportView{Project: pid, Name: allowed[pid], Reports: []assistant.Report{}}
		byProject[pid] = v
		order = append(order, pid)
		return v
	}

	for _, c := range charters {
		if filterProject != (protocol.ProjectID{}) && c.Project != filterProject {
			continue
		}
		if _, ok := allowed[c.Project]; !ok {
			continue
		}
		cc := c
		v := ensure(c.Project)
		v.Charter = &cc
	}
	if filterProject != (protocol.ProjectID{}) {
		ensure(filterProject)
	}

	slices.SortStableFunc(reports, compareReportsNewestFirst)
	for _, r := range reports {
		if filterProject != (protocol.ProjectID{}) && r.Project != filterProject {
			continue
		}
		if _, ok := allowed[r.Project]; !ok {
			continue
		}
		v := ensure(r.Project)
		if len(v.Reports) < limit {
			v.Reports = append(v.Reports, r)
		}
	}
	for _, it := range inbox {
		if it.State != assistant.InboxOpen {
			continue
		}
		if filterProject != (protocol.ProjectID{}) && it.Project != filterProject {
			continue
		}
		if _, ok := allowed[it.Project]; !ok {
			continue
		}
		ensure(it.Project).OpenInboxCount++
	}

	projects := make([]projectReportView, 0, len(order))
	for _, pid := range order {
		projects = append(projects, *byProject[pid])
	}
	return native.ToolResult{Value: struct {
		GeneratedAt int64               `json:"generated_at"`
		Projects    []projectReportView `json:"projects"`
	}{
		GeneratedAt: now.UnixMilli(),
		Projects:    projects,
	}}
}

func compareReportsNewestFirst(a, b assistant.Report) int {
	if a.At != b.At {
		if a.At > b.At {
			return -1
		}
		return 1
	}
	if a.ID != b.ID {
		if a.ID > b.ID {
			return -1
		}
		return 1
	}
	return 0
}

func compareInboxOpenNewestFirst(a, b assistant.InboxItem) int {
	aOpen, bOpen := a.State == assistant.InboxOpen, b.State == assistant.InboxOpen
	if aOpen != bOpen {
		if aOpen {
			return -1
		}
		return 1
	}
	if a.CreatedAt != b.CreatedAt {
		if a.CreatedAt > b.CreatedAt {
			return -1
		}
		return 1
	}
	if a.ID != b.ID {
		if a.ID > b.ID {
			return -1
		}
		return 1
	}
	return 0
}

func nowOrWall(host native.Host) time.Time {
	if host != nil {
		return host.Now()
	}
	return time.Now()
}

func buildListTriageItemsTool(
	spec native.ToolSpec,
	host native.Host,
	svc *BoardService,
	leadProject protocol.ProjectID,
	scope projectScope,
) (native.Tool, error) {
	spec.ReadOnly = true
	spec.Concurrent = true
	spec.DiscussionAllowed = true
	return native.BuildCustomTool(spec, "", func(ctx context.Context, call native.ToolRequest) native.ToolResult {
		if svc == nil || svc.store == nil || host == nil {
			return toolFaultResult(permissionDenied("assistant command center is unavailable"))
		}
		var req struct {
			Project string `json:"project"`
			Status  string `json:"status"`
			Limit   int    `json:"limit"`
		}
		if err := decodeStrictArgs(call.Arguments, &req); err != nil {
			return toolFaultResult(err)
		}
		statusFilter := strings.TrimSpace(req.Status)
		if statusFilter == "" {
			statusFilter = assistant.TriageOpen
		}
		switch statusFilter {
		case assistant.TriageOpen, assistant.TriagePromoted, assistant.TriageDismissed, "all":
		default:
			return toolFaultResult(invalidCall("status must be open, promoted, dismissed, or all"))
		}
		limit := req.Limit
		if limit == 0 {
			limit = 50
		}
		if limit < 1 || limit > 100 {
			return toolFaultResult(invalidCall("limit must be between 1 and 100"))
		}

		var filterProject protocol.ProjectID
		var allowed map[protocol.ProjectID]string
		if leadProject != (protocol.ProjectID{}) {
			if err := host.CheckProjectAccess(ctx, leadProject, false); err != nil {
				return toolFaultResult(err)
			}
			if raw := strings.TrimSpace(req.Project); raw != "" {
				parsed, err := protocol.ParseProjectID(raw)
				if err != nil || parsed != leadProject {
					return toolFaultResult(permissionDenied("triage query project does not match the project lead scope"))
				}
			}
			filterProject = leadProject
		} else {
			var err error
			allowed, err = authorizedProjects(ctx, host)
			if err != nil {
				return toolFaultResult(err)
			}
			allowed = scope.filter(allowed)
			if raw := strings.TrimSpace(req.Project); raw != "" {
				parsed, err := protocol.ParseProjectID(raw)
				if err != nil || parsed == (protocol.ProjectID{}) {
					return toolFaultResult(invalidCall("invalid project ID"))
				}
				if _, ok := allowed[parsed]; !ok {
					return toolFaultResult(permissionDenied("project access is unavailable"))
				}
				filterProject = parsed
			}
		}

		includeClosed := statusFilter != assistant.TriageOpen
		rawItems, err := svc.store.ListTriageItems(filterProject, includeClosed)
		if err != nil {
			return toolFaultResult(err)
		}
		filtered := make([]assistant.TriageItem, 0, len(rawItems))
		for _, it := range rawItems {
			if leadProject == (protocol.ProjectID{}) && filterProject == (protocol.ProjectID{}) {
				if _, ok := allowed[it.Project]; !ok {
					continue
				}
			}
			if statusFilter != "all" && it.Status != statusFilter {
				continue
			}
			filtered = append(filtered, it)
		}
		total := len(filtered)
		if len(filtered) > limit {
			filtered = filtered[:limit]
		}
		return native.ToolResult{Value: struct {
			Items []assistant.TriageItem `json:"items"`
			Total int                    `json:"total"`
		}{Items: filtered, Total: total}}
	})
}

func buildTriageExternalItemTool(
	spec native.ToolSpec,
	host native.Host,
	svc *BoardService,
	inv *native.AgentInvocation,
	leadProject protocol.ProjectID,
	scope projectScope,
) (native.Tool, error) {
	// Keep ReadOnly=false (declared write tool in tools.json) and Approval=false
	// (matching create_project_todo in Bot/Lead discussions); write gating is
	// enforced structurally in ToolsForTurn (observe autonomy, End meeting, plan
	// mode, read-only role) and re-checked inside this handler.
	spec.ReadOnly = false
	spec.Concurrent = false
	spec.DiscussionAllowed = true
	tool, err := native.BuildCustomTool(spec, "", func(ctx context.Context, call native.ToolRequest) native.ToolResult {
		if svc == nil || svc.store == nil || host == nil {
			return toolFaultResult(permissionDenied("assistant command center is unavailable"))
		}
		if err := requireLocalUser(ctx, host); err != nil {
			return toolFaultResult(err)
		}
		var req struct {
			Project            string `json:"project"`
			ID                 uint64 `json:"id"`
			Action             string `json:"action"`
			Title              string `json:"title"`
			Description        string `json:"description"`
			AcceptanceCriteria string `json:"acceptance_criteria"`
			Owner              string `json:"owner"`
		}
		if err := decodeStrictArgs(call.Arguments, &req); err != nil {
			return toolFaultResult(err)
		}
		if req.ID == 0 {
			return toolFaultResult(invalidCall("triage item id is required"))
		}
		action := strings.TrimSpace(req.Action)
		if action != "promote" && action != "dismiss" {
			return toolFaultResult(invalidCall("action must be promote or dismiss"))
		}

		var targetProject protocol.ProjectID
		if leadProject != (protocol.ProjectID{}) {
			if raw := strings.TrimSpace(req.Project); raw != "" {
				parsed, err := protocol.ParseProjectID(raw)
				if err != nil || parsed != leadProject {
					return toolFaultResult(permissionDenied("triage project does not match the project lead scope"))
				}
			}
			if err := host.CheckProjectAccess(ctx, leadProject, true); err != nil {
				return toolFaultResult(err)
			}
			charter, ok, err := svc.store.ReadCharter(leadProject)
			if err != nil {
				return toolFaultResult(err)
			}
			if !ok || charter.Autonomy == assistant.AutonomyObserve {
				return toolFaultResult(permissionDenied("observe autonomy does not permit triaging external items"))
			}
			targetProject = leadProject
		} else {
			existing, found, err := svc.store.ReadTriageItem(req.ID)
			if err != nil {
				return toolFaultResult(err)
			}
			if !found {
				return toolFaultResult(&protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: assistant.ErrTriageItemNotFound.Error()})
			}
			if raw := strings.TrimSpace(req.Project); raw != "" {
				parsed, err := protocol.ParseProjectID(raw)
				if err != nil || parsed != existing.Project {
					return toolFaultResult(permissionDenied("triage item does not belong to the specified project"))
				}
			}
			if !scope.allows(existing.Project) {
				return toolFaultResult(permissionDenied("this Bot does not lead that project"))
			}
			if err := host.CheckProjectAccess(ctx, existing.Project, true); err != nil {
				return toolFaultResult(err)
			}
			targetProject = existing.Project
		}

		switch action {
		case "promote":
			if err := validateOwnerCatalog(ctx, host, req.Owner, ""); err != nil {
				return toolFaultResult(err)
			}
			var beforeRec, beforeInb uint64
			trackHeartbeat := isHeartbeatWakeTurn(inv)
			if trackHeartbeat {
				beforeRec, beforeInb, _ = svc.store.ProjectChangeCursors(targetProject)
			}
			triageItem, card, err := svc.store.PromoteTriageItem(
				targetProject, req.ID, host.LocalNodeID(), req.Owner, "",
				req.Title, req.Description, req.AcceptanceCriteria,
			)
			if err != nil {
				return toolFaultResult(err)
			}
			if trackHeartbeat {
				_ = svc.store.SyncHeartbeatCursorAfterSelfMutation(targetProject, beforeRec, beforeInb)
			}
			if card.Owner != "" {
				svc.emitFeedback(ctx, card, protocol.TaskFeedbackAssigned, "Assigned", "", false)
			}
			return native.ToolResult{Value: struct {
				Triage assistant.TriageItem `json:"triage"`
				Item   assistant.Item       `json:"item"`
			}{Triage: triageItem, Item: card}}

		case "dismiss":
			dismissed, err := svc.store.DismissTriageItem(targetProject, req.ID)
			if err != nil {
				return toolFaultResult(err)
			}
			return native.ToolResult{Value: struct {
				Triage assistant.TriageItem `json:"triage"`
			}{Triage: dismissed}}
		}
		return toolFaultResult(invalidCall("unsupported triage action"))
	})
	if err != nil {
		return native.Tool{}, err
	}
	tool.Approval = false
	return tool, nil
}
