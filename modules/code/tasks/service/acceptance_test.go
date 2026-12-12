package tasks

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestDeliveryCheckCommands(t *testing.T) {
	raw := "  go test ./...\r\n\n tool 'two words' \"a b\" ''"
	got, err := AcceptanceArgv(raw)
	if err != nil || !reflect.DeepEqual(got, [][]string{{"go", "test", "./..."}, {"tool", "two words", "a b", ""}}) {
		t.Fatalf("argv: %q %v", got, err)
	}
	if AcceptanceRuleHash(raw) != AcceptanceRuleHash(strings.ReplaceAll(raw, "\r", "")) || AcceptanceRuleHash(" ") != "" {
		t.Fatal("normalization mismatch")
	}
	for _, bad := range []string{"git && exit", "a | b", "a\x00b", "'", "'' arg", strings.Repeat("git\n", 9), strings.Repeat("x", 4097)} {
		if _, err := AcceptanceArgv(bad); err == nil {
			t.Fatal("accepted invalid check")
		}
	}
}

func TestDeliveryChecksBlockOnlyFailedBatchMember(t *testing.T) {
	store := NewStore(t.TempDir())
	project := protocol.ProjectID{1}
	ch, err := store.SaveCharter(Charter{Project: project, AcceptanceCommands: "go test ./..."}, 0)
	if err != nil {
		t.Fatal(err)
	}
	hash := AcceptanceRuleHash(ch.AcceptanceCommands)
	add := func(title string) Item {
		it, err := store.Create(Draft{Project: project, Title: title, Owner: "role:lead"})
		if err != nil {
			t.Fatal(err)
		}
		it, err = store.AttachOrchestration(it.ID, "checks", BatchGoalReview, "")
		if err != nil {
			t.Fatal(err)
		}
		it, err = store.StartTurnReview(it.ID, it.Revision, title)
		if err != nil {
			t.Fatal(err)
		}
		return it
	}
	a, b := add("A"), add("B")
	if _, _, err := store.CompletePreReviewOutcomeWithDelta(a.ID, a.Revision, "Done", "done", ""); !errors.Is(err, ErrAcceptanceRequired) {
		t.Fatalf("unchecked completion: %v", err)
	}
	check := func(it Item, state string) Item {
		running, _, err := store.StartAcceptance(t.Context(), it, hash)
		if err != nil {
			t.Fatal(err)
		}
		result := running.Acceptance
		result.State = state
		result.Detail = state
		result.Commit = strings.Repeat("a", 40)
		done, _, err := store.FinishAcceptance(t.Context(), running, result)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.FinishAcceptance(t.Context(), running, result); !errors.Is(err, ErrRevisionConflict) {
			t.Fatalf("duplicate completion: %v", err)
		}
		return done
	}
	a = check(a, "failed")
	if _, ready, err := store.BatchReadyForSynthesis("checks"); err != nil || ready {
		t.Fatalf("premature batch %v", err)
	}
	b = check(b, "passed")
	if _, ready, err := store.BatchReadyForSynthesis("checks"); err != nil || !ready {
		t.Fatalf("batch stalled %v", err)
	}
	items, _, err := store.CompleteBatchSynthesisWithDelta("checks", "Report", "done", "", nil)
	if err != nil || len(items) != 2 || items[0].Status != InReview || items[0].OwnerAsk != "failed" || items[1].Status != Done {
		t.Fatalf("batch completion: %v %#v", err, items)
	}
	retried := check(items[0], "passed")
	if retried.ID != a.ID || retried.Delivery != a.Delivery || retried.BatchID != "" || retried.PreReviewStatus != PreReviewPending {
		t.Fatal("unexpected retry")
	}
	ch.AcceptanceCommands = "go vet ./..."
	if _, err := store.SaveCharter(ch, ch.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Accept(retried.ID, retried.Revision, "ok"); !errors.Is(err, ErrAcceptanceRequired) {
		t.Fatalf("stale rules accepted: %v", err)
	}
}

func TestPeerReviewAndRecheckKeepTheSameDelivery(t *testing.T) {
	store := NewStore(t.TempDir())
	ch, err := store.SaveCharter(Charter{Project: protocol.ProjectID{1}, AcceptanceCommands: "go test ./..."}, 0)
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.Create(Draft{Project: ch.Project, Title: "Verify", Owner: "role:lead"})
	if err != nil {
		t.Fatal(err)
	}
	item, err = store.AttachOrchestration(item.ID, "checks", BatchGoalReview, protocol.RoleID{2}.String())
	if err != nil {
		t.Fatal(err)
	}
	item, err = store.StartTurnReview(item.ID, item.Revision, "Ready")
	if err != nil {
		t.Fatal(err)
	}
	check := func(card Item, state string) Item {
		t.Helper()
		running, _, err := store.StartAcceptance(t.Context(), card, AcceptanceRuleHash(ch.AcceptanceCommands))
		if err != nil || !store.AcceptanceCurrent(running) {
			t.Fatalf("check did not start: %+v %v", running.Acceptance, err)
		}
		result := running.Acceptance
		result.State, result.Detail, result.Commit = state, state, "checked"
		done, _, err := store.FinishAcceptance(t.Context(), running, result)
		if err != nil {
			t.Fatal(err)
		}
		return done
	}
	passed := check(item, "passed")
	approved, err := store.RecordPeerReviewPassed(passed.ID, passed.Revision, passed.DeliverySequence(), "Reviewed")
	if err != nil || !approved.HasDeliveryProof(AcceptanceRuleHash(ch.AcceptanceCommands)) {
		t.Fatalf("peer review discarded the current proof: %+v %v", approved.Acceptance, err)
	}
	ch.AcceptanceCommands = "go vet ./..."
	ch, err = store.SaveCharter(ch, ch.Revision)
	if err != nil {
		t.Fatal(err)
	}
	failed := check(approved, "failed")
	items, _, err := store.CompleteBatchSynthesisWithDelta(failed.BatchID, "Summary", "done", "", nil)
	if err != nil || len(items) != 1 {
		t.Fatalf("batch: %v", err)
	}
	retried := check(items[0], "passed")
	if retried.BatchID != "" || retried.DeliveryVersion != approved.DeliveryVersion || retried.NeedsPeerReview() {
		t.Fatal("retry reopened the batch or the completed peer review")
	}
}
