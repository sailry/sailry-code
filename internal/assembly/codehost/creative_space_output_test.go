//go:build sailry_canvas_integration && !sailry_no_projects

package codehost_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	"github.com/sailry/sailry-harness/sdk/native/node"
	wire "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

type canvasResponse struct {
	Canvas      map[string]any   `json:"canvas"`
	Canvases    []map[string]any `json:"canvases"`
	Destination map[string]any   `json:"destination"`
	Receipt     *canvasReceipt   `json:"receipt"`
}

type canvasReceipt struct {
	ID        string   `json:"id"`
	CanvasID  string   `json:"canvas_id"`
	FrameID   string   `json:"frame_id"`
	Status    string   `json:"status"`
	Paths     []string `json:"paths"`
	SourceIDs []string `json:"source_ids"`
}

// The default test provider is text-only. Enable the image path on a fixture
// provider in the temporary profile so the script sees the actual tool media.
func canvasVisionSession(t *testing.T, owner *node.Node, project protocol.ProjectID) protocol.Session {
	t.Helper()
	model := protocol.DefaultConversationModel()
	model.ID, model.Context, model.Output = "vision-fixture", 200000, 8000
	model.Tools, model.Vision, model.CustomCapabilities = true, true, true
	provider := protocol.DefaultConversationProvider()
	provider.ID, provider.Revision, provider.Enabled, provider.Name = protocol.NewProviderID(), 1, true, "Canvas fixture"
	provider.Api, provider.Authentication = protocol.ConversationModelApiChatCompletions, protocol.AuthenticationApiKey
	provider.Endpoint, provider.DefaultModel, provider.Models = "http://fixture.invalid/v1", model.ID, []protocol.ConversationModel{model}
	secret := protocol.NewSecret("fixture")
	provider = nodetest.Do[protocol.ConversationProvider](t, owner, protocol.Command{Kind: "save_provider", Data: protocol.CommandSaveProviderPayload{Provider: provider, Secret: &secret}})
	config := protocol.DefaultSessionConfig()
	config.Provider, config.Model, config.Credential = provider.ID, model.ID, provider.Credential
	config.Permission, config.Mode = protocol.PermissionAsk, protocol.WorkModeCode
	return nodetest.Do[protocol.Session](t, owner, protocol.Command{Kind: "create_session", Data: protocol.CommandCreateSessionPayload{Project: &project, Config: &config}})
}

// Submit references through the controller and await this exact turn, not an
// earlier completed run in the same session. Each step has a unique call ID.
func (s *canvasScript) turn(t *testing.T, owner *node.Node, session protocol.Session, input protocol.ConversationInput, steps ...[3]string) string {
	t.Helper()
	s.reset(func(step int, _ map[string]string) [][3]string {
		if step > len(steps) {
			return nil
		}
		return steps[step-1 : step]
	})
	current := readAssistantSession(t, owner, session.ID)
	turn := nodetest.Do[protocol.QueuedTurn](t, owner, protocol.Command{Kind: "submit_turn", Data: protocol.CommandSubmitTurnPayload{
		Session: current.ID, ExpectedRevision: current.Revision, Message: input,
	}})
	assistantAwaitTurn(t, owner, turn, nil)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.results[steps[len(steps)-1][0]]
}

func checkCanvasOutputs(t *testing.T, owner *node.Node, script *canvasScript, root string, project protocol.ProjectID,
	session, other protocol.Session, call func(protocol.ProjectID, string, map[string]any) canvasResponse,
) map[string]any {
	t.Helper()
	type row = map[string]any
	read := func() row { return call(project, "read", row{"canvas_id": "story"}).Canvas }
	link := func(s protocol.Session) canvasResponse {
		return call(project, "get_destination", row{"session": s.ID.String()})
	}
	const path = "render.png"
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{245, 18, 22, 255}), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, path), buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if read()["revision"] != float64(2) || link(session).Receipt != nil {
		t.Fatal("a file on disk is not a delivery")
	}
	deliver := func(s protocol.Session, id, file string, refs ...wire.ConversationReference) {
		t.Helper()
		input := protocol.ConversationInput{Text: "Present " + file, References: refs}
		body := script.turn(t, owner, s, input, [3]string{id, "present_files", nodetest.Arguments(row{"paths": []string{file}})()})
		var result struct {
			Presented []struct {
				Path string `json:"path"`
				Size int    `json:"size"`
			} `json:"presented"`
		}
		if err := json.Unmarshal([]byte(body), &result); err != nil || len(result.Presented) != 1 ||
			result.Presented[0].Path != file || result.Presented[0].Size != buf.Len() {
			t.Fatalf("%s: expected successful present_files for %s, got %q (%v)", id, file, body, err)
		}
	}
	entity := func(id string) wire.ConversationReference {
		return wire.ConversationReference{Label: id, Target: wire.ConversationReferenceTarget{Kind: "entity", Data: &wire.ConversationReferenceTargetEntityPayload{
			Type: "creative_node", ID: id, Project: project.String(),
		}}}
	}
	receipt := func(sources ...string) *canvasReceipt {
		t.Helper()
		r := link(session).Receipt
		if r == nil || r.ID == "" || r.Status != "placed" || r.CanvasID != "story" || r.FrameID != "frame1" ||
			!slices.Equal(r.Paths, []string{path}) || !slices.Equal(r.SourceIDs, sources) {
			t.Fatalf("unexpected placement receipt: %+v, want sources %v", r, sources)
		}
		return r
	}
	source := entity("story/image1")
	deliver(session, "publish", path, source, entity("another/note1"))
	placed := receipt("image1")
	canvas := read()
	nodes, edges := canvas["nodes"].([]any), canvas["edges"].([]any)
	if canvas["revision"] != float64(3) || len(nodes) != 4 || len(edges) != 2 {
		t.Fatalf("expected one new node and one derived edge: %+v", canvas)
	}
	output := nodes[3].(row)
	id, _ := output["id"].(string)
	if id == "" || output["kind"] != "image" || output["path"] != path || output["parent"] != "frame1" || output["name"] != path {
		t.Fatalf("wrong output placement: %+v", output)
	}
	if !reflect.DeepEqual(edges[0], row{"from": "image1", "to": "note1", "kind": "reference"}) || !reflect.DeepEqual(edges[1], row{"from": "image1", "to": id, "kind": "derived"}) {
		t.Fatalf("wrong provenance: %+v", edges)
	}
	deliver(session, "repeat", path, source)
	repeated := receipt("image1")
	if placed.ID == repeated.ID || !reflect.DeepEqual(canvas, read()) {
		t.Fatal("repeated delivery must refresh the receipt without duplicating the node or edge")
	}
	deliver(session, "without-source", path)
	latest := receipt()
	if latest.ID == repeated.ID || !reflect.DeepEqual(canvas, read()) {
		t.Fatal("delivery without current references reused history or changed the canvas")
	}
	// A delivery need not be linked. A source in this frame routes this turn
	// there without granting future tool writes to the other conversation.
	const unlinked = "unlinked.png"
	if err := os.WriteFile(filepath.Join(root, unlinked), buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	deliver(other, "unlinked", unlinked, source)
	if got := link(other); got.Destination != nil || got.Receipt == nil || got.Receipt.CanvasID != "story" || got.Receipt.FrameID != "frame1" ||
		!slices.Equal(got.Receipt.SourceIDs, []string{"image1"}) || !slices.Equal(got.Receipt.Paths, []string{unlinked}) || !reflect.DeepEqual(latest, link(session).Receipt) {
		t.Fatalf("wrong automatic destination or receipt: %+v", got)
	}
	canvas = read()
	if canvas["revision"] != float64(4) || len(canvas["nodes"].([]any)) != 5 || canvas["nodes"].([]any)[4].(row)["path"] != unlinked || len(call(project, "list", nil).Canvases) != 1 {
		t.Fatalf("unlinked output not added to referenced canvas: %+v", canvas)
	}
	checkCanvasPreview(t, owner, script, session, id)
	if !reflect.DeepEqual(canvas, read()) || !reflect.DeepEqual(latest, link(session).Receipt) {
		t.Fatal("preview changed the canvas or placement receipt")
	}
	// The newer window target is neither the stable default nor the legacy
	// linked destination. Exercise the actual submit_turn wire format.
	call(project, "create", row{"canvas": row{"id": "window", "name": "Window"}})
	data, err := json.Marshal(row{"text": "Present the render.", "attachments": []any{}, "output_route": row{
		"module": "creative-space", "project": project.String(), "id": "window", "revision": 1,
	}})
	if err != nil {
		t.Fatal(err)
	}
	var input protocol.ConversationInput
	if err := json.Unmarshal(data, &input); err != nil {
		t.Fatal(err)
	}
	script.turn(t, owner, session, input, [3]string{"window", "present_files", nodetest.Arguments(row{"paths": []string{path}})()})
	got := link(session)
	if got.Receipt == nil || got.Receipt.CanvasID != "window" || got.Receipt.Status != "placed" || len(got.Receipt.SourceIDs) != 0 ||
		got.Destination["canvas_id"] != "story" || !reflect.DeepEqual(canvas, read()) {
		t.Fatalf("window route ignored or changed the session link: %+v", got)
	}
	call(project, "delete", row{"canvas_id": "window", "expected": 2})
	if body, err := os.ReadFile(filepath.Join(root, path)); err != nil || !bytes.Equal(body, buf.Bytes()) {
		t.Fatal("placement changed the project PNG", err)
	}
	return canvas
}

func checkCanvasPreview(t *testing.T, owner *node.Node, script *canvasScript, session protocol.Session, id string) {
	t.Helper()
	script.preview.Store(nil)
	body := script.turn(t, owner, session, protocol.ConversationInput{Text: "Preview the delivered render on the story canvas."},
		[3]string{"find-preview", "tool_search", `{"query":"select:preview_canvas"}`},
		[3]string{"preview", "preview_canvas", nodetest.Arguments(map[string]any{"canvas_id": "story", "node_ids": []string{id}})()},
	)
	var preview struct {
		Scope                      string
		Matched, Drawn, Thumbnails int
	}
	if err := json.Unmarshal([]byte(body), &preview); err != nil || preview.Scope != "selection" ||
		preview.Matched != 1 || preview.Drawn != 1 || preview.Thumbnails != 1 {
		t.Fatalf("preview_canvas: %.500s (%v)", body, err)
	}
	file := script.preview.Load()
	if file == nil || file.MediaType != "image/jpeg" {
		t.Fatal("model did not receive the inline preview JPEG")
	}
	img, err := jpeg.Decode(bytes.NewReader(file.Data))
	if err != nil || img.Bounds() != image.Rect(0, 0, 1024, 720) {
		t.Fatal("invalid canvas preview", err)
	}
	if r, g, b, _ := img.At(512, 360).RGBA(); r < 50000 || g > 10000 || b > 10000 {
		t.Fatalf("project PNG not visible at preview center: %d %d %d", r, g, b)
	}
}
