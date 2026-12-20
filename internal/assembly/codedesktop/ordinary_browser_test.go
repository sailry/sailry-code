package codedesktop_test

import (
	"context"
	"path/filepath"
	"runtime"
	"slices"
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
	defer checkWindowSignals(t, w.Tester)
	w.SetWebViewWindow(new(mygo.Window))
	w.Resize(1640, 960)

	project := w.CreateProject("Browser fixture", t.TempDir())
	ordinary := w.OpenProjectSession(project.ID)

	w.Do(protocol.Command{Kind: "submit_turn", Data: protocol.CommandSubmitTurnPayload{
		Session: ordinary.ID, ExpectedRevision: ordinary.Revision, Message: protocol.ConversationInput{Text: "Share the guide."},
	}})

	probe := assistantResourceProbe{t: t, w: w}
	probe.clickTranscriptLink(linkLabel, 0)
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
	probe.clickTranscriptLink(linkLabel, mod)
	w.Await("modifier HTTPS click did not open externally", func() bool {
		return slices.Equal(w.Tester.OpenedURLs(), []string{linkURL})
	})
	if browserTabs() != 1 {
		t.Fatalf("modifier HTTPS click opened extra browser tab: %+v", w.App.Panel.Tabs)
	}
}
