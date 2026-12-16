package tasks

import (
	"errors"
	"testing"
	"time"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestPluginIntakeProjectScope(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	primary, second, node := protocol.ProjectID{1}, protocol.ProjectID{2}, protocol.NodeID{1}
	src, err := store.SaveProjectSource(ProjectSource{Project: primary, AdditionalProjects: []protocol.ProjectID{second}, Kind: SourceKindPlugin, PackageID: "acme.tickets", Target: "support", SubscriptionContact: LeadDefaultGroup, Enabled: true}, 0)
	if err != nil || !src.TaskSource() {
		t.Fatalf("binding %+v: %v", src, err)
	}
	if (ProjectSource{Kind: SourceKindPlugin, TargetRecipient: LeadDefaultGroup}).TaskSource() {
		t.Fatal("chat binding listed as a task source")
	}
	report := SourceReport{SourceID: src.ID, EventID: "push-1", ExternalID: "ticket-8", Title: "Checkout failed"}
	now := time.Now().UnixMilli()
	receipt, err := store.IngestSourceReport(node, src, report, false, now)
	if err != nil || receipt.Triage == 0 {
		t.Fatalf("report %+v: %v", receipt, err)
	}
	if replay, err := store.IngestSourceReport(node, src, report, false, now+1); err != nil || replay != receipt {
		t.Fatalf("replay %+v: %v", replay, err)
	}
	inbox, err := store.ListInbox(primary, false)
	if err != nil || len(inbox) != 1 || inbox[0].Recipient != LeadDefaultGroup {
		t.Fatalf("routing %+v: %v", inbox, err)
	}
	promote := func(ids ...protocol.ProjectID) ([]Item, error) {
		_, cards, err := store.PromoteToProjects(primary, receipt.Triage, node, ids, "self", "user", "Checkout", 0)
		return cards, err
	}
	for _, ids := range [][]protocol.ProjectID{nil, {primary, primary}, {primary, {3}}} {
		if _, err := promote(ids...); err == nil {
			t.Fatalf("accepted targets %+v", ids)
		}
	}
	if cards, err := store.List(); err != nil || len(cards) != 0 {
		t.Fatalf("partial promotion %v: %v", cards, err)
	}
	cards, err := promote(primary, second)
	if err != nil || len(cards) != 2 || cards[0].Project != primary || cards[1].Project != second || cards[0].ID == cards[1].ID {
		t.Fatalf("split %+v: %v", cards, err)
	}
	for _, card := range cards {
		if card.Status != Todo || card.ExternalRefs.Len() != 1 || card.Title != "Checkout" {
			t.Fatalf("bad card %+v", card)
		}
	}
	if _, err := promote(primary); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("second promotion: %v", err)
	}
	if restored, err := NewStore(dir).List(); err != nil || len(restored) != 2 {
		t.Fatalf("stored %v: %v", restored, err)
	}
	report.EventID, report.ExternalID = "push-2", "ticket-9"
	receipt, err = store.IngestSourceReport(node, src, report, false, now+2)
	if err != nil {
		t.Fatal(err)
	}
	_, linked, err := store.PromoteToProjects(primary, receipt.Triage, node, []protocol.ProjectID{second}, "", "user", "", cards[1].ID)
	if err != nil || len(linked) != 1 || linked[0].ID != cards[1].ID || linked[0].ExternalRefs.Len() != 2 {
		t.Fatalf("link %+v: %v", linked, err)
	}
}

func TestSourceBatchHonorsBindingAndManualDecisions(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	project := protocol.ProjectID{2}
	src, err := store.SaveProjectSource(ProjectSource{Project: project, Kind: SourceKindPlugin, PackageID: "acme.shop", Target: "bugs", Mode: SourceSmart, SubscriptionContact: LeadDefaultGroup, Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var ids []uint64
	for _, name := range []string{"Cart", "Invoice", "Delivery"} {
		receipt, err := store.IngestSourceReport(node, src, SourceReport{SourceID: src.ID, EventID: name, ExternalID: name, Title: name}, false, time.Now().UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, receipt.Triage)
	}
	if _, err := store.DismissTriageItem(project, ids[1]); err != nil {
		t.Fatal(err)
	}
	stale := src
	src.Enabled = false
	src, err = store.SaveProjectSource(src, src.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if made, err := store.RouteFeedback(stale, node, ids...); err != nil || len(made) != 0 {
		t.Fatalf("stale poll dispatched: %v %v", made, err)
	}
	src.Enabled = true
	src, err = store.SaveProjectSource(src, src.Revision)
	if err != nil {
		t.Fatal(err)
	}
	made, err := store.RouteFeedback(src, node, append(ids, ids[0])...)
	if err != nil || len(made) != 2 {
		t.Fatalf("wrong batch %v %v", made, err)
	}
	if replay, err := store.RouteFeedback(src, node, ids...); err != nil || len(replay) != 0 {
		t.Fatalf("replay: %v %v", replay, err)
	}
	inbox, err := store.ListInbox(project, false)
	if err != nil || len(inbox) != 2 || !inbox[0].SourceStart() || !inbox[1].SourceStart() {
		t.Fatalf("pending %v %v", inbox, err)
	}
}
