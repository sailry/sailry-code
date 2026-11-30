package assistant

import (
	"testing"
	"time"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestMoveTaskToCancelledClearsActiveStateAndDigest(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	project := protocol.ProjectID{10}
	item, err := store.Create(Draft{Node: node, Project: project, Title: "Drop unused task"})
	if err != nil {
		t.Fatal(err)
	}
	moved, err := store.Move(item.ID, item.Revision, Cancelled)
	if err != nil {
		t.Fatalf("Move to Cancelled failed: %v", err)
	}
	if moved.Status != Cancelled || moved.NeedsInput != "" || moved.PendingDelivery != "" {
		t.Fatalf("unexpected cancelled item state: %+v", moved)
	}
	digest, err := store.BuildProjectDigest(node, project, 0, 0, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if digest.Counts.Todo != 0 || digest.Counts.InProgress != 0 || digest.Counts.InReview != 0 || digest.Counts.Done != 0 || len(digest.NeedsInput) != 0 {
		t.Fatalf("cancelled task leaked into project digest: %+v", digest)
	}
}
