package desktop

import (
	"bytes"
	"encoding/json"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type assistantView struct {
	services view.Services
	onTools  func(protocol.DatabaseID, view.ConversationToolHistory)
	profile  protocol.DatabaseID
	mounted  view.Conversation
	closed   bool
}

func newAssistantView(services view.Services, onTools func(protocol.DatabaseID, view.ConversationToolHistory)) *assistantView {
	return &assistantView{services: services, onTools: onTools}
}

func (a *assistantView) ensureMounted(id protocol.DatabaseID) view.Conversation {
	if a.closed || a.services.MountConversation == nil || id == (protocol.DatabaseID{}) {
		return view.Conversation{}
	}
	if a.profile != id {
		a.releaseCurrent()
		a.profile = id
	}
	if a.mounted.Render == nil {
		a.mounted = a.services.MountConversation(view.ConversationSpec{
			Match: func(session view.Session) bool { return matchesDatabaseSession(session, id) },
			Config: func(base view.SessionConfig) view.SessionConfig {
				base.Resource = &protocol.ConnectionResource{Kind: "database", Data: id}
				base.Assistant = nil
				base.Permission = "ask"
				return base
			},
			Tools: &view.ConversationToolObserver{
				Names: []string{"database_query", "database_execute"}, LegacyPackage: "databases",
				Publish: func(history view.ConversationToolHistory) {
					if !a.closed && a.profile == id && history.Session != nil && a.onTools != nil {
						a.onTools(id, history)
					}
				},
			},
		})
	}
	return a.mounted
}

func (a *assistantView) renderBody(c *ui.Context, id protocol.DatabaseID) {
	mounted := a.ensureMounted(id)
	if mounted.Render == nil {
		return
	}
	ui.Column(c.Key("db-assistant-panel")).Fill().MinWidth(0).MinHeight(0).Children(func() {
		mounted.Render(c)
	})
}

func (a *assistantView) renderHeader(c *ui.Context, id protocol.DatabaseID, heading string) {
	mounted := a.ensureMounted(id)
	if mounted.Header != nil {
		mounted.Header(c, heading)
	}
}

func matchesDatabaseSession(session view.Session, id protocol.DatabaseID) bool {
	resource := session.Config.Resource
	if session.Archived || session.Delegation != nil || resource == nil || resource.Kind != "database" || session.Project != nil {
		return false
	}
	if assistant := session.Config.Assistant; assistant != nil && (assistant.Package.Name != "databases" || assistant.ID != "database" ||
		!view.IsLegacyPackage(assistant.Package.Name, assistant.Package.Digest)) {
		return false
	}
	got, ok := protocol.DataAs[protocol.DatabaseID](resource.Data)
	return ok && got == id
}

func (a *assistantView) releaseIf(id protocol.DatabaseID) {
	if a.profile == id {
		a.releaseCurrent()
	}
}

func (a *assistantView) releaseCurrent() {
	mounted := a.mounted
	a.mounted, a.profile = view.Conversation{}, protocol.DatabaseID{}
	if mounted.Close != nil {
		mounted.Close()
	}
}

func (a *assistantView) close() {
	a.closed = true
	a.releaseCurrent()
}

type assistantCallUpdate struct {
	call view.ConversationToolCall
	live bool
}

func sequenceLater(value, prior *string) bool {
	if value == nil {
		return false
	}
	if prior == nil {
		return true
	}
	return len(*value) > len(*prior) || (len(*value) == len(*prior) && *value > *prior)
}

func toolCallJSON(call view.ConversationToolCall) []byte {
	b, _ := json.Marshal(call)
	return b
}

func assistantToolUpdates(snapshot view.ConversationToolHistory, previous *view.ConversationToolHistory) []assistantCallUpdate {
	sameSession := false
	if previous != nil && previous.Connected && snapshot.Session != nil && previous.Session != nil &&
		*snapshot.Session == *previous.Session && snapshot.Revision == previous.Revision {
		sameSession = true
	}
	priorMap := make(map[string][]byte)
	if previous != nil {
		for _, call := range previous.Calls {
			priorMap[call.Key] = toolCallJSON(call)
		}
	}
	var out []assistantCallUpdate
	for _, call := range snapshot.Calls {
		if call.Name != "database_query" && call.Name != "database_execute" {
			continue
		}
		prevBytes, hadPrior := priorMap[call.Key]
		if hadPrior && bytes.Equal(prevBytes, toolCallJSON(call)) {
			continue
		}
		live := false
		if sameSession {
			if call.Sequence != nil {
				live = sequenceLater(call.Sequence, previous.Latest)
			} else {
				live = hadPrior
			}
		}
		out = append(out, assistantCallUpdate{call: call, live: live})
	}
	return out
}

type assistantToolResult struct {
	rows  *protocol.DatabaseResultSet
	fault *protocol.Fault
}

func parseAssistantToolResult(call view.ConversationToolCall) assistantToolResult {
	if len(call.Result) > 0 {
		var envelope struct {
			Kind  string          `json:"kind"`
			Data  json.RawMessage `json:"data"`
			Error *protocol.Fault `json:"error"`
		}
		if json.Unmarshal(call.Result, &envelope) == nil {
			if envelope.Kind == "database_outcome" && len(envelope.Data) > 0 {
				var outcome protocol.DatabaseOutcome
				if json.Unmarshal(envelope.Data, &outcome) == nil && outcome.Kind == "query" {
					if rs, ok := protocol.DataAs[protocol.DatabaseResultSet](outcome.Data); ok {
						return assistantToolResult{rows: &rs}
					}
				}
			}
			if envelope.Error != nil {
				return assistantToolResult{fault: envelope.Error}
			}
		}
	}
	switch call.State {
	case "cancelled", "not_executed", "interrupted":
		return assistantToolResult{fault: &protocol.Fault{Code: "cancelled"}}
	}
	return assistantToolResult{}
}
