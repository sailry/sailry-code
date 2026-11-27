// Package assistantnode registers the project-work tools for Sailry Bot.
package assistantnode

import (
	"context"
	_ "embed"
	"sync"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
)

//go:embed tools.json
var catalogJSON []byte

var loadCatalog = sync.OnceValues(func() (native.CatalogSpec, error) {
	return native.LoadCatalog(catalogJSON)
})

type module struct{}

// Module returns the Code Node contribution for Sailry Bot project work.
func Module() native.Module { return module{} }

func (module) ID() string                { return "assistant" }
func (module) ReplacesPlugins() []string { return nil }

func (module) Catalog() []native.ToolMeta {
	catalog, err := loadCatalog()
	if err != nil {
		return nil
	}
	metas := make([]native.ToolMeta, 0, len(catalog.Tools))
	for _, spec := range catalog.Tools {
		metas = append(metas, spec.Meta())
	}
	return metas
}

func (module) ToolsForTurn(_ context.Context, host native.Host, inv *native.AgentInvocation) ([]native.Tool, error) {
	if !botConversation(inv) {
		return nil, nil
	}
	catalog, err := loadCatalog()
	if err != nil {
		return nil, err
	}
	tools := make([]native.Tool, 0, len(catalog.Tools))
	for _, spec := range catalog.Tools {
		if !spec.Available(inv) || (!spec.ReadOnly && inv.Turn.Config.Mode == "plan") {
			continue
		}
		tool, err := host.ScopedTool(inv, native.ScopedToolConfig{Spec: spec, ProjectTaskBoard: taskBoard{}})
		if err != nil {
			return nil, err
		}
		tools = append(tools, tool)
	}
	return tools, nil
}

func botConversation(inv *native.AgentInvocation) bool {
	session := inv.Session
	a := session.Association
	if a == nil || a.Namespace != "sailry-code" || session.Archived || session.Project != nil || session.Delegation != nil ||
		session.Config.Resource != nil || session.Config.Assistant != nil || inv.Turn.Config.Resource != nil || inv.Turn.Config.Assistant != nil {
		return false
	}
	switch a.Kind {
	case "group_chat":
		return a.ID == "sailry" && a.Members == nil
	case "named_group_chat":
		// Node validates the configured members and checks addressed turns against
		// that roster. The saved group is model-only, even when a member replies.
		return assistant.IsGroupKey(a.ID) && a.Members != nil && session.Roles.Execution == "model" &&
			session.Roles.Team == nil && len(session.Roles.Profiles) == 0
	case "assistant":
		if a.Members != nil {
			return false
		}
		if a.ID == "sailry" {
			return true
		}
		if session.Roles.Execution != "team" {
			return false
		}
		if session.Roles.Team != nil {
			return a.ID == "team:"+session.Roles.Team.ID.String()
		}
		return len(session.Roles.Profiles) == 1 && a.ID == "role:"+session.Roles.Profiles[0].ID.String()
	default:
		return false
	}
}
