package assistant

import (
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestStoreSubscriptionsAreSharedAndReleasedByProfile(t *testing.T) {
	profile := t.TempDir()
	reader, writer := NewStore(profile), NewStore(profile+string(filepath.Separator)+".")
	other := NewStore(t.TempDir())
	var notified, otherNotified atomic.Int32
	unsubscribe := reader.Subscribe(func() { notified.Add(1) })
	t.Cleanup(unsubscribe)
	t.Cleanup(other.Subscribe(func() { otherNotified.Add(1) }))
	item, err := writer.Create(Draft{Title: "Shared"})
	if err != nil {
		t.Fatal(err)
	}
	if count := notified.Load(); count != 1 || otherNotified.Load() != 0 {
		t.Fatalf("notifications after shared write = %d; other profile = %d", count, otherNotified.Load())
	}
	if _, err := writer.Move(item.ID, item.Revision, item.Status); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Move(item.ID, item.Revision, InProgress); err == nil {
		t.Fatal("moved an ownerless task")
	}
	assertItems(t, reader, item)
	if count := notified.Load(); count != 1 {
		t.Fatalf("notified after no-op, rejected write or read: %d", count)
	}
	unsubscribe()
	unsubscribe()
	if _, err := writer.Create(Draft{Title: "After close"}); err != nil {
		t.Fatal(err)
	}
	if count := notified.Load(); count != 1 {
		t.Fatalf("notified after unsubscribe: %d", count)
	}
	if _, err := other.Create(Draft{Title: "Isolated"}); err != nil {
		t.Fatal(err)
	}
	if otherNotified.Load() != 1 || notified.Load() != 1 {
		t.Fatalf("notifications after isolated write = %d; original profile = %d", otherNotified.Load(), notified.Load())
	}
}

func TestStoreDoesNotNotifyOnFailedSave(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "missing"))
	var notified atomic.Bool
	t.Cleanup(store.Subscribe(func() { notified.Store(true) }))
	if _, err := store.Create(Draft{Title: "Cannot save"}); err == nil {
		t.Fatal("saved to a missing profile directory")
	}
	if notified.Load() {
		t.Fatal("notified after a failed save")
	}
}
