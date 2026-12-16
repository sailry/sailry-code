package codehost_test

import (
	"context"
	"path/filepath"
	"testing"

	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestDeliveryCheckSettingsRPC(t *testing.T) {
	owner := nodetest.Start(t, filepath.Join(t.TempDir(), "profile"), nil, node.Options{Assembly: assemblyWithAssistantSpy(&spyWakeModule{})})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	project := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Checks", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})
	input := map[string]any{"project": project.ID, "acceptance_commands": "git status\r\ngo test ./..."}
	action := "delivery_checks_save"
	save := func(want string) {
		t.Helper()
		ch, fault := callAssistantBoard[assistant.Charter](t, owner, action, project.ID, input)
		if fault != nil || ch.AcceptanceCommands != want {
			t.Fatalf("settings: %q, fault %v", ch.AcceptanceCommands, fault)
		}
		input["expected_revision"] = ch.Revision
	}
	save("git status\ngo test ./...")
	action = "charter_save"
	delete(input, "acceptance_commands")
	save("git status\ngo test ./...")
	input["acceptance_commands"] = ""
	save("")
}
