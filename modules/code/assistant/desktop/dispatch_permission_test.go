package desktop

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestWorkbenchContactPermissionNormalizationGuardsAndRollback(t *testing.T) {
	store := service.NewStore(t.TempDir())
	wb := &workbench{
		ctx:    context.Background(),
		store:  store,
		active: true,
		services: view.Services{
			Post:  func(fn func(*ui.Context)) bool { fn(nil); return true },
			Async: func(fn func()) bool { fn(); return true },
		},
	}
	if got := wb.contactPermission("team:1"); got != protocol.PermissionProject {
		t.Fatalf("default contactPermission = %q, want project", got)
	}
	wb.contactPermissions = map[string]protocol.Permission{
		service.LeadBot: protocol.PermissionAsk,
		"team:1":        protocol.PermissionFull,
		"role:2":        protocol.PermissionAsk,
	}
	for _, alias := range []string{"", sailry, service.LeadBot, "bot:default"} {
		if got := wb.contactPermission(alias); got != protocol.PermissionAsk {
			t.Fatalf("contactPermission(%q) = %q, want ask", alias, got)
		}
	}
	if got := wb.contactPermission("team:1"); got != protocol.PermissionFull {
		t.Fatalf("team:1 permission = %q, want full", got)
	}
	if got := wb.contactPermission("role:2"); got != protocol.PermissionAsk {
		t.Fatalf("role:2 permission = %q, want ask", got)
	}

	// Non-vacuous guards: real store + Post/Async are present, so ONLY !connected / mutating block writes.
	wb.projection.CanWrite = true
	wb.data.connected = false
	wb.setContactPermission(sailry, protocol.PermissionFull)
	if got := wb.contactPermission(sailry); got != protocol.PermissionAsk {
		t.Fatalf("offline setContactPermission mutated state to %q", got)
	}
	wb.data.connected = true
	wb.mutating = true
	wb.setContactPermission(sailry, protocol.PermissionFull)
	if got := wb.contactPermission(sailry); got != protocol.PermissionAsk {
		t.Fatalf("busy setContactPermission mutated state to %q", got)
	}

	// Happy path persists under canonical LeadBot key.
	wb.mutating = false
	wb.setContactPermission(sailry, protocol.PermissionFull)
	if got := wb.contactPermission(sailry); got != protocol.PermissionFull {
		t.Fatalf("saved sailry permission = %q, want full", got)
	}
	if persisted, err := store.ContactPermission(service.LeadBot); err != nil || persisted != protocol.PermissionFull {
		t.Fatalf("persisted LeadBot permission = %q (%v), want full", persisted, err)
	}

	// Failure rolls back optimistic update.
	wb.setContactPermission("invalid-target", protocol.PermissionAsk)
	if got := wb.contactPermission("invalid-target"); got != protocol.PermissionProject {
		t.Fatalf("failed setContactPermission did not roll back: got %q", got)
	}
}
