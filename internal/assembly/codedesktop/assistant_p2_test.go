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
	openAssistantSidebar(w, assistantTaskCatalog.In("en", "assistant_contact_activity"))
	digestLabel := assistantTaskCatalog.In("en", "assistant_digest_settings")
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleButton, digestLabel))
	digestDialog := func() ui.Rect {
		d, _ := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, digestLabel)
		return d.Bounds
	}
	w.Await("owner digest dialog did not open", func() bool { return digestDialog().W > 0 })
	// Turning the report on starts from weekdays; Every day adds the weekend.
	clickAssistantNamed(w, digestDialog, assistantTaskCatalog.In("en", "assistant_digest_enable"))
	w.Click(awaitAssistantTaskControl(w, digestDialog, ui.RoleRadio, assistantTaskCatalog.In("en", "assistant_digest_everyday")))
	clickAssistantTaskFormButton(w, digestDialog, assistantTaskCatalog.In("en", "assistant_task_save"))
	w.Await("owner digest dialog did not close and save", func() bool {
		if digestDialog().W > 0 {
			return false
		}
		got := callDesktopBoard[workitems.OwnerDigestConfig](t, w, "digest_config_get", protocol.ProjectID{}, nil)
		return got.Enabled && len(got.Weekdays) == 7
	})

	// The project’s own context menu edits its schedule while Activity remains selected.
	openAssistantProjectSettings(w, proj.Name)
	setupLabel := assistantTaskCatalog.In("en", "assistant_project_settings")
	charterDialog := func() ui.Rect {
		d, _ := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, setupLabel)
		return d.Bounds
	}
	w.Await("charter setup dialog did not open", func() bool { return charterDialog().W > 0 })
	clickAssistantNamed(w, charterDialog, assistantTaskCatalog.In("en", "assistant_charter_tab_automation"))
	// Turning the check on starts at every 30 minutes.
	clickAssistantNamed(w, charterDialog, assistantTaskCatalog.In("en", "assistant_charter_heartbeat"))
	chooseSchedule := func(key, current, option string) {
		t.Helper()
		label := assistantTaskCatalog.In("en", key)
		field := scrollToAssistantControl(w, charterDialog, ui.RoleMenuButton, label)
		// Accessibility describes the full field even when the scroll body
		// clips its value beneath the footer. Scroll until the text is hit-testable.
		w.Await("the displayed schedule value did not become clickable: "+current, func() bool {
			if w.Tester.Click(current) == nil {
				return true
			}
			r := charterDialog()
			if button, ok := assistantColumnControl(w, r, ui.RoleMenuButton, label); ok {
				field = button
			}
			center := r.Y + r.H/2
			w.Tester.Scroll(r.X+r.W*2/3, center, 0, field.Bounds.Y+field.Bounds.H/2-center)
			return false
		})
		var choice ui.AccessInfo
		w.Await("the schedule menu did not offer "+option, func() bool {
			row, found := assistantMenuOption(w, option)
			stable := row.Bounds == choice.Bounds
			choice = row
			return found && stable
		})
		w.Click(choice)
	}
	chooseSchedule("assistant_charter_wake_budget", assistantTaskCatalog.In("en", "assistant_charter_wake_cap", "count", "12"), assistantTaskCatalog.In("en", "assistant_charter_wake_cap", "count", "24"))
	clickAssistantTaskFormButton(w, charterDialog, assistantTaskCatalog.In("en", "assistant_task_save"))

	store := workitems.NewStore(profile)
	w.Await("project did not save the heartbeat and wake limit", func() bool {
		c, ok, err := store.ReadCharter(proj.ID)
		return charterDialog().W == 0 && ok && err == nil && c.Heartbeat == 30 && c.DailyWakeLimit == 24
	})
}

// clickAssistantNamed clicks the control named name inside form, whatever
// its role (a switch row or a segment).
func clickAssistantNamed(w *support.Window, form func() ui.Rect, name string) {
	w.T.Helper()
	var found ui.AccessInfo
	w.Await("no control named "+name, func() bool {
		for _, entry := range w.Tester.AccessAll() {
			if entry.Name == name && !entry.Offscreen && entry.Role != ui.RoleText && inAssistantColumn(form(), entry.Bounds) {
				found = entry
				return true
			}
		}
		return false
	})
	w.Click(found)
}
