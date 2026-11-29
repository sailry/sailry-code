package assistant

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestStoreMigratesV2ToV3Losslessly(t *testing.T) {
	profile := t.TempDir()
	path := filepath.Join(profile, storeFilename)
	node := protocol.NodeID{1}
	project := protocol.ProjectID{2}
	session := protocol.SessionID{3}

	v2 := storeData{
		Version: 2,
		Items: []Item{
			{ID: 1, Revision: 1, CreatedAt: 100, UpdatedAt: 100, Title: "V2 card", Status: Todo, Node: node, Project: project},
		},
		Records: []TaskRecord{
			{ItemID: 1, Revision: 1, At: 100, Kind: RecordCreated, Status: Todo},
		},
		Charters: []Charter{
			{Project: project, Revision: 1, Lead: LeadBot, Goal: "Preserve v2 charter", Autonomy: AutonomyPropose, Heartbeat: 30},
		},
		Reports: []Report{
			{ID: 1, Project: project, Kind: ReportKindBrief, Health: HealthOnTrack, Summary: "All green", Session: session, At: 200},
		},
		Inbox: []InboxItem{
			{ID: 1, Key: "brief:v2", Kind: InboxBrief, Project: project, Report: 1, Title: "All green", State: InboxOpen, CreatedAt: 200},
		},
		NextReportID: 2,
		NextInboxID:  2,
	}
	rawV2, err := json.Marshal(v2)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, rawV2, 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewStore(profile)
	state, err := store.ReadCommandCenterState(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Items) != 1 || len(state.Charters) != 1 || len(state.Reports) != 1 || len(state.Inbox) != 1 {
		t.Fatalf("v2 data mismatch on read: %+v", state)
	}
	if state.Charters[0].EffectiveDailyWakeLimit() != DefaultProjectDailyWakeLimit || !state.Charters[0].HeartbeatEnabled() {
		t.Fatalf("unexpected v2 charter defaults: %+v", state.Charters[0])
	}
	// Read-only call must NOT modify v2 file on disk.
	onDisk, err := os.ReadFile(path)
	if err != nil || string(onDisk) != string(rawV2) {
		t.Fatalf("read-only access modified v2 store on disk")
	}

	// Next write upgrades to v3 losslessly.
	if _, err := store.SaveOwnerDigestConfig(OwnerDigestConfig{Enabled: true, Hour: 9, Minute: 0, Timezone: "UTC"}, 0); err != nil {
		t.Fatal(err)
	}
	var hdr struct {
		Version int `json:"version"`
	}
	rawV3, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(rawV3, &hdr) != nil || hdr.Version != storeVersion {
		t.Fatalf("expected upgraded version %d, got %d (err=%v)", storeVersion, hdr.Version, err)
	}
	reloaded, err := NewStore(profile).ReadCommandCenterState(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Charters) != 1 || reloaded.Charters[0].Goal != "Preserve v2 charter" ||
		len(reloaded.Reports) != 1 || len(reloaded.Inbox) != 1 || !reloaded.DigestConfig.Enabled {
		t.Fatalf("v2->v3 reload lost data: %+v", reloaded)
	}
}

func TestCharterDailyWakeLimitBoundsAndWakeBudgetLifecycle(t *testing.T) {
	store := NewStore(t.TempDir())
	proj := protocol.ProjectID{42}

	if _, err := store.SaveCharter(Charter{Project: proj, Lead: LeadBot, DailyWakeLimit: -1}, 0); err == nil {
		t.Fatal("accepted negative DailyWakeLimit")
	}
	if _, err := store.SaveCharter(Charter{Project: proj, Lead: LeadBot, DailyWakeLimit: MaxProjectDailyWakeLimit + 1}, 0); err == nil {
		t.Fatal("accepted DailyWakeLimit > MaxProjectDailyWakeLimit")
	}

	charter, err := store.SaveCharter(Charter{Project: proj, Lead: LeadBot, Heartbeat: 30, DailyWakeLimit: 2}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if charter.EffectiveDailyWakeLimit() != 2 || !charter.HeartbeatEnabled() {
		t.Fatalf("unexpected charter: %+v", charter)
	}

	day1 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	allowed, newlyReserved, used, limit, err := store.ReserveProjectWakeBudget(proj, day1, "ev-1")
	if err != nil || !allowed || !newlyReserved || used != 1 || limit != 2 {
		t.Fatalf("reserve #1 = (%v,%v,%d,%d,%v)", allowed, newlyReserved, used, limit, err)
	}
	// Idempotent replay of ev-1 does not double-count and reports newlyReserved=false.
	allowed, newlyReserved, used, limit, err = store.ReserveProjectWakeBudget(proj, day1, "ev-1")
	if err != nil || !allowed || newlyReserved || used != 1 || limit != 2 {
		t.Fatalf("idempotent replay = (%v,%v,%d,%d,%v)", allowed, newlyReserved, used, limit, err)
	}
	allowed, newlyReserved, used, limit, err = store.ReserveProjectWakeBudget(proj, day1, "ev-2")
	if err != nil || !allowed || !newlyReserved || used != 2 || limit != 2 {
		t.Fatalf("reserve #2 = (%v,%v,%d,%d,%v)", allowed, newlyReserved, used, limit, err)
	}
	// Third distinct event hits cap.
	allowed, newlyReserved, used, limit, err = store.ReserveProjectWakeBudget(proj, day1, "ev-3")
	if err != nil || allowed || newlyReserved || used != 2 || limit != 2 {
		t.Fatalf("reserve #3 over cap = (%v,%v,%d,%d,%v); want allowed=false", allowed, newlyReserved, used, limit, err)
	}
	// Releasing ev-2 frees 1 slot.
	if err := store.ReleaseProjectWakeBudget(proj, day1, "ev-2"); err != nil {
		t.Fatal(err)
	}
	u, lim, err := store.ProjectWakeUsageToday(proj, day1)
	if err != nil || u != 1 || lim != 2 {
		t.Fatalf("after release usage = (%d,%d,%v); want (1,2,nil)", u, lim, err)
	}
	allowed, newlyReserved, used, _, err = store.ReserveProjectWakeBudget(proj, day1, "ev-3")
	if err != nil || !allowed || !newlyReserved || used != 2 {
		t.Fatalf("reserve after release = (%v,%v,%d,%v)", allowed, newlyReserved, used, err)
	}

	// Control-char event key normalizes identically on reserve and release.
	dayNext := day1.AddDate(0, 0, 1)
	allowed, newlyReserved, used, _, err = store.ReserveProjectWakeBudget(proj, dayNext, "bad\x00key")
	if err != nil || !allowed || !newlyReserved || used != 1 {
		t.Fatalf("control-char key reserve = (%v,%v,%d,%v)", allowed, newlyReserved, used, err)
	}
	if err := store.ReleaseProjectWakeBudget(proj, dayNext, "bad\x00key"); err != nil {
		t.Fatal(err)
	}
	if u, _, _ := store.ProjectWakeUsageToday(proj, dayNext); u != 0 {
		t.Fatalf("control-char key release left count=%d; want 0", u)
	}

	// Next UTC day resets budget and prunes entries older than 30 days.
	allowed, newlyReserved, used, _, err = store.ReserveProjectWakeBudget(proj, dayNext, "ev-next")
	if err != nil || !allowed || !newlyReserved || used != 1 {
		t.Fatalf("next day reserve = (%v,%v,%d,%v)", allowed, newlyReserved, used, err)
	}
	dayFuture := day1.AddDate(0, 0, 40)
	if _, _, _, _, err := store.ReserveProjectWakeBudget(proj, dayFuture, "ev-future"); err != nil {
		t.Fatal(err)
	}
	oldUsage, err := store.ReadWakeUsageForDay(day1)
	if err != nil || oldUsage[proj] != 0 {
		t.Fatalf("expected old wake usage pruned, got %+v (%v)", oldUsage, err)
	}
}

func TestOwnerDigestConfigAndChangePrecheck(t *testing.T) {
	store := NewStore(t.TempDir())
	projA := protocol.ProjectID{1}
	projSecret := protocol.ProjectID{2}

	// Save config with default daily weekdays when omitted.
	saved, err := store.SaveOwnerDigestConfig(OwnerDigestConfig{
		Enabled: true, Hour: 8, Minute: 30, Timezone: "UTC",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Revision != 1 || !saved.Enabled || !slices.Equal(saved.Weekdays, []int{1, 2, 3, 4, 5, 6, 7}) {
		t.Fatalf("saved digest config = %+v", saved)
	}
	if _, err := store.SaveOwnerDigestConfig(OwnerDigestConfig{Enabled: false}, 0); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale revision err = %v; want ErrRevisionConflict", err)
	}
	if _, err := store.SaveOwnerDigestConfig(OwnerDigestConfig{Enabled: true, Hour: 24}, saved.Revision); err == nil {
		t.Fatal("accepted invalid hour 24")
	}

	// No chartered projects => HasChanges == false.
	allowed := map[protocol.ProjectID]string{projA: "Alpha"}
	summary, err := store.CheckOwnerDigestChanges(allowed)
	if err != nil || summary.HasChanges || summary.ProjectCount != 0 {
		t.Fatalf("empty summary = %+v, %v", summary, err)
	}

	// Add chartered projA and unauthorized projSecret.
	if _, err := store.SaveCharter(Charter{Project: projA, Lead: LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveCharter(Charter{Project: projSecret, Lead: LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	// Report only on unauthorized projSecret does NOT trigger HasChanges for allowed={projA}.
	if _, _, _, err := store.PostReport(Report{Project: projSecret, Kind: ReportKindUpdate, Summary: "Secret"}, false); err != nil {
		t.Fatal(err)
	}
	summary, err = store.CheckOwnerDigestChanges(allowed)
	if err != nil || summary.HasChanges {
		t.Fatalf("unauthorized report triggered digest: %+v, %v", summary, err)
	}

	// Report on authorized projA triggers HasChanges.
	rep, _, _, err := store.PostReport(Report{Project: projA, Kind: ReportKindUpdate, Summary: "Alpha green"}, false)
	if err != nil {
		t.Fatal(err)
	}
	summary, err = store.CheckOwnerDigestChanges(allowed)
	if err != nil || !summary.HasChanges || summary.NewReportCount != 1 || summary.MaxReportID != rep.ID {
		t.Fatalf("expected HasChanges after report: %+v, %v", summary, err)
	}

	// Advancing cursor clears HasChanges until a new report or open inbox item arrives.
	if _, err := store.AdvanceOwnerDigestCursor(summary.MaxReportID, summary.MaxInboxID, 1000); err != nil {
		t.Fatal(err)
	}
	summary, err = store.CheckOwnerDigestChanges(allowed)
	if err != nil || summary.HasChanges {
		t.Fatalf("expected HasChanges=false after advancing cursor: %+v, %v", summary, err)
	}

	// New open inbox item triggers HasChanges again.
	inb, _, err := store.UpsertInboxItem(InboxItem{
		Key: "dec:1", Kind: InboxDecision, Project: projA, Title: "Ship today?",
	})
	if err != nil {
		t.Fatal(err)
	}
	summary, err = store.CheckOwnerDigestChanges(allowed)
	if err != nil || !summary.HasChanges || summary.NewInboxCount != 1 || summary.MaxInboxID != inb.ID {
		t.Fatalf("expected HasChanges after new open inbox item: %+v, %v", summary, err)
	}
}

func TestMeetingMinutesSaveConfirmAndDismiss(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{2}
	sess := protocol.SessionID{3}

	// 1. Saving meeting minutes NEVER auto-creates board items.
	saved, err := store.SaveMeetingMinutes(MeetingMinutes{
		Session:   sess,
		GroupKey:  "sailry",
		Title:     "Q4 Launch Sync",
		Summary:   "Aligned on API freeze and load testing.",
		Decisions: []string{"Freeze schema Friday"},
		Todos: []ProposedTodo{
			{Title: "Run load test", Description: "Verify 1k RPS", Project: proj, Owner: "self"},
			{Title: "Write rollout doc", Description: "Include rollback steps"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved.ID != 1 || saved.State != MeetingMinutesPending || len(saved.Todos) != 2 || saved.Todos[0].ID != 1 || saved.Todos[1].ID != 2 {
		t.Fatalf("unexpected saved minutes: %+v", saved)
	}
	items, err := store.List()
	if err != nil || len(items) != 0 {
		t.Fatalf("SaveMeetingMinutes must NOT auto-create board items, got %+v (%v)", items, err)
	}

	// 2. Confirming ONLY todo #2 creates exactly 1 board item using defaultProject.
	confirmed, created, err := store.ConfirmMeetingMinutes(saved.ID, node, []uint64{2}, proj, "local-user")
	if err != nil {
		t.Fatal(err)
	}
	if confirmed.State != MeetingMinutesConfirmed || len(created) != 1 || created[0].Title != "Write rollout doc" ||
		created[0].Project != proj || created[0].Session != sess || confirmed.Todos[1].CreatedItemID != created[0].ID ||
		confirmed.Todos[0].CreatedItemID != 0 {
		t.Fatalf("unexpected confirm result: minutes=%+v created=%+v", confirmed, created)
	}
	// Second confirm fails with ErrRevisionConflict.
	if _, _, err := store.ConfirmMeetingMinutes(saved.ID, node, []uint64{1}, proj, "local-user"); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("re-confirm err = %v; want ErrRevisionConflict", err)
	}

	// 3. Dismissing marks dismissed without creating any board items.
	saved2, err := store.SaveMeetingMinutes(MeetingMinutes{
		Session: sess,
		Title:   "Brainstorm",
		Summary: "No action needed.",
		Todos:   []ProposedTodo{{Title: "Optional idea"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	dismissed, err := store.DismissMeetingMinutes(saved2.ID)
	if err != nil || dismissed.State != MeetingMinutesDismissed {
		t.Fatalf("dismissed = %+v, %v", dismissed, err)
	}
	items, err = store.List()
	if err != nil || len(items) != 1 {
		t.Fatalf("dismiss created unexpected items: %+v (%v)", items, err)
	}
}

func TestBuildProjectDigestFailedStartsAndActionableSignals(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{10}

	// Quiet board: owned todo only -> HasActionableSignals() == false.
	owned, err := store.Create(Draft{Node: node, Project: proj, Title: "Owned task", Owner: "self"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.UnixMilli(owned.UpdatedAt).Add(5 * time.Minute)
	digest, err := store.BuildProjectDigest(node, proj, 0, 0, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if digest.HasActionableSignals() || len(digest.FailedStarts) != 0 {
		t.Fatalf("expected no actionable signals on quiet owned board, got %+v", digest)
	}

	// Record a failed start via BeginStart -> ClearStart.
	roleID := protocol.NewRoleID()
	workKey := protocol.NewRequestID()
	startReq := protocol.Request{
		ID:      protocol.NewRequestID(),
		Version: 1,
		Target:  node,
		Command: protocol.Command{
			Kind: "start_project_task",
			Data: &protocol.StartProjectTaskInput{
				Task:    &workKey,
				Project: proj,
				Title:   owned.Title,
				Message: "Do work",
				Role:    &protocol.RoleReference{ID: roleID, Revision: 1},
			},
		},
	}
	ownerKey := "role:" + roleID.String()
	pending, err := store.BeginStart(owned.ID, owned.Revision, Draft{Node: node, Project: proj, Owner: ownerKey}, workKey, startReq)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ClearStart(pending.ID, pending.PendingStart); err != nil {
		t.Fatal(err)
	}

	digest, err = store.BuildProjectDigest(node, proj, 0, 0, time.Hour, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !digest.HasActionableSignals() || len(digest.FailedStarts) != 1 || digest.FailedStarts[0].ID != owned.ID {
		t.Fatalf("expected failed start actionable signal, got %+v", digest)
	}
}
