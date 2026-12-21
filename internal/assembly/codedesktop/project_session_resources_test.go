package codedesktop_test

import (
	"context"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

type projectSessionSource struct {
	title    string
	session  protocol.SessionID
	worktree protocol.WorktreeID
}

func (s projectSessionSource) id() string { return s.session.String() }

type projectSessionResourceFixture struct {
	t     *testing.T
	w     *support.Window
	alpha projectSessionSource
	beta  projectSessionSource
}

func newProjectSessionResourceFixture(t *testing.T, script *nodetest.Script, withWebView bool) *projectSessionResourceFixture {
	t.Helper()
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	nodetest.SeedDefaults(t, owner, nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull))

	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	t.Cleanup(func() { checkWindowSignals(t, w.Tester) })
	if withWebView {
		w.SetWebViewWindow(new(mygo.Window))
	}
	w.Resize(1640, 960)

	openSource := func(projectName, sessionTitle string) projectSessionSource {
		project := w.CreateProject(projectName, t.TempDir())
		session := w.OpenProjectSession(project.ID)
		if session.Project == nil || *session.Project != project.ID || session.Worktree == (protocol.WorktreeID{}) {
			t.Fatalf("%s session has wrong project or worktree: project=%v worktree=%s", projectName, session.Project, session.Worktree)
		}
		w.Do(protocol.Command{Kind: "rename_session", Data: protocol.CommandRenameSessionPayload{
			Session: session.ID, ExpectedRevision: session.Revision, Title: sessionTitle,
		}})
		return projectSessionSource{title: sessionTitle, session: session.ID, worktree: session.Worktree}
	}

	alpha := openSource("Alpha project", "Alpha session")
	beta := openSource("Beta project", "Beta session")
	if alpha.session == beta.session || alpha.worktree == beta.worktree {
		t.Fatal("the project sources must have distinct sessions and worktrees")
	}

	f := &projectSessionResourceFixture{t: t, w: w, alpha: alpha, beta: beta}
	f.selectSession(alpha)
	return f
}

func (f *projectSessionResourceFixture) selectSession(s projectSessionSource) {
	f.t.Helper()
	f.w.Click(awaitAssistantButton(f.w, s.title, true))
	f.w.Await("switching to "+s.title+" did not focus its conversation", func() bool {
		return f.w.App.Page == native.ConversationPage &&
			f.w.App.Sidebar.Selected == s.id() &&
			f.w.App.FocusedConversation() == s.id()
	})
}

func (f *projectSessionResourceFixture) sendMessage(s projectSessionSource, prompt, wantText string, attachPaths ...string) {
	f.t.Helper()
	composer := func() ui.AccessInfo {
		return awaitAssistantTaskControl(f.w, func() ui.Rect { return assistantMain(f.w) }, ui.RoleTextField, support.Label("composer"))
	}
	if len(attachPaths) > 0 {
		if !dropAttachments(f.w.Tester, composer(), attachPaths...) {
			f.t.Fatalf("%s composer refused dropped attachment files %v", s.title, attachPaths)
		}
		for _, attachPath := range attachPaths {
			base := filepath.Base(attachPath)
			f.w.Await(s.title+" uploaded attachment "+base+" did not appear ready in composer", func() bool {
				return assistantColumnText(f.w, assistantMain(f.w), base)
			})
		}
	}
	// Attachment previews can move the input away from its original drop target.
	f.w.Click(composer())
	f.w.Await(s.title+" composer did not receive focus", func() bool {
		return f.w.App.FocusedConversation() == s.id() && f.w.Tester.Focused(support.Label("composer"))
	})
	f.w.Tester.Type(prompt)
	f.w.Click(awaitAssistantRecipientButton(f.w, support.Label("send")))
	f.w.Await(s.title+" reply did not complete with "+wantText, func() bool {
		var completed bool
		for _, sess := range f.w.Controller.Snapshot().Sessions {
			if sess.ID == s.session && sess.Activity.Run != nil && sess.Activity.Run.Status == protocol.ConversationStatusCompleted {
				completed = true
				break
			}
		}
		main, _ := assistantColumns(f.w)
		transcript, ok := assistantColumnControl(f.w, main, ui.RoleLog, "")
		return completed && ok && assistantColumnText(f.w, transcript.Bounds, wantText)
	})
}

func (f *projectSessionResourceFixture) clickTranscriptFileOpen(fileName string) {
	f.t.Helper()
	(&assistantResourceProbe{t: f.t, w: f.w}).clickTranscriptFileOpen(fileName)
}

func (f *projectSessionResourceFixture) clickTranscriptLink(label string) {
	f.t.Helper()
	(&assistantResourceProbe{t: f.t, w: f.w}).clickTranscriptLink(label, 0)
}

func (f *projectSessionResourceFixture) awaitPanelContent(s projectSessionSource, kind native.PanelKind, wantText string, forbidden ...string) native.PanelTab {
	f.t.Helper()
	var active native.PanelTab
	f.w.Await(s.title+" panel did not show "+string(kind)+" content "+wantText, func() bool {
		if f.w.App.Page != native.ConversationPage || f.w.App.FocusedConversation() != s.id() || !f.w.App.PanelOpen {
			return false
		}
		tab := f.w.App.Panel.Active
		if tab.Kind != kind || tab.ID == "" || !slices.Contains(f.w.App.ConversationTabs(s.id()), tab) {
			return false
		}
		_, details := assistantColumns(f.w)
		if details.W <= 0 || !assistantColumnText(f.w, details, wantText) {
			return false
		}
		active = tab
		return true
	})
	_, details := assistantColumns(f.w)
	for _, text := range forbidden {
		if assistantColumnText(f.w, details, text) {
			f.t.Fatalf("%s panel leaked forbidden content %q", s.title, text)
		}
	}
	return active
}

func assertDisjointConversationTabs(t *testing.T, w *support.Window, a, b projectSessionSource) {
	t.Helper()
	tabsA := w.App.ConversationTabs(a.id())
	tabsB := w.App.ConversationTabs(b.id())
	for _, tab := range tabsA {
		if slices.Contains(tabsB, tab) {
			t.Fatalf("tab %+v shared across project sessions %s and %s (A=%+v B=%+v)", tab, a.title, b.title, tabsA, tabsB)
		}
	}
}

// TestProjectSessionsProductionResourcesStayWithSourceAcrossSwitch verifies
// that two real project session sources using only production resource handlers
// (uploaded non-image artifacts and Markdown HTTPS browser links) keep their
// panel tabs and rendered content bound to their originating session across
// repeated session switches.
func TestProjectSessionsProductionResourcesStayWithSourceAcrossSwitch(t *testing.T) {
	const (
		alphaUploadAName = "alpha-notes.md"
		alphaUploadABody = "Alpha uploaded notes line."
		alphaUploadBName = "alpha-spec.txt"
		alphaUploadBBody = "Alpha uploaded spec line."
		alphaLinkLabel   = "Alpha guide"
		alphaLinkURL     = "https://example.test/alpha-guide"

		betaUploadAName = "beta-notes.md"
		betaUploadABody = "Beta uploaded notes line."
		betaUploadBName = "beta-spec.txt"
		betaUploadBBody = "Beta uploaded spec line."
		betaLinkLabel   = "Beta guide"
		betaLinkURL     = "https://example.test/beta-guide"
	)

	script := nodetest.NewScript(
		nodetest.Step{Text: "Alpha ready: open [" + alphaLinkLabel + "](" + alphaLinkURL + ")."},
		nodetest.Step{Text: "Beta ready: open [" + betaLinkLabel + "](" + betaLinkURL + ")."},
	)

	f := newProjectSessionResourceFixture(t, script, true)
	alphaFileA := writeProbeMarkdownFile(t, alphaUploadAName, "# Alpha\n\n"+alphaUploadABody+"\n")
	alphaFileB := writeProbeMarkdownFile(t, alphaUploadBName, alphaUploadBBody+"\n")
	betaFileA := writeProbeMarkdownFile(t, betaUploadAName, "# Beta\n\n"+betaUploadABody+"\n")
	betaFileB := writeProbeMarkdownFile(t, betaUploadBName, betaUploadBBody+"\n")

	// 1. Alpha session opens its uploaded artifacts and HTTPS link via production handlers.
	f.sendMessage(f.alpha, "Review alpha files and share link.", alphaLinkLabel, alphaFileA, alphaFileB)
	f.clickTranscriptFileOpen(alphaUploadAName)
	alphaTabA := f.awaitPanelContent(f.alpha, native.PanelKind("artifact"), alphaUploadABody)
	f.clickTranscriptFileOpen(alphaUploadBName)
	alphaTabB := f.awaitPanelContent(f.alpha, native.PanelKind("artifact"), alphaUploadBBody, alphaUploadABody)

	var alphaBrowserTab native.PanelTab
	f.clickTranscriptLink(alphaLinkLabel)
	if mygo.WebViewAvailable() {
		alphaBrowserTab = f.awaitPanelContent(f.alpha, native.PanelKind("browser"), alphaLinkURL, alphaUploadBBody)
		if opened := f.w.Tester.OpenedURLs(); len(opened) != 0 {
			t.Fatalf("alpha plain HTTPS click unexpectedly called system OpenURL: %q", opened)
		}
	} else {
		f.w.Await("alpha HTTPS click without WebView did not fall back to OpenURL", func() bool {
			return slices.Equal(f.w.Tester.OpenedURLs(), []string{alphaLinkURL})
		})
	}
	alphaTabs := slices.Clone(f.w.App.ConversationTabs(f.alpha.id()))
	if !slices.Contains(alphaTabs, alphaTabA) || !slices.Contains(alphaTabs, alphaTabB) {
		t.Fatalf("alpha tabs missing artifacts: %+v", alphaTabs)
	}
	if mygo.WebViewAvailable() && !slices.Contains(alphaTabs, alphaBrowserTab) {
		t.Fatalf("alpha tabs missing browser tab: %+v", alphaTabs)
	}

	// 2. Switch to Beta session: Alpha's tabs stay parked on Alpha and never leak into Beta.
	f.selectSession(f.beta)
	f.w.Await("switching to Beta did not isolate Alpha's panel tabs", func() bool {
		if f.w.App.FocusedConversation() != f.beta.id() || len(f.w.App.Panel.Tabs) != 0 {
			return false
		}
		_, details := assistantColumns(f.w)
		return details.W == 0 || (!assistantColumnText(f.w, details, alphaUploadBBody) && !assistantColumnText(f.w, details, alphaLinkURL))
	})
	if got := f.w.App.ConversationTabs(f.alpha.id()); !slices.Equal(got, alphaTabs) {
		t.Fatalf("parked alpha tabs changed after switching to Beta: got %+v, want %+v", got, alphaTabs)
	}

	// 3. Beta session opens its own uploaded artifacts and HTTPS link.
	f.sendMessage(f.beta, "Review beta files and share link.", betaLinkLabel, betaFileA, betaFileB)
	f.clickTranscriptFileOpen(betaUploadAName)
	betaTabA := f.awaitPanelContent(f.beta, native.PanelKind("artifact"), betaUploadABody, alphaUploadABody, alphaUploadBBody)
	f.clickTranscriptFileOpen(betaUploadBName)
	betaTabB := f.awaitPanelContent(f.beta, native.PanelKind("artifact"), betaUploadBBody, alphaUploadBBody, betaUploadABody)

	var betaBrowserTab native.PanelTab
	f.clickTranscriptLink(betaLinkLabel)
	if mygo.WebViewAvailable() {
		betaBrowserTab = f.awaitPanelContent(f.beta, native.PanelKind("browser"), betaLinkURL, alphaLinkURL, alphaUploadBBody)
		if opened := f.w.Tester.OpenedURLs(); len(opened) != 0 {
			t.Fatalf("beta plain HTTPS click unexpectedly called system OpenURL: %q", opened)
		}
	} else {
		f.w.Await("beta HTTPS click without WebView did not fall back to OpenURL", func() bool {
			return slices.Equal(f.w.Tester.OpenedURLs(), []string{alphaLinkURL, betaLinkURL})
		})
	}
	betaTabs := slices.Clone(f.w.App.ConversationTabs(f.beta.id()))
	if !slices.Contains(betaTabs, betaTabA) || !slices.Contains(betaTabs, betaTabB) {
		t.Fatalf("beta tabs missing artifacts: %+v", betaTabs)
	}
	if mygo.WebViewAvailable() && !slices.Contains(betaTabs, betaBrowserTab) {
		t.Fatalf("beta tabs missing browser tab: %+v", betaTabs)
	}
	assertDisjointConversationTabs(t, f.w, f.alpha, f.beta)

	// 4. Switch Beta -> Alpha -> Beta: each session restores its own exact tabs and content.
	f.selectSession(f.alpha)
	if mygo.WebViewAvailable() {
		got := f.awaitPanelContent(f.alpha, native.PanelKind("browser"), alphaLinkURL, betaLinkURL, betaUploadBBody)
		if got != alphaBrowserTab {
			t.Fatalf("restored alpha active tab = %+v, want %+v", got, alphaBrowserTab)
		}
	} else {
		got := f.awaitPanelContent(f.alpha, native.PanelKind("artifact"), alphaUploadBBody, betaUploadBBody, betaUploadABody)
		if got != alphaTabB {
			t.Fatalf("restored alpha active tab = %+v, want %+v", got, alphaTabB)
		}
	}
	if !slices.Equal(f.w.App.Panel.Tabs, alphaTabs) {
		t.Fatalf("restored alpha panel tabs = %+v, want %+v", f.w.App.Panel.Tabs, alphaTabs)
	}
	f.clickTranscriptFileOpen(alphaUploadAName)
	f.awaitPanelContent(f.alpha, native.PanelKind("artifact"), alphaUploadABody, betaUploadABody, betaLinkURL)

	f.selectSession(f.beta)
	if mygo.WebViewAvailable() {
		got := f.awaitPanelContent(f.beta, native.PanelKind("browser"), betaLinkURL, alphaLinkURL, alphaUploadABody)
		if got != betaBrowserTab {
			t.Fatalf("restored beta active tab = %+v, want %+v", got, betaBrowserTab)
		}
	} else {
		got := f.awaitPanelContent(f.beta, native.PanelKind("artifact"), betaUploadBBody, alphaUploadBBody, alphaUploadABody)
		if got != betaTabB {
			t.Fatalf("restored beta active tab = %+v, want %+v", got, betaTabB)
		}
	}
	if !slices.Equal(f.w.App.Panel.Tabs, betaTabs) {
		t.Fatalf("restored beta panel tabs = %+v, want %+v", f.w.App.Panel.Tabs, betaTabs)
	}
	assertDisjointConversationTabs(t, f.w, f.alpha, f.beta)
}

// TestProjectSessionPendingArtifactStaysWithSourceAcrossSwitch holds Alpha's
// read_artifact dispatch while opening Beta's brief, then verifies both briefs
// can be read in their original tabs without clicking either message again.
func TestProjectSessionPendingArtifactStaysWithSourceAcrossSwitch(t *testing.T) {
	const (
		alphaTitle = "Alpha delayed.html"
		alphaBody  = "Alpha delayed published body."
		alphaReply = "Alpha delayed brief ready."

		betaTitle = "Beta immediate.html"
		betaBody  = "Beta immediate published body."
		betaReply = "Beta immediate brief ready."
	)

	script := nodetest.NewScript(
		nodetest.Step{ID: "alpha-discover", Tool: "tool_search", Arguments: nodetest.Arguments(map[string]string{"query": "select:write_brief"})},
		nodetest.Step{ID: "alpha-publish", Tool: "write_brief", Arguments: nodetest.Arguments(map[string]string{"title": alphaTitle, "html": "<p>" + alphaBody + "</p>"})},
		nodetest.Step{Text: alphaReply},
		nodetest.Step{ID: "beta-discover", Tool: "tool_search", Arguments: nodetest.Arguments(map[string]string{"query": "select:write_brief"})},
		nodetest.Step{ID: "beta-publish", Tool: "write_brief", Arguments: nodetest.Arguments(map[string]string{"title": betaTitle, "html": "<p>" + betaBody + "</p>"})},
		nodetest.Step{Text: betaReply},
	)

	f := newProjectSessionResourceFixture(t, script, false)
	f.sendMessage(f.alpha, "Publish alpha delayed brief.", alphaReply)
	f.selectSession(f.beta)
	f.sendMessage(f.beta, "Publish beta immediate brief.", betaReply)
	f.selectSession(f.alpha)

	readStarted := make(chan struct{})
	releaseRead := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseRead) }) }
	t.Cleanup(release)

	var gated atomic.Bool
	var readCount atomic.Int32
	f.w.Controller.OnDispatch(func(kind string) {
		if kind != "read_artifact" {
			return
		}
		readCount.Add(1)
		if gated.CompareAndSwap(false, true) {
			close(readStarted)
			<-releaseRead
		}
	})
	t.Cleanup(func() { f.w.Controller.OnDispatch(nil) })

	// 1. Open Alpha's published brief and deterministically pause its read_artifact RPC.
	f.clickTranscriptFileOpen(alphaTitle)
	select {
	case <-readStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("Alpha read_artifact did not dispatch")
	}
	var alphaTab native.PanelTab
	f.w.Await("Alpha loading artifact tab did not mount while read_artifact is paused", func() bool {
		if f.w.App.FocusedConversation() != f.alpha.id() || !f.w.App.PanelOpen {
			return false
		}
		tab := f.w.App.Panel.Active
		if tab.Kind != native.PanelKind("artifact") || tab.ID == "" {
			return false
		}
		alphaTab = tab
		return slices.Contains(f.w.App.ConversationTabs(f.alpha.id()), alphaTab)
	})
	if _, details := assistantColumns(f.w); assistantColumnText(f.w, details, alphaBody) {
		t.Fatal("Alpha artifact body rendered before read_artifact was released")
	}

	// 2. Switch to Beta while Alpha's read_artifact is blocked, then open Beta's brief.
	f.selectSession(f.beta)
	f.w.Await("Alpha loading tab leaked into Beta panel after switch", func() bool {
		return f.w.App.FocusedConversation() == f.beta.id() && len(f.w.App.Panel.Tabs) == 0
	})
	f.clickTranscriptFileOpen(betaTitle)
	betaTab := f.awaitPanelContent(f.beta, native.PanelKind("artifact"), betaBody, alphaBody)
	if betaTab == alphaTab {
		t.Fatalf("Beta and Alpha artifacts collided on tab %+v", betaTab)
	}

	// The loading tab belongs to Alpha while Beta is showing its own artifact.
	if got := f.w.App.ConversationTabs(f.alpha.id()); !slices.Equal(got, []native.PanelTab{alphaTab}) {
		t.Fatalf("Alpha parked tabs = %+v, want [%+v]", got, alphaTab)
	}
	if got := f.w.App.ConversationTabs(f.beta.id()); !slices.Equal(got, []native.PanelTab{betaTab}) {
		t.Fatalf("Beta tabs = %+v, want [%+v]", got, betaTab)
	}

	// Release Alpha's read and switch back without reopening its artifact.
	release()
	f.selectSession(f.alpha)
	restoredAlpha := f.awaitPanelContent(f.alpha, native.PanelKind("artifact"), alphaBody, betaBody)
	if restoredAlpha != alphaTab || !slices.Equal(f.w.App.Panel.Tabs, []native.PanelTab{alphaTab}) {
		t.Fatalf("restored Alpha panel = tabs=%+v active=%+v, want [%+v]", f.w.App.Panel.Tabs, restoredAlpha, alphaTab)
	}

	// 5. Switch back to Beta: Beta's own tab and body remain intact.
	f.selectSession(f.beta)
	restoredBeta := f.awaitPanelContent(f.beta, native.PanelKind("artifact"), betaBody, alphaBody)
	if restoredBeta != betaTab || !slices.Equal(f.w.App.Panel.Tabs, []native.PanelTab{betaTab}) {
		t.Fatalf("restored Beta panel = tabs=%+v active=%+v, want [%+v]", f.w.App.Panel.Tabs, restoredBeta, betaTab)
	}
	if got := readCount.Load(); got != 2 {
		t.Fatalf("read_artifact dispatch count = %d, want 2", got)
	}
}
