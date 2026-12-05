package tasks

import (
	"fmt"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func BenchmarkStoreItemRead(b *testing.B) {
	store := NewStore(b.TempDir())
	nodeID := protocol.NodeID{1}
	var lastID uint64
	for i := 0; i < 200; i++ {
		item, err := store.Create(Draft{
			Node:        nodeID,
			Title:       fmt.Sprintf("Task %d", i),
			Description: "Benchmark payload with realistic task metadata and description text.",
		})
		if err != nil {
			b.Fatal(err)
		}
		lastID = item.ID
	}
	// Warm the cache once.
	if _, ok, err := store.Item(lastID); err != nil || !ok {
		b.Fatalf("warm Item(%d): ok=%v err=%v", lastID, ok, err)
	}

	b.Run("ZeroCopyReadOnly", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, ok, err := store.Item(lastID); err != nil || !ok {
				b.Fatalf("Item failed: ok=%v err=%v", ok, err)
			}
		}
	})

	b.Run("LegacyFullCloneLoad", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			store.lock()
			data, err := store.load()
			store.unlock()
			if err != nil || len(data.Items) != 200 {
				b.Fatalf("load failed: len=%d err=%v", len(data.Items), err)
			}
		}
	})
}
