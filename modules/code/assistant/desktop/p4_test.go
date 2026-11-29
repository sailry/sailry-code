package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestP4CharterDialogStateLifetimeAndActSelection(t *testing.T) {
	proj := protocol.ProjectID{0x55}
	var dlg charterDialogState
	dlg.syncRequest(screen{
		PageLifetime:  1,
		CharterDialog: charterDialogRequest{seq: 1, project: proj},
		Charters: []service.Charter{{
			Project:  proj,
			Revision: 2,
			Lead:     service.LeadBot,
			Autonomy: service.AutonomyAct,
		}},
	})
	if !dlg.open || !dlg.editing || dlg.autonomy != service.AutonomyAct {
		t.Fatalf("charterDialogState did not load AutonomyAct charter: %+v", dlg)
	}
	dlg.busy = true
	attBefore := dlg.attempt
	dlg.syncRequest(screen{
		PageLifetime:  2,
		CharterDialog: charterDialogRequest{seq: 1, project: proj},
	})
	if dlg.busy || dlg.attempt == attBefore {
		t.Fatalf("charterDialogState stayed stuck busy across page hide: %+v", dlg)
	}
}

func TestProjectSettingsWaitForTheRequestedHostsCurrentCharter(t *testing.T) {
	node, peer := protocol.NodeID{1}, protocol.NodeID{2}
	atlas, beacon := protocol.ProjectID{1}, protocol.ProjectID{2}
	store := service.NewStore(t.TempDir())
	var work func()
	p := &workbench{
		ctx: t.Context(), active: true, loaded: true, store: store,
		services: view.Services{
			Node:  node,
			Async: func(fn func()) bool { work = fn; return true },
			Post:  func(fn func(*ui.Context)) bool { fn(nil); return true },
		},
		projection: screen{CanWrite: true},
	}
	var dialog charterDialogState
	project := func() {
		dialog.syncRequest(screen{Host: p.services.Node, CharterDialog: p.charterDialogReq, Charters: p.charters})
	}

	p.openCharterDialog(beacon)
	p.reload()
	p.openCharterDialog(atlas)
	if !p.storeDirty.Load() {
		t.Fatal("the new project did not request a fresh read")
	}
	work()
	project()
	if dialog.open {
		t.Fatalf("a read started for Beacon opened Atlas with revision %d", dialog.expectedRevision)
	}
	saved, err := store.SaveCharter(service.Charter{Project: atlas, Lead: service.LeadBot, Goal: "Ship Atlas"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	p.reload()
	work()
	project()
	if !dialog.open || !dialog.editing || dialog.expectedRevision != saved.Revision || dialog.goal != saved.Goal || dialog.projectKey != atlas.String() {
		t.Fatalf("Atlas did not load its persisted settings: %+v", dialog)
	}
	dialog.goal = "Ship the Atlas release"
	other := saved
	other.Goal = "External edit"
	if _, err := store.SaveCharter(other, saved.Revision); err != nil {
		t.Fatal(err)
	}
	p.reload()
	work()
	project()
	if dialog.goal != "Ship the Atlas release" || dialog.expectedRevision != saved.Revision {
		t.Fatalf("a later read replaced an existing draft: %+v", dialog)
	}
	var saveErr error
	p.saveCharter(peer, dialog.draft(), dialog.expectedRevision, func(err error) { saveErr = err })
	if saveErr == nil {
		t.Fatal("a project callback from another host admitted a save")
	}
	p.closeCharterDialog(p.charterDialogReq.seq)
	project()
	if dialog.open {
		t.Fatal("the closed project form reappeared")
	}
}
