package codedesktop_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"charm.land/fantasy"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestBotModelOverrideLeavesProjectDefaultsAndDelegationIntact(t *testing.T) {
	const roleName, roleKey = "Scope reviewer", "scope-reviewer"
	const teamName, otherTeam = "Scope team", "Other team"
	const leadName, alternativeName = "Fixture lead model", "Fixture alternate model"
	const spawnTool, botSpawn = "spawn_agent", "bot-spawn"
	spawnArgs := map[string]any{
		"role": roleKey, "title": "Review scope", "task": "Check the release checklist.", "overlap": false,
	}
	// Try the same delegation even though a Bot should not be offered the tool.
	botModel := nodetest.NewScript(nodetest.Step{ID: botSpawn, Tool: spawnTool, Arguments: nodetest.Arguments(spawnArgs)}, nodetest.Step{})
	projectModel := nodetest.NewScript(
		nodetest.Step{ID: "discover", Tool: "tool_search", Arguments: nodetest.Arguments(map[string]string{"query": "select:" + spawnTool})},
		nodetest.Step{ID: "spawn", Tool: "call_tool", Arguments: nodetest.Arguments(map[string]any{"name": spawnTool, "arguments": spawnArgs})},
		nodetest.Step{},
	)
	childModel := nodetest.NewScript(nodetest.Step{})
	var firstBinding sync.Once
	var rootID protocol.SessionID
	var projectSession atomic.Pointer[protocol.SessionID]
	var bindings sync.Map
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, nil, node.Options{Assembly: codehost.Assembly(), Model: func(_ context.Context, b sdktest.Binding) (fantasy.LanguageModel, error) {
		firstBinding.Do(func() { rootID = b.Session })
		bindings.LoadOrStore(b.Session, b.Config)
		if b.Session == rootID {
			return botModel, nil
		}
		if id := projectSession.Load(); id != nil && b.Session == *id {
			return projectModel, nil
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

	settingsLabel := support.Label("composer_settings")
	modeLabel, permissionLabel := support.Label("composer_mode_code"), support.Label("composer_permission_full")
	modePermissionLabels := []string{
		modeLabel, support.Label("composer_mode_plan"), support.Label("composer_mode_flagship"),
		permissionLabel, support.Label("composer_permission_ask"), support.Label("composer_permission_project"),
	}
	modelPrefix := support.Label("composer_model_settings") + ": "
	settingsTrigger := func() (ui.AccessInfo, bool) {
		column := assistantMain(w)
		if entry, ok := assistantColumnControl(w, column, ui.RoleButton, settingsLabel); ok {
			return entry, true
		}
		for _, entry := range w.Tester.AccessAll() {
			if entry.Role == ui.RoleButton && !entry.Offscreen && inAssistantColumn(column, entry.Bounds) &&
				strings.HasPrefix(entry.Name, modelPrefix) {
				return entry, true
			}
		}
		return ui.AccessInfo{}, false
	}
	settingsPanel := func() (ui.AccessInfo, bool) {
		settings, ok := settingsTrigger()
		if !ok {
			return ui.AccessInfo{}, false
		}
		return assistantPopoverAbove(w, settings)
	}
	find := func(role ui.Role, name string, popup bool) (ui.AccessInfo, bool) {
		column := assistantMain(w)
		if popup {
			panel, open := settingsPanel()
			if !open {
				return ui.AccessInfo{}, false
			}
			column = panel.Bounds
		}
		return assistantColumnControl(w, column, role, name)
	}
	assertNoModeControls := func(column ui.Rect) {
		t.Helper()
		for _, entry := range w.Tester.AccessAll() {
			if (entry.Role == ui.RoleButton || entry.Role == ui.RoleMenuButton) && !entry.Offscreen && inAssistantColumn(column, entry.Bounds) &&
				(slices.Contains(modePermissionLabels, entry.Name) || strings.HasPrefix(entry.Name, settingsLabel+" · ")) {
				t.Errorf("the Bot exposes a mode or permission control: %s", support.String(entry))
			}
		}
	}
	open := func(recipient string) {
		t.Helper()
		w.Click(awaitAssistantButton(w, recipient, true))
		awaitAssistantWorkspaceComposer(w, true, project.Name)
		w.Await("the recipient header did not identify "+recipient, func() bool {
			return assistantColumnText(w, assistantRecipientHeader(w), recipient)
		})
		assertNoModeControls(assistantMain(w))
		var trigger ui.AccessInfo
		w.Await("no enabled composer model/settings trigger", func() bool {
			entry, ok := settingsTrigger()
			stable := entry.Bounds == trigger.Bounds
			trigger = entry
			return ok && !entry.Disabled && stable
		})
		w.Click(trigger)
		// A fixed Bot's popover is its info card: its name and saved model, no picker.
		var panel ui.AccessInfo
		w.Await("the Bot's info card did not show its saved model", func() bool {
			var open bool
			panel, open = settingsPanel()
			return open && assistantColumnText(w, panel.Bounds, alternativeName) && assistantColumnText(w, panel.Bounds, "high")
		})
		assertNoModeControls(panel.Bounds)
	}
	noButtons := func(names ...string) {
		t.Helper()
		for _, name := range names {
			if entry, ok := find(ui.RoleButton, name, true); ok {
				t.Errorf("the fixed recipient's popup offers %s", support.String(entry))
			}
		}
	}
	fastLabel := support.Label("composer_feature_fast")
	// roleModel is the Bot's saved model and its speed feature.
	roleModel := func() (model, speed string) {
		for _, role := range w.Controller.Snapshot().Roles {
			if role.ID == roleID && role.Model != nil {
				if role.Model.Features != nil {
					speed = (*role.Model.Features)["speed"]
				}
				return role.Model.Model, speed
			}
		}
		return "", ""
	}
	// The Bot's model is its saved RoleProfile's, set where Bot settings set
	// it; the chat's card only flips Fast, which persists to the same profile.
	useAlternate := func() {
		t.Helper()
		var revision any
		for _, role := range w.Controller.Snapshot().Roles {
			if role.ID == roleID {
				revision = role.Revision
			}
		}
		selection := mustJSON(map[string]any{"provider": provider.ID, "model": alternative.ID, "effort": high})
		w.Do(nodetest.DecodeCommand(t, "put_role", json.RawMessage(fmt.Sprintf(`{"expected_revision":%v,"role":{"id":%q,"key":%q,"name":%q,"revision":%v,"description":"","read_only":true,"skills":[],"instructions":"","model":%s}}`, revision, roleID.String(), roleKey, roleName, revision, selection))))
		w.Await("the Bot did not take the alternate model", func() bool {
			model, _ := roleModel()
			return model == alternative.ID
		})
	}
	toggleFast := func() {
		t.Helper()
		var fast ui.AccessInfo
		w.Await("the Bot's card offered no Fast toggle", func() bool {
			panel, open := settingsPanel()
			if !open {
				return false
			}
			for _, entry := range w.Tester.AccessAll() {
				if entry.Role == ui.RoleButton && !entry.Offscreen && !entry.Disabled && inAssistantColumn(panel.Bounds, entry.Bounds) &&
					strings.HasPrefix(entry.Name, fastLabel) {
					fast = entry
					return true
				}
			}
			return false
		})
		w.Click(fast)
		w.Await("Fast was not saved to the Bot", func() bool {
			model, speed := roleModel()
			return model == alternative.ID && speed == "fast"
		})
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
	assertUnchanged := func() {
		t.Helper()
		after := w.Controller.Snapshot()
		if len(after.Sessions) != len(before.Sessions)+1 {
			t.Errorf("starting the Bot created %d sessions, want just the Bot discussion", len(after.Sessions)-len(before.Sessions))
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
			{"team catalog", before.Teams, after.Teams},
			{"remembered Desktop defaults", defaultComposer, string(mustJSON(w.Preferences.Data.Composer))},
		} {
			if !reflect.DeepEqual(check.before, check.after) {
				t.Errorf("editing the Bot changed the %s", check.name)
			}
		}
		// Editing a Bot's model in its chat persists to that Bot's saved RoleProfile.
		var persisted bool
		for _, role := range after.Roles {
			if role.ID == roleID && role.Model != nil && role.Model.Model == alternative.ID {
				persisted = true
			}
		}
		if !persisted {
			t.Errorf("editing Bot model did not persist to role %s: %+v", roleID, after.Roles)
		}
	}
	associated := func(s protocol.Session, recipient string) bool {
		a := s.Association
		return a != nil && a.Namespace == "sailry-code" && a.Kind == workitems.BotDeskAssociation && a.ID == recipient
	}
	completed := func(s protocol.Session) bool {
		return s.Activity.Run != nil && s.Activity.Run.Status == protocol.ConversationStatusCompleted
	}
	awaitDiscussion := func(recipient string) protocol.Session {
		t.Helper()
		var discussion protocol.Session
		w.Await("the first Bot turn did not complete for "+recipient, func() bool {
			for _, s := range w.Controller.Snapshot().Sessions {
				if associated(s, recipient) && completed(s) {
					discussion = s
					return true
				}
			}
			return false
		})
		if discussion.Config.Permission != protocol.PermissionAsk {
			t.Fatalf("the recipient did not keep ask permission: %+v", discussion)
		}
		result, offered := botModel.Observation(botSpawn)
		for _, name := range []string{spawnTool, "tool_search", "call_tool"} {
			if slices.Contains(offered, name) {
				t.Errorf("the Bot was offered %s: %v", name, offered)
			}
		}
		if !strings.Contains(result, fmt.Sprintf("no tool named %q", spawnTool)) {
			t.Errorf("the Bot's attempted spawn was not rejected as unavailable: %q", result)
		}
		if len(botModel.Requests()) != 2 || len(childModel.Requests()) != 0 {
			t.Fatalf("expected only the Bot's attempt and reply, got %d Bot requests and %d child requests", len(botModel.Requests()), len(childModel.Requests()))
		}
		assertUnchanged()
		return discussion
	}

	w.Tester.SetSize(1568, 910)
	w.App.Navigate(native.ConversationPage)
	useAlternate()
	open(roleName)
	noButtons(teamName, otherTeam, *lead.DisplayName, alternativeName, support.Label("composer_execution_model"),
		support.Label("composer_switch_execution"), support.Label("team_default"))
	toggleFast()
	send("Check the release checklist directly.")
	discussion := awaitDiscussion(roleID.String())
	if discussion.Roles.Team != nil || len(discussion.Roles.Profiles) != 1 || discussion.Roles.Profiles[0].ID != roleID {
		t.Fatalf("Bot session unexpectedly changed its role roster: %+v", discussion.Roles)
	}
	assertBinding(discussion.ID, alternative.ID, "high", "fast")
	override := map[string]any{
		"provider": provider.ID, "model": alternative.ID, "effort": high, "features": map[string]string{"speed": "fast"},
	}

	// Only after verifying it stayed untouched, run the same team and member
	// override in the ordinary project conversation as a positive control.
	ordinary := support.Result[protocol.Session](t, w.Do(nodetest.DecodeCommand(t, "set_session_team", map[string]any{
		"session": existing.ID, "expected_revision": existing.Revision, "execution": "team",
		"team": map[string]any{"id": teamID}, "models": map[string]any{roleID.String(): override},
	})))
	projectSession.Store(&ordinary.ID)
	w.Tester.SetSize(720, 910) // Keep the ordinary composer compact as well.
	w.OpenSession(ordinary.ID.String())
	w.Await("the ordinary project conversation did not open", func() bool {
		return w.App.Page == native.ConversationPage && w.App.FocusedConversation() == ordinary.ID.String()
	})
	ordinarySettings := settingsLabel + " · " + modeLabel + " · " + permissionLabel
	w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleButton, ordinarySettings))
	w.Await("ordinary compact settings did not show enabled mode and permission rows", func() bool {
		trigger, _ := assistantColumnControl(w, w.Bounds(), ui.RoleButton, ordinarySettings)
		panel, open := assistantPopoverAbove(w, trigger)
		mode, showMode := assistantColumnControl(w, panel.Bounds, ui.RoleButton, modeLabel)
		permission, showPermission := assistantColumnControl(w, panel.Bounds, ui.RoleButton, permissionLabel)
		return open && showMode && showPermission && !mode.Disabled && !permission.Disabled
	})
	w.Do(protocol.Command{Kind: "submit_turn", Data: protocol.CommandSubmitTurnPayload{
		Session: ordinary.ID, ExpectedRevision: ordinary.Revision, Message: protocol.ConversationInput{Text: "Delegate the release checklist review in this project."},
	}})

	var parent, child protocol.Session
	w.Await("the project conversation and its spawned reviewer did not complete", func() bool {
		for _, s := range w.Controller.Snapshot().Sessions {
			if s.ID == ordinary.ID {
				parent = s
			}
			if s.Delegation != nil && *s.Delegation != nil {
				if d := *s.Delegation; d.Session == ordinary.ID && d.Role != nil && *d.Role == roleID {
					child = s
				}
			}
		}
		return completed(parent) && completed(child)
	})
	if child.Project == nil || *child.Project != project.ID || child.Worktree != ordinary.Worktree {
		t.Fatalf("the spawned reviewer escaped the project's worktree: project=%v worktree=%s", child.Project, child.Worktree)
	}
	assertConfig("project lead session", parent.ID, parent.Config, lead.ID, "low", "")
	assertConfig("spawned reviewer session", child.ID, child.Config, alternative.ID, "high", "fast")
	assertBinding(parent.ID, lead.ID, "low", "")
	assertBinding(child.ID, alternative.ID, "high", "fast")
	_, offered := projectModel.Observation("discover")
	if !slices.Contains(offered, spawnTool) || len(projectModel.Requests()) != 3 || len(childModel.Requests()) != 1 {
		t.Fatalf("ordinary project delegation was not discovered and run: %v, requests=%d lead/%d child", offered, len(projectModel.Requests()), len(childModel.Requests()))
	}
}
