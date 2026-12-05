package tasks

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/native/storage"
)

func TestSQLiteStoreMigratesLegacyJSONAndRoundTrips(t *testing.T) {
	ctx := context.Background()
	profile := t.TempDir()

	// Seed a legacy JSON store with items, charter, and sailry chat.
	legacy := NewStore(profile)
	project := protocol.ProjectID{1, 2, 3}
	nodeID := protocol.NodeID{4, 5, 6}
	created, err := legacy.Create(Draft{
		Title:   "Migrate me",
		Node:    nodeID,
		Project: project,
		Target:  "main",
	})
	if err != nil {
		t.Fatalf("legacy Create: %v", err)
	}
	if _, err := legacy.SaveCharter(Charter{Project: project, Goal: "Core repo", Lead: LeadBot}, 0); err != nil {
		t.Fatalf("legacy SaveCharter: %v", err)
	}
	chatSession := protocol.SessionID{7, 8, 9}
	if _, err := legacy.BindSailryChat(protocol.SessionID{}, chatSession); err != nil {
		t.Fatalf("legacy BindSailryChat: %v", err)
	}

	// Open a real Turso Handle and construct Store backed by ModuleDB.
	dbPath := filepath.Join(profile, "sailry-code-tasks.turso")
	handle, err := storage.OpenHandle(ctx, dbPath)
	if err != nil {
		t.Fatalf("OpenHandle: %v", err)
	}
	defer func() {
		if err := handle.Close(); err != nil {
			t.Fatalf("handle.Close: %v", err)
		}
	}()

	sqlStore := NewStoreWithDB(profile, handle)
	st, err := sqlStore.ReadCommandCenterState(time.Now())
	if err != nil {
		t.Fatalf("ReadCommandCenterState after migration: %v", err)
	}
	if len(st.Items) != 1 || st.Items[0].ID != created.ID || st.Items[0].Title != "Migrate me" {
		t.Fatalf("unexpected migrated items: %#v", st.Items)
	}
	if len(st.Charters) != 1 || st.Charters[0].Goal != "Core repo" {
		t.Fatalf("unexpected migrated charters: %#v", st.Charters)
	}
	chat, err := sqlStore.ReadSailryChat()
	if err != nil || chat.Session != chatSession {
		t.Fatalf("unexpected migrated sailry chat: %#v, err=%v", chat, err)
	}

	// Verify legacy JSON file was renamed to .migrated.
	if _, err := os.Stat(filepath.Join(profile, storeFilename)); !os.IsNotExist(err) {
		t.Fatalf("expected legacy json to be renamed away, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(profile, storeFilename+".migrated")); err != nil {
		t.Fatalf("expected .migrated backup file: %v", err)
	}

	// Verify BoardFileVersion advances on SQLite writes and invalidates cache.
	v1 := sqlStore.BoardFileVersion()
	if !v1.Matches(v1) {
		t.Fatal("expected SQLite BoardFileVersion to match itself")
	}
	created2, err := sqlStore.Create(Draft{
		Title:   "Created in SQLite",
		Node:    nodeID,
		Project: project,
		Target:  "main",
	})
	if err != nil {
		t.Fatalf("SQLite Create: %v", err)
	}
	v2 := sqlStore.BoardFileVersion()
	if v1.Matches(v2) {
		t.Fatal("expected BoardFileVersion to advance after SQLite write")
	}

	// Reopen a fresh Store against the same DB handle and verify no re-import & full persistence.
	sqlStore2 := NewStoreWithDB(profile, handle)
	items, err := sqlStore2.List()
	if err != nil {
		t.Fatalf("reopen List: %v", err)
	}
	if len(items) != 2 || items[1].ID != created2.ID || items[1].Title != "Created in SQLite" {
		t.Fatalf("unexpected items after reopen: %#v", items)
	}
}

func TestSQLiteStoreColdRecoveryPreservesDeletedHighWaterMarkAndDiffParity(t *testing.T) {
	ctx := context.Background()
	profile := t.TempDir()
	dbPath := filepath.Join(profile, "sailry-code-tasks.turso")
	handle, err := storage.OpenHandle(ctx, dbPath)
	if err != nil {
		t.Fatalf("OpenHandle: %v", err)
	}
	project := protocol.ProjectID{2, 3, 4}
	nodeID := protocol.NodeID{5, 6, 7}

	store1 := NewStoreWithDB(profile, handle)
	first, err := store1.Create(Draft{Title: "First", Node: nodeID, Project: project, Target: "main"})
	if err != nil {
		t.Fatalf("Create first: %v", err)
	}
	second, err := store1.Create(Draft{Title: "Second", Node: nodeID, Project: project, Target: "main"})
	if err != nil {
		t.Fatalf("Create second: %v", err)
	}
	// Edit first via incremental diff path.
	edited, err := store1.Edit(first.ID, first.Revision, Draft{Title: "First Updated", Node: nodeID, Project: project, Target: "main"})
	if err != nil {
		t.Fatalf("Edit first: %v", err)
	}
	// Cancel and delete the highest-ID item (second).
	cancelled, _, err := store1.CancelWithDelta(second.ID, second.Revision, "drop")
	if err != nil {
		t.Fatalf("CancelWithDelta second: %v", err)
	}
	if _, _, err := store1.DeleteFinishedItems([]uint64{cancelled.ID}); err != nil {
		t.Fatalf("DeleteFinishedItems second: %v", err)
	}
	if err := handle.Close(); err != nil {
		t.Fatalf("Close handle1: %v", err)
	}

	// Cold reopen from disk with fresh Store & Handle.
	handle2, err := storage.OpenHandle(ctx, dbPath)
	if err != nil {
		t.Fatalf("Reopen Handle: %v", err)
	}
	defer func() {
		if err := handle2.Close(); err != nil {
			t.Fatalf("Close handle2: %v", err)
		}
	}()
	store2 := NewStoreWithDB(profile, handle2)
	items, err := store2.List()
	if err != nil {
		t.Fatalf("List after cold reopen: %v", err)
	}
	if len(items) != 1 || items[0].ID != edited.ID || items[0].Title != "First Updated" {
		t.Fatalf("cold reopen items = %+v, want single edited item %d", items, edited.ID)
	}
	third, err := store2.Create(Draft{Title: "Third", Node: nodeID, Project: project, Target: "main"})
	if err != nil {
		t.Fatalf("Create third after cold reopen: %v", err)
	}
	if third.ID <= second.ID {
		t.Fatalf("new item ID %d reused deleted high-water ID %d", third.ID, second.ID)
	}
}
