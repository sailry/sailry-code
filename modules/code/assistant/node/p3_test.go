package assistantnode

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestRecordsTriageKeepsPublicSourceLinks(t *testing.T) {
	const issue = "https://tracker.example/issues/42?view=owner#discussion"
	rows := compactTriageForList([]assistant.TriageItem{
		{Ref: protocol.ExternalRef{Provider: "jira", Kind: "issue", ID: "42", URL: issue, Revision: "rev-a"}},
		{Ref: protocol.ExternalRef{Provider: "jira", Kind: "issue", ID: "43", URL: "https://user:password@tracker.example/issues/43"}},
	})
	if rows[0].Ref.URL != issue || rows[0].Ref.Revision != "" || rows[1].Ref.URL != "" {
		t.Fatalf("unexpected public source links: %+v", rows)
	}
}

type p3FakeHost struct {
	p2FakeHost
	accounts []native.ConnectorAccountSummary
	httpFn   func(ctx context.Context, account protocol.ConnectorAccountID, req native.HTTPRequest) (native.HTTPResponse, error)
	reqMu    sync.Mutex
	requests []struct {
		Account protocol.ConnectorAccountID
		Req     native.HTTPRequest
	}
}

func (h *p3FakeHost) ListConnectorAccounts(_ context.Context) ([]native.ConnectorAccountSummary, error) {
	return slices.Clone(h.accounts), nil
}

func (h *p3FakeHost) ConnectorHTTP(ctx context.Context, account protocol.ConnectorAccountID, req native.HTTPRequest) (native.HTTPResponse, error) {
	h.reqMu.Lock()
	h.requests = append(h.requests, struct {
		Account protocol.ConnectorAccountID
		Req     native.HTTPRequest
	}{Account: account, Req: req})
	h.reqMu.Unlock()
	if h.httpFn != nil {
		return h.httpFn(ctx, account, req)
	}
	return native.HTTPResponse{StatusCode: http.StatusNotFound}, nil
}

func TestP3PollingGitHubSentry304ZeroTurnAndPerSourceIsolation(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{2}
	ghAcct := protocol.ConnectorAccountID{0x10}
	sentryAcct := protocol.ConnectorAccountID{0x20}
	brokenAcct := protocol.ConnectorAccountID{0x30}
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	issuesETag := `W/"gh-issues-v1"`
	actionsETag := `W/"gh-actions-v1"`
	sentryETag := `W/"sentry-v1"`
	return304 := false

	host := &p3FakeHost{
		p2FakeHost: p2FakeHost{
			fakeCommandCenterHost: fakeCommandCenterHost{
				nodeID:   nodeID,
				now:      now,
				projects: map[protocol.ProjectID]string{proj: "Atlas"},
			},
		},
		accounts: []native.ConnectorAccountSummary{
			{
				ID: ghAcct, Kind: protocol.ConnectorKindGitHub, Label: "GitHub", AccountName: "octocat",
				Enabled: true, State: protocol.PluginConnectorStateConnected, AllowedHosts: []string{"api.github.com"},
			},
			{
				ID: sentryAcct, Kind: protocol.ConnectorKindSentry, Label: "Sentry", AccountName: "ops",
				Enabled: true, State: protocol.PluginConnectorStateConnected, AllowedHosts: []string{"sentry.io"},
			},
			{
				ID: brokenAcct, Kind: protocol.ConnectorKindGitHub, Label: "Broken GH",
				Enabled: true, State: protocol.PluginConnectorStateConnected, AllowedHosts: []string{"api.github.com"},
			},
		},
	}
	host.httpFn = func(_ context.Context, acct protocol.ConnectorAccountID, req native.HTTPRequest) (native.HTTPResponse, error) {
		if acct == brokenAcct {
			return native.HTTPResponse{
				StatusCode: http.StatusUnauthorized,
				Body:       []byte(`{"message":"Bad credentials Bearer ghp_secret123"}`),
			}, nil
		}
		if strings.Contains(req.URL, "/repos/acme/atlas/issues") {
			if return304 && req.Headers["If-None-Match"] == issuesETag {
				return native.HTTPResponse{StatusCode: http.StatusNotModified}, nil
			}
			return native.HTTPResponse{
				StatusCode: http.StatusOK,
				Headers:    http.Header{"Etag": []string{issuesETag}},
				Body: []byte(`[
					{"number":101,"title":"Fix race in poller","body":"Repro details","html_url":"https://github.com/acme/atlas/issues/101","updated_at":"2026-11-28T11:30:00Z","user":{"login":"alice"},"labels":[{"name":"bug"}]},
					{"number":102,"title":"Add ETag support","body":"PR body","html_url":"https://github.com/acme/atlas/pull/102","updated_at":"2026-11-28T11:35:00Z","user":{"login":"bob"},"pull_request":{"url":"https://api.github.com/repos/acme/atlas/pulls/102"}},
					{"number":99,"title":"Already on board","body":"Existing","html_url":"https://github.com/acme/atlas/issues/99","updated_at":"2026-11-28T11:00:00Z"}
				]`),
			}, nil
		}
		if strings.Contains(req.URL, "/repos/acme/atlas/actions/runs") {
			if return304 && req.Headers["If-None-Match"] == actionsETag {
				return native.HTTPResponse{StatusCode: http.StatusNotModified}, nil
			}
			return native.HTTPResponse{
				StatusCode: http.StatusOK,
				Headers:    http.Header{"Etag": []string{actionsETag}},
				Body: []byte(`{"workflow_runs":[
					{"id":7788,"name":"CI","display_title":"build main","head_branch":"main","head_sha":"deadbeef123456","status":"completed","conclusion":"failure","html_url":"https://github.com/acme/atlas/actions/runs/7788","updated_at":"2026-11-28T11:40:00Z","actor":{"login":"ci-bot"}}
				]}`),
			}, nil
		}
		if strings.Contains(req.URL, "/api/0/projects/acme/atlas-api/issues/") {
			if return304 && req.Headers["If-None-Match"] == sentryETag {
				return native.HTTPResponse{StatusCode: http.StatusNotModified}, nil
			}
			return native.HTTPResponse{
				StatusCode: http.StatusOK,
				Headers:    http.Header{"Etag": []string{sentryETag}},
				Body: []byte(`[
					{"id":"554433","shortId":"ATLAS-42","title":"panic: nil map write","culprit":"pkg/cache.go","permalink":"https://sentry.io/organizations/acme/issues/554433/","level":"error","count":"27","lastSeen":"2026-11-28T11:45:00Z"}
				]`),
			}, nil
		}
		return native.HTTPResponse{StatusCode: http.StatusNotFound}, nil
	}

	svc := &BoardService{host: host, store: store, channels: assistant.NewFeedbackDispatcher()}
	host.svc = svc

	// Seed charter with heartbeat enabled.
	if _, err := store.SaveCharter(assistant.Charter{
		Project:   proj,
		Lead:      assistant.LeadBot,
		Autonomy:  assistant.AutonomyPropose,
		Heartbeat: 15,
	}, 0); err != nil {
		t.Fatal(err)
	}
	// Pre-existing board card carrying GitHub #99 must NOT produce a duplicate open triage item.
	existingCard, err := store.Create(assistant.Draft{
		Node: nodeID, Project: proj, Title: "Already on board", Owner: "self",
		ExternalRefs: []protocol.ExternalRef{{
			Provider: "github", Kind: "issue", ID: "acme/atlas#99", Key: "#99",
			URL: "https://github.com/acme/atlas/issues/99",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}

	ghSrc, err := store.SaveProjectSource(assistant.ProjectSource{
		Project: proj, Kind: assistant.SourceKindGitHubRepo, Account: ghAcct, Enabled: true,
		Owner: "acme", Repo: "atlas", Branch: "main",
		IncludeIssues: true, IncludePRs: true, IncludeCI: true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	sentrySrc, err := store.SaveProjectSource(assistant.ProjectSource{
		Project: proj, Kind: assistant.SourceKindSentryProject, Account: sentryAcct, Enabled: true,
		SentryOrg: "acme", SentryProject: "atlas-api",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	brokenSrc, err := store.SaveProjectSource(assistant.ProjectSource{
		Project: proj, Kind: assistant.SourceKindGitHubRepo, Account: brokenAcct, Enabled: true,
		Owner: "acme", Repo: "broken", IncludeIssues: true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}

	// Heartbeat #1: polls all 3 sources; broken source records sanitized error without blocking the other 2!
	// New triage items (issue #101, PR #102, CI 7788, Sentry ATLAS-42) trigger 1 Heartbeat lead turn.
	payload, _ := json.Marshal(briefWakePayload{Project: proj.String()})
	if err := handleHeartbeatWake(context.Background(), host, native.WakeEvent{
		ID: testEventID(), Topic: wakeTopicHeartbeat, Payload: payload,
	}); err != nil {
		t.Fatalf("handleHeartbeatWake #1 failed: %v", err)
	}
	if len(host.turns) != 1 || host.turns[0].Origin.Label != "Heartbeat" {
		t.Fatalf("expected 1 heartbeat turn after new triage items, got %+v", host.turns)
	}
	if !strings.Contains(host.turns[0].Message.Text, "#101") ||
		!strings.Contains(host.turns[0].Message.Text, "PR #102") ||
		!strings.Contains(host.turns[0].Message.Text, "ATLAS-42") {
		t.Fatalf("heartbeat prompt missing new triage items: %s", host.turns[0].Message.Text)
	}

	// Verify open triage items (4 open: #101, PR #102, CI, Sentry) and #99 linked to existingCard!
	openTriage, err := store.ListTriageItems(proj, false)
	if err != nil || len(openTriage) != 4 {
		t.Fatalf("expected 4 open triage items, got %d: %+v (%v)", len(openTriage), openTriage, err)
	}
	allTriage, err := store.ListTriageItems(proj, true)
	if err != nil || len(allTriage) != 5 {
		t.Fatalf("expected 5 total triage items (4 open + 1 linked), got %d: %+v (%v)", len(allTriage), allTriage, err)
	}
	for _, it := range allTriage {
		if it.Ref.ID == "acme/atlas#99" && (it.Status != assistant.TriagePromoted || it.CardID != existingCard.ID) {
			t.Fatalf("#99 was not linked to existing card #%d: %+v", existingCard.ID, it)
		}
	}

	// Broken source saved sanitized error (secret redacted!) while GitHub/Sentry saved ETags.
	bSrc, _, _ := store.ReadProjectSource(proj, brokenSrc.ID)
	if bSrc.Cursor.LastError == "" || strings.Contains(bSrc.Cursor.LastError, "ghp_secret123") {
		t.Fatalf("broken source cursor error not sanitized: %q", bSrc.Cursor.LastError)
	}
	gSrc, _, _ := store.ReadProjectSource(proj, ghSrc.ID)
	sSrc, _, _ := store.ReadProjectSource(proj, sentrySrc.ID)
	if gSrc.Cursor.ETag != issuesETag || gSrc.Cursor.UpdatedSince != "2026-11-28T11:35:00Z" || gSrc.Cursor.ActionsETag != actionsETag {
		t.Fatalf("unexpected GitHub cursor: %+v", gSrc.Cursor)
	}
	if sSrc.Cursor.ETag != sentryETag || sSrc.Cursor.UpdatedSince != "2026-11-28T11:45:00Z" {
		t.Fatalf("unexpected Sentry cursor: %+v", sSrc.Cursor)
	}

	// Heartbeat #2 with 304 Not Modified + unchanged CI -> ZERO model turns!
	return304 = true
	host.now = now.Add(15 * time.Minute)
	if err := handleHeartbeatWake(context.Background(), host, native.WakeEvent{
		ID: testEventID(), Topic: wakeTopicHeartbeat, Payload: payload,
	}); err != nil {
		t.Fatalf("handleHeartbeatWake #2 failed: %v", err)
	}
	if len(host.turns) != 1 {
		t.Fatalf("304/unchanged heartbeat unexpectedly spent model turns: total=%d", len(host.turns))
	}

	// Lead turn context injects open triage items within 8 KiB budget.
	charter, _, _ := store.ReadCharter(proj)
	part := buildLeadTurnContext(context.Background(), host, svc, proj, "Atlas", charter, true)
	if !strings.Contains(part.Text, "Open external triage items (4)") || len(part.Text) > assistant.DefaultDigestMaxBytes {
		t.Fatalf("unexpected lead context (len=%d): %s", len(part.Text), part.Text)
	}
}

func TestP3TwoWaySyncBackGitHubAndSentry(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{2}
	ghAcct := protocol.ConnectorAccountID{0x11}
	sentryAcct := protocol.ConnectorAccountID{0x22}

	var calls []native.HTTPRequest
	host := &p3FakeHost{
		p2FakeHost: p2FakeHost{
			fakeCommandCenterHost: fakeCommandCenterHost{
				nodeID:   nodeID,
				now:      time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC),
				projects: map[protocol.ProjectID]string{proj: "Atlas"},
			},
		},
		accounts: []native.ConnectorAccountSummary{
			{
				ID: ghAcct, Kind: protocol.ConnectorKindGitHub, Label: "GitHub",
				Enabled: true, State: protocol.PluginConnectorStateConnected, AllowedHosts: []string{"api.github.com"},
			},
			{
				ID: sentryAcct, Kind: protocol.ConnectorKindSentry, Label: "Sentry",
				Enabled: true, State: protocol.PluginConnectorStateConnected, AllowedHosts: []string{"sentry.io"},
			},
		},
	}
	host.httpFn = func(_ context.Context, _ protocol.ConnectorAccountID, req native.HTTPRequest) (native.HTTPResponse, error) {
		calls = append(calls, req)
		if req.Method == http.MethodGet && strings.HasSuffix(req.URL, "/api/0/organizations/acme/issues/9988/") {
			return native.HTTPResponse{StatusCode: 200, Body: []byte(`{"id":"9988","project":{"slug":"atlas-api"}}`)}, nil
		}
		return native.HTTPResponse{StatusCode: http.StatusOK, Body: []byte(`{}`)}, nil
	}

	svc := &BoardService{host: host, store: store, channels: assistant.NewFeedbackDispatcher()}
	svc.RegisterChannelAdapter(newGitHubSourceAdapter(host, store))
	svc.RegisterChannelAdapter(newSentrySourceAdapter(host, store))
	host.svc = svc

	if _, err := store.SaveProjectSource(assistant.ProjectSource{
		Project: proj, Kind: assistant.SourceKindGitHubRepo, Account: ghAcct, Enabled: true,
		Owner: "acme", Repo: "atlas", IncludeIssues: true,
		TwoWay: assistant.SourceTwoWay{CommentOnDone: true, CloseIssueOnDone: true, CommentOnDelivered: true},
	}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveProjectSource(assistant.ProjectSource{
		Project: proj, Kind: assistant.SourceKindSentryProject, Account: sentryAcct, Enabled: true,
		SentryOrg: "acme", SentryProject: "atlas-api",
		TwoWay: assistant.SourceTwoWay{CommentOnDone: true, CloseIssueOnDone: true},
	}, 0); err != nil {
		t.Fatal(err)
	}

	// Create card linked to GitHub issue #77 and Sentry issue 9988.
	card, err := store.Create(assistant.Draft{
		Node: nodeID, Project: proj, Title: "Fix payment retry", Owner: "self",
		ExternalRefs: []protocol.ExternalRef{
			{Provider: "github", Kind: "issue", ID: "acme/atlas#77", Key: "#77", URL: "https://github.com/acme/atlas/issues/77"},
			{Provider: "sentry", Kind: "issue", ID: "acme/atlas-api/9988", Key: "ATLAS-99", URL: "https://sentry.io/organizations/acme/issues/9988/"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Direct move to Done must emit TaskFeedbackAccepted and publish
	// non-blocking source.sync_back wakes (zero HTTP during emit!).
	moved, err := store.Move(card.ID, card.Revision, assistant.Done)
	if err != nil {
		t.Fatalf("store.Move to Done failed: %v", err)
	}
	svc.emitFeedback(context.Background(), moved, protocol.TaskFeedbackAccepted, "Accepted", moved.ReviewNote, false)
	if len(calls) != 0 {
		t.Fatalf("emitFeedback performed blocking HTTP calls: %d", len(calls))
	}
	if len(host.publishedWakes) != 2 {
		t.Fatalf("expected 2 source.sync_back wakes (github + sentry), got %+v", host.publishedWakes)
	}

	// Execute both wakes via OnWake -> verifies GitHub POST comment + PATCH close AND Sentry PUT resolve.
	for _, w := range host.publishedWakes {
		if w.Topic != wakeTopicSourceSyncBack {
			t.Fatalf("unexpected wake topic %q", w.Topic)
		}
		if err := handleSourceSyncBack(context.Background(), host, native.WakeEvent{
			ID: testEventID(), Topic: w.Topic, Payload: w.Payload,
		}); err != nil {
			t.Fatalf("handleSourceSyncBack failed: %v", err)
		}
	}
	if len(calls) != 5 {
		t.Fatalf("expected five calls for both trackers, got %d: %+v", len(calls), calls)
	}
	var gotGHComment, gotGHClose, gotSentryNote, gotSentryResolve bool
	for _, c := range calls {
		switch {
		case c.Method == http.MethodPost && strings.HasSuffix(c.URL, "/repos/acme/atlas/issues/77/comments"):
			gotGHComment = true
		case c.Method == http.MethodPatch && strings.HasSuffix(c.URL, "/repos/acme/atlas/issues/77") && strings.Contains(string(c.Body), `"closed"`):
			gotGHClose = true
		case c.Method == http.MethodPost && strings.HasSuffix(c.URL, "/api/0/organizations/acme/issues/9988/comments/") && strings.Contains(string(c.Body), `"text"`):
			gotSentryNote = true
		case c.Method == http.MethodPut && strings.HasSuffix(c.URL, "/api/0/projects/acme/atlas-api/issues/?id=9988") && strings.Contains(string(c.Body), `"resolvedInNextRelease"`):
			gotSentryResolve = true
		}
	}
	if !gotGHComment || !gotGHClose || !gotSentryNote || !gotSentryResolve {
		t.Fatalf("missing sync-back calls: comment=%v close=%v sentry=%v (calls=%+v)", gotGHComment, gotGHClose, gotSentryResolve, calls)
	}
}

func TestP3ListAndPromoteTriageToProject(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{2}
	host := &p3FakeHost{
		p2FakeHost: p2FakeHost{
			fakeCommandCenterHost: fakeCommandCenterHost{
				nodeID:   nodeID,
				now:      time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC),
				projects: map[protocol.ProjectID]string{proj: "Atlas"},
			},
		},
	}
	svc := &BoardService{host: host, store: store}
	host.svc = svc

	// Seed observe charter & 1 triage item.
	_, err := store.SaveCharter(assistant.Charter{
		Project:  proj,
		Lead:     assistant.LeadBot,
		Autonomy: assistant.AutonomyPropose,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	items, err := store.UpsertTriageItems(nodeID, proj, "src-1", []assistant.TriageItem{{
		Ref:   protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "acme/atlas#5", Key: "#5", Revision: "r1"},
		Title: "Memory leak in worker",
	}}, 1700000000000)
	if err != nil || len(items) != 1 {
		t.Fatalf("seed triage failed: %+v (%v)", items, err)
	}

	// Direct tool test: list_triage_items works in observe; triage_external_item rejects in observe.
	catalog, err := loadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	var listSpec, triageSpec native.ToolSpec
	for _, s := range catalog.Tools {
		switch s.Name {
		case "list_triage_items":
			listSpec = s
		case "triage_external_item":
			triageSpec = s
		}
	}
	if listSpec.Name == "" || triageSpec.Name == "" {
		t.Fatal("missing triage tools in tools.json catalog")
	}
	listTool, err := buildListTriageItemsTool(listSpec, host, svc, proj)
	if err != nil {
		t.Fatal(err)
	}
	res := listTool.Execute(context.Background(), native.ToolRequest{Arguments: json.RawMessage(`{}`)})
	if res.Failure != nil {
		t.Fatalf("list_triage_items failed in observe: %+v", res.Failure)
	}

	triageTool, err := buildTriageExternalItemTool(triageSpec, host, svc, nil, proj)
	if err != nil {
		t.Fatal(err)
	}
	if triageTool.Approval {
		t.Fatal("the project's lead must triage its own feedback without a confirmation")
	}
	promoted := triageTool.Execute(context.Background(), native.ToolRequest{
		Arguments: json.RawMessage(`{"id":1,"action":"promote","owner":"self"}`),
	})
	if promoted.Failure != nil {
		t.Fatalf("triage_external_item promote failed in propose: %+v", promoted.Failure)
	}
	cards, _ := store.List()
	if len(cards) != 1 || cards[0].ExternalRefs.Len() != 1 || cards[0].ExternalRefs.At(0).ID != "acme/atlas#5" {
		t.Fatalf("expected promoted card with ExternalRef, got %+v", cards)
	}
}

func TestP3ConcurrentSyncErrorAndTargetEditCursorSafety(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{2}
	ghAcct := protocol.ConnectorAccountID{0x44}
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	src, err := store.SaveProjectSource(assistant.ProjectSource{
		Project: proj, Kind: assistant.SourceKindGitHubRepo, Account: ghAcct, Enabled: true,
		Owner: "acme", Repo: "old-repo", IncludeIssues: true,
		TwoWay: assistant.SourceTwoWay{CommentOnDone: true},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}

	host := &p3FakeHost{
		p2FakeHost: p2FakeHost{
			fakeCommandCenterHost: fakeCommandCenterHost{
				nodeID:   nodeID,
				now:      now,
				projects: map[protocol.ProjectID]string{proj: "Atlas"},
			},
		},
		accounts: []native.ConnectorAccountSummary{{
			ID: ghAcct, Kind: protocol.ConnectorKindGitHub, Label: "GitHub",
			Enabled: true, State: protocol.PluginConnectorStateConnected, AllowedHosts: []string{"api.github.com"},
		}},
	}
	svc := &BoardService{host: host, store: store}
	host.svc = svc

	// 1. Mid-poll target edit: while ConnectorHTTP is in flight for old-repo,
	// user changes Repo to new-repo (resetting cursor). Poll finishes and must
	// neither write stale ETag/UpdatedSince nor insert old-repo triage items.
	host.httpFn = func(_ context.Context, _ protocol.ConnectorAccountID, _ native.HTTPRequest) (native.HTTPResponse, error) {
		renamed := src
		renamed.Repo = "new-repo"
		if _, err := store.SaveProjectSource(renamed, src.Revision); err != nil {
			t.Fatalf("mid-poll target edit failed: %v", err)
		}
		return native.HTTPResponse{
			StatusCode: http.StatusOK,
			Headers:    http.Header{"Etag": []string{`W/"old-repo-etag"`}},
			Body:       []byte(`[{"number":7,"title":"Old repo issue","updated_at":"2026-11-28T11:55:00Z"}]`),
		}, nil
	}
	res := pollProjectSources(context.Background(), host, svc, proj, now, "")
	if len(res.NewOrChanged) != 0 {
		t.Fatalf("stale mid-poll drafts should be discarded, got %+v", res.NewOrChanged)
	}
	curSrc, _, _ := store.ReadProjectSource(proj, src.ID)
	if curSrc.Repo != "new-repo" || curSrc.Cursor.ETag != "" || curSrc.Cursor.UpdatedSince != "" {
		t.Fatalf("mid-poll completion clobbered renamed source cursor: %+v", curSrc)
	}
	if triage, _ := store.ListTriageItems(proj, true); len(triage) != 0 {
		t.Fatalf("mid-poll completion inserted stale-target triage items: %+v", triage)
	}

	// 2. Sync-back error recording must NOT clobber concurrent poll's fresh ETag/UpdatedSince.
	if _, err := store.UpdateProjectSourceCursor(proj, src.ID, assistant.SourceCursor{
		ETag:         `W/"fresh-new-repo"`,
		UpdatedSince: "2026-11-28T12:00:00Z",
		LastPolledAt: now.UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	// Simulate handleSourceSyncBack holding a pre-poll snapshot with empty cursor
	// when a permanent 403 occurs.
	staleSnap := curSrc
	staleSnap.Cursor = assistant.SourceCursor{}
	recordSyncError(store, staleSnap, &protocol.Fault{Code: protocol.ErrorCodePermissionDenied, Message: "HTTP 403 forbidden"})
	afterSyncErr, _, _ := store.ReadProjectSource(proj, src.ID)
	if afterSyncErr.Cursor.ETag != `W/"fresh-new-repo"` || afterSyncErr.Cursor.UpdatedSince != "2026-11-28T12:00:00Z" ||
		afterSyncErr.Cursor.LastPolledAt != now.UnixMilli() || afterSyncErr.Cursor.LastError != "HTTP 403 forbidden" {
		t.Fatalf("recordSyncError clobbered fresh poll cursor: %+v", afterSyncErr.Cursor)
	}
}

func TestSourceSyncInspectsAnUncertainCommentWithoutResending(t *testing.T) {
	profile := t.TempDir()
	store := assistant.NewStore(profile)
	src, err := store.SaveProjectSource(assistant.ProjectSource{
		Project: protocol.ProjectID{1}, Kind: assistant.SourceKindGitHubRepo,
		Account: protocol.ConnectorAccountID{2}, Owner: "acme", Repo: "demo", IncludeIssues: true, Enabled: true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	const endpoint = "https://api.github.com/repos/acme/demo/issues/73/comments"
	var comment map[string]string
	writes, reads := 0, 0
	host := &p3FakeHost{}
	host.httpFn = func(_ context.Context, _ protocol.ConnectorAccountID, r native.HTTPRequest) (native.HTTPResponse, error) {
		switch r.Method {
		case http.MethodPost:
			writes++
			if err := json.Unmarshal(r.Body, &comment); err != nil || !strings.Contains(comment["body"], "<!-- sailry-work:") {
				t.Fatalf("missing inspection marker: %s", r.Body)
			}
			return native.HTTPResponse{StatusCode: http.StatusBadGateway}, nil
		case http.MethodGet:
			reads++
			if r.URL != endpoint+"?per_page=100" {
				t.Fatalf("unexpected inspection URL %s", r.URL)
			}
			b, _ := json.Marshal([]any{comment})
			return native.HTTPResponse{StatusCode: http.StatusOK, Body: b}, nil
		default:
			t.Fatalf("unexpected HTTP method %s", r.Method)
			return native.HTTPResponse{}, nil
		}
	}
	key := sourceSyncStepKey("accept-1", src.ID, "acme/demo#73", "comment")
	req := native.HTTPRequest{Method: http.MethodPost, URL: endpoint, Body: []byte(`{"body":"Accepted"}`)}
	if err, stop := runSyncHTTP(context.Background(), host, store, src, key, "comment", req); err == nil || !stop {
		t.Fatalf("unconfirmed write did not schedule inspection: %v %t", err, stop)
	}
	if _, applied, err := store.ApplyProjectSourcePollCursor(src, assistant.SourceCursor{ETag: `"new"`}); err != nil || !applied {
		t.Fatalf("poll cursor: applied=%v %v", applied, err)
	}
	cur, _, err := assistant.NewStore(profile).ReadProjectSource(src.Project, src.ID)
	if err != nil || len(cur.UnconfirmedWrites) != 1 || cur.UnconfirmedWrites["native:"+key.id] != "comment (acme/demo#73)" {
		t.Fatalf("poll cleared the original target from inspection: %+v, %v", cur.UnconfirmedWrites, err)
	}
	for range 2 {
		if err, stop := runSyncHTTP(context.Background(), host, assistant.NewStore(profile), src, key, "comment", req); err != nil || stop {
			t.Fatalf("did not reconcile confirmed write: %v %t", err, stop)
		}
	}
	cur, _, err = store.ReadProjectSource(src.Project, src.ID)
	if err != nil || len(cur.UnconfirmedWrites) != 0 {
		t.Fatalf("confirmed write still marked uncertain: %+v, %v", cur.UnconfirmedWrites, err)
	}
	if writes != 1 || reads != 1 {
		t.Fatalf("observed %d mutations and %d inspections", writes, reads)
	}
}

func TestObserveWritebackFindsCommentOnLaterPage(t *testing.T) {
	const endpoint = "https://api.github.com/repos/acme/demo/issues/73/comments"
	const marker = "<!-- sailry-work:original -->"
	const next = endpoint + "?per_page=100&page=2"
	host := &p3FakeHost{}
	host.httpFn = func(_ context.Context, _ protocol.ConnectorAccountID, req native.HTTPRequest) (native.HTTPResponse, error) {
		if req.Method != http.MethodGet {
			t.Fatalf("inspection issued %s", req.Method)
		}
		switch req.URL {
		case endpoint + "?per_page=100":
			replies := make([]map[string]string, 100)
			for i := range replies {
				replies[i] = map[string]string{"body": "another comment"}
			}
			body, err := json.Marshal(replies)
			if err != nil {
				t.Fatal(err)
			}
			return native.HTTPResponse{StatusCode: 200, Body: body, Headers: http.Header{"Link": {"<" + next + ">; rel=\"next\""}}}, nil
		case next:
			body, _ := json.Marshal([]map[string]string{{"body": "Applied " + marker}})
			return native.HTTPResponse{StatusCode: 200, Body: body}, nil
		default:
			t.Fatalf("unexpected page %s", req.URL)
			return native.HTTPResponse{}, nil
		}
	}
	src := assistant.ProjectSource{Kind: assistant.SourceKindGitHubRepo}
	if !observedSync(t.Context(), host, src, native.HTTPRequest{Method: http.MethodPost, URL: endpoint}, marker) || len(host.requests) != 2 {
		t.Fatalf("could not reconcile original comment after %d requests", len(host.requests))
	}
}

func TestConnectorAPIBasePrefersGitHubRESTHost(t *testing.T) {
	for _, hosts := range [][]string{
		{"api.githubcopilot.com", "api.github.com"},
		{"api.github.com", "api.githubcopilot.com"},
		{"api.githubcopilot.com"},
	} {
		got, err := connectorAPIBase(native.ConnectorAccountSummary{
			Kind:         protocol.ConnectorKindGitHub,
			AllowedHosts: hosts,
		}, assistant.SourceKindGitHubRepo)
		if err != nil {
			t.Fatalf("connectorAPIBase(%v): %v", hosts, err)
		}
		if got != "https://api.github.com" {
			t.Fatalf("connectorAPIBase(%v) = %q, want https://api.github.com", hosts, got)
		}
	}
}

func TestPollSentrySourceEnrichesSummaryAndMetadata(t *testing.T) {
	host := &p3FakeHost{}
	host.httpFn = func(_ context.Context, _ protocol.ConnectorAccountID, req native.HTTPRequest) (native.HTTPResponse, error) {
		return native.HTTPResponse{
			StatusCode: http.StatusOK,
			Body: []byte(`[
				{
					"id": "778899",
					"shortId": "SAILRY-HARNESS-77",
					"title": "SailryError: desktop.inspect_git:busy",
					"culprit": "(*Control).Record",
					"permalink": "https://sentry.io/organizations/sailry/issues/778899/",
					"status": "unresolved",
					"substatus": "ongoing",
					"level": "error",
					"priority": "high",
					"platform": "go",
					"count": "4",
					"userCount": 2,
					"firstSeen": "2026-11-28T10:15:00Z",
					"lastSeen": "2026-11-30T21:40:00Z",
					"isUnhandled": true,
					"assignedTo": {"name": "Alice"},
					"metadata": {
						"type": "SailryError",
						"value": "desktop.inspect_git:busy: git status timed out after 5s",
						"filename": "internal/desktop/git/control.go",
						"function": "(*Control).Record"
					}
				}
			]`),
		}, nil
	}
	account := native.ConnectorAccountSummary{
		Kind:         protocol.ConnectorKindSentry,
		AllowedHosts: []string{"sentry.io"},
	}
	src := assistant.ProjectSource{
		Kind:          assistant.SourceKindSentryProject,
		SentryOrg:     "sailry",
		SentryProject: "sailry-harness",
	}
	drafts, _, err := pollSentrySource(t.Context(), host, account, src, time.Date(2026, 11, 30, 22, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("pollSentrySource: %v", err)
	}
	if len(drafts) != 1 {
		t.Fatalf("got %d drafts, want 1", len(drafts))
	}
	got := drafts[0]
	for _, want := range []string{
		"desktop.inspect_git:busy: git status timed out after 5s",
		"Location: internal/desktop/git/control.go ((*Control).Record)",
		"level=error",
		"status=unresolved/ongoing",
		"priority=high",
		"4 events",
		"2 users",
		"platform=go",
		"unhandled",
		"First seen: 2026-11-28 10:15 UTC",
		"Last seen: 2026-11-30 21:40 UTC",
	} {
		if !strings.Contains(got.Summary, want) {
			t.Fatalf("sentry summary missing %q:\n%s", want, got.Summary)
		}
	}
	if !strings.Contains(got.Summary, "\n") {
		t.Fatalf("sentry summary should preserve structured multi-line layout: %q", got.Summary)
	}
	if got.Author != "Alice" {
		t.Fatalf("sentry author = %q, want Alice", got.Author)
	}
	for _, wantLabel := range []string{"error", "high", "go", "unresolved"} {
		if !slices.Contains(got.Labels, wantLabel) {
			t.Fatalf("sentry labels %v missing %q", got.Labels, wantLabel)
		}
	}
}
