package tasksnode

import (
	"fmt"
	"slices"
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
	// Pasted desktop IDs work without first listing the inbox. A feedback
	// item and a notice can share a numeric ID but must never alias.
	for key, title := range map[string]string{
		fmt.Sprintf("triage/%d", feedback[0].ID): "An issue",
		fmt.Sprintf("notice/%d", first.ID):       "Decision",
		fmt.Sprintf("notice/%d", closed.ID):      "Old",
	} {
		got := decodeToolValue[inboxDetail](t, runTool(t, read, fmt.Sprintf(`{"key":%q}`, key)))
		if got.Key != key || got.Title != title {
			t.Fatalf("pasted key %q: %+v", key, got)
		}
	}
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

func TestProjectInboxDeletedPrivateSource(t *testing.T) {
	h, _, contact := privateBotFixture(t)
	store := h.svc.store
	p := protocol.ProjectID{1}
	team := "team:" + protocol.NewTeamID().String()
	inv := &native.AgentInvocation{}
	inv.Session.Project = &p
	tools, err := projectInboxTools(h, inv)
	if err != nil || len(tools) != 2 {
		t.Fatalf("project readers: %v, %d", err, len(tools))
	}
	readers := map[string]native.Tool{}
	for _, tool := range tools {
		readers[tool.Definition.Name] = tool
	}
	const now = 1700000000000
	plain, err := store.UpsertTriageItems(h.nodeID, p, "", []assistant.TriageItem{{Ref: protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "repo#9"}, Title: "No source"}}, now)
	if err != nil || len(plain) != 1 {
		t.Fatal(plain, err)
	}
	visible := []string{fmt.Sprintf("triage/%d", plain[0].ID)}
	var hidden []string
	var sources []assistant.ProjectSource
	var privateTask uint64
	for _, draft := range []assistant.ProjectSource{
		{Kind: assistant.SourceKindChannel, Driver: "weixin", TargetRecipient: team, Config: map[string]string{"bot_token": "fixture", "bot_id": "bot@im.bot"}},
		{Kind: assistant.SourceKindPlugin, PackageID: "acme.chat", Target: "group", TargetRecipient: team},
		{Kind: assistant.SourceKindPlugin, PackageID: "acme.tickets", Target: "support", SubscriptionContact: contact},
		{Kind: assistant.SourceKindPlugin, PackageID: "acme.tickets", Target: "public"},
	} {
		draft.Project, draft.Enabled = p, true
		src, err := store.SaveProjectSource(draft, 0)
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, src)
		receipt, err := store.IngestSourceReport(h.nodeID, src, assistant.SourceReport{SourceID: src.ID, EventID: "event", ExternalID: "request", Title: "Message", Body: "History"}, false, now)
		if err != nil || receipt.Triage == 0 {
			t.Fatalf("%s: %+v %v", src.Kind, receipt, err)
		}
		key := fmt.Sprintf("triage/%d", receipt.Triage)
		if src.TargetRecipient == "" {
			visible = append(visible, key)
			continue
		}
		hidden = append(hidden, key)
		if src.Kind == assistant.SourceKindPlugin {
			_, cards, err := store.PromoteToProjects(p, receipt.Triage, h.nodeID, []protocol.ProjectID{p}, team, "user", "", 0)
			if err != nil || len(cards) != 1 {
				t.Fatal(cards, err)
			}
			privateTask = cards[0].ID
			// The generated start notice also carries the original summary.
			notices, err := store.ListInbox(p, false)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range notices {
				if m.SourceStart() && m.Item == privateTask {
					hidden = append(hidden, fmt.Sprintf("notice/%d", m.ID))
				}
			}
		}
	}
	if len(hidden) != 3 {
		t.Fatalf("missing private fixture: %v", hidden)
	}
	check := func(phase string) {
		t.Helper()
		list := readers["list_inbox_items"]
		page := decodeToolValue[inboxPage](t, runTool(t, list, `{"tab":"all"}`))
		if page.Total != len(visible) {
			t.Errorf("%s: got %d items, want %d", phase, page.Total, len(visible))
		}
		if page := decodeToolValue[inboxPage](t, runTool(t, list, fmt.Sprintf(`{"task":%d}`, privateTask))); page.Total != 0 {
			t.Errorf("%s: private feedback visible by task", phase)
		}
		for _, key := range append(slices.Clone(visible), hidden...) {
			res := runTool(t, readers["read_inbox_detail"], fmt.Sprintf(`{"key":%q}`, key))
			if slices.Contains(visible, key) {
				if got := decodeToolValue[inboxDetail](t, res); got.Key != key {
					t.Errorf("%s: lost %s", phase, key)
				}
			} else if res.Failure == nil || res.Failure.Code != protocol.ErrorCodeNotFound {
				t.Errorf("%s: exposed %s", phase, key)
			}
		}
	}
	check("bound")
	for _, src := range sources {
		if err := store.DeleteProjectSource(p, src.ID, src.Revision); err != nil {
			t.Fatal(err)
		}
	}
	check("deleted")
	delete(h.projects, p)
	hidden = append(hidden, visible...)
	visible = nil
	check("revoked")
}

func TestInboxByTaskNumberInProjectChat(t *testing.T) {
	p, other := protocol.ProjectID{2}, protocol.ProjectID{3}
	host := &p2FakeHost{fakeCommandCenterHost: fakeCommandCenterHost{nodeID: protocol.NodeID{1}, projects: map[protocol.ProjectID]string{p: "Atlas", other: "Other"}}}
	store := assistant.NewStore(t.TempDir())
	host.svc = &BoardService{host: host, store: store}
	feedback, err := store.UpsertTriageItems(host.nodeID, p, "", []assistant.TriageItem{{Ref: protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "org/repo#9", Key: "#9", Revision: "r1"}, Title: "Linked issue"}}, 1700000000000)
	if err != nil || len(feedback) != 1 {
		t.Fatal("seed feedback", err)
	}
	_, card, err := store.PromoteTriageItem(p, feedback[0].ID, host.nodeID, "self", "user", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint64{card.ID, 0} {
		if _, _, err := store.UpsertInboxItem(assistant.InboxItem{Project: p, Kind: assistant.InboxDecision, Title: fmt.Sprintf("Decision %d", id), Item: id}); err != nil {
			t.Fatal(err)
		}
	}
	for _, project := range []protocol.ProjectID{p, other} {
		inv := &native.AgentInvocation{}
		inv.Session.Project = &project
		inv.Turn.Config.Mode = protocol.WorkModeCode
		tools, err := (module{}).ToolsForTurn(t.Context(), host, inv)
		if err != nil {
			t.Fatal(err)
		}
		var list, read native.Tool
		for _, tool := range tools {
			switch tool.Definition.Name {
			case "list_inbox_items":
				list = tool
			case "read_inbox_detail":
				read = tool
			}
		}
		if list.Execute == nil || read.Execute == nil || !list.ReadOnly || runTool(t, list, `{"task":0}`).Failure == nil {
			t.Fatal("missing read-only filter or accepted invalid task")
		}
		detail := runTool(t, read, fmt.Sprintf(`{"key":"triage/%d"}`, feedback[0].ID))
		if project == p {
			if got := decodeToolValue[inboxDetail](t, detail); got.Item != card.ID {
				t.Fatalf("same-project detail lost task %d: %+v", card.ID, got)
			}
		} else if detail.Failure == nil || detail.Failure.Code != protocol.ErrorCodeNotFound {
			t.Fatal("foreign feedback accessible by key")
		}
		for args, want := range map[string]int{
			`{"tab":"processed"}`:                                 1,
			fmt.Sprintf(`{"task":%d}`, card.ID):                   2,
			fmt.Sprintf(`{"task":%d,"tab":"processed"}`, card.ID): 1,
			fmt.Sprintf(`{"task":%d,"tab":"open"}`, card.ID):      1,
			`{"task":99999}`:                                      0,
			`{}`:                                                  2,
		} {
			if project == other {
				want = 0
			}
			page := decodeToolValue[inboxPage](t, runTool(t, list, args))
			if page.Total != want {
				t.Errorf("project %s %s: %+v, want %d", project, args, page, want)
			}
			for _, row := range page.Items {
				if args != "{}" && row.Item != card.ID {
					t.Errorf("%s returned item %d, want %d", args, row.Item, card.ID)
				}
			}
		}
	}
}

func TestInboxSplitFeedbackByTask(t *testing.T) {
	h, inv, contact := privateBotFixture(t)
	store := h.svc.store
	p, other := protocol.ProjectID{1}, protocol.ProjectID{2}
	src, err := store.SaveProjectSource(assistant.ProjectSource{Project: p, AdditionalProjects: []protocol.ProjectID{other}, Kind: assistant.SourceKindPlugin, PackageID: "acme.tickets", Target: "support", SubscriptionContact: contact, Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := store.IngestSourceReport(h.nodeID, src, assistant.SourceReport{SourceID: src.ID, EventID: "push-1", ExternalID: "ticket-8", Title: "Checkout", Body: "Payment failed"}, false, 1700000000000)
	if err != nil {
		t.Fatal(err)
	}
	// Select the other project first, making its task the stored primary.
	before, cards, err := store.PromoteToProjects(p, receipt.Triage, h.nodeID, []protocol.ProjectID{other, p}, "self", "user", "", 0)
	if err != nil || len(cards) != 2 || before.CardID != cards[0].ID || cards[1].Project != p {
		t.Fatalf("split feedback: %+v %+v %v", before, cards, err)
	}
	key := fmt.Sprintf("triage/%d", before.ID)
	byTask := func(id uint64) string { return fmt.Sprintf(`{"task":%d}`, id) }
	project := &native.AgentInvocation{}
	project.Session.Project = &p
	project.Turn.Config.Mode = protocol.WorkModePlan
	tools, err := (module{}).ToolsForTurn(t.Context(), h, project)
	if err != nil || len(tools) != 2 {
		t.Fatalf("project readers: %v, %d", err, len(tools))
	}
	readers := map[string]native.Tool{}
	for _, tool := range tools {
		if !tool.ReadOnly || tool.Approval {
			t.Fatalf("unexpected reader permissions: %s", tool.Definition.Name)
		}
		readers[tool.Definition.Name] = tool
	}
	check := func(tools map[string]native.Tool, args string, total int, item uint64) {
		t.Helper()
		page := decodeToolValue[inboxPage](t, runTool(t, tools["list_inbox_items"], args))
		if page.Total != total || len(page.Items) != total || total == 1 && (page.Items[0].Key != key || page.Items[0].Item != item) {
			t.Fatalf("%s: %+v, want %d rows and item %d", args, page, total, item)
		}
	}
	check(readers, byTask(cards[1].ID), 1, cards[1].ID)
	check(readers, byTask(cards[0].ID), 0, 0)
	check(readers, `{"tab":"all"}`, 1, 0)
	detail := decodeToolValue[inboxDetail](t, runTool(t, readers["read_inbox_detail"], fmt.Sprintf(`{"key":%q}`, key)))
	if detail.Item != 0 || !strings.Contains(detail.Detail, "Payment failed") || strings.Contains(detail.Detail, "#T-") {
		t.Fatalf("unexpected split detail: %+v", detail)
	}
	// The subscribed Bot can see the feedback but owns neither task.
	bot := privateBotTools(t, h, inv)
	check(bot, `{"tab":"all"}`, 1, 0)
	check(bot, byTask(cards[1].ID), 0, 0)
	delete(h.projects, p)
	check(readers, byTask(cards[1].ID), 0, 0)
	after, ok, err := store.ReadTriageItem(before.ID)
	if err != nil || !ok || after.CardID != before.CardID || !slices.Equal(after.CardIDs, before.CardIDs) || after.Status != before.Status || after.UpdatedAt != before.UpdatedAt {
		t.Fatalf("reading changed the split: %+v %v", after, err)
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
			case "list_project_reports", "manage_project_report":
				if recipient == assistant.LeadDefaultGroup {
					t.Fatal("group received private report tools")
				}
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

func privateBotFixture(t *testing.T) (*stage2ToolHost, *native.AgentInvocation, string) {
	t.Helper()
	h := &stage2ToolHost{}
	h.nodeID = protocol.NodeID{1}
	h.projects = map[protocol.ProjectID]string{{1}: "Alpha", {2}: "Beta"}
	h.svc = &BoardService{host: h, store: assistant.NewStore(t.TempDir())}
	role := protocol.RoleProfile{ID: protocol.NewRoleID(), Key: "writer", Name: "Writer", Revision: 1}
	h.roles = []protocol.RoleProfile{role}
	inv := &native.AgentInvocation{}
	inv.Session.Association = &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.BotDeskAssociation, ID: role.ID.String()}
	inv.Turn.Roles.Profiles = h.roles
	return h, inv, "role:" + role.ID.String()
}

func privateBotTools(t *testing.T, h *stage2ToolHost, inv *native.AgentInvocation) map[string]native.Tool {
	t.Helper()
	tools, err := contactTools(t.Context(), h, inv)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]native.Tool{}
	for _, tool := range tools {
		name := tool.Definition.Name
		if _, dup := out[name]; dup {
			t.Fatalf("duplicate tool %q", name)
		}
		out[name] = tool
	}
	return out
}

func TestContactTriageMatchesInbox(t *testing.T) {
	h, inv, key := privateBotFixture(t)
	var other uint64
	for id := range h.projects {
		lead := key
		if id[0] == 2 {
			lead = assistant.LeadDefaultGroup
		}
		if _, err := h.svc.store.SaveCharter(assistant.Charter{Project: id, Lead: lead, Autonomy: assistant.AutonomyPropose}, 0); err != nil {
			t.Fatal(err)
		}
		items, err := h.svc.store.UpsertTriageItems(h.nodeID, id, "", []assistant.TriageItem{{Ref: protocol.ExternalRef{Provider: "github", Kind: "issue", ID: fmt.Sprintf("repo#%d", id[0]), Key: "#5", Revision: "r1"}, Title: h.projects[id]}}, 1700000000000)
		if err != nil || len(items) != 1 {
			t.Fatalf("%v %v", items, err)
		}
		if id[0] == 2 {
			other = items[0].ID
		}
	}
	tools := privateBotTools(t, h, inv)
	inbox := decodeToolValue[inboxPage](t, runTool(t, tools["list_inbox_items"], "{}"))
	if inbox.Total != 1 || inbox.Items[0].Title != "Alpha" {
		t.Fatal(inbox)
	}
	type result struct{ Items []assistant.TriageItem }
	list := decodeToolValue[result](t, runTool(t, tools["list_triage_items"], "{}"))
	if len(list.Items) != 1 || list.Items[0].Title != "Alpha" {
		t.Errorf("other contact feedback in list: %d", len(list.Items))
	}
	for name, args := range map[string]string{"read_triage_detail": fmt.Sprintf(`{"id":%d}`, other), "triage_external_item": fmt.Sprintf(`{"id":%d,"action":"dismiss"}`, other)} {
		if res := runTool(t, tools[name], args); res.Failure == nil || res.Failure.Code != protocol.ErrorCodeNotFound {
			t.Errorf("other contact feedback accessible through %s", name)
		}
	}
	if item, _, err := h.svc.store.ReadTriageItem(other); err != nil || item.Status != assistant.TriageOpen {
		t.Error("other contact feedback modified")
	}
	if len(list.Items) == 1 {
		if res := runTool(t, tools["triage_external_item"], fmt.Sprintf(`{"id":%d,"action":"dismiss"}`, list.Items[0].ID)); res.Failure != nil {
			t.Fatal(res.Failure)
		}
	}
}

func TestContactNoticeActionsAndReportCounts(t *testing.T) {
	h, inv, contact := privateBotFixture(t)
	store := h.svc.store
	p := protocol.ProjectID{1}
	add := func(kind assistant.InboxKind, recipient, key string) assistant.InboxItem {
		t.Helper()
		m, _, err := store.UpsertInboxItem(assistant.InboxItem{Kind: kind, Recipient: recipient, Project: p, Title: "Notice", Key: key})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := add(assistant.InboxBlocked, contact, "a")
	other := add(assistant.InboxDecision, assistant.LeadDefaultGroup, "b")
	approval := add(assistant.InboxApproval, contact, "c")
	add(assistant.InboxBrief, contact, "brief")
	tools := privateBotTools(t, h, inv)
	update := tools["update_inbox_notice"]
	if update.Execute == nil || !update.Approval || update.ReadOnly {
		t.Fatal("missing approval-gated tool")
	}
	change := func(id uint64, action string) native.ToolResult {
		return runTool(t, update, fmt.Sprintf(`{"key":"notice/%d","action":%q}`, id, action))
	}
	if change(other.ID, "resolve").Failure == nil || change(approval.ID, "resolve").Failure == nil || change(m.ID, "delete").Failure == nil {
		t.Fatal("accepted an invalid notice action")
	}
	report, err := buildListProjectReportsTool(catalogSpec(t, "list_project_reports"), h, h.svc)
	if err != nil {
		t.Fatal(err)
	}
	count := func(want int) {
		t.Helper()
		type summary struct {
			Projects []struct {
				Open int `json:"open_inbox_count"`
			}
		}
		got := decodeToolValue[summary](t, runTool(t, report, fmt.Sprintf(`{"project":%q}`, p.String())))
		if len(got.Projects) != 1 || got.Projects[0].Open != want {
			t.Fatalf("pending count should exclude briefs: %+v", got)
		}
	}
	count(3)
	if res := change(m.ID, "resolve"); res.Failure != nil {
		t.Fatal(res.Failure)
	}
	count(2)
	if res := change(m.ID, "reopen"); res.Failure != nil {
		t.Fatal(res.Failure)
	}
	count(3)
	reassigned := add(m.Kind, assistant.LeadDefaultGroup, m.Key)
	if reassigned.ID != m.ID {
		t.Fatal("fixture did not update notice in place")
	}
	if _, _, err := store.UpdateInboxNotice(m, false); err != assistant.ErrRevisionConflict {
		t.Fatalf("stale recipient: %v", err)
	}
	if change(m.ID, "resolve").Failure == nil {
		t.Fatal("former recipient retained access")
	}
	inv.Turn.Config.Mode = protocol.WorkModePlan
	if privateBotTools(t, h, inv)["update_inbox_notice"].Execute != nil {
		t.Fatal("plan mode can update notices")
	}
}

func TestInboxWritesRecheckGroupLead(t *testing.T) {
	h, inv, _ := privateBotFixture(t)
	first, next := h.roles[0].ID, protocol.NewRoleID()
	team := protocol.NewTeamID()
	contact := "team:" + team.String()
	h.teams = []protocol.TeamProfile{{ID: team, Revision: 1, Members: []protocol.RoleID{first, next}, Lead: &first}}
	inv.Session.Association = &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.SquadDeskAssociation, ID: team.String()}
	inv.Turn.Roles.Team = &protocol.TeamReference{ID: team, Revision: 1}
	inv.Turn.Roles.SelectedRole = first
	inv.Turn.Roles.Execution = protocol.ConversationExecutionTeam
	project := protocol.ProjectID{1}
	store := h.svc.store
	if _, err := store.SaveCharter(assistant.Charter{Project: project, Lead: contact, Autonomy: assistant.AutonomyPropose}, 0); err != nil {
		t.Fatal(err)
	}
	notice, _, err := store.UpsertInboxItem(assistant.InboxItem{Kind: assistant.InboxBlocked, Recipient: contact, Project: project, Title: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	items, err := store.UpsertTriageItems(h.nodeID, project, "", []assistant.TriageItem{{Ref: protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "repo#5", Key: "#5", Revision: "r1"}, Title: "Review issue"}}, 1700000000000)
	if err != nil {
		t.Fatal(err)
	}
	tools := privateBotTools(t, h, inv)
	h.teams[0].Lead = &next
	h.teams[0].Revision++
	for name, args := range map[string]string{
		"update_inbox_notice":  fmt.Sprintf(`{"key":"notice/%d","action":"resolve"}`, notice.ID),
		"triage_external_item": fmt.Sprintf(`{"id":%d,"action":"dismiss"}`, items[0].ID),
	} {
		if tools[name].Execute == nil {
			t.Fatalf("lead missing %s", name)
		}
		if res := runTool(t, tools[name], args); res.Failure == nil || res.Failure.Code != protocol.ErrorCodePermissionDenied {
			t.Errorf("%s should reject the former lead", name)
		}
	}
}
