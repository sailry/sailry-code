package codedesktop_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestAssistantCommandCenterSetupProjectTabsInboxAndOverview(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript(
		nodetest.Step{
			ID:   "lead-brief",
			Tool: "post_project_report",
			Arguments: nodetest.Arguments(map[string]any{
				"kind": "brief", "health": "at_risk", "summary": "API latency above target",
				"done": []string{"Added benchmarks"}, "doing": []string{"Caching queries"},
				"risks": []string{"DB pool saturation"}, "next": []string{"Roll out pool fix"},
				"items": []uint64{1},
			}),
		},
		nodetest.Step{
			ID:   "lead-esc",
			Tool: "escalate_to_owner",
			Arguments: nodetest.Arguments(map[string]any{
				"kind": "decision", "title": "Enable read replica tonight?",
				"body": "Reduces primary load by 40%.", "options": []string{"Enable now", "Wait for QA"},
				"item": 1,
			}),
		},
		nodetest.Step{},
		nodetest.Step{},
	)
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1600, 920)

	projAlpha := w.CreateProject("Atlas API", t.TempDir())
	projBeta := w.CreateProject("Beacon UI", t.TempDir())

	roleID := protocol.NewRoleID()
	teamID := nativeprotocol.TeamID(protocol.NewRoleID())
	w.Do(nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{
			"id": roleID, "key": "sre", "name": "SRE Lead", "revision": 0,
			"description": "Monitors reliability.", "read_only": false, "skills": []string{}, "instructions": "",
		},
	}))
	w.Do(nodetest.DecodeCommand(t, "put_team", map[string]any{
		"expected_revision": 0,
		"team": map[string]any{
			"id": teamID, "key": "platform", "name": "Platform Team", "revision": 0,
			"description": "Owns Atlas API.", "instructions": "", "members": []protocol.RoleID{roleID},
		},
	}))

	store := workitems.NewStore(profile)
	taskAlpha, err := store.Create(workitems.Draft{
		Title: "Optimize connection pool", Node: owner.ID(), Project: projAlpha.ID, Owner: "self",
	})
	if err != nil {
		t.Fatal(err)
	}
	taskAlpha, err = store.Move(taskAlpha.ID, taskAlpha.Revision, workitems.InProgress)
	if err != nil {
		t.Fatal(err)
	}
	taskAlpha, err = store.Deliver(taskAlpha.ID, taskAlpha.Revision, "Pool tuned and benchmarked.")
	if err != nil {
		t.Fatal(err)
	}
	taskBeta, err := store.Create(workitems.Draft{
		Title: "Polish landing hero", Node: owner.ID(), Project: projBeta.ID, Owner: "self",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Navigate to Assistant: Board remains initial default view.
	w.App.Navigate(assistant.PageID)
	awaitAssistantBoardOnly(w)

	// 2. Open the project from the navigation: it is listed in the default
	// mode and keeps it as its charter once opened. Its settings set the goal.
	w.Click(awaitAssistantButton(w, projAlpha.Name, true))
	setupLabel := assistantTaskCatalog.In("en", "assistant_project_settings")
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleButton, setupLabel))
	charterDialog := func() ui.Rect {
		d, _ := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, setupLabel)
		return d.Bounds
	}
	w.Await("charter setup dialog did not open", func() bool { return charterDialog().W > 0 })
	fillAssistantTaskField(w, charterDialog, assistantTaskCatalog.In("en", "assistant_charter_goal"), "Keep P99 under 50ms")
	clickAssistantTaskFormButton(w, charterDialog, assistantTaskCatalog.In("en", "assistant_task_save"))

	// Saving opens Project View on Lead tab with Project Lead Inspector visible!
	w.Await("saving charter did not open Project Lead view and inspector", func() bool {
		if charterDialog().W > 0 {
			return false
		}
		main, details := assistantColumns(w)
		_, composing := assistantComposer(w, main)
		return composing && details.W > 0 &&
			assistantColumnText(w, assistantHeader(w), projAlpha.Name) &&
			assistantColumnText(w, details, "Keep P99 under 50ms") &&
			assistantColumnText(w, details, taskAlpha.Title)
	})

	// 3. Send a message in Lead chat so lead posts a brief report & decision escalation.
	editor, ok := assistantComposer(w, assistantMain(w))
	if !ok {
		t.Fatal("lead chat composer missing")
	}
	w.Click(editor)
	w.Tester.Type("Post a brief and ask about the replica.")
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	w.Await("lead turn did not finish and post report + escalation", func() bool {
		reps, _ := store.ListReports(projAlpha.ID, 5)
		inb, _ := store.ListInbox(projAlpha.ID, false)
		return len(script.Requests()) >= 1 && len(reps) == 1 && len(inb) >= 3 // review + brief + decision
	})

	// 4. Switch to Reports tab -> the latest report starts open -> click #T-1 task chip -> Task Detail modal opens!
	reportsTab := awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleRadio, assistantTaskCatalog.In("en", "assistant_project_tab_reports"))
	w.Click(reportsTab)
	w.Await("the latest report did not show Done/Doing/Risks/Next and task chip", func() bool {
		main := assistantMain(w)
		return assistantColumnText(w, main, "Added benchmarks") &&
			assistantColumnText(w, main, "DB pool saturation") &&
			assistantColumnText(w, main, assistantItemNumber(taskAlpha))
	})
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleButton, assistantItemNumber(taskAlpha)))
	awaitAssistantTaskDetails(w, taskAlpha)
	w.Tester.Key(0, ui.KeyEscape)
	w.Await("task modal did not close", func() bool { return assistantTaskModal(w).W == 0 })

	// 5. Switch to Board tab -> locked to Atlas API (shows taskAlpha, NOT taskBeta!).
	boardTab := awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleRadio, assistantTaskCatalog.In("en", "assistant_project_tab_board"))
	w.Click(boardTab)
	w.Await("project Board tab did not lock to Atlas API", func() bool {
		main, _ := assistantColumns(w)
		return assistantBoardVisible(w, main) &&
			assistantColumnText(w, main, taskAlpha.Title) &&
			!assistantColumnText(w, main, taskBeta.Title)
	})

	// 6. Open Inbox -> filter by Decision -> click option chip "Enable now" -> submits directly to Lead chat and resolves item!
	w.Click(awaitAssistantButton(w, assistantTaskCatalog.In("en", "assistant_inbox"), true))
	w.Await("inbox did not render decision, review, and brief items", func() bool {
		main := assistantMain(w)
		return assistantColumnText(w, main, "Enable read replica tonight?") &&
			assistantColumnText(w, main, taskAlpha.Title) &&
			assistantColumnText(w, main, "API latency above target")
	})
	decisionFilter := awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleRadio, assistantTaskCatalog.In("en", "assistant_inbox_kind_decision"))
	w.Click(decisionFilter)
	w.Await("decision filter did not narrow inbox items", func() bool {
		main := assistantMain(w)
		return assistantColumnText(w, main, "Enable read replica tonight?") &&
			!assistantColumnText(w, main, taskAlpha.Title)
	})
	reqsBeforeOption := len(script.Requests())
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleButton, "Enable now"))
	w.Await("clicking decision option chip did not submit turn to Lead chat and resolve item", func() bool {
		if len(script.Requests()) <= reqsBeforeOption {
			return false
		}
		inb, err := store.ListInbox(projAlpha.ID, false)
		if err != nil {
			return false
		}
		for _, it := range inb {
			if it.Kind == workitems.InboxDecision {
				return false
			}
		}
		return assistantColumnText(w, assistantMain(w), assistantTaskCatalog.In("en", "assistant_inbox_empty"))
	})

	// 6b. In Inbox: click Review item -> opens Task Detail modal; resolve Brief item -> clears from open Inbox!
	reviewFilter := awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleRadio, assistantTaskCatalog.In("en", "assistant_inbox_kind_review"))
	w.Click(reviewFilter)
	reviewRow := awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleButton, taskAlpha.Title)
	w.Click(reviewRow)
	awaitAssistantTaskDetails(w, taskAlpha)
	w.Tester.Key(0, ui.KeyEscape)
	w.Await("task modal opened from inbox did not close", func() bool { return assistantTaskModal(w).W == 0 })

	briefFilter := awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleRadio, assistantTaskCatalog.In("en", "assistant_inbox_kind_brief"))
	w.Click(briefFilter)
	// Handled shows on the row's hover or keyboard focus.
	resolveBtn := revealAssistantRowAction(w, assistantTaskCatalog.In("en", "assistant_inbox_resolve"))
	w.Click(resolveBtn)
	w.Await("resolving brief inbox item did not show empty state for Brief filter", func() bool {
		main := assistantMain(w)
		return assistantColumnText(w, main, assistantTaskCatalog.In("en", "assistant_inbox_empty"))
	})

	// 7. Open Overview -> Atlas API card shows health, status, open inbox count, lane counts -> clicking opens Project View -> settings dialog works.
	w.Click(awaitAssistantButton(w, assistantTaskCatalog.In("en", "assistant_overview"), true))
	w.Await("overview card did not display Atlas API status and health", func() bool {
		main := assistantMain(w)
		return assistantColumnText(w, main, projAlpha.Name) &&
			assistantColumnText(w, main, "API latency above target") &&
			assistantColumnText(w, main, assistantTaskCatalog.In("en", "assistant_health_at_risk"))
	})
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleButton, projAlpha.Name))
	w.Await("clicking overview card did not open Project View", func() bool {
		main, details := assistantColumns(w)
		_, composing := assistantComposer(w, main)
		return composing && details.W > 0 && assistantColumnText(w, assistantHeader(w), projAlpha.Name)
	})
	settingsLabel := assistantTaskCatalog.In("en", "assistant_project_settings")
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleButton, settingsLabel))
	w.Await("project settings dialog did not open with saved goal", func() bool {
		d, ok := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, settingsLabel)
		if !ok || d.Bounds.W <= 0 {
			return false
		}
		goalField, hasGoal := assistantColumnControl(w, d.Bounds, ui.RoleTextField, assistantTaskCatalog.In("en", "assistant_charter_goal"))
		return hasGoal && goalField.Value == "Keep P99 under 50ms"
	})
	w.Tester.Key(0, ui.KeyEscape)
	w.Await("project settings dialog did not close", func() bool {
		_, ok := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, settingsLabel)
		return !ok
	})
}

func TestAssistantDecisionOptionRedirectsToNewLeadAfterLeadChange(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript(
		nodetest.Step{
			ID:   "old-lead-decision",
			Tool: "escalate_to_owner",
			Arguments: nodetest.Arguments(map[string]any{
				"kind": "decision", "title": "Enable read replica tonight?",
				"body": "Reduces primary load by 40%.", "options": []string{"Enable now", "Wait for QA"},
			}),
		},
		nodetest.Step{},
		nodetest.Step{},
		nodetest.Step{},
	)
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1600, 920)

	proj := w.CreateProject("Atlas API", t.TempDir())
	roleA := protocol.NewRoleID()
	roleB := protocol.NewRoleID()
	w.Do(nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{
			"id": roleA, "key": "lead_a", "name": "Lead Alpha", "revision": 0,
			"description": "Original lead.", "read_only": false, "skills": []string{}, "instructions": "",
		},
	}))
	w.Do(nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{
			"id": roleB, "key": "lead_b", "name": "Lead Beta", "revision": 0,
			"description": "Replacement lead.", "read_only": false, "skills": []string{}, "instructions": "",
		},
	}))

	store := workitems.NewStore(profile)
	ch, err := store.SaveCharter(workitems.Charter{
		Project:  proj.ID,
		Lead:     "role:" + roleA.String(),
		Goal:     "Keep API healthy",
		Autonomy: workitems.AutonomyPropose,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Open Atlas API Lead chat as Lead Alpha and send a turn so Alpha binds its lead session and raises a decision.
	w.App.Navigate(assistant.PageID)
	w.Click(awaitAssistantButton(w, proj.Name, true))
	var editor ui.AccessInfo
	w.Await("Lead Alpha composer did not open", func() bool {
		var ok bool
		editor, ok = assistantComposer(w, assistantMain(w))
		return ok && !editor.Disabled
	})
	w.Click(editor)
	w.Tester.Type("Raise the replica decision.")
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))

	var oldLeadSession nativeprotocol.SessionID
	w.Await("Lead Alpha did not bind session and raise decision item", func() bool {
		cur, ok, err := store.ReadCharter(proj.ID)
		if err != nil || !ok || cur.Session == (nativeprotocol.SessionID{}) {
			return false
		}
		inb, err := store.ListInbox(proj.ID, false)
		if err != nil {
			return false
		}
		for _, it := range inb {
			if it.Kind == workitems.InboxDecision && it.Session == cur.Session {
				oldLeadSession = cur.Session
				ch = cur
				return true
			}
		}
		return false
	})

	// 2. Change project lead from Lead Alpha to Lead Beta (retiring oldLeadSession).
	if _, err := store.SaveCharter(workitems.Charter{
		Project:  proj.ID,
		Lead:     "role:" + roleB.String(),
		Goal:     ch.Goal,
		Autonomy: ch.Autonomy,
	}, ch.Revision); err != nil {
		t.Fatal(err)
	}
	w.Await("Lead Beta chat did not appear after lead change", func() bool {
		_, details := assistantColumns(w)
		return details.W > 0 && assistantColumnText(w, details, "Lead Beta")
	})

	// Send one message in Lead Beta chat so Lead Beta binds its new lead session.
	w.Await("Lead Beta composer did not open", func() bool {
		var ok bool
		editor, ok = assistantComposer(w, assistantMain(w))
		return ok && !editor.Disabled
	})
	w.Click(editor)
	w.Tester.Type("Take over Atlas API.")
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))

	var newLeadSession nativeprotocol.SessionID
	w.Await("Lead Beta did not bind a new lead session", func() bool {
		cur, ok, err := store.ReadCharter(proj.ID)
		if err != nil || !ok || cur.Session == (nativeprotocol.SessionID{}) || cur.Session == oldLeadSession {
			return false
		}
		for _, s := range w.Controller.Snapshot().Sessions {
			if s.ID == cur.Session && s.Activity.Run != nil && s.Activity.Run.Status == protocol.ConversationStatusCompleted {
				newLeadSession = cur.Session
				return true
			}
		}
		return false
	})

	oldHistBefore, err := w.Controller.ReadConversation(w.Ctx, oldLeadSession, nil)
	if err != nil {
		t.Fatal(err)
	}

	// 3. Open Inbox and click "Enable now" on the decision originally raised by retired Lead Alpha.
	w.Click(awaitAssistantButton(w, assistantTaskCatalog.In("en", "assistant_inbox"), true))
	optBtn := awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleButton, "Enable now")
	w.Click(optBtn)

	// Decision closes and the reply with original question context arrives in NEW Lead Beta's session.
	w.Await("decision option reply did not redirect to new Lead Beta session and close item", func() bool {
		inb, err := store.ListInbox(proj.ID, false)
		if err != nil || len(inb) != 0 {
			return false
		}
		h, err := w.Controller.ReadConversation(w.Ctx, newLeadSession, nil)
		if err != nil {
			return false
		}
		return len(h.Page.Runs) >= 2 && h.Page.Runs[len(h.Page.Runs)-1].Status == protocol.ConversationStatusCompleted
	})

	newHist, err := w.Controller.ReadConversation(w.Ctx, newLeadSession, nil)
	if err != nil {
		t.Fatal(err)
	}
	var newUserTexts []string
	for _, entry := range newHist.Page.Entries {
		if entry.Author != "user" {
			continue
		}
		for _, part := range entry.Parts {
			if part.Kind != "text" {
				continue
			}
			if txt, ok := nodetest.Payload[string](part.Data); ok && txt != "" {
				newUserTexts = append(newUserTexts, txt)
			} else if obj, ok := nodetest.Payload[struct {
				Text string `json:"text"`
			}](part.Data); ok && obj.Text != "" {
				newUserTexts = append(newUserTexts, obj.Text)
			}
		}
	}
	wantReply := "Regarding: Enable read replica tonight?\nEnable now"
	if !slices.Contains(newUserTexts, wantReply) {
		t.Fatalf("new lead session user turns %q (runs=%d entries=%+v) did not contain redirected contextual reply %q", newUserTexts, len(newHist.Page.Runs), newHist.Page.Entries, wantReply)
	}

	// Retired Lead Alpha session must NOT receive any new runs!
	oldHistAfter, err := w.Controller.ReadConversation(w.Ctx, oldLeadSession, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(oldHistAfter.Page.Runs) != len(oldHistBefore.Page.Runs) {
		t.Fatalf("retired lead session received a turn after lead change: runs %d -> %d", len(oldHistBefore.Page.Runs), len(oldHistAfter.Page.Runs))
	}
}

func TestAssistantLegacyTeamAndRoleSessionHidesNewChatHeader(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript(nodetest.Step{}, nodetest.Step{})
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	cfg := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1600, 920)

	roleID := protocol.NewRoleID()
	teamID := nativeprotocol.TeamID(protocol.NewRoleID())
	w.Do(nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{
			"id": roleID, "key": "reviewer", "name": "Legacy Reviewer", "revision": 0,
			"description": "Reviews code.", "read_only": false, "skills": []string{}, "instructions": "",
		},
	}))
	w.Do(nodetest.DecodeCommand(t, "put_team", map[string]any{
		"expected_revision": 0,
		"team": map[string]any{
			"id": teamID, "key": "core", "name": "Legacy Core Team", "revision": 0,
			"description": "Legacy team.", "instructions": "", "members": []protocol.RoleID{roleID},
		},
	}))

	// Pre-seed one legacy team session and one legacy role session on the Node.
	teamSess := support.Result[protocol.QueuedTurn](t, w.Do(nodetest.DecodeCommand(t, "start_session", map[string]any{
		"config": cfg, "title": "Legacy Team Thread", "use_explicit_config": true,
		"execution":   "team",
		"team":        map[string]any{"id": teamID, "revision": 1},
		"message":     protocol.ConversationInput{Text: "Legacy team message"},
		"association": view.ConversationAssociation{Namespace: "sailry-code", Kind: "assistant", ID: "team:" + teamID.String()},
	}))).Session
	roleSess := support.Result[protocol.QueuedTurn](t, w.Do(nodetest.DecodeCommand(t, "start_session", map[string]any{
		"config": cfg, "title": "Legacy Role Thread", "use_explicit_config": true,
		"execution":   "team",
		"role":        map[string]any{"id": roleID, "revision": 1},
		"message":     protocol.ConversationInput{Text: "Legacy role message"},
		"association": view.ConversationAssociation{Namespace: "sailry-code", Kind: "assistant", ID: "role:" + roleID.String()},
	}))).Session
	w.Await("seeded legacy sessions did not finish initial turns", func() bool {
		var gotTeam, gotRole bool
		for _, s := range w.Controller.Snapshot().Sessions {
			if s.ID == teamSess && s.Activity.Run != nil && s.Activity.Run.Status == protocol.ConversationStatusCompleted {
				gotTeam = true
			}
			if s.ID == roleSess && s.Activity.Run != nil && s.Activity.Run.Status == protocol.ConversationStatusCompleted {
				gotRole = true
			}
		}
		return gotTeam && gotRole
	})

	// Expose both legacy sessions through stored Inbox rows so clicking opens them by exact session ID.
	store := workitems.NewStore(profile)
	if _, _, err := store.UpsertInboxItem(workitems.InboxItem{
		Kind: workitems.InboxBlocked, Key: "legacy-team", Session: teamSess, Title: "Open legacy team thread",
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.UpsertInboxItem(workitems.InboxItem{
		Kind: workitems.InboxBlocked, Key: "legacy-role", Session: roleSess, Title: "Open legacy role thread",
	}); err != nil {
		t.Fatal(err)
	}

	w.App.Navigate(assistant.PageID)
	for _, tc := range []struct {
		rowTitle   string
		headerName string
		message    string
	}{
		{"Open legacy team thread", "Legacy Core Team", "Legacy team message"},
		{"Open legacy role thread", "Legacy Reviewer", "Legacy role message"},
	} {
		w.Click(awaitAssistantButton(w, assistantTaskCatalog.In("en", "assistant_inbox"), true))
		w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleButton, tc.rowTitle))
		w.Await("legacy session "+tc.headerName+" did not open by exact ID", func() bool {
			main := assistantMain(w)
			return assistantShowsConversation(w, main) &&
				assistantColumnText(w, assistantRecipientHeader(w), tc.headerName) &&
				assistantColumnText(w, main, tc.message)
		})
		if btn, shown := assistantHeaderButton(w, "chat_new"); shown {
			t.Fatalf("legacy %s conversation must hide New chat header button, got %+v", tc.headerName, btn)
		}
	}

	// A Bot's chat is one continuous conversation: no New chat either.
	w.Click(awaitAssistantButton(w, assistantTaskCatalog.In("en", "assistant_bot"), true))
	w.Await("Bot conversation did not open", func() bool {
		return assistantShowsConversation(w, assistantMain(w)) && strings.TrimSpace(support.Label("chat_new")) != ""
	})
	if btn, shown := assistantHeaderButton(w, "chat_new"); shown {
		t.Fatalf("a Bot conversation must hide New chat, got %+v", btn)
	}
}
