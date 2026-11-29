package codedesktop_test

import (
	"context"
	"database/sql"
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
	"github.com/sailry/sailry-harness/sdk/desktop/view"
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

// Hold the worker's reply until the board has rendered the independent task.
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
	if err := sdktest.Inspect(owner).Store().Node.Write(t.Context(), func(db *sql.Conn) error {
		body, err := json.Marshal(defaults)
		if err != nil {
			return err
		}
		_, err = db.ExecContext(t.Context(), "INSERT INTO defaults(singleton,revision,config) VALUES(1,1,?1) ON CONFLICT(singleton) DO UPDATE SET config=excluded.config", body)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1760, 910)
	project := w.CreateProject("Release project", t.TempDir())
	roleID, teamID := protocol.NewRoleID(), protocol.NewRoleID().String()
	// The Bot lead dispatches the task to the Release team, which owns the card.
	parentModel.Reset(nodetest.Step{ID: "assign", Tool: "dispatch_project_task", Arguments: nodetest.Arguments(map[string]any{
		"project": project.ID, "title": title, "message": childTask,
		"team": map[string]any{"id": teamID, "revision": 1},
	})}, nodetest.Step{}, nodetest.Step{})
	provider := protocol.DefaultConversationProvider()
	provider.ID, provider.Name, provider.Enabled = protocol.NewProviderID(), "Assignment fixture", true
	provider.Api, provider.Authentication, provider.Endpoint = protocol.ConversationModelApiChatCompletions, protocol.AuthenticationApiKey, "http://127.0.0.1:9/v1"
	model := protocol.DefaultConversationModel()
	model.ID, model.Context, model.Output, model.Tools = "fixture", 32000, 8000, true
	provider.DefaultModel, provider.Models = model.ID, []protocol.ConversationModel{model}
	secret := protocol.NewSecret("fixture-key")
	w.Do(protocol.Command{Kind: "save_provider", Data: protocol.CommandSaveProviderPayload{Provider: provider, Secret: &secret}})
	w.Do(nodetest.DecodeCommand(t, "put_role", json.RawMessage(`{"expected_revision":0,"role":{"id":"`+roleID.String()+`","key":"reviewer","name":"Release reviewer","revision":0,"description":"","read_only":true,"skills":[],"instructions":""}}`)))
	w.Do(nodetest.DecodeCommand(t, "put_team", json.RawMessage(`{"expected_revision":0,"team":{"id":"`+teamID+`","key":"release","name":"Release team","revision":0,"description":"","instructions":"Delegate checklist reviews to the reviewer.","members":["`+roleID.String()+`"]}}`)))
	callDesktopBoard[workitems.Charter](t, w, "charter_save", project.ID, map[string]any{
		"project": project.ID, "expected_revision": 0, "lead": workitems.LeadBot,
		"goal": "Verify release checklist.", "autonomy": workitems.AutonomyPropose,
	})

	selectRecipient := func() { t.Helper(); w.Click(awaitAssistantButton(w, project.Name, true)) }
	w.App.Navigate(assistant.PageID)
	selectRecipient()
	w.Click(awaitAssistantWorkspaceComposer(w, true, project.Name))
	w.Tester.Type(message)
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))

	var parent, child protocol.SessionID
	approved := false
	w.Await("the Bot lead did not dispatch an independent project task", func() bool {
		sessions := w.Controller.Snapshot().Sessions
		for _, s := range sessions {
			if a := s.Association; a != nil && a.Namespace == "sailry-code" && a.Kind == view.ProjectLeadAssociationKind && a.ID == "project:"+project.ID.String() && s.Project == nil && s.Roles.Execution == protocol.ConversationExecutionModel && s.Roles.Team == nil {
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
			if approved && s.Delegation == nil && s.Project != nil && *s.Project == project.ID && s.ProjectTask != nil && s.ProjectTask.Source == parent {
				child = s.ID
				return true
			}
		}
		return false
	})
	// The board stays mounted and imports the stable work receipt while the
	// dispatched turn is still running, without closing the issuing chat.
	store := workitems.NewStore(profile)
	var card workitems.Item
	wantOwner := "team:" + teamID
	w.Await("the admitted child did not produce one running team-owned card", func() bool {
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
		if started.Status != workitems.InProgress || started.Owner != wantOwner || started.ExecutionState != workitems.ExecutionStarted || started.Delivery != "" {
			t.Fatalf("dispatch did not start work owned by the source team: %+v", started)
		}
		card = started
		return true
	})
	closeAssistantRecipientDetails(w)
	awaitAssistantCardInLane(w, card, "In progress")
	assertCard := func() {
		t.Helper()
		items, err := store.List()
		if err != nil || len(items) != 1 || items[0] != card {
			t.Fatalf("want original running team-owned card %+v, got %+v (%v)", card, items, err)
		}
	}
	board := func() {
		t.Helper()
		w.Click(awaitAssistantButton(w, "Board", true))
		awaitAssistantBoardOnly(w)
		w.Await("the assigned card did not appear on the board", func() bool {
			main, _ := assistantColumns(w)
			return assistantBoardVisible(w, main) && assistantColumnText(w, main, card.Title)
		})
		assertCard()
	}
	awaitAssistantCardInLane(w, card, "In progress")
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
	w.Await("the card did not keep its task description ahead of the final reply", func() bool {
		main, _ := assistantColumns(w)
		brief, shown := assistantTextBounds(w, main, childTask)
		title, hasTitle := assistantTextBounds(w, main, card.Title)
		return shown && hasTitle && brief.Y >= title.Y &&
			assistantColumnText(w, main, "Release team") && !assistantColumnText(w, main, childReply)
	})
	awaitAssistantCardInLane(w, card, "In progress")
	assertCard() // An ordinary final answer must not submit the task for review.

	w.App.Navigate(native.ConversationPage)
	w.Tester.Frame()
	w.App.Navigate(assistant.PageID)
	selectRecipient()
	awaitDiscussion := func() {
		t.Helper()
		w.Await("the issuing discussion and its project-task link did not reopen", func() bool {
			main, details := assistantColumns(w)
			field, mounted := assistantComposer(w, main)
			log, shown := assistantColumnControl(w, main, ui.RoleLog, "")
			_, observed := w.Controller.Conversation(parent)
			return !assistantBoardVisible(w, main) && details.W > 0 && mounted && !field.ReadOnly && !field.Disabled && shown && observed &&
				assistantColumnText(w, log.Bounds, message) && !assistantColumnText(w, log.Bounds, childReply)
		})
	}
	awaitDiscussion()
	const parentDraft = "Keep the lead's follow-up draft."
	const executionDraft = "Keep the reviewer's working draft."
	w.Click(awaitAssistantWorkspaceComposer(w, false, project.Name))
	w.Tester.Type(parentDraft)
	awaitAssistantRecipientDraft(w, parentDraft)
	// The lead's chat has no activity menu: the execution opens from its
	// board card below, and the inspector lists it among related tasks.
	for _, keyboard := range []bool{false, true} {
		board()
		assertAssistantBoardWithoutSelection(w)
		if keyboard {
			activateAssistantCardWithKeyboard(w, card)
		} else {
			w.Click(awaitAssistantItemAction(w, card, card.Title, false))
		}
		openAssistantTaskConversation(w, card)
		awaitAssistantTask(w, card, child, childTask, childReply)
		pane := func() ui.Rect { return assistantTaskConversationPane(w) }
		field := awaitAssistantTaskControl(w, pane, ui.RoleTextField, support.Label("composer"))
		if !keyboard {
			if field.Value != "" {
				t.Fatalf("the execution inherited the source's draft: %q", field.Value)
			}
			w.Click(field)
			w.Tester.Type(executionDraft)
		}
		awaitAssistantDraft(w, executionDraft, true)
		if assistantColumnText(w, pane(), message) {
			t.Fatal("the execution transcript showed the issuing discussion")
		}
		// The right-hand rows replace the left column in place, without
		// sending to the source or replacing the board with chat.
		execution := assistantTaskSessionAction(card)
		w.Click(awaitAssistantTaskConversationChoice(w, assistantTaskSourceAction, false))
		awaitAssistantTaskTranscript(w, card, parent, assistantTaskSourceAction, message)
		if assistantColumnText(w, pane(), childReply) {
			t.Fatal("the read-only source showed the execution transcript")
		}
		w.Click(awaitAssistantTaskConversationChoice(w, execution, false))
		awaitAssistantTask(w, card, child, childTask, childReply)
		awaitAssistantDraft(w, executionDraft, true)
		if assistantColumnText(w, pane(), message) {
			t.Fatal("switching back to execution left the source transcript mounted")
		}
		backToAssistantTaskDetails(w, card)
		if row := awaitAssistantTaskConversationChoice(w, execution, false); !row.Focused {
			t.Fatal("Back did not return focus to the execution row")
		}
		w.Click(awaitAssistantTaskConversationChoice(w, assistantTaskSourceAction, false))
		awaitAssistantTaskTranscript(w, card, parent, assistantTaskSourceAction, message)
		// The active row also returns the task details to the left column.
		w.Click(awaitAssistantTaskConversationChoice(w, assistantTaskSourceAction, true))
		awaitAssistantTaskDetails(w, card)
		dismissAssistantTask(w, card)
		awaitAssistantBoardOnly(w)
		assertCard()
		selectRecipient()
		awaitDiscussion()
		awaitAssistantRecipientDraft(w, parentDraft)
		awaitAssistantWorkspaceComposer(w, false, project.Name)
	}
	if log, watched := w.Controller.Conversation(parent); !watched || len(log.Snapshot.Page.Children) != 0 {
		t.Fatal("the independent project task was listed as a discussion subagent")
	}
	board()
	assertCard()
	awaitMove := func(stage string, status workitems.Status) {
		t.Helper()
		w.Await("moving to "+stage+" did not preserve owner and execution", func() bool {
			items, err := store.List()
			if err != nil || len(items) != 1 || items[0].UpdatedAt < card.UpdatedAt {
				return false
			}
			expected := card
			expected.Status, expected.Revision = status, card.Revision+1
			expected.UpdatedAt = items[0].UpdatedAt
			if items[0] != expected {
				return false
			}
			card = items[0]
			return true
		})
		awaitAssistantCardInLane(w, card, stage)
	}
	// Moving a team-owned card is a board transition, not another dispatch.
	dragAssistantCard(w, card, "In review", assistantDragRelease)
	awaitMove("In review", workitems.InReview)
	if _, details := assistantColumns(w); assistantShowsConversation(w, details) || assistantColumnText(w, details, childReply) || assistantColumnText(w, details, message) {
		t.Fatal("dropping the assigned card opened a conversation in details")
	}
	// Alt+Left moves one stage back, keeping focus on the same card.
	focusAssistantCard(w, card)
	moveLeft := func(stage string, status workitems.Status) {
		t.Helper()
		w.Tester.Key(ui.Alt, ui.KeyLeft)
		awaitMove(stage, status)
		w.Await("the moved card lost the keyboard focus or is not yet movable", func() bool {
			entry, movable := assistantMovableCard(w, card)
			return movable && entry.Focused
		})
	}
	moveLeft("In progress", workitems.InProgress)
	moveLeft("To do", workitems.Todo)
	moved, err := store.List()
	if err != nil || len(moved) != 1 {
		t.Fatal(err)
	}
	w.Tester.Key(ui.Alt, ui.KeyLeft)
	settleAssistantBoard(w)
	if items, err := store.List(); err != nil || len(items) != 1 || items[0] != moved[0] {
		t.Fatalf("Alt+Left at the first stage changed the card: %+v, %v", items, err)
	}
	awaitAssistantCardInLane(w, card, "To do")
	if state := nodetest.Snapshot(t, owner); len(state.Sessions) != 2 || len(state.Turns) != 0 || len(parentModel.Requests()) != 2 || len(childModel.Requests()) != 1 {
		t.Fatalf("task selection or moving the card changed Node history: %d sessions, %d active turns, %d parent calls, %d child calls", len(state.Sessions), len(state.Turns), len(parentModel.Requests()), len(childModel.Requests()))
	}
}

// focusAssistantCard tabs to the card's title target.
func focusAssistantCard(w *support.Window, item workitems.Item) {
	w.T.Helper()
	_ = awaitAssistantItemAction(w, item, item.Title, false)
	for range len(w.Tester.AccessAll()) + 1 {
		if entry, ok := assistantItemAction(w, item, item.Title, false); ok && entry.Focused {
			return
		}
		w.Tester.Key(0, ui.KeyTab)
		w.Tester.Frame()
	}
	w.T.Fatalf("Tab did not reach the board card %s", assistantItemNumber(item))
}

func activateAssistantCardWithKeyboard(w *support.Window, item workitems.Item) {
	w.T.Helper()
	focusAssistantCard(w, item)
	w.Tester.Key(0, ui.KeyEnter)
}
