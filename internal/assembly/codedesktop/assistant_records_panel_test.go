package codedesktop_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

// A records row opens its detail in the shell's right panel beside the
// records page, not in a conversation's panel.
func TestAssistantRecordRowOpensShellPanel(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, nodetest.NewScript(nodetest.Step{}), node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1568, 1000)
	project := w.CreateProject("Design System", t.TempDir())
	store := workitems.NewStore(profile)
	if _, err := store.Create(workitems.Draft{Title: "Zebra record task", Node: owner.ID(), Project: project.ID}); err != nil {
		t.Fatal(err)
	}
	w.App.Navigate(assistant.PageID)
	sb := assistantSidebar(assistantMain(w))
	records, _ := assistantColumnControl(w, sb, ui.RoleButton, assistantTaskCatalog.In("en", "assistant_records"))
	w.Click(records)
	var row ui.AccessInfo
	w.Await("row", func() bool {
		for _, e := range w.Tester.AccessAll() {
			if e.Role == ui.RoleButton && !e.Offscreen && e.Bounds.W > 400 {
				if b, ok := w.Tester.Find("#1 Zebra record task"); ok && b.Y >= e.Bounds.Y && b.Y < e.Bounds.Y+e.Bounds.H {
					row = e
					return true
				}
			}
		}
		return false
	})
	w.Click(row)
	w.Await("record detail in the right panel", func() bool {
		_, ok := w.Tester.Find("Zebra record task")
		return ok
	})
	if w.App.Page != assistant.PageID || !w.App.PanelOpen || len(w.App.Panel.Tabs) != 1 {
		t.Fatalf("page=%v open=%v tabs=%v, want the records page with one panel tab", w.App.Page, w.App.PanelOpen, w.App.Panel.Tabs)
	}
}
