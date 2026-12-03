package codedesktop_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestAssistantProjectAutonomyPreservesOwnerGrants(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript()
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	cfg := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	nodetest.SeedDefaults(t, owner, cfg)

	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1600, 920)

	atlas := w.CreateProject("Atlas", t.TempDir())
	callDesktopBoard[workitems.Charter](t, w, "charter_save", atlas.ID, map[string]any{
		"project": atlas.ID, "expected_revision": 0, "lead": workitems.LeadBot,
		"goal": "Ship Atlas P4", "autonomy": workitems.AutonomyPropose,
	})
	store := workitems.NewStore(profile)
	openAssistantProjectSettings(w, atlas.Name)
	settingsLabel := assistantTaskCatalog.In("en", "assistant_project_settings")
	charterDialog := func() ui.Rect {
		d, _ := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, settingsLabel)
		return d.Bounds
	}
	w.Await("the responsible group did not open the saved Atlas charter", func() bool { return charterDialog().W > 0 })
	// The project's autonomy defaults to Summarize and ask (propose).
	w.Await("the charter did not default to Summarize and ask", func() bool {
		return assistantColumnText(w, charterDialog(), assistantTaskCatalog.In("en", "assistant_charter_autonomy_propose"))
	})
	maxUses := uint64(10)
	grant := nodetest.Do[nativeprotocol.StandingApproval](t, owner, protocol.Command{
		Kind: "create_standing_approval",
		Data: nativeprotocol.StandingApprovalDraft{Module: "assistant", Operation: nativeprotocol.ToolOperationStartProjectTask,
			Scope: nativeprotocol.StandingApprovalScope{Project: &atlas.ID}, MaxUses: &maxUses},
	})
	autonomyBtn := awaitAssistantTaskControl(w, charterDialog, ui.RoleMenuButton, assistantTaskCatalog.In("en", "assistant_charter_autonomy"))
	clickAssistantProjectOption(w, autonomyBtn, assistantTaskCatalog.In("en", "assistant_charter_autonomy_act"))
	clickAssistantTaskFormButton(w, charterDialog, assistantTaskLabel("save"))
	w.Await("project settings did not save Act directly", func() bool {
		c, ok, err := store.ReadCharter(atlas.ID)
		return charterDialog().W == 0 && ok && err == nil && c.Autonomy == workitems.AutonomyAct
	})

	// The owner's independently installed grant still has its original revision and scope.
	revoked := nodetest.Do[nativeprotocol.StandingApproval](t, owner, protocol.Command{
		Kind: "revoke_standing_approval", Data: nativeprotocol.CommandRevokeStandingApprovalPayload{ID: grant.ID, ExpectedRevision: grant.Revision},
	})
	if revoked.ID != grant.ID || revoked.Scope.Project == nil || *revoked.Scope.Project != atlas.ID {
		t.Fatalf("unexpected revoked grant %+v", revoked)
	}
}
