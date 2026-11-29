package desktop

import (
	"strings"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type taskPaneFacts struct {
	Executor, SourceName, ExecutionName string
	SourceSession                       protocol.SessionID
	StartedAt, FinishedAt               int64 // Unix milliseconds; zero when unknown.
	CanStop                             bool
	stop                                taskStopTarget
}

type taskStopTarget struct {
	session protocol.SessionID
	turn    protocol.TurnID
}

func (p *workbench) taskPaneFacts(item service.Item) taskPaneFacts {
	var facts taskPaneFacts
	if item.Node == (protocol.NodeID{}) || item.Node != p.services.Node {
		return facts
	}
	if item.Session != (protocol.SessionID{}) && item.Session != item.Assignment && p.data.connected {
		// The local Node's readable catalog, not the saved reference or a
		// recipient's current conversation, establishes an available source.
		if source := p.data.cardSessions[item.Session]; source != nil && source.ID == item.Session && source.Delegation == nil && (!source.Archived || deskRecipient(*source) != "" || p.matchesProjectHistory(p.scopeFor(sailry), *source)) {
			facts.SourceSession, facts.SourceName = source.ID, strings.TrimSpace(source.Activity.Title)
		}
	}
	if item.Assignment != (protocol.SessionID{}) {
		facts.Executor = item.WorkExecutor
	}
	execution := p.cardSource(item)
	if !matchesTaskExecution(item, execution) {
		return facts
	}
	facts.ExecutionName = strings.TrimSpace(execution.Activity.Title)
	facts.stop, facts.StartedAt, facts.FinishedAt = taskPaneRun(execution)
	if facts.stop != (taskStopTarget{}) && p.taskStopAvailable() {
		p.taskStopMu.Lock()
		request, tracked := p.taskStopRequests[facts.stop]
		// A confirmed stop stays disabled while the projection catches up.
		facts.CanStop = !p.taskStopInFlight[facts.stop] && (!tracked || request.ID != (protocol.RequestID{}))
		p.taskStopMu.Unlock()
	}
	return facts
}

func matchesTaskExecution(item service.Item, session *view.Session) bool {
	// A discussion linked to a card is not an independent execution. Its
	// unrelated turns must never be stopped by the task pane.
	if session == nil || item.Assignment == (protocol.SessionID{}) || !matchesCardSource(item, *session) {
		return false
	}
	return item.WorkTurn == (protocol.TurnID{}) || session.ProjectTask != nil && session.ProjectTask.Turn == item.WorkTurn
}

func taskPaneRun(session *view.Session) (target taskStopTarget, started, finished int64) {
	run := session.Activity.Run
	if run == nil || run.Session != session.ID || run.Turn == (protocol.TurnID{}) || run.Joined != nil ||
		run.Kind != "task" || run.Origin != nil && *run.Origin != session.ID {
		return target, 0, 0
	}
	if run.StartedMs != nil {
		started = *run.StartedMs
	}
	if run.FinishedMs != nil {
		finished = *run.FinishedMs
	}
	if !session.Archived && session.Delegation == nil && (run.Status == protocol.ConversationStatusRunning || run.Status == protocol.ConversationStatusQueued) {
		target = taskStopTarget{session.ID, run.Turn}
	}
	return target, started, finished
}

func (p *workbench) taskStopAvailable() bool {
	s := p.services
	return (p.board || p.boardItem != 0) && p.loaded && !p.mutating && (p.store != nil || p.useNodeBoard()) && p.data.connected && s.Connected != nil && s.Connected() &&
		s.Snapshot != nil && s.Prepare != nil && s.Settle != nil && s.Resolve != nil && s.Async != nil && s.Post != nil
}
