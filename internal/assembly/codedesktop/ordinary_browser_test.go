package codedesktop_test

import (
	"context"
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
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestOrdinaryConversationDefaultHTTPSClickOpensBrowserPanel(t *testing.T) {
	const (
		linkLabel = "Ordinary HTTPS guide"
		linkURL   = "https://example.test/ordinary-https-guide"
	)
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript(nodetest.Step{Text: "Open [" + linkLabel + "](" + linkURL + ") now."})
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	nodetest.SeedDefaults(t, owner, nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull))

	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.SetWebViewWindow(new(mygo.Window))
	w.Tester.SetSize(1640, 960)

	project := w.CreateProject("Browser fixture", t.TempDir())
	ordinary := w.OpenProjectSession(project.ID)

	field := awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleTextField, support.Label("composer"))
	w.Click(field)
	w.Tester.Type("Share the guide.")
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))

	awaitLinkBounds := func() ui.Rect {
		t.Helper()
		var bounds ui.Rect
		var found bool
		w.Await("ordinary conversation markdown link did not render", func() bool {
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
					(entry.Name == linkLabel || strings.Contains(entry.Name, linkLabel)) {
					next, hit = entry.Bounds, true
					break
				}
			}
			if !hit {
				next, hit = assistantTextBounds(w, transcript.Bounds, linkLabel)
			}
			stable := hit && found && next == bounds
			bounds, found = next, hit
			return stable
		})
		return bounds
	}

	bounds := awaitLinkBounds()
	w.Tester.ClickAt(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
	sid := ordinary.ID.String()
	browserTabs := func() int {
		count := 0
		for _, tab := range w.App.ConversationTabs(sid) {
			if tab.Kind == native.PanelKind("browser") {
				count++
			}
		}
		return count
	}
	if !mygo.WebViewAvailable() {
		w.Await("HTTPS click without WebView did not fall back to system OpenURL", func() bool {
			return slices.Equal(w.Tester.OpenedURLs(), []string{linkURL})
		})
		if w.App.Page != native.ConversationPage || w.App.FocusedConversation() != sid || browserTabs() != 0 {
			t.Fatalf("unexpected fallback state: page=%q focused=%q tabs=%+v", w.App.Page, w.App.FocusedConversation(), w.App.Panel.Tabs)
		}
		return
	}

	w.Await("default HTTPS click in ordinary chat did not open in-panel browser tab", func() bool {
		if w.App.Page != native.ConversationPage || w.App.Sidebar.Selected != sid || w.App.FocusedConversation() != sid || !w.App.PanelOpen {
			return false
		}
		if browserTabs() != 1 || w.App.Panel.Active.Kind != native.PanelKind("browser") || w.App.Panel.Active.ID == "" {
			return false
		}
		_, details := assistantColumns(w)
		return details.W > 0 && assistantColumnText(w, details, linkURL)
	})
	if opened := w.Tester.OpenedURLs(); len(opened) != 0 {
		t.Fatalf("plain HTTPS click unexpectedly invoked system OpenURL: %q", opened)
	}
	if convTabs := w.App.ConversationTabs(sid); !slices.Contains(convTabs, w.App.Panel.Active) {
		t.Fatalf("ordinary conversation panel tabs = %+v, want [%+v]", convTabs, w.App.Panel.Active)
	}

	mod := ui.Ctrl
	if runtime.GOOS == "darwin" {
		mod = ui.Cmd
	}
	bounds = awaitLinkBounds()
	w.Tester.ClickAtWith(mod, bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
	w.Await("modifier HTTPS click did not open externally", func() bool {
		return slices.Equal(w.Tester.OpenedURLs(), []string{linkURL})
	})
	if browserTabs() != 1 {
		t.Fatalf("modifier HTTPS click opened extra browser tab: %+v", w.App.Panel.Tabs)
	}
}
