package codehost_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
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

func TestSailryDispatchesMentionedExecutorsUnderProjectAutonomy(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	manager := nodetest.NewScript(nodetest.Step{})
	var managerID protocol.SessionID
	var mu sync.Mutex
	owner := nodetest.Start(t, profile, nil, node.Options{Assembly: codehost.Assembly(), Model: func(_ context.Context, b sdktest.Binding) (fantasy.LanguageModel, error) {
		mu.Lock()
		defer mu.Unlock()
		if managerID == (protocol.SessionID{}) {
			managerID = b.Session
		}
		if b.Session == managerID {
			return manager, nil
		}
		return nodetest.NewScript(nodetest.Step{}), nil
	}})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	cfg := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	cfg.Mode = protocol.WorkModeCode
	seedP1bNodeDefaults(t, owner, cfg)
	proj := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{Name: "Storefront", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance()}})
	role := nativeprotocol.DefaultRoleProfile()
	role.ID, role.Key, role.Name = nativeprotocol.NewRoleID(), "reviewer", "Reviewer"
	role = nodetest.Do[nativeprotocol.RoleProfile](t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{"role": role, "expected_revision": 0}))
	team := nativeprotocol.DefaultTeamProfile()
	team.ID, team.Key, team.Name = nativeprotocol.NewTeamID(), "frontend", "Frontend"
	team.Members = []nativeprotocol.RoleID{role.ID}
	team = nodetest.Do[nativeprotocol.TeamProfile](t, owner, nodetest.DecodeCommand(t, "put_team", map[string]any{"team": team, "expected_revision": 0}))
	hello := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Sailry", "config": cfg, "use_explicit_config": true, "execution": "model", "message": protocol.ConversationInput{Text: "Hello"},
		"association": map[string]any{"namespace": "sailry-code", "kind": "group_chat", "id": "sailry"},
	}))
	assistantAwaitTurn(t, owner, hello, nil)
	send := func(message string, tag bool) protocol.QueuedTurn {
		t.Helper()
		snapshot := readAssistantSession(t, owner, hello.Session)
		input := protocol.ConversationInput{Text: message}
		if tag {
			input.References = []protocol.ConversationReference{{Label: proj.Name, Target: protocol.ConversationReferenceTarget{Kind: "project_ref", Data: &proj.ID}}}
		}
		return nodetest.Do[protocol.QueuedTurn](t, owner, protocol.Command{Kind: "submit_turn", Data: protocol.CommandSubmitTurnPayload{Session: hello.Session, ExpectedRevision: snapshot.Revision, Message: input}})
	}
	ref := nativeprotocol.RoleReference{ID: role.ID, Revision: role.Revision}
	selection := nativeprotocol.TeamSelection{ID: team.ID, Revision: &team.Revision}
	create := nodetest.Step{ID: "draft", Tool: "create_project_todo", Arguments: nodetest.Arguments(map[string]any{"project": proj.ID, "title": "Update labels", "message": "Update visible labels."})}
	manager.Reset(create, nodetest.Step{})
	var decisions int
	deny := func(a protocol.ConversationApproval) string {
		if a.Source != protocol.ConversationApprovalSourceUser || a.CanRemember {
			t.Fatalf("unexpected confirmation %+v", a)
		}
		decisions++
		return "deny"
	}
	// A project that asks to propose confirms each task; one without a
	// charter would dispatch directly.
	proposed, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", proj.ID, map[string]any{"project": proj.ID, "expected_revision": 0, "autonomy": "propose"})
	if fault != nil {
		t.Fatal(fault)
	}
	before := send("Prepare a task for Storefront.", true)
	assistantAwaitTurn(t, owner, before, deny)
	board := assistant.NewStore(profile)
	cards, err := board.List()
	if err != nil || len(cards) != 0 || decisions != 1 {
		t.Fatalf("propose created work before confirmation: cards=%+v decisions=%d error=%v", cards, decisions, err)
	}
	if _, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", proj.ID, map[string]any{"project": proj.ID, "expected_revision": proposed.Revision, "autonomy": "act"}); fault != nil {
		t.Fatal(fault)
	}
	create.ID = "untagged"
	manager.Reset(create, nodetest.Step{})
	assistantAwaitTurn(t, owner, send("Create a task.", false), deny)
	if decisions != 2 {
		t.Fatalf("unselected project bypassed confirmation, decisions=%d", decisions)
	}
	dispatch := func(id, title string, recipient map[string]any) nodetest.Step {
		args := map[string]any{"project": proj.ID, "title": title, "message": "Handle " + title}
		for k, v := range recipient {
			args[k] = v
		}
		return nodetest.Step{ID: id, Tool: dispatchProjectTask, Arguments: nodetest.Arguments(args)}
	}
	manager.Reset(dispatch("review", "Review labels", map[string]any{"role": ref}), dispatch("frontend", "Update layout", map[string]any{"team": selection}), nodetest.Step{})
	turn := send("Storefront: @Reviewer review labels and @Frontend update layout.", true)
	assistantAwaitTurn(t, owner, turn, nil)
	for _, id := range []string{"review", "frontend"} {
		job := readAssistantToolResult[nativeprotocol.ProjectTaskProgress](t, owner, turn, id, dispatchProjectTask)
		session := readAssistantSession(t, owner, job.Session)
		if session.ProjectTask == nil || session.ProjectTask.Source != hello.Session || session.ProjectTask.SourceTurn != turn.ID {
			t.Fatalf("work ran outside its task session: %+v", session)
		}
		assistantAwaitTurn(t, owner, protocol.QueuedTurn{ID: job.Turn, Session: job.Session}, nil)
	}
	cards, err = board.List()
	if err != nil || len(cards) != 2 || cards[0].Owner != "role:"+role.ID.String() || cards[1].Owner != "team:"+team.ID.String() {
		t.Fatalf("dispatched cards=%+v error=%v", cards, err)
	}
	history := readP1bConversation(t, owner, hello.Session)
	authorized := 0
	for _, a := range history.Page.Approvals {
		if a.Turn == turn.ID {
			if a.Source != "project" || a.CanRemember {
				t.Fatalf("direct action lost its project approval: %+v", a)
			}
			authorized++
		}
	}
	if authorized != 2 {
		t.Fatalf("direct dispatch recorded %d approvals", authorized)
	}
	// Both executions finish before their independent owner reviews. Do not
	// stop the Node with either contact's delivery still in flight.
	for _, card := range cards {
		kind, id, _ := strings.Cut(card.Owner, ":")
		association := assistant.BotDeskAssociation
		if kind == "team" {
			association = assistant.SquadDeskAssociation
		}
		waitP1b(t, 10*time.Second, "review delivery to "+card.Owner, func() bool {
			current, ok, err := board.Item(card.ID)
			if err != nil || !ok {
				t.Fatalf("dispatched card %d: found=%v err=%v", card.ID, ok, err)
			}
			if current.PreReviewStatus != assistant.PreReviewPassed || !current.NeedsOwnerReview() {
				return false
			}
			page := nodetest.Do[struct{ Sessions []protocol.Session }](t, owner, nodetest.DecodeCommand(t, "list_associated_sessions", map[string]any{
				"association": map[string]string{"namespace": "sailry-code", "kind": association, "id": id}, "limit": 1,
			}))
			if len(page.Sessions) == 0 {
				return false
			}
			for _, entry := range readP1bConversation(t, owner, page.Sessions[0].ID).Page.Entries {
				for _, part := range entry.Parts {
					if text, ok := part.Data.(string); ok && part.Kind == "text" && strings.Contains(text, "(sailry-session://"+card.Assignment.String()+")") && current.OwnerAsk != "" && strings.Contains(text, current.OwnerAsk) {
						return true
					}
				}
			}
			return false
		})
	}
}

func TestRetiredWorkConversationsRemainReadableThroughNode(t *testing.T) {
	owner := nodetest.Start(t, filepath.Join(t.TempDir(), "profile"), nodetest.NewScript(nodetest.Step{}, nodetest.Step{}), node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	config := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	for _, a := range []struct{ kind, id string }{{"bot", "bot:designer"}, {"named_group_chat", "group:00112233445566778899aabbccddeeff"}} {
		turn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{"config": config, "use_explicit_config": true, "execution": "model", "message": protocol.ConversationInput{Text: "Original transcript"}}))
		assistantAwaitTurn(t, owner, turn, nil)
		// Import the association as persisted by the previous release.
		if err := sdktest.Inspect(owner).Store().Node.Write(t.Context(), func(db *sql.Conn) error {
			_, err := db.ExecContext(t.Context(), "INSERT INTO session_associations(session,namespace,kind,identity) VALUES(?1,'sailry-code',?2,?3)", turn.Session.String(), a.kind, a.id)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		session := readAssistantSession(t, owner, turn.Session)
		for _, command := range []string{"submit_turn", "queue_turn"} {
			_, fault := nodetest.Call[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, command, map[string]any{"session": session.ID, "expected_revision": session.Revision, "message": protocol.ConversationInput{Text: "New message"}}))
			if fault == nil || fault.Code != protocol.ErrorCodePermissionDenied {
				t.Fatalf("%s on retired %s returned %+v", command, a.kind, fault)
			}
		}
		h := readP1bConversation(t, owner, session.ID)
		if len(h.Page.Runs) != 1 || h.Page.Runs[0].Turn != turn.ID || session.Association == nil || !strings.Contains(session.Association.ID, ":") {
			t.Fatalf("old history lost or appended: %+v", h.Page.Runs)
		}
	}
}

func TestWorkModuleStartupImportsLegacyBotThroughHarnessRoleStore(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	first := nodetest.Start(t, profile, nil, node.Options{})
	project := nodetest.Do[protocol.Project](t, first, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Legacy project", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})
	if err := first.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	const legacyID = "00112233445566778899aabbccddeeff"
	fixture := map[string]any{"version": 4, "items": []assistant.Item{}, "bots": []assistant.Bot{{
		ID: legacyID, Name: "Archivist", Revision: 2, Avatar: "old-icon", Instructions: "Review archives.",
	}}, "charters": []assistant.Charter{{
		Project: project.ID, Lead: assistant.BotLead(legacyID), Autonomy: assistant.AutonomyObserve, Goal: "Preserve notes", Revision: 4, LeadGeneration: 1,
	}}}
	raw, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "assistant-work-items.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	for lap := 0; lap < 2; lap++ {
		current := nodetest.Start(t, profile, nil, node.Options{Assembly: codehost.Assembly()})
		roles := nodetest.Do[[]nativeprotocol.RoleProfile](t, current, protocol.Command{Kind: "list_roles"})
		if len(roles) != 1 || roles[0].Name != "Archivist" || roles[0].ID != assistant.MigratedBotRoleID(legacyID) || roles[0].Revision != 1 ||
			roles[0].ReadOnly || roles[0].Instructions != "Review archives." || roles[0].Appearance == nil || !nativeprotocol.ValidBotAvatar(roles[0].Appearance.Icon) {
			t.Fatalf("startup %d Harness roster %+v", lap, roles)
		}
		state, fault := callAssistantBoard[struct {
			History  map[string]assistant.HistoricalBotIdentity `json:"history_bots"`
			Bots     []assistant.Bot                            `json:"bots"`
			Charters []assistant.Charter                        `json:"charters"`
		}](t, current, "command_center_list", protocol.ProjectID{}, nil)
		if fault != nil || len(state.Bots) != 1 || state.Bots[0].ID != assistant.DefaultBotID || state.History[legacyID].Name != "Archivist" || state.History[legacyID].Role != roles[0].ID ||
			len(state.Charters) != 1 || state.Charters[0].Revision != 5 || state.Charters[0].Autonomy != assistant.AutonomyPropose || state.Charters[0].Lead != assistant.LeadBot || state.Charters[0].Goal != "Preserve notes" {
			t.Fatalf("startup %d Work snapshot %+v, %+v", lap, state, fault)
		}
		if err := current.Stop(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}
