package tasksnode

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

type sourceRoutingTestHost struct {
	*pluginChannelTestHost
	grant bool
}

func (h *sourceRoutingTestHost) ListStandingApprovals(_ context.Context, project *protocol.ProjectID) ([]protocol.StandingApproval, error) {
	if !h.grant {
		return nil, nil
	}
	return []protocol.StandingApproval{{ID: protocol.NewStandingApprovalID(), Revision: 1, Operation: protocol.ToolOperationStartProjectTask, Module: assistantModuleID, Scope: protocol.StandingApprovalScope{Project: project}, CreatedAtMs: 1}}, nil
}
func TestSourceDispatchSummary(t *testing.T) {
	for locale, want := range map[string]string{
		"zh-CN":      "请处理任务 #T-20",
		"zh_Hant_TW": "請處理任務 #T-20",
		"en-US":      "Please handle task #T-20",
		"":           "#T-20",
	} {
		if got := sourceDispatchSummary(locale, "", 20); got != want {
			t.Errorf("%q: %q, want %q", locale, got, want)
		}
	}
	for locale, want := range map[string]string{
		"zh-CN": "请处理 @Checkout 的任务 #T-20",
		"zh-TW": "請處理 @Checkout 的任務 #T-20",
		"en":    "Please handle task #T-20 in @Checkout",
		"":      "#T-20 (@Checkout)",
	} {
		if got := sourceDispatchSummary(locale, "@Checkout", 20); got != want {
			t.Errorf("%q: %q, want %q", locale, got, want)
		}
	}
	for locale := range triageHandoffOrigin().Locales {
		got := sourceDispatchSummary(locale, "Checkout", 20)
		if !strings.Contains(got, "#T-20") || !strings.Contains(got, "@Checkout") || (locale != "en" && strings.HasPrefix(got, "Please")) {
			t.Errorf("%s: %q", locale, got)
		}
	}
}

func TestSourceRouting(t *testing.T) {
	for _, tc := range []struct {
		mode        string
		grant, auto bool
	}{{assistant.SourceCollect, true, false}, {assistant.SourceSmart, true, false}, {assistant.SourceAuto, false, false}, {assistant.SourceAuto, true, true}} {
		t.Run(tc.mode, func(t *testing.T) {
			pid := protocol.ProjectID{1}
			role := protocol.RoleID{1}
			base, svc, store := newPluginChannelTestHost(t, map[protocol.ProjectID]string{pid: "Store"})
			host := &sourceRoutingTestHost{base, tc.grant}
			svc.host = host
			host.roles = []protocol.RoleProfile{{ID: role, Name: "Luna", Revision: 1}}
			ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
			src, err := store.SaveProjectSource(assistant.ProjectSource{Kind: assistant.SourceKindPlugin, PackageID: "acme.shop", Project: pid, Target: "bugs", Mode: tc.mode, Enabled: true, SubscriptionContact: "role:" + role.String()}, 0)
			if err != nil {
				t.Fatal(err)
			}
			report, _ := json.Marshal(map[string]any{"source_id": src.ID, "event_id": "1", "external_id": "abc", "title": "External text"})
			for range 2 {
				if _, err := (module{}).CallPackageSource(ctx, host, src.PackageID, protocol.ProjectID{}, "report", report); err != nil {
					t.Fatal(err)
				}
			}
			items, err := store.List()
			if err != nil {
				t.Fatal(err)
			}
			if tc.mode == assistant.SourceCollect {
				if len(items) != 0 || len(host.turns) != 0 {
					t.Fatal("collection started work")
				}
				return
			}
			if len(items) != 1 || items[0].Status != assistant.Todo {
				t.Fatalf("cards: %+v", items)
			}
			inbox, err := store.ListInbox(pid, false)
			if err != nil {
				t.Fatal(err)
			}
			if tc.auto {
				if len(inbox) != 0 {
					t.Fatalf("unresolved %v", inbox)
				}
			} else {
				if len(host.turns) != 0 || len(inbox) != 1 || !inbox[0].SourceStart() {
					t.Fatalf("pending %v, turns %d", inbox, len(host.turns))
				}
				start := func() error {
					input, _ := json.Marshal(map[string]any{"id": inbox[0].ID, "locale": "zh-CN"})
					_, err := svc.Call(ctx, host.LocalNodeID(), protocol.NewRequestID(), protocol.NativeModuleCall{Scope: protocol.NativeModuleScopeProfile, ProjectID: pid, Action: "source_start", Input: input})
					return err
				}
				if err := start(); err != nil {
					t.Fatal(err)
				}
				if start() == nil {
					t.Fatal("duplicate confirmation")
				}
			}
			if len(host.turns) != 1 || strings.Contains(host.turns[0].Message.Text, "External text") || !host.turns[0].AutoStart || host.turns[0].IdempotencyKey == "" {
				t.Fatalf("unsafe or missing dispatch %v", host.turns)
			}
			msg := host.turns[0].Message
			if !strings.Contains(msg.Text, "#T-1") || strings.Contains(msg.Text, pid.String()) || strings.Contains(msg.Text, "dispatch_project_task") || !strings.Contains(msg.Context, pid.String()) || !strings.Contains(msg.Context, "list_project_tasks") || !strings.Contains(msg.Context, "dispatch_project_task") {
				t.Fatalf("expected separate dispatch summary and model instructions: %+v", msg)
			}
			if !tc.auto && !strings.Contains(msg.Text, "请处理") {
				t.Fatalf("manual dispatch ignored locale: %q", msg.Text)
			}
			ev := native.TurnCompletionEvent{OriginModule: bot.ModuleID, OriginLabel: triageHandoffOriginLabel, Turn: protocol.TurnID{21}, Session: host.turns[0].Session, Status: protocol.ConversationStatusFailed}
			if tc.auto {
				ev.Status = protocol.ConversationStatusCompleted
				ev.ReplyText = "Blocked"
			}
			onBotTurnCompleted(ctx, host, ev)
			retry, err := store.ListInbox(pid, false)
			if err != nil || len(retry) != 1 || retry[0].Item != items[0].ID {
				t.Fatalf("missing dispatch retry: %v %v", retry, err)
			}
			if _, err := svc.sendSourceTask(ctx, host, retry[0], nil); err != nil {
				t.Fatal(err)
			}
			onBotTurnCompleted(ctx, host, ev)
			if again, err := store.ListInbox(pid, false); err != nil || len(again) != 0 || len(host.turns) != 2 || host.turns[1].IdempotencyKey == host.turns[0].IdempotencyKey {
				t.Fatalf("stale completion affected retry: %v %v", again, err)
			}
		})
	}
}

func TestSourceRoutingDirectoryTools(t *testing.T) {
	for _, tc := range []struct {
		kind, mode string
		pause      bool
	}{
		{assistant.BotDeskAssociation, assistant.SourceAuto, false},
		{assistant.SquadDeskAssociation, assistant.SourceAuto, false},
		{assistant.SquadDeskAssociation, assistant.SourceSmart, false},
		{assistant.LeadDefaultGroup, assistant.SourceAuto, false},
		{assistant.BotDeskAssociation, assistant.SourceAuto, true},
	} {
		t.Run(tc.kind+"/"+tc.mode, func(t *testing.T) {
			ctx := t.Context()
			pid, nodeID := protocol.ProjectID{1}, protocol.NodeID{2}
			lead := protocol.RoleProfile{ID: protocol.RoleID{3}, Name: "Lead", Revision: 1}
			member := protocol.RoleProfile{ID: protocol.RoleID{4}, Name: "Worker", Revision: 1}
			group := protocol.TeamProfile{ID: protocol.TeamID{5}, Name: "Shop", Lead: &lead.ID, Members: []protocol.RoleID{lead.ID, member.ID}, Revision: 1}
			id, recipient := lead.ID.String(), "role:"+lead.ID.String()
			if tc.kind == assistant.SquadDeskAssociation {
				id, recipient = group.ID.String(), "team:"+group.ID.String()
			}
			if tc.kind == assistant.LeadDefaultGroup {
				id, recipient = "default", assistant.LeadDefaultGroup
			}
			store := assistant.NewStore(t.TempDir())
			svc := &BoardService{store: store}
			directory := &routingHost{first: protocol.SessionID{6}, stage2ToolHost: &stage2ToolHost{p2FakeHost: p2FakeHost{svc: svc, fakeCommandCenterHost: fakeCommandCenterHost{nodeID: nodeID, projects: map[protocol.ProjectID]string{pid: "Store"}, roles: []protocol.RoleProfile{lead, member}, teams: []protocol.TeamProfile{group}}}}}
			botModule := bot.Module(BotOptions()...)
			botService, err := botModule.(native.ModuleServiceProvider).OpenModuleService(sdktest.WithModuleCallEnvironment(ctx, directory, ""), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer botService.Close()
			host := &contactQueueHost{p2FakeHost: &directory.p2FakeHost, directory: botService}
			svc.host = host
			grant := protocol.StandingApproval{ID: protocol.NewStandingApprovalID(), Module: assistantModuleID, Operation: protocol.ToolOperationStartProjectTask, Scope: protocol.StandingApprovalScope{Project: &pid}, Revision: 1, CreatedAtMs: 1}
			directory.standingGrants = []protocol.StandingApproval{grant}
			if ok, err := sourceDispatchApproved(ctx, host, pid); ok || err != nil {
				t.Fatalf("wrong module grant: %v, %v", ok, err)
			}
			directory.standingGrants[0].Module = bot.ModuleID
			if ok, err := sourceDispatchApproved(ctx, host, pid); !ok || err != nil {
				t.Fatalf("Bot grant: %v, %v", ok, err)
			}
			src, err := store.SaveProjectSource(assistant.ProjectSource{Kind: assistant.SourceKindPlugin, PackageID: "acme.shop", Project: pid, Target: "bugs", Mode: tc.mode, Enabled: true, SubscriptionContact: recipient}, 0)
			if err != nil {
				t.Fatal(err)
			}
			items, err := store.UpsertTriageItems(nodeID, pid, src.ID, []assistant.TriageItem{{Ref: protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "42", Revision: "1"}, Title: "Checkout failure"}}, directory.Now().UnixMilli())
			if err != nil || len(items) != 1 {
				t.Fatalf("seed: %+v, %v", items, err)
			}
			svc.routeFeedback(ctx, host, src, items[0].ID)
			if tc.mode == assistant.SourceSmart {
				pending, err := store.ListInbox(pid, false)
				if err != nil || len(pending) != 1 || len(directory.turns) != 0 {
					t.Fatalf("pending: %+v, %v", pending, err)
				}
				if _, err := svc.sendSourceTask(ctx, host, pending[0], nil); err != nil {
					t.Fatal(err)
				}
			}
			cards, err := store.List()
			if err != nil || len(cards) != 1 || len(directory.turns) != 1 {
				t.Fatalf("cards: %+v, turns: %+v, err: %v", cards, directory.turns, err)
			}
			card := cards[0]
			queued := directory.turns[0]
			inv := &native.AgentInvocation{}
			inv.Session.ID = queued.Session
			inv.Session.Association = &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: tc.kind, ID: id, Directory: "role"}
			inv.Turn.Roles.Execution = protocol.ConversationExecutionTeam
			inv.Turn.Roles.Profiles = []protocol.RoleProfile{lead}
			inv.Turn.Roles.SelectedRole = lead.ID
			inv.Turn.Roles.ReplySpeaker = lead.Name
			if tc.kind == assistant.SquadDeskAssociation {
				inv.Session.Association.Directory = "team"
				inv.Turn.Roles.Team = &protocol.TeamReference{ID: group.ID, Revision: 1}
				inv.Turn.Roles.Profiles = directory.roles
			}
			if tc.kind == assistant.LeadDefaultGroup {
				inv.Session.Association.Kind = assistant.SquadDeskAssociation
				inv.Session.Association.Directory = "team"
				inv.Turn.Roles.Profiles = directory.roles
				inv.Turn.Roles.SelectedRole = protocol.RoleID{}
			}
			if err := queued.Message.ExternalSender.Validate(); err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(queued.Message)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(encoded, &inv.Message); err != nil {
				t.Fatal(err)
			}
			if d, err := sourceDispatchFor(inv); d != nil || err != nil {
				t.Fatal("untrusted origin accepted")
			}
			inv.Run.TurnOrigin = &protocol.TurnOrigin{Module: bot.ModuleID, Label: queued.Origin.Label}
			inv.Turn.Config.Mode = protocol.WorkModePlan
			if _, err := botModule.ToolsForTurn(ctx, directory, inv); err != nil || len(directory.scopedConfigs) != 0 {
				t.Fatalf("plan mode offered a dispatch: %v", err)
			}
			inv.Turn.Config.Mode = protocol.WorkModeCode
			if tc.kind == assistant.SquadDeskAssociation {
				inv.Turn.Roles.SelectedRole = member.ID
				if tools, err := botModule.ToolsForTurn(ctx, directory, inv); err != nil || len(tools) > 0 {
					t.Fatalf("member got %d tools: %v", len(tools), err)
				}
				inv.Turn.Roles.SelectedRole = lead.ID
			}
			tools, err := botModule.ToolsForTurn(ctx, directory, inv)
			if err != nil || len(tools) != 2 || len(directory.scopedConfigs) != 1 {
				t.Fatalf("tools: %d, configs %d, err %v", len(tools), len(directory.scopedConfigs), err)
			}
			cfg := directory.scopedConfigs[0]
			auto := tc.mode == assistant.SourceAuto
			if cfg.Spec.Name != "dispatch_project_task" || cfg.PrepareArgs == nil || cfg.AllowStandingApproval != auto || (cfg.ProjectTaskAutonomy == nil) != auto {
				t.Fatalf("incorrect dispatch gate: %+v", cfg)
			}
			for _, tool := range tools {
				if tool.Definition.Name == "dispatch_project_task" {
					continue
				}
				if tool.Definition.Name != "list_project_tasks" {
					t.Fatalf("unexpected %q", tool.Definition.Name)
				}
				if out := tool.Execute(ctx, native.ToolRequest{Arguments: json.RawMessage(`{}`)}); out.Failure == nil {
					t.Fatal("unscoped read allowed")
				}
				raw, _ := json.Marshal(map[string]any{"project": pid, "item": card.ID})
				out := tool.Execute(ctx, native.ToolRequest{Arguments: raw})
				result, _ := json.Marshal(out.Value)
				if out.Failure != nil || !strings.Contains(string(result), card.Title) {
					t.Fatalf("original card unavailable: %s, %+v", result, out.Failure)
				}
			}
			args := map[string]any{"project": pid, "item": card.ID, "revision": card.Revision, "title": card.Title, "message": "Check order totals"}
			raw, _ := json.Marshal(args)
			if got, err := cfg.PrepareArgs(ctx, raw); err != nil || string(got) != string(raw) {
				t.Fatalf("valid dispatch: %s, %v", got, err)
			}
			for field, bad := range map[string]any{"project": protocol.ProjectID{9}, "item": card.ID + 1, "revision": card.Revision + 1, "task": protocol.NewRequestID(), "parent_task": protocol.NewRequestID(), "execution_node": protocol.NodeID{9}, "source_long_task": true, "supersede": true} {
				old := args[field]
				args[field] = bad
				b, _ := json.Marshal(args)
				if _, err := cfg.PrepareArgs(ctx, b); err == nil {
					t.Fatalf("accepted unexpected %s", field)
				}
				if old != nil {
					args[field] = old
				} else {
					delete(args, field)
				}
			}
			delete(args, "item")
			b, _ := json.Marshal(args)
			if _, err := cfg.PrepareArgs(ctx, b); err == nil {
				t.Fatal("fresh dispatch allowed")
			}
			board := cfg.ProjectTaskBoard.(taskBoard)
			scope := native.ProjectTaskBoardScope{Node: nodeID, Project: pid}
			leadBoard := taskBoard{svc: svc, leadProject: pid}
			if _, err := leadBoard.CheckCardStart(ctx, scope, card.ID, card.Revision, nil); err == nil {
				t.Fatal("lead took over a queued source start")
			}
			if tc.pause {
				src.Enabled = false
				if _, err := store.SaveProjectSource(src, src.Revision); err != nil {
					t.Fatal(err)
				}
				if _, err := board.CheckCardStart(ctx, scope, card.ID, card.Revision, nil); err == nil {
					t.Fatal("paused source started work")
				}
				return
			}
			guarded, release, err := board.GuardCardStart(ctx, scope, card.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			if workID, err := board.CheckCardStart(guarded, scope, card.ID, card.Revision, nil); err != nil || workID != (protocol.RequestID{}) {
				t.Fatalf("start failed: %v, %v", workID, err)
			}
			session, turn := protocol.SessionID{10}, protocol.TurnID{11}
			work := protocol.ProjectTaskWork{ID: protocol.NewRequestID(), Project: pid, Worktree: protocol.WorktreeID{12}, Role: &protocol.RoleReference{ID: lead.ID, Revision: 1}, Session: &session, Turn: &turn, Title: card.Title, Message: card.Description, State: protocol.ProjectTaskWorkQueued, Revision: 1, CreatedAt: 100, UpdatedAt: 100}
			if bound, err := board.BindCardStart(guarded, scope, card.ID, card.Revision, work); !bound || err != nil {
				t.Fatalf("bind failed: %v, %v", bound, err)
			}
			cards, err = store.List()
			if err != nil || len(cards) != 1 || cards[0].ID != card.ID || cards[0].WorkID != work.ID || cards[0].Assignment != session || cards[0].ExecutionState != assistant.ExecutionQueued || tc.kind != assistant.BotDeskAssociation && cards[0].SourceGroup != recipient {
				t.Fatalf("receipt not bound to original task: %+v, %v", cards, err)
			}
			release()
			history, err := store.ListInbox(pid, true)
			if err != nil || len(history) != 1 || history[0].DispatchTurn == (protocol.TurnID{}) {
				t.Fatalf("missing dispatch receipt: %v %v", history, err)
			}
			if _, reopened, err := store.FinishSourceDispatch(history[0].DispatchTurn); err != nil || reopened {
				t.Fatalf("running task reopened: %v %v", reopened, err)
			}
			work.Revision++
			work.UpdatedAt++
			work.State = protocol.ProjectTaskWorkInProgress
			if err := store.ImportNodeWork(nodeID, []protocol.ProjectTaskWork{work}); err != nil {
				t.Fatal(err)
			}
			if current, found, err := store.Item(card.ID); err != nil || !found || current.Status != assistant.InProgress {
				t.Fatalf("execution did not advance: %+v, %v", current, err)
			}
		})
	}
}

func TestSourceRoutingLeadIsolation(t *testing.T) {
	ctx := t.Context()
	pid, node := protocol.ProjectID{1}, protocol.NodeID{2}
	lead := protocol.RoleProfile{ID: protocol.RoleID{3}, Name: "Lead", Revision: 1}
	owner := "role:" + lead.ID.String()
	store := assistant.NewStore(t.TempDir())
	svc := &BoardService{store: store}
	host := &stage2ToolHost{p2FakeHost: p2FakeHost{svc: svc, fakeCommandCenterHost: fakeCommandCenterHost{nodeID: node, projects: map[protocol.ProjectID]string{pid: "Shop"}, roles: []protocol.RoleProfile{lead}}}}
	svc.host = host
	ch, err := store.SaveCharter(assistant.Charter{Project: pid, Lead: owner, Autonomy: assistant.AutonomyAct}, 0)
	if err != nil {
		t.Fatalf("charter: %+v, %v", ch, err)
	}
	seed := func(mode string) assistant.TriageItem {
		t.Helper()
		src, err := store.SaveProjectSource(assistant.ProjectSource{Project: pid, Kind: assistant.SourceKindPlugin, PackageID: "acme.shop", Target: "shop-" + mode, Mode: mode, SubscriptionContact: owner, Enabled: true}, 0)
		if err != nil {
			t.Fatal(err)
		}
		items, err := store.UpsertTriageItems(node, pid, src.ID, []assistant.TriageItem{{Ref: protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "issue-" + mode, Revision: "1"}, Title: "Feedback-" + mode}}, host.Now().UnixMilli())
		if err != nil || len(items) != 1 {
			t.Fatalf("seed: %+v, %v", items, err)
		}
		svc.routeFeedback(ctx, host, src, items[0].ID)
		return items[0]
	}
	collect := seed(assistant.SourceCollect)
	seed(assistant.SourceSmart)
	if got := buildLeadTurnContext(ctx, host, svc, pid, "Shop", ch, true).Text; strings.Contains(got, "Feedback-") {
		t.Fatalf("lead context contains source feedback: %s", got)
	}
	payload, _ := json.Marshal(sourcePollPayload{Project: pid.String()})
	if err := handleSourcePoll(ctx, host, native.WakeEvent{ID: testEventID(), Payload: payload}); err != nil || len(host.turns) != 0 {
		t.Fatalf("lead woke: %v, %v", host.turns, err)
	}
	pending, err := store.ListInbox(pid, false)
	if err != nil || len(pending) != 1 || !pending[0].SourceStart() {
		t.Fatalf("source prompt: %+v, %v", pending, err)
	}
	board := taskBoard{svc: svc, leadProject: pid}
	scope := native.ProjectTaskBoardScope{Node: node, Project: pid}
	if page, err := board.readCards(ctx, scope, protocol.ReadProjectTaskInput{}); err != nil || len(page.Tasks) != 0 {
		t.Fatalf("lead got pending card: %+v, %v", page, err)
	}
	if _, err := board.CheckCardStart(ctx, scope, pending[0].Item, 1, nil); err == nil {
		t.Fatal("lead started smart card")
	}
	if _, err := board.AssignOwner(ctx, scope, protocol.AssignProjectTaskOwnerInput{Item: pending[0].Item, Revision: 1, Human: true}); err == nil {
		t.Fatal("lead reassigned smart card")
	}
	resolve, err := buildResolveEscalationTool(catalogSpec(t, "resolve_escalation"), host, svc, nil, pid)
	if err != nil {
		t.Fatal(err)
	}
	execute := func(tool native.Tool, args map[string]any) native.ToolResult {
		b, _ := json.Marshal(args)
		return tool.Execute(ctx, native.ToolRequest{Arguments: b})
	}
	for _, args := range []map[string]any{{"id": pending[0].ID}, {"key": pending[0].Key}} {
		if execute(resolve, args).Failure == nil {
			t.Fatalf("lead cleared owner decision: %v", args)
		}
	}
	read, err := buildReadTriageDetailTool(catalogSpec(t, "read_triage_detail"), host, svc, pid)
	if err != nil {
		t.Fatal(err)
	}
	if execute(read, map[string]any{"id": collect.ID}).Failure == nil {
		t.Fatal("lead read collected feedback")
	}
	triage, err := buildTriageExternalItemTool(catalogSpec(t, "triage_external_item"), host, svc, &native.AgentInvocation{}, pid)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"promote", "dismiss"} {
		if out := execute(triage, map[string]any{"id": collect.ID, "action": action}); out.Failure == nil {
			t.Fatalf("lead allowed %s", action)
		}
	}
	legacy := seed("")
	list, err := buildListTriageItemsTool(catalogSpec(t, "list_triage_items"), host, svc, pid)
	if err != nil {
		t.Fatal(err)
	}
	out := execute(list, map[string]any{"status": "all"})
	raw, _ := json.Marshal(out.Value)
	var records struct {
		Items []assistant.TriageItem `json:"items"`
	}
	if out.Failure != nil || json.Unmarshal(raw, &records) != nil || len(records.Items) != 1 || records.Items[0].ID != legacy.ID {
		t.Fatalf("lead lost legacy triage isolation: %s, %+v", raw, out.Failure)
	}
	if out := execute(triage, map[string]any{"id": legacy.ID, "action": "dismiss"}); out.Failure != nil {
		t.Fatalf("legacy triage failed: %+v", out.Failure)
	}
}
