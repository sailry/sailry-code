package assistant

import (
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestReconcileClosedTriageItems(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	proj, _ := protocol.ParseProjectID("01960000-0000-7000-8000-000000000002")

	ref1 := protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "owner/repo#1"}
	ref2 := protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "owner/repo#2"}
	if _, err := store.UpsertTriageItems(node, proj, "src-1", []TriageItem{
		{Ref: ref1, Title: "Still open"},
		{Ref: ref2, Title: "Closed upstream"},
	}, 1000); err != nil {
		t.Fatalf("UpsertTriageItems: %v", err)
	}

	openKeys := map[string]bool{externalRefMatchKey(ref1): true}
	closed, err := store.ReconcileClosedTriageItems(proj, "src-1", openKeys, 2000)
	if err != nil {
		t.Fatalf("ReconcileClosedTriageItems: %v", err)
	}
	if closed != 1 {
		t.Fatalf("expected 1 closed item, got %d", closed)
	}

	openItems, err := store.ListTriageItems(proj, false)
	if err != nil {
		t.Fatalf("ListTriageItems: %v", err)
	}
	if len(openItems) != 1 || openItems[0].Ref.ID != ref1.ID {
		t.Fatalf("expected only ref1 open, got %+v", openItems)
	}
}

func TestApplyProjectSourcePollResultReconciledAndWaitingCounts(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{0x12, 1}
	acct := protocol.ConnectorAccountID{0x34}

	src, err := store.SaveProjectSource(ProjectSource{
		Project:       proj,
		Kind:          SourceKindGitHubRepo,
		Account:       acct,
		Owner:         "acme",
		Repo:          "api",
		IncludeIssues: true,
		Enabled:       true,
	}, 0)
	if err != nil {
		t.Fatalf("SaveProjectSource: %v", err)
	}
	ref1 := protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "acme/api#1"}
	ref2 := protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "acme/api#2"}
	if _, ok, err := store.ApplyProjectSourcePollResultReconciled(node, src, SourceCursor{ETag: "v1"}, []TriageItem{
		{Ref: ref1, Title: "Issue 1"},
		{Ref: ref2, Title: "Issue 2"},
	}, true, 1000); err != nil || !ok {
		t.Fatalf("poll 1: ok=%v err=%v", ok, err)
	}
	sources, _ := store.ListProjectSources(proj)
	if _, ok, err := store.ApplyProjectSourcePollResultReconciled(node, sources[0], SourceCursor{ETag: "v2"}, []TriageItem{
		{Ref: ref1, Title: "Issue 1"},
	}, true, 2000); err != nil || !ok {
		t.Fatalf("poll 2: ok=%v err=%v", ok, err)
	}
	openTriage, err := store.ListTriageItems(proj, false)
	if err != nil || len(openTriage) != 1 || openTriage[0].Ref.ID != ref1.ID {
		t.Fatalf("openTriage after single-lock reconcile = %+v, %v", openTriage, err)
	}

	propSess := protocol.SessionID{0x51}
	counts := ComputeContactWaitingCounts(
		node,
		[]Item{
			{ID: 1, Node: node, Project: proj, Status: InReview, Owner: "role:r1", PreReviewStatus: PreReviewPending},
			{ID: 2, Node: node, Project: proj, Status: InReview, Owner: "role:r1", PreReviewStatus: PreReviewPassed, OwnerAsk: "Confirm merge"},
			{ID: 3, Node: node, Project: proj, Status: InProgress, SourceGroup: "team:t1", Owner: "role:r1", NeedsInput: "Which env?"},
		},
		[]Charter{{Project: proj, Lead: LeadBot}},
		[]WaitingProposal{
			{Project: proj, Session: propSess},
			{Project: proj, Session: propSess}, // deduplicated by Session
		},
		[]InboxItem{
			{ID: 1, Kind: InboxReview, State: InboxOpen, Project: proj, Item: 2},                               // already counted via item 2
			{ID: 2, Kind: InboxReview, State: InboxOpen, Project: proj, Item: 1},                               // no OwnerAsk -> skipped
			{ID: 3, Kind: InboxApproval, State: InboxOpen, Project: proj, Session: propSess},                   // in proposalSessions -> skipped
			{ID: 4, Kind: InboxBrief, State: InboxOpen, Project: proj},                                         // brief -> skipped
			{ID: 5, Kind: InboxDecision, State: InboxOpen, Recipient: "team:t1", Title: "External member msg"}, // counted for team:t1
		},
		[]TriageItem{
			{ID: 1, Project: proj, Status: TriageOpen},
			{ID: 2, Project: proj, Status: TriageOpen}, // 1 per project
		},
	)
	if counts["role:r1"] != 1 || counts["team:t1"] != 2 || counts[LeadBot] != 2 {
		t.Fatalf("unexpected ComputeContactWaitingCounts: %+v", counts)
	}
}

func TestNeedsOwnerActionAndWaitingCountsNonDeskLateDeliveryAndProposalRecipient(t *testing.T) {
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{2}
	uncharteredProj := protocol.ProjectID{3}
	propRoleSess := protocol.SessionID{0x61}

	if NormalizeContactKey("sailry") != LeadBot || NormalizeContactKey("bot:default") != LeadBot {
		t.Fatalf("NormalizeContactKey(sailry/default) failed")
	}
	if NormalizeContactKey("self") != "" || NormalizeContactKey(OwnerModel) != "" {
		t.Fatalf("NormalizeContactKey(self/model) should be empty")
	}
	if NormalizeContactKey(" role:r2 ") != "role:r2" || NormalizeContactKey("team:t2") != "team:t2" {
		t.Fatalf("NormalizeContactKey(role/team) failed")
	}

	nonDeskModel := Item{ID: 10, Node: node, Project: proj, Status: InReview, Owner: OwnerModel}
	nonDeskSelf := Item{ID: 11, Node: node, Project: uncharteredProj, Status: InReview, Owner: "self"}
	donePendingDelivery := Item{ID: 12, Node: node, Project: proj, Status: Done, Owner: "role:r2", PendingDelivery: "Hotfix v2 ready"}
	doneClean := Item{ID: 13, Node: node, Project: proj, Status: Done, Owner: "role:r2"}

	if !nonDeskModel.NeedsOwnerAction() || !nonDeskSelf.NeedsOwnerAction() {
		t.Fatalf("expected non-desk InReview tasks to require owner action")
	}
	if !donePendingDelivery.NeedsOwnerAction() || doneClean.NeedsOwnerAction() {
		t.Fatalf("expected Done task with PendingDelivery (and only with PendingDelivery) to require owner action")
	}

	counts := ComputeContactWaitingCounts(
		node,
		[]Item{nonDeskModel, nonDeskSelf, donePendingDelivery, doneClean},
		[]Charter{{Project: proj, Lead: LeadBot}},
		[]WaitingProposal{
			{Project: proj, Session: propRoleSess, Recipient: "role:r3"},
		},
		[]InboxItem{
			// Linked to nonDeskModel (already counted on LeadBot via Charter) -> deduplicated.
			{ID: 20, Kind: InboxReview, State: InboxOpen, Project: proj, Item: nonDeskModel.ID, Recipient: LeadBot},
			// Linked to nonDeskSelf on uncharteredProj with explicit Recipient -> counted via InboxReview NeedsOwnerReview().
			{ID: 21, Kind: InboxReview, State: InboxOpen, Project: uncharteredProj, Item: nonDeskSelf.ID, Recipient: LeadBot},
			// Linked to doneClean (NeedsOwnerReview() == false) -> ignored.
			{ID: 22, Kind: InboxReview, State: InboxOpen, Project: proj, Item: doneClean.ID, Recipient: "role:r2"},
		},
		nil,
	)
	if counts[LeadBot] != 2 || counts["role:r2"] != 1 || counts["role:r3"] != 1 {
		t.Fatalf("unexpected counts for non-desk/pending-delivery/proposal-recipient: %+v", counts)
	}
}
