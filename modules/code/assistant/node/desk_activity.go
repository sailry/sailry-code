package assistantnode

import (
	"context"
	"slices"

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
