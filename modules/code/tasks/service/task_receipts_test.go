package tasks

import (
	"errors"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestScopedBatchAtomicSynthesis(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	a := BatchScope{"team:a", protocol.ProjectID{1}}
	add := func(scope BatchScope, legacy bool) Item {
		t.Helper()
		d := Draft{Title: "Inspect", Project: scope.Project, Owner: "self", SourceGroup: scope.Group}
		if legacy {
			d.Owner, d.SourceGroup = scope.Group, ""
		}
		it, e := store.Create(d)
		if e != nil {
			t.Fatal(e)
		}
		it, e = store.AttachOrchestration(it.ID, "shared", BatchGoalReview, "")
		if e != nil {
			t.Fatal(e)
		}
		it, e = store.StartTurnReview(it.ID, it.Revision, "checked")
		if e != nil {
			t.Fatal(e)
		}
		return it
	}
	for range MaxBatchItems {
		add(a, true)
	}
	foreign := add(BatchScope{"team:b", a.Project}, false)
	other := add(BatchScope{a.Group, protocol.ProjectID{2}}, false)
	if _, e := store.ListBatchItems("shared"); e == nil {
		t.Fatal("ambiguous legacy batch escaped its scope")
	}
	extra, e := store.Create(Draft{Title: "extra", Project: a.Project, SourceGroup: a.Group})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.AttachOrchestration(extra.ID, "shared", "", ""); e == nil {
		t.Fatal("overfilled batch")
	}
	items, ready, e := store.BatchReadyForSynthesis("shared", a)
	if e != nil || !ready || len(items) != MaxBatchItems {
		t.Fatalf("ready=%t len=%d err=%v", ready, len(items), e)
	}
	complete := func(view []Item) error {
		_, _, err := NewStore(dir).CompleteScopedBatchSynthesisWithDelta(a, "shared", view, "passed", "done", "", nil)
		return err
	}
	// A lock conflict on the last card must not commit an earlier member.
	_, release, e := store.GuardTask(t.Context(), items[len(items)-1].ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = complete(items); e == nil {
		t.Fatal("ignored task guard")
	}
	release()
	if nodeTaskItem(t, store, items[0].ID) != items[0] {
		t.Fatal("partially committed guarded batch")
	}
	if _, e = store.SetProgress(items[0].ID, items[0].Revision, "new"); e != nil {
		t.Fatal(e)
	}
	if e = complete(items); !errors.Is(e, ErrRevisionConflict) {
		t.Fatalf("stale snapshot: %v", e)
	}
	items, _, e = store.BatchReadyForSynthesis("shared", a)
	if e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- complete(items) }()
	}
	winners := 0
	for range 2 {
		if err := <-done; err == nil {
			winners++
		} else if !errors.Is(err, ErrRevisionConflict) {
			t.Fatal(err)
		}
	}
	if winners != 1 {
		t.Fatalf("concurrent winners=%d", winners)
	}
	if nodeTaskItem(t, store, foreign.ID) != foreign || nodeTaskItem(t, store, other.ID) != other {
		t.Fatal("unrelated batch changed")
	}
}

func TestReworkFirstDeliveryAndPermanentRefusal(t *testing.T) {
	for _, remote := range []bool{false, true} {
		store := NewStore(t.TempDir())
		node, work := protocol.NodeID{1}, nodeTaskFixture()
		work.Turn = new(protocol.TurnID{1})
		if remote {
			work.ExecutionNode = new(protocol.NodeID{2})
		}
		_, it, _, err := store.ImportNodeWorkDetailed(node, work)
		if err != nil {
			t.Fatal(err)
		}
		returned, err := store.Return(it.ID, it.Revision, "finish implementation")
		if err != nil {
			t.Fatal(err)
		}
		if remote {
			for _, v := range []struct {
				id  protocol.RequestID
				rev uint64
			}{{protocol.RequestID{9}, 1}, {work.ID, 2}} {
				if _, err = store.FinishRoutedRework(it.ID, v.id, v.rev, "denied"); err != nil {
					t.Fatal(err)
				}
				if got := nodeTaskItem(t, store, it.ID); got != returned {
					t.Fatal("stale refusal changed task")
				}
			}
			if _, err = store.FinishRoutedRework(it.ID, work.ID, work.Revision, "denied"); err != nil {
				t.Fatal(err)
			}
			failed := nodeTaskItem(t, store, it.ID)
			if failed.Status != Failed || failed.FailureReason != "denied" || failed.RoutedReworkRevision != 0 {
				t.Fatalf("refusal not settled: %+v", failed)
			}
			if _, err = store.FinishRoutedRework(it.ID, work.ID, work.Revision, "again"); err != nil || nodeTaskItem(t, store, it.ID) != failed {
				t.Fatal("duplicate refusal changed task")
			}
			continue
		}
		work.State, work.Detail = protocol.ProjectTaskWorkSubmitted, "first formal delivery"
		work.ReportTurn = work.Turn
		work.ReportTurnStartedAt = returned.UpdatedAt + 1
		work.Revision++
		_, got, effect, err := store.ImportNodeWorkDetailed(node, work)
		if err != nil || effect.AppliedDelivery || got.Delivery != "" {
			t.Fatal("dispatch turn overrode return", err)
		}
		work.ReportTurn = new(protocol.TurnID{3})
		work.Revision++
		_, got, effect, err = store.ImportNodeWorkDetailed(node, work)
		if err != nil || !effect.AppliedDelivery || got.Delivery != work.Detail || got.Status != InReview {
			t.Fatalf("first delivery in new turn: %+v %+v %v", got, effect, err)
		}
		_, got2, effect, err := store.ImportNodeWorkDetailed(node, work)
		if err != nil || effect.Changed || got2 != got {
			t.Fatal("duplicate receipt changed task")
		}
	}
}

func TestLinkedTaskRechecksOwnerAndCompletion(t *testing.T) {
	s := NewStore(t.TempDir())
	mk := func(owner string) Item {
		t.Helper()
		it, e := s.Create(Draft{Title: "Check", Owner: owner, Project: protocol.ProjectID{1}})
		if e != nil {
			t.Fatal(e)
		}
		return it
	}
	old, foreign, follow := mk("role:a"), mk("role:b"), mk("role:a")
	if _, err := s.AttachResolves(follow.ID, []uint64{old.ID, foreign.ID}); err == nil {
		t.Fatal("mixed scope link saved")
	}
	if nodeTaskItem(t, s, follow.ID) != follow {
		t.Fatal("partial link saved")
	}
	linked, err := s.AttachResolves(follow.ID, []uint64{old.ID, old.ID})
	if err != nil || linked.Resolves.Len() != 1 {
		t.Fatal("valid link", err)
	}
	completed, err := s.Move(linked.ID, linked.Revision, Done)
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(c Item, target Item) error {
		_, _, e := s.ResolveLinkedWithDelta(t.Context(), c, target.ID, target.Revision, "Follow-up completed", false)
		return e
	}
	if err = resolve(linked, old); !errors.Is(err, ErrRevisionConflict) {
		t.Fatal("stale source", err)
	}
	old, err = s.Reassign(old.ID, old.Revision, "role:b")
	if err != nil {
		t.Fatal(err)
	}
	if err = resolve(completed, old); !errors.Is(err, ErrRevisionConflict) {
		t.Fatal("owner change", err)
	}
	old, err = s.Reassign(old.ID, old.Revision, "role:a")
	if err != nil {
		t.Fatal(err)
	}
	old, err = s.Move(old.ID, old.Revision, InReview)
	if err != nil {
		t.Fatal(err)
	}
	if err = resolve(completed, old); !errors.Is(err, ErrRevisionConflict) || nodeTaskItem(t, s, old.ID) != old {
		t.Fatal("link bypassed owner review", err)
	}
	old, err = s.Return(old.ID, old.Revision, "back to work")
	if err != nil {
		t.Fatal(err)
	}
	if err = resolve(completed, old); err != nil || nodeTaskItem(t, s, old.ID).Status != Done {
		t.Fatal("eligible target not resolved", err)
	}
}

func TestDismissLateDeliveryRetainsDecision(t *testing.T) {
	s := NewStore(t.TempDir())
	node, w := protocol.NodeID{1}, nodeTaskFixture()
	_, it, _, err := s.ImportNodeWorkDetailed(node, w)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Move(it.ID, it.Revision, Done); err != nil {
		t.Fatal(err)
	}
	w.Revision++
	w.ReportTurn = new(protocol.TurnID{8})
	w.ReportTurnStartedAt = 200
	w.State, w.Detail = protocol.ProjectTaskWorkSubmitted, "late patch"
	_, late, e, err := s.ImportNodeWorkDetailed(node, w)
	if err != nil || !e.AppliedLateDelivery || late.Status != Done || len(e.InboxDelta.OpenedReviews) != 1 {
		t.Fatal("missing late delivery", err)
	}
	if _, _, err = s.DismissLateDeliveryWithDelta(late.ID, late.Revision-1, "not needed"); !errors.Is(err, ErrRevisionConflict) {
		t.Fatal("stale dismissal", err)
	}
	handled, d, err := s.DismissLateDeliveryWithDelta(late.ID, late.Revision, "not needed")
	if err != nil || len(d.ClosedReviews) != 1 || handled.Status != Done || handled.PendingDelivery != "" || handled.Delivery != "" {
		t.Fatal("dismissal replaced decision", err)
	}
	for range 2 {
		w.Revision++
		_, after, e, err := s.ImportNodeWorkDetailed(node, w)
		if err != nil || e.AppliedLateDelivery || len(e.InboxDelta.OpenedReviews) != 0 || after.PendingDelivery != "" || after.Status != Done {
			t.Fatal("replayed receipt reopened review", err)
		}
		w.ReportTurn = new(protocol.TurnID{9})
		w.ReportTurnStartedAt = 150
		w.Detail = "older report"
	}
	log, err := s.History(it.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range log {
		if r.Text == "late patch" && r.WorkState == protocol.ProjectTaskWorkSubmitted {
			return
		}
	}
	t.Fatal("dropped late delivery audit")
}

func TestExactItemGuardIncludesRevisionNeutralWrites(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	it, err := s.Create(Draft{Title: "Check", Owner: "self", AcceptanceCriteria: []string{"first", "second"}})
	if err != nil {
		t.Fatal(err)
	}
	it, err = s.StartTurnReview(it.ID, it.Revision, "draft")
	if err != nil {
		t.Fatal(err)
	}
	_, release, err := s.GuardTask(t.Context(), it.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	other := NewStore(dir)
	if _, err = other.SetProgress(it.ID, it.Revision, it.Progress); err != nil {
		t.Fatalf("exact no-op under guard: %v", err)
	}
	turn := protocol.TurnID{5}
	result := make(chan error, 1)
	go func() { result <- other.RecordPreReviewTurn(it.ID, it.Revision, turn) }()
	if err = <-result; err == nil {
		t.Fatal("revision-neutral change bypassed guard")
	}
	if got := nodeTaskItem(t, s, it.ID); got != it {
		t.Fatal("guarded card changed")
	}
	release()
	if err = other.RecordPreReviewTurn(it.ID, it.Revision, turn); err != nil {
		t.Fatal(err)
	}
	got := nodeTaskItem(t, s, it.ID)
	if got.PreReviewTurn != turn || got.Revision != it.Revision {
		t.Fatal("revision-neutral metadata lost")
	}
}

func TestLateActionsPreserveExistingDelivery(t *testing.T) {
	for _, action := range []string{"accept", "return"} {
		t.Run(action, func(t *testing.T) {
			dir := t.TempDir()
			s := NewStore(dir)
			node, w := protocol.NodeID{1}, nodeTaskFixture()
			w.State, w.Detail = protocol.ProjectTaskWorkSubmitted, "Original reviewed patch"
			w.ReportTurn = new(protocol.TurnID{3})
			w.ReportTurnStartedAt = 100
			w.ManagedWorktree = true
			w.Branch = "fix"
			w.DeliveryCommit = "old-commit"
			_, it, _, err := s.ImportNodeWorkDetailed(node, w)
			if err != nil {
				t.Fatal(err)
			}
			done, err := s.Move(it.ID, it.Revision, Done)
			if err != nil {
				t.Fatal(err)
			}
			w.Revision++
			w.Detail = "Late replacement"
			w.DeliveryCommit = "late-commit"
			w.ReportTurn = new(protocol.TurnID{4})
			w.ReportTurnStartedAt = 300
			_, pending, e, err := s.ImportNodeWorkDetailed(node, w)
			if err != nil || !e.AppliedLateDelivery || pending.Delivery != done.Delivery || pending.PendingDelivery != w.Detail || pending.DeliveryVersion != done.DeliveryVersion+1 {
				t.Fatal("late submission was not kept separately", pending, err)
			}
			var handled Item
			var d InboxTransition
			label := "Accepted late delivery"
			if action == "accept" {
				handled, d, err = s.AcceptWithDelta(it.ID, pending.Revision, "noted")
			} else {
				label = "Dismissed late delivery"
				handled, d, err = s.ReturnWithDelta(it.ID, pending.Revision, "noted")
			}
			if err != nil || handled.Status != Done || handled.PendingDelivery != "" || handled.Delivery != done.Delivery || handled.WorkDeliveryTurn != done.WorkDeliveryTurn || handled.ReviewCommit != done.ReviewCommit || handled.ReviewNote != done.ReviewNote || handled.DeliveryVersion != pending.DeliveryVersion || handled.RoutedReworkRevision != 0 || len(d.ClosedReviews) != 1 {
				t.Fatalf("handling late receipt changed completed card: %+v, %+v, %v", handled, d, err)
			}
			other := NewStore(dir)
			if got := nodeTaskItem(t, other, it.ID); got != handled {
				t.Fatal("unexpected stored result")
			}
			records, err := other.History(it.ID)
			if err != nil {
				t.Fatal(err)
			}
			var late, decision bool
			for _, r := range records {
				if r.ReportTurn == *w.ReportTurn {
					late = late || r.Kind == RecordNodeWork && r.Text == w.Detail
					decision = decision || r.Kind == RecordEdited && r.Text == label+": noted"
				}
			}
			if !late || !decision {
				t.Fatalf("incomplete late delivery history: %+v", records)
			}
		})
	}
}
