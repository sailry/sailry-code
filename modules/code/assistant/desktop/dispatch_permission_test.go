package desktop

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestDispatchPermissionOptionsMatchComposerStandard(t *testing.T) {
	want := []dispatchPermissionOption{
		{
			value:    protocol.PermissionAsk,
			labelKey: "composer_permission_ask",
			descKey:  "composer_permission_ask_description",
			icon:     icons.ShieldQuestion,
		},
		{
			value:    protocol.PermissionSmart,
			labelKey: "composer_permission_smart",
			descKey:  "composer_permission_smart_description",
			icon:     icons.ShieldCheck,
			tint:     theme.Tints[0],
		},
		{
			value:    protocol.PermissionFull,
			labelKey: "composer_permission_full",
			descKey:  "composer_permission_full_description",
			icon:     icons.ShieldAlert,
			tint:     theme.Tints[3],
			warning:  true,
		},
	}
	if len(dispatchPermissionOptions) != len(want) {
		t.Fatalf("dispatchPermissionOptions len = %d, want %d", len(dispatchPermissionOptions), len(want))
	}
	for i := range want {
		if dispatchPermissionOptions[i] != want[i] {
			t.Fatalf("option[%d] = %+v, want %+v", i, dispatchPermissionOptions[i], want[i])
		}
	}
}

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
	if got := wb.contactPermission("team:1"); got != protocol.PermissionSmart {
		t.Fatalf("default contactPermission = %q, want smart", got)
	}
	wb.contactPermissions = map[string]protocol.Permission{
		service.LeadBot: protocol.PermissionProject, // legacy project normalizes to smart
		"team:1":        protocol.PermissionFull,
		"role:2":        protocol.PermissionAsk,
	}
	for _, alias := range []string{"", sailry, service.LeadBot, "bot:default"} {
		if got := wb.contactPermission(alias); got != protocol.PermissionSmart {
			t.Fatalf("contactPermission(%q) = %q, want smart", alias, got)
		}
	}
	if got := wb.contactPermission("team:1"); got != protocol.PermissionFull {
		t.Fatalf("team:1 permission = %q, want full", got)
	}
	if got := wb.contactPermission("role:2"); got != protocol.PermissionAsk {
		t.Fatalf("role:2 ask permission = %q, want ask", got)
	}

	// Non-vacuous guards: real store + Post/Async are present, so ONLY !connected / mutating block writes.
	wb.projection.CanWrite = true
	wb.data.connected = false
	wb.setContactPermission(sailry, protocol.PermissionFull)
	if got := wb.contactPermission(sailry); got != protocol.PermissionSmart {
		t.Fatalf("offline setContactPermission mutated state to %q", got)
	}
	wb.data.connected = true
	wb.mutating = true
	wb.setContactPermission(sailry, protocol.PermissionFull)
	if got := wb.contactPermission(sailry); got != protocol.PermissionSmart {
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
	wb.setContactPermission("invalid-target", protocol.PermissionFull)
	if got := wb.contactPermission("invalid-target"); got != protocol.PermissionSmart {
		t.Fatalf("failed setContactPermission did not roll back: got %q", got)
	}
}
