package codedesktop_test

import (
	"testing"

	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	"github.com/sailry/sailry-harness/sdk/desktop/harness"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/projects"
	fixtures "github.com/sailry/sailry-harness/sdk/desktop/testing"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	tests "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestProductBotPaneRegistration(t *testing.T) {
	modules := append([]desktop.Module{projects.Register}, harness.Modules()...)
	for _, c := range []struct {
		name string
		a    desktop.Assembly
	}{
		{"harness", desktop.Assemble(modules...)},
		{"harnessPlusBot", desktop.Assemble(append(modules, bot.Register(bot.WithSidebarEmbed(5)))...)},
		{"code", codedesktop.Assembly()},
	} {
		t.Run(c.name, func(t *testing.T) {
			roleID := protocol.NewRoleID()
			node := protocol.NodeID{1}
			snap := &tests.Snapshot{Node: node, Roles: []protocol.RoleProfile{{ID: roleID, Name: "Example"}}}
			ctx := view.WithServices(t.Context(), view.Services{Node: node, Snapshot: func(protocol.NodeID) (*tests.Snapshot, bool) { return snap, true }})
			app := fixtures.NewLive(&fixtures.Data{Workspace: &fixtures.Workspace{}}, c.a)
			for _, pg := range c.a.WorkspacePages {
				if pg.Page != bot.PageID {
					continue
				}
				binding := pg.BindWindow(native.WindowContext{App: app, Context: ctx, Visible: func() bool { return true }})
				defer binding.Close()
				binding.Sync()
				target, ok := binding.WorkspaceTarget()
				if !ok {
					t.Fatal("missing target")
				}
				if !app.HasWorkspacePane(target.Kind) {
					t.Fatal("missing workspace pane")
				}
				if !app.OpenWorkspacePane(target.Kind, target.ID) {
					t.Errorf("failed to open registered %s pane", target.Kind)
				}
				return
			}
			t.Fatal("missing bot page")
		})
	}
}
