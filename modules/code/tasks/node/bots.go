package tasksnode

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/sailry/sailry-harness/sdk/native/protocol"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
)

// BotAssociationKind is an owner-created Bot's own chat: association ID
// "bot:<id>". The built-in Bot keeps its historical group_chat/sailry chat.
const BotAssociationKind = protocol.BotAssociationKind

// managerProjects gives Sailry the IDs and autonomy of every authorized
// project, including projects whose settings have never been edited.
func managerProjects(ctx context.Context, host native.Host, svc *BoardService) string {
	if host == nil || svc == nil || svc.store == nil {
		return ""
	}
	projects, err := authorizedProjects(ctx, host)
	if err != nil {
		return ""
	}
	return managerProjectSummary(svc, projects)
}

func managerProjectSummary(svc *BoardService, projects map[protocol.ProjectID]string) string {
	if len(projects) == 0 {
		return ""
	}
	settings, err := svc.store.ListChartersMap()
	if err != nil {
		return ""
	}
	ids := slices.Collect(maps.Keys(projects))
	slices.SortFunc(ids, func(a, b protocol.ProjectID) int {
		if cmp := strings.Compare(projects[a], projects[b]); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.String(), b.String())
	})
	var b strings.Builder
	b.WriteString("Projects you manage (use the exact ID when assigning work):")
	for _, id := range ids[:min(len(ids), 20)] {
		c := settings[id]
		fmt.Fprintf(&b, "\n- %s (%s)", compactLine(projects[id], 80), id)
		if c.Autonomy == assistant.AutonomyObserve {
			b.WriteString(" | read-only")
		}
		if c.Goal != "" {
			fmt.Fprintf(&b, " | goal: %s", compactLine(c.Goal, 120))
		}
		if c.Health != assistant.HealthUnknown {
			fmt.Fprintf(&b, " | health: %s", c.Health)
		}
		if c.Status != "" {
			fmt.Fprintf(&b, " | status: %s", compactLine(c.Status, 120))
		}
	}
	if len(ids) > 20 {
		fmt.Fprintf(&b, "\n... and %d more.", len(ids)-20)
	}
	return b.String()
}
