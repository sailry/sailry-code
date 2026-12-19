package inbox

import "github.com/sailry/sailry-code/internal/mobile/wire"

// Agent is display-only. A child edge does not authorize a session action.
type Agent struct {
	ID, Name, Status string
}

func activeAgents(page wire.Object) []Agent {
	parent := wire.String(page, "session")
	var agents []Agent
	seen := map[string]bool{}
	for _, child := range wire.Objects(page, "children") {
		origin, run := object(child, "origin"), object(child, "run")
		id, status := wire.String(run, "session"), wire.String(run, "status")
		if parent == "" || wire.String(origin, "session") != parent || id == "" || id == parent || seen[id] {
			continue
		}
		switch status {
		case "queued", "running", "stopping":
			seen[id] = true
			agents = append(agents, Agent{ID: id, Name: wire.String(child, "name"), Status: status})
		}
	}
	return agents
}
