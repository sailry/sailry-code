package codehost_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/jonboulle/clockwork"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

type p3RoutedTransport struct {
	routes map[string]*httptest.Server
}

func (r *p3RoutedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil || req.URL.Scheme != "https" {
		return nil, fmt.Errorf("non-HTTPS connector request: %v", req.URL)
	}
	target, ok := r.routes[req.URL.Host]
	if !ok {
		return nil, fmt.Errorf("unexpected connector host: %q", req.URL.Host)
	}
	cloned := req.Clone(req.Context())
	serverURL, err := url.Parse(target.URL)
	if err != nil {
		return nil, err
	}
	cloned.URL.Scheme = serverURL.Scheme
	cloned.URL.Host = serverURL.Host
	cloned.Host = req.URL.Host
	return target.Client().Transport.RoundTrip(cloned)
}

func TestAssistantP3ExternalSourcesPollingTriageAndTwoWaySync(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	clock := clockwork.NewFakeClockAt(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC))

	const (
		ghToken     = "ghp_p3_test_secret_token_98765"
		sentryToken = "sntrys_p3_test_secret_token_54321"
		ghETag      = `W/"gh-p3-v1"`
		sentryETag  = `W/"sentry-p3-v1"`
	)

	var (
		mu              sync.Mutex
		return304       bool
		ghComments      []string
		ghClosedIssues  []string
		sentryResolved  []string
		ghAuthSawBearer atomic.Bool
		sentrySawBearer atomic.Bool
	)

	githubTLS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer "+ghToken {
			ghAuthSawBearer.Store(true)
		} else {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"missing bearer token"}`))
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		mode304 := return304
		mu.Unlock()

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/atlas/issues":
			if mode304 && r.Header.Get("If-None-Match") == ghETag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("ETag", ghETag)
			_, _ = w.Write([]byte(`[
				{"number":101,"title":"Fix token refresh race","body":"Happens under concurrent tabs","html_url":"https://github.com/acme/atlas/issues/101","updated_at":"2026-11-28T08:30:00Z","user":{"login":"alice"},"labels":[{"name":"bug"}]},
				{"number":102,"title":"Add ETag conditional fetch","body":"Saves rate limits","html_url":"https://github.com/acme/atlas/pull/102","updated_at":"2026-11-28T08:35:00Z","user":{"login":"bob"},"pull_request":{"url":"https://api.github.com/repos/acme/atlas/pulls/102"}},
				{"number":50,"title":"Already linked issue","body":"Already on board","html_url":"https://github.com/acme/atlas/issues/50","updated_at":"2026-11-28T08:00:00Z"}
			]`))

		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/atlas/actions/runs":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"workflow_runs":[
				{"id":8801,"name":"Test Suite","display_title":"main push","head_branch":"main","head_sha":"cafebabe1234","status":"completed","conclusion":"failure","html_url":"https://github.com/acme/atlas/actions/runs/8801","updated_at":"2026-11-28T08:40:00Z","actor":{"login":"ci"}}
			]}`))

		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/comments"):
			mu.Lock()
			ghComments = append(ghComments, r.URL.Path+"|"+string(body))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":1}`))

		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/repos/acme/atlas/issues/"):
			mu.Lock()
			ghClosedIssues = append(ghClosedIssues, r.URL.Path+"|"+string(body))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"state":"closed"}`))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer githubTLS.Close()

	sentryTLS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer "+sentryToken {
			sentrySawBearer.Store(true)
		} else {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		mode304 := return304
		mu.Unlock()

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/0/projects/acme/atlas-api/issues/":
			if mode304 && r.Header.Get("If-None-Match") == sentryETag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("ETag", sentryETag)
			_, _ = w.Write([]byte(`[
				{"id":"998877","shortId":"ATLAS-42","title":"panic: nil pointer in handler","culprit":"api/handler.go","permalink":"https://sentry.io/organizations/acme/issues/998877/","level":"error","count":"14","lastSeen":"2026-11-28T08:45:00Z"}
			]`))

		case r.Method == http.MethodPut && r.URL.Path == "/api/0/issues/998877/":
			mu.Lock()
			sentryResolved = append(sentryResolved, r.URL.Path+"|"+string(body))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"998877","status":"resolved"}`))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer sentryTLS.Close()

	script := nodetest.NewScript()
	model := &toolCapturingScriptModel{
		countingScriptModel: &countingScriptModel{Script: script},
	}
	spy := &spyWakeModule{}

	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly:      assemblyWithAssistantSpy(spy),
		DispatchClock: clock,
		Model:         func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) { return model, nil },
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	access := sdktest.Inspect(owner)
	restoreTransport := access.SetConnectorHTTPTransport(&p3RoutedTransport{
		routes: map[string]*httptest.Server{
			"api.github.com": githubTLS,
			"sentry.io":      sentryTLS,
		},
	})
	defer restoreTransport()

	cfg := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionFull)
	seedP1bNodeDefaults(t, owner, cfg)

	ghAcctID, err := access.ConnectBuiltInSecretAccount(t.Context(), nativeprotocol.ConnectorKindGitHub, ghToken, "", "octocat")
	if err != nil {
		t.Fatalf("ConnectBuiltInSecretAccount(github) failed: %v", err)
	}
	sentryAcctID, err := access.ConnectBuiltInSecretAccount(t.Context(), nativeprotocol.ConnectorKindSentry, sentryToken, "", "ops")
	if err != nil {
		t.Fatalf("ConnectBuiltInSecretAccount(sentry) failed: %v", err)
	}

	// Verify source_accounts RPC returns secret-free summaries for both accounts.
	acctRes, fault := callAssistantBoard[struct {
		Accounts []nativeprotocol.ConnectorAccountSummary `json:"accounts"`
	}](t, owner, "source_accounts", protocol.ProjectID{}, nil)
	if fault != nil || len(acctRes.Accounts) < 2 {
		t.Fatalf("source_accounts failed: res=%+v fault=%+v", acctRes, fault)
	}

	alpha := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Atlas", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})
	obsProj := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "ObserveOnly", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})

	// Pre-seed an existing card carrying GitHub #50 so polling links it instead of duplicating.
	existingCard, fault := callAssistantBoard[assistant.Item](t, owner, "card_create", alpha.ID, map[string]any{
		"title": "Already linked issue", "project": alpha.ID, "owner": "self",
		"external_refs": []nativeprotocol.ExternalRef{{
			Provider: "github", Kind: "issue", ID: "acme/atlas#50", Key: "#50",
			URL: "https://github.com/acme/atlas/issues/50",
		}},
	})
	if fault != nil {
		t.Fatalf("card_create existing failed: %+v", fault)
	}

	// Save charters: Alpha (propose + heartbeat=30m) and ObserveOnly (observe + heartbeat=30m).
	if _, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{
		"project": alpha.ID, "expected_revision": 0, "lead": assistant.LeadBot,
		"goal": "Triage Atlas sources", "autonomy": assistant.AutonomyPropose, "heartbeat": 30,
	}); fault != nil {
		t.Fatalf("charter_save alpha failed: %+v", fault)
	}
	if _, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", obsProj.ID, map[string]any{
		"project": obsProj.ID, "expected_revision": 0, "lead": assistant.LeadBot,
		"goal": "Observe only", "autonomy": assistant.AutonomyObserve, "heartbeat": 30,
	}); fault != nil {
		t.Fatalf("charter_save observe failed: %+v", fault)
	}

	// Save GitHub and Sentry sources via source_save RPC.
	ghSrc, fault := callAssistantBoard[assistant.ProjectSource](t, owner, "source_save", alpha.ID, map[string]any{
		"project": alpha.ID, "expected_revision": 0,
		"kind": assistant.SourceKindGitHubRepo, "account": ghAcctID, "enabled": true,
		"owner": "acme", "repo": "atlas", "branch": "main",
		"include_issues": true, "include_prs": true, "include_ci": true,
		"two_way": assistant.SourceTwoWay{CommentOnDone: true, CloseIssueOnDone: true, CommentOnDelivered: true},
	})
	if fault != nil || ghSrc.ID == "" {
		t.Fatalf("source_save github failed: %+v fault=%+v", ghSrc, fault)
	}
	sentrySrc, fault := callAssistantBoard[assistant.ProjectSource](t, owner, "source_save", alpha.ID, map[string]any{
		"project": alpha.ID, "expected_revision": 0,
		"kind": assistant.SourceKindSentryProject, "account": sentryAcctID, "enabled": true,
		"sentry_org": "acme", "sentry_project": "atlas-api",
		"two_way": assistant.SourceTwoWay{CloseIssueOnDone: true},
	})
	if fault != nil || sentrySrc.ID == "" {
		t.Fatalf("source_save sentry failed: %+v fault=%+v", sentrySrc, fault)
	}

	// 1. Heartbeat #1 polls GitHub (issues, PRs, CI) & Sentry via real Harness ConnectorHTTP!
	// Lead promotes triage item #2 (GitHub issue #101) via triage_external_item tool!
	script.Reset(
		nodetest.Step{
			ID:   "list-triage",
			Tool: "list_triage_items",
			Arguments: nodetest.Arguments(map[string]any{
				"status": "open",
			}),
		},
		nodetest.Step{
			ID:   "promote-gh-101",
			Tool: "triage_external_item",
			Arguments: nodetest.Arguments(map[string]any{
				"id":     1,
				"action": "promote",
				"owner":  "self",
			}),
		},
		nodetest.Step{},
	)
	clock.Advance(31 * time.Minute)
	owner.CheckSchedules()

	store := assistant.NewStore(profile)
	waitP1b(t, 12*time.Second, "heartbeat polled sources and lead promoted #101", func() bool {
		items, err := store.List()
		return err == nil && len(items) == 2
	})
	if !ghAuthSawBearer.Load() || !sentrySawBearer.Load() {
		t.Fatalf("ConnectorHTTP did not inject Bearer tokens: gh=%v sentry=%v", ghAuthSawBearer.Load(), sentrySawBearer.Load())
	}

	// Verify #50 was linked to existingCard (zero duplicate open triage item) and #101 was promoted with ExternalRef.
	allTriage, err := store.ListTriageItems(alpha.ID, true)
	if err != nil || len(allTriage) != 5 {
		t.Fatalf("expected 5 total triage items (1 linked #50 + 1 promoted #101 + 3 open), got %d: %+v (%v)", len(allTriage), allTriage, err)
	}
	var sentryTriageID uint64
	var prTriageID uint64
	var linked50OK bool
	for _, it := range allTriage {
		switch it.Ref.ID {
		case "acme/atlas#50":
			linked50OK = it.Status == assistant.TriagePromoted && it.CardID == existingCard.ID
		case "acme/atlas#102":
			prTriageID = it.ID
		case "acme/atlas-api/998877":
			sentryTriageID = it.ID
		}
	}
	if !linked50OK || sentryTriageID == 0 || prTriageID == 0 {
		t.Fatalf("unexpected triage state: linked50=%v sentryID=%d prID=%d all=%+v", linked50OK, sentryTriageID, prTriageID, allTriage)
	}

	// Wait for heartbeat turn to finish so call count stabilizes.
	alphaCharter, _, _ := store.ReadCharter(alpha.ID)
	waitP1b(t, 10*time.Second, "heartbeat #1 turn completion", func() bool {
		h := readP1bConversation(t, owner, alphaCharter.Session)
		return len(h.Page.Runs) == 1 && h.Page.Runs[0].Status == protocol.ConversationStatusCompleted
	})

	// 2. Heartbeat #2 with 304 Not Modified -> ZERO extra model turns (zero-turn rule)!
	mu.Lock()
	return304 = true
	mu.Unlock()
	callsBefore304 := model.CallCount()
	eventsBefore304 := len(spy.Events())
	clock.Advance(31 * time.Minute)
	owner.CheckSchedules()
	waitP1b(t, 8*time.Second, "304 heartbeat wake delivery", func() bool {
		return len(spy.Events()) > eventsBefore304
	})
	time.Sleep(150 * time.Millisecond)
	if model.CallCount() != callsBefore304 {
		t.Fatalf("304 unchanged heartbeat spent model turns: before=%d after=%d", callsBefore304, model.CallCount())
	}

	// 3. Observe autonomy gating: create an unowned todo in ObserveOnly -> heartbeat turn must offer list_triage_items but NOT triage_external_item!
	if _, fault := callAssistantBoard[assistant.Item](t, owner, "card_create", obsProj.ID, map[string]any{
		"title": "Observe check", "project": obsProj.ID,
	}); fault != nil {
		t.Fatalf("card_create observe failed: %+v", fault)
	}
	script.Reset(nodetest.Step{})
	clock.Advance(31 * time.Minute)
	owner.CheckSchedules()
	waitP1b(t, 10*time.Second, "observe heartbeat turn", func() bool {
		c, ok, _ := store.ReadCharter(obsProj.ID)
		if !ok || c.Session == (protocol.SessionID{}) {
			return false
		}
		h := readP1bConversation(t, owner, c.Session)
		return len(h.Page.Runs) >= 1 && h.Page.Runs[0].Status == protocol.ConversationStatusCompleted
	})
	obsTools := model.LastOfferedTools()
	if !slices.Contains(obsTools, "list_triage_items") {
		t.Fatalf("observe lead should have read-only list_triage_items, got %v", obsTools)
	}
	if slices.Contains(obsTools, "triage_external_item") {
		t.Fatalf("observe lead MUST NOT be offered triage_external_item, got %v", obsTools)
	}

	// 4. Two-way sync via card_deliver + card_accept on promoted GitHub issue #101!
	cards, _ := store.List()
	var gh101Card assistant.Item
	for _, c := range cards {
		if c.ExternalRefs.Len() > 0 && c.ExternalRefs.At(0).ID == "acme/atlas#101" {
			gh101Card = c
		}
	}
	if gh101Card.ID == 0 {
		t.Fatalf("promoted card for #101 not found in %+v", cards)
	}
	movedInProg, fault := callAssistantBoard[assistant.Item](t, owner, "card_move", alpha.ID, map[string]any{
		"item": gh101Card.ID, "revision": gh101Card.Revision, "status": assistant.InProgress,
	})
	if fault != nil {
		t.Fatalf("card_move in_progress failed: %+v", fault)
	}
	delivered, fault := callAssistantBoard[assistant.Item](t, owner, "card_deliver", alpha.ID, map[string]any{
		"item": movedInProg.ID, "revision": movedInProg.Revision, "text": "Serialized token refresh with singleflight.",
	})
	if fault != nil {
		t.Fatalf("card_deliver failed: %+v", fault)
	}
	// Wait for CommentOnDelivered async wake.
	waitP1b(t, 8*time.Second, "github CommentOnDelivered sync_back", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(ghComments) >= 1
	})

	// Accept card -> triggers CommentOnDone + CloseIssueOnDone!
	if _, fault := callAssistantBoard[assistant.Item](t, owner, "card_accept", alpha.ID, map[string]any{
		"item": delivered.ID, "revision": delivered.Revision, "note": "Verified fix.",
	}); fault != nil {
		t.Fatalf("card_accept failed: %+v", fault)
	}
	waitP1b(t, 8*time.Second, "github card_accept comment + close sync_back", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(ghComments) >= 2 && len(ghClosedIssues) >= 1
	})

	// 5. Two-way sync via DIRECT card_move to Done on existing GitHub issue #50 AND promoted Sentry issue!
	if _, fault := callAssistantBoard[assistant.Item](t, owner, "card_move", alpha.ID, map[string]any{
		"item": existingCard.ID, "revision": existingCard.Revision, "status": assistant.Done,
	}); fault != nil {
		t.Fatalf("direct card_move to Done on #50 failed: %+v", fault)
	}
	waitP1b(t, 8*time.Second, "github direct card_move to Done comment + close", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(ghComments) >= 3 && len(ghClosedIssues) >= 2
	})

	// Promote Sentry triage item via RPC, then direct card_move to Done -> Sentry PUT resolve!
	promotedSentry, fault := callAssistantBoard[struct {
		Triage assistant.TriageItem `json:"triage"`
		Item   assistant.Item       `json:"item"`
	}](t, owner, "triage_promote", alpha.ID, map[string]any{
		"project": alpha.ID, "id": sentryTriageID, "owner": "self",
	})
	if fault != nil || promotedSentry.Item.ID == 0 || promotedSentry.Item.ExternalRefs.Len() != 1 {
		t.Fatalf("triage_promote sentry failed: %+v fault=%+v", promotedSentry, fault)
	}
	if _, fault := callAssistantBoard[assistant.Item](t, owner, "card_move", alpha.ID, map[string]any{
		"item": promotedSentry.Item.ID, "revision": promotedSentry.Item.Revision, "status": assistant.Done,
	}); fault != nil {
		t.Fatalf("card_move to Done on sentry card failed: %+v", fault)
	}
	waitP1b(t, 8*time.Second, "sentry resolve sync_back", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(sentryResolved) == 1 && strings.Contains(sentryResolved[0], `"resolved"`)
	})

	// 6. Dismiss PR #102 via RPC and verify command_center_list includes sources & triage.
	if _, fault := callAssistantBoard[assistant.TriageItem](t, owner, "triage_dismiss", alpha.ID, map[string]any{
		"project": alpha.ID, "id": prTriageID,
	}); fault != nil {
		t.Fatalf("triage_dismiss failed: %+v", fault)
	}
	ccRes, fault := callAssistantBoard[struct {
		Sources []assistant.ProjectSource `json:"sources"`
		Triage  []assistant.TriageItem    `json:"triage"`
	}](t, owner, "command_center_list", protocol.ProjectID{}, nil)
	if fault != nil || len(ccRes.Sources) != 2 || len(ccRes.Triage) != 5 {
		t.Fatalf("command_center_list missing sources/triage: sources=%d triage=%d fault=%+v", len(ccRes.Sources), len(ccRes.Triage), fault)
	}

	// 7. End meeting turn in a named group chat must structurally withhold triage_external_item!
	groupSessionID, groupKey := startNamedGroupMeeting(t, spy.Host(), store, "p3-group-end-meeting")
	script.Reset(nodetest.Step{})
	if _, fault := callAssistantBoard[json.RawMessage](t, owner, "group_end_meeting", protocol.ProjectID{}, map[string]any{
		"session": groupSessionID, "group_key": groupKey,
	}); fault != nil {
		t.Fatalf("group_end_meeting failed: %+v", fault)
	}
	waitP1b(t, 10*time.Second, "end meeting turn completion", func() bool {
		h := readP1bConversation(t, owner, groupSessionID)
		return len(h.Page.Runs) == 1 && h.Page.Runs[0].Status == protocol.ConversationStatusCompleted
	})
	endMeetingTools := model.LastOfferedTools()
	if slices.Contains(endMeetingTools, "triage_external_item") {
		t.Fatalf("End meeting turn MUST withhold triage_external_item, got %v", endMeetingTools)
	}
	// Triage tools belong to Bot chats; a meeting writes minutes instead.
	if !slices.Contains(endMeetingTools, "propose_meeting_minutes") {
		t.Fatalf("End meeting turn should offer propose_meeting_minutes, got %v", endMeetingTools)
	}
}
