package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	testprotocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestDeletedLinkedSessionOpensDraftOnItsExecutor(t *testing.T) {
	cat := i18n.New(Locales)
	local, executor := protocol.NodeID{1}, protocol.NodeID{2}
	item := service.Item{
		ID: 6, Node: local, ExecutionNode: executor, Title: "Investigate overflow", Status: service.Done,
		Project: protocol.ProjectID{3}, Worktree: protocol.WorktreeID{4}, Assignment: protocol.SessionID{42},
	}
	var drafts, lookups int
	wb := &workbench{items: []service.Item{item}, services: view.Services{
		Node: local,
		Snapshot: func(protocol.NodeID) (*testprotocol.Snapshot, bool) {
			t.Fatal("copied the node inventory")
			return nil, false
		},
		SessionExists: func(node protocol.NodeID, id protocol.SessionID) (bool, bool) {
			lookups++
			if node != executor || id != item.Assignment {
				t.Fatalf("unexpected lookup %s/%s", node, id)
			}
			return false, true
		},
		OpenDraftAt: func(node protocol.NodeID, project protocol.ProjectID, tree protocol.WorktreeID) {
			drafts++
			if node != executor || project != item.Project || tree != item.Worktree {
				t.Fatalf("unexpected draft scope %s/%s/%s", node, project, tree)
			}
		},
	}}
	win := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		ui.Column(c).Fill().Children(func() { renderTaskLinkedSessionsCard(c, wb, item, wb.linkedSessionsForItem(item)) })
	}, 480, 240)
	win.Frame()
	win.Frame()
	row, ok := win.AccessByRole(ui.RoleButton, item.Title)
	if !ok || lookups != 0 {
		t.Fatalf("action missing or queried on render: available=%v lookups=%d", ok, lookups)
	}
	win.ClickAt(row.Bounds.X+row.Bounds.W/2, row.Bounds.Y+row.Bounds.H/2)
	win.Frame()
	if lookups != 1 || drafts != 1 {
		t.Fatalf("opened %d drafts after %d inventory checks", drafts, lookups)
	}
}

func TestDeletedBotSessionUsesItsOriginalDesktopContact(t *testing.T) {
	local, foreign := protocol.NodeID{1}, protocol.NodeID{2}
	role, other := protocol.RoleID{3}, protocol.RoleID{4}
	missing := protocol.SessionID{5}
	target := "role:" + role.String()
	var mounted view.ConversationSpec
	var focused protocol.SessionID
	wb := &workbench{
		visible: func() bool { return true },
		data:    catalog{roleDetails: map[string]roleMeta{}, teamDetails: map[string]teamMeta{}},
		bindings: []service.Binding{
			{Scope: service.Scope{Node: foreign, Target: "role:" + other.String()}, Ready: true, Session: missing},
			{Scope: service.Scope{Node: local, Target: target}, Ready: true, Session: missing},
		},
		services: view.Services{
			Node: local,
			SessionExists: func(node protocol.NodeID, id protocol.SessionID) (bool, bool) {
				return false, node == local && id == missing
			},
			OpenSession: func(protocol.NodeID, protocol.SessionID) { t.Fatal("lost the bound Bot") },
			MountConversation: func(spec view.ConversationSpec) view.Conversation {
				mounted = spec
				return view.Conversation{
					Render:       func(*ui.Context) {},
					FocusSession: func(id protocol.SessionID) bool { focused = id; return false },
				}
			},
		},
	}
	wb.data.addRoster([]protocol.RoleProfile{{ID: role, Name: "Reviewer"}, {ID: other, Name: "Builder"}}, nil)
	wb.openSessionLink(nil, local, missing)
	if wb.selected != target || wb.opened == nil || *wb.opened != (protocol.SessionID{}) || focused != missing ||
		mounted.Draft == nil || mounted.Draft.Role != role {
		t.Fatalf("missing Bot history selected %q, focused %s, draft %+v", wb.selected, focused, mounted.Draft)
	}
}

func TestUnknownSessionInventoryKeepsRequestedPanel(t *testing.T) {
	local, session := protocol.NodeID{1}, protocol.SessionID{2}
	var tab view.PanelTabSpec
	var mounts int
	wb := &workbench{visible: func() bool { return true }, services: view.Services{
		Node: local,
		Snapshot: func(protocol.NodeID) (*testprotocol.Snapshot, bool) {
			t.Fatal("copied the node inventory")
			return nil, false
		},
		SessionExists: func(protocol.NodeID, protocol.SessionID) (bool, bool) { return false, false },
		OpenDraftAt: func(protocol.NodeID, protocol.ProjectID, protocol.WorktreeID) {
			t.Fatal("discarded the session before the first snapshot")
		},
		OpenPanelTab: func(spec view.PanelTabSpec) bool { tab = spec; return true },
		MountConversation: func(spec view.ConversationSpec) view.Conversation {
			mounts++
			if spec.Node != local || spec.Session != session {
				t.Fatalf("mount = %v/%v", spec.Node, spec.Session)
			}
			return view.Conversation{Render: func(*ui.Context) {}}
		},
	}}
	cat := i18n.New(Locales)
	win := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		if tab.Render == nil {
			wb.openSessionPanel(c, local, session)
		}
		ui.Column(c).Fill().Children(func() { tab.Render(c) })
	}, 480, 320)
	win.Frame()
	win.Frame()
	if mounts != 1 {
		t.Fatalf("mounted %d times for one panel", mounts)
	}
}
