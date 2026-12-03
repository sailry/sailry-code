package assistant

import (
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestFeedbackSummaryWaitsUntilTheOwnerWritesToTheLead(t *testing.T) {
	store := NewStore(t.TempDir())
	led, other := protocol.ProjectID{1}, protocol.ProjectID{2}
	for _, project := range []protocol.ProjectID{led, other} {
		if _, err := store.SaveCharter(Charter{Project: project, Lead: LeadBot}, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.MarkFeedbackSummary(led, 42); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkFeedbackSummary(other, 43); err != nil {
		t.Fatal(err)
	}
	saved, _, _ := store.ReadCharter(led)
	if saved.FeedbackSummaryAt != 42 {
		t.Fatalf("summary time = %d, want 42", saved.FeedbackSummaryAt)
	}
	// Editing the charter keeps the pending summary.
	saved.Goal = "Ship"
	if saved, err := store.SaveCharter(saved, saved.Revision); err != nil || saved.FeedbackSummaryAt != 42 {
		t.Fatalf("edit dropped the summary: %+v, %v", saved, err)
	}
	if err := store.ClearFeedbackSummaries("team:someone-else"); err != nil {
		t.Fatal(err)
	}
	if saved, _, _ := store.ReadCharter(led); saved.FeedbackSummaryAt != 42 {
		t.Fatal("another contact's reply answered this lead's summary")
	}
	if err := store.ClearFeedbackSummaries(LeadBot); err != nil {
		t.Fatal(err)
	}
	for _, project := range []protocol.ProjectID{led, other} {
		if saved, _, _ := store.ReadCharter(project); saved.FeedbackSummaryAt != 0 {
			t.Fatalf("project %v still waits after the owner replied", project)
		}
	}
}
