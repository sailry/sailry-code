package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	"github.com/sailry/sailry-harness/sdk/desktop/harness"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/projects"
	fixtures "github.com/sailry/sailry-harness/sdk/desktop/testing"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	sdkproto "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestPreReviewBannerThroughBotWorkspace(t *testing.T) {
	for _, mode := range []string{"page", "pane"} {
		t.Run(mode, func(t *testing.T) {
			node, role := protocol.NodeID{1}, protocol.RoleID{1}
			contact := "role:" + role.String()
			board := NewBoard()
			b := board.view
			b.state.Items = []service.Item{{ID: 1, UpdatedAt: 2, Owner: contact, WorkExecutor: contact, Title: "First task", Status: service.InProgress, PreReviewStatus: service.PreReviewPending}}
			snap := &sdkproto.Snapshot{Node: node, Roles: []protocol.RoleProfile{{ID: role, Name: "Luna"}}}
			connected, opened := true, ""
			ctx := view.WithServices(t.Context(), view.Services{
				Node: node, Connected: func() bool { return connected },
				Snapshot: func(protocol.NodeID) (*sdkproto.Snapshot, bool) { return snap, true },
				MountConversation: func(view.ConversationSpec) view.Conversation {
					return view.Conversation{Render: func(*ui.Context) { ui.Text("Conversation") }}
				},
				OpenPanelTab: func(spec view.PanelTabSpec) bool { opened = spec.Key; return true },
			})
			mods := append([]desktop.Module{projects.Register}, harness.Modules()...)
			assembly := desktop.Assemble(append(mods, bot.Register(append(BotOptions(board), bot.WithSidebarEmbed(5))...), Module(board))...)
			app := fixtures.NewLive(&fixtures.Data{Workspace: &fixtures.Workspace{}}, assembly)
			var binding native.WindowBinding
			for _, page := range assembly.WorkspacePages {
				if page.Page == bot.PageID {
					binding = page.BindWindow(native.WindowContext{App: app, Context: ctx, Visible: func() bool { return true }})
					break
				}
			}
			defer binding.Close()
			binding.Sync()
			target, ok := binding.WorkspaceTarget()
			if !ok {
				t.Fatal("missing Bot workspace target")
			}
			if mode == "pane" && !app.OpenWorkspacePane(target.Kind, target.ID) {
				t.Fatal("could not open Bot pane")
			}
			catalog := i18n.New(assembly.Locales...)
			tt := ui.NewTesterWith(func() {
				c := ui.Current()
				if mode == "pane" {
					app.View(c)
				} else {
					i18n.Bind(c, catalog)
					binding.Render(c)
				}
			}, 1152, 780, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			defer tt.Close()
			tt.SetLocale("en")
			frame := func() { tt.Frame(); tt.Frame() }
			frame()
			button, ok := tt.AccessByRole(ui.RoleButton, "Wrapping up #T-1")
			if !ok || !tt.HasText("First task") {
				t.Fatalf("missing banner: %q", tt.Texts())
			}
			point := button.Bounds.Center()
			tt.Press(point, 0)
			for range 5 {
				binding.Sync()
				app.Notify()
				b.invalidate()
				frame()
			}
			// A second review changes the list without replacing the first
			// button while its pointer is held.
			b.state.Items = append(b.state.Items, service.Item{
				ID: 2, UpdatedAt: 1, Owner: contact, WorkExecutor: contact, Title: "Second task", Status: service.InProgress, PreReviewStatus: service.PreReviewPending,
			})
			b.contacts = contactTaskIndex{}
			b.invalidate()
			frame()
			if !tt.HasText("Second task") {
				t.Fatal("missing additional review")
			}
			tt.Release(point)
			frame()
			if opened != "task:1" {
				t.Errorf("lost banner click, opened %q", opened)
			}
			connected = false
			binding.Sync()
			frame()
			if !b.readOnly {
				t.Fatal("stale write permission")
			}
			connected = true
			binding.Sync()
			frame()
			if b.readOnly {
				t.Fatal("stale read-only state")
			}
			b.state.Items[0].Title = "Updated task"
			b.contacts = contactTaskIndex{}
			b.invalidate()
			frame()
			if !tt.HasText("Updated task") || tt.HasText("First task") {
				t.Fatal("stale task title")
			}
			b.state.Items[0].PreReviewStatus = ""
			b.contacts = contactTaskIndex{}
			b.invalidate()
			frame()
			if tt.HasText("Wrapping up #T-1") || !tt.HasText("Wrapping up #T-2") {
				t.Fatal("review list did not follow completion")
			}
			b.state.Items = nil
			b.contacts = contactTaskIndex{}
			b.invalidate()
			frame()
			if tt.HasText("Wrapping up #T-2") {
				t.Fatal("empty review banner still visible")
			}
		})
	}
}
