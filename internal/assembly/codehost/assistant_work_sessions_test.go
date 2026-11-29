package codehost_test

import (
	"context"
	"database/sql"
	"path/filepath"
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

func TestAssistantWorkSessionsEndMeetingAndProjectSettings(t *testing.T) {
	script := nodetest.NewScript()
	owner := nodetest.Start(t, filepath.Join(t.TempDir(), "profile"), nil, node.Options{
		Assembly: codehost.Assembly(),
		Model:    func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) { return script, nil },
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	config := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	config.Mode = protocol.WorkModeCode
	seedP1bNodeDefaults(t, owner, config)

	newProject := func(name string) protocol.Project {
		return nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
			Name: name, Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
		}})
	}
	alpha, beta := newProject("Alpha"), newProject("Beta")
	alphaSession := nodetest.Do[protocol.Session](t, owner, nodetest.DecodeCommand(t, "create_session", map[string]any{
		"project": alpha.ID, "config": config,
	}))
	betaSession := nodetest.Do[protocol.Session](t, owner, nodetest.DecodeCommand(t, "create_session", map[string]any{
		"project": beta.ID, "config": config,
	}))

	// The built-in Bot lists the conversations of every project through the
	// Node; it has no meeting minutes tool.
	script.Reset(nodetest.Step{ID: "sessions", Tool: "list_project_sessions", Arguments: nodetest.Arguments(map[string]any{})}, nodetest.Step{})
	botTurn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Bot", "config": config, "use_explicit_config": true, "execution": "model",
		"message":     protocol.ConversationInput{Text: "What is running in my projects?"},
		"association": map[string]any{"namespace": "sailry-code", "kind": "group_chat", "id": "sailry"},
	}))
	assistantAwaitTurn(t, owner, botTurn, nil)
	listed := readAssistantToolResult[struct {
		Sessions []struct {
			Session protocol.SessionID `json:"session"`
			Project protocol.ProjectID `json:"project"`
			Name    string             `json:"project_name"`
			Status  string             `json:"status"`
		} `json:"sessions"`
	}](t, owner, botTurn, "sessions", "list_project_sessions")
	found := map[protocol.SessionID]protocol.ProjectID{}
	for _, row := range listed.Sessions {
		if row.Session == botTurn.Session {
			t.Fatal("the Bot's own chat was listed as a project conversation")
		}
		if row.Status != "idle" {
			t.Fatalf("an untouched conversation reads %q: %+v", row.Status, row)
		}
		found[row.Session] = row.Project
	}
	if found[alphaSession.ID] != alpha.ID || found[betaSession.ID] != beta.ID || len(found) != 2 {
		t.Fatalf("listed sessions = %+v", listed.Sessions)
	}

	// End meeting is refused in the built-in Bot chat.
	if _, fault := callAssistantBoard[map[string]any](t, owner, "group_end_meeting", protocol.ProjectID{}, map[string]any{
		"session": botTurn.Session, "group_key": "sailry",
	}); fault == nil {
		t.Fatal("end meeting was accepted in the built-in Bot chat")
	}

	// A Bot records its creator; the project's executor model round-trips.
	bot := saveAssistantBot(t, owner, "Frontend lead")
	var localUser string
	if err := sdktest.Inspect(owner).Store().Node.Read(t.Context(), func(db *sql.Conn) error {
		return db.QueryRowContext(t.Context(), "SELECT id FROM users WHERE local=1").Scan(&localUser)
	}); err != nil {
		t.Fatal(err)
	}
	if bot.Owner.String() != localUser || bot.Visibility != nativeprotocol.ProjectVisibilityShared {
		t.Fatalf("saved bot = %+v, want shared and owned by %s", bot, localUser)
	}
	executor := map[string]any{"provider": config.Provider, "model": config.Model}
	charter, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{
		"project": alpha.ID, "expected_revision": 0, "lead": assistant.BotLead(bot.ID), "executor_model": executor,
	})
	if fault != nil {
		t.Fatalf("charter_save: %+v", fault)
	}
	if charter.ExecutorModel == nil || charter.ExecutorModel.Model != config.Model {
		t.Fatalf("charter executor model = %+v", charter.ExecutorModel)
	}
}

// startNamedGroupMeeting saves a group chat and starts its model-only
// session without a turn, as the Work page does before a meeting.
func startNamedGroupMeeting(t *testing.T, host node.Host, store *assistant.Store, idempotencyKey string) (protocol.SessionID, string) {
	t.Helper()
	group, err := store.CreateGroup(assistant.GroupDraft{Name: "Review meeting",
		Members: []assistant.GroupMember{{Kind: assistant.GroupMemberTeam, ID: nativeprotocol.TeamID{1}.String()}}})
	if err != nil {
		t.Fatal(err)
	}
	start := nativeprotocol.DefaultConversationStart()
	start.Title = group.Name
	start.Execution = nativeprotocol.ConversationExecutionModel
	start.Association = &nativeprotocol.ConversationAssociation{Namespace: "sailry-code", Kind: "named_group_chat",
		ID: group.Key(), Members: &nativeprotocol.GroupChatMembers{}}
	start.Message = nativeprotocol.DefaultConversationInput()
	session, err := host.StartModuleSession(t.Context(), node.ModuleSessionStart{Start: start, IdempotencyKey: idempotencyKey})
	if err != nil {
		t.Fatalf("start named group chat: %v", err)
	}
	return session, group.Key()
}
