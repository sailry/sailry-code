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

// assignmentTextScript keeps the real tool-call stream and supplies a distinct
// final answer so a parent preview cannot pass for the child's work.
type assignmentTextScript struct {
	*nodetest.Script
	reply string
}

func (m *assignmentTextScript) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	stream, err := m.Script.Stream(ctx, call)
	if err != nil {
		return nil, err
	}
	return func(yield func(fantasy.StreamPart) bool) {
		for part := range stream {
			if part.Type == fantasy.StreamPartTypeTextDelta {
				part.Delta = m.reply
			}
			if !yield(part) {
				return
			}
		}
	}, nil
}

// Hold the child's reply until the board has rendered the admitted assignment.
// The parent waits for this foreground child before it can finish its own turn.
type assignmentChildModel struct {
	*assignmentTextScript
	release <-chan struct{}
}

func (m *assignmentChildModel) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-m.release:
		return m.assignmentTextScript.Stream(ctx, call)
	}
}

func TestAssistantTeamAssignmentCreatesOneBoardCard(t *testing.T) {
	const message = "Ask the reviewer to check the release checklist."
	const title = "Check release checklist"
	const childTask = "Find checklist omissions."
	parentModel := nodetest.NewScript(
		nodetest.Step{ID: "discover", Tool: "tool_search", Arguments: nodetest.Arguments(map[string]string{"query": "select:spawn_agent"})},
		nodetest.Step{ID: "assign", Tool: "call_tool", Arguments: nodetest.Arguments(map[string]any{
			"name": "spawn_agent", "arguments": map[string]any{"role": "reviewer", "title": title, "task": childTask, "overlap": false},
		})},
		nodetest.Step{},
	)
	release := make(chan struct{})
	finishChild := sync.OnceFunc(func() { close(release) })
	defer finishChild()
	const childReply = "Rollback steps are missing."
	childModel := &assignmentChildModel{assignmentTextScript: &assignmentTextScript{Script: nodetest.NewScript(nodetest.Step{}), reply: childReply}, release: release}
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
	chooseAssistantConversationProject(w, assistantUnscopedChat, project.Name)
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
			main, _ := assistantColumns(w)
			return assistantBoardVisible(w, main) && assistantColumnText(w, main, card.Title)
		})
		assertCard()
	}
	w.App.RevealDetails()
	board()
	assertAssistantBoardWithoutSelection(w)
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
	w.Await("the board did not show the reviewer's reply", func() bool {
		main, _ := assistantColumns(w)
		b, ok := w.Tester.Find(childReply)
		title, hasTitle := w.Tester.Find(card.Title)
		return ok && hasTitle && b.Y >= title.Y && inAssistantColumn(main, b) && inAssistantColumn(main, title)
	})
	assertCard()

	w.App.Navigate(native.ConversationPage)
	w.Tester.Frame()
	w.App.Navigate(assistant.PageID)
	click("Release team")
	awaitAssistantLinkedConversation(w, card, message)
	const parentDraft = "Keep the team's follow-up draft."
	w.Click(control(ui.RoleTextField, support.Label("composer")))
	w.Tester.Type(parentDraft)
	awaitAssistantDraft(w, parentDraft, false)
	for _, keyboard := range []bool{false, true} {
		board()
		assertAssistantBoardWithoutSelection(w)
		if keyboard {
			activateAssistantCardWithKeyboard(w, card)
		} else {
			w.Click(awaitAssistantItemAction(w, card, card.Title, false))
		}
		awaitAssistantTask(w, card, child, childTask, childReply)
		_, details := assistantColumns(w)
		if assistantColumnText(w, details, message) {
			t.Fatal("the assigned task showed the parent transcript in details")
		}
		assertCard()
		click("Release team")
		awaitAssistantLinkedConversation(w, card, message)
		awaitAssistantDraft(w, parentDraft, false)
		w.Await("opening the child changed the team's selected project or hid its picker", func() bool {
			_, shown := assistantConversationProjectPicker(w, project.Name)
			return shown
		})
	}
	w.Await("the parent history did not show the assigned child", func() bool {
		log, watched := w.Controller.Conversation(parent)
		return watched && len(log.Snapshot.Page.Children) == 1 && log.Snapshot.Page.Children[0].Run.Session == child
	})
	board()
	chooseAssistantStage(w, card, "In progress")
	w.Await("moving the assigned card did not preserve its child and parent", func() bool {
		items, err := store.List()
		return err == nil && len(items) == 1 && items[0].ID == card.ID && items[0].Status == workitems.InProgress &&
			items[0].Assignment == child && items[0].Session == parent
	})
	if state := w.Controller.Snapshot(); len(state.Sessions) != 2 || len(state.Turns) != 0 || len(parentModel.Requests()) != 3 || len(childModel.Requests()) != 1 {
		t.Fatalf("task selection changed Node history: %d sessions, %d active turns, %d parent calls, %d child calls", len(state.Sessions), len(state.Turns), len(parentModel.Requests()), len(childModel.Requests()))
	}
}

func activateAssistantCardWithKeyboard(w *support.Window, item workitems.Item) {
	w.T.Helper()
	_ = awaitAssistantItemAction(w, item, item.Title, false)
	for range len(w.Tester.AccessAll()) + 1 {
		w.Tester.Key(0, ui.KeyTab)
		w.Tester.Frame()
		if entry, ok := assistantItemAction(w, item, item.Title, false); ok && entry.Focused {
			w.Tester.Key(0, ui.KeyEnter)
			return
		}
	}
	w.T.Fatalf("Tab did not reach the board card %s", assistantItemNumber(item))
}
