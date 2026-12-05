package tasksnode

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// turnTaskPollGuard prevents a coordinator/Bot/Assistant turn from entering a
// blocking poll loop over read_task_session or list_project_tasks right after
// starting or resuming an asynchronous project task. Task completion, failures,
// blocking questions, and tool approvals arrive via Node events automatically.
type turnTaskPollGuard struct {
	turnID protocol.TurnID

	mu              sync.Mutex
	anyStarted      bool
	startedItems    map[uint64]struct{}
	startedSessions map[protocol.SessionID]struct{}
	startedWorkIDs  map[protocol.RequestID]struct{}
	sessionReads    map[uint64]int
	boardReadsAfter map[string]int
}

func newTurnTaskPollGuard(inv *native.AgentInvocation) *turnTaskPollGuard {
	if inv != nil && isOwnerPreReviewSession(inv.Session) {
		return nil
	}
	var turnID protocol.TurnID
	if inv != nil {
		turnID = inv.Run.Turn
	}
	return &turnTaskPollGuard{
		turnID:          turnID,
		startedItems:    make(map[uint64]struct{}),
		startedSessions: make(map[protocol.SessionID]struct{}),
		startedWorkIDs:  make(map[protocol.RequestID]struct{}),
		sessionReads:    make(map[uint64]int),
		boardReadsAfter: make(map[string]int),
	}
}

func (g *turnTaskPollGuard) recordStarted(itemID uint64, sessionID protocol.SessionID, workID protocol.RequestID) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.anyStarted = true
	if itemID != 0 {
		g.startedItems[itemID] = struct{}{}
	}
	if sessionID != (protocol.SessionID{}) {
		g.startedSessions[sessionID] = struct{}{}
	}
	if workID != (protocol.RequestID{}) {
		g.startedWorkIDs[workID] = struct{}{}
	}
}

func (g *turnTaskPollGuard) wasStartedInTurn(item assistant.Item) bool {
	if g == nil {
		return false
	}
	if g.turnID != (protocol.TurnID{}) && item.SourceTurn == g.turnID {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if item.ID != 0 {
		if _, ok := g.startedItems[item.ID]; ok {
			return true
		}
	}
	if item.Assignment != (protocol.SessionID{}) {
		if _, ok := g.startedSessions[item.Assignment]; ok {
			return true
		}
	}
	if item.WorkID != (protocol.RequestID{}) {
		if _, ok := g.startedWorkIDs[item.WorkID]; ok {
			return true
		}
	}
	return false
}

// taskSessionRuntime summarizes the live runtime status of a task's bound
// execution session so Bots never confuse a restart-interrupted or failed
// session with an actively running one when the board card is still in_progress.
type taskSessionRuntime struct {
	Known   bool
	Status  string
	Running bool
}

func (r taskSessionRuntime) runningPtr() *bool {
	if !r.Known {
		return nil
	}
	v := r.Running
	return &v
}

func inspectTaskSessionRuntime(ctx context.Context, host native.Host, item assistant.Item) taskSessionRuntime {
	if host == nil || item.Assignment == (protocol.SessionID{}) {
		return taskSessionRuntime{}
	}
	if item.ExecutionNode != (protocol.NodeID{}) && item.ExecutionNode != host.LocalNodeID() {
		return taskSessionRuntime{}
	}
	return inspectSessionIDRuntime(ctx, host, item.Assignment)
}

func inspectSessionIDRuntime(ctx context.Context, host native.Host, sessionID protocol.SessionID) taskSessionRuntime {
	if host == nil || sessionID == (protocol.SessionID{}) {
		return taskSessionRuntime{}
	}
	sess, err := host.ReadSession(ctx, sessionID)
	if err != nil {
		return taskSessionRuntime{}
	}
	state := sess.Activity
	run := state.Run
	inherited := run != nil && (run.Origin != nil && *run.Origin != sess.ID || run.Session != (protocol.SessionID{}) && run.Session != sess.ID)
	if sess.Archived {
		return taskSessionRuntime{Known: true, Status: "archived", Running: false}
	}
	if !inherited && state.Waiting != nil {
		switch *state.Waiting {
		case protocol.ActivityWaitingApproval:
			return taskSessionRuntime{Known: true, Status: "waiting_approval", Running: false}
		case protocol.ActivityWaitingInput:
			return taskSessionRuntime{Known: true, Status: "waiting_input", Running: false}
		}
	}
	if run != nil && !inherited {
		switch run.Status {
		case protocol.ConversationStatusRunning, protocol.ConversationStatusStopping:
			return taskSessionRuntime{Known: true, Status: string(run.Status), Running: true}
		}
	}
	if !state.QueuePaused && (state.Queued != 0 || run != nil && !inherited && run.Status == protocol.ConversationStatusQueued) {
		return taskSessionRuntime{Known: true, Status: "queued", Running: true}
	}
	if state.Background != 0 {
		return taskSessionRuntime{Known: true, Status: "running", Running: true}
	}
	if run != nil && !inherited {
		switch run.Status {
		case protocol.ConversationStatusCompleted, protocol.ConversationStatusFailed, protocol.ConversationStatusCancelled, protocol.ConversationStatusInterrupted:
			return taskSessionRuntime{Known: true, Status: string(run.Status), Running: false}
		}
	}
	if state.QueuePaused && state.Queued != 0 {
		return taskSessionRuntime{Known: true, Status: "paused", Running: false}
	}
	return taskSessionRuntime{Known: true, Status: "idle", Running: false}
}

func enrichTaskCardsRuntime(ctx context.Context, host native.Host, cards []assistant.ProjectTaskCard) {
	if host == nil {
		return
	}
	for i := range cards {
		if cards[i].Session == (protocol.SessionID{}) {
			continue
		}
		rt := inspectSessionIDRuntime(ctx, host, cards[i].Session)
		if !rt.Known {
			continue
		}
		cards[i].SessionStatus = rt.Status
		cards[i].SessionRunning = rt.runningPtr()
	}
}

// checkSessionRead enforces at-most-once status inspection for running tasks
// and immediately blocks polling a task started/resumed in the current turn.
func (g *turnTaskPollGuard) checkSessionRead(item assistant.Item, rt taskSessionRuntime) (blocked bool, hardReject bool, guidance string) {
	if g == nil {
		return false, false, stoppedSessionGuidance(item, rt)
	}
	sameTurn := g.wasStartedInTurn(item)
	running := item.Status == assistant.InProgress || item.Status == assistant.Todo
	if rt.Known {
		running = rt.Running
	}

	g.mu.Lock()
	g.sessionReads[item.ID]++
	reads := g.sessionReads[item.ID]
	g.mu.Unlock()

	if sameTurn {
		msg := fmt.Sprintf(
			"Task #T-%d was just started in this turn and is executing asynchronously in its own session. Completion, errors, blocking questions, and approvals trigger automatic background events—do NOT call read_task_session or list_project_tasks again in this turn. Reply to the owner immediately with [#T-%d](sailry-task://%d) and end your turn.",
			item.ID, item.ID, item.ID,
		)
		return true, reads >= 2, msg
	}
	if note := stoppedSessionGuidance(item, rt); note != "" {
		return false, false, note
	}
	if running {
		if reads == 1 {
			return false, false, fmt.Sprintf(
				"Task #T-%d is actively running asynchronously; completion and blockers trigger automatic event callbacks. Report this point-in-time snapshot concisely and end your turn—do NOT call read_task_session again in this turn to wait or poll.",
				item.ID,
			)
		}
		msg := fmt.Sprintf(
			"Task #T-%d is still running asynchronously. Repeated polling in the same turn is blocked because completion and questions arrive automatically via events—summarize what you already observed and end your turn now.",
			item.ID,
		)
		return true, reads >= 3, msg
	}
	return false, false, ""
}

func stoppedSessionGuidance(item assistant.Item, rt taskSessionRuntime) string {
	if !rt.Known || rt.Running {
		return ""
	}
	if item.Status != assistant.InProgress && item.Status != assistant.Todo && item.Status != assistant.Failed {
		return ""
	}
	switch rt.Status {
	case "interrupted", "failed", "cancelled", "paused":
		return fmt.Sprintf(
			"Task #T-%d's execution session is NOT running (session_status=%s); it stopped unexpectedly even though the board card status is %s. Do NOT claim it is still running—call return_task_for_rework with a concise continuation instruction to resume it from its existing progress (or report the blocker if unrecoverable).",
			item.ID, rt.Status, item.Status,
		)
	case "waiting_approval", "waiting_input":
		return fmt.Sprintf(
			"Task #T-%d's execution session is paused (%s) waiting for user action, not actively running.",
			item.ID, rt.Status,
		)
	case "archived":
		return fmt.Sprintf(
			"Task #T-%d's execution session is archived and cannot be resumed; start a fresh session with dispatch_project_task if recovery is needed.",
			item.ID,
		)
	default:
		return ""
	}
}

// checkBoardRead blocks post-dispatch status polling on list_project_tasks while
// still allowing legitimate cross-project board lookups before dispatching a
// second independent task.
func (g *turnTaskPollGuard) checkBoardRead(rawArgs json.RawMessage, input protocol.ReadProjectTaskInput) (blocked bool, hardReject bool, guidance string) {
	if g == nil {
		return false, false, ""
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.anyStarted {
		return false, false, ""
	}
	targetsStarted := false
	if input.Item != nil {
		_, targetsStarted = g.startedItems[*input.Item]
	}
	if input.Session != nil && !targetsStarted {
		_, targetsStarted = g.startedSessions[*input.Session]
	}
	if input.Task != nil && !targetsStarted {
		_, targetsStarted = g.startedWorkIDs[*input.Task]
	}
	noFilter := input.Project == nil && input.Item == nil && input.Session == nil && input.Task == nil
	key := strings.TrimSpace(string(rawArgs))
	g.boardReadsAfter[key]++
	count := g.boardReadsAfter[key]

	if targetsStarted || noFilter || count >= 2 {
		msg := "Dispatched tasks run asynchronously in their own execution sessions and push completion, error, question, and approval events automatically. Do NOT call list_project_tasks or read_task_session to poll progress after dispatching—reply to the owner with the dispatched [#T-<item>](sailry-task://<item>) link and end your turn now."
		hard := (targetsStarted && count >= 2) || count >= 3
		return true, hard, msg
	}
	return false, false, ""
}

// wrapAsyncDispatchTool records started task identities in guard and annotates
// the dispatch receipt so models end their turn immediately instead of polling.
func wrapAsyncDispatchTool(tool native.Tool, guard *turnTaskPollGuard) native.Tool {
	if tool.Execute == nil {
		return tool
	}
	inner := tool.Execute
	tool.Execute = func(ctx context.Context, call native.ToolRequest) native.ToolResult {
		res := inner(ctx, call)
		if res.Error || res.Failure != nil || res.Value == nil {
			return res
		}
		raw, err := json.Marshal(res.Value)
		if err != nil {
			return res
		}
		var meta struct {
			Item    uint64             `json:"item"`
			Session protocol.SessionID `json:"session"`
			Work    *struct {
				ID protocol.RequestID `json:"id"`
			} `json:"work"`
		}
		if json.Unmarshal(raw, &meta) == nil {
			var workID protocol.RequestID
			if meta.Work != nil {
				workID = meta.Work.ID
			}
			guard.recordStarted(meta.Item, meta.Session, workID)
		}
		var obj map[string]any
		if json.Unmarshal(raw, &obj) == nil && obj != nil {
			obj["delivery_mode"] = "async_event_driven"
			if meta.Item != 0 {
				obj["next_step"] = fmt.Sprintf(
					"Execution started asynchronously for #T-%d. Completion, failures, questions, and approvals will notify automatically via events. End your turn immediately and report [#T-%d](sailry-task://%d) to the owner—do NOT call list_project_tasks or read_task_session to poll or wait.",
					meta.Item, meta.Item, meta.Item,
				)
			} else {
				obj["next_step"] = "Execution started asynchronously. Completion, failures, questions, and approvals will notify automatically via events. End your turn immediately and report to the owner—do NOT call list_project_tasks or read_task_session to poll or wait."
			}
			res.Value = obj
		}
		return res
	}
	return tool
}

// wrapAsyncResumeTool records task resumption (return_task_for_rework /
// answer_task_question) in guard so the turn does not poll right after resuming.
func wrapAsyncResumeTool(tool native.Tool, guard *turnTaskPollGuard) native.Tool {
	if guard == nil || tool.Execute == nil {
		return tool
	}
	inner := tool.Execute
	tool.Execute = func(ctx context.Context, call native.ToolRequest) native.ToolResult {
		res := inner(ctx, call)
		if res.Error || res.Failure != nil || res.Value == nil {
			return res
		}
		raw, err := json.Marshal(res.Value)
		if err == nil {
			var meta struct {
				Item    uint64             `json:"item"`
				Session protocol.SessionID `json:"session"`
			}
			if json.Unmarshal(raw, &meta) == nil && (meta.Item != 0 || meta.Session != (protocol.SessionID{})) {
				guard.recordStarted(meta.Item, meta.Session, protocol.RequestID{})
			}
			var obj map[string]any
			if json.Unmarshal(raw, &obj) == nil && obj != nil {
				obj["delivery_mode"] = "async_event_driven"
				if meta.Item != 0 {
					obj["next_step"] = fmt.Sprintf(
						"Execution resumed asynchronously for #T-%d. Completion, failures, questions, and approvals will notify automatically via events. End your turn immediately—do NOT call list_project_tasks or read_task_session to poll or wait.",
						meta.Item,
					)
				} else {
					obj["next_step"] = "Execution resumed asynchronously. Completion, failures, questions, and approvals will notify automatically via events. End your turn immediately—do NOT call list_project_tasks or read_task_session to poll or wait."
				}
				res.Value = obj
			}
		}
		return res
	}
	return tool
}

// wrapBoardReadPollGuard guards ScopedTool-backed list_project_tasks against
// post-dispatch status polling loops.
func wrapBoardReadPollGuard(tool native.Tool, guard *turnTaskPollGuard) native.Tool {
	if guard == nil || tool.Execute == nil {
		return tool
	}
	inner := tool.Execute
	tool.Execute = func(ctx context.Context, call native.ToolRequest) native.ToolResult {
		var input protocol.ReadProjectTaskInput
		_ = json.Unmarshal(call.Arguments, &input)
		if blocked, hard, guidance := guard.checkBoardRead(call.Arguments, input); blocked {
			if hard {
				return toolFaultResult(invalidCall(guidance))
			}
			return native.ToolResult{Value: map[string]any{
				"polling_blocked": true,
				"delivery_mode":   "async_event_driven",
				"guidance":        guidance,
			}}
		}
		return inner(ctx, call)
	}
	return tool
}
