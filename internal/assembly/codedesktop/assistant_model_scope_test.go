package codedesktop_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"charm.land/fantasy"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestAssistantModelControlsStayWithinRecipient(t *testing.T) {
	t.Run("fixed_role_first_private_turn", func(t *testing.T) {
		testAssistantModelScope(t, false)
	})
	t.Run("fixed_team_ordinary_spawn", func(t *testing.T) {
		testAssistantModelScope(t, true)
	})
}

func testAssistantModelScope(t *testing.T, ordinarySpawn bool) {
	const roleName, roleKey = "Scope reviewer", "scope-reviewer"
	const teamName, otherTeam = "Scope team", "Other team"
	const leadName, alternativeName = "Fixture lead model", "Fixture alternate model"
	rootModel := nodetest.NewScript(nodetest.Step{})
	if ordinarySpawn {
		rootModel.Reset(
			nodetest.Step{ID: "discover", Tool: "tool_search", Arguments: nodetest.Arguments(map[string]string{"query": "select:spawn_agent"})},
			nodetest.Step{ID: "spawn", Tool: "call_tool", Arguments: nodetest.Arguments(map[string]any{
				"name": "spawn_agent", "arguments": map[string]any{
					"role": roleKey, "title": "Review scope", "task": "Check the release checklist.", "overlap": false,
				},
			})},
			nodetest.Step{},
		)
	}
	childModel := nodetest.NewScript(nodetest.Step{})
	var firstBinding sync.Once
	var rootID protocol.SessionID
	var bindings sync.Map
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, nil, node.Options{Assembly: codehost.Assembly(), Model: func(_ context.Context, b sdktest.Binding) (fantasy.LanguageModel, error) {
		firstBinding.Do(func() { rootID = b.Session })
		bindings.LoadOrStore(b.Session, b.Config)
		if b.Session == rootID {
			return rootModel, nil
		}
		return childModel, nil
	}})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))

	provider := protocol.DefaultConversationProvider()
	provider.ID, provider.Name, provider.Enabled = protocol.NewProviderID(), "Model scope fixture", true
	provider.Api, provider.Authentication, provider.Endpoint = "responses", protocol.AuthenticationApiKey, "http://127.0.0.1:9/v1"
	lead := protocol.DefaultConversationModel()
	lead.ID, lead.DisplayName, lead.Context, lead.Output = "fixture-lead", new(leadName), 32000, 8000
	lead.Tools, lead.Reasoning, lead.CustomEfforts, lead.DefaultEffort.Kind = true, true, true, "low"
	high := lead.DefaultEffort
	high.Kind = "high"
	lead.Efforts = append(lead.Efforts, lead.DefaultEffort, high)
	alternative := lead
	alternative.ID, alternative.DisplayName = "fixture-alternate", new(alternativeName)
	if err := json.Unmarshal([]byte(`{"features":[{"id":"speed","options":[{"id":"fast"}]}]}`), &alternative.Capabilities); err != nil {
		t.Fatal(err)
	}
	global := lead
	global.ID, global.DisplayName = "fixture-default", new("Fixture default model")
	provider.DefaultModel, provider.Models = global.ID, []protocol.ConversationModel{global, lead, alternative}
	secret := protocol.NewSecret("fixture-key")
	w.Do(protocol.Command{Kind: "save_provider", Data: protocol.CommandSaveProviderPayload{Provider: provider, Secret: &secret}})
	mustJSON := func(value any) json.RawMessage {
		t.Helper()
		body, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	leadSelection := mustJSON(map[string]any{"provider": provider.ID, "model": lead.ID, "effort": lead.DefaultEffort})
	roleID, teamID := protocol.NewRoleID(), protocol.NewRoleID().String()
	w.Do(nodetest.DecodeCommand(t, "put_role", json.RawMessage(fmt.Sprintf(`{"expected_revision":0,"role":{"id":%q,"key":%q,"name":%q,"revision":0,"description":"","read_only":true,"skills":[],"instructions":"","model":%s}}`, roleID.String(), roleKey, roleName, leadSelection))))
	putTeam := func(id, key, name string) {
		t.Helper()
		w.Do(nodetest.DecodeCommand(t, "put_team", json.RawMessage(fmt.Sprintf(`{"expected_revision":0,"team":{"id":%q,"key":%q,"name":%q,"revision":0,"description":"","instructions":"","members":[%q],"model":%s}}`, id, key, name, roleID.String(), leadSelection))))
	}
	putTeam(teamID, "scope-team", teamName)
	putTeam(protocol.NewRoleID().String(), "other-team", otherTeam)

	project := w.CreateProject("Existing project", t.TempDir())
	config := protocol.DefaultSessionConfig()
	config.Provider, config.Model, config.Effort = provider.ID, global.ID, global.DefaultEffort
	config.Mode, config.Permission = protocol.WorkModeCode, protocol.PermissionFull
	if err := json.Unmarshal(mustJSON(map[string]any{
		"mode": config.Mode, "permission": config.Permission,
		"model": map[string]any{"source": owner.ID(), "provider": provider.ID, "model": global.ID, "effort": global.DefaultEffort, "features": config.Features},
	}), &w.Preferences.Data.Composer); err != nil {
		t.Fatal(err)
	}
	existing := support.Result[protocol.Session](t, w.Do(protocol.Command{
		Kind: "create_session", Data: protocol.CommandCreateSessionPayload{Project: &project.ID, Config: &config},
	}))
	w.Await("the existing session was not projected", func() bool {
		for _, s := range w.Controller.Snapshot().Sessions {
			if s.ID == existing.ID {
				existing = s
				return true
			}
		}
		return false
	})
	before := w.Controller.Snapshot()
	defaultComposer := string(mustJSON(w.Preferences.Data.Composer))

	var settingsLabel string
	find := func(role ui.Role, match func(string) bool, popup bool) (ui.AccessInfo, bool) {
		column := assistantDetails(w)
		if popup {
			settings, shown := assistantColumnControl(w, column, ui.RoleButton, settingsLabel)
			panel, open := assistantPopoverAbove(w, settings)
			if !shown || !open {
				return ui.AccessInfo{}, false
			}
			column = panel.Bounds
		}
		for _, entry := range w.Tester.AccessAll() {
			if entry.Role == role && match(entry.Name) && !entry.Offscreen && inAssistantColumn(column, entry.Bounds) {
				return entry, true
			}
		}
		return ui.AccessInfo{}, false
	}
	nameIs := func(name string) func(string) bool { return func(got string) bool { return got == name } }
	await := func(role ui.Role, name string, match func(string) bool, popup bool) ui.AccessInfo {
		t.Helper()
		var previous ui.AccessInfo
		w.Await("no enabled control "+name, func() bool {
			entry, ok := find(role, match, popup)
			stable := entry.Bounds == previous.Bounds
			previous = entry
			return ok && !entry.Disabled && stable
		})
		return previous
	}
	button := func(name string) ui.AccessInfo {
		t.Helper()
		return await(ui.RoleButton, name, nameIs(name), true)
	}
	open := func(recipient string) {
		t.Helper()
		w.Click(awaitAssistantButton(w, recipient, true))
		awaitAssistantWorkspaceComposer(w, true, project.Name)
		w.Await("the details header did not identify "+recipient, func() bool {
			return assistantColumnText(w, assistantRecipientHeader(w), recipient)
		})
		// The shell's details column uses the native composer's compact settings.
		prefix := support.Label("composer_settings") + " · "
		settings := await(ui.RoleButton, prefix, func(name string) bool { return strings.HasPrefix(name, prefix) }, false)
		settingsLabel = settings.Name
		w.Click(settings)
		button(leadName)
	}
	noButtons := func(names ...string) {
		t.Helper()
		for _, name := range names {
			if entry, ok := find(ui.RoleButton, nameIs(name), true); ok {
				t.Errorf("the fixed recipient's popup offers %s", support.String(entry))
			}
		}
	}
	selected := func(name string, want bool) {
		t.Helper()
		entry := button(name)
		if got := entry.Selected || entry.Checked; got != want {
			t.Fatalf("%q selected = %t, want %t", name, got, want)
		}
	}

	fastLabel := support.Label("composer_feature_fast")
	chooseAlternate := func() {
		t.Helper()
		w.Click(button(leadName))
		w.Click(button(alternativeName))
		w.Click(await(ui.RoleOption, "high", nameIs("high"), true))
		button(alternativeName)
		w.Click(button(fastLabel))
		selected(fastLabel, true)
	}
	send := func(text string) {
		t.Helper()
		w.Tester.Key(0, ui.KeyEscape)
		w.Click(awaitAssistantWorkspaceComposer(w, true, project.Name))
		w.Tester.Type(text)
		w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	}
	assertConfig := func(source string, id protocol.SessionID, c protocol.SessionConfig, model, effort, fast string) {
		t.Helper()
		if c.Provider != provider.ID || c.Model != model || c.Effort.Kind != effort || c.Features["speed"] != fast {
			t.Errorf("%s %s has model %q, effort %q, features %v on provider %s; want %q/%q/speed=%q on %s",
				source, id, c.Model, c.Effort.Kind, c.Features, c.Provider, model, effort, fast, provider.ID)
		}
	}
	assertBinding := func(id protocol.SessionID, model, effort, fast string) {
		t.Helper()
		bound, ok := bindings.Load(id)
		if !ok {
			t.Fatalf("no model binding for session %s", id)
		}
		assertConfig("first model binding", id, bound.(protocol.SessionConfig), model, effort, fast)
	}
	assertUnchanged := func(newSessions int) {
		t.Helper()
		after := w.Controller.Snapshot()
		if len(after.Sessions) != len(before.Sessions)+newSessions {
			t.Errorf("starting the conversation created %d sessions, want %d", len(after.Sessions)-len(before.Sessions), newSessions)
		}
		var unchanged bool
		for _, s := range after.Sessions {
			if s.ID == existing.ID {
				unchanged = reflect.DeepEqual(s, existing)
				break
			}
		}
		if !unchanged {
			t.Errorf("the existing session %s changed or disappeared", existing.ID)
		}
		for _, check := range []struct {
			name          string
			before, after any
		}{
			{"Node defaults", before.Defaults, after.Defaults},
			{"provider catalog", before.Providers, after.Providers},
			{"role catalog", before.Roles, after.Roles},
			{"team catalog", before.Teams, after.Teams},
			{"remembered Desktop defaults", defaultComposer, string(mustJSON(w.Preferences.Data.Composer))},
		} {
			if !reflect.DeepEqual(check.before, check.after) {
				t.Errorf("editing the reviewer changed the %s", check.name)
			}
		}
	}
	associated := func(s protocol.Session, recipient string) bool {
		a := s.Association
		return a != nil && a.Namespace == "sailry-code" && a.Kind == "assistant" && a.ID == recipient
	}
	completed := func(s protocol.Session) bool {
		return s.Activity.Run != nil && s.Activity.Run.Status == protocol.ConversationStatusCompleted
	}

	w.Tester.SetSize(1568, 910)
	w.App.Navigate(assistant.PageID)
	leadLabel := support.Label("composer_team_lead")
	if !ordinarySpawn {
		open(roleName)
		noButtons(leadLabel, roleName, teamName, otherTeam, support.Label("composer_execution_model"), support.Label("team_default"))
		chooseAlternate()
		send("Check the release checklist directly.")
		var direct protocol.Session
		w.Await("the fixed role's first private turn did not complete", func() bool {
			for _, s := range w.Controller.Snapshot().Sessions {
				if associated(s, "role:"+roleID.String()) && completed(s) {
					direct = s
					return true
				}
			}
			return false
		})
		if direct.Roles.Team != nil || direct.Project != nil || direct.Delegation != nil && *direct.Delegation != nil {
			t.Fatalf("the role conversation was not private: team=%v project=%v delegation=%v", direct.Roles.Team, direct.Project, direct.Delegation)
		}
		assertBinding(direct.ID, alternative.ID, "high", "fast")
		if got := len(rootModel.Requests()); got != 1 {
			t.Errorf("the fixed role made %d model requests, want one on its first turn", got)
		}
		assertUnchanged(1)
		return
	}

	open(teamName)
	noButtons(teamName, otherTeam, support.Label("composer_execution_model"), support.Label("team_default"))
	selected(leadLabel, true)
	selected(roleName, false)
	w.Click(button(roleName))
	selected(roleName, true)
	w.Click(button(leadLabel))
	selected(leadLabel, true)
	w.Click(button(roleName))
	chooseAlternate()
	selected(roleName, true)
	w.Click(button(leadLabel))
	button(leadName)
	w.Click(button(roleName))
	button(alternativeName)
	selected(fastLabel, true)

	send("Ask the scope reviewer to check the release checklist.")

	var parent, child protocol.Session
	w.Await("the fixed team and the reviewer created by ordinary spawn_agent did not complete", func() bool {
		sessions := w.Controller.Snapshot().Sessions
		for _, s := range sessions {
			if associated(s, "team:"+teamID) {
				parent = s
			}
		}
		for _, s := range sessions {
			if s.Delegation != nil {
				if d := *s.Delegation; d != nil && d.Session == parent.ID && d.Role != nil && *d.Role == roleID {
					child = s
				}
			}
		}
		return completed(parent) && completed(child)
	})
	if parent.Roles.Team == nil || parent.Roles.Team.ID.String() != teamID || parent.Project != nil {
		t.Fatalf("the parent escaped its workspace team: team=%+v project=%v", parent.Roles.Team, parent.Project)
	}
	if child.Project != nil {
		t.Fatalf("ordinary spawn_agent unexpectedly created a project session: %v", child.Project)
	}
	override, ok := parent.Roles.Models[roleID]
	if !ok || len(parent.Roles.Models) != 1 || override.Provider != provider.ID || override.Model != alternative.ID ||
		override.Effort == nil || override.Effort.Kind != "high" || override.Features == nil || (*override.Features)["speed"] != "fast" {
		t.Fatalf("wrong captured reviewer override: %+v", parent.Roles.Models)
	}
	assertConfig("team lead session", parent.ID, parent.Config, lead.ID, "low", "")
	assertConfig("spawned reviewer session", child.ID, child.Config, alternative.ID, "high", "fast")
	assertBinding(parent.ID, lead.ID, "low", "")
	assertBinding(child.ID, alternative.ID, "high", "fast")
	if len(rootModel.Requests()) != 3 || len(childModel.Requests()) != 1 {
		t.Fatalf("expected three lead requests and one spawned reviewer request, got %d and %d", len(rootModel.Requests()), len(childModel.Requests()))
	}
	assertUnchanged(2)
}
