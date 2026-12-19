//go:build sailry_canvas_integration && !sailry_no_projects

package codehost_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"charm.land/fantasy"

	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	"github.com/sailry/sailry-harness/sdk/native/creativespace"
	"github.com/sailry/sailry-harness/sdk/native/node"
	wire "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

// A linked destination is transient input to the current turn, not a permanent
// system instruction, a tool output or part of another session's history.
type canvasScript struct {
	agentToolScript
	linked  atomic.Bool
	preview atomic.Pointer[fantasy.FilePart]
}

func (s *canvasScript) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	for _, message := range call.Prompt {
		if message.Role == fantasy.MessageRoleTool && len(message.Content) == 2 {
			result, ok := fantasy.AsMessagePart[fantasy.ToolResultPart](message.Content[0])
			file, image := fantasy.AsMessagePart[fantasy.FilePart](message.Content[1])
			if ok && result.ToolCallID == "preview" && image {
				s.preview.Store(&file)
			}
		}
		if message.Role != fantasy.MessageRoleUser {
			continue
		}
		for _, part := range message.Content {
			if text, ok := fantasy.AsMessagePart[fantasy.TextPart](part); ok && strings.Contains(text.Text, `"canvas_id":"story"`) && strings.Contains(text.Text, `"frame_id":"frame1"`) {
				s.linked.Store(true)
			}
		}
	}
	return s.agentToolScript.Stream(ctx, call)
}

// Exercise the public controller boundary, not the in-process canvas store.
func TestCreativeSpaceProjectLifecycle(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := &canvasScript{}
	start := func() *node.Node {
		// Only this fixture opts in to the unfinished canvas module.
		assembly := codehost.Assembly()
		assembly.Modules = append(assembly.Modules, creativespace.Module())
		return nodetest.Start(t, profile, script, node.Options{Assembly: assembly})
	}
	owner := start()
	defer func() {
		if err := owner.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	project := func(root string) protocol.ProjectID {
		return nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
			Name: filepath.Base(root), Path: root, Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
		}}).ID
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "still.png"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	first, second := project(root), project(t.TempDir())
	session := canvasVisionSession(t, owner, first)
	other := nodetest.ProjectSession(t, owner, first, protocol.PermissionAsk)
	type row = map[string]any
	call := func(id protocol.ProjectID, action string, input row) canvasResponse {
		t.Helper()
		if input == nil {
			input = row{}
		}
		input["project"], input["action"] = id.String(), action
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		cmd := protocol.Command{Kind: wire.CallNativeModule, Data: &wire.NativeModuleCall{Module: "creative-space", Action: action, ProjectID: id, ReadOnly: action == "list" || action == "read" || action == "get_destination", Input: raw}}
		out := nodetest.Command(t, owner, cmd)
		result, ok := nodetest.Payload[wire.NativeModuleResult](out.Data)
		if !ok {
			t.Fatal(out.Kind)
		}
		var value canvasResponse
		if err := json.Unmarshal(result.Output, &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	if len(call(first, "list", nil).Canvases) != 0 {
		t.Fatal("creating a project or a session must not create canvases")
	}
	created := call(first, "create", row{"canvas": row{"id": "story", "name": "Storyboard", "nodes": []row{
		{"id": "frame1", "kind": "frame", "name": "Shot 1", "w": 600, "h": 400},
		{"id": "image1", "kind": "image", "name": "Still", "parent": "frame1", "path": "still.png", "x": 30, "y": 45, "w": 230, "h": 180},
	}}})
	if created.Canvas["revision"] != float64(1) || len(call(second, "list", nil).Canvases) != 0 {
		t.Fatal("unexpected revision or project leakage")
	}
	call(first, "set_destination", row{"session": session.ID.String(), "destination": row{"canvas_id": "story", "frame_id": "frame1"}})
	if call(first, "get_destination", row{"session": other.ID.String()}).Destination != nil {
		t.Fatal("destination leaked to another session")
	}
	if err := owner.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	owner = start()
	if call(first, "get_destination", row{"session": session.ID.String()}).Destination["frame_id"] != "frame1" {
		t.Fatal("lost session link on reopen")
	}
	loaded := call(first, "read", row{"canvas_id": "story"}).Canvas
	if len(loaded["nodes"].([]any)) != 2 {
		t.Fatal("lost project contents")
	}
	script.reset(func(step int, _ map[string]string) [][3]string {
		switch step {
		case 1:
			return [][3]string{{"search", "tool_search", `{"query":"select:list_canvases,read_canvas,update_canvas"}`}}
		case 2:
			return [][3]string{{"inspect", "read_canvas", `{"canvas_id":"story","view":"nodes","frame_id":"frame1"}`}}
		case 3:
			return [][3]string{{"edit", "update_canvas", `{"canvas_id":"story","expected_revision":1,"intent":"explicit","add_nodes":[{"id":"note1","kind":"text","name":"Direction","text":"Pan left","parent":"frame1","x":310,"y":55,"w":230,"h":180}],"add_edges":[{"from":"image1","to":"note1","kind":"reference"}]}`}}
		}
		return nil
	})
	_, results := nodetest.Turn(t, owner, session, "Read Shot 1 on the story canvas and add a direction note with a reference to the still.", nodetest.Wait, func(protocol.ConversationApproval) {})
	nodetest.Result(t, results, "inspect", "read_canvas")
	nodetest.Result(t, results, "edit", "update_canvas")
	if !script.linked.Load() {
		t.Fatal("linked destination was not supplied to the model")
	}
	script.linked.Store(false)
	script.reset(func(int, map[string]string) [][3]string { return nil })
	nodetest.Turn(t, owner, other, "Explain perspective.", nodetest.Wait, nil)
	if script.linked.Load() {
		t.Fatal("another conversation received linked context")
	}
	loaded = call(first, "read", row{"canvas_id": "story"}).Canvas
	if loaded["revision"] != float64(2) || len(loaded["nodes"].([]any)) != 3 || len(loaded["edges"].([]any)) != 1 {
		t.Fatal("tool changes not visible to desktop")
	}
	loaded = checkCanvasOutputs(t, owner, script, root, first, session, other, call)
	loaded["nodes"], loaded["edges"] = []row{}, []row{}
	updated := call(first, "save", row{"canvas": loaded, "canvas_id": "story", "expected": 4})
	cleared := call(first, "get_destination", row{"session": session.ID.String()})
	if updated.Canvas["revision"] != float64(5) || cleared.Destination != nil || cleared.Receipt != nil || call(first, "get_destination", row{"session": other.ID.String()}).Receipt != nil {
		t.Fatal("removed frame retained output association")
	}
	call(first, "create", row{"canvas": row{"id": "keep", "name": "Keep"}})
	call(first, "delete", row{"canvas_id": "story", "expected": 5})
	if list := call(first, "list", nil).Canvases; len(list) != 1 || list[0]["id"] != "keep" {
		t.Fatal("deleted canvas still listed")
	}
	if body, err := os.ReadFile(filepath.Join(root, "still.png")); err != nil || string(body) != "original" {
		t.Fatal("canvas edits affected project file", err)
	}
}
