package codedesktop_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

// Exercise the transcript and shell with a test tab that records the link source.
func TestAssistantMarkdownLinkOriginAndPanelParking(t *testing.T) {
	type surfaceSpec struct {
		name, sidebar, prompt, linkLabel, linkURL, tabKey, tabTitle string
		page                                                        native.Page
		assocKind, assocID                                          string
		fixedSession                                                protocol.SessionID
	}

	const (
		botName       = "Origin Bot"
		groupName     = "Origin Squad"
		ordinaryTitle = "Ordinary session"
		testPanelKind = "test-origin-preview"
	)
	roleID := protocol.NewRoleID()
	teamID := nativeprotocol.NewTeamID()

	surfaces := []surfaceSpec{
		{
			name: "bot", sidebar: botName, prompt: "Share the bot release guide.",
			linkLabel: "Bot release guide", linkURL: "https://example.test/bot-release-guide",
			tabKey: "origin-bot", tabTitle: "Bot Origin Tab",
			page: assistant.PageID, assocKind: workitems.BotDeskAssociation, assocID: roleID.String(),
		},
		{
			name: "group", sidebar: groupName, prompt: "Share the group rollout plan.",
			linkLabel: "Group rollout plan", linkURL: "https://example.test/group-rollout-plan",
			tabKey: "origin-group", tabTitle: "Group Origin Tab",
			page: assistant.PageID, assocKind: workitems.SquadDeskAssociation, assocID: teamID.String(),
		},
		{
			name: "ordinary", sidebar: ordinaryTitle, prompt: "Share the project runbook.",
			linkLabel: "Project runbook", linkURL: "https://example.test/project-runbook",
			tabKey: "origin-ordinary", tabTitle: "Ordinary Origin Tab",
			page: native.ConversationPage,
		},
	}

	steps := make([]nodetest.Step, len(surfaces))
	byURL := make(map[string]surfaceSpec, len(surfaces))
	for i, s := range surfaces {
		steps[i] = nodetest.Step{Text: "Open [" + s.linkLabel + "](" + s.linkURL + ") now."}
		byURL[s.linkURL] = s
	}

	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript(steps...)
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	nodetest.SeedDefaults(t, owner, nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull))

	var (
		mu         sync.Mutex
		services   view.Services
		captured   []native.LinkTarget
		openedTabs []string
	)

	assembly := codedesktop.ForProfile(profile)
	assembly.WorkspacePages = append(assembly.WorkspacePages, native.NativePage{
		Page:     "page:test-origin-services",
		HideRail: true,
		Feature:  native.Feature{ID: "page:test-origin-services"},
		BindWindow: func(binding native.WindowContext) native.WindowBinding {
			if s, ok := view.WindowServices(binding.Context); ok {
				mu.Lock()
				services = s
				mu.Unlock()
			}
			return native.WindowBinding{Render: func(*ui.Context) {}}
		},
	})
	assembly.RegisterLinkHandlerWithPriority(
		native.LinkRoute{Kind: native.LinkScheme, Name: "https"},
		100,
		func(_ *ui.Context, target native.LinkTarget, _ native.LinkActions) error {
			mu.Lock()
			captured = append(captured, target)
			svc := services
			mu.Unlock()
			spec, ok := byURL[target.URL]
			if !ok || svc.OpenPanelTab == nil {
				return nil
			}
			body := "Origin body: " + spec.name + "|" + target.Session
			if svc.OpenPanelTab(view.PanelTabSpec{
				Kind:  testPanelKind,
				Key:   spec.tabKey,
				Title: spec.tabTitle,
				Render: func(c *ui.Context) {
					ui.Column(c.Key("origin-panel-" + spec.tabKey)).Fill().Padding(12).Children(func() {
						ui.Text(c.Key("body"), body).FontSize(14)
					})
				},
			}) {
				mu.Lock()
				openedTabs = append(openedTabs, spec.tabKey)
				mu.Unlock()
			}
			return nil
		},
	)

	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(assembly)
	w.Tester.SetSize(1640, 960)

	project := w.CreateProject("Origin project", t.TempDir())
	ordinary := w.OpenProjectSession(project.ID)
	w.Do(protocol.Command{Kind: "rename_session", Data: protocol.CommandRenameSessionPayload{
		Session: ordinary.ID, ExpectedRevision: ordinary.Revision, Title: ordinaryTitle,
	}})
	surfaces[2].fixedSession = ordinary.ID

	fixtureModel := map[string]any{"provider": ordinary.Config.Provider, "model": ordinary.Config.Model}
	w.Do(nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{
			"id": roleID, "key": "origin_bot", "name": botName, "revision": 0,
			"description": "", "read_only": true, "skills": []string{}, "instructions": "",
			"model": fixtureModel,
		},
	}))
	w.Do(nodetest.DecodeCommand(t, "put_team", map[string]any{
		"expected_revision": 0,
		"team": map[string]any{
			"id": teamID, "key": "origin_squad", "name": groupName, "revision": 0,
			"description": "", "instructions": "Coordinate origin checks.",
			"lead": roleID, "members": []protocol.RoleID{roleID},
			"model": fixtureModel,
		},
	}))

	clickRenderedTranscriptLink := func(label string, wantCount int) native.LinkTarget {
		t.Helper()
		var bounds ui.Rect
		var found bool
		w.Await("rendered markdown link "+label+" did not appear in transcript", func() bool {
			main, _ := assistantColumns(w)
			transcript, ok := assistantColumnControl(w, main, ui.RoleLog, "")
			if !ok {
				return false
			}
			var next ui.Rect
			var hit bool
			for _, entry := range w.Tester.AccessAll() {
				if !entry.Offscreen && inAssistantColumn(transcript.Bounds, entry.Bounds) &&
					(entry.Role == ui.RoleLink || entry.Role == ui.RoleButton) &&
					(entry.Name == label || strings.Contains(entry.Name, label)) {
					next, hit = entry.Bounds, true
					break
				}
			}
			if !hit {
				next, hit = assistantTextBounds(w, transcript.Bounds, label)
			}
			stable := hit && found && next == bounds
			bounds, found = next, hit
			return stable
		})
		w.Tester.ClickAt(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
		var target native.LinkTarget
		w.Await("clicking rendered markdown link "+label+" did not invoke link handler", func() bool {
			mu.Lock()
			defer mu.Unlock()
			if len(captured) < wantCount {
				return false
			}
			target = captured[len(captured)-1]
			return true
		})
		return target
	}

	originTabCount := func() int {
		count := 0
		for _, tab := range w.App.Panel.Tabs {
			if slices.ContainsFunc(surfaces, func(s surfaceSpec) bool { return tab.ID == s.tabKey }) {
				count++
			}
		}
		return count
	}
	awaitPanelTab := func(wantPage native.Page, wantKey, wantBody string) {
		t.Helper()
		w.Await("right panel did not show expected tab "+wantKey, func() bool {
			if w.App.Page != wantPage || !w.App.PanelOpen || originTabCount() != 1 || w.App.Panel.Active.ID != wantKey {
				return false
			}
			_, details := assistantColumns(w)
			return details.W > 0 && assistantColumnText(w, details, wantBody)
		})
	}

	sessionIDs := make([]protocol.SessionID, len(surfaces))
	panelBodies := make([]string, len(surfaces))
	for i, s := range surfaces {
		if i == 0 {
			openAssistantSidebar(w, s.sidebar)
		} else {
			w.Click(awaitAssistantButton(w, s.sidebar, true))
			w.Await("switching to "+s.name+" did not park previous panel tab", func() bool {
				if w.App.Page != s.page || originTabCount() != 0 {
					return false
				}
				return s.fixedSession == (protocol.SessionID{}) || w.App.FocusedConversation() == s.fixedSession.String()
			})
		}

		var field ui.AccessInfo
		if s.page == assistant.PageID {
			field = awaitAssistantWorkspaceComposer(w, true, project.Name)
		} else {
			field = awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleTextField, support.Label("composer"))
		}
		w.Click(field)
		w.Tester.Type(s.prompt)
		w.Click(awaitAssistantRecipientButton(w, support.Label("send")))

		var sid protocol.SessionID
		var tree protocol.WorktreeID
		w.Await(s.name+" reply with markdown link did not render", func() bool {
			if s.fixedSession != (protocol.SessionID{}) {
				sid, tree = s.fixedSession, ordinary.Worktree
			} else {
				for _, sess := range w.Controller.Snapshot().Sessions {
					if a := sess.Association; a != nil && a.Namespace == "sailry-code" && a.Kind == s.assocKind && a.ID == s.assocID && sess.Project == nil {
						if sess.Activity.Run != nil && sess.Activity.Run.Status == protocol.ConversationStatusCompleted {
							sid, tree = sess.ID, sess.Worktree
						}
					}
				}
			}
			main, _ := assistantColumns(w)
			transcript, ok := assistantColumnControl(w, main, ui.RoleLog, "")
			return sid != (protocol.SessionID{}) && ok && assistantColumnText(w, transcript.Bounds, s.linkLabel)
		})
		if slices.Contains(sessionIDs[:i], sid) {
			t.Fatalf("%s session %s collided with prior sessions %v", s.name, sid, sessionIDs[:i])
		}
		sessionIDs[i] = sid

		target := clickRenderedTranscriptLink(s.linkLabel, i+1)
		if target.Route != (native.LinkRoute{Kind: native.LinkScheme, Name: "https"}) ||
			target.URL != s.linkURL ||
			target.Node != owner.ID() ||
			target.Session != sid.String() || target.Worktree != tree {
			t.Fatalf("%s link target = %+v, want node=%s session=%s worktree=%s url=%q", s.name, target, owner.ID(), sid, tree, s.linkURL)
		}
		panelBodies[i] = "Origin body: " + s.name + "|" + sid.String()
		awaitPanelTab(s.page, s.tabKey, panelBodies[i])
	}

	// Switching back restores each surface's parked right-panel tab without cross-talk.
	for i, s := range surfaces {
		w.Click(awaitAssistantButton(w, s.sidebar, true))
		if s.fixedSession != (protocol.SessionID{}) {
			w.Await("returning to "+s.name+" did not refocus it", func() bool {
				return w.App.Page == s.page && w.App.FocusedConversation() == s.fixedSession.String()
			})
		}
		awaitPanelTab(s.page, s.tabKey, panelBodies[i])
	}

	mu.Lock()
	gotCaptured := len(captured)
	gotOpened := slices.Clone(openedTabs)
	mu.Unlock()
	if gotCaptured != len(surfaces) || len(script.Requests()) != len(surfaces) {
		t.Fatalf("captured %d link clicks with %d model calls; want %d", gotCaptured, len(script.Requests()), len(surfaces))
	}
	if want := []string{"origin-bot", "origin-group", "origin-ordinary"}; !slices.Equal(gotOpened, want) {
		t.Fatalf("opened tabs = %v, want %v", gotOpened, want)
	}
}
