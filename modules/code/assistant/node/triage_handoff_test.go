package assistantnode

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

func TestInboxFeedbackHandoffAndBulkDismiss(t *testing.T) {
	project, group := protocol.ProjectID{1}, protocol.TeamID{2}
	lead := protocol.RoleProfile{ID: protocol.RoleID{3}, Name: "Lin", Revision: 1}
	groupChat := protocol.SessionID{0x44}
	store := assistant.NewStore(t.TempDir())
	svc := &BoardService{store: store}
	if _, err := store.SaveCharter(assistant.Charter{Project: project, Lead: "team:" + group.String()}, 0); err != nil {
		t.Fatal(err)
	}
	host := &idempotentSessionFakeHost{roles: []protocol.RoleProfile{lead}, p2FakeHost: p2FakeHost{svc: svc, fakeCommandCenterHost: fakeCommandCenterHost{
		nodeID:            protocol.NodeID{1},
		projects:          map[protocol.ProjectID]string{project: "Atlas"},
		teams:             []protocol.TeamProfile{{ID: group, Name: "Core", Revision: 1, Members: []protocol.RoleID{lead.ID}, Lead: &lead.ID}},
		directorySessions: map[string]protocol.SessionID{group.String(): groupChat},
	}}}
	svc.host = host
	items, err := store.UpsertTriageItems(host.nodeID, project, "src-1", []assistant.TriageItem{
		{Ref: protocol.ExternalRef{Provider: "sentry", Kind: "issue", ID: "9", Key: "ATLAS-9", Revision: "r1"}, Title: "Crash on save"},
		{Ref: protocol.ExternalRef{Provider: "sentry", Kind: "issue", ID: "10", Key: "ATLAS-10", Revision: "r1"}, Title: "Old warning"},
		{Ref: protocol.ExternalRef{Provider: "sentry", Kind: "issue", ID: "11", Key: "ATLAS-11", Revision: "r1"}, Title: "Older warning"},
	}, 1700000000000)
	if err != nil || len(items) != 3 {
		t.Fatalf("seed triage: %+v (%v)", items, err)
	}
	slices.SortFunc(items, func(a, b assistant.TriageItem) int { return strings.Compare(a.Ref.ID, b.Ref.ID) })
	crash := items[2]
	if crash.Title != "Crash on save" {
		t.Fatalf("unexpected seed order: %+v", items)
	}
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	call := func(action string, input any) (json.RawMessage, error) {
		t.Helper()
		raw, _ := json.Marshal(input)
		out, _, err := svc.CallWithEvents(ctx, host.nodeID, protocol.NewRequestID(), protocol.NativeModuleCall{
			Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, ProjectID: project, Action: action, Input: raw,
		})
		return out, err
	}

	out, err := call("triage_handoff", map[string]any{"project": project, "id": crash.ID})
	if err != nil || len(host.turns) != 1 {
		t.Fatalf("hand-off: %v, turns %+v", err, host.turns)
	}
	queued := host.turns[0]
	if queued.Origin.Label != "Inbox" || !strings.Contains(queued.Message.Text, "read_triage_detail") || !strings.Contains(queued.Message.Text, "Crash on save") {
		t.Fatalf("hand-off turn = %+v", queued)
	}
	var res struct {
		Turn protocol.TurnID `json:"turn"`
	}
	if err := json.Unmarshal(out, &res); err != nil || res.Turn == (protocol.TurnID{}) {
		t.Fatalf("hand-off result %s (%v)", out, err)
	}
	completed := native.TurnCompletionEvent{Turn: res.Turn, Status: protocol.ConversationStatusCompleted, ReplyText: "A real crash in save; filed #T-1 for Lin"}
	module{}.OnTurnCompleted(t.Context(), host, completed)
	module{}.OnTurnCompleted(t.Context(), host, completed)
	if len(host.deliveries) != 1 || host.deliveries[0].Session != groupChat || host.deliveries[0].Speaker != "Lin" || host.deliveries[0].Text != completed.ReplyText {
		t.Fatalf("the lead's conclusion did not reach its chat once: %+v", host.deliveries)
	}

	if _, err := call("triage_dismiss_open", map[string]any{"project": project, "ids": []uint64{items[0].ID, items[1].ID, 999}}); err != nil {
		t.Fatal(err)
	}
	open, err := store.ListTriageItems(project, false)
	if err != nil || len(open) != 1 || open[0].ID != crash.ID {
		t.Fatalf("bulk dismiss left %+v (%v)", open, err)
	}
	if _, err := call("triage_handoff", map[string]any{"project": project, "id": items[0].ID}); err == nil {
		t.Fatal("handed off feedback that was already dismissed")
	}
}
