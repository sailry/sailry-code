package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestReview1DeleteRecreateCharterMonotonicLeadGeneration(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	proj := protocol.ProjectID{0x11, 0x01}
	otherProj := protocol.ProjectID{0x11, 0x02}
	s1 := protocol.SessionID{0x21}
	sBad := protocol.SessionID{0x22}

	c1, err := store.SaveCharter(Charter{Project: proj, Lead: LeadBot, Goal: "Gen 1"}, 0)
	if err != nil || c1.LeadGeneration != 1 {
		t.Fatalf("create charter 1 = (%+v, %v); want LeadGeneration=1", c1, err)
	}
	if _, err := store.BindCharterSession(proj, s1); err != nil {
		t.Fatal(err)
	}
	c2, err := store.SaveCharter(Charter{Project: proj, Lead: "role:00000000-0000-4000-8000-000000000001", Goal: "Gen 2"}, c1.Revision)
	if err != nil || c2.LeadGeneration != 2 {
		t.Fatalf("lead change = (%+v, %v); want LeadGeneration=2", c2, err)
	}

	// Delete charter, reopen store (simulating restart), and recreate charter with a different lead.
	if _, err := store.DeleteCharterDismissed(proj, c2.Revision); err != nil {
		t.Fatal(err)
	}
	reopened := NewStore(profile)
	c3, err := reopened.SaveCharter(Charter{Project: proj, Lead: "team:00000000-0000-4000-8000-000000000002", Goal: "Recreated"}, 0)
	if err != nil || c3.Revision != 1 || c3.LeadGeneration != 3 {
		t.Fatalf("recreated charter after delete = (%+v, %v); want Revision=1 LeadGeneration=3", c3, err)
	}

	// Unrelated project still starts independently at generation 1.
	cOther, err := reopened.SaveCharter(Charter{Project: otherProj, Lead: LeadBot}, 0)
	if err != nil || cOther.LeadGeneration != 1 {
		t.Fatalf("other project charter = (%+v, %v); want LeadGeneration=1", cOther, err)
	}

	// BumpCharterLeadGeneration strictly increments LeadGeneration, retires bad session,
	// clears Session, and preserves owner-config Revision.
	if _, err := reopened.BindCharterSession(proj, sBad); err != nil {
		t.Fatal(err)
	}
	bumped, err := reopened.BumpCharterLeadGeneration(proj, sBad, 42)
	if err != nil {
		t.Fatal(err)
	}
	if bumped.LeadGeneration != 4 || bumped.Revision != c3.Revision || bumped.Session != (protocol.SessionID{}) || bumped.LeadMinCreationOrder != 42 {
		t.Fatalf("bumped charter = %+v; want LeadGeneration=4 Revision=%d empty Session MinOrder=42", bumped, c3.Revision)
	}
	if _, err := reopened.DeleteCharterDismissed(proj, bumped.Revision); err != nil {
		t.Fatal(err)
	}
	c5, err := reopened.SaveCharter(Charter{Project: proj, Lead: LeadBot}, 0)
	if err != nil || c5.LeadGeneration != 5 {
		t.Fatalf("recreated after bump+delete = (%+v, %v); want LeadGeneration=5", c5, err)
	}
}

func TestReview5TaskLinkedBlockedNotClosedByOrdinaryProgress(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{5, 1}
	leadSess := protocol.SessionID{0x51}
	child := protocol.SessionID{0x52}
	role := protocol.RoleReference{ID: [16]byte{0x53}, Revision: 1}

	// Start an active InProgress task (NOT waiting for input: NeedsInput == "").
	work1 := protocol.ProjectTaskWork{
		ID: protocol.RequestID{0x54}, Project: proj, Worktree: protocol.WorktreeID{0x55}, Role: &role,
		Session: &child, Title: "Migrate payments", Message: "Migrate", State: protocol.ProjectTaskWorkInProgress,
		Detail: "Started migration", Revision: 1, CreatedAt: 1000, UpdatedAt: 1000,
	}
	_, item, _, err := store.ImportNodeWorkDetailed(node, work1)
	if err != nil {
		t.Fatal(err)
	}

	// Lead raises a task-linked blocked escalation on this active task.
	leadBlk, created, _, err := store.UpsertEscalation(InboxItem{
		Key: "prod-creds", Kind: InboxBlocked, Project: proj, Item: item.ID, Session: leadSess,
		Title: "Need prod credentials", Body: "Waiting on ops credentials.", CreatedAt: 1500,
	})
	if err != nil || !created {
		t.Fatalf("UpsertEscalation blocked = (%+v, created=%v, err=%v)", leadBlk, created, err)
	}

	isOpen := func(id uint64) bool {
		open, err := store.ListInbox(proj, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range open {
			if it.ID == id {
				return true
			}
		}
		return false
	}

	// 1. Manual progress update (SetProgress -> commitItem) MUST leave blocked item OPEN.
	item, err = store.SetProgress(item.ID, item.Revision, "Schema prepared")
	if err != nil {
		t.Fatal(err)
	}
	if !isOpen(leadBlk.ID) {
		t.Fatal("lead-raised task-linked blocked item was wrongly closed by SetProgress")
	}

	// 2. Ordinary Node progress update (wasNeedsInput=false -> !NeedsInput) MUST leave blocked item OPEN.
	work2 := work1
	work2.State = protocol.ProjectTaskWorkInProgress
	work2.Detail = "50% migrated"
	work2.Revision = 2
	work2.UpdatedAt = 2000
	_, item, _, err = store.ImportNodeWorkDetailed(node, work2)
	if err != nil {
		t.Fatal(err)
	}
	if !isOpen(leadBlk.ID) {
		t.Fatal("lead-raised task-linked blocked item was wrongly closed by ordinary Node progress update")
	}

	// 3. Task enters NeedsInput (rev 3), then NeedsInput transitions true -> false (rev 4) -> CLOSES blocked item!
	work3 := work1
	work3.State = protocol.ProjectTaskWorkNeedsInput
	work3.Detail = "Which vault namespace?"
	work3.Revision = 3
	work3.UpdatedAt = 3000
	_, item, _, err = store.ImportNodeWorkDetailed(node, work3)
	if err != nil {
		t.Fatal(err)
	}
	if !isOpen(leadBlk.ID) {
		t.Fatal("lead-raised task-linked blocked item was wrongly closed when entering NeedsInput")
	}
	work4 := work1
	work4.State = protocol.ProjectTaskWorkInProgress
	work4.Detail = "Resumed with prod vault"
	work4.Revision = 4
	work4.UpdatedAt = 4000
	_, item, _, err = store.ImportNodeWorkDetailed(node, work4)
	if err != nil {
		t.Fatal(err)
	}
	if isOpen(leadBlk.ID) {
		t.Fatal("task-linked blocked item stayed open after NeedsInput transitioned true -> false")
	}

	// 4. New lead-raised blocked item stays open on progress, then closes on formal delivery!
	leadBlk2, _, _, err := store.UpsertEscalation(InboxItem{
		Key: "staging-approval", Kind: InboxBlocked, Project: proj, Item: item.ID, Session: leadSess,
		Title: "Staging sign-off", Body: "Need staging approval.", CreatedAt: 4500,
	})
	if err != nil {
		t.Fatal(err)
	}
	work5 := work1
	work5.State = protocol.ProjectTaskWorkInProgress
	work5.Detail = "Running final dry-run"
	work5.Revision = 5
	work5.UpdatedAt = 5000
	_, item, _, err = store.ImportNodeWorkDetailed(node, work5)
	if err != nil {
		t.Fatal(err)
	}
	if !isOpen(leadBlk2.ID) {
		t.Fatal("leadBlk2 closed by ordinary Node progress update")
	}
	work6 := work1
	work6.State = protocol.ProjectTaskWorkSubmitted
	work6.Detail = "Migration delivered and verified"
	work6.Revision = 6
	work6.UpdatedAt = 6000
	_, item, _, err = store.ImportNodeWorkDetailed(node, work6)
	if err != nil {
		t.Fatal(err)
	}
	if isOpen(leadBlk2.ID) {
		t.Fatal("leadBlk2 stayed open after delivery")
	}

	// 4b. On an already-InReview card, non-transition edits (Edit/SetProgress) and
	// ignored/fenced non-delivery Node progress updates MUST NOT close a task-linked blocked item!
	leadBlkInRev, _, _, err := store.UpsertEscalation(InboxItem{
		Key: "release-window", Kind: InboxBlocked, Project: proj, Item: item.ID, Session: leadSess,
		Title: "Need release freeze sign-off", Body: "Waiting before accept.", CreatedAt: 6100,
	})
	if err != nil {
		t.Fatal(err)
	}
	item, err = store.Edit(item.ID, item.Revision, Draft{
		Title: item.Title, Description: "Updated release notes", Project: item.Project, Owner: item.Owner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !isOpen(leadBlkInRev.ID) {
		t.Fatal("leadBlkInRev was wrongly closed by Edit on already-InReview card")
	}
	work7 := work1
	work7.State = protocol.ProjectTaskWorkInProgress
	work7.Detail = "Ignored post-delivery chatter"
	work7.Revision = 7
	work7.UpdatedAt = 6200
	_, item, _, err = store.ImportNodeWorkDetailed(node, work7)
	if err != nil {
		t.Fatal(err)
	}
	if !isOpen(leadBlkInRev.ID) {
		t.Fatal("leadBlkInRev was wrongly closed by non-delivery Node update on already-InReview card")
	}

	// 5. Return to InProgress closes leadBlkInRev; raise blocked item, Move(Done) closes it.
	item, err = store.Return(item.ID, item.Revision, "Add rollback docs")
	if err != nil {
		t.Fatal(err)
	}
	if isOpen(leadBlkInRev.ID) {
		t.Fatal("leadBlkInRev stayed open after Return")
	}
	leadBlk3, _, _, err := store.UpsertEscalation(InboxItem{
		Key: "doc-review", Kind: InboxBlocked, Project: proj, Item: item.ID, Session: leadSess,
		Title: "Need doc link", Body: "Waiting on wiki URL.", CreatedAt: 6500,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Move(item.ID, item.Revision, Done); err != nil {
		t.Fatal(err)
	}
	if isOpen(leadBlk3.ID) {
		t.Fatal("leadBlk3 stayed open after Move(Done)")
	}
}

func TestReview6PostReportWithSnapshotDoesNotSkipConcurrentChanges(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{6, 1}
	sess := protocol.SessionID{0x61}
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)

	if _, err := store.SaveCharter(Charter{Project: proj, Lead: LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	card1, err := store.Create(Draft{Node: node, Project: proj, Title: "Initial task", Owner: "self"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := store.UpsertEscalation(InboxItem{
		Key: "before-snap", Kind: InboxDecision, Project: proj, Session: sess, Title: "Before snapshot", CreatedAt: now.UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	// Capture digest snapshot (N, M) before concurrent changes arrive.
	digest1, err := store.BuildProjectDigest(node, proj, 0, 0, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	snapN := digest1.RecordCursor
	snapM := digest1.InboxCursor
	if err := store.SavePendingBriefWake(PendingBriefWake{
		Project: proj, EventID: "ev-snap-1", RecordCursor: snapN, InboxCursor: snapM, CreatedAt: now.UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	// Concurrent delivery (record N+1) and escalation (inbox M+1) arrive while brief turn runs.
	card1, err = store.Move(card1.ID, card1.Revision, InProgress)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Deliver(card1.ID, card1.Revision, "Delivered concurrently"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := store.UpsertEscalation(InboxItem{
		Key: "concurrent-esc", Kind: InboxDecision, Project: proj, Session: sess, Title: "Concurrent escalation", CreatedAt: now.Add(time.Second).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	// Post brief using the captured snapshot.
	_, ch, _, _, skipped, err := store.PostReportWithSnapshot(Report{
		Project: proj, Kind: ReportKindBrief, Health: HealthOnTrack, Summary: "Snapshot brief", Session: sess, At: now.Add(2 * time.Second).UnixMilli(),
	}, true, &BriefCursorSnapshot{RecordCursor: snapN, InboxCursor: snapM}, "ev-snap-1", "brief")
	if err != nil || skipped {
		t.Fatalf("PostReportWithSnapshot = (skipped=%v, err=%v)", skipped, err)
	}
	if ch.Cursor != snapN || ch.InboxCursor != snapM {
		t.Fatalf("cursors jumped past snapshot: got (%d, %d), want (%d, %d)", ch.Cursor, ch.InboxCursor, snapN, snapM)
	}
	if handled, err := store.HasWakeHandled("ev-snap-1", "brief"); err != nil || !handled {
		t.Fatalf("HasWakeHandled = (%v, %v); want true", handled, err)
	}
	if _, found, err := store.LookupPendingBriefWake(proj, "ev-snap-1", protocol.TurnID{}); err != nil || found {
		t.Fatalf("consumed PendingBriefWake still present: found=%v err=%v", found, err)
	}

	// Next digest built from ch.Cursor/ch.InboxCursor MUST see HasChanges == true!
	digest2, err := store.BuildProjectDigest(node, proj, ch.Cursor, ch.InboxCursor, time.Hour, now.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if !digest2.HasChanges || len(digest2.RecentRecords) == 0 || len(digest2.NewInbox) == 0 {
		t.Fatalf("next digest missed concurrent changes: %+v", digest2)
	}
}

func TestReview8aCompleteCorruptEntryTolerance(t *testing.T) {
	profile := t.TempDir()
	path := filepath.Join(profile, storeFilename)
	node := protocol.NodeID{1}
	projOK := protocol.ProjectID{8, 1}
	projBad := protocol.ProjectID{8, 2}
	sess := protocol.SessionID{0x81}
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	raw := storeData{
		Version: storeVersion,
		Items: []Item{
			{ID: 1, Revision: 1, CreatedAt: 100, UpdatedAt: 100, Title: "Board survives", Status: Todo, Node: node, Project: projOK},
			{ID: 2, Revision: 1, CreatedAt: 100, UpdatedAt: 100, Title: "Second card", Status: Todo, Node: node, Project: projOK},
		},
		Charters: []Charter{
			{Project: projOK, Revision: 1, Lead: LeadBot, Autonomy: AutonomyPropose, LeadGeneration: 2},
			{Project: projOK, Revision: 2, Lead: LeadBot, Autonomy: AutonomyAct},      // duplicate project charter
			{Project: projBad, Revision: 1, Lead: "bogus", Autonomy: AutonomyPropose}, // corrupt lead
		},
		LeadGenerations: map[string]uint64{
			"not-a-project-id": 5,
			projBad.String():   0,
		},
		DigestConfig: &OwnerDigestConfig{
			Revision: 1, Enabled: true, Hour: 99, Minute: 0, Weekdays: []int{1}, // corrupt hour
		},
		WakeUsage: []ProjectWakeUsage{
			{Project: projOK, Day: now.UTC().Format("2006-01-02"), Count: 2},
			{Project: projOK, Day: now.UTC().Format("2006-01-02"), Count: 5}, // duplicate
			{Project: projBad, Day: "not-a-date", Count: -1},                 // corrupt
		},
		Minutes: []MeetingMinutes{
			{ID: 1, Session: sess, GroupKey: "sailry", Title: "Valid standup", Summary: "Synced.", State: MeetingMinutesPending, CreatedAt: 100},
			{ID: 1, Session: sess, GroupKey: "sailry", Title: "Dup standup", Summary: "Dup.", State: MeetingMinutesPending, CreatedAt: 100}, // duplicate ID
			{ID: 2, Session: sess, GroupKey: "sailry", Title: "   ", Summary: "Bad.", State: MeetingMinutesPending, CreatedAt: 100},         // corrupt blank title
		},
		NextMinutesID: 1, // corrupt counter (<= maxMinutesID 1)
		PendingBriefWakes: []PendingBriefWake{
			{Project: projOK, EventID: "ev-good", RecordCursor: 1, InboxCursor: 0, CreatedAt: 100},
			{Project: protocol.ProjectID{}, EventID: "ev-bad", CreatedAt: 100}, // corrupt zero project
		},
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewStore(profile)
	state, err := store.ReadCommandCenterState(now)
	if err != nil {
		t.Fatalf("corrupt entries failed store load: %v", err)
	}
	if len(state.Items) != 2 {
		t.Fatalf("expected 2 board items, got %d", len(state.Items))
	}
	if len(state.Charters) != 1 || state.Charters[0].Project != projOK {
		t.Fatalf("expected only valid charter for projOK, got %+v", state.Charters)
	}
	if state.DigestConfig.Enabled || state.DigestConfig.Hour != 0 || state.DigestConfig.Revision != 0 {
		t.Fatalf("expected corrupt DigestConfig reset to zero value, got %+v", state.DigestConfig)
	}
	if state.WakeUsage[projOK] != 2 || len(state.WakeUsage) != 1 {
		t.Fatalf("expected only valid wake usage surviving, got %+v", state.WakeUsage)
	}
	if len(state.Minutes) != 1 || state.Minutes[0].Title != "Valid standup" {
		t.Fatalf("expected only valid meeting minutes surviving, got %+v", state.Minutes)
	}

	// Subsequent mutations (saving new digest config, saving new minutes) succeed cleanly.
	if _, err := store.SaveOwnerDigestConfig(OwnerDigestConfig{Enabled: true, Hour: 9, Minute: 0, Weekdays: []int{1}}, 0); err != nil {
		t.Fatalf("SaveOwnerDigestConfig after reset failed: %v", err)
	}
	savedMin, err := store.SaveMeetingMinutes(MeetingMinutes{
		Session: sess, GroupKey: "sailry", Title: "Next meeting", Summary: "All good.",
	})
	if err != nil || savedMin.ID <= 1 {
		t.Fatalf("SaveMeetingMinutes after counter repair = (%+v, %v)", savedMin, err)
	}
}

func TestReviewHeartbeatAdvancePastSelfItemsRespectsConcurrentExternal(t *testing.T) {
	store := NewStore(t.TempDir())
	proj := protocol.ProjectID{9, 1}
	sess := protocol.SessionID{0x91}

	if _, err := store.SaveCharter(Charter{Project: proj, Lead: LeadBot, Heartbeat: 15}, 0); err != nil {
		t.Fatal(err)
	}
	// Self-generated item #1 with no concurrent external item -> cursor advances to #1.
	b1, _, _, err := store.UpsertTaskBlockedInbox(proj, 1, 1, sess, "Overdue 1", "Waiting", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AdvanceHeartbeatInboxPastSelfItems(proj, []uint64{b1.ID}); err != nil {
		t.Fatal(err)
	}
	ch, _, _ := store.ReadCharter(proj)
	if ch.HeartbeatInboxCursor != b1.ID {
		t.Fatalf("HeartbeatInboxCursor = %d; want %d", ch.HeartbeatInboxCursor, b1.ID)
	}

	// Concurrent external item #2 arrives BEFORE self-generated item #3 -> cursor MUST NOT skip #2!
	ext, _, _, err := store.UpsertEscalation(InboxItem{
		Key: "concurrent-ext", Kind: InboxDecision, Project: proj, Session: sess, Title: "External", CreatedAt: 2000,
	})
	if err != nil {
		t.Fatal(err)
	}
	b2, _, _, err := store.UpsertTaskBlockedInbox(proj, 2, 1, sess, "Overdue 2", "Waiting", 2100)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AdvanceHeartbeatInboxPastSelfItems(proj, []uint64{b2.ID}); err != nil {
		t.Fatal(err)
	}
	ch, _, _ = store.ReadCharter(proj)
	if ch.HeartbeatInboxCursor >= ext.ID {
		t.Fatalf("HeartbeatInboxCursor (%d) skipped concurrent external inbox item (%d)", ch.HeartbeatInboxCursor, ext.ID)
	}
}

func TestReviewBackfillReviewInboxRespectsClosedCanonicalAndLegacy(t *testing.T) {
	profile := t.TempDir()
	path := filepath.Join(profile, storeFilename)
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{0x0b, 0x01}
	role := protocol.RoleReference{ID: [16]byte{0x0b}, Revision: 1}
	child1 := protocol.SessionID{0xb1}

	raw := storeData{
		Version: storeVersion,
		Items: []Item{
			// Card 1: InReview workRev=4, previously dismissed under LEGACY key "review:1:4".
			{ID: 1, Revision: 2, CreatedAt: 100, UpdatedAt: 200, Title: "Legacy dismissed", Status: InReview, Delivery: "Done 1", WorkID: protocol.RequestID{1}, WorkRevision: 4, Assignment: child1, Node: node, Project: proj, Owner: "role:" + role.ID.String()},
			// Card 2: InReview workRev=2, previously resolved under LEGACY key "review:2:2".
			{ID: 2, Revision: 2, CreatedAt: 100, UpdatedAt: 200, Title: "Legacy resolved", Status: InReview, Delivery: "Done 2", WorkID: protocol.RequestID{2}, WorkRevision: 2, Node: node, Project: proj, Owner: "self"},
			// Card 3: Done with PendingDelivery workRev=3, previously dismissed under CANONICAL L3 key.
			{ID: 3, Revision: 3, CreatedAt: 100, UpdatedAt: 200, Title: "Canonical dismissed", Status: Done, PendingDelivery: "Late 3", WorkID: protocol.RequestID{3}, WorkRevision: 3, Node: node, Project: proj, Owner: "self"},
			// Card 4: InReview workRev=1, NEVER had a review item -> MUST be backfilled!
			{ID: 4, Revision: 2, CreatedAt: 100, UpdatedAt: 200, Title: "Needs backfill", Status: InReview, Delivery: "Done 4", WorkID: protocol.RequestID{4}, WorkRevision: 1, Node: node, Project: proj, Owner: "self"},
			// Card 5: InReview workRev=2, has an OPEN legacy pre-L3 review item -> MUST migrate to an OPEN canonical review item!
			{ID: 5, Revision: 2, CreatedAt: 100, UpdatedAt: 200, Title: "Open legacy review", Status: InReview, Delivery: "Done 5", WorkID: protocol.RequestID{5}, WorkRevision: 2, Node: node, Project: proj, Owner: "self"},
		},
		Inbox: []InboxItem{
			{ID: 1, Key: "review:1:4", Kind: InboxReview, Project: proj, Item: 1, Title: "Legacy dismissed", State: InboxDismissed, CreatedAt: 150, ResolvedAt: 180},
			{ID: 2, Key: "review:2:2", Kind: InboxReview, Project: proj, Item: 2, Title: "Legacy resolved", State: InboxResolved, CreatedAt: 150, ResolvedAt: 180},
			{ID: 3, Key: ReviewInboxKey(proj, 3, 3), Kind: InboxReview, Project: proj, Item: 3, Title: "Canonical dismissed", State: InboxDismissed, CreatedAt: 150, ResolvedAt: 180},
			{ID: 4, Key: "review:5:2", Kind: InboxReview, Project: proj, Item: 5, Title: "Open legacy review", State: InboxOpen, CreatedAt: 150},
		},
		NextInboxID: 5,
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewStore(profile)
	if err := store.BackfillReviewInbox(); err != nil {
		t.Fatalf("BackfillReviewInbox #1 failed: %v", err)
	}
	if err := store.BackfillReviewInbox(); err != nil {
		t.Fatalf("BackfillReviewInbox #2 failed: %v", err)
	}

	open, err := store.ListInbox(proj, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 2 {
		t.Fatalf("BackfillReviewInbox expected 2 open review items (card 4 backfilled + card 5 migrated), got %+v", open)
	}
	var gotCard4, gotCard5 bool
	for _, it := range open {
		if it.Kind != InboxReview {
			t.Fatalf("unexpected non-review open item: %+v", it)
		}
		switch it.Item {
		case 4:
			if it.Key == ReviewInboxKey(proj, 4, 1) {
				gotCard4 = true
			}
		case 5:
			if it.Key == ReviewInboxKey(proj, 5, 2) {
				gotCard5 = true
			}
		default:
			t.Fatalf("BackfillReviewInbox resurrected dismissed/resolved card #%d: %+v", it.Item, it)
		}
	}
	if !gotCard4 || !gotCard5 {
		t.Fatalf("expected canonical open review items for card 4 (%v) and migrated card 5 (%v); open=%+v", gotCard4, gotCard5, open)
	}

	// When card 1 is returned and delivers a NEW revision (workRev=5), a fresh review item IS created!
	card1, _, _ := store.Item(1)
	if _, err := store.Return(card1.ID, card1.Revision, "Fix edge case"); err != nil {
		t.Fatal(err)
	}
	newDelivery := protocol.ProjectTaskWork{
		ID: protocol.RequestID{1}, Project: proj, Worktree: protocol.WorktreeID{1}, Role: &role,
		Session: &child1, Title: "Legacy dismissed", Message: "Do", State: protocol.ProjectTaskWorkSubmitted,
		Detail: "Fixed edge case", Revision: 5, CreatedAt: 100, UpdatedAt: 500,
		ReportTurn: new(protocol.TurnID{9}), ReportTurnStartedAt: time.Now().Add(time.Minute).UnixMilli(),
	}
	if _, _, effect, err := store.ImportNodeWorkDetailed(node, newDelivery); err != nil || !effect.AppliedDelivery {
		t.Fatalf("new delivery on rev 5 failed: effect=%+v err=%v", effect, err)
	}
	openAfterNewRev, _ := store.ListInbox(proj, false)
	var foundCard1Rev5 bool
	for _, it := range openAfterNewRev {
		if it.Item == 1 && it.Kind == InboxReview && it.Key == ReviewInboxKey(proj, 1, 5) {
			foundCard1Rev5 = true
		}
	}
	if !foundCard1Rev5 {
		t.Fatalf("expected fresh review item for card 1 rev 5, got %+v", openAfterNewRev)
	}
}

type blockingFeedbackSink struct {
	started chan struct{}
	release chan struct{}
	calls   atomic.Int32
}

func (s *blockingFeedbackSink) EmitTaskFeedback(ctx context.Context, event protocol.TaskFeedbackEvent) error {
	if s.calls.Add(1) == 1 {
		close(s.started)
		<-s.release
	}
	return nil
}

var _ native.TaskEventSink = (*blockingFeedbackSink)(nil)

func TestStepAServiceHardeningInvariants(t *testing.T) {
	t.Run("subscribe callback runs outside store lock and backup created on corrupt record", func(t *testing.T) {
		profile := t.TempDir()
		store := NewStore(profile)
		var count atomic.Int32
		unsub := store.Subscribe(func() {
			// Must not deadlock when calling back into Store from subscriber.
			if _, err := store.List(); err != nil {
				t.Errorf("store.List inside subscriber failed: %v", err)
			}
			count.Add(1)
		})
		defer unsub()
		if _, err := store.Create(Draft{Title: "First"}); err != nil {
			t.Fatal(err)
		}
		if count.Load() != 1 {
			t.Fatalf("subscriber count = %d, want 1", count.Load())
		}

		// Write valid store with one corrupt charter so validateCommandCenter drops it
		// and creates a .corrupt.* backup without touching the source file.
		corruptRaw := storeData{
			Version: storeVersion,
			Items:   []Item{},
			Charters: []Charter{
				{Project: protocol.ProjectID{9}, Revision: 0, Lead: LeadBot}, // invalid rev 0
			},
		}
		rawBytes, _ := json.Marshal(corruptRaw)
		storePath := filepath.Join(profile, storeFilename)
		if err := os.WriteFile(storePath, rawBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		charters, err := NewStore(profile).ListCharters()
		if err != nil || len(charters) != 0 {
			t.Fatalf("ListCharters = %+v, %v", charters, err)
		}
		backups, _ := filepath.Glob(storePath + ".corrupt.*")
		if len(backups) != 1 {
			t.Fatalf("expected 1 corrupt backup file, got %v", backups)
		}
	})

	t.Run("charter and digest preserve runtime fields unconditionally and bind does not bump revision", func(t *testing.T) {
		store := NewStore(t.TempDir())
		proj := protocol.ProjectID{0x77, 1}
		c, err := store.SaveCharter(Charter{Project: proj, Lead: "bot:default", Health: HealthOffTrack, Status: "spoofed", Cursor: 99}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if c.Lead != LeadBot || c.Health != HealthUnknown || c.Status != "" || c.Cursor != 0 {
			t.Fatalf("create did not strip runtime fields / normalize bot:default: %+v", c)
		}
		s1 := protocol.SessionID{1}
		if _, err := store.BindCharterSession(proj, s1); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := store.PostReport(Report{Project: proj, Kind: ReportKindUpdate, Health: HealthOnTrack, Summary: "OK", Session: s1}, true); err != nil {
			t.Fatal(err)
		}
		if _, err := store.AdvanceCharterHeartbeatCursors(proj, 5, 6, 7); err != nil {
			t.Fatal(err)
		}
		c2, err := store.SaveCharter(Charter{
			Project: proj, Lead: LeadBot, Goal: "Updated goal",
			Health: HealthOffTrack, Status: "overwrite", Cursor: 1, HeartbeatTriageCursor: 999,
		}, c.Revision)
		if err != nil {
			t.Fatal(err)
		}
		if c2.Health != HealthOnTrack || c2.Status != "OK" || c2.HeartbeatTriageCursor != 7 || c2.Session != s1 {
			t.Fatalf("update did not unconditionally preserve runtime fields: %+v", c2)
		}

		cfg, err := store.SaveOwnerDigestConfig(OwnerDigestConfig{Enabled: true, Hour: 8, Minute: 0}, 0)
		if err != nil {
			t.Fatal(err)
		}
		bound, err := store.BindOwnerDigestSession(protocol.SessionID{}, protocol.SessionID{2})
		if err != nil {
			t.Fatal(err)
		}
		if bound.Revision != cfg.Revision {
			t.Fatalf("BindOwnerDigestSession bumped revision: got %d want %d", bound.Revision, cfg.Revision)
		}
	})

	t.Run("dismissed triage tombstone prevents resurrection and open cap prunes oldest", func(t *testing.T) {
		store := NewStore(t.TempDir())
		node := protocol.NodeID{1}
		proj := protocol.ProjectID{0x78, 1}
		// Seed MaxProjectTriageItems + 5 items (first 2 dismissed -> evicted by nonOpen first, must record tombstone).
		drafts := make([]TriageItem, 0, MaxProjectTriageItems+5)
		for i := 1; i <= MaxProjectTriageItems+5; i++ {
			drafts = append(drafts, TriageItem{
				Ref: protocol.ExternalRef{
					Provider: "sentry", Kind: "issue",
					ID: fmt.Sprintf("sentry-%d", i), Key: fmt.Sprintf("SENTRY-%d", i), Revision: "rev-1",
				},
				Title:     fmt.Sprintf("Err %d", i),
				UpdatedAt: int64(1000 + i),
			})
		}
		inserted, err := store.UpsertTriageItems(node, proj, "sentry-1", drafts[:2], 1000)
		if err != nil || len(inserted) != 2 {
			t.Fatalf("seed 2 = %d, %v", len(inserted), err)
		}
		var dismissedDraft []TriageItem
		for _, d := range drafts[:2] {
			if d.Ref.ID == inserted[0].Ref.ID {
				dismissedDraft = []TriageItem{d}
			}
		}
		if _, err := store.DismissTriageItem(proj, inserted[0].ID); err != nil {
			t.Fatal(err)
		}
		// Now insert MaxProjectTriageItems+3 open items -> pushes dismissed item out while tombstoning it,
		// AND enforces MaxProjectTriageItems total even if open items > MaxProjectTriageItems.
		if _, err := store.UpsertTriageItems(node, proj, "sentry-1", drafts[2:], 2000); err != nil {
			t.Fatal(err)
		}
		all, err := store.ListTriageItems(proj, true)
		if err != nil || len(all) != MaxProjectTriageItems {
			t.Fatalf("triage total = %d, %v (want %d)", len(all), err, MaxProjectTriageItems)
		}
		// Re-polling the dismissed Sentry item with same Revision must NOT resurrect it.
		resurrected, err := store.UpsertTriageItems(node, proj, "sentry-1", dismissedDraft, 3000)
		if err != nil || len(resurrected) != 0 {
			t.Fatalf("dismissed tombstoned item resurrected: %+v, %v", resurrected, err)
		}
	})

	t.Run("feedback dispatcher suppresses concurrent in-flight duplicate delivery", func(t *testing.T) {
		sink := &blockingFeedbackSink{started: make(chan struct{}), release: make(chan struct{})}
		d := NewFeedbackDispatcher(sink)
		ev := protocol.TaskFeedbackEvent{
			Key: "k1", Kind: protocol.TaskFeedbackDelivered, Node: protocol.NodeID{1}, Title: "Done", At: 100,
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _ = d.Emit(t.Context(), ev) }()
		<-sink.started
		go func() { defer wg.Done(); _ = d.Emit(t.Context(), ev) }()
		time.Sleep(15 * time.Millisecond)
		close(sink.release)
		wg.Wait()
		if sink.calls.Load() != 1 {
			t.Fatalf("expected 1 sink delivery, got %d", sink.calls.Load())
		}
	})

	t.Run("bots cap for non-local user and delivery version increments", func(t *testing.T) {
		store := NewStore(t.TempDir())
		remoteUser := protocol.UserID{0x55}
		for i := 0; i < maxBotsPerNonLocalUser; i++ {
			if _, err := store.SaveBot(Bot{Name: fmt.Sprintf("Bot %d", i), Owner: remoteUser}, 0); err != nil {
				t.Fatalf("bot %d create failed: %v", i, err)
			}
		}
		if _, err := store.SaveBot(Bot{Name: "One Too Many", Owner: remoteUser}, 0); err == nil {
			t.Fatal("expected per-non-local-user bot cap error")
		}
		item, err := store.Create(Draft{Title: "Deliverable", Owner: "self"})
		if err != nil {
			t.Fatal(err)
		}
		item, err = store.Move(item.ID, item.Revision, InProgress)
		if err != nil {
			t.Fatal(err)
		}
		item, err = store.Deliver(item.ID, item.Revision, "v1")
		if err != nil || item.DeliveryVersion != 1 {
			t.Fatalf("DeliveryVersion = %d, %v", item.DeliveryVersion, err)
		}
	})
}
