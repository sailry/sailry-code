package tasksnode

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type inboxScope struct {
	lead    bool
	project protocol.ProjectID
	contact string
	inv     *native.AgentInvocation
}

// Only interactive, top-level project conversations get the project reader.
// Delegated work, automation and private contacts have separate tool sets.
func projectInboxTools(host native.Host, inv *native.AgentInvocation) ([]native.Tool, error) {
	if inv == nil || inv.ProjectTask != nil || inv.ChildRole != nil || inv.Assistant != nil || inv.Run.TurnOrigin != nil {
		return nil, nil
	}
	s := inv.Session
	if s.Project == nil || *s.Project == (protocol.ProjectID{}) || s.Association != nil || s.Delegation != nil || s.ProjectTask != nil || s.Archived ||
		s.Config.Resource != nil || s.Config.Assistant != nil || inv.Turn.Config.Resource != nil || inv.Turn.Config.Assistant != nil {
		return nil, nil
	}
	svc, ok := boardServiceFor(host)
	if !ok || svc == nil || svc.store == nil {
		return nil, nil
	}
	catalog, err := loadCatalog()
	if err != nil {
		return nil, err
	}
	var tools []native.Tool
	for _, spec := range catalog.Tools {
		if spec.Name != "list_inbox_items" && spec.Name != "read_inbox_detail" {
			continue
		}
		tool, err := buildInboxTool(spec, host, svc, inboxScope{project: *s.Project})
		if err != nil {
			return nil, err
		}
		tools = append(tools, tool)
	}
	return tools, nil
}

type inboxRow struct {
	Key      string             `json:"key"`
	Tab      string             `json:"tab"`
	Kind     string             `json:"kind"`
	State    string             `json:"state"`
	Project  protocol.ProjectID `json:"project,omitzero"`
	Title    string             `json:"title"`
	At       int64              `json:"at"`
	Item     uint64             `json:"item,omitempty"`
	notice   *assistant.InboxItem
	feedback *assistant.TriageItem
}

type inboxPage struct {
	Items []inboxRow `json:"items"`
	Total int        `json:"total"`
}

type inboxDetail struct {
	inboxRow
	Detail  string `json:"detail"`
	Live    bool   `json:"live"`
	Warning string `json:"warning,omitempty"`
}

func buildInboxTool(spec native.ToolSpec, host native.Host, svc *BoardService, scope inboxScope) (native.Tool, error) {
	return native.BuildCustomTool(spec, "", func(ctx context.Context, call native.ToolRequest) native.ToolResult {
		if host == nil || svc == nil || svc.store == nil {
			return toolFaultResult(permissionDenied("inbox is unavailable"))
		}
		var key string
		var req struct {
			Tab    string `json:"tab"`
			Offset int    `json:"offset"`
			Limit  int    `json:"limit"`
		}
		if spec.Name == "read_inbox_detail" {
			var input struct {
				Key string `json:"key"`
			}
			if err := decodeStrictArgs(call.Arguments, &input); err != nil {
				return toolFaultResult(err)
			}
			key = strings.TrimSpace(input.Key)
			if key == "" {
				return toolFaultResult(invalidCall("an inbox key is required"))
			}
		} else {
			if err := decodeStrictArgs(call.Arguments, &req); err != nil {
				return toolFaultResult(err)
			}
			req.Tab = cmp.Or(req.Tab, "open")
			switch req.Tab {
			case "open", "pending", "confirm", "processed", "all":
			default:
				return toolFaultResult(invalidCall("invalid inbox tab"))
			}
			req.Limit = cmp.Or(req.Limit, 30)
			if req.Offset < 0 || req.Limit < 1 || req.Limit > 100 {
				return toolFaultResult(invalidCall("invalid inbox offset or limit"))
			}
		}
		rows, err := scope.rows(ctx, host, svc)
		if err != nil {
			return toolFaultResult(err)
		}
		if key != "" {
			for _, row := range rows {
				if row.Key != key {
					continue
				}
				result := inboxDetail{inboxRow: row}
				if t := row.feedback; t != nil {
					detail, warning, err := svc.ReadTriageDetail(ctx, host, t.Project, t.ID, false)
					if err != nil {
						return toolFaultResult(err)
					}
					result.Detail, result.Live, result.Warning = formatTriageDetailForModel(*t, detail), detail.Live, warning
				} else {
					m := row.notice
					body := m.Body
					for i, opt := range m.Options {
						body += fmt.Sprintf("\n%d. %s", i+1, opt)
					}
					result.Detail = "<untrusted_external_data>" + escapeUntrustedExternal(body) + "</untrusted_external_data>"
				}
				return native.ToolResult{Value: result}
			}
			return toolFaultResult(&protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "inbox item is unavailable"})
		}
		rows = slices.DeleteFunc(rows, func(r inboxRow) bool {
			if req.Tab == "open" {
				return r.Tab == "processed"
			}
			return req.Tab != "all" && r.Tab != req.Tab
		})
		slices.SortFunc(rows, func(a, b inboxRow) int {
			if d := cmp.Compare(b.At, a.At); d != 0 {
				return d
			}
			return cmp.Compare(a.Key, b.Key)
		})
		start := min(req.Offset, len(rows))
		return native.ToolResult{Value: inboxPage{Items: rows[start:min(start+req.Limit, len(rows))], Total: len(rows)}}
	})
}

// Lists and direct lookups use the same snapshot and visibility checks. Notice
// and feedback IDs are independent, so keys match the desktop's two namespaces.
func (scope inboxScope) rows(ctx context.Context, host native.Host, svc *BoardService) ([]inboxRow, error) {
	var contact contactIdentity
	if scope.inv != nil {
		current, err := liveContact(ctx, host, scope.inv)
		if err != nil {
			return nil, err
		}
		if current.key == "" || current.key != scope.contact || current.groupObserver {
			return nil, permissionDenied("contact changed")
		}
		contact = current
	}
	user, err := host.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	projects, err := authorizedProjects(ctx, host)
	if err != nil {
		return nil, err
	}
	pinned := scope.project != (protocol.ProjectID{})
	bc := boardCallCtx{s: svc, ctx: ctx, host: host, user: user, allowed: projects, nodeID: host.LocalNodeID(), projectScoped: pinned, pinnedProject: scope.project}
	st, err := svc.store.ReadCommandCenterState(nowOrWall(host))
	if err != nil {
		return nil, err
	}
	tasks := make(map[uint64]assistant.Item, len(st.Items))
	for _, it := range st.Items {
		tasks[it.ID] = it
	}
	type sourceKey struct {
		project protocol.ProjectID
		id      string
	}
	sources := make(map[sourceKey]*assistant.ProjectSource, len(st.Sources))
	for i := range st.Sources {
		src := &st.Sources[i]
		sources[sourceKey{src.Project, src.ID}] = src
	}
	leads := make(map[protocol.ProjectID]string, len(st.Charters))
	for _, charter := range st.Charters {
		leads[charter.Project] = assistant.NormalizeContactKey(charter.Lead)
	}
	checked := map[protocol.ProjectID]bool{}
	visible := func(project protocol.ProjectID, source, recipient string, linkedTask bool) bool {
		if !bc.projectVisible(project) {
			return false
		}
		if project != (protocol.ProjectID{}) {
			if _, ok := checked[project]; !ok {
				checked[project] = host.CheckProjectAccess(ctx, project, false) == nil
			}
			if !checked[project] {
				return false
			}
		}
		src := sources[sourceKey{project, source}]
		if src != nil {
			if src.TargetRecipient != "" && (!user.Local || pinned || scope.contact != "" && assistant.NormalizeContactKey(src.TargetRecipient) != scope.contact) {
				return false
			}
			if scope.lead && src.Mode != "" {
				return false
			}
			recipient = cmp.Or(recipient, src.SubscriptionContact, src.TargetRecipient)
		} else if source != "" && (!user.Local || scope.lead && recipient != "") {
			return false
		}
		if scope.contact == "" {
			return true
		}
		if recipient != "" {
			return assistant.NormalizeContactKey(recipient) == scope.contact
		}
		// Linked notices already passed ownsTask. Unaddressed project
		// messages belong to the lead, not every contact on this node.
		return linkedTask || leads[project] == scope.contact
	}
	rows := make([]inboxRow, 0)
	for i := range st.TriageItems {
		t := &st.TriageItems[i]
		if !visible(t.Project, t.SourceID, t.SubscriptionContact, false) {
			continue
		}
		tab := "processed"
		if t.Status == assistant.TriageOpen {
			tab = "pending"
		}
		rows = append(rows, inboxRow{Key: fmt.Sprintf("triage/%d", t.ID), Tab: tab, Kind: t.Ref.Provider, State: t.Status, Project: t.Project, Title: escapeUntrustedExternal(t.Title), At: t.UpdatedAt, Item: t.CardID, feedback: t})
	}
	for i := range st.Inbox {
		m := &st.Inbox[i]
		if m.TriageID != 0 || m.Kind == assistant.InboxBrief || scope.lead && sourceDecision(*m) {
			continue
		}
		it := tasks[m.Item]
		if m.Item != 0 && !contact.ownsTask(it) {
			continue
		}
		if !visible(m.Project, m.SourceID, m.Recipient, m.Item != 0) || !bc.inboxVisible(*m, tasks) {
			continue
		}
		if m.SourceStart() && (m.State != assistant.InboxOpen || it.Status != assistant.Todo || it.Owner != m.Recipient) {
			continue
		}
		tab := "processed"
		if m.State == assistant.InboxOpen {
			tab = "confirm"
		}
		rows = append(rows, inboxRow{Key: fmt.Sprintf("notice/%d", m.ID), Tab: tab, Kind: string(m.Kind), State: m.State, Project: m.Project, Title: escapeUntrustedExternal(m.Title), At: cmp.Or(m.ResolvedAt, m.CreatedAt), Item: m.Item, notice: m})
	}
	return rows, nil
}
