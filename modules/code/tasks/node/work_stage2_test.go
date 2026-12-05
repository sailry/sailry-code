package tasksnode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

// workHost is a fake Node for the Work page's stage-2 tools and commands.
type workHost struct {
	stage2ToolHost
}

func newWorkHost(t *testing.T, projects map[protocol.ProjectID]string, legacyBots ...assistant.Bot) (*workHost, *BoardService, *assistant.Store) {
	t.Helper()
	profile := t.TempDir()
	if len(legacyBots) > 0 {
		raw, err := json.Marshal(map[string]any{"version": 4, "items": []assistant.Item{}, "bots": legacyBots})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(profile, "assistant-work-items.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	store := assistant.NewStore(profile)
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
	tool, err := buildListProjectSessionsTool(spec, host, svc, protocol.ProjectID{})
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

	// A lead session sees only its own project.
	lead, err := buildListProjectSessionsTool(spec, host, svc, alpha)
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
	alphaCard := importWaitingTask(t, store, host.nodeID, alpha, alphaTask, "Alpha task", "Which schema?")
	importWaitingTask(t, store, host.nodeID, beta, betaTask, "Beta task", "Which port?")
	if _, err := store.SaveCharter(assistant.Charter{Project: alpha, Autonomy: assistant.AutonomyAct}, 0); err != nil {
		t.Fatal(err)
	}
	spec := catalogSpec(t, "answer_task_question")
	inv := &native.AgentInvocation{}
	inv.Run.Turn = protocol.TurnID{0x99}

	tool, err := buildAnswerTaskQuestionTool(spec, host, svc, inv, alpha, false)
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

	args := `{"session":"` + alphaTask.String() + `","answer":"Use schema v3."}`
	denied := runTool(t, tool, args)
	if denied.Failure == nil || denied.Failure.Code != protocol.ErrorCodePermissionDenied || len(host.turns) != 0 {
		t.Fatalf("plain Host admitted task answer: %+v", denied)
	}
	if row, _, err := store.Item(alphaCard.ID); err != nil || row.NeedsInput != "Which schema?" {
		t.Fatalf("plain Host acknowledged undelivered answer: %+v %v", row, err)
	}
	// An unbound model task is capped at Ask regardless of the session setting.
	host.storedSessions = map[protocol.SessionID]protocol.Session{alphaTask: {ID: alphaTask, Config: protocol.SessionConfig{Permission: protocol.PermissionFull}}}
	enhanced := &isolatedWorkHost{workHost: host}
	tool, err = buildAnswerTaskQuestionTool(spec, enhanced, svc, inv, alpha, false)
	if err != nil {
		t.Fatal(err)
	}
	res := runTool(t, tool, args)
	if enhanced.permission != protocol.PermissionAsk {
		t.Fatalf("unbound task admitted with %q", enhanced.permission)
	}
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
	builtIn, err := buildAnswerTaskQuestionTool(spec, host, svc, inv, protocol.ProjectID{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if res := runTool(t, builtIn, `{"session":"`+betaTask.String()+`","answer":"8080"}`); res.Failure == nil {
		t.Fatal("answered a task that is done")
	}

	// A lead under act autonomy may use its project's standing dispatch grant.
	leadTool, err := buildAnswerTaskQuestionTool(spec, host, svc, inv, alpha, true)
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
	proposeTool, err := buildAnswerTaskQuestionTool(spec, host, svc, inv, alpha, false)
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
