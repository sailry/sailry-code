package assistant

import (
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestValidLead(t *testing.T) {
	for _, valid := range []string{
		"bot",
		"team:01234567-89ab-cdef-0123-456789abcdef",
		"role:reviewer",
		"team:ops_1",
	} {
		if !ValidLead(valid) {
			t.Errorf("ValidLead(%q) = false; want true", valid)
		}
	}
	for _, invalid := range []string{
		"",
		"self",
		"model",
		"group:0123456789abcdef0123456789abcdef",
		"team:",
		"role:",
		"team:a:b",
		"team:a b",
		"role:a\tb",
		"role:a\x00b",
		" bot ",
		"other:123",
	} {
		if ValidLead(invalid) {
			t.Errorf("ValidLead(%q) = true; want false", invalid)
		}
	}
}

func TestCharterCRUDRevisionAndLeadChange(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	var notifications atomic.Int32
	t.Cleanup(store.Subscribe(func() { notifications.Add(1) }))

	project := protocol.ProjectID{1}
	if _, ok, err := store.ReadCharter(project); err != nil || ok {
		t.Fatalf("missing charter = %v, %v; want false, nil", ok, err)
	}
	if _, ok, err := store.ReadCharter(protocol.ProjectID{}); err != nil || ok {
		t.Fatalf("zero project read = %v, %v; want false, nil", ok, err)
	}

	// Create with default autonomy and unsorted weekdays.
	created, err := store.SaveCharter(Charter{
		Project:      project,
		Lead:         "team:alpha",
		LeadRevision: 3,
		Goal:         "  Keep CI green  ",
		Brief: BriefSchedule{
			Enabled:  true,
			Weekdays: []int{5, 1, 3, 2, 4},
			Hour:     9,
			Minute:   30,
			Timezone: "UTC",
		},
		Heartbeat: 30,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if created.Revision != 1 || created.Autonomy != AutonomyPropose || created.Goal != "Keep CI green" ||
		created.Lead != "team:alpha" || created.LeadRevision != 3 || created.UpdatedAt <= 0 ||
		!slices.Equal(created.Brief.Weekdays, []int{1, 2, 3, 4, 5}) {
		t.Fatalf("created charter = %+v", created)
	}
	if notifications.Load() != 1 {
		t.Fatalf("notifications = %d; want 1", notifications.Load())
	}

	// Creating again with expectedRevision 0 conflicts.
	if _, err := store.SaveCharter(Charter{Project: project, Lead: LeadBot}, 0); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("duplicate create err = %v; want ErrRevisionConflict", err)
	}

	// Bind session idempotently without bumping config Revision, and reject conflicting session.
	s1 := protocol.SessionID{10}
	bound, err := store.BindCharterSession(project, s1)
	if err != nil || bound.Session != s1 || bound.Revision != created.Revision {
		t.Fatalf("bind session = %+v, %v", bound, err)
	}
	notifsAfterBind := notifications.Load()
	sameBind, err := store.BindCharterSession(project, s1)
	if err != nil || sameBind.Session != s1 || sameBind.Revision != bound.Revision {
		t.Fatalf("idempotent bind = %+v, %v", sameBind, err)
	}
	if notifications.Load() != notifsAfterBind {
		t.Fatalf("idempotent bind triggered notification")
	}
	if _, err := store.BindCharterSession(project, protocol.SessionID{11}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("conflicting bind err = %v; want ErrRevisionConflict", err)
	}

	// Seed Health/Status/Cursor via a report without bumping config Revision (L10).
	if _, err := store.Create(Draft{Project: project, Title: "Seed task"}); err != nil {
		t.Fatal(err)
	}
	_, afterReport, _, err := store.PostReport(Report{
		Project: project,
		Kind:    ReportKindUpdate,
		Health:  HealthOnTrack,
		Summary: "All systems nominal",
		Session: s1,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if afterReport.Revision != created.Revision || afterReport.Health != HealthOnTrack || afterReport.Status != "All systems nominal" || afterReport.Cursor != 1 {
		t.Fatalf("charter after report = %+v", afterReport)
	}

	// Update goal/autonomy with SAME lead using pre-report Revision (no conflict!) preserves status fields.
	updated, err := store.SaveCharter(Charter{
		Project:      project,
		Lead:         "team:alpha",
		LeadRevision: 4,
		Goal:         "Ship v1",
		Autonomy:     AutonomyObserve,
		Brief:        BriefSchedule{Enabled: false},
		Heartbeat:    0,
	}, created.Revision)
	if err != nil {
		t.Fatal(err)
	}
	// Now stale revision update fails.
	if _, err := store.SaveCharter(Charter{Project: project, Lead: "team:alpha", Goal: "Stale"}, created.Revision); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale update err = %v; want ErrRevisionConflict", err)
	}
	if updated.Revision != afterReport.Revision+1 || updated.Session != s1 ||
		updated.Health != HealthOnTrack || updated.Status != "All systems nominal" ||
		updated.StatusAt != afterReport.StatusAt || updated.Cursor != 1 ||
		updated.Autonomy != AutonomyObserve || updated.Brief.Enabled {
		t.Fatalf("same-lead update = %+v", updated)
	}

	// Changing Lead clears Session while preserving Health/Status/StatusAt/Cursor.
	leadChanged := updated
	leadChanged.Lead = "role:release"
	leadChanged.LeadRevision = 7
	reassigned, err := store.SaveCharter(leadChanged, updated.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if reassigned.Session != (protocol.SessionID{}) {
		t.Fatalf("changing lead retained old session: %+v", reassigned.Session)
	}
	if reassigned.Lead != "role:release" || reassigned.LeadRevision != 7 ||
		reassigned.Health != HealthOnTrack || reassigned.Status != "All systems nominal" ||
		reassigned.StatusAt != afterReport.StatusAt || reassigned.Cursor != 1 {
		t.Fatalf("lead change lost preserved fields: %+v", reassigned)
	}

	// Reload from fresh handle and verify ListCharters/ReadCharter.
	reloaded := NewStore(profile)
	list, err := reloaded.ListCharters()
	if err != nil || len(list) != 1 || list[0].Project != project || list[0].Lead != "role:release" {
		t.Fatalf("reloaded charters = %+v, %v", list, err)
	}
	got, ok, err := reloaded.ReadCharter(project)
	if err != nil || !ok || got.Revision != reassigned.Revision {
		t.Fatalf("ReadCharter = %+v, %v, %v", got, ok, err)
	}

	// DeleteCharter checks revision and removes charter.
	if err := store.DeleteCharter(project, 0); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("delete rev 0 err = %v; want ErrRevisionConflict", err)
	}
	if err := store.DeleteCharter(project, reassigned.Revision-1); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("delete stale rev err = %v; want ErrRevisionConflict", err)
	}
	if err := store.DeleteCharter(project, reassigned.Revision); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := reloaded.ReadCharter(project); err != nil || ok {
		t.Fatalf("deleted charter still present: ok=%v err=%v", ok, err)
	}
	if err := store.DeleteCharter(project, 1); !errors.Is(err, ErrCharterNotFound) {
		t.Fatalf("delete missing err = %v; want ErrCharterNotFound", err)
	}
}

func TestCharterValidationAndBounds(t *testing.T) {
	store := NewStore(t.TempDir())
	p := protocol.ProjectID{9}

	// Exact boundary values succeed.
	if _, err := store.SaveCharter(Charter{
		Project:   p,
		Lead:      LeadBot,
		Goal:      strings.Repeat("a", maxCharterGoalBytes),
		Autonomy:  AutonomyAct,
		Heartbeat: maxCharterHeartbeat,
		Brief:     BriefSchedule{Enabled: true, Weekdays: []int{1, 7}, Hour: 23, Minute: 59, Timezone: "Asia/Shanghai"},
	}, 0); err != nil {
		t.Fatalf("valid boundary charter rejected: %v", err)
	}

	p2 := protocol.ProjectID{10}
	cases := []struct {
		name  string
		draft Charter
	}{
		{"zero project", Charter{Lead: LeadBot}},
		{"invalid lead", Charter{Project: p2, Lead: "self"}},
		{"goal too large", Charter{Project: p2, Lead: LeadBot, Goal: strings.Repeat("a", maxCharterGoalBytes+1)}},
		{"invalid autonomy", Charter{Project: p2, Lead: LeadBot, Autonomy: Autonomy("yolo")}},
		{"invalid health", Charter{Project: p2, Lead: LeadBot, Health: Health("green")}},
		{"status too large", Charter{Project: p2, Lead: LeadBot, Status: strings.Repeat("s", maxCharterStatusBytes+1)}},
		{"negative heartbeat", Charter{Project: p2, Lead: LeadBot, Heartbeat: -1}},
		{"heartbeat > 1440", Charter{Project: p2, Lead: LeadBot, Heartbeat: 1441}},
		{"enabled brief no weekdays", Charter{Project: p2, Lead: LeadBot, Brief: BriefSchedule{Enabled: true, Hour: 9}}},
		{"brief weekday 0", Charter{Project: p2, Lead: LeadBot, Brief: BriefSchedule{Enabled: true, Weekdays: []int{0}}}},
		{"brief weekday 8", Charter{Project: p2, Lead: LeadBot, Brief: BriefSchedule{Enabled: true, Weekdays: []int{8}}}},
		{"brief duplicate weekday", Charter{Project: p2, Lead: LeadBot, Brief: BriefSchedule{Enabled: true, Weekdays: []int{1, 1}}}},
		{"brief hour 24", Charter{Project: p2, Lead: LeadBot, Brief: BriefSchedule{Enabled: true, Weekdays: []int{1}, Hour: 24}}},
		{"brief minute 60", Charter{Project: p2, Lead: LeadBot, Brief: BriefSchedule{Enabled: true, Weekdays: []int{1}, Minute: 60}}},
		{"brief invalid timezone", Charter{Project: p2, Lead: LeadBot, Brief: BriefSchedule{Enabled: true, Weekdays: []int{1}, Timezone: "Mars/Olympus"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := store.SaveCharter(tc.draft, 0); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}
