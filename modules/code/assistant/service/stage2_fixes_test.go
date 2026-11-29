package assistant

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestStage2L3InboxKeyOwnershipIsolationAndReEscalation(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	projA := protocol.ProjectID{1, 1}
	projB := protocol.ProjectID{2, 2}
	sessA := protocol.SessionID{10}
	sessB := protocol.SessionID{20}

	// 1. Two projects using the same escalation key suffix do not collide.
	escA, createdA, changedA, err := store.UpsertEscalation(InboxItem{
		Key:     "deploy-window",
		Kind:    InboxDecision,
		Project: projA,
		Session: sessA,
		Title:   "Alpha deploy?",
	})
	if err != nil || !createdA || !changedA || escA.Key != EscalationInboxKey(projA, sessA, "deploy-window") {
		t.Fatalf("escA = (%+v, created=%v, changed=%v, err=%v)", escA, createdA, changedA, err)
	}
	escB, createdB, changedB, err := store.UpsertEscalation(InboxItem{
		Key:     "deploy-window",
		Kind:    InboxDecision,
		Project: projB,
		Session: sessB,
		Title:   "Beta deploy?",
	})
	if err != nil || !createdB || !changedB || escB.ID == escA.ID || escB.Key != EscalationInboxKey(projB, sessB, "deploy-window") {
		t.Fatalf("escB collided or mismatched = (%+v, created=%v, changed=%v, err=%v)", escB, createdB, changedB, err)
	}

	// Empty key generates a unique suffix under escalation:<project>:<session>:<id>.
	anon1, created1, _, err := store.UpsertEscalation(InboxItem{
		Kind: InboxDecision, Project: projA, Session: sessA, Title: "Anon 1",
	})
	anon2, created2, _, err2 := store.UpsertEscalation(InboxItem{
		Kind: InboxDecision, Project: projA, Session: sessA, Title: "Anon 2",
	})
	if err != nil || err2 != nil || !created1 || !created2 || anon1.Key == anon2.Key || anon1.Key == "" {
		t.Fatalf("anon escalations = (%+v, %v) / (%+v, %v)", anon1, err, anon2, err2)
	}

	// Identical open escalation re-upsert reports created=false, changed=false.
	sameA, cr, ch, err := store.UpsertEscalation(InboxItem{
		Key: "deploy-window", Kind: InboxDecision, Project: projA, Session: sessA, Title: "Alpha deploy?",
	})
	if err != nil || cr || ch || sameA.ID != escA.ID {
		t.Fatalf("identical escalation re-upsert = (%+v, cr=%v, ch=%v, err=%v)", sameA, cr, ch, err)
	}

	// Passing the lead's own full service-namespaced key updates in place without double-prefixing.
	updatedByFullKey, cr, ch, err := store.UpsertEscalation(InboxItem{
		Key: escA.Key, Kind: InboxDecision, Project: projA, Session: sessA, Title: "Alpha deploy (updated)?",
	})
	if err != nil || cr || !ch || updatedByFullKey.ID != escA.ID || updatedByFullKey.Key != escA.Key {
		t.Fatalf("full-key escalation update = (%+v, cr=%v, ch=%v, err=%v); want same ID %d and key %q", updatedByFullKey, cr, ch, err, escA.ID, escA.Key)
	}
	// Passing Project B's full key from Project A does NOT touch Project B and stays prefixed under Project A.
	foreignAttempt, cr, ch, err := store.UpsertEscalation(InboxItem{
		Key: escB.Key, Kind: InboxDecision, Project: projA, Session: sessA, Title: "Foreign key attempt",
	})
	if err != nil || !cr || !ch || foreignAttempt.ID == escB.ID || foreignAttempt.Key == escB.Key ||
		foreignAttempt.Key != EscalationInboxKey(projA, sessA, escB.Key) {
		t.Fatalf("foreign full key was not isolated under projA: %+v err=%v", foreignAttempt, err)
	}

	// 2. Re-escalating after resolve creates a NEW open item (higher ID).
	if _, err := store.ResolveInboxItem(escA.ID, InboxResolved); err != nil {
		t.Fatal(err)
	}
	reEscA, cr, ch, err := store.UpsertEscalation(InboxItem{
		Key: "deploy-window", Kind: InboxDecision, Project: projA, Session: sessA, Title: "Alpha deploy again?",
	})
	if err != nil || !cr || !ch || reEscA.ID <= escA.ID || reEscA.State != InboxOpen {
		t.Fatalf("re-escalation did not create fresh open item: %+v cr=%v ch=%v err=%v", reEscA, cr, ch, err)
	}

	// 3. Automatic task blocked key respects closed match (no reopen).
	blk, cr, ch, err := store.UpsertTaskBlockedInbox(projA, 99, 1, sessA, "Stuck", "Waiting", 1000)
	if err != nil || !cr || !ch || blk.Key != TaskBlockedInboxKey(projA, 99, 1) {
		t.Fatalf("blocked upsert = (%+v, cr=%v, ch=%v, err=%v)", blk, cr, ch, err)
	}
	if _, err := store.ResolveInboxItem(blk.ID, InboxDismissed); err != nil {
		t.Fatal(err)
	}
	blkAgain, cr, ch, err := store.UpsertTaskBlockedInbox(projA, 99, 1, sessA, "Stuck", "Waiting", 1000)
	if err != nil || cr || ch || blkAgain.ID != blk.ID || blkAgain.State != InboxDismissed {
		t.Fatalf("closed automatic blocked key reopened: %+v cr=%v ch=%v err=%v", blkAgain, cr, ch, err)
	}

	// 4. A lead raising an escalation trying a review key prefix cannot touch a review item,
	// and resolveTaskReviewInbox closes ONLY Kind == InboxReview.
	card, err := store.Create(Draft{Node: node, Project: projA, Title: "Ship API", Owner: "self"})
	if err != nil {
		t.Fatal(err)
	}
	card, err = store.Move(card.ID, card.Revision, InProgress)
	if err != nil {
		t.Fatal(err)
	}
	card, err = store.Deliver(card.ID, card.Revision, "API ready")
	if err != nil {
		t.Fatal(err)
	}
	reviewKey := ReviewInboxKey(projA, card.ID, card.Revision)
	spoofEsc, _, _, err := store.UpsertEscalation(InboxItem{
		Key: reviewKey, Kind: InboxDecision, Project: projA, Session: sessA, Item: card.ID, Title: "Spoof review",
	})
	if err != nil || spoofEsc.Key == reviewKey {
		t.Fatalf("escalation spoofed review key: %+v err=%v", spoofEsc, err)
	}
	// Accept card -> closes ONLY review item, leaving spoofEsc (InboxDecision for same item) OPEN.
	if _, err := store.Accept(card.ID, card.Revision, "Shipped"); err != nil {
		t.Fatal(err)
	}
	openA, err := store.ListInbox(projA, false)
	if err != nil {
		t.Fatal(err)
	}
	var foundReview, foundDecision bool
	for _, it := range openA {
		if it.Kind == InboxReview && it.Item == card.ID {
			foundReview = true
		}
		if it.ID == spoofEsc.ID {
			foundDecision = true
		}
	}
	if foundReview || !foundDecision {
		t.Fatalf("after Accept: foundReview=%v (want false), foundDecision=%v (want true), open=%+v", foundReview, foundDecision, openA)
	}
}

func TestStage2L4BlockedInboxClosesWithWorkState(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{3}
	sess := protocol.SessionID{30}
	child := protocol.SessionID{31}
	role := protocol.RoleReference{ID: [16]byte{32}, Revision: 1}

	// Case A: ImportNodeWorkDetailed clears NeedsInput (worker moves back to in_progress) -> closes blocked item.
	work := protocol.ProjectTaskWork{
		ID: protocol.RequestID{40}, Project: proj, Worktree: protocol.WorktreeID{41}, Role: &role,
		Session: &child, Title: "Fix checkout", Message: "Fix", State: protocol.ProjectTaskWorkNeedsInput,
		Detail: "Which currency?", Revision: 1, CreatedAt: 1000, UpdatedAt: 1000,
	}
	_, item, _, err := store.ImportNodeWorkDetailed(node, work)
	if err != nil {
		t.Fatal(err)
	}
	blk1, _, _, err := store.UpsertTaskBlockedInbox(proj, item.ID, 1, sess, item.Title, "Which currency?", 2000)
	if err != nil {
		t.Fatal(err)
	}
	// Unrelated decision for the same task must stay open.
	dec, _, _, err := store.UpsertEscalation(InboxItem{
		Key: "keep-open", Kind: InboxDecision, Project: proj, Session: sess, Item: item.ID, Title: "Keep open",
	})
	if err != nil {
		t.Fatal(err)
	}

	workAnswered := work
	workAnswered.State = protocol.ProjectTaskWorkInProgress
	workAnswered.Detail = "Resumed with USD"
	workAnswered.Revision = 2
	workAnswered.UpdatedAt = 3000
	if _, _, _, err := store.ImportNodeWorkDetailed(node, workAnswered); err != nil {
		t.Fatal(err)
	}
	open, _ := store.ListInbox(proj, false)
	for _, it := range open {
		if it.ID == blk1.ID {
			t.Fatalf("blocked item %d stayed open after NeedsInput cleared", blk1.ID)
		}
	}
	foundDec := false
	for _, it := range open {
		if it.ID == dec.ID {
			foundDec = true
		}
	}
	if !foundDec {
		t.Fatalf("decision item %d unexpectedly closed when blocked item cleared", dec.ID)
	}

	// Case B: Work revision changes (new question at rev 3) -> old blocked (rev 2) closes!
	blk2, _, _, err := store.UpsertTaskBlockedInbox(proj, item.ID, 2, sess, item.Title, "Old rev 2 block", 3100)
	if err != nil {
		t.Fatal(err)
	}
	workRev3 := work
	workRev3.State = protocol.ProjectTaskWorkNeedsInput
	workRev3.Detail = "New question at rev 3"
	workRev3.Revision = 3
	workRev3.UpdatedAt = 4000
	_, item, _, err = store.ImportNodeWorkDetailed(node, workRev3)
	if err != nil {
		t.Fatal(err)
	}
	open, _ = store.ListInbox(proj, false)
	for _, it := range open {
		if it.ID == blk2.ID {
			t.Fatalf("blocked item %d stayed open after work revision changed 2 -> 3", blk2.ID)
		}
	}

	// Case C: commitItem transitions (Deliver, Return, Accept, Move to Done) close task-linked blocked items.
	blk3, _, _, err := store.UpsertTaskBlockedInbox(proj, item.ID, 3, sess, item.Title, "Rev 3 block", 4100)
	if err != nil {
		t.Fatal(err)
	}
	item, err = store.Deliver(item.ID, item.Revision, "Done with fix")
	if err != nil {
		t.Fatal(err)
	}
	open, _ = store.ListInbox(proj, false)
	for _, it := range open {
		if it.ID == blk3.ID {
			t.Fatalf("blocked item %d stayed open after Deliver", blk3.ID)
		}
	}

	// Return and Move(Done) also close task-linked blocked items.
	blk4, _, _, err := store.UpsertTaskBlockedInbox(proj, item.ID, 4, sess, item.Title, "Rev 4 block", 4200)
	if err != nil {
		t.Fatal(err)
	}
	item, err = store.Return(item.ID, item.Revision, "Needs polish")
	if err != nil {
		t.Fatal(err)
	}
	open, _ = store.ListInbox(proj, false)
	for _, it := range open {
		if it.ID == blk4.ID {
			t.Fatalf("blocked item %d stayed open after Return", blk4.ID)
		}
	}
	blk5, _, _, err := store.UpsertTaskBlockedInbox(proj, item.ID, 5, sess, item.Title, "Rev 5 block", 4300)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Move(item.ID, item.Revision, Done); err != nil {
		t.Fatal(err)
	}
	open, _ = store.ListInbox(proj, false)
	for _, it := range open {
		if it.ID == blk5.ID {
			t.Fatalf("blocked item %d stayed open after Move(Done)", blk5.ID)
		}
	}
}

func TestStage2L6DigestSplitsStateFromChange(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{6}
	sess := protocol.SessionID{60}

	if _, err := store.SaveCharter(Charter{Project: proj, Lead: LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	// Seed an unowned todo + an in-review card + a stale in-progress card.
	unowned, err := store.Create(Draft{Node: node, Project: proj, Title: "Backlog item"})
	if err != nil {
		t.Fatal(err)
	}
	inRev, err := store.Create(Draft{Node: node, Project: proj, Title: "Review item", Owner: "self"})
	if err != nil {
		t.Fatal(err)
	}
	inRev, err = store.Move(inRev.ID, inRev.Revision, InProgress)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Deliver(inRev.ID, inRev.Revision, "Delivered"); err != nil {
		t.Fatal(err)
	}
	// Post a brief advancing both cursors (and creating an open InboxBrief!).
	_, charter, briefInbox, err := store.PostReport(Report{
		Project: proj, Kind: ReportKindBrief, Health: HealthOnTrack, Summary: "Initial brief", Session: sess,
	}, true)
	if err != nil || briefInbox == nil {
		t.Fatalf("PostReport brief = %+v, %v", briefInbox, err)
	}

	// Nothing new since cursors, despite unowned todo, in-review item, and open brief!
	d1, err := store.BuildProjectDigest(node, proj, charter.Cursor, charter.InboxCursor, time.Hour, time.UnixMilli(unowned.UpdatedAt).Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if d1.HasChanges {
		t.Fatalf("expected HasChanges=false with only state (unowned todo + in review + open brief), got %+v", d1)
	}
	if len(d1.UnownedTodos) != 1 || len(d1.InReview) != 1 || len(d1.OpenInbox) < 2 {
		t.Fatalf("expected state slices populated, got unowned=%d review=%d openInbox=%d", len(d1.UnownedTodos), len(d1.InReview), len(d1.OpenInbox))
	}

	// New non-brief inbox item (ID > InboxCursor) sets HasChanges = true!
	if _, _, _, err := store.UpsertEscalation(InboxItem{
		Key: "new-decision", Kind: InboxDecision, Project: proj, Session: sess, Title: "Approve?",
	}); err != nil {
		t.Fatal(err)
	}
	d2, err := store.BuildProjectDigest(node, proj, charter.Cursor, charter.InboxCursor, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !d2.HasChanges || len(d2.NewInbox) != 1 {
		t.Fatalf("expected HasChanges=true for new non-brief inbox item, got %+v", d2)
	}
}

func TestStage2L7WakeHandledLedgerAndIdempotentPostReport(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	proj := protocol.ProjectID{7}
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	if _, err := store.SaveCharter(Charter{Project: proj, Lead: LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	// First wake PostReportDetailed with event ID writes 1 brief and records ledger.
	rep1, _, _, _, skipped1, err := store.PostReportDetailed(Report{
		Project: proj, Kind: ReportKindBrief, Health: HealthOnTrack, Summary: "No changes since the last brief.", At: now.UnixMilli(),
	}, true, "ev-restart-1", "brief")
	if err != nil || skipped1 || rep1.ID == 0 {
		t.Fatalf("first PostReportDetailed = (%+v, skipped=%v, err=%v)", rep1, skipped1, err)
	}

	// Simulate restart with fresh Store handle on same profile: replay of same event ID is a no-op!
	restarted := NewStore(profile)
	_, _, _, _, skipped2, err := restarted.PostReportDetailed(Report{
		Project: proj, Kind: ReportKindBrief, Health: HealthOnTrack, Summary: "No changes since the last brief.", At: now.Add(time.Second).UnixMilli(),
	}, true, "ev-restart-1", "brief")
	if err != nil || !skipped2 {
		t.Fatalf("replayed PostReportDetailed after restart = (skipped=%v, err=%v); want skipped=true", skipped2, err)
	}
	reps, err := restarted.ListReports(proj, 10)
	if err != nil || len(reps) != 1 {
		t.Fatalf("expected exactly 1 brief after simulated restart, got %+v (%v)", reps, err)
	}

	// Ledger pruning: entries older than 7 days are pruned, and total is capped at 1024.
	oldAt := now.Add(-8 * 24 * time.Hour)
	if _, err := restarted.RecordWakeHandled("ev-old", "brief", oldAt); err != nil {
		t.Fatal(err)
	}
	// Recording a fresh entry at `now` triggers pruning of ev-old.
	if _, err := restarted.RecordWakeHandled("ev-fresh", "brief", now); err != nil {
		t.Fatal(err)
	}
	if hasOld, err := restarted.HasWakeHandled("ev-old", "brief"); err != nil || hasOld {
		t.Fatalf("expected ev-old pruned after 7 days, got hasOld=%v err=%v", hasOld, err)
	}
	if hasFresh, err := restarted.HasWakeHandled("ev-fresh", "brief"); err != nil || !hasFresh {
		t.Fatalf("expected ev-fresh retained, got hasFresh=%v err=%v", hasFresh, err)
	}

	// PostReportDetailed records and prunes WakeHandled using report.At (fake-clock safe, not wall time.Now()).
	fakePast := time.Date(2020, 6, 15, 9, 0, 0, 0, time.UTC)
	fakeStore := NewStore(t.TempDir())
	if _, err := fakeStore.SaveCharter(Charter{Project: proj, Lead: LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	// Record an event 2 days before fakePast and one 10 days before fakePast.
	if _, err := fakeStore.RecordWakeHandled("ev-2d", "brief", fakePast.Add(-2*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := fakeStore.RecordWakeHandled("ev-10d", "brief", fakePast.Add(-10*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, skipped, err := fakeStore.PostReportDetailed(Report{
		Project: proj, Kind: ReportKindBrief, Health: HealthOnTrack, Summary: "Fake-clock brief", At: fakePast.UnixMilli(),
	}, true, "ev-fake-now", "brief"); err != nil || skipped {
		t.Fatalf("fake-clock PostReportDetailed failed: skipped=%v err=%v", skipped, err)
	}
	// ev-2d (only 2 days older than report.At) MUST survive; ev-10d (>7 days older) MUST be pruned; ev-fake-now MUST survive!
	if has2d, err := fakeStore.HasWakeHandled("ev-2d", "brief"); err != nil || !has2d {
		t.Fatalf("fake-clock entry within 7d of report.At was prematurely pruned by wall clock: has=%v err=%v", has2d, err)
	}
	if has10d, err := fakeStore.HasWakeHandled("ev-10d", "brief"); err != nil || has10d {
		t.Fatalf("fake-clock entry >7d before report.At was not pruned: has=%v err=%v", has10d, err)
	}
	if hasNow, err := fakeStore.HasWakeHandled("ev-fake-now", "brief"); err != nil || !hasNow {
		t.Fatalf("ev-fake-now not recorded in wake ledger: has=%v err=%v", hasNow, err)
	}

	// Cap check at 1024 entries directly via pruneWakeHandled.
	var bulk []WakeHandled
	for i := 0; i < 1100; i++ {
		bulk = append(bulk, WakeHandled{
			EventID: fmt.Sprintf("ev-%d", i),
			Kind:    "brief",
			At:      now.Add(time.Duration(i) * time.Millisecond).UnixMilli(),
		})
	}
	bulkData := storeData{WakeHandled: bulk}
	bulkData.pruneWakeHandled(now.Add(2 * time.Second).UnixMilli())
	pruned := bulkData.WakeHandled
	if len(pruned) != maxWakeHandledEntries {
		t.Fatalf("pruneWakeHandled len = %d; want %d", len(pruned), maxWakeHandledEntries)
	}
	if pruned[0].EventID != fmt.Sprintf("ev-%d", 1100-maxWakeHandledEntries) {
		t.Fatalf("pruneWakeHandled kept wrong tail: first=%s", pruned[0].EventID)
	}
}

func TestStage2L10CharterSplitRevisionLeadGenerationAndDelete(t *testing.T) {
	store := NewStore(t.TempDir())
	proj := protocol.ProjectID{10}
	s1 := protocol.SessionID{1}
	s2 := protocol.SessionID{2}

	c0, err := store.SaveCharter(Charter{Project: proj, Lead: LeadBot, Goal: "v1"}, 0)
	if err != nil || c0.Revision != 1 || c0.LeadGeneration != 1 {
		t.Fatalf("create charter = %+v, %v", c0, err)
	}
	// Runtime mutations (Bind, PostReport, ScheduleError, HeartbeatCursor) NEVER bump Revision.
	c1, err := store.BindCharterSession(proj, s1)
	if err != nil || c1.Revision != 1 {
		t.Fatalf("bind bumped revision: %+v, %v", c1, err)
	}
	_, c2, _, err := store.PostReport(Report{Project: proj, Kind: ReportKindUpdate, Health: HealthOnTrack, Summary: "Report"}, false)
	if err != nil || c2.Revision != 1 {
		t.Fatalf("PostReport bumped revision: %+v, %v", c2, err)
	}
	c3, err := store.SetCharterScheduleError(proj, "temporary dispatch outage")
	if err != nil || c3.Revision != 1 || c3.ScheduleError != "temporary dispatch outage" {
		t.Fatalf("SetCharterScheduleError = %+v, %v", c3, err)
	}
	c4, err := store.AdvanceCharterHeartbeatCursor(proj, 5, 2)
	if err != nil || c4.Revision != 1 {
		t.Fatalf("AdvanceCharterHeartbeatCursor bumped revision: %+v, %v", c4, err)
	}

	// Owner dialog saving with original Revision=1 succeeds (report-then-save does NOT conflict!).
	c5, err := store.SaveCharter(Charter{Project: proj, Lead: LeadBot, Goal: "v2"}, c0.Revision)
	if err != nil || c5.Revision != 2 || c5.LeadGeneration != 1 || c5.Session != s1 || c5.ScheduleError != "temporary dispatch outage" {
		t.Fatalf("owner save after runtime updates failed: %+v, %v", c5, err)
	}

	// Lead change A -> B -> A increments LeadGeneration 1 -> 2 -> 3 and retires old sessions!
	cB, err := store.SaveCharter(Charter{Project: proj, Lead: "role:reviewer", Goal: "v2"}, c5.Revision)
	if err != nil || cB.LeadGeneration != 2 || cB.Session != (protocol.SessionID{}) {
		t.Fatalf("A -> B lead change = %+v, %v", cB, err)
	}
	if _, err := store.BindCharterSession(proj, s1); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("retired session s1 allowed to rebind: %v", err)
	}
	if _, err := store.BindCharterSession(proj, s2); err != nil {
		t.Fatal(err)
	}
	cA2, err := store.SaveCharter(Charter{Project: proj, Lead: LeadBot, Goal: "v2"}, cB.Revision)
	if err != nil || cA2.LeadGeneration != 3 || cA2.Session != (protocol.SessionID{}) {
		t.Fatalf("B -> A lead change = %+v, %v", cA2, err)
	}

	// DeleteCharterDismissed dismisses project's open inbox items while preserving reports as read-only history.
	if _, _, _, err := store.UpsertEscalation(InboxItem{
		Key: "open-q", Kind: InboxDecision, Project: proj, Session: s2, Title: "Still open",
	}); err != nil {
		t.Fatal(err)
	}
	dismissed, err := store.DeleteCharterDismissed(proj, cA2.Revision)
	if err != nil || len(dismissed) != 1 || dismissed[0].State != InboxDismissed {
		t.Fatalf("DeleteCharterDismissed = %+v, %v", dismissed, err)
	}
	if open, _ := store.ListInbox(proj, false); len(open) != 0 {
		t.Fatalf("open inbox items remained after delete: %+v", open)
	}
	if reps, _ := store.ListReports(proj, 10); len(reps) != 1 {
		t.Fatalf("reports were not preserved after delete: %+v", reps)
	}
}

func TestStage2L11BackfillCorruptEntryRecoveryAndBriefSupersede(t *testing.T) {
	profile := t.TempDir()
	path := filepath.Join(profile, storeFilename)
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{11}

	// 1. Seed a raw store containing:
	//    - 1 InReview card without any review inbox item
	//    - 1 Done card with PendingDelivery without any review inbox item
	//    - 1 valid open decision inbox item + 1 CORRUPT inbox item (invalid kind)
	//    - 1 valid report + 1 CORRUPT report (blank summary)
	//    - 1 CORRUPT source + 1 CORRUPT triage item
	raw := storeData{
		Version: storeVersion,
		Items: []Item{
			{ID: 1, Revision: 2, CreatedAt: 100, UpdatedAt: 200, Title: "Pre-upgrade review", Status: InReview, Delivery: "Ready", Node: node, Project: proj},
			{ID: 2, Revision: 3, CreatedAt: 100, UpdatedAt: 300, Title: "Late delivery card", Status: Done, PendingDelivery: "Late patch", WorkID: protocol.RequestID{2}, WorkRevision: 4, Node: node, Project: proj},
		},
		Charters: []Charter{
			{Project: proj, Revision: 1, Lead: LeadBot, Autonomy: AutonomyPropose},
		},
		Reports: []Report{
			{ID: 1, Project: proj, Kind: ReportKindUpdate, Health: HealthOnTrack, Summary: "Valid report", At: 100},
			{ID: 2, Project: proj, Kind: ReportKindUpdate, Summary: "   ", At: 200}, // corrupt
		},
		Inbox: []InboxItem{
			{ID: 1, Key: "decision:valid", Kind: InboxDecision, Project: proj, Title: "Valid decision", State: InboxOpen, CreatedAt: 100},
			{ID: 2, Key: "bad", Kind: InboxKind("bogus"), Project: proj, Title: "Corrupt", State: InboxOpen, CreatedAt: 200}, // corrupt
		},
		Sources: []ProjectSource{
			{ID: "bad-src", Project: proj, Account: protocol.ConnectorAccountID{1}, Kind: SourceKind("bogus")}, // corrupt
		},
		TriageItems: []TriageItem{
			{ID: 1, Project: proj, Status: "bogus", Title: "Bad triage", Ref: protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "acme/x#1"}}, // corrupt
		},
		NextReportID: 3,
		NextInboxID:  3,
		NextTriageID: 2,
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewStore(profile)
	// Corrupt inbox/report/source/triage entries do NOT hide the board!
	items, err := store.List()
	if err != nil || len(items) != 2 {
		t.Fatalf("board hidden by corrupt command-center entries: items=%+v err=%v", items, err)
	}
	reps, err := store.ListReports(proj, 10)
	if err != nil || len(reps) != 1 || reps[0].Summary != "Valid report" {
		t.Fatalf("expected 1 valid report surviving, got %+v (%v)", reps, err)
	}
	inbBefore, err := store.ListInbox(proj, false)
	if err != nil || len(inbBefore) != 1 || inbBefore[0].Title != "Valid decision" {
		t.Fatalf("expected 1 valid inbox item surviving, got %+v (%v)", inbBefore, err)
	}

	// 2. BackfillReviewInbox creates 1 review item for the InReview card and 1 for the Done+PendingDelivery card, idempotently.
	if err := store.BackfillReviewInbox(); err != nil {
		t.Fatalf("BackfillReviewInbox failed: %v", err)
	}
	if err := store.BackfillReviewInbox(); err != nil {
		t.Fatalf("second BackfillReviewInbox failed: %v", err)
	}
	openAfter, err := store.ListInbox(proj, false)
	if err != nil {
		t.Fatal(err)
	}
	reviewCount := 0
	for _, it := range openAfter {
		if it.Kind == InboxReview {
			reviewCount++
		}
	}
	if reviewCount != 2 {
		t.Fatalf("expected 2 backfilled review items (1 InReview + 1 Done+PendingDelivery), got %d: %+v", reviewCount, openAfter)
	}

	// 3. Posting a new brief closes the project's previous open brief item.
	_, _, b1, closed1, _, err := store.PostReportDetailed(Report{
		Project: proj, Kind: ReportKindBrief, Health: HealthOnTrack, Summary: "Brief #1", At: 1000,
	}, true, "", "")
	if err != nil || b1 == nil || len(closed1) != 0 {
		t.Fatalf("brief #1 = (%+v, closed=%+v, err=%v)", b1, closed1, err)
	}
	_, _, b2, closed2, _, err := store.PostReportDetailed(Report{
		Project: proj, Kind: ReportKindBrief, Health: HealthOnTrack, Summary: "Brief #2", At: 2000,
	}, true, "", "")
	if err != nil || b2 == nil || len(closed2) != 1 || closed2[0].ID != b1.ID || closed2[0].State != InboxResolved {
		t.Fatalf("brief #2 did not close previous brief #1: b2=%+v closed=%+v err=%v", b2, closed2, err)
	}

	// 4. Invalid work items STILL fail store load.
	badWorkProfile := t.TempDir()
	badWork := storeData{
		Version: storeVersion,
		Items:   []Item{{ID: 0, Title: ""}}, // invalid work item
	}
	badBytes, _ := json.Marshal(badWork)
	if err := os.WriteFile(filepath.Join(badWorkProfile, storeFilename), badBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(badWorkProfile).List(); err == nil {
		t.Fatal("expected invalid work item to still fail store load")
	}
}
