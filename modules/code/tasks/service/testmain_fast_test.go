package tasks

import (
	"os"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestMain(m *testing.M) {
	SetTestSkipSync(true)
	os.Exit(m.Run())
}

// TestStoreSaveSyncDurability explicitly verifies the production file.Sync +
// dir.Sync path even while the rest of the unit suite skips APFS fsync storms.
func TestStoreSaveSyncDurability(t *testing.T) {
	t.Parallel()
	s := NewStore(t.TempDir())
	s.forceSync = true
	item, err := s.Create(Draft{
		Title:   "Durable sync item",
		Node:    protocol.NodeID{1},
		Project: protocol.ProjectID{2},
		Target:  "main",
	})
	if err != nil {
		t.Fatalf("Create with forceSync: %v", err)
	}
	items, err := s.List()
	if err != nil || len(items) != 1 || items[0].ID != item.ID {
		t.Fatalf("List after forceSync = (%+v, %v)", items, err)
	}
}
