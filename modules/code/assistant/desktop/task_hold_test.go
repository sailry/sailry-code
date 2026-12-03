package desktop

import (
	"testing"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// A task in review whose Group still pre-reviews it is not the owner's turn,
// unless an open approval of its run holds it up.
func TestTaskHoldAndPrereview(t *testing.T) {
	item := service.Item{ID: 9, Status: service.InReview, SourceGroup: "team:dev", PreReviewStatus: service.PreReviewPending}
	if !prereviewing(item) || item.NeedsOwnerAction() {
		t.Fatal("a pending pre-review should be the Group's turn, not the owner's")
	}
	session := protocol.SessionID{9}
	p := &workbench{inbox: []service.InboxItem{
		{ID: 1, Kind: service.InboxApproval, Item: 9, Session: session, State: service.InboxResolved, Title: "Old", CreatedAt: 3},
		{ID: 2, Kind: service.InboxApproval, Item: 9, Session: session, State: service.InboxOpen, Title: "Allow git", CreatedAt: 2},
		{ID: 3, Kind: service.InboxReview, Item: 9, State: service.InboxOpen, CreatedAt: 4},
		{ID: 4, Kind: service.InboxApproval, Item: 8, State: service.InboxOpen, CreatedAt: 5},
	}}
	hold, ok := p.itemOpenInbox(item)
	if !ok || hold.ID != 2 {
		t.Fatalf("hold = %+v, %v; want the open approval", hold, ok)
	}
	item.Status = service.Done
	if _, ok := p.itemOpenInbox(item); ok {
		t.Fatal("a finished task is held by nothing")
	}
}
