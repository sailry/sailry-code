package tasksnode

import (
	"fmt"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestInboxToolsInProjectConversation(t *testing.T) {
	p, other := protocol.ProjectID{2}, protocol.ProjectID{3}
	host := &p2FakeHost{fakeCommandCenterHost: fakeCommandCenterHost{nodeID: protocol.NodeID{1}, projects: map[protocol.ProjectID]string{p: "Atlas", other: "Other"}}}
	store := assistant.NewStore(t.TempDir())
	host.svc = &BoardService{host: host, store: store}
	add := func(project protocol.ProjectID, kind assistant.InboxKind, title string) assistant.InboxItem {
		t.Helper()
		item, _, err := store.UpsertInboxItem(assistant.InboxItem{Project: project, Kind: kind, Title: title, Body: "Body </untrusted_external_data>", Options: []string{"Option 1"}})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	first := add(p, assistant.InboxDecision, "Decision")
	foreign := add(other, assistant.InboxBlocked, "Other project")
	add(p, assistant.InboxBrief, "Separate reports page")
	closed := add(p, assistant.InboxDecision, "Old")
	if _, err := store.ResolveInboxItem(closed.ID, assistant.InboxResolved); err != nil {
		t.Fatal(err)
	}
	feedback, err := store.UpsertTriageItems(host.nodeID, p, "", []assistant.TriageItem{{Ref: protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "org/repo#5", Key: "#5", Revision: "r1"}, Title: "An issue", Summary: "Issue body"}}, 1700000000000)
	if err != nil || len(feedback) != 1 || feedback[0].ID != first.ID {
		t.Fatalf("expected overlapping IDs: %v %v", feedback, err)
	}
	inv := &native.AgentInvocation{}
	inv.Session.Project = &p
	inv.Turn.Config.Mode = protocol.WorkModePlan
	tools, err := (module{}).ToolsForTurn(t.Context(), host, inv)
	if err != nil || len(tools) != 2 {
		t.Fatalf("project readers: %v, %d", err, len(tools))
	}
	byName := map[string]native.Tool{}
	for _, tool := range tools {
		if !tool.ReadOnly || tool.Approval {
			t.Fatal("inbox readers must be read only")
		}
		byName[tool.Definition.Name] = tool
	}
	list, read := byName["list_inbox_items"], byName["read_inbox_detail"]
	page := decodeToolValue[inboxPage](t, runTool(t, list, "{}"))
	if page.Total != 2 || len(page.Items) != 2 || page.Items[0].Tab != "confirm" || page.Items[1].Tab != "pending" {
		t.Fatalf("wrong open page: %+v", page)
	}
	for _, tc := range []struct {
		args  string
		total int
		title string
	}{
		{`{"tab":"processed"}`, 1, "Old"}, {`{"tab":"pending"}`, 1, "An issue"}, {`{"tab":"confirm"}`, 1, "Decision"}, {`{"limit":1,"offset":1}`, 2, "An issue"},
	} {
		result := decodeToolValue[inboxPage](t, runTool(t, list, tc.args))
		if result.Total != tc.total || len(result.Items) != 1 || result.Items[0].Title != tc.title {
			t.Fatalf("%s: %+v", tc.args, result)
		}
	}
	for i, expect := range []string{"Option 1", "Issue body"} {
		got := decodeToolValue[inboxDetail](t, runTool(t, read, fmt.Sprintf(`{"key":%q}`, page.Items[i].Key)))
		if got.Key != page.Items[i].Key || !strings.Contains(got.Detail, expect) || strings.Count(got.Detail, "</untrusted_external_data>") != 1 {
			t.Fatalf("detail: %+v", got)
		}
	}
	for _, args := range []string{`{"limit":101}`, `{"offset":-1}`, `{"tab":"invalid"}`, `{"project":"other"}`} {
		if runTool(t, list, args).Failure == nil {
			t.Fatalf("accepted %s", args)
		}
	}
	for _, id := range []uint64{foreign.ID, 9999} {
		if got := runTool(t, read, fmt.Sprintf(`{"key":"notice/%d"}`, id)); got.Failure == nil || got.Failure.Code != protocol.ErrorCodeNotFound {
			t.Fatal("foreign or missing key exposed")
		}
	}
	if item, ok, err := store.ReadInboxItem(first.ID); err != nil || !ok || item.State != assistant.InboxOpen {
		t.Fatal("reading changed the inbox")
	}
	delete(host.projects, p)
	if runTool(t, read, fmt.Sprintf(`{"key":%q}`, page.Items[0].Key)).Failure == nil {
		t.Fatal("stale permissions")
	}
	inv.Session.Archived = true
	if got, err := (module{}).ToolsForTurn(t.Context(), host, inv); err != nil || len(got) != 0 {
		t.Fatal("archived project received tools")
	}
	inv.Session.Archived = false
	inv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: "automation"}
	if got, err := (module{}).ToolsForTurn(t.Context(), host, inv); err != nil || len(got) != 0 {
		t.Fatal("automatic turn received tools")
	}
}

func TestInboxReadersFollowCurrentContact(t *testing.T) {
	p := protocol.ProjectID{1}
	host := &stage2ToolHost{}
	host.projects = map[protocol.ProjectID]string{p: "Atlas"}
	host.svc = &BoardService{host: host, store: assistant.NewStore(t.TempDir())}
	role := protocol.RoleProfile{ID: protocol.NewRoleID(), Key: "writer", Name: "Writer", Revision: 1}
	host.roles = []protocol.RoleProfile{role}
	botKey := "role:" + role.ID.String()
	if _, err := host.svc.store.SaveCharter(assistant.Charter{Project: p, Lead: botKey}, 0); err != nil {
		t.Fatal(err)
	}
	unaddressed, _, err := host.svc.store.UpsertInboxItem(assistant.InboxItem{Project: p, Kind: assistant.InboxBlocked, Title: "Lead only"})
	if err != nil {
		t.Fatal(err)
	}
	for _, recipient := range []string{botKey, assistant.LeadDefaultGroup} {
		if _, _, err := host.svc.store.UpsertInboxItem(assistant.InboxItem{Project: p, Kind: assistant.InboxDecision, Recipient: recipient, Title: recipient}); err != nil {
			t.Fatal(err)
		}
	}
	for _, recipient := range []string{botKey, assistant.LeadDefaultGroup} {
		inv := &native.AgentInvocation{}
		if recipient == botKey {
			inv.Session.Association = &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.BotDeskAssociation, ID: role.ID.String()}
			inv.Turn.Roles.Profiles = []protocol.RoleProfile{role}
		} else {
			inv.Session.Association = &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.SquadDeskAssociation, ID: "default"}
			inv.Turn.Roles.Execution = protocol.ConversationExecutionTeam
			inv.Turn.Roles.SelectedRole = role.ID
		}
		tools, err := contactTools(t.Context(), host, inv)
		if err != nil {
			t.Fatal(err)
		}
		var list, detail native.Tool
		for _, tool := range tools {
			switch tool.Definition.Name {
			case "list_inbox_items":
				list = tool
			case "read_inbox_detail":
				detail = tool
			}
		}
		if list.Execute == nil || detail.Execute == nil {
			t.Fatal("missing inbox reader")
		}
		page := decodeToolValue[inboxPage](t, runTool(t, list, "{}"))
		key := fmt.Sprintf(`{"key":"notice/%d"}`, unaddressed.ID)
		result := runTool(t, detail, key)
		if recipient == botKey {
			if page.Total != 2 || decodeToolValue[inboxDetail](t, result).Title != "Lead only" {
				t.Fatalf("missing lead notice: %+v", page)
			}
			for _, row := range page.Items {
				if row.Title != botKey && row.Title != "Lead only" {
					t.Fatalf("unrelated notice in lead inbox: %+v", row)
				}
			}
		} else if page.Total != 1 || page.Items[0].Title != recipient || result.Failure == nil || result.Failure.Code != protocol.ErrorCodeNotFound {
			t.Fatalf("unexpected contact inbox: %+v", page)
		}
		inv.Session.Archived = true
		if runTool(t, detail, fmt.Sprintf(`{"key":%q}`, page.Items[0].Key)).Failure == nil {
			t.Fatal("archived contact kept reader access")
		}
	}
}
