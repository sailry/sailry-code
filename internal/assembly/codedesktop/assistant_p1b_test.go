package codedesktop_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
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
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func callDesktopBoard[T any](t *testing.T, w *support.Window, action string, project protocol.ProjectID, payload any) T {
	t.Helper()
	var input json.RawMessage
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		input = raw
	} else {
		input = json.RawMessage(`{}`)
	}
	out := w.Do(protocol.Command{
		Kind: nativeprotocol.CallNativeModule,
		Data: &nativeprotocol.NativeModuleCall{
			Module:    "assistant",
			Scope:     nativeprotocol.NativeModuleScopeProfile,
			ProjectID: project,
			Action:    action,
			Input:     input,
		},
	})
	var res nativeprotocol.NativeModuleResult
	switch v := out.Data.(type) {
	case *nativeprotocol.NativeModuleResult:
		res = *v
	case nativeprotocol.NativeModuleResult:
		res = v
	default:
		t.Fatalf("unexpected %s output %T", action, out.Data)
	}
	var decoded T
	if len(res.Output) > 0 {
		if err := json.Unmarshal(res.Output, &decoded); err != nil {
			t.Fatalf("decode %s output %s: %v", action, res.Output, err)
		}
	}
	return decoded
}

func TestAssistantP1bNoticesUnreadBadgeDeepLinksAndOriginTurn(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	clock := clockwork.NewFakeClockAt(time.Date(2026, 11, 23, 8, 55, 0, 0, time.UTC))

	script := nodetest.NewScript(
		nodetest.Step{
			ID:   "p1b-brief",
			Tool: "post_project_report",
			Arguments: nodetest.Arguments(map[string]any{
				"kind": "brief", "health": "on_track", "summary": "Morning brief ready",
				"done": []string{"Reviewed delivery"}, "items": []uint64{1},
			}),
		},
		nodetest.Step{
			ID:   "p1b-esc",
			Tool: "escalate_to_owner",
			Arguments: nodetest.Arguments(map[string]any{
				"kind": "decision", "key": "atlas-release", "title": "Ship v2 today?",
				"body": "All checks are green.", "options": []string{"Go", "Hold"}, "item": 1,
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

	atlas := w.CreateProject("Atlas", t.TempDir())

	// Create and deliver task #T-1 via Node RPC so H3 review notice is published.
	task1 := callDesktopBoard[workitems.Item](t, w, "card_create", atlas.ID, map[string]any{
		"title": "Harden rate limiter", "project": atlas.ID, "owner": "self",
	})
	task1 = callDesktopBoard[workitems.Item](t, w, "card_move", atlas.ID, map[string]any{
		"item": task1.ID, "revision": task1.Revision, "status": workitems.InProgress, "owner": "self",
	})
	task1 = callDesktopBoard[workitems.Item](t, w, "card_deliver", atlas.ID, map[string]any{
		"item": task1.ID, "revision": task1.Revision, "text": "Limiter benchmarked.",
	})

	// Save Charter with weekdays 09:00 UTC brief schedule.
	_ = callDesktopBoard[workitems.Charter](t, w, "charter_save", atlas.ID, map[string]any{
		"project":           atlas.ID,
		"expected_revision": 0,
		"lead":              workitems.LeadBot,
		"goal":              "Keep Atlas fast and safe",
		"autonomy":          workitems.AutonomyPropose,
		"brief": workitems.BriefSchedule{
			Enabled:  true,
			Weekdays: []int{1, 2, 3, 4, 5},
			Hour:     9,
			Minute:   0,
			Timezone: "UTC",
		},
	})

	// Fire Monday 09:00 UTC brief schedule -> lead turn posts brief + decision escalation.
	clock.Advance(6 * time.Minute)
	owner.CheckSchedules()

	// The client has three unread notices. Only the review and decision require action.
	w.Await("Client Unread(page:code-assistant) did not reach 3", func() bool {
		return w.Controller.Unread(string(assistant.PageID)) == 3 && len(w.App.Data.Notices) >= 3
	})
	w.App.Navigate(native.ConversationPage)
	inboxLabel := assistantTaskCatalog.In("en", "assistant_contact_activity")
	w.Await("the Inbox did not count the two items awaiting action", func() bool {
		btn := awaitAssistantButton(w, inboxLabel, true)
		return assistantColumnText(w, btn.Bounds, "2")
	})

	// Helper to locate a projected viewmodel.Notice targeting page:code-assistant by NoticePayload.Kind.
	findProjectedNotice := func(wantKind workitems.InboxKind) (int, bool) {
		for i, notice := range w.App.Data.Notices {
			if notice.Target == nil || notice.Target.Page != string(assistant.PageID) {
				continue
			}
			var p workitems.NoticePayload
			if json.Unmarshal(notice.Target.Payload, &p) == nil && p.Kind == string(wantKind) {
				return i, true
			}
		}
		return -1, false
	}

	// Brief links open Reports in the Inbox, scoped to the original project.
	w.App.Navigate(native.ConversationPage)
	w.Await("failed to leave assistant page", func() bool { return w.App.Page == native.ConversationPage })
	briefIdx, ok := findProjectedNotice(workitems.InboxBrief)
	if !ok {
		t.Fatalf("projected brief notice missing from App.Data.Notices: %+v", w.App.Data.Notices)
	}
	if !w.App.OpenNoticeTarget(nil, w.App.Data.Notices[briefIdx]) {
		t.Fatal("OpenNoticeTarget returned false for brief notice")
	}
	w.Await("brief notice did not open Reports for Atlas in the Inbox", func() bool {
		main := assistantMain(w)
		kind, typed := assistantColumnControl(w, main, ui.RoleMenuButton, assistantTaskCatalog.In("en", "assistant_inbox_type"))
		project, scoped := assistantColumnControl(w, main, ui.RoleMenuButton, assistantTaskCatalog.In("en", "assistant_project"))
		return w.App.Page == assistant.PageID && typed && scoped &&
			kind.Value == assistantTaskCatalog.In("en", "assistant_reports") && project.Value == atlas.Name &&
			assistantColumnText(w, main, "Morning brief ready")
	})

	// 3. Clicking Review notice routes via LinkPage to Task Detail modal for #T-1!
	w.App.Navigate(native.ConversationPage)
	w.Await("failed to leave assistant page before review deep link", func() bool { return w.App.Page == native.ConversationPage })
	reviewIdx, ok := findProjectedNotice(workitems.InboxReview)
	if !ok {
		t.Fatalf("projected review notice missing from App.Data.Notices")
	}
	if !w.App.OpenNoticeTarget(nil, w.App.Data.Notices[reviewIdx]) {
		t.Fatal("OpenNoticeTarget returned false for review notice")
	}
	awaitAssistantTaskDetails(w, task1)
	w.Tester.Key(0, ui.KeyEscape)
	w.Await("task modal opened from review notice did not close", func() bool { return assistantTaskModal(w).W == 0 })

	// 4. Clicking Decision notice routes via LinkPage to the original read-only thread, where the
	//    module-origin turn renders as a compact "Daily brief" system line (not a raw prompt bubble)!
	w.App.Navigate(native.ConversationPage)
	w.Await("failed to leave assistant page before decision deep link", func() bool { return w.App.Page == native.ConversationPage })
	decisionIdx, ok := findProjectedNotice(workitems.InboxDecision)
	if !ok {
		t.Fatalf("projected decision notice missing from App.Data.Notices")
	}
	if !w.App.OpenNoticeTarget(nil, w.App.Data.Notices[decisionIdx]) {
		t.Fatal("OpenNoticeTarget returned false for decision notice")
	}
	w.Await("decision notice deep link did not open the read-only Daily brief thread", func() bool {
		if w.App.Page != assistant.PageID {
			return false
		}
		main := assistantMain(w)
		_, readOnly := assistantReadOnlyTranscript(w, main)
		if !readOnly || !assistantColumnText(w, assistantHeader(w), assistantBotNavName) {
			return false
		}
		sawDailyBriefMarker := false
		for _, entry := range w.Tester.AccessAll() {
			if entry.Offscreen || entry.Bounds.W <= 0 || entry.Bounds.H <= 0 {
				continue
			}
			cx := entry.Bounds.X + entry.Bounds.W/2
			cy := entry.Bounds.Y + entry.Bounds.H/2
			if cx >= main.X && cx <= main.X+main.W && cy >= main.Y && cy <= main.Y+main.H {
				if strings.HasPrefix(entry.Name, "Daily brief") {
					sawDailyBriefMarker = true
				}
			}
		}
		if !sawDailyBriefMarker {
			return false
		}
		// Internal wake prompt must NOT be rendered as a user message bubble!
		for _, text := range w.Tester.Texts() {
			if strings.Contains(text, "Prepare the scheduled daily brief") {
				return false
			}
		}
		return true
	})

	// 5. Accepting #T-1 and resolving brief + decision items resolves all H3 notices -> Client Unread drops to 0!
	_ = callDesktopBoard[workitems.Item](t, w, "card_accept", atlas.ID, map[string]any{
		"item": task1.ID, "revision": task1.Revision, "note": "Shipped.",
	})
	inboxResp := callDesktopBoard[struct {
		Inbox []workitems.InboxItem `json:"inbox"`
	}](t, w, "inbox_list", atlas.ID, map[string]any{"project": atlas.ID, "include_closed": false})
	for _, it := range inboxResp.Inbox {
		_ = callDesktopBoard[workitems.InboxItem](t, w, "inbox_resolve", atlas.ID, map[string]any{
			"id": it.ID, "state": workitems.InboxResolved,
		})
	}
	w.Await("resolving all inbox items did not clear Client Unread(page:code-assistant) and the Inbox badge", func() bool {
		if w.Controller.Unread(string(assistant.PageID)) != 0 {
			return false
		}
		btn := awaitAssistantButton(w, inboxLabel, true)
		return !assistantColumnText(w, btn.Bounds, "3") &&
			!assistantColumnText(w, btn.Bounds, "2") &&
			!assistantColumnText(w, btn.Bounds, "1")
	})
}
