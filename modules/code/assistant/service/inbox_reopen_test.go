package assistant

import (
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// A decision resolved for an answer that was then not sent goes back to the
// inbox, unless an open item already holds its key.
func TestReopenInboxItemAfterUnsentAnswer(t *testing.T) {
	store := NewStore(t.TempDir())
	proj := protocol.ProjectID{0x7e, 1}
	session := protocol.SessionID{0x7e}
	item, _, _, err := store.UpsertEscalation(InboxItem{
		Key: "focus", Kind: InboxDecision, Project: proj, Session: session,
		Title: "Which focus order?", Options: []string{"A", "B"}, CreatedAt: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ResolveInboxItem(item.ID, InboxResolved); err != nil {
		t.Fatal(err)
	}
	reopened, changed, err := store.ReopenInboxItem(item.ID)
	if err != nil || !changed || reopened.State != InboxOpen || reopened.ResolvedAt != 0 {
		t.Fatalf("reopen = (%+v, %v, %v), want open", reopened, changed, err)
	}
	if _, changed, err := store.ReopenInboxItem(item.ID); err != nil || changed {
		t.Fatalf("reopening an open item changed=%v err=%v", changed, err)
	}

	// The lead raises the same escalation again while the first is closed:
	// the new open item keeps the key, and the old one stays closed.
	if _, err := store.ResolveInboxItem(item.ID, InboxResolved); err != nil {
		t.Fatal(err)
	}
	again, created, _, err := store.UpsertEscalation(InboxItem{
		Key: "focus", Kind: InboxDecision, Project: proj, Session: session,
		Title: "Which focus order?", Options: []string{"A", "B"}, CreatedAt: 2000,
	})
	if err != nil || !created || again.ID == item.ID {
		t.Fatalf("re-escalation = (%+v, %v, %v), want a new item", again, created, err)
	}
	if kept, changed, err := store.ReopenInboxItem(item.ID); err != nil || changed || kept.State == InboxOpen {
		t.Fatalf("reopen beside an open duplicate = (%+v, %v, %v), want it closed", kept, changed, err)
	}
}
