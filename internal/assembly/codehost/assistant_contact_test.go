package codehost_test

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"charm.land/fantasy"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

type observedContactModel struct {
	*nodetest.Script
	mu      sync.Mutex
	prompts [][]byte
}

func (m *observedContactModel) Stream(ctx context.Context, c fantasy.Call) (fantasy.StreamResponse, error) {
	prompt, err := json.Marshal(c.Prompt)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.prompts = append(m.prompts, prompt)
	m.mu.Unlock()
	return m.Script.Stream(ctx, c)
}

func TestContactDispatchesOnlyItselfAcrossProjects(t *testing.T) {
	for _, kind := range []string{assistant.BotDeskAssociation, assistant.SquadDeskAssociation} {
		t.Run(kind, func(t *testing.T) {
			profile := filepath.Join(t.TempDir(), "profile")
			desk := &observedContactModel{Script: nodetest.NewScript(nodetest.Step{})}
			var primary protocol.SessionID
			var lock sync.Mutex
			var holdWork bool
			held := &nodetest.HeldModel{LanguageModel: nodetest.NewScript(nodetest.Step{}), Started: make(chan struct{}), Release: make(chan struct{})}
			owner := nodetest.Start(t, profile, nil, node.Options{Assembly: codehost.Assembly(), Model: func(_ context.Context, b sdktest.Binding) (fantasy.LanguageModel, error) {
				lock.Lock()
				defer lock.Unlock()
				if primary == (protocol.SessionID{}) {
					primary = b.Session
				}
				if primary == b.Session {
					return desk, nil
				}
				if holdWork {
					return held, nil
				}
				return nodetest.NewScript(nodetest.Step{}), nil
			}})
			t.Cleanup(func() { _ = owner.Stop(context.Background()) })
			cfg := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
			seedP1bNodeDefaults(t, owner, cfg)
			putRole := func(key string) nativeprotocol.RoleProfile {
				r := nativeprotocol.DefaultRoleProfile()
				r.ID, r.Key, r.Name = nativeprotocol.NewRoleID(), key, key
				r.ReadOnly = key == "designer"
				r.Instructions = "Use the " + key + " communication guide."
				return nodetest.Do[nativeprotocol.RoleProfile](t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{"role": r, "expected_revision": 0}))
			}
			mine, other := putRole("designer"), putRole("reviewer")
			for _, r := range []nativeprotocol.RoleProfile{mine, other} {
				id := r.ID.String()
				saved := nodetest.Do[protocol.MemoryEntry](t, owner, protocol.Command{Kind: "save_memory_entry", Data: protocol.CommandSaveMemoryEntryPayload{
					Bot: &id, Title: "Writing guide", Kind: "reference", Body: "Private guidance for " + r.Key,
				}})
				if saved.Summary.Bot == nil || *saved.Summary.Bot != id {
					t.Fatalf("memory lost its recipient: %+v", saved.Summary)
				}
			}
			contactID, executor := mine.ID.String(), "role:"+mine.ID.String()
			var squad nativeprotocol.TeamProfile
			if kind == assistant.SquadDeskAssociation {
				squad = nativeprotocol.DefaultTeamProfile()
				squad.ID, squad.Name, squad.Key = nativeprotocol.NewTeamID(), "Studio", "studio"
				squad.Members = []nativeprotocol.RoleID{other.ID, mine.ID}
				squad.Instructions = "Follow the studio discussion guide."
				squad = nodetest.Do[nativeprotocol.TeamProfile](t, owner, nodetest.DecodeCommand(t, "put_team", map[string]any{"team": squad, "expected_revision": 0}))
				contactID, executor = squad.ID.String(), "team:"+squad.ID.String()
			}
			project := func(name string) protocol.Project {
				return nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{Name: name, Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance()}})
			}
			first, second := project("Website"), project("App")
			if _, f := callAssistantBoard[assistant.Charter](t, owner, "charter_save", first.ID, map[string]any{"project": first.ID, "expected_revision": 0, "autonomy": "act"}); f != nil {
				t.Fatal(f)
			}
			association := map[string]any{"namespace": "sailry-code", "kind": kind, "id": contactID}
			start := func(message string) protocol.QueuedTurn {
				return nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{"association": association, "message": protocol.ConversationInput{Text: message}}))
			}
			hello := start("Hello")
			assistantAwaitTurn(t, owner, hello, nil)
			_, offered := desk.Observation("")
			if len(offered) != 4 {
				t.Fatalf("unexpected model tool surface for a contact: %v", offered)
			}
			for _, name := range []string{dispatchProjectTask, "create_project_todo", listProjectTasks, "answer_task_question"} {
				if !slices.Contains(offered, name) {
					t.Errorf("desk does not offer %s: %v", name, offered)
				}
			}
			desk.mu.Lock()
			prompt := desk.prompts[0]
			desk.mu.Unlock()
			bot := kind == assistant.BotDeskAssociation
			wantPrivate := 0
			if bot {
				wantPrivate = 1
			}
			if bytes.Count(prompt, []byte("Private guidance for designer")) != wantPrivate || bytes.Contains(prompt, []byte("Private guidance for reviewer")) {
				t.Fatal("the model received the wrong contact's private memories")
			}
			if !bytes.Contains(prompt, []byte("This is your own discussion with the owner")) || bytes.Contains(prompt, []byte(mine.Instructions)) != bot || bytes.Contains(prompt, []byte(other.Instructions)) || !bot && !bytes.Contains(prompt, []byte(squad.Instructions)) {
				t.Fatal("the contact did not use its own instructions")
			}
			dispatch := func(id string, p protocol.Project, extra map[string]any) nodetest.Step {
				args := map[string]any{"project": p.ID, "message": "Make one change in " + p.Name, "title": p.Name}
				for k, v := range extra {
					args[k] = v
				}
				return nodetest.Step{ID: id, Tool: dispatchProjectTask, Arguments: nodetest.Arguments(args)}
			}
			board := assistant.NewStore(profile)
			desk.Reset(dispatch("foreign", first, map[string]any{"role": nativeprotocol.RoleReference{ID: other.ID, Revision: other.Revision}}), nodetest.Step{})
			wrong := start("Ask the reviewer to work instead.")
			assistantAwaitTurn(t, owner, wrong, nil)
			result, _ := desk.Observation("foreign")
			if wrong.Session != hello.Session || !strings.Contains(result, "this Bot can only assign work to itself") {
				t.Fatalf("same desk or foreign assignment boundary lost: %v %q", wrong, result)
			}
			stale := uint64(777)
			same := map[string]any{"role": nativeprotocol.RoleReference{ID: mine.ID, Revision: stale}}
			if kind == assistant.SquadDeskAssociation {
				same = map[string]any{"team": nativeprotocol.TeamSelection{ID: squad.ID, Revision: &stale}}
			}
			desk.Reset(dispatch("first", first, nil), dispatch("second", second, same), nodetest.Step{})
			session := readAssistantSession(t, owner, hello.Session)
			message := protocol.ConversationInput{Text: "Do both project tasks.", References: []protocol.ConversationReference{
				{Label: first.Name, Target: protocol.ConversationReferenceTarget{Kind: "project_ref", Data: &first.ID}},
				{Label: second.Name, Target: protocol.ConversationReferenceTarget{Kind: "project_ref", Data: &second.ID}},
			}}
			turn := nodetest.Do[protocol.QueuedTurn](t, owner, protocol.Command{Kind: "submit_turn", Data: protocol.CommandSubmitTurnPayload{Session: hello.Session, ExpectedRevision: session.Revision, Message: message}})
			approvals := 0
			assistantAwaitTurn(t, owner, turn, func(a protocol.ConversationApproval) string {
				approvals++
				items, err := board.List()
				if err != nil || len(items) != 1 || items[0].Project != first.ID || items[0].ContactExecutor() != executor {
					t.Fatalf("proposed project started before approval: %+v, %v", items, err)
				}
				return "approve"
			})
			if approvals != 1 {
				t.Fatalf("wanted one owner approval, got %d", approvals)
			}
			for i, id := range []string{"first", "second"} {
				job := readAssistantToolResult[nativeprotocol.ProjectTaskProgress](t, owner, turn, id, dispatchProjectTask)
				want := []protocol.ProjectID{first.ID, second.ID}[i]
				if job.Project != want || job.Session == hello.Session || job.Source != hello.Session || job.Work == nil {
					t.Fatalf("incorrect independent work: %+v", job)
				}
				if kind == assistant.BotDeskAssociation && (job.Work.Role == nil || job.Work.Role.ID != mine.ID || job.Work.Role.Revision != mine.Revision) ||
					kind == assistant.SquadDeskAssociation && (job.Work.Team == nil || job.Work.Team.ID != squad.ID || job.Work.Team.Revision == nil || *job.Work.Team.Revision != squad.Revision) {
					t.Fatalf("work used an executor other than the live contact: %+v", job.Work)
				}
				assistantAwaitTurn(t, owner, protocol.QueuedTurn{ID: job.Turn, Session: job.Session}, nil)
			}
			items, err := board.List()
			if err != nil || len(items) != 2 || items[0].Assignment == items[1].Assignment || items[1].ContactExecutor() != executor {
				t.Fatalf("tasks lost their self assignment or project isolation: %+v, %v", items, err)
			}
			calls := len(desk.Requests())
			if _, fault := callAssistantBoard[assistant.Item](t, owner, "card_move", first.ID, map[string]any{"item": items[0].ID, "revision": items[0].Revision, "status": assistant.Done}); fault != nil {
				t.Fatal(fault)
			}
			if got := len(desk.Requests()); got != calls {
				t.Fatalf("board update woke the contact: %d -> %d", calls, got)
			}
			foreignSession := protocol.NewSessionID()
			foreignID := nativeprotocol.NewRequestID()
			_, outsider, _, err := board.ImportNodeWorkDetailed(owner.ID(), nativeprotocol.ProjectTaskWork{
				ID: foreignID, Project: first.ID, Title: "Restricted task", Message: "Another Bot's assignment",
				Revision: 1, Role: &nativeprotocol.RoleReference{ID: other.ID, Revision: other.Revision},
				State: nativeprotocol.ProjectTaskWorkNeedsInput, Detail: "Private work question", Session: &foreignSession,
			})
			if err != nil {
				t.Fatal(err)
			}
			desk.Reset(nodetest.Step{ID: "outside", Tool: "answer_task_question", Arguments: nodetest.Arguments(map[string]any{"session": foreignSession, "answer": "Unauthorized"})}, nodetest.Step{})
			answer := submitAssistantTurn(t, owner, hello.Session, "Answer another Bot's question.")
			assistantAwaitTurn(t, owner, answer, nil)
			if output, _ := desk.Observation("outside"); !strings.Contains(output, "outside this contact's assignments") {
				t.Fatalf("answer did not return the contact-scope denial: %q", output)
			}
			desk.Reset(dispatch("takeover", first, map[string]any{"item": outsider.ID, "revision": outsider.Revision}), nodetest.Step{})
			attempt := submitAssistantTurn(t, owner, hello.Session, "Start another Bot's card.")
			assistantAwaitTurnStatus(t, owner, attempt, func(protocol.ConversationApproval) string { return "approve" }, func(run protocol.ConversationRun) {
				if run.Turn != attempt.ID || run.Status != protocol.ConversationStatusFailed || run.Error == nil || run.Error.Code != nativeprotocol.ErrorCodePermissionDenied || run.Error.Message != "the task is outside this contact's assignments" {
					t.Fatalf("unexpected outcome of foreign card dispatch: %+v", run)
				}
			})

			desk.Reset(nodetest.Step{ID: "mine", Tool: listProjectTasks, Arguments: nodetest.Arguments(map[string]any{})}, nodetest.Step{})
			query := submitAssistantTurn(t, owner, hello.Session, "How is my work doing?")
			assistantAwaitTurn(t, owner, query, nil)
			page := readAssistantToolResult[struct {
				assistant.ProjectTaskCards
				Projects map[protocol.ProjectID]struct {
					Name     string
					Autonomy assistant.Autonomy
				}
			}](t, owner, query, "mine", listProjectTasks)
			if len(page.Tasks) != 2 || page.Projects[first.ID].Name != first.Name || page.Projects[first.ID].Autonomy != assistant.AutonomyAct ||
				page.Projects[second.ID].Autonomy != assistant.AutonomyPropose || slices.ContainsFunc(page.Tasks, func(card assistant.ProjectTaskCard) bool { return card.Item == outsider.ID }) {
				t.Fatalf("missing contact's tasks across projects: %+v", page)
			}
			todo := func(id string, p protocol.Project) nodetest.Step {
				return nodetest.Step{ID: id, Tool: "create_project_todo", Arguments: nodetest.Arguments(map[string]any{"project": p.ID, "title": "Check later", "message": "A task for this contact."})}
			}
			desk.Reset(todo("cancel-todo", second), nodetest.Step{})
			draft := submitAssistantTurn(t, owner, hello.Session, "Prepare a todo for App.")
			assistantAwaitTurn(t, owner, draft, func(protocol.ConversationApproval) string { return "deny" })
			cards, err := board.List()
			if err != nil || len(cards) != 3 {
				t.Fatalf("cancelled proposal created a task: %+v %v", cards, err)
			}
			desk.Reset(todo("confirmed-todo", second), nodetest.Step{})
			draft = submitAssistantTurn(t, owner, hello.Session, "Add a todo for App.")
			assistantAwaitTurn(t, owner, draft, func(protocol.ConversationApproval) string { return "approve" })
			created := readAssistantToolResult[assistant.ProjectTaskCard](t, owner, draft, "confirmed-todo", "create_project_todo")
			saved, ok, err := board.Item(created.Item)
			if err != nil || !ok || created.Project != second.ID || created.Owner != executor || saved.Assignment != (protocol.SessionID{}) {
				t.Fatalf("todo was not bound to this contact: %+v", created)
			}
			// Keep already admitted project execution running while another
			// project's draft still waits on the contact's owner.
			lock.Lock()
			holdWork = true
			lock.Unlock()
			desk.Reset(dispatch("independent", first, nil), dispatch("removed-draft", second, nil), nodetest.Step{})
			session = readAssistantSession(t, owner, hello.Session)
			last := nodetest.Do[protocol.QueuedTurn](t, owner, protocol.Command{Kind: "submit_turn", Data: protocol.CommandSubmitTurnPayload{Session: hello.Session, ExpectedRevision: session.Revision, Message: message}})
			var pending nativeprotocol.ConversationApproval
			waitP1b(t, nodetest.Wait, "contact proposal and independent project worker", func() bool {
				select {
				case <-held.Started:
					var ok bool
					pending, ok = findPendingApproval(t, owner, hello.Session)
					return ok && pending.Turn == last.ID
				default:
					return false
				}
			})
			active := readAssistantToolResult[nativeprotocol.ProjectTaskProgress](t, owner, last, "independent", dispatchProjectTask)
			if kind == assistant.BotDeskAssociation {
				nodetest.Command(t, owner, nodetest.DecodeCommand(t, "remove_role", map[string]any{"role": mine.ID, "expected_revision": mine.Revision}))
			} else {
				nodetest.Command(t, owner, nodetest.DecodeCommand(t, "remove_team", map[string]any{"team": squad.ID, "expected_revision": squad.Revision}))
			}
			close(held.Release)
			assistantAwaitTurn(t, owner, protocol.QueuedTurn{Session: active.Session, ID: active.Turn}, nil)
			assistantAwaitTurnStatus(t, owner, last, nil, func(run protocol.ConversationRun) {
				if run.Status != protocol.ConversationStatusCancelled {
					t.Fatalf("removed contact kept its unfinished proposal turn: %+v", run)
				}
			})
			_, late := nodetest.Call[protocol.ConversationApproval](t, owner, protocol.Command{Kind: "resolve_approval", Data: protocol.CommandResolveApprovalPayload{
				Session: hello.Session, Approval: pending.ID, Decision: protocol.ConversationDecision{Kind: "approve"},
			}})
			if late == nil || late.Code != nativeprotocol.ErrorCodeConflict {
				t.Fatalf("removed contact's old proposal accepted: %v", late)
			}
			history := readAssistantSession(t, owner, hello.Session)
			if !history.Archived {
				t.Fatal("removed contact is still active")
			}
			_, failure := nodetest.Call[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "submit_turn", map[string]any{"session": hello.Session, "expected_revision": history.Revision, "message": protocol.ConversationInput{Text: "Wake up."}}))
			if failure == nil {
				t.Fatal("removed contact accepted a new message")
			}
			desk.mu.Lock()
			for i, call := range desk.prompts {
				if bytes.Contains(call, []byte("Private guidance for reviewer")) || !bot && bytes.Contains(call, []byte("Private guidance for designer")) {
					t.Errorf("contact model call %d exposed another Bot's private memories", i)
				}
			}
			desk.mu.Unlock()
			raw, err := json.Marshal(readP1bConversation(t, owner, hello.Session))
			if err != nil || bytes.Contains(raw, []byte("Private guidance for ")) {
				t.Fatalf("private memories leaked into persisted conversation: %v", err)
			}
			items, err = board.List()
			if err != nil || len(items) != 5 || items[0].Assignment == (protocol.SessionID{}) {
				t.Fatalf("deletion lost historical cards: %+v %v", items, err)
			}
		})
	}
}

func TestContactHistoryWithoutAssistantModule(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	var recipient nativeprotocol.RoleID
	var first protocol.QueuedTurn
	start := func(namespace, kind, directory string) protocol.Command {
		return nodetest.DecodeCommand(t, "start_session", map[string]any{
			"association": nativeprotocol.ConversationAssociation{Namespace: namespace, Kind: kind, ID: recipient.String(), RequestedDirectory: directory},
			"message":     protocol.ConversationInput{Text: "Talk to the writer."},
		})
	}

	t.Run("declared by Code", func(t *testing.T) {
		model := nodetest.NewScript(nodetest.Step{})
		owner := nodetest.Start(t, profile, model, node.Options{Assembly: codehost.Assembly()})
		t.Cleanup(func() { _ = owner.Stop(context.Background()) })
		seedP1bNodeDefaults(t, owner, nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk))
		writer := nativeprotocol.DefaultRoleProfile()
		writer.ID, writer.Key, writer.Name = nativeprotocol.NewRoleID(), "writer", "Writer"
		role := nodetest.Do[nativeprotocol.RoleProfile](t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{"role": writer, "expected_revision": 0}))
		recipient = role.ID
		_, f := nodetest.Call[protocol.QueuedTurn](t, owner, start("another-native-product", assistant.BotDeskAssociation, node.DirectoryRole))
		nodetest.RequireFault(t, "unregistered namespace", f, protocol.ErrorCodeNotConfigured, "the native discussion provider is unavailable")
		first = nodetest.Do[protocol.QueuedTurn](t, owner, start("sailry-code", assistant.BotDeskAssociation, ""))
		assistantAwaitTurn(t, owner, first, nil)
		model.Reset(nodetest.Step{})
		current := nodetest.Do[protocol.QueuedTurn](t, owner, start("sailry-code", assistant.BotDeskAssociation, node.DirectoryRole))
		assistantAwaitTurn(t, owner, current, nil)
		if current.Session != first.Session || current.ID == first.ID {
			t.Fatalf("new and earlier controllers did not reach the same contact: %v, %v", current, first)
		}
		for _, command := range []protocol.Command{
			start("another-native-product", assistant.BotDeskAssociation, ""),
			start("sailry-code", "issue", ""),
		} {
			model.Reset(nodetest.Step{})
			ordinary := nodetest.Do[protocol.QueuedTurn](t, owner, command)
			assistantAwaitTurn(t, owner, ordinary, nil)
			_, offered := model.Observation("")
			if ordinary.Session == first.Session || slices.Contains(offered, dispatchProjectTask) {
				t.Fatalf("ordinary association acquired a private discussion or its dispatch tool: %s, %v", ordinary.Session, offered)
			}
		}
	})
	if first.ID == (protocol.TurnID{}) {
		t.Fatal("the original host did not create a contact conversation")
	}

	assembly := codehost.Assembly()
	assembly.Modules = slices.DeleteFunc(assembly.Modules, func(m node.Module) bool { return m.ID() == "assistant" })
	model := nodetest.NewScript(nodetest.Step{})
	other := nodetest.Start(t, profile, model, node.Options{Assembly: assembly})
	t.Cleanup(func() { _ = other.Stop(context.Background()) })
	history := readAssistantSession(t, other, first.Session)
	if history.Association == nil || history.Association.Namespace != "sailry-code" || history.Association.ID != recipient.String() || history.Association.Kind != assistant.BotDeskAssociation {
		t.Fatalf("host without the module lost the original association: %+v", history.Association)
	}
	legacy := struct {
		Namespace string `json:"namespace"`
		Kind      string `json:"kind"`
		ID        string `json:"id"`
	}{}
	body, err := json.Marshal(history.Association)
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&legacy); err != nil || legacy.Namespace != "sailry-code" || legacy.Kind != assistant.BotDeskAssociation || legacy.ID != recipient.String() {
		t.Fatalf("older controller cannot decode the contact: %s, %v", body, err)
	}
	for _, command := range []protocol.Command{
		start("sailry-code", assistant.BotDeskAssociation, ""),
		start("sailry-code", assistant.BotDeskAssociation, node.DirectoryRole),
		{Kind: "submit_turn", Data: protocol.CommandSubmitTurnPayload{Session: first.Session, ExpectedRevision: history.Revision, Message: protocol.ConversationInput{Text: "Use the workspace."}}},
	} {
		_, f := nodetest.Call[protocol.QueuedTurn](t, other, command)
		nodetest.RequireFault(t, command.Kind, f, protocol.ErrorCodeNotConfigured, "the native discussion provider is unavailable")
	}
	if got := len(model.Requests()); got != 0 {
		t.Fatalf("host without the module issued %d model calls", got)
	}
}
