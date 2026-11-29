package codedesktop_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func seedP4UsageRecord(
	t *testing.T,
	owner *node.Node,
	session protocol.SessionID,
	turn protocol.TurnID,
	at time.Time,
	input, output, cached, usdMicros uint64,
) {
	t.Helper()
	ctx := t.Context()
	at = at.UTC()
	createdSec := at.Format("2006-01-02T15:04:05Z")
	created := at.Format(time.RFC3339Nano)
	usageJSON := fmt.Sprintf(
		`{"input":%d,"output":%d,"cache_read":%d,"pricing":{"estimate":{"usd_micros":%d,"responses":1}}}`,
		input, output, cached, usdMicros,
	)
	if err := sdktest.Inspect(owner).Store().Node.Write(ctx, func(db *sql.Conn) error {
		res, err := db.ExecContext(ctx,
			`INSERT INTO agent_events(session,id,turn,body) VALUES(?1,?2,?3,?4)`,
			session.String(), nativeprotocol.NewRequestID().String(), turn.String(), []byte(`{}`),
		)
		if err != nil {
			return err
		}
		seq, err := res.LastInsertId()
		if err != nil {
			return err
		}
		_, err = db.ExecContext(ctx,
			`INSERT INTO agent_usage_records(sequence,session,turn,created_sec,created,usage,reasoning_streamed) VALUES(?1,?2,?3,?4,?5,?6,0)`,
			seq, session.String(), turn.String(), createdSec, created, []byte(usageJSON),
		)
		return err
	}); err != nil {
		t.Fatalf("seedP4UsageRecord: %v", err)
	}
}

func TestAssistantP4OverviewTrendsCostAndCharterActStandingGrants(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript(nodetest.Step{}, nodetest.Step{})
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
	beacon := w.CreateProject("Beacon", t.TempDir())

	// Charter both projects: Atlas on Propose (we will switch to Act in the UI), Beacon on Observe.
	callDesktopBoard[workitems.Charter](t, w, "charter_save", atlas.ID, map[string]any{
		"project": atlas.ID, "expected_revision": 0, "lead": workitems.LeadBot,
		"goal": "Ship Atlas P4", "autonomy": workitems.AutonomyPropose,
	})
	callDesktopBoard[workitems.Charter](t, w, "charter_save", beacon.ID, map[string]any{
		"project": beacon.ID, "expected_revision": 0, "lead": workitems.LeadBot,
		"goal": "Monitor Beacon", "autonomy": workitems.AutonomyObserve,
	})

	// Post 10 reports for Atlas (so trend strip caps at last 8 non-unknown health entries).
	store := workitems.NewStore(profile)
	healthSeq := []workitems.Health{
		workitems.HealthOffTrack, workitems.HealthAtRisk, workitems.HealthOnTrack,
		workitems.HealthOnTrack, workitems.HealthAtRisk, workitems.HealthOffTrack,
		workitems.HealthAtRisk, workitems.HealthOnTrack, workitems.HealthOnTrack,
		workitems.HealthOnTrack,
	}
	baseAt := time.Now().Add(-10 * time.Hour).UnixMilli()
	for i, h := range healthSeq {
		if _, _, _, err := store.PostReport(workitems.Report{
			Project: atlas.ID,
			Kind:    workitems.ReportKindUpdate,
			Health:  h,
			Summary: fmt.Sprintf("Atlas update %d", i+1),
			At:      baseAt + int64(i)*3600_000,
		}, false); err != nil {
			t.Fatal(err)
		}
	}

	// Create one real project_lead session turn for Atlas, then seed priced usage:
	// - $0.42 inside 7d window
	// - $1.25 at 12 days ago (inside 30d window, outside 7d window) => 30d total = $1.67!
	leadTurn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Atlas Lead", "config": cfg, "use_explicit_config": true, "execution": "model",
		"message":     protocol.ConversationInput{Text: "Status check"},
		"association": map[string]any{"namespace": "sailry-code", "kind": nativeprotocol.ProjectLeadAssociationKind, "id": "project:" + atlas.ID.String()},
	}))
	w.Await("Atlas lead session did not complete", func() bool {
		snap := nodetest.Snapshot(t, owner)
		for _, s := range snap.Sessions {
			if s.ID == leadTurn.Session && s.Activity.Run != nil && s.Activity.Run.Status == "completed" {
				return true
			}
		}
		return false
	})
	now := time.Now().UTC()
	seedP4UsageRecord(t, owner, leadTurn.Session, leadTurn.ID, now.Add(-2*time.Hour), 12000, 3000, 4000, 420_000)
	seedP4UsageRecord(t, owner, leadTurn.Session, leadTurn.ID, now.Add(-12*24*time.Hour), 30000, 8000, 5000, 1_250_000)

	// 1. Navigate to Assistant -> Overview.
	w.App.Navigate(assistant.PageID)
	awaitAssistantBoardOnly(w)
	w.Click(awaitAssistantButton(w, assistantTaskCatalog.In("en", "assistant_overview"), true))

	// Verify 7d cost ($0.42) for Atlas, "—" for Beacon, and 7d/30d switcher in Overview header!
	w.Await("overview did not render 7d per-project cost and period switcher", func() bool {
		main := assistantMain(w)
		header := assistantHeader(w)
		return assistantColumnText(w, main, "Atlas") &&
			assistantColumnText(w, main, "$0.42") &&
			assistantColumnText(w, main, "—") &&
			assistantColumnText(w, header, assistantTaskCatalog.In("en", "assistant_overview_period_7d")) &&
			assistantColumnText(w, header, assistantTaskCatalog.In("en", "assistant_overview_period_30d"))
	})

	// 2. Click "30d" in Overview header -> Atlas cost updates to $1.67!
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleRadio, assistantTaskCatalog.In("en", "assistant_overview_period_30d")))
	w.Await("switching Overview period to 30d did not update Atlas cost to $1.67", func() bool {
		return assistantColumnText(w, assistantMain(w), "$1.67")
	})

	// Switch back to "7d" -> restores $0.42!
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleRadio, assistantTaskCatalog.In("en", "assistant_overview_period_7d")))
	w.Await("switching Overview period back to 7d did not restore $0.42", func() bool {
		return assistantColumnText(w, assistantMain(w), "$0.42")
	})

	// 3. Open Atlas project -> open Charter settings dialog -> verify all 3 autonomy choices, select Act -> shows Settings → Permissions hint (no create/revoke button!).
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleButton, "Atlas"))
	settingsLabel := assistantTaskCatalog.In("en", "assistant_project_settings")
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleButton, settingsLabel))
	charterDialog := func() ui.Rect {
		d, _ := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, settingsLabel)
		return d.Bounds
	}
	w.Await("charter settings dialog did not open", func() bool { return charterDialog().W > 0 })
	// Autonomy is under Lead.
	clickAssistantTaskFormButton(w, charterDialog, assistantTaskCatalog.In("en", "assistant_settings_lead"))
	w.Await("charter settings dialog did not show all 3 autonomy choices", func() bool {
		r := charterDialog()
		return assistantColumnText(w, r, assistantTaskCatalog.In("en", "assistant_autonomy_observe")) &&
			assistantColumnText(w, r, assistantTaskCatalog.In("en", "assistant_autonomy_propose")) &&
			assistantColumnText(w, r, assistantTaskCatalog.In("en", "assistant_autonomy_act"))
	})

	// Select Act -> shows inactive grant warning & Settings → Permissions hint (with no create/revoke controls).
	w.Click(awaitAssistantTaskControl(w, charterDialog, ui.RoleButton, assistantTaskCatalog.In("en", "assistant_autonomy_act")))
	w.Await("selecting Act did not display inactive standing grant hint", func() bool {
		r := charterDialog()
		return assistantColumnText(w, r, assistantTaskCatalog.In("en", "assistant_charter_grant_inactive")) &&
			assistantColumnText(w, r, assistantTaskCatalog.In("en", "assistant_charter_grant_hint"))
	})
	// Save Act charter.
	clickAssistantTaskFormButton(w, charterDialog, assistantTaskCatalog.In("en", "assistant_task_save"))
	w.Await("charter settings dialog did not close after saving Act", func() bool {
		return charterDialog().W == 0
	})

	// Return to Overview -> Atlas card displays "Act · Approval" cue.
	w.Click(awaitAssistantButton(w, assistantTaskCatalog.In("en", "assistant_overview"), true))
	w.Await("overview card did not show Act · Approval cue before grant creation", func() bool {
		return assistantColumnText(w, assistantMain(w), assistantTaskCatalog.In("en", "assistant_overview_grant_none"))
	})

	// 4. Local user creates standing dispatch grant for Atlas -> Overview updates live to "Act · Grant"!
	max10 := uint64(10)
	grant := nodetest.Do[nativeprotocol.StandingApproval](t, owner, protocol.Command{
		Kind: "create_standing_approval",
		Data: nativeprotocol.StandingApprovalDraft{
			Module:    "assistant",
			Operation: nativeprotocol.ToolOperationStartProjectTask,
			Scope:     nativeprotocol.StandingApprovalScope{Project: &atlas.ID},
			MaxUses:   &max10,
		},
	})
	w.Await("overview card did not update live to Act · Grant after standing approval creation", func() bool {
		return assistantColumnText(w, assistantMain(w), assistantTaskCatalog.In("en", "assistant_overview_grant_active"))
	})

	// Open Atlas -> Charter settings dialog -> shows active standing grant badge and scope/uses/expiry tags!
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleButton, "Atlas"))
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleButton, settingsLabel))
	w.Await("charter settings dialog did not reopen", func() bool { return charterDialog().W > 0 })
	clickAssistantTaskFormButton(w, charterDialog, assistantTaskCatalog.In("en", "assistant_settings_lead"))
	wantScopeTag := assistantTaskCatalog.In("en", "assistant_grant_scope_project")
	wantUsesTag := assistantTaskCatalog.In("en", "assistant_grant_uses_bounded", "used", "0", "max", "10")
	wantExpiryTag := assistantTaskCatalog.In("en", "assistant_grant_no_expiry")
	w.Await("charter settings dialog did not display active standing dispatch grant", func() bool {
		r := charterDialog()
		return r.W > 0 &&
			assistantColumnText(w, r, assistantTaskCatalog.In("en", "assistant_charter_grant_active")) &&
			assistantColumnText(w, r, wantScopeTag) &&
			assistantColumnText(w, r, wantUsesTag) &&
			assistantColumnText(w, r, wantExpiryTag)
	})

	// 5. Revoking standing grant immediately updates Charter dialog back to inactive hint!
	nodetest.Do[nativeprotocol.StandingApproval](t, owner, protocol.Command{
		Kind: "revoke_standing_approval",
		Data: nativeprotocol.CommandRevokeStandingApprovalPayload{
			ID:               grant.ID,
			ExpectedRevision: grant.Revision,
		},
	})
	w.Await("revoking standing grant did not revert Charter dialog to inactive hint", func() bool {
		r := charterDialog()
		return r.W > 0 && assistantColumnText(w, r, assistantTaskCatalog.In("en", "assistant_charter_grant_inactive"))
	})
	w.Tester.KeyDown(ui.KeyEscape)
	w.Tester.KeyUp(ui.KeyEscape)

	// Switch to Board to confirm clean cleanup on leaving Overview/Project views.
	w.Click(awaitAssistantButton(w, assistantTaskCatalog.In("en", "assistant_board"), true))
	awaitAssistantBoardOnly(w)
}
