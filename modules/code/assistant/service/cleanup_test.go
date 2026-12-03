package assistant

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestDeleteFinishedTaskRetainsHistoryAndRejectsLateReplay(t *testing.T) {
	for _, target := range []int{1, 2} {
		t.Run([]string{"first", "middle", "last"}[target], func(t *testing.T) {
			s := NewStore(t.TempDir())
			node := protocol.NodeID{1}
			var works []protocol.ProjectTaskWork
			var cards []Item
			for i := range 3 {
				work := nodeTaskFixture()
				work.ID = protocol.RequestID{byte(i + 10)}
				work.Session = new(protocol.SessionID{byte(i + 20)})
				_, card, _, err := s.ImportNodeWorkDetailed(node, work)
				if err != nil {
					t.Fatal(err)
				}
				works = append(works, work)
				cards = append(cards, card)
			}
			card, err := s.Move(cards[target].ID, cards[target].Revision, Cancelled)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.DeleteFinishedItems([]uint64{card.ID}); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(s.path)
			if err != nil {
				t.Fatal(err)
			}
			profile := t.TempDir()
			if err := os.WriteFile(filepath.Join(profile, storeFilename), raw, 0600); err != nil {
				t.Fatal(err)
			}
			cold := NewStore(profile)
			late := works[target]
			late.Revision++
			if err := cold.ImportNodeWork(node, []protocol.ProjectTaskWork{late}); err != nil {
				t.Fatal(err)
			}
			if err := cold.ImportAssignments([]Assignment{{Node: node, Project: late.Project, Session: protocol.SessionID{33}, Child: *late.Session, Title: "Late assignment", CreatedAt: 200}}); err != nil {
				t.Fatal(err)
			}
			for i, it := range cards {
				got, found, err := cold.Item(it.ID)
				if err != nil || found != (i != target) || found && got != it {
					t.Fatalf("after deleting #%d, lookup of #%d = %+v, %t, %v", card.ID, it.ID, got, found, err)
				}
			}
			newCard, err := cold.Create(Draft{Title: "next", Node: node})
			if err != nil || newCard.ID != cards[2].ID+1 {
				t.Fatalf("next task = %d, %v", newCard.ID, err)
			}
		})
	}
}

// Cancelling closes what a task waited on; cleanup removes finished tasks
// with their inbox entries and keeps anything still under way.
func TestCancelAndCleanupFinishedWork(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	running, err := store.Create(Draft{Title: "Running", Node: node})
	if err != nil {
		t.Fatal(err)
	}
	finished, err := store.Create(Draft{Title: "Finished", Node: node})
	if err != nil {
		t.Fatal(err)
	}
	if finished, err = store.Move(finished.ID, finished.Revision, Cancelled); err != nil {
		t.Fatal(err)
	}
	for _, draft := range []InboxItem{
		{Kind: InboxApproval, Item: running.ID, Title: "Allow git", Key: "a"},
		{Kind: InboxDecision, Item: running.ID, Title: "Pick one", Key: "b"},
		{Kind: InboxApproval, Item: finished.ID, Title: "Old", Key: "c"},
	} {
		if _, _, err := store.UpsertInboxItem(draft); err != nil {
			t.Fatal(err)
		}
	}

	closed, err := store.DismissOpenInboxForItem(running.ID)
	if err != nil || len(closed) != 2 {
		t.Fatalf("dismissed = %v, %v; want the running task's two open items", closed, err)
	}
	if again, err := store.DismissOpenInboxForItem(running.ID); err != nil || len(again) != 0 {
		t.Fatalf("second dismiss = %v, %v; want nothing", again, err)
	}

	removed, inbox, err := store.DeleteFinishedItems([]uint64{running.ID, finished.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || removed[0].ID != finished.ID || len(inbox) != 1 || inbox[0].Item != finished.ID {
		t.Fatalf("removed = %v, inbox = %v; want only the finished task and its approval", removed, inbox)
	}
	if _, found, _ := store.Item(running.ID); !found {
		t.Fatal("a task under way was deleted")
	}
	if _, found, _ := store.Item(finished.ID); found {
		t.Fatal("the finished task survived its deletion")
	}
}

func TestDeleteReportsBefore(t *testing.T) {
	store := NewStore(t.TempDir())
	store.lock()
	data, err := store.load()
	if err == nil {
		data.Reports = []Report{{ID: 1, At: 100}, {ID: 2, At: 300}}
		err = store.save(data)
	}
	store.unlock()
	if err != nil {
		t.Fatal(err)
	}
	if n, err := store.DeleteReportsBefore(200); err != nil || n != 1 {
		t.Fatalf("deleted = %d, %v; want 1", n, err)
	}
	reports, err := store.ListReports(protocol.ProjectID{}, 0)
	if err != nil || len(reports) != 1 || reports[0].ID != 2 {
		t.Fatalf("reports = %v, %v; want only the recent one", reports, err)
	}
}

func TestBulkRecordCleanupKeepsReopenedApproval(t *testing.T) {
	store := NewStore(t.TempDir())
	item, _, err := store.UpsertInboxItem(InboxItem{Kind: InboxApproval, Title: "Allow checkout", Key: "checkout"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ResolveInboxItem(item.ID, InboxResolved); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.ReopenInboxItem(item.ID); err != nil {
		t.Fatal(err)
	}
	if removed, err := store.DeleteInboxItems([]uint64{item.ID}, true); err != nil || len(removed) != 0 {
		t.Fatalf("bulk cleanup removed reopened approval: %v, %v", removed, err)
	}
	if removed, err := store.DeleteInboxItems([]uint64{item.ID}, false); err != nil || len(removed) != 1 {
		t.Fatalf("explicit deletion of the same record returned %v, %v", removed, err)
	}
}
