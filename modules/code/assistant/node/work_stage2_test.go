package assistantnode

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

// workHost is a fake Node for the Work page's stage-2 tools and commands.
type workHost struct {
	stage2ToolHost
}

func newWorkHost(t *testing.T, projects map[protocol.ProjectID]string) (*workHost, *BoardService, *assistant.Store) {
	t.Helper()
	store := assistant.NewStore(t.TempDir())
	host := &workHost{}
	host.nodeID = protocol.NodeID{1}
	host.now = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	host.projects = projects
	svc := &BoardService{host: host, store: store}
	host.svc = svc
	return host, svc, store
}

// importWaitingTask records a dispatched task whose execution session has
// reported question in project.
func importWaitingTask(t *testing.T, store *assistant.Store, node protocol.NodeID, project protocol.ProjectID, session protocol.SessionID, title, question string) assistant.Item {
	t.Helper()
	turn := protocol.TurnID{0x77, session[1]}
	work := protocol.ProjectTaskWork{
		ID: protocol.RequestID{0x88, session[1]}, Project: project, Title: title, Message: title,
		ModelExecutor: true, Session: &session, Turn: &turn, State: protocol.ProjectTaskWorkNeedsInput,
		Detail: question, Revision: 1, CreatedAt: 1, UpdatedAt: 1,
	}
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatal(err)
	}
	items, _, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Assignment == session {
			if it.NeedsInput != question {
				t.Fatalf("imported task = %+v, want waiting on %q", it, question)
			}
			return it
		}
	}
	t.Fatalf("no task linked to %s", session)
	return assistant.Item{}
}

func catalogSpec(t *testing.T, name string) native.ToolSpec {
	t.Helper()
	catalog, err := loadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range catalog.Tools {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("%s missing from tools.json", name)
	return native.ToolSpec{}
}

func runTool(t *testing.T, tool native.Tool, args string) native.ToolResult {
	t.Helper()
	return tool.Execute(context.Background(), native.ToolRequest{ID: "call-1", Name: tool.Definition.Name, Arguments: json.RawMessage(args)})
}

type sessionListResult struct {
	Sessions []struct {
		Session  protocol.SessionID `json:"session"`
		Project  protocol.ProjectID `json:"project"`
		Status   string             `json:"status"`
		Reply    string             `json:"latest_reply"`
		Question string             `json:"pending_question"`
		Task     *struct {
			Item uint64 `json:"item"`
		} `json:"task"`
	} `json:"sessions"`
	Total int `json:"total"`
}

func decodeToolValue[T any](t *testing.T, res native.ToolResult) T {
	t.Helper()
	if res.Failure != nil {
		t.Fatalf("tool failed: %+v", res.Failure)
	}
	raw, err := json.Marshal(res.Value)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestListProjectSessionsScopeStatusAndCaps(t *testing.T) {
	alpha, beta := protocol.ProjectID{0xa1}, protocol.ProjectID{0xb2}
	host, svc, store := newWorkHost(t, map[protocol.ProjectID]string{alpha: "Alpha", beta: "Beta"})
	waiting, running, done, idle := protocol.SessionID{0x10, 1}, protocol.SessionID{0x10, 2}, protocol.SessionID{0x10, 3}, protocol.SessionID{0x10, 4}
	task := importWaitingTask(t, store, host.nodeID, alpha, waiting, "Migrate rows", "Should legacy rows be kept?")
	runningRun := protocol.ConversationRun{Status: protocol.ConversationStatusRunning}
	host.projectSessions = map[protocol.ProjectID][]native.ProjectSession{
		alpha: {
			{Session: protocol.Session{ID: idle, CreationOrder: 4}, Reply: strings.Repeat("长", 300)},
			{Session: protocol.Session{ID: running, CreationOrder: 2, Activity: protocol.ActivitySummary{Run: &runningRun}}},
			{Session: protocol.Session{ID: waiting, CreationOrder: 1}, Reply: "I need a decision."},
		},
		beta: {{Session: protocol.Session{ID: done, CreationOrder: 3, Archived: true}}},
	}
	spec := catalogSpec(t, "list_project_sessions")

	// The built-in Bot sees every authorized project, newest first.
	tool, err := buildListProjectSessionsTool(spec, host, svc, protocol.ProjectID{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !tool.ReadOnly || tool.Approval {
		t.Fatal("list_project_sessions must be read-only without approval")
	}
	all := decodeToolValue[sessionListResult](t, runTool(t, tool, `{}`))
	if all.Total != 4 || len(all.Sessions) != 4 {
		t.Fatalf("sessions = %+v", all)
	}
	order := []protocol.SessionID{idle, done, running, waiting}
	wantStatus := []string{"idle", "done", "running", "waiting"}
	for i, row := range all.Sessions {
		if row.Session != order[i] || row.Status != wantStatus[i] {
			t.Fatalf("row %d = %+v, want %s %s", i, row, order[i], wantStatus[i])
		}
	}
	if got := []rune(all.Sessions[0].Reply); len(got) != projectSessionExcerpt+1 || got[len(got)-1] != '…' {
		t.Fatalf("reply excerpt has %d runes, want %d plus an ellipsis", len(got), projectSessionExcerpt)
	}
	last := all.Sessions[3]
	if last.Question != "Should legacy rows be kept?" || last.Task == nil || last.Task.Item != task.ID {
		t.Fatalf("waiting row = %+v, want its question and linked task", last)
	}

	// Filters and the row cap.
	if got := decodeToolValue[sessionListResult](t, runTool(t, tool, `{"status":"waiting"}`)); len(got.Sessions) != 1 || got.Sessions[0].Session != waiting {
		t.Fatalf("waiting filter = %+v", got)
	}
	if got := decodeToolValue[sessionListResult](t, runTool(t, tool, `{"limit":2}`)); len(got.Sessions) != 2 || got.Total != 4 {
		t.Fatalf("limit 2 = %+v", got)
	}
	if res := runTool(t, tool, `{"limit":31}`); res.Failure == nil {
		t.Fatal("limit above 30 was accepted")
	}

	// An owner Bot sees only the projects it leads.
	bot, err := store.SaveBot(assistant.Bot{Name: "Front"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveCharter(assistant.Charter{Project: beta, Lead: assistant.BotLead(bot.ID)}, 0); err != nil {
		t.Fatal(err)
	}
	scoped, err := buildListProjectSessionsTool(spec, host, svc, protocol.ProjectID{}, botProjectScope(svc, bot.ID))
	if err != nil {
		t.Fatal(err)
	}
	if got := decodeToolValue[sessionListResult](t, runTool(t, scoped, `{}`)); len(got.Sessions) != 1 || got.Sessions[0].Project != beta {
		t.Fatalf("owner bot sessions = %+v, want only Beta", got)
	}
	if res := runTool(t, scoped, `{"project":"`+alpha.String()+`"}`); res.Failure == nil || res.Failure.Code != protocol.ErrorCodePermissionDenied {
		t.Fatalf("owner bot reading a project it does not lead = %+v", res.Failure)
	}

	// A lead session sees only its own project.
	lead, err := buildListProjectSessionsTool(spec, host, svc, alpha, nil)
	if err != nil {
		t.Fatal(err)
	}
	host.listedProjects = nil
	if got := decodeToolValue[sessionListResult](t, runTool(t, lead, `{}`)); len(got.Sessions) != 3 || !slices.Equal(host.listedProjects, []protocol.ProjectID{alpha}) {
		t.Fatalf("lead sessions = %+v from %v", got, host.listedProjects)
	}
	if res := runTool(t, lead, `{"project":"`+beta.String()+`"}`); res.Failure == nil {
		t.Fatal("a lead read another project's conversations")
	}
}

func TestAnswerTaskQuestionScopeApprovalAndDelivery(t *testing.T) {
	alpha, beta := protocol.ProjectID{0xa1}, protocol.ProjectID{0xb2}
	host, svc, store := newWorkHost(t, map[protocol.ProjectID]string{alpha: "Alpha", beta: "Beta"})
	alphaTask := protocol.SessionID{0x20, 1}
	betaTask := protocol.SessionID{0x20, 2}
	importWaitingTask(t, store, host.nodeID, alpha, alphaTask, "Alpha task", "Which schema?")
	importWaitingTask(t, store, host.nodeID, beta, betaTask, "Beta task", "Which port?")
	bot, err := store.SaveBot(assistant.Bot{Name: "Alpha lead"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveCharter(assistant.Charter{Project: alpha, Lead: assistant.BotLead(bot.ID), Autonomy: assistant.AutonomyAct}, 0); err != nil {
		t.Fatal(err)
	}
	spec := catalogSpec(t, "answer_task_question")
	inv := &native.AgentInvocation{}
	inv.Run.Turn = protocol.TurnID{0x99}

	tool, err := buildAnswerTaskQuestionTool(spec, host, svc, inv, protocol.ProjectID{}, botProjectScope(svc, bot.ID), false)
	if err != nil {
		t.Fatal(err)
	}
	if tool.ReadOnly || !tool.Approval || tool.Binding == nil || !tool.Binding.DiscussionAllowed || tool.Binding.AllowStandingApproval {
		t.Fatalf("Bot answer tool must ask for one-time approval: approval=%v binding=%+v", tool.Approval, tool.Binding)
	}

	// Outside the Bot's projects, unlinked, or not waiting: refused, nothing queued.
	for name, args := range map[string]string{
		"other project": `{"session":"` + betaTask.String() + `","answer":"8080"}`,
		"unlinked":      `{"session":"` + protocol.SessionID{0x20, 9}.String() + `","answer":"x"}`,
		"empty answer":  `{"session":"` + alphaTask.String() + `","answer":"  "}`,
		"bad session":   `{"session":"nope","answer":"x"}`,
	} {
		if res := runTool(t, tool, args); res.Failure == nil {
			t.Fatalf("%s: answer accepted", name)
		}
	}
	if len(host.turns) != 0 {
		t.Fatalf("refused answers queued turns: %+v", host.turns)
	}

	res := runTool(t, tool, `{"session":"`+alphaTask.String()+`","answer":"Use schema v3."}`)
	if res.Failure != nil {
		t.Fatalf("answer failed: %+v", res.Failure)
	}
	if len(host.turns) != 1 || host.turns[0].Session != alphaTask || host.turns[0].Message.Text != "Use schema v3." || !host.turns[0].AutoStart {
		t.Fatalf("queued turns = %+v", host.turns)
	}

	// A task that no longer waits cannot be answered.
	if _, err := store.SaveCharter(assistant.Charter{Project: beta, Lead: assistant.LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	items, _, _ := store.Read()
	for _, it := range items {
		if it.Assignment == betaTask {
			if _, err := store.Move(it.ID, it.Revision, assistant.Done); err != nil {
				t.Fatal(err)
			}
		}
	}
	builtIn, err := buildAnswerTaskQuestionTool(spec, host, svc, inv, protocol.ProjectID{}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if res := runTool(t, builtIn, `{"session":"`+betaTask.String()+`","answer":"8080"}`); res.Failure == nil {
		t.Fatal("answered a task that is done")
	}

	// A lead under act autonomy may use its project's standing dispatch grant.
	leadTool, err := buildAnswerTaskQuestionTool(spec, host, svc, inv, alpha, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	b := leadTool.Binding
	if b == nil || !b.AllowStandingApproval || b.StandingProject == nil || *b.StandingProject != alpha ||
		b.StandingOperation == nil || *b.StandingOperation != protocol.ToolOperationStartProjectTask {
		t.Fatalf("lead answer binding = %+v, want the project's standing dispatch grant", b)
	}
	if res := runTool(t, leadTool, `{"session":"`+betaTask.String()+`","answer":"x"}`); res.Failure == nil {
		t.Fatal("a lead answered another project's task")
	}
	proposeTool, err := buildAnswerTaskQuestionTool(spec, host, svc, inv, alpha, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if proposeTool.Binding.AllowStandingApproval {
		t.Fatal("a lead without act autonomy opted into standing approval")
	}
}

func TestToolsForTurnWiresExecutorModelIntoDispatch(t *testing.T) {
	alpha := protocol.ProjectID{0xa1}
	host, _, store := newWorkHost(t, map[protocol.ProjectID]string{alpha: "Alpha"})
	provider := protocol.RoleModel{}.Provider
	provider[0] = 5
	if _, err := store.SaveCharter(assistant.Charter{Project: alpha, Lead: assistant.LeadBot,
		ExecutorModel: &protocol.RoleModel{Provider: provider, Model: "fast"}}, 0); err != nil {
		t.Fatal(err)
	}
	inv := &native.AgentInvocation{}
	inv.Session.ID = protocol.SessionID{0x50}
	inv.Session.Association = &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: "group_chat", ID: "sailry"}
	inv.Session.Roles.Execution = protocol.ConversationExecutionModel
	if _, err := (module{}).ToolsForTurn(context.Background(), host, inv); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, cfg := range host.scopedConfigs {
		if cfg.Spec.Operation != protocol.ToolOperationStartProjectTask {
			continue
		}
		found = true
		if cfg.ExecutorModel == nil {
			t.Fatal("dispatch has no executor model resolver")
		}
		if m := cfg.ExecutorModel(alpha); m == nil || m.Model != "fast" {
			t.Fatalf("executor model for Alpha = %+v", m)
		}
		if m := cfg.ExecutorModel(protocol.ProjectID{0xee}); m != nil {
			t.Fatalf("a project without a charter got executor model %+v", m)
		}
	}
	if !found {
		t.Fatal("dispatch_project_task was not offered")
	}
}

func callService[T any](t *testing.T, host native.Host, svc *BoardService, action string, payload any) (T, error) {
	t.Helper()
	input, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	ctx := sdktest.WithModuleCallEnvironment(context.Background(), host, "")
	raw, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.RequestID{}, protocol.NativeModuleCall{
		Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, Action: action, Input: input,
	})
	var out T
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func TestBotSaveOwnershipVisibilityAndLeadChecks(t *testing.T) {
	alpha := protocol.ProjectID{0xa1}
	host, svc, _ := newWorkHost(t, map[protocol.ProjectID]string{alpha: "Alpha"})
	local := protocol.User{ID: protocol.UserID{1}, Local: true, State: "active"}
	alice := protocol.User{ID: protocol.UserID{2}, State: "active"}
	bob := protocol.User{ID: protocol.UserID{3}, State: "active"}

	// Any user may create a Bot; its creator owns it whatever the payload says.
	host.user = alice
	private, err := callService[assistant.Bot](t, host, svc, "bot_save", map[string]any{
		"bot": map[string]any{"name": "Alice private", "owner": bob.ID, "visibility": "private"}, "expected_revision": 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if private.Owner != alice.ID || private.Visibility != protocol.ProjectVisibilityPrivate {
		t.Fatalf("created bot = %+v, want private and owned by alice", private)
	}
	shared, err := callService[assistant.Bot](t, host, svc, "bot_save", map[string]any{
		"bot": map[string]any{"name": "Alice shared"}, "expected_revision": 0,
	})
	if err != nil || shared.Visibility != protocol.ProjectVisibilityShared {
		t.Fatalf("shared bot = %+v, %v", shared, err)
	}

	type state struct {
		Bots []assistant.Bot `json:"bots"`
	}
	botIDs := func(user protocol.User) []string {
		host.user = user
		got, err := callService[state](t, host, svc, "command_center_list", map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, b := range got.Bots {
			ids = append(ids, b.ID)
		}
		return ids
	}
	if ids := botIDs(alice); !slices.Contains(ids, private.ID) || !slices.Contains(ids, shared.ID) {
		t.Fatalf("alice sees %v", ids)
	}
	for _, user := range []protocol.User{bob, local} {
		if ids := botIDs(user); slices.Contains(ids, private.ID) || !slices.Contains(ids, shared.ID) || !slices.Contains(ids, assistant.DefaultBotID) {
			t.Fatalf("user %v sees %v; want shared and built-in bots only", user.ID, ids)
		}
	}

	// Only the owner or the local user edits; only the owner changes visibility.
	host.user = bob
	if _, err := callService[assistant.Bot](t, host, svc, "bot_save", map[string]any{
		"bot": map[string]any{"id": shared.ID, "name": "Bob's now"}, "expected_revision": shared.Revision,
	}); !faultIs(err, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("bob edited alice's bot: %v", err)
	}
	if _, err := callService[assistant.Bot](t, host, svc, "bot_save", map[string]any{
		"bot": map[string]any{"id": private.ID, "name": "Peek"}, "expected_revision": private.Revision,
	}); !faultIs(err, protocol.ErrorCodeNotFound) {
		t.Fatalf("bob reached alice's private bot: %v", err)
	}
	if _, err := callService[struct{}](t, host, svc, "bot_delete", map[string]any{"id": shared.ID, "expected_revision": shared.Revision}); !faultIs(err, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("bob deleted alice's bot: %v", err)
	}
	host.user = local
	renamed, err := callService[assistant.Bot](t, host, svc, "bot_save", map[string]any{
		"bot": map[string]any{"id": shared.ID, "name": "Renamed by local"}, "expected_revision": shared.Revision,
	})
	if err != nil || renamed.Owner != alice.ID || renamed.Visibility != protocol.ProjectVisibilityShared {
		t.Fatalf("local edit = %+v, %v; want owner and visibility kept", renamed, err)
	}
	if _, err := callService[assistant.Bot](t, host, svc, "bot_save", map[string]any{
		"bot": map[string]any{"id": shared.ID, "name": "Renamed by local", "visibility": "private"}, "expected_revision": renamed.Revision,
	}); !faultIs(err, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("local user changed alice's visibility: %v", err)
	}

	// charter_save accepts only a Bot lead the saver can see.
	if _, err := callService[assistant.Charter](t, host, svc, "charter_save", map[string]any{
		"project": alpha, "expected_revision": 0, "lead": assistant.BotLead(private.ID),
	}); err == nil {
		t.Fatal("the local user made a bot it cannot see a project lead")
	}
	charter, err := callService[assistant.Charter](t, host, svc, "charter_save", map[string]any{
		"project": alpha, "expected_revision": 0, "lead": assistant.BotLead(shared.ID),
		"executor_model": map[string]any{"provider": "00000000-0000-4000-8000-000000000005", "model": "fast"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if charter.ExecutorModel == nil || charter.ExecutorModel.Model != "fast" {
		t.Fatalf("charter executor model = %+v", charter.ExecutorModel)
	}
	// Absent keeps the executor model; null clears it.
	kept, err := callService[assistant.Charter](t, host, svc, "charter_save", map[string]any{
		"project": alpha, "expected_revision": charter.Revision, "lead": charter.Lead, "goal": "Ship",
	})
	if err != nil || kept.ExecutorModel == nil {
		t.Fatalf("executor model dropped when absent: %+v, %v", kept.ExecutorModel, err)
	}
	cleared, err := callService[assistant.Charter](t, host, svc, "charter_save", map[string]any{
		"project": alpha, "expected_revision": kept.Revision, "lead": charter.Lead, "executor_model": nil,
	})
	if err != nil || cleared.ExecutorModel != nil {
		t.Fatalf("executor model not cleared: %+v, %v", cleared.ExecutorModel, err)
	}

	// A private Bot may lead only projects its owner can see.
	host.user = alice
	if _, err := callService[assistant.Bot](t, host, svc, "bot_save", map[string]any{
		"bot": map[string]any{"id": shared.ID, "name": "Renamed by local", "visibility": "private"}, "expected_revision": renamed.Revision,
	}); err != nil {
		t.Fatalf("alice made her bot private: %v", err)
	}
	delete(host.projects, alpha)
	current, _, _ := svc.store.ReadBot(shared.ID)
	if _, err := callService[assistant.Bot](t, host, svc, "bot_save", map[string]any{
		"bot": map[string]any{"id": shared.ID, "name": "Renamed again", "visibility": "private"}, "expected_revision": current.Revision,
	}); !faultIs(err, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("a private bot kept leading a project its owner cannot see: %v", err)
	}
}

func TestEndMeetingOnlyInNamedGroupChats(t *testing.T) {
	host, svc, store := newWorkHost(t, map[protocol.ProjectID]string{})
	host.user = protocol.User{ID: protocol.UserID{1}, Local: true, State: "active"}
	group, err := store.CreateGroup(assistant.GroupDraft{Name: "Design review",
		Members: []assistant.GroupMember{{Kind: assistant.GroupMemberTeam, ID: (protocol.TeamID{1}).String()}}})
	if err != nil {
		t.Fatal(err)
	}
	groupSess, botSess, otherGroup := protocol.SessionID{0x30, 1}, protocol.SessionID{0x30, 2}, protocol.SessionID{0x30, 3}
	host.storedSessions = map[protocol.SessionID]protocol.Session{
		groupSess:  {ID: groupSess, Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: "named_group_chat", ID: group.Key(), Members: &protocol.GroupChatMembers{}}},
		botSess:    {ID: botSess, Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: "group_chat", ID: "sailry"}},
		otherGroup: {ID: otherGroup, Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: "named_group_chat", ID: "group:ffeeddccbbaa99887766554433221100", Members: &protocol.GroupChatMembers{}}},
	}
	for name, req := range map[string]map[string]any{
		"built-in bot chat":       {"session": botSess, "group_key": "sailry"},
		"bot chat under a group":  {"session": botSess, "group_key": group.Key()},
		"another group's session": {"session": otherGroup, "group_key": group.Key()},
	} {
		if _, err := callService[json.RawMessage](t, host, svc, "group_end_meeting", req); err == nil {
			t.Fatalf("%s: end meeting accepted", name)
		}
	}
	if len(host.turns) != 0 {
		t.Fatalf("refused end meetings queued turns: %+v", host.turns)
	}
	if _, err := callService[json.RawMessage](t, host, svc, "group_end_meeting", map[string]any{"session": groupSess, "group_key": group.Key()}); err != nil {
		t.Fatalf("end meeting in a named group chat: %v", err)
	}
	if len(host.turns) != 1 || host.turns[0].Session != groupSess {
		t.Fatalf("queued turns = %+v", host.turns)
	}
}
