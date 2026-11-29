package codehost_test

import (
	"context"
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

func TestAssistantChangesOwnerOnExistingBoardWithoutDispatch(t *testing.T) {
	const assign = "assign_task_owner"
	profile := filepath.Join(t.TempDir(), "profile")
	bot := nodetest.NewScript()
	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly: codehost.Assembly(),
		Model:    func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) { return bot, nil },
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	createProject := func(name string) protocol.Project {
		return nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
			Name: name, Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
		}})
	}
	project, otherProject := createProject("Target"), createProject("Other")
	board := assistant.NewStore(profile)
	task, err := board.Create(assistant.Draft{Node: owner.ID(), Project: project.ID, Title: "Check migration"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := board.Create(assistant.Draft{Node: owner.ID(), Project: otherProject.ID, Title: task.Title})
	if err != nil {
		t.Fatal(err)
	}
	config := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	config.Mode = protocol.WorkModeCode
	list := nodetest.Step{ID: "list-board", Tool: listProjectTasks, Arguments: nodetest.Arguments(nativeprotocol.ReadProjectTaskInput{Project: &project.ID})}
	bot.Reset(list, nodetest.Step{})
	read := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Bot discussion", "config": config, "use_explicit_config": true, "execution": "model",
		"message":     protocol.ConversationInput{Text: "Find Check migration in Target."},
		"association": map[string]any{"namespace": "sailry-code", "kind": "group_chat", "id": "sailry"},
	}))
	assistantAwaitTurn(t, owner, read, nil)
	page := readAssistantToolResult[assistant.ProjectTaskCards](t, owner, read, list.ID, listProjectTasks)
	if len(page.Tasks) != 1 || page.Tasks[0].Item != task.ID || page.Tasks[0].Revision != task.Revision {
		t.Fatalf("project query did not return the exact task and revision: %+v", page)
	}

	input := nativeprotocol.AssignProjectTaskOwnerInput{Project: project.ID, Item: page.Tasks[0].Item, Revision: page.Tasks[0].Revision, Human: true}
	update := nodetest.Step{ID: "change-owner", Tool: assign, Arguments: nodetest.Arguments(input)}
	bot.Reset(update, nodetest.Step{})
	edited := submitAssistantTurn(t, owner, read.Session, "Change the owner of this task in Target to me. Do not start it.")
	assistantAwaitTurn(t, owner, edited, func(a protocol.ConversationApproval) string {
		if a.CanRemember || a.Source != protocol.ConversationApprovalSourceUser {
			t.Fatalf("unexpected owner approval %+v", a)
		}
		return "approve"
	})
	result := readAssistantToolResult[assistant.ProjectTaskCard](t, owner, edited, update.ID, assign)
	if result.Item != task.ID || result.Owner != "self" || result.Revision != task.Revision+1 || result.Status != assistant.Todo || result.Executor != "" {
		t.Fatalf("owner tool changed something other than the primary owner: %+v", result)
	}
	items, err := board.List()
	if err != nil || len(items) != 2 || items[0].ID != task.ID || items[0].Owner != "self" || items[0].Assignment != (protocol.SessionID{}) {
		t.Fatalf("owner was not persisted on the existing card: %+v, %v", items, err)
	}

	input.Item, input.Revision = other.ID, other.Revision
	invalid := nodetest.Step{ID: "other-project-owner", Tool: assign, Arguments: nodetest.Arguments(input)}
	bot.Reset(invalid, nodetest.Step{})
	rejected := submitAssistantTurn(t, owner, read.Session, "Update the owner of the selected task in Target only.")
	assistantAwaitTurn(t, owner, rejected, func(protocol.ConversationApproval) string { return "approve" })
	response := detachedToolResponses(t, owner, rejected.Session, rejected.ID)[invalid.ID]
	if response == nil || response.Status == sdktest.ToolSuccess {
		t.Fatalf("scope mismatch did not fail: %+v", response)
	}
	items, err = board.List()
	if err != nil || len(items) != 2 || items[1] != other || len(nodetest.Snapshot(t, owner).Sessions) != 1 {
		t.Fatalf("wrong project was updated or work started: %+v, %v", items, err)
	}
}
