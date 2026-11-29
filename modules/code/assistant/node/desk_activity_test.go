package assistantnode

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

type deskProposalHost struct {
	*workHost
	proposals []protocol.ProjectTaskProposal
}

func (h *deskProposalHost) ListProjectTaskProposals(context.Context, protocol.ProjectID) ([]protocol.ProjectTaskProposal, error) {
	return slices.Clone(h.proposals), nil
}

func TestDeskProposalListsKeepTheirProjectAudience(t *testing.T) {
	visible, private := protocol.ProjectID{1}, protocol.ProjectID{2}
	base, svc, _ := newWorkHost(t, map[protocol.ProjectID]string{visible: "Visible"})
	host := &deskProposalHost{base, []protocol.ProjectTaskProposal{
		{Project: visible, Title: "Original approval", Session: protocol.SessionID{1}, Approval: protocol.ApprovalID{1}},
		{Project: private, Title: "Private proposal", Session: protocol.SessionID{2}, Approval: protocol.ApprovalID{2}},
	}}
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	for _, action := range []string{"desk_proposals", "command_center_list", "command_center_index"} {
		raw, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.RequestID{}, protocol.NativeModuleCall{Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, Action: action, ReadOnly: true, Input: json.RawMessage(`{}`)})
		if err != nil {
			t.Fatal(action, err)
		}
		var data struct {
			Proposals []protocol.ProjectTaskProposal `json:"proposals"`
		}
		if err := json.Unmarshal(raw, &data); err != nil || len(data.Proposals) != 1 || data.Proposals[0] != host.proposals[0] {
			t.Fatalf("%s: %+v, %v", action, data.Proposals, err)
		}
	}
}

func TestDeskOwnersReflectVisibleActiveAndWaitingWork(t *testing.T) {
	node, project := protocol.NodeID{1}, protocol.ProjectID{1}
	items := []assistant.Item{
		{Node: node, Project: project, Owner: "role:a", Status: assistant.InProgress},
		{Node: node, Project: project, Owner: "role:a", Status: assistant.InProgress},
		{Node: node, Project: project, Owner: "role:reassigned", WorkExecutor: "role:a", Status: assistant.InReview},
		{Node: node, Project: project, Owner: "team:s", Status: assistant.InProgress, Flow: &protocol.TeamFlowRun{Status: protocol.TeamFlowAwaitingDecision}},
		{Node: node, Project: protocol.ProjectID{2}, Owner: "role:private", Status: assistant.InProgress},
		{Node: protocol.NodeID{2}, Project: project, Owner: "role:peer", Status: assistant.InReview},
		{Node: node, Project: project, Owner: "role:finished", Status: assistant.Done},
	}
	running, waiting := activeTaskOwners(items, node, func(id protocol.ProjectID) bool { return id == project })
	want := []string{"role:a", "team:s"}
	if !slices.Equal(running, want) || !slices.Equal(waiting, want) {
		t.Fatalf("running %v, waiting %v", running, waiting)
	}
}
