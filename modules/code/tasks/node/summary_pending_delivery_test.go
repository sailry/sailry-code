package tasksnode

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

func TestCommandCenterSummaryPendingDelivery(t *testing.T) {
	project := protocol.ProjectID{2}
	host, svc, store := newWorkHost(t, map[protocol.ProjectID]string{project: "Visible"})
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	node := host.LocalNodeID()
	work := protocol.ProjectTaskWork{
		ID: protocol.RequestID{1}, Project: project, Session: new(protocol.SessionID{4}),
		Role: &protocol.RoleReference{ID: [16]byte{5}, Revision: 1}, Title: "Check the build", Message: "Review", State: protocol.ProjectTaskWorkInProgress,
		Revision: 1, CreatedAt: 100, UpdatedAt: 110,
	}
	_, item, _, err := store.ImportNodeWorkDetailed(node, work)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Move(item.ID, item.Revision, assistant.Done); err != nil {
		t.Fatal(err)
	}

	const private = "private-late-result"
	check := func(wantReview bool) {
		t.Helper()
		raw, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.RequestID{}, protocol.NativeModuleCall{
			Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, Action: "command_center_list", ReadOnly: true,
			Input: json.RawMessage(`{"summary_only":true}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(private)) {
			t.Fatal("summary exposed late-delivery content")
		}
		var summary struct {
			Items []struct {
				ID      uint64 `json:"id"`
				Status  string `json:"status"`
				Pending string `json:"pending_delivery"`
			} `json:"items"`
		}
		if err := json.Unmarshal(raw, &summary); err != nil {
			t.Fatal(err)
		}
		if len(summary.Items) != 1 || summary.Items[0].ID != item.ID || summary.Items[0].Status != "done" {
			t.Fatalf("unexpected summary: %+v", summary.Items)
		}
		if pending := summary.Items[0].Pending; (strings.TrimSpace(pending) != "") != wantReview || len(pending) > len("…") {
			t.Fatalf("pending_delivery = %q, want review %t", pending, wantReview)
		}
	}
	check(false)
	work.Revision++
	work.ReportTurn = new(protocol.TurnID{8})
	work.ReportTurnStartedAt = 200
	work.State, work.Detail = protocol.ProjectTaskWorkSubmitted, strings.Repeat(private, 100)
	_, late, _, err := store.ImportNodeWorkDetailed(node, work)
	if err != nil {
		t.Fatal(err)
	}
	if late.PendingDelivery != work.Detail {
		t.Fatal("late delivery was not stored in full")
	}
	check(true)
	if _, _, err := store.DismissLateDeliveryWithDelta(late.ID, late.Revision, "Keep completed"); err != nil {
		t.Fatal(err)
	}
	check(false)
}
