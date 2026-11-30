package assistantnode

import (
	"context"
	"maps"
	"slices"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func deskProposals(ctx context.Context, host native.Host, project protocol.ProjectID, visible func(protocol.ProjectID) bool) ([]protocol.ProjectTaskProposal, error) {
	reader, ok := host.(native.ProjectTaskProposalReader)
	if !ok {
		return nil, nil
	}
	proposals, err := reader.ListProjectTaskProposals(ctx, project)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(proposals, func(p protocol.ProjectTaskProposal) bool { return !visible(p.Project) }), nil
}

func activeTaskOwners(items []assistant.Item, node protocol.NodeID, visible func(protocol.ProjectID) bool) (running, waiting []string) {
	active, decisions := map[string]bool{}, map[string]bool{}
	for _, item := range items {
		owner := item.ContactExecutor()
		group := item.SourceGroup
		hasOwner := strings.HasPrefix(owner, "role:") || strings.HasPrefix(owner, "team:")
		hasGroup := strings.HasPrefix(group, "team:")
		if item.Node != node || !visible(item.Project) || (!hasOwner && !hasGroup) {
			continue
		}
		switch item.Status {
		case assistant.InProgress:
			if hasOwner {
				active[owner] = true
			}
			if hasGroup {
				active[group] = true
			}
		case assistant.InReview:
			if hasOwner {
				decisions[owner] = true
			}
			if hasGroup {
				decisions[group] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(active)), slices.Sorted(maps.Keys(decisions))
}
