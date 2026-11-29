package desktop

import (
	"testing"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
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
