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
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestAssistantProjectActivityAndInboxFilters(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript(nodetest.Step{})
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	// An enabled provider is sufficient for a first reply before the user
	// has saved Node defaults or opened a Sailry session.
	nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1600, 920)

	projAlpha := w.CreateProject("Atlas API", t.TempDir())
	projBeta := w.CreateProject("Beacon UI", t.TempDir())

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

	openAssistantSidebar(w, "Board")
	awaitAssistantBoardOnly(w)

	// The native project is listed immediately and saves its own goal.
	openAssistantProjectSettings(w, projAlpha.Name)
	setupLabel := assistantTaskCatalog.In("en", "assistant_project_settings")
	charterDialog := func() ui.Rect {
		d, _ := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, setupLabel)
		return d.Bounds
	}
	w.Await("charter setup dialog did not open", func() bool { return charterDialog().W > 0 })
	fillAssistantTaskField(w, charterDialog, assistantTaskCatalog.In("en", "assistant_charter_goal"), "Keep P99 under 50ms")
	clickAssistantTaskFormButton(w, charterDialog, assistantTaskCatalog.In("en", "assistant_task_save"))

	w.Await("project settings did not save the goal and close over the board", func() bool {
		c, ok, err := store.ReadCharter(projAlpha.ID)
		return err == nil && ok && c.Goal == "Keep P99 under 50ms" && charterDialog().W == 0 &&
			assistantBoardVisible(w, assistantMain(w))
	})

	const reportTitle = "API latency above target"
	if _, _, _, err := store.PostReport(workitems.Report{
		Project: projAlpha.ID, Kind: workitems.ReportKindBrief, Health: workitems.HealthAtRisk, Summary: reportTitle,
		Done: []string{"Added benchmarks"}, Doing: []string{"Caching queries"}, Risks: []string{"DB pool saturation"},
		Next: []string{"Roll out pool fix"}, Items: []uint64{taskAlpha.ID},
	}, false); err != nil {
		t.Fatal(err)
	}
	callDesktopBoard[workitems.Charter](t, w, "charter_save", projBeta.ID, map[string]any{
		"project": projBeta.ID, "expected_revision": 0, "lead": workitems.LeadBot,
		"goal": "Prepare the launch", "autonomy": workitems.AutonomyPropose,
	})
	const otherReport = "Beacon launch is on track"
	if _, _, _, err := store.PostReport(workitems.Report{
		Project: projBeta.ID, Kind: workitems.ReportKindBrief, Health: workitems.HealthOnTrack, Summary: otherReport,
	}, false); err != nil {
		t.Fatal(err)
	}
	const question = "Enable read replica tonight?"
	if _, _, err := store.UpsertInboxItem(workitems.InboxItem{
		Project: projAlpha.ID, Kind: workitems.InboxDecision, Key: "replica", Title: question,
		Options: []string{"Enable now", "Wait for QA"},
	}); err != nil {
		t.Fatal(err)
	}
	main := func() ui.Rect { return assistantMain(w) }
	label := func(key string) string { return assistantTaskCatalog.In("en", key) }
	// Pending lists what needs the owner; All adds the recorded reports.
	w.Click(awaitAssistantButton(w, label("assistant_contact_activity"), true))
	w.Await("Pending did not list the decision and the review without the reports", func() bool {
		return assistantColumnText(w, main(), question) && assistantColumnText(w, main(), taskAlpha.Title) && !assistantColumnText(w, main(), reportTitle)
	})
	chooseAssistantInboxSegment(w, true)
	w.Await("the new report and decision were not projected", func() bool {
		return assistantColumnText(w, main(), reportTitle) && assistantColumnText(w, main(), otherReport) && assistantColumnText(w, main(), question)
	})
	alpha := awaitAssistantTaskControl(w, func() ui.Rect { return assistantSidebar(assistantMain(w)) }, ui.RoleDisclosure, projAlpha.Name)
	healthLabel := label("assistant_health_at_risk")
	var mark ui.Rect
	w.Await("the native Atlas project row did not show its health mark", func() bool {
		var found bool
		mark, found = assistantTextBounds(w, alpha.Bounds, healthLabel)
		return found && mark.W == 6 && mark.H == 6
	})
	w.Tester.Move(mark.X+mark.W/2, mark.Y+mark.H/2)
	w.Await("the Atlas health mark did not show its at-risk tooltip", func() bool {
		_, found := w.Tester.AccessByRole(ui.RoleTooltip, healthLabel)
		return found
	})
	chooseAssistantInboxFilter(w, label("assistant_project"), projAlpha.Name)
	w.Await("the Inbox did not filter reports to the chosen project", func() bool {
		return assistantColumnText(w, main(), reportTitle) && !assistantColumnText(w, main(), otherReport)
	})

	chooseAssistantInboxFilter(w, label("assistant_inbox_type"), label("assistant_reports"))
	w.Await("the Reports list did not place the brief's notice and evidence in one row", func() bool {
		count := 0
		for _, entry := range w.Tester.AccessAll() {
			if entry.Role == ui.RoleButton && entry.Name == reportTitle && !entry.Offscreen && inAssistantColumn(main(), entry.Bounds) {
				count++
			}
		}
		return count == 1 && !assistantColumnText(w, main(), question)
	})
	selectAssistantInboxRow(w, reportTitle)
	w.Await("the selected report did not show its evidence", func() bool {
		return assistantColumnText(w, main(), "Added benchmarks") && assistantColumnText(w, main(), "DB pool saturation")
	})
	w.Click(awaitAssistantTaskControl(w, main, ui.RoleButton, label("assistant_inbox_open_task")))
	awaitAssistantTaskDetails(w, taskAlpha)
	w.Tester.Key(0, ui.KeyEscape)
	w.Await("task modal did not close", func() bool { return assistantTaskModal(w).W == 0 })
	w.Click(awaitAssistantButton(w, "Board", true))
	chooseAssistantProjectFilter(w, projAlpha.Name)
	w.Await("the board did not filter cards to Atlas API", func() bool {
		main, _ := assistantColumns(w)
		return assistantBoardVisible(w, main) &&
			assistantColumnText(w, main, taskAlpha.Title) &&
			!assistantColumnText(w, main, taskBeta.Title)
	})

	w.Click(awaitAssistantButton(w, label("assistant_contact_activity"), true))
	chooseAssistantInboxFilter(w, label("assistant_inbox_type"), label("assistant_inbox_all_types"))
	w.Await("All did not include the decision, review, and report", func() bool {
		return assistantColumnText(w, main(), question) && assistantColumnText(w, main(), taskAlpha.Title) && assistantColumnText(w, main(), reportTitle)
	})
	chooseAssistantInboxFilter(w, label("assistant_inbox_type"), label("assistant_contact_progress"))
	w.Await("project task progress did not isolate the selected project's timeline", func() bool {
		return assistantColumnText(w, main(), taskAlpha.Title) && !assistantColumnText(w, main(), taskBeta.Title) &&
			!assistantColumnText(w, main(), question) && !assistantColumnText(w, main(), reportTitle)
	})
	chooseAssistantInboxFilter(w, label("assistant_inbox_type"), label("assistant_inbox_all_types"))
	chooseAssistantInboxSegment(w, false)
	w.Await("Pending did not show the review and decision", func() bool {
		return assistantColumnText(w, main(), question) && assistantColumnText(w, main(), taskAlpha.Title) && !assistantColumnText(w, main(), reportTitle)
	})
	selectAssistantInboxRow(w, taskAlpha.Title)
	w.Click(awaitAssistantTaskControl(w, main, ui.RoleButton, label("assistant_inbox_open_task")))
	awaitAssistantTaskDetails(w, taskAlpha)
	w.Tester.Key(0, ui.KeyEscape)
	w.Await("review did not close", func() bool { return assistantTaskModal(w).W == 0 })
	chooseAssistantInboxSegment(w, true)
	chooseAssistantInboxFilter(w, label("assistant_inbox_type"), label("assistant_reports"))
	w.Await("report filter did not isolate reports", func() bool {
		return assistantColumnText(w, main(), reportTitle) && !assistantColumnText(w, main(), question)
	})
	selectAssistantInboxRow(w, reportTitle)
	w.Click(awaitAssistantTaskControl(w, main, ui.RoleButton, label("assistant_inbox_resolve")))
	w.Await("handling the brief did not resolve its notice and retain its report", func() bool {
		items, err := store.ListInbox(projAlpha.ID, true)
		return err == nil && slices.ContainsFunc(items, func(item workitems.InboxItem) bool {
			return item.Kind == workitems.InboxBrief && item.Title == reportTitle && item.State == workitems.InboxResolved
		}) && assistantColumnText(w, main(), reportTitle)
	})
	chooseAssistantInboxFilter(w, label("assistant_inbox_type"), label("assistant_issues"))
	w.Await("empty Issues filter displayed unrelated rows", func() bool {
		return assistantColumnText(w, main(), label("assistant_inbox_nothing")) && !assistantColumnText(w, main(), reportTitle)
	})
	chooseAssistantInboxFilter(w, label("assistant_inbox_type"), label("assistant_inbox_all_types"))
	chooseAssistantInboxSegment(w, false)
	selectAssistantInboxRow(w, question)
	w.Click(awaitAssistantTaskControl(w, main, ui.RoleButton, "Enable now"))
	w.Click(awaitAssistantTaskControl(w, main, ui.RoleButton, label("assistant_inbox_confirm")))
	w.Await("the owner's decision did not start a single Sailry turn and clear the open question", func() bool {
		items, err := store.ListInbox(projAlpha.ID, false)
		if err != nil || slices.ContainsFunc(items, func(it workitems.InboxItem) bool { return it.Kind == workitems.InboxDecision }) {
			return false
		}
		for _, session := range w.Controller.Snapshot().Sessions {
			a := session.Association
			if a == nil || a.Namespace != "sailry-code" || a.Kind != view.GroupChatAssociationKind || a.ID != "sailry" || session.Activity.Run == nil || session.Activity.Run.Status != protocol.ConversationStatusCompleted {
				continue
			}
			page, err := w.Controller.ReadConversation(w.Ctx, session.ID, nil)
			if err != nil || len(page.Page.Runs) != 1 {
				return false
			}
			for _, entry := range page.Page.Entries {
				if entry.Author != "user" {
					continue
				}
				for _, part := range entry.Parts {
					if part.Kind != "text" {
						continue
					}
					text, ok := nodetest.Payload[string](part.Data)
					if !ok {
						obj, _ := nodetest.Payload[struct {
							Text string `json:"text"`
						}](part.Data)
						text = obj.Text
					}
					if strings.Contains(text, question) && strings.Contains(text, "Enable now") {
						return len(script.Requests()) == 1
					}
				}
			}
		}
		return false
	})
}

func TestAssistantHistoricalWorkSessionsOpenByID(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript(nodetest.Step{}, nodetest.Step{}, nodetest.Step{}, nodetest.Step{})
	type historicalThread struct {
		title   string
		session protocol.SessionID
	}
	var threads []historicalThread
	// Create genuine transcripts on Harness before installing Work's history-only policy.
	t.Run("existing profile", func(t *testing.T) {
		owner := nodetest.Start(t, profile, script, node.Options{})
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

		const historicalID = "00112233445566778899aabbccddeeff"
		for _, tc := range []struct {
			title       string
			association view.ConversationAssociation
			executor    string
			id          string
		}{
			{"Legacy squad", view.ConversationAssociation{Namespace: "sailry-code", Kind: "assistant", ID: "team:" + teamID.String()}, "team", teamID.String()},
			{"Legacy role", view.ConversationAssociation{Namespace: "sailry-code", Kind: "assistant", ID: "role:" + roleID.String()}, "role", roleID.String()},
			{"Named meeting", view.ConversationAssociation{Namespace: "sailry-code", Kind: view.NamedGroupChatAssociationKind, ID: "group:" + historicalID, Members: &view.GroupChatMembers{Roles: []protocol.RoleID{roleID}}}, "", ""},
			{"Private Bot", view.ConversationAssociation{Namespace: "sailry-code", Kind: view.BotAssociationKind, ID: "bot:" + historicalID}, "", ""},
		} {
			in := map[string]any{"config": cfg, "title": tc.title, "use_explicit_config": true, "association": tc.association,
				"message": protocol.ConversationInput{Text: tc.title + " transcript"}}
			if tc.executor != "" {
				in["execution"] = "team"
				in[tc.executor] = map[string]any{"id": tc.id, "revision": 1}
			}
			turn := support.Result[protocol.QueuedTurn](t, w.Do(nodetest.DecodeCommand(t, "start_session", in)))
			threads = append(threads, historicalThread{tc.title, turn.Session})
		}
		w.Await("historical transcripts were not stored", func() bool {
			sessions := w.Controller.Snapshot().Sessions
			return len(sessions) == len(threads) && !slices.ContainsFunc(sessions, func(s protocol.Session) bool {
				return s.Activity.Run == nil || s.Activity.Run.Status != protocol.ConversationStatusCompleted
			})
		})

	})
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1600, 920)
	store := workitems.NewStore(profile)
	for _, tc := range threads {
		if _, _, err := store.UpsertInboxItem(workitems.InboxItem{
			Kind: workitems.InboxBlocked, Key: tc.session.String(), Session: tc.session, Title: tc.title,
		}); err != nil {
			t.Fatal(err)
		}
	}
	openAssistantSidebar(w, "Board")
	for _, tc := range threads {
		w.Click(awaitAssistantButton(w, assistantTaskCatalog.In("en", "assistant_contact_activity"), true))
		selectAssistantInboxRow(w, tc.title)
		w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleButton, assistantTaskCatalog.In("en", "assistant_inbox_open_conversation")))
		w.Await("did not open read-only "+tc.title+" by ID", func() bool {
			log, readOnly := assistantReadOnlyTranscript(w, assistantMain(w))
			_, observed := w.Controller.Conversation(tc.session)
			return readOnly && observed && assistantColumnText(w, assistantRecipientHeader(w), assistantBotNavName) &&
				assistantColumnText(w, log.Bounds, tc.title+" transcript")
		})
	}
	if got := len(script.Requests()); got != len(threads) {
		t.Fatalf("viewing historical threads generated model calls: got %d for %d saved threads", got, len(threads))
	}
}
