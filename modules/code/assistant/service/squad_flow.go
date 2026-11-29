package assistant

import (
	"slices"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Project task work crosses both a store cache and public snapshot boundaries.
func cloneTeamFlow(flow *protocol.TeamFlowRun) *protocol.TeamFlowRun {
	if flow == nil {
		return nil
	}
	cloned := *flow
	if flow.Pending != nil {
		pending := *flow.Pending
		cloned.Pending = &pending
	}
	cloned.SkipSteps = slices.Clone(flow.SkipSteps)
	cloned.Members = slices.Clone(flow.Members)
	cloned.Steps = slices.Clone(flow.Steps)
	cloned.Attempts = slices.Clone(flow.Attempts)
	return &cloned
}
