package codedesktop_test

import (
	"context"
	"database/sql"
	"encoding/json"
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
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestAssistantProjectAutonomyPreservesOwnerGrants(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript()
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	cfg := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	if err := sdktest.Inspect(owner).Store().Node.Write(t.Context(), func(db *sql.Conn) error {
		body, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		_, err = db.ExecContext(t.Context(),
			"INSERT INTO defaults(singleton,revision,config) VALUES(1,1,?1) ON CONFLICT(singleton) DO UPDATE SET config=excluded.config",
			body,
		)
		return err
	}); err != nil {
		t.Fatal(err)
	}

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
	// The heartbeat's after-triage choice is the project's autonomy.
	clickAssistantNamed(w, charterDialog, assistantTaskCatalog.In("en", "assistant_charter_heartbeat"))
	file, start := assistantTaskCatalog.In("en", "assistant_charter_heartbeat_file"), assistantTaskCatalog.In("en", "assistant_charter_heartbeat_start")
	w.Await("the heartbeat did not default to filing tasks", func() bool {
		entry, ok := assistantColumnControl(w, charterDialog(), ui.RoleRadio, file)
		_, hasStart := assistantColumnControl(w, charterDialog(), ui.RoleRadio, start)
		return ok && (entry.Selected || entry.Checked) && hasStart
	})
	maxUses := uint64(10)
	grant := nodetest.Do[nativeprotocol.StandingApproval](t, owner, protocol.Command{
		Kind: "create_standing_approval",
		Data: nativeprotocol.StandingApprovalDraft{Module: "assistant", Operation: nativeprotocol.ToolOperationStartProjectTask,
			Scope: nativeprotocol.StandingApprovalScope{Project: &atlas.ID}, MaxUses: &maxUses},
	})
	w.Click(awaitAssistantTaskControl(w, charterDialog, ui.RoleRadio, start))
	clickAssistantTaskFormButton(w, charterDialog, assistantTaskLabel("save"))
	w.Await("project settings did not save File and start", func() bool {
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
	w.Click(awaitAssistantButton(w, assistantTaskCatalog.In("en", "assistant_board"), true))
	awaitAssistantBoardOnly(w)
}
