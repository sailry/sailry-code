package assistant

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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
	if _, err := store.BindSailryChat(protocol.SessionID{}, protocol.SessionID{9}); err != nil {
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
	chat, err := NewStore(profile).ReadSailryChat()
	if err != nil || len(reloaded.Charters) != 1 || reloaded.Charters[0].Goal != "Preserve v2 charter" ||
		len(reloaded.Reports) != 1 || len(reloaded.Inbox) != 1 || chat.Session != (protocol.SessionID{9}) {
		t.Fatalf("v2->v3 reload lost data: %+v, %+v (%v)", reloaded, chat, err)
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

func TestRetiredDailyReportSettingsStillLoad(t *testing.T) {
	profile := t.TempDir()
	path := filepath.Join(profile, storeFilename)
	raw := []byte(`{"version":3,"items":[],"digest_config":{"revision":2,"enabled":true,"weekdays":[1,2],"hour":9,"timezone":"UTC","bot":"role:00000000-0000-0000-0000-000000000001","session":"01000000-0000-0000-0000-000000000000","last_report_id":4}}`)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(profile)
	chat, err := store.ReadSailryChat()
	if err != nil || chat.Session != (protocol.SessionID{1}) {
		t.Fatalf("retired settings broke the Sailry pointer: %+v (%v)", chat, err)
	}
	if _, err := store.BindSailryChat(protocol.SessionID{9}, protocol.SessionID{2}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("rebinding from a stale session = %v; want ErrRevisionConflict", err)
	}
	if _, err := store.BindSailryChat(protocol.SessionID{1}, protocol.SessionID{2}); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Chat map[string]any `json:"digest_config"`
	}
	if err := json.Unmarshal(written, &stored); err != nil || len(stored.Chat) != 2 || stored.Chat["session"] != (protocol.SessionID{2}).String() {
		t.Fatalf("the next write kept retired settings: %s (%v)", written, err)
	}
}

func TestHistoricalMeetingMinutesAreReadOnly(t *testing.T) {
	store := NewStore(t.TempDir())
	project := protocol.ProjectID{2}
	session := protocol.SessionID{3}
	minutes := MeetingMinutes{
		ID: 7, Session: session, GroupKey: "sailry", State: MeetingMinutesPending,
		Title: "Q4 Launch Sync", Summary: "Aligned on load testing.", Decisions: []string{"Freeze schema Friday"},
		Todos: []ProposedTodo{{ID: 1, Title: "Run load test", Project: project}},
	}
	seedLegacyWork(t, store, storeData{Minutes: []MeetingMinutes{minutes}, NextMinutesID: 8})
	if _, err := store.SaveMeetingMinutes(minutes); !errors.Is(err, errHistoricalMinutes) {
		t.Fatalf("new group minutes were accepted: %v", err)
	}
	if _, _, err := store.ConfirmMeetingMinutes(minutes.ID, protocol.NodeID{1}, []uint64{1}, project, "local-user"); !errors.Is(err, errHistoricalMinutes) {
		t.Fatalf("confirmed read-only group minutes: %v", err)
	}
	if _, err := store.DismissMeetingMinutes(minutes.ID); !errors.Is(err, errHistoricalMinutes) {
		t.Fatalf("dismissed read-only group minutes: %v", err)
	}
	records, err := store.ListMeetingMinutes(session, true)
	if err != nil || len(records) != 1 || records[0].State != MeetingMinutesPending || records[0].Title != minutes.Title ||
		len(records[0].Todos) != 1 || records[0].Todos[0] != minutes.Todos[0] {
		t.Fatalf("historical minutes %+v, %v", records, err)
	}
	items, err := store.List()
	if err != nil || len(items) != 0 {
		t.Fatalf("retired proposal created board cards %+v, %v", items, err)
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
