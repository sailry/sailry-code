package tasksnode

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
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
		if report.Kind == assistant.ReportKindBrief {
			scheduleLeadReport(ctx, host, charter.Lead)
		}
		charter.AcceptanceCommands = ""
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

func buildListProjectReportsTool(
	spec native.ToolSpec,
	host native.Host,
	svc *BoardService,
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
		return readProjectReportsFor(svc, allowed, nowOrWall(host), req.Project, req.Limit)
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

	if filterProject == (protocol.ProjectID{}) {
		ids := make([]protocol.ProjectID, 0, len(allowed))
		for id := range allowed {
			ids = append(ids, id)
		}
		slices.SortFunc(ids, func(a, b protocol.ProjectID) int { return strings.Compare(a.String(), b.String()) })
		for _, id := range ids {
			ensure(id)
		}
	}
	for _, c := range charters {
		if filterProject != (protocol.ProjectID{}) && c.Project != filterProject {
			continue
		}
		if _, ok := allowed[c.Project]; !ok {
			continue
		}
		cc := c
		cc.AcceptanceCommands = ""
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

// resolveTriageProjectInput matches a project argument that may be either a
// canonical project UUID or a unique case-insensitive project name (with optional @).
func resolveTriageProjectInput(raw string, allowed map[protocol.ProjectID]string) (protocol.ProjectID, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return protocol.ProjectID{}, invalidCall("invalid project ID")
	}
	if parsed, err := protocol.ParseProjectID(trimmed); err == nil && parsed != (protocol.ProjectID{}) {
		if _, ok := allowed[parsed]; !ok {
			return protocol.ProjectID{}, permissionDenied("project access is unavailable")
		}
		return parsed, nil
	}
	matchByName := func(candidate string) (protocol.ProjectID, int) {
		if candidate == "" {
			return protocol.ProjectID{}, 0
		}
		var matched protocol.ProjectID
		var count int
		for id, name := range allowed {
			if strings.EqualFold(strings.TrimSpace(name), candidate) {
				matched = id
				count++
			}
		}
		return matched, count
	}
	if id, count := matchByName(trimmed); count == 1 {
		return id, nil
	} else if count > 1 {
		return protocol.ProjectID{}, invalidCall("ambiguous project name; pass the project ID")
	}
	if stripped, hasAt := strings.CutPrefix(trimmed, "@"); hasAt {
		stripped = strings.TrimSpace(stripped)
		if id, count := matchByName(stripped); count == 1 {
			return id, nil
		} else if count > 1 {
			return protocol.ProjectID{}, invalidCall("ambiguous project name; pass the project ID")
		}
	}
	return protocol.ProjectID{}, invalidCall("invalid project ID")
}

func matchesProjectInput(ctx context.Context, host native.Host, target protocol.ProjectID, raw string, leadScoped bool) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	if parsed, err := protocol.ParseProjectID(trimmed); err == nil {
		return parsed == target
	}
	allowed, err := authorizedProjects(ctx, host)
	if err != nil {
		return false
	}
	if leadScoped {
		name, ok := allowed[target]
		if !ok {
			return false
		}
		name = strings.TrimSpace(name)
		if strings.EqualFold(name, trimmed) {
			return true
		}
		if stripped, hasAt := strings.CutPrefix(trimmed, "@"); hasAt {
			stripped = strings.TrimSpace(stripped)
			return stripped != "" && strings.EqualFold(name, stripped)
		}
		return false
	}
	matched, err := resolveTriageProjectInput(trimmed, allowed)
	return err == nil && matched == target
}

func buildListTriageItemsTool(
	spec native.ToolSpec,
	host native.Host,
	svc *BoardService,
	leadProject protocol.ProjectID,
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
				if !matchesProjectInput(ctx, host, leadProject, raw, true) {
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
			if raw := strings.TrimSpace(req.Project); raw != "" {
				parsed, err := resolveTriageProjectInput(raw, allowed)
				if err != nil {
					return toolFaultResult(err)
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

// triageDetailToolMaxBytes bounds the third-party detail one tool call adds
// to the model's context.
const triageDetailToolMaxBytes = 24 * 1024

func buildReadTriageDetailTool(
	spec native.ToolSpec,
	host native.Host,
	svc *BoardService,
	leadProject protocol.ProjectID,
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
			ID      uint64 `json:"id"`
		}
		if err := decodeStrictArgs(call.Arguments, &req); err != nil {
			return toolFaultResult(err)
		}
		if req.ID == 0 {
			return toolFaultResult(invalidCall("triage item id is required"))
		}
		item, found, err := svc.store.ReadTriageItem(req.ID)
		if err != nil {
			return toolFaultResult(err)
		}
		notFound := &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: assistant.ErrTriageItemNotFound.Error()}
		if !found {
			return toolFaultResult(notFound)
		}
		if leadProject != (protocol.ProjectID{}) && item.Project != leadProject {
			return toolFaultResult(notFound)
		}
		if raw := strings.TrimSpace(req.Project); raw != "" {
			if !matchesProjectInput(ctx, host, item.Project, raw, leadProject != (protocol.ProjectID{})) {
				return toolFaultResult(permissionDenied("triage item does not belong to the specified project"))
			}
		}
		if err := host.CheckProjectAccess(ctx, item.Project, false); err != nil {
			return toolFaultResult(err)
		}
		detail, warning, err := svc.ReadTriageDetail(ctx, host, item.Project, item.ID, false)
		if err != nil {
			return toolFaultResult(err)
		}
		return native.ToolResult{Value: struct {
			ID      uint64 `json:"id"`
			Project string `json:"project"`
			Status  string `json:"status"`
			URL     string `json:"url,omitempty"`
			Live    bool   `json:"live"`
			Warning string `json:"warning,omitempty"`
			Detail  string `json:"detail"`
		}{
			ID: item.ID, Project: item.Project.String(), Status: item.Status, URL: item.Ref.URL,
			Live: detail.Live, Warning: warning, Detail: formatTriageDetailForModel(item, detail),
		}}
	})
}

// formatTriageDetailForModel renders a normalized detail as plain text inside
// one untrusted data block, trimmed to triageDetailToolMaxBytes.
func formatTriageDetailForModel(item assistant.TriageItem, detail assistant.TriageDetail) string {
	var b strings.Builder
	label := cmp.Or(item.Ref.Key, item.Ref.ID)
	fmt.Fprintf(&b, "[%s/%s] %s %s\n", item.Ref.Provider, item.Ref.Kind, label, item.Title)
	if item.Author != "" {
		fmt.Fprintf(&b, "Author: %s\n", item.Author)
	}
	if len(item.Labels) > 0 {
		fmt.Fprintf(&b, "Labels: %s\n", strings.Join(item.Labels, ", "))
	}
	for _, fact := range detail.Facts {
		if value := strings.TrimSpace(fact.Value); value != "" {
			fmt.Fprintf(&b, "%s: %s\n", fact.Label, value)
		}
	}
	if body := strings.TrimSpace(detail.BodyMarkdown); body != "" {
		b.WriteString("\n")
		b.WriteString(body)
		b.WriteString("\n")
	}
	for _, sec := range detail.Sections {
		b.WriteString("\n")
		if sec.Title != "" {
			fmt.Fprintf(&b, "## %s\n", sec.Title)
		}
		switch sec.Kind {
		case assistant.TriageDetailSectionCode:
			b.WriteString(strings.TrimSpace(sec.Code))
			b.WriteString("\n")
		case assistant.TriageDetailSectionKV:
			for _, kv := range sec.Items {
				fmt.Fprintf(&b, "- %s: %s\n", kv.Key, compactLine(kv.Value, 300))
			}
		case assistant.TriageDetailSectionTimeline:
			for _, ev := range sec.Events {
				head := strings.Join(slices.DeleteFunc([]string{ev.Time, ev.Author, ev.Kind, ev.Title}, func(s string) bool { return strings.TrimSpace(s) == "" }), " · ")
				fmt.Fprintf(&b, "- %s", head)
				if body := compactLine(ev.Body, 600); body != "" {
					fmt.Fprintf(&b, ": %s", body)
				}
				b.WriteString("\n")
			}
		default:
			b.WriteString(strings.TrimSpace(sec.Markdown))
			b.WriteString("\n")
		}
	}
	const open, closing = "<untrusted_external_data>\n", "\n</untrusted_external_data>"
	text := escapeUntrustedExternal(strings.TrimSpace(b.String()))
	if limit := triageDetailToolMaxBytes - len(open) - len(closing); len(text) > limit {
		const suffix = "\n... (truncated)"
		text = assistant.TruncateUTF8Bytes(text, limit-len(suffix)) + suffix
	}
	return open + text + closing
}

// directTriageProjects identifies projects authorized for unapproved
// triage_external_item calls on module-initiated turns (project lead sessions
// and Inbox hand-off turns scoped strictly to their handed-off project).
func directTriageProjects(svc *BoardService, inv *native.AgentInvocation, leadProject protocol.ProjectID, leadKey string) map[protocol.ProjectID]bool {
	if svc == nil || svc.store == nil {
		return nil
	}
	if leadProject != (protocol.ProjectID{}) {
		return map[protocol.ProjectID]bool{leadProject: true}
	}
	if handoffProj, _, ok := parseTriageHandoffSender(inv); ok && strings.TrimSpace(leadKey) != "" {
		ch, found, err := svc.store.ReadCharter(handoffProj)
		if err == nil && found && strings.TrimSpace(ch.Lead) == strings.TrimSpace(leadKey) && ch.Autonomy != assistant.AutonomyObserve {
			return map[protocol.ProjectID]bool{handoffProj: true}
		}
	}
	return nil
}

func buildTriageExternalItemTool(
	spec native.ToolSpec,
	host native.Host,
	svc *BoardService,
	inv *native.AgentInvocation,
	leadProject protocol.ProjectID,
) (native.Tool, error) {
	return buildTriageExternalItemToolWithLeadKey(spec, host, svc, inv, leadProject, "")
}

func buildTriageExternalItemToolWithLeadKey(
	spec native.ToolSpec,
	host native.Host,
	svc *BoardService,
	inv *native.AgentInvocation,
	leadProject protocol.ProjectID,
	leadKey string,
) (native.Tool, error) {
	direct := directTriageProjects(svc, inv, leadProject, leadKey)
	spec.ReadOnly = false
	spec.Concurrent = false
	spec.DiscussionAllowed = true
	tool, err := native.BuildCustomTool(spec, "", func(ctx context.Context, call native.ToolRequest) native.ToolResult {
		if inv != nil && inv.Turn.Roles.GroupObserver {
			return toolFaultResult(permissionDenied("only the designated group participant can act on this message"))
		}
		if svc == nil || svc.store == nil || host == nil {
			return toolFaultResult(permissionDenied("assistant command center is unavailable"))
		}
		if err := requireLocalUser(ctx, host); err != nil {
			return toolFaultResult(err)
		}
		var req struct {
			Project            string   `json:"project"`
			ID                 uint64   `json:"id"`
			Action             string   `json:"action"`
			Title              string   `json:"title"`
			Description        string   `json:"description"`
			AcceptanceCriteria []string `json:"acceptance_criteria"`
			Owner              string   `json:"owner"`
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
		var charter assistant.Charter
		var hasCharter bool
		if leadProject != (protocol.ProjectID{}) {
			if raw := strings.TrimSpace(req.Project); raw != "" {
				if !matchesProjectInput(ctx, host, leadProject, raw, true) {
					return toolFaultResult(permissionDenied("triage project does not match the project lead scope"))
				}
			}
			if err := host.CheckProjectAccess(ctx, leadProject, true); err != nil {
				return toolFaultResult(err)
			}
			var err error
			charter, hasCharter, err = svc.store.ReadCharter(leadProject)
			if err != nil {
				return toolFaultResult(err)
			}
			if !hasCharter || charter.Autonomy == assistant.AutonomyObserve {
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
				if !matchesProjectInput(ctx, host, existing.Project, raw, false) {
					return toolFaultResult(permissionDenied("triage item does not belong to the specified project"))
				}
			}
			if err := host.CheckProjectAccess(ctx, existing.Project, true); err != nil {
				return toolFaultResult(err)
			}
			charter, hasCharter, err = svc.store.ReadCharter(existing.Project)
			if err != nil {
				return toolFaultResult(err)
			}
			if hasCharter && charter.Autonomy == assistant.AutonomyObserve {
				return toolFaultResult(permissionDenied("observe autonomy does not permit triaging external items"))
			}
			targetProject = existing.Project
		}

		if isTriageHandoffTurn(inv) && leadProject == (protocol.ProjectID{}) {
			handoffProj, handoffID, ok := parseTriageHandoffSender(inv)
			if !ok || targetProject != handoffProj || req.ID != handoffID {
				return toolFaultResult(permissionDenied("triage hand-off is scoped to its handed-off feedback item"))
			}
			if !hasCharter || strings.TrimSpace(leadKey) == "" || strings.TrimSpace(charter.Lead) != strings.TrimSpace(leadKey) {
				return toolFaultResult(permissionDenied("triage project is not led by this contact"))
			}
		}
		switch action {
		case "promote":
			resolvedOwner, err := resolveOwnerCatalog(ctx, host, inv, req.Owner)
			if err != nil {
				return toolFaultResult(err)
			}
			var beforeRec, beforeInb uint64
			trackHeartbeat := isHeartbeatWakeTurn(inv)
			if trackHeartbeat {
				beforeRec, beforeInb, _ = svc.store.ProjectChangeCursors(targetProject)
			}
			sourceGroup := ""
			if strings.HasPrefix(strings.TrimSpace(leadKey), "team:") {
				sourceGroup = strings.TrimSpace(leadKey)
				// Tasks promoted by a group coordinator stay owned by the group lead
				// (unless the user explicitly @mentioned a member Bot directly).
				groupLeadOwner := sourceGroup
				teamIDStr := strings.TrimPrefix(sourceGroup, "team:")
				if teams, terr := host.ListTeams(ctx); terr == nil {
					for _, t := range teams {
						if t.ID.String() == teamIDStr && t.Lead != nil {
							groupLeadOwner = "role:" + t.Lead.String()
							break
						}
					}
				}
				resolvedOwner = groupLeadOwner
			}
			triageItem, card, err := svc.store.PromoteTriageItemInGroup(
				targetProject, req.ID, host.LocalNodeID(), resolvedOwner, sourceGroup, "",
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
	// Promoting a triage item only files a Todo card and dismissing only closes
	// triage noise — neither executes code or external mutations, so owner Bot,
	// Squad, and Sailry chats run it directly without an approval popup.
	tool.Approval = false
	if inv != nil && inv.Run.TurnOrigin != nil && len(direct) == 0 {
		tool.Approval = true
	}
	return tool, nil
}
