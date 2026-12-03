package codedesktop_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

type assistantResourceSurface struct {
	name         string
	sidebar      string
	page         native.Page
	assocKind    string
	assocID      string
	fixedSession protocol.SessionID
}

type assistantResourceProbe struct {
	t        *testing.T
	w        *support.Window
	owner    *node.Node
	script   *nodetest.Script
	project  protocol.Project
	ordinary protocol.Session
	bot      assistantResourceSurface
	group    assistantResourceSurface
	chat     assistantResourceSurface
	visited  bool
}

func newAssistantResourceProbe(t *testing.T, script *nodetest.Script, withWebView bool) *assistantResourceProbe {
	t.Helper()
	const (
		botName       = "Resource Bot"
		groupName     = "Resource Squad"
		ordinaryTitle = "Ordinary session"
	)
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	config := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	nodetest.SeedDefaults(t, owner, config)

	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	if withWebView {
		w.SetWebViewWindow(new(mygo.Window))
	}
	w.Tester.SetSize(1640, 960)

	project := w.CreateProject("Resource fixture", t.TempDir())
	ordinary := w.OpenProjectSession(project.ID)
	w.Do(protocol.Command{Kind: "rename_session", Data: protocol.CommandRenameSessionPayload{
		Session: ordinary.ID, ExpectedRevision: ordinary.Revision, Title: ordinaryTitle,
	}})

	roleID := protocol.NewRoleID()
	teamID := nativeprotocol.NewTeamID()
	fixtureModel := map[string]any{"provider": config.Provider, "model": config.Model}
	w.Do(nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{
			"id": roleID, "key": "resource_bot", "name": botName, "revision": 0,
			"description": "", "read_only": false, "skills": []string{}, "instructions": "",
			"model": fixtureModel,
		},
	}))
	w.Do(nodetest.DecodeCommand(t, "put_team", map[string]any{
		"expected_revision": 0,
		"team": map[string]any{
			"id": teamID, "key": "resource_squad", "name": groupName, "revision": 0,
			"description": "", "instructions": "Coordinate resource probes.",
			"lead": roleID, "members": []protocol.RoleID{roleID},
			"model": fixtureModel,
		},
	}))

	return &assistantResourceProbe{
		t: t, w: w, owner: owner, script: script, project: project, ordinary: ordinary,
		bot: assistantResourceSurface{
			name: "bot", sidebar: botName, page: assistant.PageID,
			assocKind: workitems.BotDeskAssociation, assocID: roleID.String(),
		},
		group: assistantResourceSurface{
			name: "group", sidebar: groupName, page: assistant.PageID,
			assocKind: workitems.SquadDeskAssociation, assocID: teamID.String(),
		},
		chat: assistantResourceSurface{
			name: "ordinary", sidebar: ordinaryTitle, page: native.ConversationPage,
			fixedSession: ordinary.ID,
		},
	}
}

func (p *assistantResourceProbe) panelKindCount(kind native.PanelKind) int {
	count := 0
	for _, tab := range p.w.App.Panel.Tabs {
		if tab.Kind == kind {
			count++
		}
	}
	return count
}

func (p *assistantResourceProbe) selectSurface(s assistantResourceSurface) {
	p.t.Helper()
	if !p.visited {
		p.visited = true
		openAssistantSidebar(p.w, s.sidebar)
	} else {
		p.w.Click(awaitAssistantButton(p.w, s.sidebar, true))
	}
	p.w.Await("switching to "+s.name+" did not reach expected page", func() bool {
		if p.w.App.Page != s.page {
			return false
		}
		return s.fixedSession == (protocol.SessionID{}) || p.w.App.FocusedConversation() == s.fixedSession.String()
	})
}

func (p *assistantResourceProbe) awaitNoPanelKind(s assistantResourceSurface, kind native.PanelKind) {
	p.t.Helper()
	p.w.Await("switching to "+s.name+" leaked "+string(kind)+" panel tab", func() bool {
		if p.w.App.Page != s.page {
			return false
		}
		if s.fixedSession != (protocol.SessionID{}) {
			return p.w.App.FocusedConversation() == s.fixedSession.String() && p.panelKindCount(kind) == 0
		}
		_, details := assistantColumns(p.w)
		return details.W == 0 || p.panelKindCount(kind) == 0
	})
}

func (p *assistantResourceProbe) composerField(s assistantResourceSurface, welcome bool) ui.AccessInfo {
	p.t.Helper()
	if s.page == assistant.PageID {
		return awaitAssistantWorkspaceComposer(p.w, welcome, p.project.Name)
	}
	return awaitAssistantTaskControl(p.w, func() ui.Rect { return assistantMain(p.w) }, ui.RoleTextField, support.Label("composer"))
}

func (p *assistantResourceProbe) sendMessage(s assistantResourceSurface, welcome bool, prompt, wantText string, attachPaths ...string) protocol.SessionID {
	p.t.Helper()
	field := p.composerField(s, welcome)
	if len(attachPaths) > 0 {
		if !p.w.Tester.DropFiles(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2, attachPaths...) {
			p.t.Fatalf("%s composer refused dropped attachment files %v", s.name, attachPaths)
		}
		for _, attachPath := range attachPaths {
			base := filepath.Base(attachPath)
			p.w.Await(s.name+" uploaded attachment "+base+" did not appear ready in composer", func() bool {
				main := assistantMain(p.w)
				return assistantColumnText(p.w, main, base)
			})
		}
	}
	p.w.Click(field)
	p.w.Tester.Type(prompt)
	p.w.Click(awaitAssistantRecipientButton(p.w, support.Label("send")))

	var sid protocol.SessionID
	p.w.Await(s.name+" reply did not complete with "+wantText, func() bool {
		if s.fixedSession != (protocol.SessionID{}) {
			sid = s.fixedSession
		} else {
			for _, sess := range p.w.Controller.Snapshot().Sessions {
				if a := sess.Association; !sess.Archived && a != nil && a.Namespace == "sailry-code" && a.Kind == s.assocKind && a.ID == s.assocID && sess.Project == nil {
					if sess.Activity.Run != nil && sess.Activity.Run.Status == protocol.ConversationStatusCompleted {
						sid = sess.ID
					}
				}
			}
		}
		main, _ := assistantColumns(p.w)
		transcript, ok := assistantColumnControl(p.w, main, ui.RoleLog, "")
		return sid != (protocol.SessionID{}) && ok && assistantColumnText(p.w, transcript.Bounds, wantText)
	})
	return sid
}

func (p *assistantResourceProbe) startNewDiscussion(s assistantResourceSurface, previous protocol.SessionID, reply string) {
	p.t.Helper()
	p.w.Click(p.composerField(s, false))
	mod := ui.Ctrl
	if runtime.GOOS == "darwin" {
		mod = ui.Cmd
	}
	p.w.Tester.Key(mod, ui.KeyA)
	p.w.Tester.Type("/new")
	p.w.Click(awaitAssistantRecipientButton(p.w, support.Label("send")))
	p.awaitNoPanelKind(s, native.PanelKind("artifact"))
	p.awaitNoPanelKind(s, native.PanelKind("browser"))
	p.sendMessage(s, true, "Start a new discussion.", reply)
	p.w.Await("/new did not admit a different "+s.name+" session", func() bool {
		return slices.ContainsFunc(p.w.Controller.Snapshot().Sessions, func(session protocol.Session) bool {
			a := session.Association
			return session.ID != previous && !session.Archived && a != nil && a.Kind == s.assocKind && a.ID == s.assocID &&
				session.Activity.Run != nil && session.Activity.Run.Status == protocol.ConversationStatusCompleted
		})
	})
}

func (p *assistantResourceProbe) awaitLinkBounds(label string) ui.Rect {
	p.t.Helper()
	var bounds ui.Rect
	var found bool
	p.w.Await("rendered markdown link "+label+" did not appear in transcript", func() bool {
		main, _ := assistantColumns(p.w)
		transcript, ok := assistantColumnControl(p.w, main, ui.RoleLog, "")
		if !ok {
			return false
		}
		var next ui.Rect
		var hit bool
		for _, entry := range p.w.Tester.AccessAll() {
			if !entry.Offscreen && inAssistantColumn(transcript.Bounds, entry.Bounds) &&
				(entry.Role == ui.RoleLink || entry.Role == ui.RoleButton) &&
				(entry.Name == label || strings.Contains(entry.Name, label)) {
				next, hit = entry.Bounds, true
				break
			}
		}
		if !hit {
			next, hit = assistantTextBounds(p.w, transcript.Bounds, label)
		}
		stable := hit && found && next == bounds
		bounds, found = next, hit
		return stable
	})
	return bounds
}

func (p *assistantResourceProbe) clickTranscriptLink(label string, mods ui.Modifiers) {
	p.t.Helper()
	bounds := p.awaitLinkBounds(label)
	if mods == 0 {
		p.w.Tester.ClickAt(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
		return
	}
	p.w.Tester.ClickAtWith(mods, bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
}

func (p *assistantResourceProbe) clickTranscriptFileOpen(fileName string) {
	p.t.Helper()
	var open ui.AccessInfo
	var found bool
	openLabel := support.Label("artifact_open")
	p.w.Await("transcript file card open button for "+fileName+" did not appear", func() bool {
		main, _ := assistantColumns(p.w)
		transcript, ok := assistantColumnControl(p.w, main, ui.RoleLog, "")
		if !ok {
			return false
		}
		nameBounds, hasName := assistantTextBounds(p.w, transcript.Bounds, fileName)
		if !hasName {
			return false
		}
		nameMidY := nameBounds.Y + nameBounds.H/2
		var best ui.AccessInfo
		var bestDist float32 = 1e9
		var hit bool
		for _, entry := range p.w.Tester.AccessAll() {
			if entry.Offscreen || entry.Disabled || entry.Role != ui.RoleButton || entry.Name != openLabel {
				continue
			}
			if !inAssistantColumn(transcript.Bounds, entry.Bounds) {
				continue
			}
			midY := entry.Bounds.Y + entry.Bounds.H/2
			dist := midY - nameMidY
			if dist < 0 {
				dist = -dist
			}
			if dist < 48 && dist < bestDist {
				best, bestDist, hit = entry, dist, true
			}
		}
		stable := hit && found && best.Bounds == open.Bounds
		open, found = best, hit
		return stable
	})
	p.w.Click(open)
}

func (p *assistantResourceProbe) awaitBrowserPanel(s assistantResourceSurface, wantURL string) {
	p.t.Helper()
	ordinarySID := p.ordinary.ID.String()
	p.w.Await(s.name+" browser panel did not open with "+wantURL, func() bool {
		if p.w.App.Page != s.page || !p.w.App.PanelOpen || p.panelKindCount(native.PanelKind("browser")) != 1 {
			return false
		}
		active := p.w.App.Panel.Active
		if active.Kind != native.PanelKind("browser") || active.ID == "" {
			return false
		}
		if s.fixedSession != (protocol.SessionID{}) {
			if p.w.App.FocusedConversation() != ordinarySID || !slices.Contains(p.w.App.ConversationTabs(ordinarySID), active) {
				return false
			}
		} else if slices.Contains(p.w.App.ConversationTabs(ordinarySID), active) {
			return false
		}
		_, details := assistantColumns(p.w)
		return details.W > 0 && assistantColumnText(p.w, details, wantURL)
	})
}

func (p *assistantResourceProbe) awaitArtifactPanel(s assistantResourceSurface, wantBody string) {
	p.t.Helper()
	ordinarySID := p.ordinary.ID.String()
	p.w.Await(s.name+" artifact panel did not open with "+wantBody, func() bool {
		if p.w.App.Page != s.page || !p.w.App.PanelOpen {
			return false
		}
		active := p.w.App.Panel.Active
		if active.Kind != native.PanelKind("artifact") || active.ID == "" {
			return false
		}
		if s.fixedSession != (protocol.SessionID{}) {
			if p.w.App.FocusedConversation() != ordinarySID || !slices.Contains(p.w.App.ConversationTabs(ordinarySID), active) {
				return false
			}
		} else if slices.Contains(p.w.App.ConversationTabs(ordinarySID), active) {
			return false
		}
		_, details := assistantColumns(p.w)
		return details.W > 0 && assistantColumnText(p.w, details, wantBody)
	})
}

func writeProbeMarkdownFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestAssistantBotAndGroupMarkdownBrowserPanelAndIsolation verifies that real
// Bot and Group Markdown HTTPS links open in the production right-panel browser
// without leaving the assistant page, isolate across contacts and ordinary chat,
// and preserve modifier-click external open.
func TestAssistantBotAndGroupMarkdownBrowserPanelAndIsolation(t *testing.T) {
	type linkCase struct {
		label  string
		url    string
		prompt string
	}
	cases := []linkCase{
		{label: "Bot release guide", url: "https://example.test/bot-release-guide", prompt: "Share the bot release guide."},
		{label: "Group rollout plan", url: "https://example.test/group-rollout-plan", prompt: "Share the group rollout plan."},
		{label: "Ordinary runbook", url: "https://example.test/ordinary-runbook", prompt: "Share the ordinary runbook."},
	}
	steps := make([]nodetest.Step, len(cases))
	for i, tc := range cases {
		steps[i] = nodetest.Step{Text: "Open [" + tc.label + "](" + tc.url + ") now."}
	}

	p := newAssistantResourceProbe(t, nodetest.NewScript(steps...), true)
	surfaces := []assistantResourceSurface{p.bot, p.group, p.chat}
	var sessions []protocol.SessionID

	for i, s := range surfaces {
		tc := cases[i]
		p.selectSurface(s)
		if i > 0 {
			p.awaitNoPanelKind(s, native.PanelKind("browser"))
		}
		sid := p.sendMessage(s, true, tc.prompt, tc.label)
		if slices.Contains(sessions, sid) {
			t.Fatalf("%s session %s collided with prior sessions %v", s.name, sid, sessions)
		}
		sessions = append(sessions, sid)

		p.clickTranscriptLink(tc.label, 0)
		if !mygo.WebViewAvailable() {
			want := make([]string, i+1)
			for j := 0; j <= i; j++ {
				want[j] = cases[j].url
			}
			p.w.Await(s.name+" HTTPS click without WebView did not fall back to OpenURL", func() bool {
				return slices.Equal(p.w.Tester.OpenedURLs(), want)
			})
			if p.w.App.Page != s.page || p.panelKindCount(native.PanelKind("browser")) != 0 {
				t.Fatalf("%s fallback state: page=%q tabs=%+v", s.name, p.w.App.Page, p.w.App.Panel.Tabs)
			}
			continue
		}

		p.awaitBrowserPanel(s, tc.url)
		if opened := p.w.Tester.OpenedURLs(); len(opened) != 0 {
			t.Fatalf("%s plain HTTPS click unexpectedly called system OpenURL: %q", s.name, opened)
		}
		// Verify previous surface URLs are not displayed in this panel.
		_, details := assistantColumns(p.w)
		for j := 0; j < i; j++ {
			if assistantColumnText(p.w, details, cases[j].url) {
				t.Fatalf("%s browser panel leaked prior URL %q", s.name, cases[j].url)
			}
		}
	}

	if !mygo.WebViewAvailable() {
		return
	}

	// Switching back from Ordinary to Bot isolates Ordinary's browser tab;
	// Bot stays on the assistant page and can open its link again cleanly.
	p.selectSurface(p.bot)
	p.awaitNoPanelKind(p.bot, native.PanelKind("browser"))
	p.clickTranscriptLink(cases[0].label, 0)
	p.awaitBrowserPanel(p.bot, cases[0].url)

	// Modifier click in Bot opens externally without opening an extra browser tab.
	mod := ui.Ctrl
	if runtime.GOOS == "darwin" {
		mod = ui.Cmd
	}
	p.clickTranscriptLink(cases[0].label, mod)
	p.w.Await("modifier HTTPS click in bot chat did not open externally", func() bool {
		return slices.Equal(p.w.Tester.OpenedURLs(), []string{cases[0].url})
	})
	if p.panelKindCount(native.PanelKind("browser")) != 1 {
		t.Fatalf("modifier HTTPS click opened extra browser tab: %+v", p.w.App.Panel.Tabs)
	}

	// Switching to Records parks/retires chat browser panel cleanly; returning to
	// Ordinary restores Ordinary's parked browser tab without cross-talk.
	sb := assistantSidebar(assistantMain(p.w))
	records, ok := assistantColumnControl(p.w, sb, ui.RoleButton, assistantTaskCatalog.In("en", "assistant_records"))
	if !ok {
		t.Fatal("assistant Records button not found in sidebar")
	}
	p.w.Click(records)
	p.w.Await("switching to Records did not clear bot browser tab", func() bool {
		if p.w.App.Page != assistant.PageID {
			return false
		}
		_, details := assistantColumns(p.w)
		return details.W == 0 || (p.panelKindCount(native.PanelKind("browser")) == 0 && !assistantColumnText(p.w, details, cases[0].url))
	})

	p.selectSurface(p.chat)
	p.awaitBrowserPanel(p.chat, cases[2].url)
	if _, details := assistantColumns(p.w); assistantColumnText(p.w, details, cases[0].url) || assistantColumnText(p.w, details, cases[1].url) {
		t.Fatalf("ordinary browser panel leaked assistant URL")
	}
}

// TestAssistantBotAndGroupArtifactsPanelAndIsolation verifies that real
// non-image uploaded attachments in Bot and Group chats (and uploaded +
// published artifacts in ordinary chats) open in the right panel without
// leaving their page, render their content, support multi-artifact switching,
// and isolate across contacts, Records, and ordinary conversations.
func TestAssistantBotAndGroupArtifactsPanelAndIsolation(t *testing.T) {
	const (
		botUploadAName = "bot-checklist.md"
		botUploadABody = "Bot uploaded checklist line."
		botUploadBName = "bot-notes.txt"
		botUploadBBody = "Bot uploaded plain text line."
		botReply       = "Bot review is ready."

		groupUploadName = "group-rollout.md"
		groupUploadBody = "Group uploaded rollout line."
		groupReply      = "Group review is ready."
		newGroupReply   = "This reply belongs to the new group session."

		ordinaryUploadName   = "ordinary-notes.md"
		ordinaryUploadBody   = "Ordinary uploaded notes line."
		ordinaryPublishTitle = "Ordinary review.html"
		ordinaryPublishBody  = "Ordinary published review line."
		ordinaryReply        = "Ordinary review is ready."
	)

	script := nodetest.NewScript(
		nodetest.Step{Text: botReply},
		nodetest.Step{Text: groupReply},
		nodetest.Step{ID: "discover", Tool: "tool_search", Arguments: nodetest.Arguments(map[string]string{"query": "select:write_brief"})},
		nodetest.Step{ID: "publish", Tool: "write_brief", Arguments: nodetest.Arguments(map[string]string{"title": ordinaryPublishTitle, "html": "<p>" + ordinaryPublishBody + "</p>"})},
		nodetest.Step{Text: ordinaryReply},
		nodetest.Step{Text: newGroupReply},
	)

	p := newAssistantResourceProbe(t, script, false)

	botFileA := writeProbeMarkdownFile(t, botUploadAName, "# Checklist\n\n"+botUploadABody+"\n")
	botFileB := writeProbeMarkdownFile(t, botUploadBName, botUploadBBody+"\n")
	groupFile := writeProbeMarkdownFile(t, groupUploadName, "# Rollout\n\n"+groupUploadBody+"\n")
	ordinaryFile := writeProbeMarkdownFile(t, ordinaryUploadName, "# Notes\n\n"+ordinaryUploadBody+"\n")

	// 1. Bot: upload two real non-image files and switch between both artifact tabs.
	p.selectSurface(p.bot)
	botSID := p.sendMessage(p.bot, true, "Review both uploaded bot files.", botReply, botFileA, botFileB)
	p.clickTranscriptFileOpen(botUploadAName)
	p.awaitArtifactPanel(p.bot, botUploadABody)
	p.clickTranscriptFileOpen(botUploadBName)
	p.awaitArtifactPanel(p.bot, botUploadBBody)
	p.clickTranscriptFileOpen(botUploadAName)
	p.awaitArtifactPanel(p.bot, botUploadABody)

	// 2. Group: isolate from Bot's artifacts and open Group's uploaded non-image file.
	p.selectSurface(p.group)
	p.awaitNoPanelKind(p.group, native.PanelKind("artifact"))
	groupSID := p.sendMessage(p.group, true, "Review the uploaded group rollout.", groupReply, groupFile)
	if groupSID == botSID {
		t.Fatalf("group session %s collided with bot session %s", groupSID, botSID)
	}
	p.clickTranscriptFileOpen(groupUploadName)
	p.awaitArtifactPanel(p.group, groupUploadBody)
	if _, details := assistantColumns(p.w); assistantColumnText(p.w, details, botUploadABody) || assistantColumnText(p.w, details, botUploadBBody) {
		t.Fatal("group artifact panel leaked bot content")
	}

	// 3. Ordinary: isolate from Group and open both uploaded and published artifacts.
	p.selectSurface(p.chat)
	p.awaitNoPanelKind(p.chat, native.PanelKind("artifact"))
	ordinarySID := p.sendMessage(p.chat, true, "Review the uploaded notes and publish a brief.", ordinaryReply, ordinaryFile)
	if ordinarySID == botSID || ordinarySID == groupSID {
		t.Fatalf("ordinary session %s collided with assistant sessions", ordinarySID)
	}
	p.clickTranscriptFileOpen(ordinaryUploadName)
	p.awaitArtifactPanel(p.chat, ordinaryUploadBody)
	p.clickTranscriptFileOpen(ordinaryPublishTitle)
	p.awaitArtifactPanel(p.chat, ordinaryPublishBody)
	if _, details := assistantColumns(p.w); assistantColumnText(p.w, details, botUploadABody) || assistantColumnText(p.w, details, groupUploadBody) {
		t.Fatal("ordinary artifact panel leaked assistant content")
	}

	// 4. Switching back from Ordinary -> Bot -> Group -> Records -> Ordinary preserves isolation.
	p.selectSurface(p.bot)
	p.awaitNoPanelKind(p.bot, native.PanelKind("artifact"))
	p.clickTranscriptFileOpen(botUploadAName)
	p.awaitArtifactPanel(p.bot, botUploadABody)

	p.selectSurface(p.group)
	p.awaitNoPanelKind(p.group, native.PanelKind("artifact"))
	p.clickTranscriptFileOpen(groupUploadName)
	p.awaitArtifactPanel(p.group, groupUploadBody)

	p.startNewDiscussion(p.group, groupSID, newGroupReply)

	sb := assistantSidebar(assistantMain(p.w))
	records, ok := assistantColumnControl(p.w, sb, ui.RoleButton, assistantTaskCatalog.In("en", "assistant_records"))
	if !ok {
		t.Fatal("assistant Records button not found in sidebar")
	}
	p.w.Click(records)
	p.w.Await("switching to Records did not isolate group artifact tab", func() bool {
		if p.w.App.Page != assistant.PageID {
			return false
		}
		_, details := assistantColumns(p.w)
		return details.W == 0 || (p.panelKindCount(native.PanelKind("artifact")) == 0 && !assistantColumnText(p.w, details, groupUploadBody))
	})

	p.selectSurface(p.chat)
	p.awaitArtifactPanel(p.chat, ordinaryPublishBody)
	if _, details := assistantColumns(p.w); assistantColumnText(p.w, details, botUploadABody) || assistantColumnText(p.w, details, groupUploadBody) {
		t.Fatal("restored ordinary artifact panel leaked assistant content")
	}
}

// TestAssistantBotResourceTabsRetireButDraftSurvives verifies independent
// lifetimes for resource tabs and the Bot composer's unsent draft.
func TestAssistantBotResourceTabsRetireButDraftSurvives(t *testing.T) {
	const (
		uploadName = "bot-spec.md"
		uploadBody = "Bot mixed spec line."
		linkLabel  = "Bot mixed guide"
		linkURL    = "https://example.test/bot-mixed-guide"
		draftText  = "Keep the unsent bot draft"
		newReply   = "This reply belongs to the new bot session."
	)
	script := nodetest.NewScript(
		nodetest.Step{Text: "Open [" + linkLabel + "](" + linkURL + ") after reading the spec."},
		nodetest.Step{Text: newReply},
	)
	p := newAssistantResourceProbe(t, script, true)
	specFile := writeProbeMarkdownFile(t, uploadName, "# Spec\n\n"+uploadBody+"\n")

	p.selectSurface(p.bot)
	oldSession := p.sendMessage(p.bot, true, "Review the spec and share the guide.", linkLabel, specFile)

	// Open uploaded non-image artifact on Bot.
	p.clickTranscriptFileOpen(uploadName)
	p.awaitArtifactPanel(p.bot, uploadBody)

	// Switch to production Browser tab on the same Bot chat when WebView is available,
	// then switch back to the artifact tab.
	if mygo.WebViewAvailable() {
		p.clickTranscriptLink(linkLabel, 0)
		p.awaitBrowserPanel(p.bot, linkURL)
		p.clickTranscriptFileOpen(uploadName)
		p.awaitArtifactPanel(p.bot, uploadBody)
		if p.panelKindCount(native.PanelKind("browser")) != 1 || p.panelKindCount(native.PanelKind("artifact")) != 1 {
			t.Fatalf("expected both browser and artifact tabs in bot panel, got %+v", p.w.App.Panel.Tabs)
		}
	}

	// Keep an unsent draft so Bot's mount stays alive across switches.
	p.w.Click(p.composerField(p.bot, false))
	p.w.Tester.Type(draftText)
	awaitAssistantRecipientDraft(p.w, draftText)

	// Switching to Group and Ordinary retires Bot's resource tabs.
	p.selectSurface(p.group)
	p.awaitNoPanelKind(p.group, native.PanelKind("artifact"))
	p.awaitNoPanelKind(p.group, native.PanelKind("browser"))

	p.selectSurface(p.chat)
	p.awaitNoPanelKind(p.chat, native.PanelKind("artifact"))
	p.awaitNoPanelKind(p.chat, native.PanelKind("browser"))

	// Returning restores the draft and lets the user reopen the original artifact.
	p.selectSurface(p.bot)
	awaitAssistantRecipientDraft(p.w, draftText)
	p.awaitNoPanelKind(p.bot, native.PanelKind("artifact"))
	p.awaitNoPanelKind(p.bot, native.PanelKind("browser"))
	p.clickTranscriptFileOpen(uploadName)
	p.awaitArtifactPanel(p.bot, uploadBody)

	p.startNewDiscussion(p.bot, oldSession, newReply)
}
