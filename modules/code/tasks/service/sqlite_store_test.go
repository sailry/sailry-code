package tasks

import (
	"context"
	"encoding/json"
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

func TestSQLiteMigrationRestoresDeletedItemsAndRejectsLateReplay(t *testing.T) {
	ctx := context.Background()
	node := protocol.NodeID{1}
	work := nodeTaskFixture()
	work.ID = protocol.RequestID{11}
	work.Session = new(protocol.SessionID{21})

	// Build a legacy JSON file that has only terminal history records for a deleted task
	// and no explicit deleted_items map (early JSON format).
	legacySeed := NewStore(t.TempDir())
	_, card, _, err := legacySeed.ImportNodeWorkDetailed(node, work)
	if err != nil {
		t.Fatalf("seed ImportNodeWorkDetailed: %v", err)
	}
	cancelled, err := legacySeed.Move(card.ID, card.Revision, Cancelled)
	if err != nil {
		t.Fatalf("seed Move: %v", err)
	}
	if _, _, err := legacySeed.DeleteFinishedItems([]uint64{cancelled.ID}); err != nil {
		t.Fatalf("seed DeleteFinishedItems: %v", err)
	}
	raw, err := os.ReadFile(legacySeed.path)
	if err != nil {
		t.Fatalf("read seeded json: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("unmarshal seeded json: %v", err)
	}
	delete(payload, "deleted_items")
	legacyBytes, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal legacy json without deleted_items: %v", err)
	}

	late := work
	late.Revision++

	// 1. JSON path keeps the board empty on late replay.
	jsonProfile := t.TempDir()
	if err := os.WriteFile(filepath.Join(jsonProfile, storeFilename), legacyBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	jsonStore := NewStore(jsonProfile)
	if err := jsonStore.ImportNodeWork(node, []protocol.ProjectTaskWork{late}); err != nil {
		t.Fatalf("json late replay: %v", err)
	}
	if items, err := jsonStore.List(); err != nil || len(items) != 0 {
		t.Fatalf("json board after late replay = %+v, %v; want empty", items, err)
	}

	// 2. SQLite-migrated path must also keep the board empty on late replay.
	sqlProfile := t.TempDir()
	if err := os.WriteFile(filepath.Join(sqlProfile, storeFilename), legacyBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	handle, err := storage.OpenHandle(ctx, filepath.Join(sqlProfile, "sailry-code-tasks.turso"))
	if err != nil {
		t.Fatalf("OpenHandle: %v", err)
	}
	defer func() { _ = handle.Close() }()
	sqlStore := NewStoreWithDB(sqlProfile, handle)
	if err := sqlStore.ImportNodeWork(node, []protocol.ProjectTaskWork{late}); err != nil {
		t.Fatalf("sqlite late replay: %v", err)
	}
	if items, err := sqlStore.List(); err != nil || len(items) != 0 {
		t.Fatalf("sqlite board after late replay = %+v, %v; want empty", items, err)
	}
}

func TestSQLiteMigrationRetriesAfterTransientStatError(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "sailry-code-tasks.turso")
	handle, err := storage.OpenHandle(ctx, dbPath)
	if err != nil {
		t.Fatalf("OpenHandle: %v", err)
	}
	defer func() { _ = handle.Close() }()

	// Place a regular file where the profile directory is expected so os.Stat(s.path)
	// fails with ENOTDIR (a non-ErrNotExist error) on all platforms including root.
	blockedProfile := filepath.Join(tmp, "profile")
	if err := os.WriteFile(blockedProfile, []byte("not-a-dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	store1 := NewStoreWithDB(blockedProfile, handle)
	if _, err := store1.List(); err == nil {
		t.Fatal("expected migration to fail when os.Stat returns a non-ErrNotExist error")
	}

	// Recover the profile directory with a valid legacy JSON store and retry.
	if err := os.Remove(blockedProfile); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(blockedProfile, 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := NewStore(blockedProfile)
	created, err := legacy.Create(Draft{
		Title:   "Recovered after transient stat error",
		Node:    protocol.NodeID{9},
		Project: protocol.ProjectID{8},
		Target:  "main",
	})
	if err != nil {
		t.Fatalf("seed legacy json: %v", err)
	}

	store2 := NewStoreWithDB(blockedProfile, handle)
	items, err := store2.List()
	if err != nil {
		t.Fatalf("List after recovery: %v", err)
	}
	if len(items) != 1 || items[0].ID != created.ID || items[0].Title != created.Title {
		t.Fatalf("recovered items = %+v, want [%+v]", items, created)
	}
}

func TestSQLiteStoreMetaEnvCacheAndInvalidation(t *testing.T) {
	ctx := context.Background()
	profile := t.TempDir()
	dbPath := filepath.Join(profile, "sailry-code-tasks.turso")
	handle, err := storage.OpenHandle(ctx, dbPath)
	if err != nil {
		t.Fatalf("OpenHandle: %v", err)
	}
	defer func() { _ = handle.Close() }()

	project := protocol.ProjectID{11, 12, 13}
	nodeID := protocol.NodeID{14, 15, 16}
	store1 := NewStoreWithDB(profile, handle)

	// 1. Repeated writes populate and reuse metaEnv cache cleanly.
	first, err := store1.Create(Draft{Title: "First", Node: nodeID, Project: project, Target: "main"})
	if err != nil {
		t.Fatalf("Create first: %v", err)
	}
	entry := store1.lockEntry()
	if len(entry.metaEnv) == 0 {
		t.Fatal("expected metaEnv cache to be populated after SQLite save")
	}
	second, err := store1.Create(Draft{Title: "Second", Node: nodeID, Project: project, Target: "main"})
	if err != nil {
		t.Fatalf("Create second: %v", err)
	}
	if _, err := store1.Edit(first.ID, first.Revision, Draft{Title: "First Edited", Node: nodeID, Project: project, Target: "main"}); err != nil {
		t.Fatalf("Edit first: %v", err)
	}

	// 2. Clearing prevMetaEnv forces full-meta write fallback without losing items.
	entry.metaEnv = nil
	if _, err := store1.Edit(second.ID, second.Revision, Draft{Title: "Second Edited", Node: nodeID, Project: project, Target: "main"}); err != nil {
		t.Fatalf("Edit second with nil metaEnv: %v", err)
	}
	if len(entry.metaEnv) == 0 {
		t.Fatal("expected metaEnv cache to repopulate after nil fallback")
	}

	// 3. Reopening a second store against the same handle reads both edited items cleanly.
	store2 := NewStoreWithDB(profile, handle)
	items, err := store2.List()
	if err != nil {
		t.Fatalf("store2.List: %v", err)
	}
	if len(items) != 2 || items[0].Title != "First Edited" || items[1].Title != "Second Edited" {
		t.Fatalf("unexpected persisted items after metaEnv diff writes: %+v", items)
	}
}
