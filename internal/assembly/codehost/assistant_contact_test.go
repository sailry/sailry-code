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
	"time"

	"charm.land/fantasy"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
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
	t.Parallel()
	for _, kind := range []string{assistant.BotDeskAssociation, assistant.SquadDeskAssociation} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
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
			// Bot and Squad chats dispatch local projects directly without a
			// per-call approval prompt even when a project has a default propose charter.
			if _, f := callAssistantBoard[assistant.Charter](t, owner, "charter_save", second.ID, map[string]any{"project": second.ID, "expected_revision": 0, "autonomy": "propose"}); f != nil {
				t.Fatal(f)
			}
			association := map[string]any{"namespace": "sailry-code", "kind": kind, "id": contactID}
			// The first message opens the contact's discussion; later ones
			// continue it, as the owner typing in the same chat would.
			var discussion protocol.SessionID
			start := func(message string) protocol.QueuedTurn {
				if discussion != (protocol.SessionID{}) {
					return submitAssistantTurn(t, owner, discussion, message)
				}
				turn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{"association": association, "message": protocol.ConversationInput{Text: message}}))
				discussion = turn.Session
				return turn
			}
			hello := start("Hello")
			assistantAwaitTurn(t, owner, hello, nil)
			_, offered := desk.Observation("")
			// Core interactive contact tools stay eager on Turn 1; low-frequency
			// triage/inspection/approval tools are deferred via tool_search to keep
			// baseline prompt token cost low.
			wantEager := []string{dispatchProjectTask, "create_project_todo", listProjectTasks, "answer_task_question", "return_task_for_rework", "accept_task", "cancel_task", "tool_search"}
			if kind == assistant.SquadDeskAssociation {
				wantEager = append(wantEager, "request_member_opinions")
			}
			for _, toolName := range wantEager {
				if !slices.Contains(offered, toolName) {
					t.Fatalf("missing expected eager task tool %q in contact tool surface: %v", toolName, offered)
				}
			}
			desk.mu.Lock()
			prompt := desk.prompts[0]
			desk.mu.Unlock()
			wantDeferred := []string{"list_triage_items", "read_triage_detail", "read_task_session", "triage_external_item", "review_task_approval"}
			for _, toolName := range wantDeferred {
				if slices.Contains(offered, toolName) {
					t.Fatalf("low-frequency contact tool %q should be deferred, got eager in %v", toolName, offered)
				}
				if !bytes.Contains(prompt, []byte(toolName)) {
					t.Fatalf("deferred contact tool %q missing from prompt deferred list", toolName)
				}
			}
			if kind == assistant.BotDeskAssociation {
				if slices.Contains(offered, "request_member_opinions") || bytes.Contains(prompt, []byte("request_member_opinions")) {
					t.Fatalf("bot_desk unexpectedly exposed group-only tool %q in %v", "request_member_opinions", offered)
				}
			}
			bot := kind == assistant.BotDeskAssociation
			wantPrivate := 0
			if bot {
				wantPrivate = 1
			}
			if bytes.Count(prompt, []byte("Private guidance for designer")) != wantPrivate || bytes.Contains(prompt, []byte("Private guidance for reviewer")) {
				t.Fatal("the model received the wrong contact's private memories")
			}
			if !bytes.Contains(prompt, []byte("Assign project work to yourself")) || bytes.Contains(prompt, []byte(mine.Instructions)) != bot || bytes.Contains(prompt, []byte(other.Instructions)) || !bot && !bytes.Contains(prompt, []byte(squad.Instructions)) {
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
				return "approve"
			})
			if approvals != 0 {
				t.Fatalf("contact chat should dispatch local projects without owner approval prompts, got %d", approvals)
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
			// Wait for automatic turn-completion delivery and background pre-review
			// on both tasks to settle before mutating the store directly in this test.
			waitP1b(t, 10*time.Second, "contact tasks turn review to settle", func() bool {
				list, err := board.List()
				if err != nil || len(list) != 2 {
					return false
				}
				for _, it := range list {
					if it.PreReviewStatus == assistant.PreReviewPending || it.Delivery == "" {
						return false
					}
				}
				return true
			})
			items, err := board.List()
			if err != nil || len(items) != 2 || items[0].Assignment == items[1].Assignment || items[1].ContactExecutor() != executor {
				t.Fatalf("tasks lost their self assignment or project isolation: %+v, %v", items, err)
			}
			calls := len(desk.Requests())
			if items[0].Status != assistant.Done {
				if _, fault := callAssistantBoard[assistant.Item](t, owner, "card_move", first.ID, map[string]any{"item": items[0].ID, "revision": items[0].Revision, "status": assistant.Done}); fault != nil {
					t.Fatal(fault)
				}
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
			assistantAwaitTurn(t, owner, attempt, nil)
			if output, _ := desk.Observation("takeover"); !strings.Contains(output, "the task is outside this contact's assignments") {
				t.Fatalf("foreign card dispatch did not return the contact-scope denial: %q", output)
			}

			desk.Reset(nodetest.Step{ID: "mine", Tool: listProjectTasks, Arguments: nodetest.Arguments(map[string]any{})}, nodetest.Step{})
			query := submitAssistantTurn(t, owner, hello.Session, "How is my work doing?")
			assistantAwaitTurn(t, owner, query, nil)
			page := readAssistantToolResult[struct {
				assistant.ProjectTaskCards
				Projects map[protocol.ProjectID]struct{ Name string }
			}](t, owner, query, "mine", listProjectTasks)
			if len(page.Tasks) != 2 || page.Projects[first.ID].Name != first.Name || page.Projects[second.ID].Name != second.Name ||
				slices.ContainsFunc(page.Tasks, func(card assistant.ProjectTaskCard) bool { return card.Item == outsider.ID }) {
				t.Fatalf("missing contact's tasks across projects: %+v", page)
			}
			todo := func(id string, p protocol.Project) nodetest.Step {
				return nodetest.Step{ID: id, Tool: "create_project_todo", Arguments: nodetest.Arguments(map[string]any{"project": p.ID, "title": "Check later", "message": "A task for this contact."})}
			}
			desk.Reset(todo("confirmed-todo", second), nodetest.Step{})
			draft := submitAssistantTurn(t, owner, hello.Session, "Add a todo for App.")
			assistantAwaitTurn(t, owner, draft, nil)
			created := readAssistantToolResult[assistant.ProjectTaskCard](t, owner, draft, "confirmed-todo", "create_project_todo")
			saved, ok, err := board.Item(created.Item)
			if err != nil || !ok || created.Project != second.ID || created.Owner != executor || saved.Assignment != (protocol.SessionID{}) {
				t.Fatalf("todo was not bound to this contact: %+v", created)
			}
			// Keep already admitted project execution running even after the
			// contact role or squad is removed.
			lock.Lock()
			holdWork = true
			lock.Unlock()
			desk.Reset(dispatch("independent", first, nil), nodetest.Step{})
			session = readAssistantSession(t, owner, hello.Session)
			last := nodetest.Do[protocol.QueuedTurn](t, owner, protocol.Command{Kind: "submit_turn", Data: protocol.CommandSubmitTurnPayload{Session: hello.Session, ExpectedRevision: session.Revision, Message: message}})
			waitP1b(t, nodetest.Wait, "independent project worker started", func() bool {
				select {
				case <-held.Started:
					return true
				default:
					return false
				}
			})
			assistantAwaitTurn(t, owner, last, nil)
			active := readAssistantToolResult[nativeprotocol.ProjectTaskProgress](t, owner, last, "independent", dispatchProjectTask)
			if kind == assistant.BotDeskAssociation {
				nodetest.Command(t, owner, nodetest.DecodeCommand(t, "remove_role", map[string]any{"role": mine.ID, "expected_revision": mine.Revision}))
			} else {
				nodetest.Command(t, owner, nodetest.DecodeCommand(t, "remove_team", map[string]any{"team": squad.ID, "expected_revision": squad.Revision}))
			}
			close(held.Release)
			assistantAwaitTurn(t, owner, protocol.QueuedTurn{Session: active.Session, ID: active.Turn}, nil)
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
		// An interactive start opens a fresh conversation; both controllers
		// still reach the same contact.
		earlier, later := readAssistantSession(t, owner, first.Session), readAssistantSession(t, owner, current.Session)
		if current.ID == first.ID || earlier.Association == nil || later.Association == nil ||
			later.Association.Namespace != "sailry-code" || later.Association.Kind != assistant.BotDeskAssociation ||
			later.Association.ID != earlier.Association.ID || later.Association.ID != recipient.String() {
			t.Fatalf("new and earlier controllers did not reach the same contact: %+v, %+v", later.Association, earlier.Association)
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
	assembly.Modules = slices.DeleteFunc(assembly.Modules, func(m node.Module) bool { return m.ID() == "tasks" || m.ID() == "bot" })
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

func TestBotHistoryMessageResumesOriginalThread(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	desk := &observedContactModel{Script: nodetest.NewScript(nodetest.Step{})}
	var first, second protocol.SessionID
	var request protocol.Request
	var sent protocol.QueuedTurn
	func() {
		owner := nodetest.Start(t, profile, desk, node.Options{Assembly: codehost.Assembly()})
		defer owner.Stop(context.Background())
		seedP1bNodeDefaults(t, owner, nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk))
		writer := nativeprotocol.DefaultRoleProfile()
		writer.ID, writer.Key, writer.Name = nativeprotocol.NewRoleID(), "writer", "Writer"
		role := nodetest.Do[nativeprotocol.RoleProfile](t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{"role": writer, "expected_revision": 0}))
		start := func(text string) protocol.SessionID {
			desk.Reset(nodetest.Step{})
			turn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
				"association": nativeprotocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.BotDeskAssociation, ID: role.ID.String()},
				"message":     protocol.ConversationInput{Text: text},
			}))
			assistantAwaitTurn(t, owner, turn, nil)
			return turn.Session
		}
		first, second = start("alpha-original-1643"), start("bravo-private-8512")
		if first == second || !readAssistantSession(t, owner, first).Archived || readAssistantSession(t, owner, second).Archived {
			t.Fatal("reading history switched the current Bot session")
		}
		desk.Reset(nodetest.Step{})
		request = protocol.NewRequest(owner.ID(), protocol.Command{Kind: "submit_turn", Data: protocol.CommandSubmitTurnPayload{
			Session: first, ExpectedRevision: readAssistantSession(t, owner, first).Revision, Message: protocol.ConversationInput{Text: "alpha-follow-up-6528"},
		}})
		var failure *protocol.Fault
		sent, failure = nodetest.Request[protocol.QueuedTurn](t, owner, request, nodetest.Wait)
		if failure != nil {
			t.Fatal(failure)
		}
		assistantAwaitTurn(t, owner, sent, nil)
		if sent.Session != first || readAssistantSession(t, owner, first).Archived || !readAssistantSession(t, owner, second).Archived {
			t.Fatal("history send did not rotate the current Bot session")
		}
		desk.mu.Lock()
		defer desk.mu.Unlock()
		prompt := desk.prompts[len(desk.prompts)-1]
		if !bytes.Contains(prompt, []byte("alpha-original-1643")) || !bytes.Contains(prompt, []byte("alpha-follow-up-6528")) || bytes.Contains(prompt, []byte("bravo-private-8512")) {
			t.Fatal("resumed Bot request lost its own messages or included another thread")
		}
	}()

	// A retry after reconnect must return the old receipt without taking
	// the active slot away from a more recent message.
	owner := nodetest.Start(t, profile, nodetest.NewScript(nodetest.Step{}), node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	if readAssistantSession(t, owner, first).Archived || !readAssistantSession(t, owner, second).Archived {
		t.Fatal("restart changed the current Bot session")
	}
	next := submitAssistantTurn(t, owner, second, "bravo-follow-up-9743")
	assistantAwaitTurn(t, owner, next, nil)
	replay, failure := nodetest.Request[protocol.QueuedTurn](t, owner, request, nodetest.Wait)
	if failure != nil || replay.ID != sent.ID || !readAssistantSession(t, owner, first).Archived || readAssistantSession(t, owner, second).Archived {
		t.Fatalf("replaying the earlier message changed the current Bot session: %v", failure)
	}
}
