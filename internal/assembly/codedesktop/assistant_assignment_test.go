package codedesktop_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"

	"charm.land/fantasy"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

// Hold the child's reply until the board has rendered the admitted assignment.
// The parent waits for this foreground child before it can finish its own turn.
type assignmentChildModel struct {
	*nodetest.Script
	release <-chan struct{}
}

func (m *assignmentChildModel) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-m.release:
		return m.Script.Stream(ctx, call)
	}
}

func TestAssistantTeamAssignmentCreatesOneBoardCard(t *testing.T) {
	const message = "Ask the reviewer to check the release checklist."
	const title = "Check release checklist"
	parentModel := nodetest.NewScript(
		nodetest.Step{ID: "discover", Tool: "tool_search", Arguments: nodetest.Arguments(map[string]string{"query": "select:spawn_agent"})},
		nodetest.Step{ID: "assign", Tool: "call_tool", Arguments: nodetest.Arguments(map[string]any{
			"name": "spawn_agent", "arguments": map[string]any{"role": "reviewer", "title": title, "task": "Check the release checklist for omissions.", "overlap": false},
		})},
		nodetest.Step{},
	)
	release := make(chan struct{})
	finishChild := sync.OnceFunc(func() { close(release) })
	defer finishChild()
	childModel := &assignmentChildModel{Script: nodetest.NewScript(nodetest.Step{}), release: release}
	var firstBinding sync.Once
	var parentID protocol.SessionID
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, nil, node.Options{Assembly: codehost.Assembly(), Model: func(_ context.Context, b sdktest.Binding) (fantasy.LanguageModel, error) {
		firstBinding.Do(func() { parentID = b.Session })
		if b.Session == parentID {
			return parentModel, nil
		}
		return childModel, nil
	}})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	project := w.CreateProject("Release project", t.TempDir())
	provider := protocol.DefaultConversationProvider()
	provider.ID, provider.Name, provider.Enabled = protocol.NewProviderID(), "Assignment fixture", true
	provider.Api, provider.Authentication, provider.Endpoint = protocol.ConversationModelApiChatCompletions, protocol.AuthenticationApiKey, "http://127.0.0.1:9/v1"
	model := protocol.DefaultConversationModel()
	model.ID, model.Context, model.Output, model.Tools = "fixture", 32000, 8000, true
	provider.DefaultModel, provider.Models = model.ID, []protocol.ConversationModel{model}
	secret := protocol.NewSecret("fixture-key")
	w.Do(protocol.Command{Kind: "save_provider", Data: protocol.CommandSaveProviderPayload{Provider: provider, Secret: &secret}})
	roleID, teamID := protocol.NewRoleID(), protocol.NewRoleID().String()
	w.Do(nodetest.DecodeCommand(t, "put_role", json.RawMessage(`{"expected_revision":0,"role":{"id":"`+roleID.String()+`","key":"reviewer","name":"Release reviewer","revision":0,"description":"","read_only":true,"skills":[],"instructions":""}}`)))
	w.Do(nodetest.DecodeCommand(t, "put_team", json.RawMessage(`{"expected_revision":0,"team":{"id":"`+teamID+`","key":"release","name":"Release team","revision":0,"description":"","instructions":"Delegate checklist reviews to the reviewer.","members":["`+roleID.String()+`"]}}`)))

	control := func(role ui.Role, name string) ui.AccessInfo {
		t.Helper()
		var found ui.AccessInfo
		w.Await("no enabled control "+name, func() bool {
			for _, entry := range w.Tester.AccessAll() {
				if entry.Role == role && entry.Name == name && !entry.Disabled && !entry.Offscreen && entry.Bounds.W > 0 && entry.Bounds.H > 0 {
					// Following has its own Open conversation action in the details column.
					if name == "Open conversation" && w.InDetails(entry) {
						continue
					}
					found = entry
					return true
				}
			}
			return false
		})
		return found
	}
	click := func(name string) { t.Helper(); w.Click(control(ui.RoleButton, name)) }
	w.App.Navigate(assistant.PageID)
	click("Release team")
	chooseAssistantProject(w, project.Name)
	w.Click(control(ui.RoleTextField, support.Label("composer")))
	w.Tester.Type(message)
	click(support.Label("send"))

	var parent, child protocol.SessionID
	w.Await("the team did not admit its reviewer child", func() bool {
		sessions := w.Controller.Snapshot().Sessions
		for _, s := range sessions {
			if a := s.Association; a != nil && a.Namespace == "sailry-code" && a.Kind == "assistant" && a.ID == "team:"+teamID && s.Project != nil && *s.Project == project.ID && s.Roles.Team != nil && s.Roles.Team.ID.String() == teamID {
				parent = s.ID
			}
		}
		for _, s := range sessions {
			if s.Delegation == nil {
				continue
			}
			if d := *s.Delegation; d != nil && d.Session == parent && d.Role != nil && *d.Role == roleID {
				child = s.ID
				return true
			}
		}
		return false
	})
	store := workitems.NewStore(profile)
	var card workitems.Item
	w.Await("the admitted child did not produce one assigned card", func() bool {
		items, err := store.List()
		if err != nil {
			t.Fatal(err)
		}
		if len(items) == 0 {
			return false
		}
		if len(items) != 1 || items[0].Title != title || items[0].Assignment != child || items[0].Session != parent ||
			items[0].Node != owner.ID() || items[0].Project != project.ID || items[0].Status != workitems.Todo {
			t.Fatalf("wrong card for parent %s and child %s: %+v", parent, child, items)
		}
		card = items[0]
		return true
	})
	assertCard := func() {
		t.Helper()
		items, err := store.List()
		if err != nil || len(items) != 1 || items[0] != card {
			t.Fatalf("want original assigned To do card %+v, got %+v (%v)", card, items, err)
		}
	}
	board := func() {
		t.Helper()
		click("Board")
		w.Await("the assigned card did not appear on the board", func() bool {
			return w.Tester.HasText("To do") && w.Tester.HasText(card.Title)
		})
		assertCard()
	}
	board()
	finishChild()
	w.Await("the reviewer and its parent did not complete", func() bool {
		completed := 0
		for _, s := range w.Controller.Snapshot().Sessions {
			if (s.ID == child || s.ID == parent) && s.Activity.Run != nil && s.Activity.Run.Status == protocol.ConversationStatusCompleted {
				completed++
			}
		}
		return completed == 2
	})
	assertCard()

	w.App.Navigate(native.ConversationPage)
	w.Tester.Frame()
	w.App.Navigate(assistant.PageID)
	click("Sailry")
	w.Await("the unrelated recipient did not open its empty draft", func() bool {
		return w.Tester.HasText(support.Label("welcome_title"))
	})
	board()
	click("Open conversation")
	w.Await("the card did not open the originating team conversation", func() bool {
		composer, mounted := w.Tester.AccessByRole(ui.RoleTextField, support.Label("composer"))
		log, watched := w.Controller.Conversation(parent)
		ref, linked := w.Tester.AccessByRole(ui.RoleButton, "#T-1")
		return w.App.Page == assistant.PageID && mounted && !composer.Offscreen && composer.Bounds.W > 0 &&
			linked && !ref.Offscreen && watched && len(log.Snapshot.Page.Children) == 1 && log.Snapshot.Page.Children[0].Run.Session == child
	})
	board()
}
