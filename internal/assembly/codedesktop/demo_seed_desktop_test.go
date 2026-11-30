package codedesktop_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

// TestDemoSeedDesktopChecklist opens Work in both demo locales and answers a
// seeded inbox decision through the shared Sailry conversation.
func TestDemoSeedDesktopChecklist(t *testing.T) {
	for _, tc := range []struct {
		locale         string
		wantBeacon     string
		wantHarbor     string
		wantOption     string
		absentNavItems []string
	}{
		{
			locale:         "zh-CN",
			wantBeacon:     "灯塔文档",
			wantHarbor:     "星港接口",
			wantOption:     "方案 A",
			absentNavItems: []string{"总览", "团队", "角色", "设计负责人", "平台负责人", "版本发布协作群"},
		},
		{
			locale:         "en",
			wantBeacon:     "Beacon Docs",
			wantHarbor:     "Harbor API",
			wantOption:     "Option A",
			absentNavItems: []string{"Overview", "Teams", "Roles", "Design Lead", "Platform Lead", "Release Coordination"},
		},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			root := t.TempDir()
			profile := filepath.Join(root, "profile")
			projectRoot := filepath.Join(root, "projects")
			if err := os.MkdirAll(profile, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(projectRoot, 0o700); err != nil {
				t.Fatal(err)
			}

			script := nodetest.NewScript(nodetest.Step{}, nodetest.Step{})
			owner := nodetest.Start(t, profile, script, node.Options{
				Assembly:    codehost.Assembly(),
				ProjectRoot: projectRoot,
			})
			t.Cleanup(func() {
				if err := owner.Stop(context.Background()); err != nil {
					t.Error(err)
				}
			})
			sessionCfg := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionAsk)

			workspace := desktop.DemoWorkspace{
				Root:        root,
				ProfileDir:  profile,
				ProjectRoot: projectRoot,
				Locale:      tc.locale,
				Node:        owner,
			}
			if err := codedesktop.DemoSeed(t.Context(), workspace); err != nil {
				t.Fatalf("DemoSeed(%s): %v", tc.locale, err)
			}

			store := workitems.NewStore(profile)
			openBefore, err := store.ListInbox(nativeprotocol.ProjectID{}, false)
			if err != nil {
				t.Fatal(err)
			}
			if len(openBefore) != 4 {
				t.Fatalf("seeded open inbox items = %d, want 4", len(openBefore))
			}
			// The Inbox count leaves out briefs, as the navigation does.
			pending := func(items []workitems.InboxItem) string {
				n := 0
				for _, it := range items {
					if it.Kind != workitems.InboxBrief {
						n++
					}
				}
				return strconv.Itoa(n)
			}
			var decisionItem workitems.InboxItem
			for _, it := range openBefore {
				if it.Kind == workitems.InboxDecision {
					decisionItem = it
					break
				}
			}
			if decisionItem.ID == 0 || decisionItem.Session == (nativeprotocol.SessionID{}) {
				t.Fatalf("seeded decision inbox item missing ID or Sailry session: %+v", openBefore)
			}

			// Connect the seeded Sailry conversation to the scripted model for this reply.
			snap := nodetest.Snapshot(t, owner)
			var managerRevision uint64
			for _, s := range snap.Sessions {
				if s.ID != decisionItem.Session {
					continue
				}
				a := s.Association
				if a == nil || a.Namespace != "sailry-code" || a.Kind != nativeprotocol.GroupChatAssociationKind || a.ID != "sailry" {
					t.Fatalf("decision target is not the Sailry conversation: %+v", a)
				}
				managerRevision = s.Revision
			}
			if managerRevision == 0 {
				t.Fatalf("seeded Sailry session %s missing from Node snapshot", decisionItem.Session)
			}
			nodetest.Command(t, owner, nodetest.DecodeCommand(t, "set_session_config", map[string]any{
				"session":           decisionItem.Session,
				"expected_revision": managerRevision,
				"config":            sessionCfg,
			}))

			n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
			w := n.Connect(codedesktop.ForProfile(profile))
			w.Tester.SetLocale(tc.locale)
			w.Tester.SetSize(1600, 920)
			w.App.Navigate(assistant.PageID)

			labelIn := func(key string) string { return i18n.In(tc.locale, key) }
			asstLabel := func(key string) string { return assistantTaskCatalog.In(tc.locale, key) }
			mainBounds := func() ui.Rect {
				main, _ := assistantColumnsWithLabels(w, labelIn)
				return main
			}
			sidebarBounds := func() ui.Rect {
				return assistantSidebar(mainBounds())
			}

			// Board and Inbox open the navigation, then the seeded Bots
			// follow, and the seeded projects follow after.
			w.Await("Work navigation did not render the seeded projects and Inbox badge", func() bool {
				sb := sidebarBounds()
				if sb.W <= 0 {
					return false
				}
				firstBot := "Liam Park"
				if tc.locale == "zh-CN" {
					firstBot = "林舟"
				}
				order := []struct {
					role ui.Role
					name string
				}{
					{ui.RoleButton, asstLabel("assistant_board")},
					{ui.RoleButton, asstLabel("assistant_contact_activity")},
					{ui.RoleButton, firstBot},
				}
				var prevY float32 = -1
				for _, want := range order {
					entry, ok := assistantColumnControl(w, sb, want.role, want.name)
					if !ok || entry.Bounds.Y <= prevY {
						return false
					}
					prevY = entry.Bounds.Y
				}
				for _, name := range []string{tc.wantBeacon, tc.wantHarbor} {
					if entry, ok := assistantColumnControl(w, sb, ui.RoleDisclosure, name); !ok || entry.Bounds.Y <= prevY {
						return false
					}
				}
				return navCount(w, asstLabel("assistant_contact_activity")) == pending(openBefore)
			})

			sb := sidebarBounds()
			for _, absent := range tc.absentNavItems {
				if _, ok := assistantColumnControl(w, sb, ui.RoleDisclosure, absent); ok {
					t.Fatalf("navigation unexpectedly rendered disclosure %q", absent)
				}
				if _, ok := assistantColumnControl(w, sb, ui.RoleButton, absent); ok {
					t.Fatalf("navigation unexpectedly rendered button %q", absent)
				}
			}

			// Open the Inbox and confirm every pending item is listed.
			inbox, ok := assistantColumnControl(w, sb, ui.RoleButton, asstLabel("assistant_contact_activity"))
			if !ok {
				t.Fatal("missing Inbox nav button")
			}
			w.Click(inbox)
			w.Await("the Inbox did not list every pending item", func() bool {
				main := mainBounds()
				for _, it := range openBefore {
					if _, listed := assistantColumnControl(w, main, ui.RoleButton, it.Title); it.Kind != workitems.InboxBrief && !listed {
						return false
					}
				}
				return true
			})

			// Answer the decision from its detail in Sailry and verify it closes.
			w.Click(awaitAssistantTaskControl(w, mainBounds, ui.RoleButton, decisionItem.Title))
			reqsBefore := len(script.Requests())
			optBtn := awaitAssistantTaskControl(w, mainBounds, ui.RoleButton, tc.wantOption)
			w.Click(optBtn)
			confirmBtn := awaitAssistantTaskControl(w, mainBounds, ui.RoleButton, asstLabel("assistant_inbox_confirm"))
			w.Click(confirmBtn)
			w.Await("clicking decision option did not submit Sailry reply and resolve the decision item", func() bool {
				if len(script.Requests()) <= reqsBefore {
					return false
				}
				openNow, err := store.ListInbox(nativeprotocol.ProjectID{}, false)
				if err != nil || len(openNow) != 3 {
					return false
				}
				for _, it := range openNow {
					if it.ID == decisionItem.ID {
						return false
					}
				}
				// The navigation's Inbox row carries the count.
				main := mainBounds()
				return navCount(w, asstLabel("assistant_contact_activity")) == pending(openNow) &&
					!assistantColumnText(w, main, decisionItem.Title)
			})

			// Verify the decision option text was genuinely recorded as a user turn in the Sailry conversation.
			w.Await("Sailry session did not finish the submitted option turn", func() bool {
				h, err := w.Controller.ReadConversation(w.Ctx, decisionItem.Session, nil)
				if err != nil {
					return false
				}
				return len(h.Page.Runs) >= 2
			})
			history, err := w.Controller.ReadConversation(w.Ctx, decisionItem.Session, nil)
			if err != nil {
				t.Fatalf("read Sailry conversation: %v", err)
			}
			var userTexts []string
			for _, entry := range history.Page.Entries {
				if entry.Author != "user" {
					continue
				}
				for _, part := range entry.Parts {
					if part.Kind != "text" {
						continue
					}
					if s, ok := nodetest.Payload[string](part.Data); ok && s != "" {
						userTexts = append(userTexts, s)
					} else if obj, ok := nodetest.Payload[struct {
						Text string `json:"text"`
					}](part.Data); ok && obj.Text != "" {
						userTexts = append(userTexts, obj.Text)
					}
				}
			}
			if !slices.Contains(userTexts, tc.wantOption) {
				t.Fatalf("Sailry session user turns %q did not contain clicked decision option %q", userTexts, tc.wantOption)
			}

			// Verify the closed decision item is persisted as resolved (not dismissed).
			allInbox, err := store.ListInbox(nativeprotocol.ProjectID{}, true)
			if err != nil {
				t.Fatal(err)
			}
			resolved := false
			for _, it := range allInbox {
				if it.ID == decisionItem.ID && it.State == workitems.InboxResolved {
					resolved = true
					break
				}
			}
			if !resolved {
				t.Fatalf("decision inbox item %d was not marked resolved: %+v", decisionItem.ID, allInbox)
			}
		})
	}
}

// navCount is the count badge a navigation row shows after its name, or
// empty without one. Badges are plain text, so equal counts on other rows
// cannot be told apart by position alone.
func navCount(w *support.Window, name string) string {
	texts := w.Tester.Texts()
	for i := 0; i+2 < len(texts); i++ {
		if texts[i] == name && texts[i+1] == name {
			if _, err := strconv.Atoi(texts[i+2]); err == nil {
				return texts[i+2]
			}
			return ""
		}
	}
	return ""
}
