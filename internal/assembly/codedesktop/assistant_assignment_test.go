package codedesktop_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"

	"charm.land/fantasy"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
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

// Hold the worker's reply until the Contact Card has rendered the independent task.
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

func TestAssistantTeamProjectDispatchCreatesOneBoardCard(t *testing.T) {
	const message = "Ask the reviewer to check the release checklist."
	const title = "Check release checklist"
	const childTask = "Find checklist omissions."
	parentModel := nodetest.NewScript()
	release := make(chan struct{})
	finishChild := sync.OnceFunc(func() { close(release) })
	defer finishChild()
	const childReply = "Rollback steps are missing."
	// Leave a spare reply so a resumed turn records an unexpected model call
	// instead of failing before the script records it.
	childModel := &assignmentChildModel{assignmentTextScript: &assignmentTextScript{Script: nodetest.NewScript(nodetest.Step{}, nodetest.Step{}), reply: childReply}, release: release}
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
	// A Bot lead runs on the Node's default model, which dispatched work inherits.
	defaults := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionAsk)
	nodetest.SeedDefaults(t, owner, defaults)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1760, 910)
	project := w.CreateProject("Release project", t.TempDir())
	roleID, teamID := protocol.NewRoleID(), protocol.NewRoleID().String()
	// Sailry dispatches the task to the Release team, which owns the card.
	parentModel.Reset(nodetest.Step{ID: "assign", Tool: "dispatch_project_task", Arguments: nodetest.Arguments(map[string]any{
		"project": project.ID, "title": title, "message": childTask,
		"role": map[string]any{"id": roleID.String(), "revision": 1},
	})}, nodetest.Step{}, nodetest.Step{})
	provider := protocol.DefaultConversationProvider()
	provider.ID, provider.Name, provider.Enabled = protocol.NewProviderID(), "Assignment fixture", true
	provider.Api, provider.Authentication, provider.Endpoint = protocol.ConversationModelApiChatCompletions, protocol.AuthenticationApiKey, "http://127.0.0.1:9/v1"
	model := protocol.DefaultConversationModel()
	model.ID, model.Context, model.Output, model.Tools = "fixture", 32000, 8000, true
	provider.DefaultModel, provider.Models = model.ID, []protocol.ConversationModel{model}
	secret := protocol.NewSecret("fixture-key")
	w.Do(protocol.Command{Kind: "save_provider", Data: protocol.CommandSaveProviderPayload{Provider: provider, Secret: &secret}})
	w.Do(nodetest.DecodeCommand(t, "put_role", json.RawMessage(`{"expected_revision":0,"role":{"id":"`+roleID.String()+`","key":"reviewer","name":"Release reviewer","revision":0,"description":"","read_only":false,"skills":[],"instructions":"","model":{"provider":"`+provider.ID.String()+`","model":"`+model.ID+`"}}}`)))
	w.Do(nodetest.DecodeCommand(t, "put_team", json.RawMessage(`{"expected_revision":0,"team":{"id":"`+teamID+`","key":"release","name":"Release team","revision":0,"description":"","instructions":"Delegate checklist reviews to the reviewer.","lead":"`+roleID.String()+`","members":["`+roleID.String()+`"],"model":{"provider":"`+provider.ID.String()+`","model":"`+model.ID+`"}}}`)))
	callDesktopBoard[workitems.Charter](t, w, "charter_save", project.ID, map[string]any{
		"project": project.ID, "expected_revision": 0, "lead": workitems.LeadBot,
		"goal": "Verify release checklist.", "autonomy": workitems.AutonomyPropose,
	})

	openAssistantSidebar(w, "Release team")
	w.Click(awaitAssistantWorkspaceComposer(w, true, project.Name))
	w.Tester.Type(message)
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))

	var parent, child protocol.SessionID
	approved := false
	w.Await("Group chat did not dispatch an independent project task", func() bool {
		sessions := w.Controller.Snapshot().Sessions
		for _, s := range sessions {
			if a := s.Association; a != nil && a.Namespace == "sailry-code" && a.Kind == workitems.SquadDeskAssociation && a.ID == teamID && s.Project == nil {
				parent = s.ID
			}
		}
		if !approved && parent != (protocol.SessionID{}) {
			if history, ok := w.Controller.Conversation(parent); ok {
				for _, approval := range history.Snapshot.Page.Approvals {
					if approval.State == protocol.ConversationApprovalStatePending {
						approved = true
						w.Do(protocol.Command{Kind: "resolve_approval", Data: protocol.CommandResolveApprovalPayload{Session: parent, Approval: approval.ID, Decision: protocol.ConversationDecision{Kind: "approve"}}})
						break
					}
				}
			}
		}
		for _, s := range sessions {
			if s.Delegation == nil && s.Project != nil && *s.Project == project.ID && s.ProjectTask != nil && s.ProjectTask.Source == parent {
				child = s.ID
				return true
			}
		}
		return false
	})
	// The Node projects the stable receipt while the dispatched turn is still
	// running and the issuing chat stays open.
	store := workitems.NewStore(profile)
	var card workitems.Item
	wantOwner := "role:" + roleID.String()
	wantGroup := "team:" + teamID
	w.Await("the admitted child did not produce one running group-sourced card", func() bool {
		items, err := store.List()
		if err != nil {
			t.Fatal(err)
		}
		if len(items) == 0 {
			return false
		}
		if len(items) != 1 || items[0].Title != title || items[0].Assignment != child || items[0].Session != parent ||
			items[0].Node != owner.ID() || items[0].Project != project.ID {
			t.Fatalf("wrong assigned card for parent %s and child %s: %+v", parent, child, items)
		}
		started := items[0]
		if started.WorkID == (protocol.RequestID{}) || started.WorkRevision < 2 {
			return false // The queued receipt may be imported before the queue claims the turn.
		}
		if started.Status != workitems.InProgress || started.Owner != wantOwner || started.SourceGroup != wantGroup || started.ExecutionState != workitems.ExecutionStarted || started.Delivery != "" {
			t.Fatalf("dispatch did not start work owned by the group member: %+v", started)
		}
		card = started
		return true
	})
	// The group sees one card throughout dispatch, delivery and owner review.
	w.Await("the assigned card did not appear in the contact card", func() bool {
		return w.Tester.HasText(card.Title)
	})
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
	w.Await("the worker's final reply did not reach its original card for review", func() bool {
		items, err := store.List()
		if err != nil || len(items) != 1 || items[0].ID != card.ID {
			t.Fatalf("delivery changed the card identity: %+v (%v)", items, err)
		}
		delivered := items[0]
		// The owner's pre-review can already have accepted this delivery before
		// the desktop reads the card, when the report requires no owner action.
		reviewed := delivered.Status == workitems.Done && delivered.PreReviewStatus == workitems.PreReviewPassed && delivered.OwnerAsk == ""
		return (delivered.Status == workitems.InReview || reviewed) && delivered.Delivery == childReply &&
			delivered.Assignment == child && delivered.WorkDeliveryTurn == card.WorkTurn && delivered.WorkRevision > card.WorkRevision
	})
}
