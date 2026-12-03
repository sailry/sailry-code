package codedesktop_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"charm.land/fantasy"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestAssistantOrdinaryProjectMentionUsesSelectedTeamMember(t *testing.T) {
	exerciseAssistantProjectMention(t, nil)
}

func exerciseAssistantProjectMention(t *testing.T, capturePicker func(*support.Window, func() bool)) {
	t.Helper()
	const (
		team, outsideTeam       = "Release team", "Release operations team"
		member, outsideMember   = "Release reviewer", "Release operator"
		query, task             = "@Release", "Verify the rollback checklist."
		parentReply, childReply = "I received the review.", "The rollback instructions are complete."
	)
	parentModel := &assignmentTextScript{Script: nodetest.NewScript(nodetest.Step{}), reply: parentReply}
	childModel := &assignmentTextScript{Script: nodetest.NewScript(nodetest.Step{}), reply: childReply}
	var parentID atomic.Pointer[protocol.SessionID]
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, nil, node.Options{Assembly: codehost.Assembly(), Model: func(_ context.Context, b sdktest.Binding) (fantasy.LanguageModel, error) {
		if parent := parentID.Load(); parent != nil && b.Session == *parent {
			return parentModel, nil
		}
		return childModel, nil
	}})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	if capturePicker != nil {
		w.Tester.SetScale(1)
	}
	project := w.CreateProject("Release project", t.TempDir())
	parent := w.OpenProjectSession(project.ID)
	parentID.Store(&parent.ID)
	fixtureModel := map[string]any{"provider": parent.Config.Provider, "model": parent.Config.Model}
	putTeam := func(teamName, roleName, key string) (nativeprotocol.TeamID, protocol.RoleID) {
		role, id := protocol.NewRoleID(), nativeprotocol.TeamID(protocol.NewRoleID())
		w.Do(nodetest.DecodeCommand(t, "put_role", map[string]any{"expected_revision": 0, "role": map[string]any{
			"id": role, "key": key + "-role", "name": roleName, "revision": 0, "description": "", "read_only": true, "skills": []string{}, "instructions": "",
			"model": fixtureModel,
		}}))
		w.Do(nodetest.DecodeCommand(t, "put_team", map[string]any{"expected_revision": 0, "team": map[string]any{
			"id": id, "key": key, "name": teamName, "revision": 0, "description": "", "instructions": "", "members": []protocol.RoleID{role},
			"model": fixtureModel,
		}}))
		return id, role
	}
	teamID, roleID := putTeam(team, member, "release")
	outsideID, _ := putTeam(outsideTeam, outsideMember, "operations")
	w.Await("the local team catalog was not ready", func() bool {
		teams := w.Controller.Snapshot().Teams
		ready := 0
		for _, profile := range teams {
			if profile.ID == teamID || profile.ID == outsideID {
				ready++
			}
		}
		return ready == 2
	})
	modelControl := func(teamName string) (ui.AccessInfo, bool) {
		main, _ := assistantColumns(w)
		prefix := support.Label("composer_model_settings") + ": "
		if teamName != "" {
			prefix += teamName + " · "
		}
		for _, button := range w.Tester.AccessAll() {
			if button.Role == ui.RoleButton && strings.HasPrefix(button.Name, prefix) && !button.Offscreen && !button.Disabled && inAssistantColumn(main, button.Bounds) {
				return button, true
			}
		}
		return ui.AccessInfo{}, false
	}
	var settings, teamMenu ui.AccessInfo
	w.Await("the ordinary composer did not offer model settings", func() bool {
		var ok bool
		settings, ok = modelControl("")
		return ok && w.App.Sidebar.Selected == parent.ID.String() && w.App.FocusedConversation() == parent.ID.String()
	})
	w.Tester.Key(ui.Cmd|ui.Shift, ui.KeyM)
	// The card's team name opens the picker on its Groups.
	w.Await("model settings did not expose the execution selector", func() bool {
		if entry, found := assistantColumnControl(w, w.Bounds(), ui.RoleButton, support.Label("team_default")); found && !entry.Disabled {
			teamMenu = entry
			return true
		}
		return false
	})
	w.Click(teamMenu)
	w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleOption, team))
	var before protocol.Session
	var role protocol.RoleReference
	parentSelected := func() bool {
		return w.App.Page == native.ConversationPage && w.App.Sidebar.Selected == parent.ID.String() && w.App.FocusedConversation() == parent.ID.String()
	}
	w.Await("the ordinary project session did not capture the selected team roster", func() bool {
		var selected bool
		settings, selected = modelControl(team)
		memberBtn, shown := assistantColumnControl(w, w.Bounds(), ui.RoleButton, member)
		if !selected || !shown || memberBtn.Disabled {
			return false
		}
		for _, session := range w.Controller.Snapshot().Sessions {
			roster := session.Roles
			if session.ID == parent.ID && roster.Team != nil && roster.Team.ID == teamID && roster.Team.Revision > 0 && len(roster.Profiles) == 1 && roster.Profiles[0].ID == roleID {
				before = session
				role = protocol.RoleReference{ID: roleID, Revision: roster.Profiles[0].Revision}
				return parentSelected() && role.Revision > 0
			}
		}
		return false
	})
	if settings.Expanded {
		w.Click(settings)
	}
	var editor ui.AccessInfo
	w.Await("model settings did not close onto the ordinary composer", func() bool {
		trigger, selected := modelControl(team)
		main, _ := assistantColumns(w)
		field, writable := assistantComposer(w, main)
		editor = field
		return selected && !trigger.Expanded && writable && !field.Disabled && !field.ReadOnly
	})
	w.Click(editor)
	w.Tester.Type(query)
	awaitAssistantDraft(w, query)
	var suggestion ui.AccessInfo
	pickerReady := func() bool {
		main, _ := assistantColumns(w)
		list, shown := assistantColumnControl(w, main, ui.RoleList, support.Label("reference_title"))
		entry, found := assistantColumnControl(w, list.Bounds, ui.RoleOption, member)
		suggestion = entry
		if !shown || !found || entry.Disabled {
			return false
		}
		// Every excluded name matches the query. The ordinary project composer
		// still offers its team's role, but no team or assistant project chip.
		for _, name := range []string{outsideMember, team, outsideTeam, project.Name} {
			if _, leaked := assistantColumnControl(w, list.Bounds, ui.RoleOption, name); leaked {
				t.Fatalf("ordinary @ search also offered %q", name)
			}
		}
		return true
	}
	w.Await("@Release did not offer the member of the ordinary session's selected team", pickerReady)
	if capturePicker != nil {
		capturePicker(w, pickerReady)
	}
	state := w.Controller.Snapshot()
	if len(state.Sessions) != 1 || state.Sessions[0].ID != before.ID || !reflect.DeepEqual(state.Sessions[0].Roles, before.Roles) {
		t.Fatal("searching for the role did not preserve the selected session and team")
	}
	before = state.Sessions[0]
	w.Click(suggestion)
	awaitAssistantDraft(w, "@"+member+" ")
	state = w.Controller.Snapshot()
	if !parentSelected() || len(state.Sessions) != 1 || len(state.Turns) != 0 || len(parentModel.Requests()) != 0 || len(childModel.Requests()) != 0 {
		t.Fatalf("selecting the role changed navigation or scheduled work: selected %q; %d sessions, %d turns, %d lead calls, %d child calls",
			w.App.Sidebar.Selected, len(state.Sessions), len(state.Turns), len(parentModel.Requests()), len(childModel.Requests()))
	}
	if after := state.Sessions[0]; after.ID != before.ID || after.Revision != before.Revision || !reflect.DeepEqual(after.Roles, before.Roles) {
		t.Fatalf("selecting the role changed the saved session: revision %d -> %d, same team=%t, same config=%t",
			before.Revision, after.Revision, reflect.DeepEqual(after.Roles, before.Roles), reflect.DeepEqual(after.Config, before.Config))
	}
	if _, selected := modelControl(team); !selected {
		t.Fatal("selecting the role replaced the team's model control")
	}

	w.Tester.Type(task)
	w.Click(awaitAssistantButton(w, support.Label("send"), false))
	var child protocol.SessionID
	var turn, delegatedTurn protocol.TurnID
	w.Await("the selected member did not reply as a real child of the same project session", func() bool {
		state := w.Controller.Snapshot()
		if len(state.Sessions) != 2 || len(state.Turns) != 0 || len(parentModel.Requests()) != 1 || len(childModel.Requests()) != 1 || !parentSelected() {
			return false
		}
		if _, selected := modelControl(team); !selected {
			return false
		}
		for _, session := range state.Sessions {
			if session.Project == nil || *session.Project != project.ID || session.Activity.Run == nil || session.Activity.Run.Status != protocol.ConversationStatusCompleted {
				return false
			}
			if session.ID == parent.ID {
				if !reflect.DeepEqual(session.Roles, before.Roles) || session.Association != nil {
					t.Fatal("sending the reference changed the ordinary session's execution team or kind")
				}
				turn = session.Activity.Run.Turn
			} else if session.Delegation != nil && *session.Delegation != nil {
				if d := *session.Delegation; d.Session == parent.ID && d.Role != nil && *d.Role == roleID {
					child, delegatedTurn = session.ID, d.Turn
				}
			}
		}
		log, watched := w.Controller.Conversation(parent.ID)
		main, _ := assistantColumns(w)
		return turn != (protocol.TurnID{}) && delegatedTurn == turn && child != (protocol.SessionID{}) && watched && len(log.Snapshot.Page.Children) == 1 &&
			log.Snapshot.Page.Children[0].Run.Session == child && assistantColumnText(w, main, parentReply)
	})

	history, err := w.Controller.ReadConversation(w.Ctx, parent.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	var refs int
	for _, entry := range history.Page.Entries {
		if entry.Author != "user" || entry.Turn != turn {
			continue
		}
		for _, part := range entry.Parts {
			if part.Kind != "reference" {
				continue
			}
			refs++
			ref, ok := nodetest.Payload[nativeprotocol.ConversationReference](part.Data)
			captured, typed := nodetest.Payload[protocol.RoleReference](ref.Target.Data)
			if !ok || !typed || ref.Label != member || ref.Target.Kind != "agent" || captured != role {
				t.Fatalf("expected the selected role capture %+v, got %+v", role, ref)
			}
		}
	}
	if refs != 1 {
		t.Fatalf("the ordinary user message saved %d references, want one", refs)
	}
	history, err = w.Controller.ReadConversation(w.Ctx, child, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range history.Page.Entries {
		if entry.Author == "assistant" {
			for _, part := range entry.Parts {
				if text, ok := nodetest.Payload[string](part.Data); part.Kind == "text" && ok && text == childReply {
					return
				}
			}
		}
	}
	t.Fatal("the delegated member's distinct reply was missing from the child transcript")
}
