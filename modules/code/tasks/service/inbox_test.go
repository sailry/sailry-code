package tasks

import (
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestInboxUpsertDedupAndResolution(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	var notifications atomic.Int32
	t.Cleanup(store.Subscribe(func() { notifications.Add(1) }))

	p1 := protocol.ProjectID{1}
	p2 := protocol.ProjectID{2}
	s1 := protocol.SessionID{10}
	s2 := protocol.SessionID{11}

	// Create keyed open item.
	first, created, err := store.UpsertInboxItem(InboxItem{
		Key:       "decision:release-target",
		Kind:      InboxDecision,
		Project:   p1,
		Session:   s1,
		Title:     "Choose release target",
		Body:      "Should we ship v1.2 today?",
		Options:   []string{"Ship now", "Wait for QA"},
		CreatedAt: 1000,
	})
	if err != nil || !created || first.ID != 1 || first.State != InboxOpen {
		t.Fatalf("first upsert = %+v created=%v err=%v", first, created, err)
	}

	// Same key while open updates in place.
	updated, created, err := store.UpsertInboxItem(InboxItem{
		Key:       "decision:release-target",
		Kind:      InboxDecision,
		Project:   p1,
		Session:   s1,
		Title:     "Choose release target (updated)",
		Body:      "All smoke tests passed.",
		Options:   []string{"Ship now", "Hold"},
		CreatedAt: 1100,
	})
	if err != nil || created || updated.ID != first.ID || updated.Title != "Choose release target (updated)" ||
		!slices.Equal(updated.Options, []string{"Ship now", "Hold"}) {
		t.Fatalf("in-place upsert = %+v created=%v err=%v", updated, created, err)
	}

	// Identical upsert is a no-op (no subscriber notification).
	beforeNoop := notifications.Load()
	same, created, err := store.UpsertInboxItem(InboxItem{
		Key:     "decision:release-target",
		Kind:    InboxDecision,
		Project: p1,
		Session: s1,
		Title:   "Choose release target (updated)",
		Body:    "All smoke tests passed.",
		Options: []string{"Ship now", "Hold"},
	})
	if err != nil || created || same.ID != first.ID || notifications.Load() != beforeNoop {
		t.Fatalf("noop upsert = %+v created=%v notifs=%d->%d err=%v", same, created, beforeNoop, notifications.Load(), err)
	}

	// Resolve via ResolveInboxItem and verify same exact key is NOT silently reopened.
	resolved, err := store.ResolveInboxItem(first.ID, InboxResolved)
	if err != nil || resolved.State != InboxResolved || resolved.ResolvedAt < first.CreatedAt {
		t.Fatalf("resolved = %+v, %v", resolved, err)
	}
	reupserted, created, err := store.UpsertInboxItem(InboxItem{
		Key:     "decision:release-target",
		Kind:    InboxDecision,
		Project: p1,
		Title:   "Should not reopen",
	})
	if err != nil || created || reupserted.ID != first.ID || reupserted.State != InboxResolved {
		t.Fatalf("closed key was reopened: %+v created=%v err=%v", reupserted, created, err)
	}

	// ResolveInboxByKey closes open item with matching service-owned key.
	keyed, _, err := store.UpsertInboxItem(InboxItem{
		Key: "blocked:ci", Kind: InboxBlocked, Project: p1, Session: s1, Title: "CI blocked", CreatedAt: 2000,
	})
	if err != nil {
		t.Fatal(err)
	}
	closedByKey, err := store.ResolveInboxByKey(keyed.Key, InboxDismissed)
	if err != nil || len(closedByKey) != 1 || closedByKey[0].ID != keyed.ID || closedByKey[0].State != InboxDismissed {
		t.Fatalf("ResolveInboxByKey = %+v, %v", closedByKey, err)
	}
	if again, err := store.ResolveInboxByKey(keyed.Key, InboxDismissed); err != nil || len(again) != 0 {
		t.Fatalf("second ResolveInboxByKey = %+v, %v", again, err)
	}

	// ResolveSessionInbox defaults to decision + blocked and leaves brief/review & other sessions open.
	d1, _, err := store.UpsertInboxItem(InboxItem{Kind: InboxDecision, Project: p1, Session: s1, Title: "Need approval", CreatedAt: 3000})
	if err != nil {
		t.Fatal(err)
	}
	b1, _, err := store.UpsertInboxItem(InboxItem{Kind: InboxBlocked, Project: p1, Session: s1, Title: "Need creds", CreatedAt: 3100})
	if err != nil {
		t.Fatal(err)
	}
	br1, _, err := store.UpsertInboxItem(InboxItem{Kind: InboxBrief, Project: p1, Session: s1, Title: "Brief stays open", CreatedAt: 3200})
	if err != nil {
		t.Fatal(err)
	}
	otherSess, _, err := store.UpsertInboxItem(InboxItem{Kind: InboxDecision, Project: p2, Session: s2, Title: "Other session", CreatedAt: 3300})
	if err != nil {
		t.Fatal(err)
	}

	sessResolved, err := store.ResolveSessionInbox(s1)
	if err != nil || len(sessResolved) != 2 {
		t.Fatalf("ResolveSessionInbox = %+v, %v", sessResolved, err)
	}
	if sessResolved[0].ID != d1.ID || sessResolved[1].ID != b1.ID {
		t.Fatalf("unexpected resolved IDs = %+v", sessResolved)
	}

	// Verify ListInbox ordering (open first, newest first) and project filter.
	reloaded := NewStore(profile)
	openAll, err := reloaded.ListInbox(protocol.ProjectID{}, false)
	if err != nil || len(openAll) != 2 || openAll[0].ID != otherSess.ID || openAll[1].ID != br1.ID {
		t.Fatalf("openAll = %+v, %v", openAll, err)
	}
	openP1, err := reloaded.ListInbox(p1, false)
	if err != nil || len(openP1) != 1 || openP1[0].ID != br1.ID {
		t.Fatalf("openP1 = %+v, %v", openP1, err)
	}
	allP1, err := reloaded.ListInbox(p1, true)
	if err != nil || len(allP1) != 5 || allP1[0].State != InboxOpen || allP1[0].ID != br1.ID {
		t.Fatalf("allP1 = %+v, %v", allP1, err)
	}

	// Validation rejections.
	if _, err := store.ResolveInboxItem(br1.ID, InboxOpen); err == nil {
		t.Fatal("accepted non-closed state in ResolveInboxItem")
	}
	if _, _, err := store.UpsertInboxItem(InboxItem{Kind: InboxKind("bad"), Title: "x"}); err == nil {
		t.Fatal("accepted invalid inbox kind")
	}
	if _, _, err := store.UpsertInboxItem(InboxItem{Kind: InboxDecision, Title: strings.Repeat("t", maxInboxTitleBytes+1)}); err == nil {
		t.Fatal("accepted oversized inbox title")
	}
	if _, _, err := store.UpsertInboxItem(InboxItem{Kind: InboxDecision, Title: "ok", Body: strings.Repeat("b", maxInboxBodyBytes+1)}); err == nil {
		t.Fatal("accepted oversized inbox body")
	}
	if _, _, err := store.UpsertInboxItem(InboxItem{Kind: InboxDecision, Title: "ok", Options: []string{"1", "2", "3", "4", "5", "6", "7"}}); err == nil {
		t.Fatal("accepted more than 6 inbox options")
	}
}

func TestInboxPrunesClosedAt1000NeverPrunesOpen(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	p := protocol.ProjectID{1}

	// Seed 5 open items + 1005 closed items directly in one save, then trigger prune via ResolveInboxItem.
	data := storeData{Version: storeVersion, Items: []Item{}, NextInboxID: 1}
	for i := 0; i < 5; i++ {
		id, _ := data.allocInboxID()
		data.Inbox = append(data.Inbox, InboxItem{
			ID: id, Kind: InboxDecision, Project: p, Title: fmt.Sprintf("Open %d", i+1), State: InboxOpen, CreatedAt: int64(10 + i),
		})
	}
	for i := 0; i < 1004; i++ {
		id, _ := data.allocInboxID()
		data.Inbox = append(data.Inbox, InboxItem{
			ID: id, Kind: InboxBrief, Project: p, Title: fmt.Sprintf("Closed %d", i+1),
			State: InboxResolved, CreatedAt: int64(100 + i), ResolvedAt: int64(200 + i),
		})
	}
	lastID, _ := data.allocInboxID()
	data.Inbox = append(data.Inbox, InboxItem{
		ID: lastID, Kind: InboxBrief, Project: p, Title: "Closed 1005",
		State: InboxOpen, CreatedAt: 5000,
	})
	if err := store.save(data); err != nil {
		t.Fatal(err)
	}

	if _, err := store.ResolveInboxItem(lastID, InboxResolved); err != nil {
		t.Fatal(err)
	}

	reloaded := NewStore(profile)
	openItems, err := reloaded.ListInbox(p, false)
	if err != nil || len(openItems) != 5 {
		t.Fatalf("open items after prune = %d (err=%v); want 5", len(openItems), err)
	}
	allItems, err := reloaded.ListInbox(p, true)
	if err != nil || len(allItems) != 5+maxClosedInboxItems {
		t.Fatalf("total items after prune = %d (err=%v); want %d", len(allItems), err, 5+maxClosedInboxItems)
	}

	// Next created item receives a strictly monotonic ID > lastID.
	next, created, err := reloaded.UpsertInboxItem(InboxItem{Kind: InboxDecision, Project: p, Title: "After prune"})
	if err != nil || !created || next.ID != lastID+1 {
		t.Fatalf("post-prune item = %+v created=%v err=%v; want ID %d", next, created, err, lastID+1)
	}
}

func TestAutomaticTaskReviewInboxHooks(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	project := protocol.ProjectID{2}
	session := protocol.SessionID{3}
	child := protocol.SessionID{4}
	role := protocol.RoleReference{ID: [16]byte{5}, Revision: 1}

	// 1. Manual Deliver -> creates review:<id>:<rev>, Return -> resolves it, Deliver again -> creates fresh review, Accept -> resolves it.
	item, err := store.Create(Draft{Node: node, Project: project, Session: session, Title: "Manual task", Owner: "self"})
	if err != nil {
		t.Fatal(err)
	}
	item, err = store.Move(item.ID, item.Revision, InProgress)
	if err != nil {
		t.Fatal(err)
	}
	item, err = store.Deliver(item.ID, item.Revision, "First manual delivery")
	if err != nil {
		t.Fatal(err)
	}
	open, err := store.ListInbox(project, false)
	wantKey1 := ReviewInboxKey(project, item.ID, item.DeliveryVersion)
	if err != nil || len(open) != 1 || open[0].Kind != InboxReview || open[0].Key != wantKey1 ||
		open[0].Item != item.ID || open[0].Session != session || open[0].Body != "First manual delivery" {
		t.Fatalf("after Deliver open inbox = %+v, %v", open, err)
	}
	// Editing title on an InReview card preserves the DeliveryVersion-scoped review key.
	item, _, err = store.EditWithDelta(item.ID, item.Revision, Draft{
		Node: node, Project: project, Title: "Edited review title", Owner: "self",
	})
	if err != nil {
		t.Fatal(err)
	}
	open, err = store.ListInbox(project, false)
	if err != nil || len(open) != 1 || open[0].Key != wantKey1 || open[0].Title != "Edited review title" {
		t.Fatalf("after EditWithDelta open inbox = %+v, %v", open, err)
	}

	item, err = store.Return(item.ID, item.Revision, "Needs tests")
	if err != nil {
		t.Fatal(err)
	}
	if open, err := store.ListInbox(project, false); err != nil || len(open) != 0 {
		t.Fatalf("after Return open inbox = %+v, %v; want empty", open, err)
	}

	item, err = store.Deliver(item.ID, item.Revision, "Second manual delivery")
	if err != nil {
		t.Fatal(err)
	}
	open, err = store.ListInbox(project, false)
	wantKey2 := ReviewInboxKey(project, item.ID, item.DeliveryVersion)
	if err != nil || len(open) != 1 || open[0].Key != wantKey2 || open[0].Body != "Second manual delivery" {
		t.Fatalf("after second Deliver open inbox = %+v, %v", open, err)
	}

	item, err = store.Accept(item.ID, item.Revision, "LGTM")
	if err != nil {
		t.Fatal(err)
	}
	if open, err := store.ListInbox(project, false); err != nil || len(open) != 0 {
		t.Fatalf("after Accept open inbox = %+v, %v; want empty", open, err)
	}

	// 2. Manual Move into InReview -> creates review; Move out of InReview -> resolves it.
	item2, err := store.Create(Draft{Node: node, Project: project, Title: "Move review task", Owner: "self"})
	if err != nil {
		t.Fatal(err)
	}
	item2, err = store.Move(item2.ID, item2.Revision, InReview)
	if err != nil {
		t.Fatal(err)
	}
	open, err = store.ListInbox(project, false)
	if err != nil || len(open) != 1 || open[0].Item != item2.ID || open[0].Key != ReviewInboxKey(project, item2.ID, item2.Revision) {
		t.Fatalf("after Move(InReview) open inbox = %+v, %v", open, err)
	}
	item2, err = store.Move(item2.ID, item2.Revision, Todo)
	if err != nil {
		t.Fatal(err)
	}
	if open, err := store.ListInbox(project, false); err != nil || len(open) != 0 {
		t.Fatalf("after Move(Todo) open inbox = %+v, %v; want empty", open, err)
	}

	// 3. ImportNodeWorkDetailed with delivery and late delivery after manual Done.
	workID := protocol.RequestID{6}
	turn1 := protocol.TurnID{7}
	work := protocol.ProjectTaskWork{
		ID: workID, Project: project, Worktree: protocol.WorktreeID{8}, Role: &role,
		Session: &child, Turn: &turn1, Title: "Node task", Message: "Build feature",
		State: protocol.ProjectTaskWorkSubmitted, Detail: "Node delivery v1",
		Revision: 2, CreatedAt: 100, UpdatedAt: 200,
	}
	_, after, effect, err := store.ImportNodeWorkDetailed(node, work)
	if err != nil || !effect.AppliedDelivery || after.PreReviewStatus != PreReviewPending || len(effect.InboxDelta.OpenedReviews) != 0 {
		t.Fatalf("ImportNodeWorkDetailed = %+v effect=%+v err=%v", after, effect, err)
	}
	if open, err = store.ListInbox(project, false); err != nil || len(open) != 0 {
		t.Fatalf("expected no premature InboxReview while PreReviewPending, got %+v, %v", open, err)
	}
	after, preDelta, err := store.CompletePreReviewWithAskDelta(after.ID, after.Revision, "Node delivery v1", "Please review before merge")
	if err != nil || len(preDelta.OpenedReviews) != 1 {
		t.Fatalf("CompletePreReviewWithAskDelta = %+v delta=%+v err=%v", after, preDelta, err)
	}
	open, err = store.ListInbox(project, false)
	wantNodeKey := ReviewInboxKey(project, after.ID, after.DeliveryVersion)
	if err != nil || len(open) != 1 || open[0].Key != wantNodeKey || open[0].Session != child || open[0].Body != "Node delivery v1" {
		t.Fatalf("after pre-review completion open inbox = %+v, %v", open, err)
	}

	// Manual move to Done resolves the initial review item, then late delivery opens a new review item.
	doneItem, err := store.Move(after.ID, after.Revision, Done)
	if err != nil {
		t.Fatal(err)
	}
	if open, err := store.ListInbox(project, false); err != nil || len(open) != 0 {
		t.Fatalf("after Move(Done) open inbox = %+v, %v", open, err)
	}
	turn2 := protocol.TurnID{9}
	work.Revision = 3
	work.Detail = "Late formal delivery"
	work.ReportTurn = &turn2
	work.ReportTurnStartedAt = doneItem.UpdatedAt + 10
	work.UpdatedAt = doneItem.UpdatedAt + 20
	_, afterLate, lateEff, err := store.ImportNodeWorkDetailed(node, work)
	if err != nil || !lateEff.AppliedLateDelivery {
		t.Fatalf("late delivery = %+v eff=%+v err=%v", afterLate, lateEff, err)
	}
	open, err = store.ListInbox(project, false)
	wantLateKey := ReviewInboxKey(project, afterLate.ID, afterLate.DeliveryVersion)
	if err != nil || wantLateKey == wantNodeKey || len(open) != 1 || open[0].Key != wantLateKey || open[0].Body != "Late formal delivery" {
		t.Fatalf("after late delivery open inbox = %+v, %v", open, err)
	}
	if _, err := store.Accept(afterLate.ID, afterLate.Revision, "Accepted late"); err != nil {
		t.Fatal(err)
	}
	if open, err := store.ListInbox(project, false); err != nil || len(open) != 0 {
		t.Fatalf("after accepting late delivery open inbox = %+v, %v", open, err)
	}

	// Replaying either submission at a higher transport revision must not
	// allocate a fresh review key or resurrect either closed inbox entry.
	for _, replay := range []struct {
		detail  string
		turn    *protocol.TurnID
		started int64
	}{
		{"Late formal delivery", &turn2, work.ReportTurnStartedAt},
		{"Node delivery v1", nil, 0}, // original legacy receipt without ReportTurn
	} {
		work.Revision++
		work.Detail, work.ReportTurn, work.ReportTurnStartedAt = replay.detail, replay.turn, replay.started
		_, got, eff, err := store.ImportNodeWorkDetailed(node, work)
		if err != nil || eff.AppliedLateDelivery || len(eff.InboxDelta.OpenedReviews) != 0 || got.PendingDelivery != "" || got.Delivery != doneItem.Delivery || got.DeliveryVersion != afterLate.DeliveryVersion {
			t.Fatalf("replay changed late review: %+v, %+v, %v", got, eff, err)
		}
	}

	// 4. Verify review:1:* resolution never resolves review:10:* (prefix collision safety).
	for i := 0; i < 8; i++ {
		if _, err := store.Create(Draft{Node: node, Project: project, Title: fmt.Sprintf("Filler %d", i), Owner: "self"}); err != nil {
			t.Fatal(err)
		}
	}
	item10, ok, err := store.Item(10)
	if err != nil || !ok {
		t.Fatalf("expected item 10: ok=%v err=%v", ok, err)
	}
	item10, err = store.Move(item10.ID, item10.Revision, InReview)
	if err != nil {
		t.Fatal(err)
	}
	// Trigger review resolution on item 1 via SyncTaskReviewInbox (item 1 is Done).
	item1, _, _ := store.Item(1)
	if err := store.SyncTaskReviewInbox(item1); err != nil {
		t.Fatal(err)
	}
	open, err = store.ListInbox(project, false)
	if err != nil || len(open) != 1 || open[0].Item != 10 {
		t.Fatalf("item 10 review affected by item 1 sync: %+v, %v", open, err)
	}
}
