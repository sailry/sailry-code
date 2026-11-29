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
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestAssistantDigestAndAdvancedProjectSchedule(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	clock := clockwork.NewFakeClockAt(time.Date(2026, 11, 28, 8, 55, 0, 0, time.UTC))

	script := nodetest.NewScript()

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
	w.App.Navigate(assistant.PageID)
	awaitAssistantBoardOnly(w)

	// The digest is configured from Sailry’s conversation.
	w.Click(awaitAssistantButton(w, assistantBotNavName, true))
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
	w.Click(awaitAssistantTaskControl(w, charterDialog, ui.RoleDisclosure, assistantTaskCatalog.In("en", "assistant_charter_advanced")))
	clickAssistantProjectOption(w, scrollToAssistantControl(w, charterDialog, ui.RoleMenuButton, assistantTaskCatalog.In("en", "assistant_charter_heartbeat")), assistantTaskCatalog.In("en", "assistant_heartbeat_minutes", "count", "30"))
	clickAssistantProjectOption(w, scrollToAssistantControl(w, charterDialog, ui.RoleMenuButton, assistantTaskCatalog.In("en", "assistant_charter_wake_budget")), assistantTaskCatalog.In("en", "assistant_charter_wake_cap", "count", "24"))
	clickAssistantTaskFormButton(w, charterDialog, assistantTaskCatalog.In("en", "assistant_task_save"))

	store := workitems.NewStore(profile)
	w.Await("project did not save the heartbeat and wake limit", func() bool {
		c, ok, err := store.ReadCharter(proj.ID)
		return charterDialog().W == 0 && ok && err == nil && c.Heartbeat == 30 && c.DailyWakeLimit == 24
	})
}
