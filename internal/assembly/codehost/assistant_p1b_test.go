package codehost_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/jonboulle/clockwork"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistantnode "github.com/sailry/sailry-code/modules/code/tasks/node"
	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

type spyWakeModule struct {
	inner  node.Module
	mu     sync.Mutex
	host   node.Host
	events []node.WakeEvent
}

func (s *spyWakeModule) ID() string                { return s.inner.ID() }
func (s *spyWakeModule) ReplacesPlugins() []string { return s.inner.ReplacesPlugins() }
func (s *spyWakeModule) Catalog() []node.ToolMeta  { return s.inner.Catalog() }
func (s *spyWakeModule) ProvidesDiscussionTools() bool {
	p, ok := s.inner.(node.DiscussionToolProvider)
	return ok && p.ProvidesDiscussionTools()
}
func (s *spyWakeModule) ReadOnlyConversation(a nativeprotocol.ConversationAssociation) bool {
	p, ok := s.inner.(node.ConversationHistoryProvider)
	return ok && p.ReadOnlyConversation(a)
}
func (s *spyWakeModule) DirectoryDiscussions() []node.DirectoryDiscussion {
	if p, ok := s.inner.(node.DirectoryDiscussionProvider); ok {
		return p.DirectoryDiscussions()
	}
	return nil
}
func (s *spyWakeModule) ToolsForTurn(ctx context.Context, host node.Host, inv *node.AgentInvocation) ([]node.Tool, error) {
	return s.inner.ToolsForTurn(ctx, host, inv)
}
func (s *spyWakeModule) OpenModuleService(ctx context.Context, profilePath string) (node.ModuleService, error) {
	if host, _, ok := node.ModuleCallEnvironment(ctx); ok && host != nil {
		s.mu.Lock()
		s.host = host
		s.mu.Unlock()
	}
	return s.inner.(node.ModuleServiceProvider).OpenModuleService(ctx, profilePath)
}
func (s *spyWakeModule) WakeNamespace() string {
	return s.inner.(node.WakeProvider).WakeNamespace()
}
func (s *spyWakeModule) OnWake(ctx context.Context, host node.Host, event node.WakeEvent) error {
	s.mu.Lock()
	s.events = append(s.events, event)
	s.mu.Unlock()
	return s.inner.(node.WakeProvider).OnWake(ctx, host, event)
}
func (s *spyWakeModule) ProjectWorkDefaults(ctx context.Context, host node.Host, input nativeprotocol.StartProjectTaskInput) (*nativeprotocol.RoleModel, *nativeprotocol.Permission) {
	if p, ok := s.inner.(node.ProjectWorkDefaultsProvider); ok {
		return p.ProjectWorkDefaults(ctx, host, input)
	}
	return nil, nil
}
func (s *spyWakeModule) OnTurnCompleted(ctx context.Context, host node.Host, ev node.TurnCompletionEvent) {
	if p, ok := s.inner.(node.TurnCompletionObserver); ok {
		p.OnTurnCompleted(ctx, host, ev)
	}
}
func (s *spyWakeModule) OnApprovalPending(ctx context.Context, host node.Host, ev node.ApprovalPendingEvent) {
	if p, ok := s.inner.(node.ApprovalPendingObserver); ok {
		p.OnApprovalPending(ctx, host, ev)
	}
}
func (s *spyWakeModule) Events() []node.WakeEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.events)
}
func (s *spyWakeModule) Host() node.Host {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.host
}

func assemblyWithAssistantSpy(spy *spyWakeModule) node.Assembly {
	base := codehost.Assembly()
	out := make([]node.Module, 0, len(base.Modules))
	for _, m := range base.Modules {
		if m.ID() == "tasks" {
			spy.inner = m
			out = append(out, spy)
			continue
		}
		out = append(out, m)
	}
	base.Modules = out
	return base
}

type countingScriptModel struct {
	*nodetest.Script
	calls   atomic.Int64
	mu      sync.Mutex
	prompts []string
}

func (m *countingScriptModel) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	m.calls.Add(1)
	var b strings.Builder
	for _, msg := range call.Prompt {
		for _, part := range msg.Content {
			if txt, ok := fantasy.AsMessagePart[fantasy.TextPart](part); ok {
				b.WriteString(txt.Text)
				b.WriteByte('\n')
			}
		}
	}
	m.mu.Lock()
	m.prompts = append(m.prompts, b.String())
	m.mu.Unlock()
	return m.Script.Stream(ctx, call)
}

func (m *countingScriptModel) CallCount() int64 { return m.calls.Load() }

func (m *countingScriptModel) Prompts() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.prompts)
}

func seedP1bNodeDefaults(t *testing.T, owner *node.Node, config protocol.SessionConfig) {
	t.Helper()
	nodetest.SeedDefaults(t, owner, config)
}

func readP1bConversation(t *testing.T, owner *node.Node, session protocol.SessionID) protocol.ConversationHistory {
	t.Helper()
	var history protocol.ConversationHistory
	if err := sdktest.Inspect(owner).Store().Node.Read(t.Context(), func(db *sql.Conn) error {
		var err error
		history, err = sdktest.ReadConversation(t.Context(), db, session, nil, 100)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return history
}

func waitP1b(t *testing.T, timeout time.Duration, desc string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ready() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func findNoticeByKey(snap protocol.Snapshot, key string) (nativeprotocol.NotificationNotice, bool) {
	for _, n := range snap.Notifications {
		if n.Content.Key == key {
			return n, true
		}
	}
	return nativeprotocol.NotificationNotice{}, false
}

func TestAssistantP1bBriefScheduleNoChangeShortcutAndIdempotency(t *testing.T) {
	t.Parallel()
	profile := filepath.Join(t.TempDir(), "profile")
	// Monday 2026-11-23 08:55 UTC.
	clock := clockwork.NewFakeClockAt(time.Date(2026, 11, 23, 8, 55, 0, 0, time.UTC))

	script := nodetest.NewScript(
		nodetest.Step{
			ID:   "mon-brief",
			Tool: "post_project_report",
			Arguments: nodetest.Arguments(map[string]any{
				"kind": "brief", "health": "on_track", "summary": "Monday brief: #T-1 tracked",
				"done": []string{"Triaged board"}, "doing": []string{"Monitoring #T-1"},
				"items": []uint64{1},
			}),
		},
		nodetest.Step{},
	)
	model := &countingScriptModel{Script: script}
	spy1 := &spyWakeModule{}

	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly:      assemblyWithAssistantSpy(spy1),
		DispatchClock: clock,
		Model:         func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) { return model, nil },
	})
	stoppedOwner1 := false
	t.Cleanup(func() {
		if !stoppedOwner1 {
			_ = owner.Stop(context.Background())
		}
	})

	config := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	seedP1bNodeDefaults(t, owner, config)

	alpha := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Alpha", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})

	// Create an owned Todo card (#T-1) so Monday brief sees recent activity (HasChanges == true),
	// and once Cursor advances past it (with no open inbox / unowned / stale items), Tuesday has no changes.
	card1, fault := callAssistantBoard[assistant.Item](t, owner, "card_create", alpha.ID, map[string]any{
		"title": "Verify checkout metrics", "project": alpha.ID, "owner": "self",
	})
	if fault != nil || card1.ID == 0 {
		t.Fatalf("card_create failed: item=%+v fault=%+v", card1, fault)
	}

	charter, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{
		"project":           alpha.ID,
		"expected_revision": 0,
		"lead":              assistant.LeadBot,
		"goal":              "Keep checkout reliable",
		"autonomy":          assistant.AutonomyPropose,
		"brief": assistant.BriefSchedule{
			Enabled:  true,
			Weekdays: []int{1, 2, 3, 4, 5},
			Hour:     9,
			Minute:   0,
			Timezone: "UTC",
		},
	})
	if fault != nil {
		t.Fatalf("charter_save failed: %+v", fault)
	}

	// Verify brief wake schedule was reconciled onto Harness dispatch.
	schedules, err := spy1.Host().ListWakeSchedules(t.Context(), "brief/")
	if err != nil || len(schedules) != 1 || schedules[0].Key != "brief/"+alpha.ID.String() || !schedules[0].Enabled {
		t.Fatalf("expected 1 enabled brief wake schedule, got %+v (err=%v)", schedules, err)
	}

	// 1. Advance clock past Monday 09:00 UTC -> scheduled brief fires -> model runs Daily brief turn.
	clock.Advance(6 * time.Minute)
	owner.CheckSchedules()

	store := assistant.NewStore(profile)
	var mondayReport assistant.Report
	waitP1b(t, 12*time.Second, "Monday scheduled brief report", func() bool {
		reps, err := store.ListReports(alpha.ID, 5)
		if err != nil || len(reps) < 1 {
			return false
		}
		mondayReport = reps[0]
		return mondayReport.Summary == "Monday brief: #T-1 tracked"
	})

	updatedCharter, ok, err := store.ReadCharter(alpha.ID)
	if err != nil || !ok {
		t.Fatalf("ReadCharter: ok=%v err=%v", ok, err)
	}
	if updatedCharter.Session == (protocol.SessionID{}) {
		t.Fatalf("expected Charter.Session to be bound after brief wake: %+v", updatedCharter)
	}
	if updatedCharter.Health != assistant.HealthOnTrack || updatedCharter.Status != "Monday brief: #T-1 tracked" || updatedCharter.Cursor == 0 {
		t.Fatalf("Charter not updated by Monday brief: %+v", updatedCharter)
	}

	// Verify TurnOrigin metadata on the lead conversation run.
	waitP1b(t, 10*time.Second, "Monday lead turn completion", func() bool {
		hist := readP1bConversation(t, owner, updatedCharter.Session)
		return len(hist.Page.Runs) == 1 && hist.Page.Runs[0].Status == protocol.ConversationStatusCompleted
	})
	hist1 := readP1bConversation(t, owner, updatedCharter.Session)
	origin := hist1.Page.Runs[0].TurnOrigin
	if origin == nil || origin.Label != "Daily brief" || origin.Locales["zh-CN"] != "每日简报" {
		t.Fatalf("unexpected Monday brief TurnOrigin: %+v", origin)
	}

	// Verify actionable H3 notice was published with Target.Page == "page:bot" and stable Key.
	mondayNoticeKey := "brief:" + alpha.ID.String() + ":1"
	var mondayNotice nativeprotocol.NotificationNotice
	waitP1b(t, 5*time.Second, "Monday brief H3 notice", func() bool {
		var found bool
		mondayNotice, found = findNoticeByKey(nodetest.Snapshot(t, owner), mondayNoticeKey)
		return found
	})
	if mondayNotice.Content.Target == nil || mondayNotice.Content.Target.Page != "page:bot" {
		t.Fatalf("Monday notice missing Target.Page: %+v", mondayNotice.Content)
	}
	var payload assistant.NoticePayload
	if err := json.Unmarshal(mondayNotice.Content.Target.Payload, &payload); err != nil {
		t.Fatalf("unmarshal notice payload: %v", err)
	}
	if payload.Kind != string(assistant.InboxBrief) || payload.Project != alpha.ID.String() || payload.Tab != "reports" {
		t.Fatalf("unexpected Monday notice payload: %+v", payload)
	}

	// Resolve Monday's brief inbox item so the project has zero open inbox items -> resolves H3 notice too!
	openInbox, err := store.ListInbox(alpha.ID, false)
	if err != nil || len(openInbox) != 1 {
		t.Fatalf("expected 1 open brief inbox item, got %+v (%v)", openInbox, err)
	}
	if _, fault := callAssistantBoard[assistant.InboxItem](t, owner, "inbox_resolve", alpha.ID, map[string]any{
		"id": openInbox[0].ID, "state": assistant.InboxResolved,
	}); fault != nil {
		t.Fatalf("inbox_resolve failed: %+v", fault)
	}
	waitP1b(t, 5*time.Second, "Monday brief notice resolution", func() bool {
		_, found := findNoticeByKey(nodetest.Snapshot(t, owner), mondayNoticeKey)
		return !found
	})

	// 2. Advance 24 hours to Tuesday 09:01 UTC with NO changes -> Go shortcut writes report with ZERO model calls!
	callsBeforeTuesday := model.CallCount()
	clock.Advance(24 * time.Hour)
	owner.CheckSchedules()

	var tuesdayReport assistant.Report
	waitP1b(t, 10*time.Second, "Tuesday no-change brief report", func() bool {
		reps, err := store.ListReports(alpha.ID, 5)
		if err != nil || len(reps) < 2 {
			return false
		}
		tuesdayReport = reps[0]
		return tuesdayReport.Summary == "No changes since the last brief."
	})
	if got := model.CallCount(); got != callsBeforeTuesday {
		t.Fatalf("no-change brief called model! before=%d after=%d", callsBeforeTuesday, got)
	}
	if inbox, err := store.ListInbox(alpha.ID, false); err != nil || len(inbox) != 0 {
		t.Fatalf("Tuesday's quiet brief opened an inbox item: %+v, %v", inbox, err)
	}
	tuesdayNoticeKey := assistant.BriefInboxKey(alpha.ID, tuesdayReport.ID)
	if _, found := findNoticeByKey(nodetest.Snapshot(t, owner), tuesdayNoticeKey); found {
		t.Fatal("Tuesday's quiet brief triggered a notification")
	}

	// 3. Duplicate / restarted delivery with the SAME WakeEvent.ID runs only once!
	//    Create a new task (#T-2) so Wednesday brief has changes and queues a turn with IdempotencyKey == event.ID.
	if _, fault := callAssistantBoard[assistant.Item](t, owner, "card_create", alpha.ID, map[string]any{
		"title": "Follow-up index check", "project": alpha.ID, "owner": "self",
	}); fault != nil {
		t.Fatalf("card_create #2 failed: %+v", fault)
	}
	script.Reset(
		nodetest.Step{
			ID:   "wed-brief",
			Tool: "post_project_report",
			Arguments: nodetest.Arguments(map[string]any{
				"kind": "brief", "health": "on_track", "summary": "Wednesday brief: #T-2 created",
				"items": []uint64{2},
			}),
		},
		nodetest.Step{},
	)
	eventsBeforeWed := len(spy1.Events())
	clock.Advance(24 * time.Hour)
	owner.CheckSchedules()

	waitP1b(t, 12*time.Second, "Wednesday scheduled brief report", func() bool {
		reps, err := store.ListReports(alpha.ID, 5)
		return err == nil && len(reps) >= 3 && reps[0].Summary == "Wednesday brief: #T-2 created"
	})
	waitP1b(t, 10*time.Second, "Wednesday lead turn completion", func() bool {
		hist := readP1bConversation(t, owner, updatedCharter.Session)
		return len(hist.Page.Runs) == 2 && hist.Page.Runs[1].Status == protocol.ConversationStatusCompleted
	})

	allEvents := spy1.Events()
	if len(allEvents) <= eventsBeforeWed {
		t.Fatalf("expected Wednesday WakeEvent to be recorded")
	}
	wedEvent := allEvents[len(allEvents)-1]
	if wedEvent.ID == (nativeprotocol.EventID{}) {
		t.Fatalf("expected non-zero WakeEvent.ID on Wednesday event: %+v", wedEvent)
	}

	// Stop Node #1 and restart Node #2 on the SAME profile, then replay the exact same WakeEvent.ID!
	if err := owner.Stop(context.Background()); err != nil {
		t.Fatalf("stop owner1: %v", err)
	}
	stoppedOwner1 = true

	script2 := nodetest.NewScript() // 0 steps: any unexpected model call will immediately fail!
	model2 := &countingScriptModel{Script: script2}
	spy2 := &spyWakeModule{}
	owner2 := nodetest.Start(t, profile, nil, node.Options{
		Assembly:      assemblyWithAssistantSpy(spy2),
		DispatchClock: clock,
		Model:         func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) { return model2, nil },
	})
	t.Cleanup(func() { _ = owner2.Stop(context.Background()) })

	// Create another task so digest.HasChanges is true on Node #2, ensuring replay actually hits QueueModuleTurn!
	if _, fault := callAssistantBoard[assistant.Item](t, owner2, "card_create", alpha.ID, map[string]any{
		"title": "Post-restart card", "project": alpha.ID, "owner": "self",
	}); fault != nil {
		t.Fatalf("card_create #3 failed: %+v", fault)
	}

	// Replaying the exact same WakeEvent.ID after restart must be a no-op via Harness 7-day turn idempotency.
	if err := assistantnode.Module().(node.WakeProvider).OnWake(t.Context(), spy2.Host(), wedEvent); err != nil {
		t.Fatalf("duplicate OnWake replay returned error: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	histAfterReplay := readP1bConversation(t, owner2, updatedCharter.Session)
	if len(histAfterReplay.Page.Runs) != 2 {
		t.Fatalf("duplicate WakeEvent.ID queued a duplicate turn across restart: runs=%d", len(histAfterReplay.Page.Runs))
	}
	if model2.CallCount() != 0 {
		t.Fatalf("duplicate WakeEvent.ID invoked model %d times after restart", model2.CallCount())
	}

	// Verify startup reconcile kept the brief schedule intact without duplication.
	schedules2, err := spy2.Host().ListWakeSchedules(t.Context(), "brief/")
	if err != nil || len(schedules2) != 1 || schedules2[0].Key != "brief/"+alpha.ID.String() {
		t.Fatalf("expected 1 brief schedule after restart reconcile, got %+v (err=%v)", schedules2, err)
	}
	// Suppress unused warning on initial charter value.
	if charter.Revision != 1 {
		t.Fatalf("unexpected initial charter revision: %d", charter.Revision)
	}
}

func TestAssistantProjectReviewNoticesAndScheduleRemoval(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")

	spy := &spyWakeModule{}

	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly: assemblyWithAssistantSpy(spy),
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	config := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	config.Mode = protocol.WorkModeCode
	seedP1bNodeDefaults(t, owner, config)

	gamma := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Gamma", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})
	charterG, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", gamma.ID, map[string]any{
		"project":           gamma.ID,
		"expected_revision": 0,
		"lead":              assistant.LeadBot,
		"goal":              "Deliver Gamma v2",
		"autonomy":          assistant.AutonomyPropose,
		"brief": assistant.BriefSchedule{
			Enabled:  true,
			Weekdays: []int{1, 2, 3, 4, 5},
			Hour:     9,
			Minute:   30,
			Timezone: "UTC",
		},
	})
	if fault != nil {
		t.Fatalf("charter_save Gamma failed: %+v", fault)
	}

	// 2. Delivering a task publishes a review H3 notice; accepting resolves it!
	card, fault := callAssistantBoard[assistant.Item](t, owner, "card_create", gamma.ID, map[string]any{
		"title": "Add latency dashboard", "project": gamma.ID, "owner": "self",
	})
	if fault != nil {
		t.Fatalf("card_create failed: %+v", fault)
	}
	card, fault = callAssistantBoard[assistant.Item](t, owner, "card_move", gamma.ID, map[string]any{
		"item": card.ID, "revision": card.Revision, "status": assistant.InProgress, "owner": "self",
	})
	if fault != nil {
		t.Fatalf("card_move failed: %+v", fault)
	}
	delivered, fault := callAssistantBoard[assistant.Item](t, owner, "card_deliver", gamma.ID, map[string]any{
		"item": card.ID, "revision": card.Revision, "text": "Dashboard deployed.",
	})
	if fault != nil {
		t.Fatalf("card_deliver failed: %+v", fault)
	}
	reviewKey := assistant.ReviewInboxKey(gamma.ID, delivered.ID, delivered.DeliveryVersion)
	var review nativeprotocol.NotificationNotice
	waitP1b(t, 5*time.Second, "review notice after card_deliver", func() bool {
		var found bool
		review, found = findNoticeByKey(nodetest.Snapshot(t, owner), reviewKey)
		return found
	})
	target := review.Content.Target
	if target == nil || target.Page != "page:bot" {
		t.Fatalf("review did not target the Code route: %+v", target)
	}
	var payload assistant.NoticePayload
	if err := json.Unmarshal(target.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	inbox, err := assistant.NewStore(profile).ListInbox(gamma.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if payload.Kind != string(assistant.InboxReview) || payload.Project != gamma.ID.String() ||
		payload.Item != delivered.ID || !slices.ContainsFunc(inbox, func(item assistant.InboxItem) bool {
		return item.ID == payload.InboxID && item.Key == reviewKey && item.Item == delivered.ID
	}) {
		t.Fatalf("review link does not identify the delivered card and pending Activity item: %+v", payload)
	}
	if _, fault := callAssistantBoard[assistant.Item](t, owner, "card_accept", gamma.ID, map[string]any{
		"item": delivered.ID, "revision": delivered.Revision, "note": "Approved.",
	}); fault != nil {
		t.Fatalf("card_accept failed: %+v", fault)
	}
	waitP1b(t, 5*time.Second, "review H3 notice cleared after card_accept", func() bool {
		_, found := findNoticeByKey(nodetest.Snapshot(t, owner), reviewKey)
		return !found
	})

	// 3. Deleting Gamma's charter removes its brief wake schedule!
	store := assistant.NewStore(profile)
	latestG, ok, err := store.ReadCharter(gamma.ID)
	if err != nil || !ok {
		t.Fatalf("ReadCharter Gamma: ok=%v err=%v", ok, err)
	}
	if _, fault := callAssistantBoard[map[string]any](t, owner, "charter_delete", gamma.ID, map[string]any{
		"project": gamma.ID, "expected_revision": latestG.Revision,
	}); fault != nil {
		t.Fatalf("charter_delete failed: %+v", fault)
	}
	remSchedules, err := spy.Host().ListWakeSchedules(t.Context(), "brief/")
	if err != nil || len(remSchedules) != 0 {
		t.Fatalf("expected brief schedule removed after charter_delete, got %+v (err=%v)", remSchedules, err)
	}
	_ = charterG
}
