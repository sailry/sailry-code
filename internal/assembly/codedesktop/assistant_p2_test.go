package codedesktop_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/jonboulle/clockwork"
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

func TestAssistantP2CharterHeartbeatBudgetDigestAndGroupMinutes(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	clock := clockwork.NewFakeClockAt(time.Date(2026, 11, 28, 8, 55, 0, 0, time.UTC))

	script := nodetest.NewScript(
		// Step 1: initial user message in Sailry Group Chat.
		nodetest.Step{},
		// Step 2: End meeting turn calls propose_meeting_minutes with 2 proposed todos.
		nodetest.Step{
			ID:   "p2-minutes",
			Tool: "propose_meeting_minutes",
			Arguments: nodetest.Arguments(map[string]any{
				"title":     "Sprint Planning Minutes",
				"summary":   "Agreed to harden auth and trim CI latency.",
				"decisions": []string{"Keep schema v3 lossless"},
				"todos": []map[string]any{
					{"title": "Harden token refresh", "description": "Add retry guard", "owner": "self"},
					{"title": "Cache test binaries", "description": "Cut CI time by 40%"},
				},
			}),
		},
		nodetest.Step{},
	)

	owner := nodetest.Start(t, profile, script, node.Options{
		Assembly:      codehost.Assembly(),
		DispatchClock: clock,
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	cfg := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	if err := sdktest.Inspect(owner).Store().Node.Write(t.Context(), func(db *sql.Conn) error {
		body, err := json.Marshal(cfg)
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
	w.Tester.SetSize(1600, 920)

	proj := w.CreateProject("Orion", t.TempDir())
	roleID := protocol.NewRoleID()
	teamID := nativeprotocol.TeamID(protocol.NewRoleID())
	w.Do(nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{
			"id": roleID, "key": "eng", "name": "Engineer", "revision": 0,
			"description": "Builds features.", "read_only": false, "skills": []string{}, "instructions": "",
		},
	}))
	w.Do(nodetest.DecodeCommand(t, "put_team", map[string]any{
		"expected_revision": 0,
		"team": map[string]any{
			"id": teamID, "key": "core", "name": "Core Team", "revision": 0,
			"description": "Core engineering.", "instructions": "", "members": []protocol.RoleID{roleID},
		},
	}))

	// 1. Navigate to Assistant (Board remains default view).
	w.App.Navigate(assistant.PageID)
	awaitAssistantBoardOnly(w)

	// 2. Open Overview -> configure Owner Digest via dialog -> verify persisted config.
	w.Click(awaitAssistantButton(w, assistantTaskCatalog.In("en", "assistant_overview"), true))
	digestLabel := assistantTaskCatalog.In("en", "assistant_digest_settings")
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleButton, digestLabel))
	digestDialog := func() ui.Rect {
		d, _ := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, digestLabel)
		return d.Bounds
	}
	w.Await("owner digest dialog did not open", func() bool { return digestDialog().W > 0 })
	for _, key := range []string{
		"assistant_weekday_1", "assistant_weekday_2", "assistant_weekday_3", "assistant_weekday_4",
		"assistant_weekday_5", "assistant_weekday_6", "assistant_weekday_7",
	} {
		clickAssistantTaskFormButton(w, digestDialog, assistantTaskCatalog.In("en", key))
	}
	clickAssistantTaskFormButton(w, digestDialog, assistantTaskCatalog.In("en", "assistant_task_save"))
	w.Await("owner digest dialog did not close and save", func() bool {
		if digestDialog().W > 0 {
			return false
		}
		got := callDesktopBoard[workitems.OwnerDigestConfig](t, w, "digest_config_get", protocol.ProjectID{}, nil)
		return got.Enabled && len(got.Weekdays) == 7
	})

	// 3. Open Charter setup dialog -> set Heartbeat=30m and Daily Wake Budget=24/day -> save.
	// The project is listed in the default mode; opening it keeps that as its
	// charter, and its settings set the schedule.
	w.Click(awaitAssistantButton(w, proj.Name, true))
	setupLabel := assistantTaskCatalog.In("en", "assistant_project_settings")
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleButton, setupLabel))
	charterDialog := func() ui.Rect {
		d, _ := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, setupLabel)
		return d.Bounds
	}
	w.Await("charter setup dialog did not open", func() bool { return charterDialog().W > 0 })
	// Heartbeat and the wake budget are under Briefs and checks.
	clickAssistantTaskFormButton(w, charterDialog, assistantTaskCatalog.In("en", "assistant_settings_schedule"))
	chooseAssistantTaskFormOption(w, charterDialog, assistantTaskCatalog.In("en", "assistant_charter_heartbeat"), assistantTaskCatalog.In("en", "assistant_heartbeat_minutes", "count", "30"))
	chooseAssistantTaskFormOption(w, charterDialog, assistantTaskCatalog.In("en", "assistant_charter_wake_budget"), assistantTaskCatalog.In("en", "assistant_charter_wake_cap", "count", "24"))
	clickAssistantTaskFormButton(w, charterDialog, assistantTaskCatalog.In("en", "assistant_task_save"))

	store := workitems.NewStore(profile)
	endMeetingLabel := assistantTaskCatalog.In("en", "assistant_end_meeting")
	w.Await("charter did not save heartbeat=30, dailyWakeLimit=24 and show in lead inspector", func() bool {
		if charterDialog().W > 0 {
			return false
		}
		c, ok, err := store.ReadCharter(proj.ID)
		if err != nil || !ok || c.Heartbeat != 30 || c.DailyWakeLimit != 24 {
			return false
		}
		_, details := assistantColumns(w)
		return details.W > 0 &&
			assistantColumnText(w, details, assistantTaskCatalog.In("en", "assistant_heartbeat_minutes", "count", "30")) &&
			assistantColumnText(w, details, "0 / 24")
	})

	// End meeting must NOT appear in Project Lead chat!
	if _, found := assistantColumnControl(w, assistantHeader(w), ui.RoleButton, endMeetingLabel); found {
		t.Fatal("End meeting button must NOT render in project lead chat")
	}

	// Teams and Roles sections are removed from navigation: Core Team must NOT appear in sidebar.
	if _, found := assistantColumnControl(w, assistantSidebar(assistantMain(w)), ui.RoleButton, "Core Team"); found {
		t.Fatal("Core Team must NOT appear in Assistant navigation")
	}

	// 4. Open Bot -> send a message -> click "End meeting" -> verify minutes & proposed todos in inspector.
	// Minutes belong to a named group chat's meeting.
	const groupName = "Sprint sync"
	if _, err := store.CreateGroup(workitems.GroupDraft{Name: groupName, Members: []workitems.GroupMember{
		{Kind: workitems.GroupMemberTeam, ID: teamID.String()},
	}}); err != nil {
		t.Fatal(err)
	}
	w.Click(awaitAssistantButton(w, groupName, true))
	editor := awaitAssistantWorkspaceComposer(w, true, proj.Name)
	w.Click(editor)
	w.Tester.Type("Let's align on sprint priorities.")
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	w.Await("initial group chat turn did not complete", func() bool {
		btn, found := assistantColumnControl(w, assistantHeader(w), ui.RoleButton, endMeetingLabel)
		return len(script.Requests()) >= 1 && found && !btn.Disabled
	})

	endBtn := awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleButton, endMeetingLabel)
	w.Click(endBtn)

	// Wait for End meeting turn to call propose_meeting_minutes and render minutes in the inspector.
	w.Await("meeting minutes and proposed todos did not appear in group chat inspector", func() bool {
		_, details := assistantColumns(w)
		return details.W > 0 &&
			assistantColumnText(w, details, "Sprint Planning Minutes") &&
			assistantColumnText(w, details, "Harden token refresh") &&
			assistantColumnText(w, details, "Cache test binaries")
	})

	// Critical invariant: ZERO board items were auto-created before owner confirmation!
	if items, err := store.List(); err != nil || len(items) != 0 {
		t.Fatalf("End meeting auto-created board items without owner confirmation: items=%+v err=%v", items, err)
	}

	// Uncheck "Cache test binaries" and confirm creating only 1 selected todo!
	cb := awaitAssistantTaskControl(w, func() ui.Rect { return assistantDetails(w) }, ui.RoleSwitch, "Cache test binaries")
	w.Click(cb)
	createOneLabel := assistantTaskCatalog.In("en", "assistant_minutes_create_todos", "count", "1")
	confirmBtn := awaitAssistantTaskControl(w, func() ui.Rect { return assistantDetails(w) }, ui.RoleButton, createOneLabel)
	w.Click(confirmBtn)

	w.Await("confirming 1 proposed todo did not create exactly 1 board item and mark minutes confirmed", func() bool {
		items, err := store.List()
		if err != nil || len(items) != 1 || items[0].Title != "Harden token refresh" {
			return false
		}
		_, details := assistantColumns(w)
		return assistantColumnText(w, details, assistantTaskCatalog.In("en", "assistant_minutes_confirmed")) &&
			assistantColumnText(w, details, assistantItemNumber(items[0]))
	})
}
