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
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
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

	// Charter changes must not create recurring reports.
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
