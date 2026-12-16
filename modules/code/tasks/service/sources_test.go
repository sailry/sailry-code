package tasks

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

func TestStoreP3SchemaV3ToV4LosslessMigration(t *testing.T) {
	profile := t.TempDir()
	path := filepath.Join(profile, storeFilename)
	proj := protocol.ProjectID{0x11, 0x22}
	acct := protocol.ConnectorAccountID{0x33, 0x44}
	v3JSON := fmt.Sprintf(`{"version":3,"items":[{"id":1,"revision":1,"title":"Existing card","status":"todo","project":%q,"target":""}],"charters":[{"project":%q,"revision":2,"lead":"bot","autonomy":"propose","goal":"Launch"}]}`,
		proj.String(), proj.String())
	if err := os.WriteFile(path, []byte(v3JSON), 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewStore(profile)
	state, err := store.ReadCommandCenterState(time.Now())
	if err != nil {
		t.Fatalf("load v3 store failed: %v", err)
	}
	if len(state.Items) != 1 || len(state.Charters) != 1 || state.Charters[0].Goal != "Launch" || len(state.Sources) != 0 || len(state.TriageItems) != 0 {
		t.Fatalf("unexpected migrated state: %+v", state)
	}
	// Read-only load must not rewrite file.
	rawBefore, err := os.ReadFile(path)
	if err != nil || string(rawBefore) != v3JSON {
		t.Fatalf("read-only load modified v3 file: %q (%v)", rawBefore, err)
	}

	// Next write upgrades cleanly to storeVersion (4) without losing existing data.
	saved, err := store.SaveProjectSource(ProjectSource{
		Project:       proj,
		Kind:          SourceKindGitHubRepo,
		Account:       acct,
		Enabled:       true,
		Owner:         "sailry",
		Repo:          "sailry-code",
		IncludeIssues: true,
	}, 0)
	if err != nil {
		t.Fatalf("SaveProjectSource failed: %v", err)
	}
	if saved.Revision != 1 || saved.ID == "" {
		t.Fatalf("unexpected saved source: %+v", saved)
	}
	rawAfter, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var hdr struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(rawAfter, &hdr); err != nil || hdr.Version != storeVersion {
		t.Fatalf("persisted version = %d (err=%v); want %d", hdr.Version, err, storeVersion)
	}
	reloaded, err := NewStore(profile).ReadCommandCenterState(time.Now())
	if err != nil || len(reloaded.Items) != 1 || len(reloaded.Charters) != 1 || len(reloaded.Sources) != 1 {
		t.Fatalf("reloaded v4 state lost data: %+v (err=%v)", reloaded, err)
	}
}

func TestProjectSourcesCapRevisionAndCursorIsolation(t *testing.T) {
	store := NewStore(t.TempDir())
	proj := protocol.ProjectID{1, 2, 3}
	acct := protocol.ConnectorAccountID{4, 5, 6}

	charter, err := store.SaveCharter(Charter{
		Project:  proj,
		Lead:     LeadBot,
		Autonomy: AutonomyPropose,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}

	// Enforce cap of 8 sources per project.
	var first ProjectSource
	for i := 1; i <= MaxProjectSources; i++ {
		src, err := store.SaveProjectSource(ProjectSource{
			Project:       proj,
			Kind:          SourceKindGitHubRepo,
			Account:       acct,
			Enabled:       true,
			Owner:         "org",
			Repo:          fmt.Sprintf("repo-%d", i),
			IncludeIssues: true,
		}, 0)
		if err != nil {
			t.Fatalf("save source %d failed: %v", i, err)
		}
		if i == 1 {
			first = src
		}
	}
	if _, err := store.SaveProjectSource(ProjectSource{
		Project:       proj,
		Kind:          SourceKindSentryProject,
		Account:       acct,
		Enabled:       true,
		SentryOrg:     "org",
		SentryProject: "api",
	}, 0); !errors.Is(err, ErrSourceLimitExceeded) {
		t.Fatalf("9th source error = %v; want ErrSourceLimitExceeded", err)
	}

	// Updating cursor must NOT conflict with Charter revision OR Source config revision.
	curUpdated, err := store.UpdateProjectSourceCursor(proj, first.ID, SourceCursor{
		ETag:         `W/"abc123"`,
		UpdatedSince: "2026-11-28T10:00:00Z",
		LastPolledAt: 1700000001000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if curUpdated.Revision != first.Revision || curUpdated.Cursor.ETag != `W/"abc123"` {
		t.Fatalf("unexpected cursor update: %+v", curUpdated)
	}
	// Charter edit using original revision still succeeds.
	if _, err := store.SaveCharter(Charter{
		Project:  proj,
		Lead:     LeadBot,
		Goal:     "Updated goal",
		Autonomy: AutonomyPropose,
	}, charter.Revision); err != nil {
		t.Fatalf("charter save conflicted after cursor write: %v", err)
	}
	// Editing TwoWay on source preserves cursor; editing Repo resets cursor.
	first.TwoWay.CommentOnDone = true
	first.TwoWay.CloseIssueOnDone = true
	updated, err := store.SaveProjectSource(first, first.Revision)
	if err != nil {
		t.Fatalf("source update failed: %v", err)
	}
	if updated.Revision != 2 || updated.Cursor.ETag != `W/"abc123"` {
		t.Fatalf("expected preserved cursor on TwoWay edit, got %+v", updated)
	}
	if _, err := store.SaveProjectSource(first, 1); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale revision error = %v; want ErrRevisionConflict", err)
	}
	updated.Repo = "repo-renamed"
	renamed, err := store.SaveProjectSource(updated, updated.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Cursor.ETag != "" || renamed.Cursor.UpdatedSince != "" {
		t.Fatalf("expected cursor reset on repo rename, got %+v", renamed.Cursor)
	}

	if err := store.DeleteProjectSource(proj, renamed.ID, renamed.Revision); err != nil {
		t.Fatal(err)
	}
	list, err := store.ListProjectSources(proj)
	if err != nil || len(list) != MaxProjectSources-1 {
		t.Fatalf("expected %d sources after delete, got %d (%v)", MaxProjectSources-1, len(list), err)
	}
}

func TestTriageDedupeBoardLinkPromoteDismissAndPrune(t *testing.T) {
	store := NewStore(t.TempDir())
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{2}

	existingRef := protocol.ExternalRef{
		Provider: "github",
		Kind:     "issue",
		ID:       "acme/app#10",
		Key:      "#10",
		URL:      "https://github.com/acme/app/issues/10",
		Revision: "2026-11-28T08:00:00Z",
	}
	existingCard, err := store.Create(Draft{
		Title:        "Already tracked issue",
		Node:         nodeID,
		Project:      proj,
		ExternalRefs: []protocol.ExternalRef{existingRef},
	})
	if err != nil {
		t.Fatal(err)
	}

	newRef := protocol.ExternalRef{
		Provider: "github",
		Kind:     "issue",
		ID:       "acme/app#11",
		Key:      "#11",
		URL:      "https://github.com/acme/app/issues/11",
		Revision: "2026-11-28T09:00:00Z",
	}
	sentryRef := protocol.ExternalRef{
		Provider: "sentry",
		Kind:     "issue",
		ID:       "acme/api/9988",
		Key:      "API-42",
		URL:      "https://sentry.io/organizations/acme/issues/9988/",
		Revision: "2026-11-28T09:05:00Z",
	}

	nowMs := int64(1700000000000)
	changed, err := store.UpsertTriageItems(nodeID, proj, "src-1", []TriageItem{
		{Ref: existingRef, Title: "Already tracked issue"},
		{Ref: newRef, Title: "Fix crash on login", Summary: "Nil deref when token missing", Author: "alice"},
		{Ref: sentryRef, Title: "NullPointerException in Checkout", Summary: "level=error · 18 events"},
	}, nowMs)
	if err != nil {
		t.Fatal(err)
	}
	// Only the 2 non-board items are new open triage items!
	if len(changed) != 2 {
		t.Fatalf("expected 2 new open triage items (existing card skipped), got %d: %+v", len(changed), changed)
	}
	openItems, err := store.ListTriageItems(proj, false)
	if err != nil || len(openItems) != 2 {
		t.Fatalf("expected 2 open triage items, got %+v (%v)", openItems, err)
	}
	allItems, err := store.ListTriageItems(proj, true)
	if err != nil || len(allItems) != 3 {
		t.Fatalf("expected 3 total triage items (1 linked promoted + 2 open), got %+v (%v)", allItems, err)
	}
	var linkedFound bool
	for _, it := range allItems {
		if it.Key == ExternalRefKey(existingRef) {
			if it.Status != TriagePromoted || it.CardID != existingCard.ID {
				t.Fatalf("existing board card triage entry not linked: %+v", it)
			}
			linkedFound = true
		}
	}
	if !linkedFound {
		t.Fatal("missing linked triage record for existing board card")
	}

	// Re-upserting identical payload reports 0 changed items (zero-turn rule).
	unchanged, err := store.UpsertTriageItems(nodeID, proj, "src-1", []TriageItem{
		{Ref: newRef, Title: "Fix crash on login", Summary: "Nil deref when token missing", Author: "alice"},
		{Ref: sentryRef, Title: "NullPointerException in Checkout", Summary: "level=error · 18 events"},
	}, nowMs+60_000)
	if err != nil || len(unchanged) != 0 {
		t.Fatalf("expected 0 changed on identical poll, got %d (%v)", len(unchanged), err)
	}

	// Updating Revision on open item reports 1 changed item.
	updatedNewRef := newRef
	updatedNewRef.Revision = "2026-11-28T09:30:00Z"
	delta, err := store.UpsertTriageItems(nodeID, proj, "src-1", []TriageItem{
		{Ref: updatedNewRef, Title: "Fix crash on login", Summary: "Updated stack trace", Author: "alice"},
	}, nowMs+120_000)
	if err != nil || len(delta) != 1 || delta[0].Ref.Revision != updatedNewRef.Revision {
		t.Fatalf("expected 1 updated triage item, got %+v (%v)", delta, err)
	}

	// Promote #11 -> creates board card carrying ExternalRef and marks triage promoted + CardID.
	promotedTriage, card, err := store.PromoteTriageItem(proj, delta[0].ID, nodeID, "self", "user-1", "", "", nil)
	if err != nil {
		t.Fatalf("PromoteTriageItem failed: %v", err)
	}
	if promotedTriage.Status != TriagePromoted || promotedTriage.CardID != card.ID {
		t.Fatalf("promoted triage = %+v, card = %+v", promotedTriage, card)
	}
	if card.ExternalRefs.Len() != 1 || card.ExternalRefs.At(0) != updatedNewRef {
		t.Fatalf("promoted card missing ExternalRef: %+v", card.ExternalRefs.Slice())
	}
	// Promoting again is idempotent and does not duplicate card.
	promotedAgain, cardAgain, err := store.PromoteTriageItem(proj, delta[0].ID, nodeID, "self", "user-1", "", "", nil)
	if err != nil || promotedAgain.CardID != card.ID || cardAgain.ID != card.ID {
		t.Fatalf("idempotent promote failed: %+v %+v %v", promotedAgain, cardAgain, err)
	}

	// Dismiss Sentry item -> stays dismissed even if re-polled.
	var sentryID uint64
	for _, it := range openItems {
		if it.Ref.Provider == "sentry" {
			sentryID = it.ID
		}
	}
	dismissed, err := store.DismissTriageItem(proj, sentryID)
	if err != nil || dismissed.Status != TriageDismissed {
		t.Fatalf("DismissTriageItem failed: %+v (%v)", dismissed, err)
	}
	repolled, err := store.UpsertTriageItems(nodeID, proj, "src-1", []TriageItem{
		{Ref: sentryRef, Title: "NullPointerException in Checkout", Summary: "level=error · 20 events"},
	}, nowMs+180_000)
	if err != nil || len(repolled) != 0 {
		t.Fatalf("dismissed item should not trigger new/changed signal: %+v (%v)", repolled, err)
	}

	// Pruning: cap 500/project prunes oldest non-open items only, preserving all open items.
	pruneStore := NewStore(t.TempDir())
	drafts := make([]TriageItem, 0, MaxProjectTriageItems+20)
	for i := 1; i <= MaxProjectTriageItems+20; i++ {
		drafts = append(drafts, TriageItem{
			Ref: protocol.ExternalRef{
				Provider: "github",
				Kind:     "issue",
				ID:       fmt.Sprintf("acme/app#%d", i),
				Key:      fmt.Sprintf("#%d", i),
				Revision: "r1",
			},
			Title:     fmt.Sprintf("Issue %d", i),
			UpdatedAt: int64(1000 + i),
		})
	}
	// Insert 500 items, dismiss the first 30, then insert 20 more open items.
	if _, err := pruneStore.UpsertTriageItems(nodeID, proj, "s1", drafts[:MaxProjectTriageItems], 2000); err != nil {
		t.Fatal(err)
	}
	for i := uint64(1); i <= 30; i++ {
		if _, err := pruneStore.DismissTriageItem(proj, i); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pruneStore.UpsertTriageItems(nodeID, proj, "s1", drafts[MaxProjectTriageItems:], 3000); err != nil {
		t.Fatal(err)
	}
	afterAll, err := pruneStore.ListTriageItems(proj, true)
	if err != nil {
		t.Fatal(err)
	}
	afterOpen, err := pruneStore.ListTriageItems(proj, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterAll) != MaxProjectTriageItems {
		t.Fatalf("expected total pruned to %d, got %d", MaxProjectTriageItems, len(afterAll))
	}
	// All 470 + 20 = 490 open items must be preserved (only oldest 20 dismissed pruned).
	if len(afterOpen) != 490 {
		t.Fatalf("expected all 490 open items preserved, got %d", len(afterOpen))
	}
}

func TestTriageLabelsTruncatedToMaxInsteadOfDropped(t *testing.T) {
	store := NewStore(t.TempDir())
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{2}

	rawLabels := make([]string, 0, 27)
	rawLabels = append(rawLabels, "bug", "BUG") // case-insensitive duplicate
	for i := 1; i <= 25; i++ {
		rawLabels = append(rawLabels, fmt.Sprintf("label-%02d", i))
	}
	changed, err := store.UpsertTriageItems(nodeID, proj, "src-1", []TriageItem{{
		Ref: protocol.ExternalRef{
			Provider: "github", Kind: "issue", ID: "acme/app#404", Key: "#404", Revision: "r1",
		},
		Title:  "Many labels issue",
		Labels: rawLabels,
	}}, 1700000000000)
	if err != nil {
		t.Fatalf("UpsertTriageItems failed: %v", err)
	}
	if len(changed) != 1 {
		t.Fatalf("expected 1 triage item, got %d", len(changed))
	}
	if len(changed[0].Labels) != maxTriageLabels {
		t.Fatalf("expected labels capped to %d (not dropped), got %d: %v", maxTriageLabels, len(changed[0].Labels), changed[0].Labels)
	}
	if changed[0].Labels[0] != "bug" || changed[0].Labels[1] != "label-01" || changed[0].Labels[19] != "label-19" {
		t.Fatalf("unexpected truncated labels order: %v", changed[0].Labels)
	}
}

func TestProjectSourceCursorRaceSafety(t *testing.T) {
	store := NewStore(t.TempDir())
	proj := protocol.ProjectID{9, 9}
	acct := protocol.ConnectorAccountID{8, 8}

	orig, err := store.SaveProjectSource(ProjectSource{
		Project: proj, Kind: SourceKindGitHubRepo, Account: acct, Enabled: true,
		Owner: "acme", Repo: "repo-a", IncludeIssues: true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}

	// Concurrent TwoWay edit while poll is in flight still allows ApplyProjectSourcePollCursor.
	twoWayUpdated := orig
	twoWayUpdated.TwoWay.CommentOnDone = true
	twoWayUpdated, err = store.SaveProjectSource(twoWayUpdated, orig.Revision)
	if err != nil {
		t.Fatal(err)
	}
	afterPoll, applied, err := store.ApplyProjectSourcePollCursor(orig, SourceCursor{
		ETag:         `W/"etag-a"`,
		UpdatedSince: "2026-11-28T10:00:00Z",
		ActionsETag:  "sha111",
		LastPolledAt: 1700000005000,
	})
	if err != nil || !applied || afterPoll.Cursor.ETag != `W/"etag-a"` {
		t.Fatalf("expected poll cursor to apply across TwoWay edit: applied=%v src=%+v err=%v", applied, afterPoll, err)
	}

	// SetProjectSourceError updates ONLY LastError, preserving fresh poll cursor fields.
	afterErr, err := store.SetProjectSourceError(proj, orig.ID, "GitHub API returned HTTP 403")
	if err != nil {
		t.Fatal(err)
	}
	if afterErr.Cursor.ETag != `W/"etag-a"` || afterErr.Cursor.UpdatedSince != "2026-11-28T10:00:00Z" ||
		afterErr.Cursor.ActionsETag != "sha111" || afterErr.Cursor.LastPolledAt != 1700000005000 ||
		afterErr.Cursor.LastError != "GitHub API returned HTTP 403" {
		t.Fatalf("SetProjectSourceError clobbered cursor fields: %+v", afterErr.Cursor)
	}

	// Concurrent target edit (Repo renamed -> cursor reset) rejects stale poll cursor write.
	renamed := twoWayUpdated
	renamed.Repo = "repo-b"
	renamed, err = store.SaveProjectSource(renamed, twoWayUpdated.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Cursor != (SourceCursor{}) {
		t.Fatalf("expected cursor reset on repo rename: %+v", renamed.Cursor)
	}
	skipped, applied, err := store.ApplyProjectSourcePollCursor(orig, SourceCursor{
		ETag:         `W/"stale-etag-a"`,
		UpdatedSince: "2026-11-28T10:05:00Z",
		LastPolledAt: 1700000009000,
	})
	if err != nil || applied || skipped.Cursor.ETag != "" || skipped.Cursor.UpdatedSince != "" {
		t.Fatalf("stale poll cursor overwrote reset cursor: applied=%v cursor=%+v err=%v", applied, skipped.Cursor, err)
	}
}
