package desktop

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestCompletedDeskTaskExtractsPromotedTriageItem(t *testing.T) {
	project := protocol.ProjectID{7}
	promoted, _ := json.Marshal(map[string]any{
		"triage": map[string]any{"id": 18, "status": "promoted"},
		"item":   service.Item{ID: 42, Project: project, Title: "Investigate model unavailable"},
	})
	ref, ok := completedDeskTask(view.ConversationToolCall{Name: "triage_external_item", Result: promoted})
	if !ok || ref.Item != 42 || ref.Project != project || ref.Title != "Investigate model unavailable" {
		t.Fatalf("promoted triage card ref = %+v (ok=%v)", ref, ok)
	}

	dismissed, _ := json.Marshal(map[string]any{
		"triage": map[string]any{"id": 18, "status": "dismissed"},
	})
	if ref, ok := completedDeskTask(view.ConversationToolCall{Name: "triage_external_item", Result: dismissed}); ok {
		t.Fatalf("dismissed triage should not produce a task card: %+v", ref)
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
