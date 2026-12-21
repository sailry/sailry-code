package desktop

import (
	"fmt"
	"slices"
	"testing"
	"time"

	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func BenchmarkSidebarTaskBadges(b *testing.B) {
	board := newBoardView()
	contacts := make([]bot.ContactView, 64)
	for i := range contacts {
		contacts[i] = bot.ContactView{Node: protocol.NodeID{1}, Key: fmt.Sprintf("role:%d", i)}
	}
	for i := range 256 {
		ct := contacts[i%len(contacts)]
		it := service.Item{ID: uint64(i + 1), Node: ct.Node, Owner: ct.Key, Status: service.InProgress}
		if i%5 == 0 {
			it.NeedsInput = "Confirm"
		}
		board.state.Items = append(board.state.Items, it)
	}
	for _, refresh := range []bool{false, true} {
		name := "steady"
		if refresh {
			name = "updated"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if refresh {
					board.applyUpdatedItem(board.binding, board.state.Items[0])
				}
				for _, ct := range contacts {
					board.decorateSidebarItem(nil, ct)
				}
			}
		})
	}
}

func TestContactTaskRowsRefreshAndOrder(t *testing.T) {
	board := newBoardView()
	const key = "role:demo"
	node := protocol.NodeID{1}
	item := func(id uint64) service.Item {
		return service.Item{ID: id, Node: node, Owner: key, Status: service.InProgress}
	}
	for i := uint64(1); i <= 10; i++ {
		it := item(i)
		switch i {
		case 1:
			it.NeedsInput = "Confirm"
		case 2:
			it.Status = service.Failed
		case 3, 4:
			if i == 3 {
				it.UpdatedAt = 20
			}
		default:
			it.Status = service.Done
		}
		board.state.Items = append(board.state.Items, it)
	}
	board.state.Inbox = []service.InboxItem{{Kind: service.InboxBlocked, State: service.InboxOpen, Item: 1}}
	badge := board.decorateSidebarItem(nil, bot.ContactView{Node: node, Key: key})
	if badge.WaitingCount != 1 || !badge.Running || !badge.Failed || board.contacts.groups[key].rows.all != nil {
		t.Fatalf("unexpected badge or eager card copies: %+v", badge)
	}
	rows := board.contactTasks(key)
	var ids []uint64
	for _, it := range rows.all {
		ids = append(ids, it.ID)
	}
	if !slices.Equal(ids, []uint64{1, 2, 3, 4, 10, 9, 8, 7, 6}) || len(rows.done) != 5 {
		t.Fatalf("task order: %v", ids)
	}
	updated := item(2)
	updated.SourceGroup = "team:new"
	board.applyUpdatedItem(board.binding, updated)
	board.applyUpdatedItem(board.binding, item(11))
	current := board.contactTasks(key)
	if len(current.abnormal) != 0 || len(current.running) != 3 || len(board.contactTasks("team:new").running) != 1 || rows.abnormal[0].Status != service.Failed {
		t.Fatal("local updates did not replace the cached groups or changed the previous rows")
	}
}

func TestContactCountsSwitchNodes(t *testing.T) {
	board := newBoardView()
	const key = "role:demo"
	first, second := protocol.NodeID{1}, protocol.NodeID{2}
	for i, node := range []protocol.NodeID{first, second, second} {
		board.state.Items = append(board.state.Items, service.Item{ID: uint64(i + 1), Owner: key, Node: node, Status: service.InProgress, NeedsInput: "Confirm"})
	}
	for _, tc := range []struct {
		node protocol.NodeID
		want int
	}{{first, 1}, {second, 2}, {first, 1}} {
		if waiting, _, _ := board.contactCounts(tc.node, key); waiting != tc.want {
			t.Fatalf("got %d waiting, want %d", waiting, tc.want)
		}
	}
}

func TestContactTasksRefreshOnBoardReplacement(t *testing.T) {
	store := service.NewStore(t.TempDir())
	const key = "role:demo"
	item, err := store.Create(service.Draft{Title: "Review", Owner: key})
	if err != nil {
		t.Fatal(err)
	}
	board := newTestBoardView(store)
	board.pollInterval = time.Hour
	before := board.contactTasks(key)
	if len(before.all) != 1 {
		t.Fatal("missing initial item")
	}
	board.forceReload()
	if after := board.contactTasks(key); &after.all[0] != &before.all[0] {
		t.Fatal("unchanged response rebuilt the index")
	}
	if _, err := store.Edit(item.ID, item.Revision, service.Draft{Title: "Revised", Owner: "role:next"}); err != nil {
		t.Fatal(err)
	}
	board.forceReload()
	if len(board.contactTasks(key).all) != 0 || len(board.contactTasks("role:next").all) != 1 {
		t.Fatal("board refresh retained old ownership")
	}
}
