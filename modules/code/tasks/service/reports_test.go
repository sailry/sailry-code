package tasks

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestPostReportBriefAndUpdateLifecycle(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	project := protocol.ProjectID{1}
	session := protocol.SessionID{2}

	// Posting without a charter fails.
	if _, _, _, err := store.PostReport(Report{
		Project: project, Kind: ReportKindUpdate, Summary: "No charter",
	}, false); !errors.Is(err, ErrCharterNotFound) {
		t.Fatalf("report without charter err = %v; want ErrCharterNotFound", err)
	}

	charter, err := store.SaveCharter(Charter{Project: project, Lead: LeadBot}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Draft{Project: project, Title: "Task 1", Owner: "self"}); err != nil {
		t.Fatal(err)
	}

	// Update report with advanceCursor=false updates health/status without inbox brief or cursor advance.
	upd, ch1, inbox1, err := store.PostReport(Report{
		Project: project,
		Kind:    ReportKindUpdate,
		Health:  HealthAtRisk,
		Summary: "CI flaky on macOS\nInvestigating test retries.",
		Done:    []string{"Merged auth fix", "  "},
		Doing:   []string{"Triage CI"},
		Risks:   []string{"Flaky runner"},
		Next:    []string{"Pin runner image"},
		Items:   []uint64{1, 1},
		Session: session,
		At:      1000,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if upd.ID != 1 || !slices.Equal(upd.Done, []string{"Merged auth fix"}) || !slices.Equal(upd.Items, []uint64{1}) {
		t.Fatalf("update report = %+v", upd)
	}
	if inbox1 != nil {
		t.Fatalf("update report unexpectedly created inbox item: %+v", inbox1)
	}
	if ch1.Revision != charter.Revision || ch1.Health != HealthAtRisk || ch1.Status != "CI flaky on macOS" ||
		ch1.StatusAt != 1000 || ch1.Cursor != 0 {
		t.Fatalf("charter after update = %+v", ch1)
	}

	// Brief report with advanceCursor=true creates InboxBrief and advances cursor without bumping config Revision (L10).
	brief, ch2, inbox2, err := store.PostReport(Report{
		Project: project,
		Kind:    ReportKindBrief,
		Health:  HealthUnknown, // Preserves existing charter health.
		Summary: "Daily brief: all clear\nDetails follow.",
		Session: session,
		At:      2000,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if brief.ID != 2 || ch2.Revision != ch1.Revision || ch2.Health != HealthAtRisk ||
		ch2.Status != "Daily brief: all clear" || ch2.StatusAt != 2000 || ch2.Cursor != 1 {
		t.Fatalf("brief=%+v charter=%+v", brief, ch2)
	}
	wantKey := fmt.Sprintf("brief:%s:%d", project.String(), brief.ID)
	if inbox2 == nil || inbox2.Kind != InboxBrief || inbox2.Key != wantKey || inbox2.Report != brief.ID ||
		inbox2.Session != session || inbox2.Title != "Daily brief: all clear" || inbox2.Body != brief.Summary ||
		inbox2.State != InboxOpen {
		t.Fatalf("brief inbox item = %+v", inbox2)
	}

	// ListReports returns newest first, supports limit and project filtering.
	otherProject := protocol.ProjectID{9}
	if _, err := store.SaveCharter(Charter{Project: otherProject, Lead: LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	r3, _, _, err := store.PostReport(Report{
		Project: otherProject, Kind: ReportKindUpdate, Health: HealthOnTrack, Summary: "Other project", At: 1500,
	}, false)
	if err != nil {
		t.Fatal(err)
	}

	reloaded := NewStore(profile)
	all, err := reloaded.ListReports(protocol.ProjectID{}, 0)
	if err != nil || len(all) != 3 || all[0].ID != brief.ID || all[1].ID != r3.ID || all[2].ID != upd.ID {
		t.Fatalf("all reports = %+v, %v", all, err)
	}
	scoped, err := reloaded.ListReports(project, 1)
	if err != nil || len(scoped) != 1 || scoped[0].ID != brief.ID {
		t.Fatalf("scoped limited reports = %+v, %v", scoped, err)
	}
}

func TestStructuredBriefStillNotifiesWithPlaceholderSummary(t *testing.T) {
	store := NewStore(t.TempDir())
	project := protocol.ProjectID{1}
	if _, err := store.SaveCharter(Charter{Project: project, Lead: LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	report, _, item, err := store.PostReport(Report{
		Project: project, Kind: ReportKindBrief, Summary: NoChangeBriefSummary,
		Risks: []string{"Review pending"},
	}, true)
	if err != nil || item == nil || item.Report != report.ID || report.IsUnchangedBrief() {
		t.Fatalf("structured brief lost its inbox item: %+v, %v", item, err)
	}
}

func TestPostReportPruningPerProjectAndMonotonicIDs(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	pA := protocol.ProjectID{1}
	pB := protocol.ProjectID{2}
	if _, err := store.SaveCharter(Charter{Project: pA, Lead: LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveCharter(Charter{Project: pB, Lead: LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, _, _, err := store.PostReport(Report{
			Project: pB, Kind: ReportKindUpdate, Summary: fmt.Sprintf("B-%d", i+1), At: int64(100 + i),
		}, false); err != nil {
			t.Fatal(err)
		}
	}
	var lastID uint64
	for i := 0; i < 205; i++ {
		r, _, _, err := store.PostReport(Report{
			Project: pA, Kind: ReportKindUpdate, Summary: fmt.Sprintf("A-%d", i+1), At: int64(1000 + i),
		}, false)
		if err != nil {
			t.Fatal(err)
		}
		if r.ID <= lastID {
			t.Fatalf("report ID not monotonic: %d <= %d", r.ID, lastID)
		}
		lastID = r.ID
	}

	reloaded := NewStore(profile)
	listA, err := reloaded.ListReports(pA, 0)
	if err != nil || len(listA) != maxReportsPerProject {
		t.Fatalf("project A report count = %d (err=%v); want %d", len(listA), err, maxReportsPerProject)
	}
	if listA[0].Summary != "A-205" || listA[len(listA)-1].Summary != "A-6" {
		t.Fatalf("project A retained range = [%s .. %s]; want [A-205 .. A-6]", listA[0].Summary, listA[len(listA)-1].Summary)
	}
	listB, err := reloaded.ListReports(pB, 0)
	if err != nil || len(listB) != 3 {
		t.Fatalf("project B report count = %d (err=%v); want 3", len(listB), err)
	}
}

func TestPostReportValidationAndBounds(t *testing.T) {
	store := NewStore(t.TempDir())
	p := protocol.ProjectID{3}
	if _, err := store.SaveCharter(Charter{Project: p, Lead: LeadBot}, 0); err != nil {
		t.Fatal(err)
	}

	// Long multi-byte UTF-8 summary within 2 KiB truncates Status & Brief Title cleanly.
	utf8Summary := strings.Repeat("项目进展正常", 50) // 900 bytes
	_, ch, briefInbox, err := store.PostReport(Report{
		Project: p, Kind: ReportKindBrief, Health: HealthOnTrack, Summary: utf8Summary,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.Status) > maxCharterStatusBytes || !utf8.ValidString(ch.Status) {
		t.Fatalf("status invalid UTF-8 or over bound: len=%d", len(ch.Status))
	}
	if briefInbox == nil || len(briefInbox.Title) > maxInboxTitleBytes || !utf8.ValidString(briefInbox.Title) {
		t.Fatalf("brief inbox title invalid UTF-8 or over bound: %+v", briefInbox)
	}

	tooMany := make([]string, maxReportListItems+1)
	for i := range tooMany {
		tooMany[i] = "entry"
	}
	cases := []struct {
		name  string
		draft Report
	}{
		{"zero project", Report{Kind: ReportKindUpdate, Summary: "ok"}},
		{"invalid kind", Report{Project: p, Kind: "digest", Summary: "ok"}},
		{"invalid health", Report{Project: p, Kind: ReportKindUpdate, Health: Health("bad"), Summary: "ok"}},
		{"blank summary", Report{Project: p, Kind: ReportKindUpdate, Summary: " \n\t "}},
		{"summary > 2KiB", Report{Project: p, Kind: ReportKindUpdate, Summary: strings.Repeat("x", maxReportSummaryBytes+1)}},
		{"done > 20", Report{Project: p, Kind: ReportKindUpdate, Summary: "ok", Done: tooMany}},
		{"risk entry > 512B", Report{Project: p, Kind: ReportKindUpdate, Summary: "ok", Risks: []string{strings.Repeat("r", maxReportEntryBytes+1)}}},
		{"zero item ref", Report{Project: p, Kind: ReportKindUpdate, Summary: "ok", Items: []uint64{0}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, err := store.PostReport(tc.draft, false); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}
