package codedesktop_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/node"
)

func TestOrdinaryConversationOpensPublishedArtifact(t *testing.T) {
	const title = "Review note.html"
	const body = "A distinct line from the published document."
	const reply = "The note is ready."
	script := nodetest.NewScript(
		nodetest.Step{ID: "discover", Tool: "tool_search", Arguments: nodetest.Arguments(map[string]string{"query": "select:write_brief"})},
		nodetest.Step{ID: "publish", Tool: "write_brief", Arguments: nodetest.Arguments(map[string]string{"title": title, "html": "<p>" + body + "</p>"})},
		nodetest.Step{Text: reply},
	)
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1640, 960)
	project := w.CreateProject("Artifact fixture", t.TempDir())
	session := w.OpenProjectSession(project.ID)

	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleTextField, support.Label("composer")))
	w.Tester.Type("Publish a short review note.")
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))

	var open ui.AccessInfo
	w.Await("the transcript did not offer the published document", func() bool {
		log, ok := assistantColumnControl(w, assistantMain(w), ui.RoleLog, "")
		if !ok || !assistantColumnText(w, log.Bounds, title) || !assistantColumnText(w, log.Bounds, reply) {
			return false
		}
		entry, ok := assistantColumnControl(w, log.Bounds, ui.RoleButton, support.Label("artifact_open"))
		stable := open.Bounds == entry.Bounds
		open = entry
		return ok && !open.Disabled && stable
	})

	sid := session.ID.String()
	w.Click(open)
	w.Await("the published note did not open beside its conversation", func() bool {
		_, details := assistantColumns(w)
		tab := w.App.Panel.Active
		return w.App.Page == native.ConversationPage && w.App.FocusedConversation() == sid &&
			w.App.PanelOpen && tab.Kind == native.PanelKind("artifact") &&
			slices.Contains(w.App.ConversationTabs(sid), tab) && assistantColumnText(w, details, body)
	})
}
