package tasksnode

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	defaultProjectSessionRows = 30
	maxProjectSessionRows     = 30
	projectSessionExcerpt     = 200
	maxTaskAnswerBytes        = maxBotLeadMessageBytes
)

// Project conversation states as a Bot sees them.
const (
	sessionStatusRunning = "running"
	sessionStatusWaiting = "waiting"
	sessionStatusIdle    = "idle"
	sessionStatusDone    = "done"
)

type projectSessionTask struct {
	Item     uint64           `json:"item"`
	Revision uint64           `json:"revision"`
	Title    string           `json:"title"`
	Status   assistant.Status `json:"status"`
	Owner    string           `json:"owner,omitempty"`
}

type projectSessionRow struct {
	Session  protocol.SessionID  `json:"session"`
	Title    string              `json:"title,omitempty"`
	Project  protocol.ProjectID  `json:"project"`
	Name     string              `json:"project_name,omitempty"`
	Status   string              `json:"status"`
	Reply    string              `json:"latest_reply,omitempty"`
	Question string              `json:"pending_question,omitempty"`
	Task     *projectSessionTask `json:"task,omitempty"`
	order    uint64
}

// buildListProjectSessionsTool lists the conversations of the projects in
// the caller's scope: the lead's own project, or every project a Bot manages.
// It reads only; Bots create conversations by dispatching a task.
func buildListProjectSessionsTool(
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
		limit := cmp.Or(req.Limit, defaultProjectSessionRows)
		if limit < 1 || limit > maxProjectSessionRows {
			return toolFaultResult(invalidCall(fmt.Sprintf("limit must be between 1 and %d", maxProjectSessionRows)))
		}
		status := strings.TrimSpace(req.Status)
		switch status {
		case "", "all", sessionStatusRunning, sessionStatusWaiting, sessionStatusIdle, sessionStatusDone:
		default:
			return toolFaultResult(invalidCall("status must be running, waiting, idle, done, or all"))
		}
		allowed, err := authorizedProjects(ctx, host)
		if err != nil {
			return toolFaultResult(err)
		}
		projects, err := sessionProjects(allowed, leadProject, req.Project)
		if err != nil {
			return toolFaultResult(err)
		}
		tasks, err := linkedTasks(svc, host.LocalNodeID())
		if err != nil {
			return toolFaultResult(err)
		}
		var rows []projectSessionRow
		total := 0
		for _, pid := range projects {
			sessions, err := host.ListProjectSessions(ctx, pid, native.MaxProjectSessions)
			if err != nil {
				return toolFaultResult(err)
			}
			for _, ps := range sessions {
				row := projectSessionView(ps, pid, allowed[pid], tasks)
				if status != "" && status != "all" && row.Status != status {
					continue
				}
				total++
				rows = append(rows, row)
			}
		}
		// Newest first across projects, then cap like the board digest.
		slices.SortStableFunc(rows, func(a, b projectSessionRow) int { return cmp.Compare(b.order, a.order) })
		if len(rows) > limit {
			rows = rows[:limit]
		}
		if rows == nil {
			rows = []projectSessionRow{}
		}
		return native.ToolResult{Value: struct {
			Sessions []projectSessionRow `json:"sessions"`
			Total    int                 `json:"total"`
		}{rows, total}}
	})
}

// sessionProjects resolves which projects a list covers, sorted by ID.
func sessionProjects(allowed map[protocol.ProjectID]string, leadProject protocol.ProjectID, raw string) ([]protocol.ProjectID, error) {
	var filter protocol.ProjectID
	if raw = strings.TrimSpace(raw); raw != "" {
		parsed, err := protocol.ParseProjectID(raw)
		if err != nil || parsed == (protocol.ProjectID{}) {
			return nil, invalidCall("invalid project ID")
		}
		filter = parsed
	}
	if leadProject != (protocol.ProjectID{}) {
		if filter != (protocol.ProjectID{}) && filter != leadProject {
			return nil, permissionDenied("project does not match the project lead scope")
		}
		if _, ok := allowed[leadProject]; !ok {
			return nil, permissionDenied("project access is unavailable")
		}
		return []protocol.ProjectID{leadProject}, nil
	}
	inScope := allowed
	if filter != (protocol.ProjectID{}) {
		if _, ok := inScope[filter]; !ok {
			return nil, permissionDenied("project is outside this Bot's scope")
		}
		return []protocol.ProjectID{filter}, nil
	}
	out := make([]protocol.ProjectID, 0, len(inScope))
	for id := range inScope {
		out = append(out, id)
	}
	slices.SortFunc(out, func(a, b protocol.ProjectID) int { return strings.Compare(a.String(), b.String()) })
	return out, nil
}

// linkedTasks indexes this Node's board cards by their execution session.
func linkedTasks(svc *BoardService, node protocol.NodeID) (map[protocol.SessionID]assistant.Item, error) {
	items, _, err := svc.store.Read()
	if err != nil {
		return nil, err
	}
	out := make(map[protocol.SessionID]assistant.Item)
	seen := make(map[protocol.SessionID]bool)
	for _, it := range items {
		if it.Node != node || it.Assignment == (protocol.SessionID{}) || it.Status == assistant.Cancelled {
			continue
		}
		if seen[it.Assignment] || executionNodeFor(it) != node {
			delete(out, it.Assignment)
		} else {
			out[it.Assignment] = it
		}
		seen[it.Assignment] = true
	}
	return out, nil
}

// A session-only observer must not act on an executor on another Node, or
// guess a board card when more than one live card has that session ID.
func (s *BoardService) localTaskBySession(node protocol.NodeID, session protocol.SessionID) (assistant.Item, bool, error) {
	items, err := s.store.List()
	if err != nil {
		return assistant.Item{}, false, err
	}
	var result assistant.Item
	for _, it := range items {
		if it.Assignment != session || it.Status == assistant.Cancelled {
			continue
		}
		if it.Node != node || executionNodeFor(it) != node || result.ID != 0 {
			return assistant.Item{}, false, permissionDenied("task session is remote or ambiguous")
		}
		result = it
	}
	return result, result.ID != 0, nil
}

func projectSessionView(ps native.ProjectSession, project protocol.ProjectID, name string, tasks map[protocol.SessionID]assistant.Item) projectSessionRow {
	s := ps.Session
	row := projectSessionRow{
		Session: s.ID,
		Title:   compactLine(s.Activity.Title, 120),
		Project: project,
		Name:    name,
		Reply:   compactLine(ps.Reply, projectSessionExcerpt),
		order:   s.CreationOrder,
	}
	item, linked := tasks[s.ID]
	if linked && item.Project == project {
		row.Task = &projectSessionTask{Item: item.ID, Revision: item.Revision, Title: compactLine(item.Title, 120), Status: item.Status, Owner: item.Owner}
	} else {
		linked = false
	}
	running := false
	if run := s.Activity.Run; run != nil {
		switch run.Status {
		case protocol.ConversationStatusQueued, protocol.ConversationStatusRunning, protocol.ConversationStatusStopping:
			running = true
		}
	}
	switch {
	case s.Activity.Waiting != nil:
		row.Status = sessionStatusWaiting
		if linked && item.NeedsInput != "" {
			row.Question = compactLine(item.NeedsInput, projectSessionExcerpt)
		} else if *s.Activity.Waiting == protocol.ActivityWaitingApproval {
			row.Question = "Waiting for the owner to approve a tool call."
		} else {
			row.Question = "Waiting for the owner's answer."
		}
	case running:
		row.Status = sessionStatusRunning
	case linked && item.NeedsInput != "" && item.Status != assistant.Done && item.Status != assistant.InReview && item.Status != assistant.Cancelled:
		row.Status = sessionStatusWaiting
		row.Question = compactLine(item.NeedsInput, projectSessionExcerpt)
	case s.Archived || linked && (item.Status == assistant.Done || item.Status == assistant.InReview || item.Status == assistant.Cancelled):
		row.Status = sessionStatusDone
	default:
		row.Status = sessionStatusIdle
	}
	return row
}

// buildAnswerTaskQuestionTool replies to the question a dispatched task
// reported, in that task's own conversation. It is limited to sessions
// linked to a board card of a project in scope, prompts for one-time
// approval, and in a lead session under act autonomy accepts the project's
// standing dispatch grant.
func buildAnswerTaskQuestionTool(
	spec native.ToolSpec,
	host native.Host,
	svc *BoardService,
	inv *native.AgentInvocation,
	leadProject protocol.ProjectID,
	allowStanding bool,
) (native.Tool, error) {
	spec.ReadOnly = inv != nil && codeContact(inv.Session.Association)
	spec.Concurrent = false
	spec.DiscussionAllowed = true
	validateCall := func(ctx context.Context, call native.ToolRequest) (protocol.SessionID, string, assistant.Item, error) {
		if svc == nil || svc.store == nil || host == nil {
			return protocol.SessionID{}, "", assistant.Item{}, permissionDenied("assistant command center is unavailable")
		}
		if err := requireLocalUser(ctx, host); err != nil {
			return protocol.SessionID{}, "", assistant.Item{}, err
		}
		var req struct {
			Session string `json:"session"`
			Answer  string `json:"answer"`
		}
		if err := decodeStrictArgs(call.Arguments, &req); err != nil {
			return protocol.SessionID{}, "", assistant.Item{}, err
		}
		var sessionID protocol.SessionID
		if err := sessionID.UnmarshalText([]byte(strings.TrimSpace(req.Session))); err != nil || sessionID == (protocol.SessionID{}) {
			return protocol.SessionID{}, "", assistant.Item{}, invalidCall("invalid session ID")
		}
		answer := strings.TrimSpace(req.Answer)
		if answer == "" {
			return protocol.SessionID{}, "", assistant.Item{}, invalidCall("answer is required")
		}
		if len(answer) > maxTaskAnswerBytes {
			return protocol.SessionID{}, "", assistant.Item{}, invalidCall(fmt.Sprintf("answer exceeds %d bytes", maxTaskAnswerBytes))
		}
		var contact contactIdentity
		if inv != nil && codeContact(inv.Session.Association) {
			var err error
			contact, err = liveContact(ctx, host, inv)
			if err != nil {
				return protocol.SessionID{}, "", assistant.Item{}, err
			}
		}
		item, err := answerableTask(svc, host.LocalNodeID(), sessionID, leadProject, contact)
		if err != nil {
			return protocol.SessionID{}, "", assistant.Item{}, err
		}
		if err := host.CheckProjectAccess(ctx, item.Project, true); err != nil {
			return protocol.SessionID{}, "", assistant.Item{}, err
		}
		if leadProject != (protocol.ProjectID{}) {
			charter, ok, err := svc.store.ReadCharter(leadProject)
			if err != nil {
				return protocol.SessionID{}, "", assistant.Item{}, err
			}
			if !ok || charter.Autonomy == assistant.AutonomyObserve {
				return protocol.SessionID{}, "", assistant.Item{}, permissionDenied("observe autonomy does not permit answering task questions")
			}
		}
		if _, ok := host.(permissionedTurnHost); !ok {
			return protocol.SessionID{}, "", assistant.Item{}, isolatedTaskTurnUnavailable()
		}
		return sessionID, answer, item, nil
	}
	tool, err := native.BuildCustomTool(spec, "", func(ctx context.Context, call native.ToolRequest) native.ToolResult {
		sessionID, answer, item, err := validateCall(ctx, call)
		if err != nil {
			return toolFaultResult(err)
		}
		input := protocol.DefaultConversationInput()
		input.Text = answer
		// Harness replays a key without replacing the frozen input. Bind it to
		// the exact question and answer, not a possibly reused tool call ID.
		turn, err := svc.queueTaskSessionTurn(ctx, host, item, native.ModuleTurn{
			Session:        sessionID,
			Message:        input,
			Origin:         taskAnswerOrigin(),
			IdempotencyKey: fmt.Sprintf("task-answer:%d:%d:%x", item.ID, item.Revision, sha256.Sum256([]byte(answer))),
			AutoStart:      true,
		})
		if err != nil {
			return toolFaultResult(err)
		}
		updated, delta, uerr := svc.store.AnswerNeedsInputWithDelta(item.ID, item.Revision, answer)
		if uerr != nil {
			// The execution turn was admitted, but it cannot acknowledge a newer question.
			return toolFaultResult(mapStoreErr(uerr))
		}
		reconcileInboxTransitionNotices(ctx, host, delta, false)
		removeNeedsInputSchedulesForItem(ctx, host, updated.ID, "")
		return native.ToolResult{Value: struct {
			OK      bool               `json:"ok"`
			Session protocol.SessionID `json:"session"`
			Turn    protocol.TurnID    `json:"turn"`
			Item    uint64             `json:"item"`
			Project protocol.ProjectID `json:"project"`
		}{true, sessionID, turn, item.ID, item.Project}}
	})
	if err != nil {
		return native.Tool{}, err
	}
	if contactHasFullPermission(host, svc, inv) {
		tool.Approval = false
	}
	// Run validation in Prepare so invalid, cross-project, or observe-mode
	// calls fail before consuming any standing approval grant or prompting.
	tool.Prepare = func(ctx context.Context, call native.ToolRequest) error {
		_, _, _, err := validateCall(ctx, call)
		return err
	}
	if allowStanding && leadProject != (protocol.ProjectID{}) {
		return host.AllowStandingApproval(tool, protocol.ToolOperationStartProjectTask, leadProject)
	}
	return tool, nil
}

// answerableTask finds the board card whose execution is session, in scope
// and waiting on a reported question.
func answerableTask(svc *BoardService, node protocol.NodeID, session protocol.SessionID, leadProject protocol.ProjectID, contact contactIdentity) (assistant.Item, error) {
	tasks, err := linkedTasks(svc, node)
	if err != nil {
		return assistant.Item{}, err
	}
	item, ok := tasks[session]
	if !contact.empty() && (!ok || !contact.ownsTask(item)) {
		return assistant.Item{}, permissionDenied("the task is outside this contact's assignments")
	}
	if !ok || item.Project == (protocol.ProjectID{}) {
		return assistant.Item{}, permissionDenied("session is not linked to a board task")
	}
	if leadProject != (protocol.ProjectID{}) && item.Project != leadProject {
		return assistant.Item{}, permissionDenied("the task belongs to a project outside this scope")
	}
	if item.NeedsInput == "" || item.Status == assistant.Done || item.Status == assistant.InReview || item.Status == assistant.Cancelled {
		return assistant.Item{}, invalidCall(fmt.Sprintf("task #%d is not waiting for an answer", item.ID))
	}
	return item, nil
}
