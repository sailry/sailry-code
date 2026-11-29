package desktop

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	testprotocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestP4HealthTrendDerivation(t *testing.T) {
	projA := protocol.ProjectID{1}
	projB := protocol.ProjectID{2}

	reports := []service.Report{
		// Project A: 10 non-unknown reports + 1 unknown -> last 8 oldest -> newest.
		{ID: 1, Project: projA, Health: service.HealthOffTrack, At: 100},
		{ID: 2, Project: projA, Health: service.HealthOffTrack, At: 200},
		{ID: 3, Project: projA, Health: service.HealthAtRisk, At: 300},
		{ID: 4, Project: projA, Health: service.HealthOnTrack, At: 400},
		{ID: 5, Project: projA, Health: service.HealthUnknown, At: 450}, // skipped
		{ID: 6, Project: projA, Health: service.HealthAtRisk, At: 500},
		{ID: 7, Project: projA, Health: service.HealthOnTrack, At: 600},
		{ID: 8, Project: projA, Health: service.HealthOnTrack, At: 700},
		{ID: 9, Project: projA, Health: service.HealthAtRisk, At: 800},
		{ID: 10, Project: projA, Health: service.HealthOffTrack, At: 900},
		{ID: 11, Project: projA, Health: service.HealthOnTrack, At: 1000},
		// Project B: 2 reports out of timestamp order.
		{ID: 21, Project: projB, Health: service.HealthOnTrack, At: 500},
		{ID: 20, Project: projB, Health: service.HealthAtRisk, At: 100},
		// Unknown only (ignored).
		{ID: 30, Project: protocol.ProjectID{3}, Health: service.HealthUnknown, At: 999},
	}

	trends := buildProjectHealthTrends(reports, overviewHealthTrendLimit)
	wantA := []service.Health{
		service.HealthAtRisk,   // id 3
		service.HealthOnTrack,  // id 4
		service.HealthAtRisk,   // id 6
		service.HealthOnTrack,  // id 7
		service.HealthOnTrack,  // id 8
		service.HealthAtRisk,   // id 9
		service.HealthOffTrack, // id 10
		service.HealthOnTrack,  // id 11
	}
	if !slices.Equal(trends[projA], wantA) {
		t.Fatalf("projA trend = %v, want %v", trends[projA], wantA)
	}
	wantB := []service.Health{service.HealthAtRisk, service.HealthOnTrack}
	if !slices.Equal(trends[projB], wantB) {
		t.Fatalf("projB trend = %v, want %v", trends[projB], wantB)
	}
	if _, ok := trends[protocol.ProjectID{3}]; ok {
		t.Fatalf("unknown-only project unexpectedly had trend: %v", trends[protocol.ProjectID{3}])
	}
}

func TestP4CostFormattingAndUsageExtraction(t *testing.T) {
	cases := []struct {
		name       string
		summary    projectUsageSummary
		wantText   string
		wantPriced bool
	}{
		{"empty", projectUsageSummary{}, "—", false},
		{"unpriced", projectUsageSummary{HasMetrics: true, Responses: 2}, "—", false},
		{"unpriced zero cost responses", projectUsageSummary{HasMetrics: true, Responses: 2, Cost: &protocol.UsageCost{UsdMicros: 0, Responses: 0}}, "—", false},
		{"zero priced", projectUsageSummary{HasMetrics: true, Responses: 1, Cost: &protocol.UsageCost{UsdMicros: 0, Responses: 1}}, "$0.00", true},
		{"42 cents", projectUsageSummary{HasMetrics: true, Responses: 3, Cost: &protocol.UsageCost{UsdMicros: 420_000, Responses: 3}}, "$0.42", true},
		{"partial priced", projectUsageSummary{HasMetrics: true, Responses: 4, Cost: &protocol.UsageCost{UsdMicros: 1_250_000, Responses: 3}}, "$1.25+", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, priced := formatProjectCostUSD(tc.summary)
			if got != tc.wantText || priced != tc.wantPriced {
				t.Fatalf("formatProjectCostUSD(%+v) = (%q, %v), want (%q, %v)", tc.summary, got, priced, tc.wantText, tc.wantPriced)
			}
		})
	}

	if got := formatGroupedUint64(0); got != "0" {
		t.Fatalf("formatGroupedUint64(0) = %q", got)
	}
	if got := formatGroupedUint64(1234567); got != "1,234,567" {
		t.Fatalf("formatGroupedUint64(1234567) = %q", got)
	}

	projA := protocol.ProjectID{1, 2}
	projB := protocol.ProjectID{3, 4}
	ov := view.UsageOverview{
		Complete: true,
		Summary: &view.UsageSummary{
			Groups: []view.UsageScopedGroup{
				{
					Group: protocol.UsageGroup{
						Key: protocol.UsageKey{Kind: "project", Data: projA},
						Metrics: protocol.UsageMetrics{
							Responses: 2,
							Tokens:    &protocol.ConversationUsage{Input: 1000, Output: 250, CachedInput: 400},
							Cost:      &protocol.UsageCost{UsdMicros: 150_000, Responses: 2},
						},
					},
				},
				{
					Group: protocol.UsageGroup{
						Key: protocol.UsageKey{Kind: "project", Data: &projA},
						Metrics: protocol.UsageMetrics{
							Responses: 1,
							Tokens:    &protocol.ConversationUsage{Input: 500, Output: 100, CachedInput: 50},
							Cost:      &protocol.UsageCost{UsdMicros: 270_000, Responses: 1},
						},
					},
				},
				{
					Group: protocol.UsageGroup{
						Key: protocol.UsageKey{Kind: "project", Data: &projB},
						Metrics: protocol.UsageMetrics{
							Responses: 1,
							Tokens:    &protocol.ConversationUsage{Input: 200, Output: 50},
						},
					},
				},
			},
		},
	}
	byProj := extractProjectUsageFromOverview(ov)
	a := byProj[projA]
	if !a.HasMetrics || a.Responses != 3 || a.Tokens == nil || a.Tokens.Input != 1500 || a.Tokens.Output != 350 || a.Tokens.CachedInput != 450 {
		t.Fatalf("merged projA usage mismatch: %+v", a)
	}
	if a.Cost == nil || a.Cost.UsdMicros != 420_000 || a.Cost.Responses != 3 {
		t.Fatalf("merged projA cost mismatch: %+v", a.Cost)
	}
	if text, priced := formatProjectCostUSD(byProj[projB]); text != "—" || priced {
		t.Fatalf("unpriced projB = (%q, %v), want (—, false)", text, priced)
	}
}

func TestP4StandingGrantMatchingPriorityAndFiltering(t *testing.T) {
	nowMs := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC).UnixMilli()
	projA := protocol.ProjectID{1}
	projB := protocol.ProjectID{2}
	max5 := uint64(5)
	expired := nowMs - 1000
	revoked := nowMs - 500

	gAll := protocol.StandingApproval{
		ID: protocol.NewStandingApprovalID(), Module: assistantStandingModuleID,
		Operation: protocol.ToolOperationStartProjectTask, CreatedAtMs: nowMs - 5000,
	}
	gProjA := protocol.StandingApproval{
		ID: protocol.NewStandingApprovalID(), Module: assistantStandingModuleID,
		Operation: protocol.ToolOperationStartProjectTask, Scope: protocol.StandingApprovalScope{Project: &projA},
		MaxUses: &max5, Uses: 1, CreatedAtMs: nowMs - 1000,
	}
	grants := []protocol.StandingApproval{
		gAll,
		gProjA,
		// Filtered out: wrong project, exhausted, expired, revoked, wrong op, wrong module.
		{ID: protocol.NewStandingApprovalID(), Module: assistantStandingModuleID, Operation: protocol.ToolOperationStartProjectTask, Scope: protocol.StandingApprovalScope{Project: &projB}},
		{ID: protocol.NewStandingApprovalID(), Module: assistantStandingModuleID, Operation: protocol.ToolOperationStartProjectTask, Scope: protocol.StandingApprovalScope{Project: &projA}, MaxUses: &max5, Uses: 5},
		{ID: protocol.NewStandingApprovalID(), Module: assistantStandingModuleID, Operation: protocol.ToolOperationStartProjectTask, Scope: protocol.StandingApprovalScope{Project: &projA}, ExpiresAtMs: &expired},
		{ID: protocol.NewStandingApprovalID(), Module: assistantStandingModuleID, Operation: protocol.ToolOperationStartProjectTask, Scope: protocol.StandingApprovalScope{Project: &projA}, RevokedAtMs: &revoked},
		{ID: protocol.NewStandingApprovalID(), Module: assistantStandingModuleID, Operation: protocol.ToolOperationCreateProjectTodo, Scope: protocol.StandingApprovalScope{Project: &projA}},
		{ID: protocol.NewStandingApprovalID(), Module: "other", Operation: protocol.ToolOperationStartProjectTask, Scope: protocol.StandingApprovalScope{Project: &projA}},
	}

	projC := protocol.ProjectID{3}
	gotA := matchingStandingDispatchGrants(grants, projA, nowMs)
	if len(gotA) != 2 || gotA[0].ID != gProjA.ID || gotA[1].ID != gAll.ID {
		t.Fatalf("projA matched grants = %+v, want [gProjA, gAll]", gotA)
	}
	gotC := matchingStandingDispatchGrants(grants, projC, nowMs)
	if len(gotC) != 1 || gotC[0].ID != gAll.ID {
		t.Fatalf("projC matched grants = %+v, want [gAll] (ignoring other projects' grants)", gotC)
	}
}

func TestP4OverviewUsageLifecycleNoRetryStormCancelAndGenerationDrop(t *testing.T) {
	nodeID := protocol.NodeID{0x11}
	projA := protocol.ProjectID{0xaa}
	fixedNow := time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC)

	var (
		watchCalls   atomic.Int32
		watchCloses  atomic.Int32
		failNext     atomic.Bool
		lastQuery    protocol.UsageQuery
		lastCallback func(view.UsageOverview, error)
		lastWatchCtx context.Context
		posted       []func(*ui.Context)
		visibleFlag  = true
	)

	drainPost := func() {
		for len(posted) > 0 {
			fn := posted[0]
			posted = posted[1:]
			fn(nil)
		}
	}

	wb := &workbench{
		ctx:     context.Background(),
		visible: func() bool { return visibleFlag },
		active:  true,
		view:    viewBoard,
		board:   true,
		loaded:  true,
		data: catalog{
			connected: true,
			projects:  []projectEntry{{projectRow: projectRow{Key: projA.String(), Name: "Alpha"}, id: projA}},
		},
		charters:         []service.Charter{{Project: projA, Lead: service.LeadBot, Autonomy: service.AutonomyAct}},
		overviewUsageNow: func() time.Time { return fixedNow },
		services: view.Services{
			Node:      nodeID,
			Connected: func() bool { return true },
			Post: func(fn func(*ui.Context)) bool {
				posted = append(posted, fn)
				return true
			},
			Async: func(fn func()) bool { fn(); return true },
			Usage: &view.UsageServices{
				WatchOverview: func(ctx context.Context, target protocol.NodeID, query protocol.UsageQuery, onUpdate func(view.UsageOverview, error)) (view.UsageWatch, error) {
					watchCalls.Add(1)
					lastQuery = query
					lastWatchCtx = ctx
					lastCallback = onUpdate
					if failNext.Load() {
						return view.UsageWatch{}, errors.New("backend unavailable")
					}
					return view.UsageWatch{
						Close: func() { watchCloses.Add(1) },
					}, nil
				},
			},
		},
	}
	wb.readContext, wb.cancelReads = context.WithCancel(wb.ctx)

	// 1. On Board view: MUST NOT start any usage watch.
	wb.projectScreen()
	if watchCalls.Load() != 0 {
		t.Fatalf("usage watch started on Board view: calls=%d", watchCalls.Load())
	}

	// 2. Switch to Overview -> starts ONE watch with UsageDimensionProject + projA + 7d window.
	wb.view, wb.board = viewOverview, false
	wb.projectScreen()
	if watchCalls.Load() != 1 {
		t.Fatalf("expected 1 watch call on Overview, got %d", watchCalls.Load())
	}
	if lastQuery.Dimension != protocol.UsageDimensionProject || !slices.Equal(lastQuery.Projects, []protocol.ProjectID{projA}) {
		t.Fatalf("unexpected usage query: %+v", lastQuery)
	}
	if days := (lastQuery.EndMs - lastQuery.StartMs) / (24 * 60 * 60 * 1000); days != 7 {
		t.Fatalf("7d query span = %d days, want 7", days)
	}

	// Repeated projectScreen on unchanged Overview MUST NOT restart watch.
	wb.projectScreen()
	wb.projectScreen()
	if watchCalls.Load() != 1 {
		t.Fatalf("unchanged Overview restarted watch: calls=%d", watchCalls.Load())
	}

	// Deliver a 7d response and verify projection populates cost.
	stale7dCallback := lastCallback
	stale7dCallback(view.UsageOverview{
		Complete: true,
		Summary: &view.UsageSummary{
			Groups: []view.UsageScopedGroup{{
				Group: protocol.UsageGroup{
					Key: protocol.UsageKey{Kind: "project", Data: projA},
					Metrics: protocol.UsageMetrics{
						Responses: 2,
						Tokens:    &protocol.ConversationUsage{Input: 1000, Output: 200, CachedInput: 300},
						Cost:      &protocol.UsageCost{UsdMicros: 420_000, Responses: 2},
					},
				},
			}},
		},
	}, nil)
	drainPost()
	wb.projectScreen()
	if len(wb.projection.CharterProjects) != 1 || wb.projection.CharterProjects[0].Usage.Cost == nil || wb.projection.CharterProjects[0].Usage.Cost.UsdMicros != 420_000 {
		t.Fatalf("7d usage did not project onto CharterProjects: %+v", wb.projection.CharterProjects)
	}

	// 3. Switch period 7d -> 30d: closes previous watch immediately, starts 30d watch, and drops any late 7d callback!
	wb.selectOverviewPeriod(overviewUsagePeriod30d)
	if watchCloses.Load() != 1 {
		t.Fatalf("period switch did not close 7d watch immediately: closes=%d", watchCloses.Load())
	}
	wb.projectScreen()
	if watchCalls.Load() != 2 {
		t.Fatalf("expected 2nd watch call for 30d, got %d", watchCalls.Load())
	}
	if days := (lastQuery.EndMs - lastQuery.StartMs) / (24 * 60 * 60 * 1000); days != 30 {
		t.Fatalf("30d query span = %d days, want 30", days)
	}
	// Fire late response from retired 7d callback (before context cancellation guard or via direct post): must be dropped by generation token!
	lateGen := wb.overviewUsageGen
	stale7dCallback(view.UsageOverview{
		Complete: true,
		Summary: &view.UsageSummary{
			Groups: []view.UsageScopedGroup{{
				Group: protocol.UsageGroup{
					Key:     protocol.UsageKey{Kind: "project", Data: projA},
					Metrics: protocol.UsageMetrics{Responses: 99, Cost: &protocol.UsageCost{UsdMicros: 9_990_000, Responses: 99}},
				},
			}},
		},
	}, nil)
	drainPost()
	if wb.overviewUsageGen != lateGen || wb.overviewUsageLoaded {
		t.Fatalf("stale 7d response leaked into 30d state: loaded=%v usage=%+v", wb.overviewUsageLoaded, wb.overviewUsage)
	}

	// 4. Error handling: NO retry storm on repeated frames!
	failNext.Store(true)
	wb.selectOverviewPeriod(overviewUsagePeriod7d)
	wb.projectScreen()
	callsAfterFail := watchCalls.Load()
	wb.projectScreen()
	wb.projectScreen()
	wb.projectScreen()
	if watchCalls.Load() != callsAfterFail {
		t.Fatalf("retry storm on usage error: calls grew from %d to %d", callsAfterFail, watchCalls.Load())
	}
	if !wb.projection.OverviewUsageFailed {
		t.Fatal("expected OverviewUsageFailed=true after error")
	}

	// 5. Leaving Overview clears failure state and cancels watch immediately on re-entry + hide/close!
	failNext.Store(false)
	wb.showBoard()
	wb.view, wb.board = viewOverview, false
	wb.projectScreen()
	if watchCalls.Load() != callsAfterFail+1 {
		t.Fatalf("re-entering Overview did not retry cleanly: calls=%d want %d", watchCalls.Load(), callsAfterFail+1)
	}
	activeCtx := lastWatchCtx
	closesBeforeLeave := watchCloses.Load()
	wb.showInbox()
	if watchCloses.Load() != closesBeforeLeave+1 || activeCtx.Err() == nil {
		t.Fatalf("leaving Overview to Inbox did not close watch & cancel context: closes=%d err=%v", watchCloses.Load(), activeCtx.Err())
	}

	// Re-enter Overview, then hide() -> must close watch & clear cached usage.
	wb.view, wb.board = viewOverview, false
	wb.projectScreen()
	closesBeforeHide := watchCloses.Load()
	wb.hide()
	if watchCloses.Load() != closesBeforeHide+1 || wb.overviewUsage != nil || wb.overviewUsageLoaded {
		t.Fatalf("hide() did not release overview usage watch/cache: closes=%d usage=%+v", watchCloses.Load(), wb.overviewUsage)
	}

	// close() when already hidden is idempotent and safe.
	wb.close()
}

func TestP4StandingGrantsRefreshLifecycleNoRetryStorm(t *testing.T) {
	nodeID := protocol.NodeID{0x22}
	projA := protocol.ProjectID{0xbb}
	var (
		execCalls atomic.Int32
		failRead  atomic.Bool
		rev       atomic.Uint64
		posted    []func(*ui.Context)
	)
	rev.Store(1)

	drainPost := func() {
		for len(posted) > 0 {
			fn := posted[0]
			posted = posted[1:]
			fn(nil)
		}
	}

	grant := protocol.StandingApproval{
		ID: protocol.NewStandingApprovalID(), Revision: 1, Module: assistantStandingModuleID,
		Operation: protocol.ToolOperationStartProjectTask, Scope: protocol.StandingApprovalScope{Project: &projA},
		CreatedAtMs: time.Now().UnixMilli(),
	}

	wb := &workbench{
		ctx:                  context.Background(),
		visible:              func() bool { return true },
		active:               true,
		view:                 viewOverview,
		loaded:               true,
		data:                 catalog{connected: true},
		standingGrantsLoaded: true,
		services: view.Services{
			Node:      nodeID,
			Connected: func() bool { return true },
			Snapshot: func(protocol.NodeID) (*testprotocol.Snapshot, bool) {
				return &testprotocol.Snapshot{
					Node:                      nodeID,
					StandingApprovalsRevision: rev.Load(),
				}, true
			},
			Prepare: func(cmd protocol.Command) protocol.Request {
				return protocol.NewRequest(nodeID, cmd)
			},
			Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
				if req.Command.Kind != "list_standing_approvals" {
					return protocol.Output{}, errors.New("unexpected command")
				}
				execCalls.Add(1)
				if failRead.Load() {
					return protocol.Output{}, errors.New("transient error")
				}
				return protocol.Output{Kind: "standing_approvals", Data: []protocol.StandingApproval{grant}}, nil
			},
			Post: func(fn func(*ui.Context)) bool {
				posted = append(posted, fn)
				return true
			},
			Async: func(fn func()) bool { fn(); return true },
		},
	}
	wb.readContext, wb.cancelReads = context.WithCancel(wb.ctx)

	// 1. Revision changes from 0 -> 1: issues ONE read-only list_standing_approvals query.
	wb.dirty.Store(true)
	wb.sync()
	drainPost()
	if execCalls.Load() != 1 || len(wb.standingGrants) != 1 || wb.standingGrants[0].ID != grant.ID {
		t.Fatalf("standing grants refresh failed: calls=%d grants=%+v", execCalls.Load(), wb.standingGrants)
	}

	// Same revision -> zero extra RPCs!
	wb.dirty.Store(true)
	wb.sync()
	drainPost()
	if execCalls.Load() != 1 {
		t.Fatalf("unchanged revision triggered extra read: calls=%d", execCalls.Load())
	}

	// 2. Revision advances to 2 and read fails -> NO retry storm on repeated syncs!
	failRead.Store(true)
	rev.Store(2)
	wb.dirty.Store(true)
	wb.sync()
	drainPost()
	if execCalls.Load() != 2 || !wb.standingGrantsFailed {
		t.Fatalf("expected 1 failed attempt on rev 2: calls=%d failed=%v", execCalls.Load(), wb.standingGrantsFailed)
	}
	wb.dirty.Store(true)
	wb.sync()
	wb.dirty.Store(true)
	wb.sync()
	drainPost()
	if execCalls.Load() != 2 {
		t.Fatalf("retry storm on failed standing grants read: calls=%d", execCalls.Load())
	}

	// 3. Explicit openCharterDialog clears failure backoff and retries cleanly.
	failRead.Store(false)
	wb.openCharterDialog(projA)
	drainPost()
	if execCalls.Load() != 3 || wb.standingGrantsFailed {
		t.Fatalf("openCharterDialog did not recover after error: calls=%d failed=%v", execCalls.Load(), wb.standingGrantsFailed)
	}

	wb.hide()
	wb.close()
}

func TestP4CharterDialogStateLifetimeAndActSelection(t *testing.T) {
	proj := protocol.ProjectID{0x55}
	var dlg charterDialogState
	dlg.syncRequest(screen{
		PageLifetime:  1,
		CharterDialog: charterDialogRequest{seq: 1, project: proj},
		Charters: []service.Charter{{
			Project:  proj,
			Revision: 2,
			Lead:     service.LeadBot,
			Autonomy: service.AutonomyAct,
		}},
	})
	if !dlg.open || !dlg.editing || dlg.autonomy != service.AutonomyAct {
		t.Fatalf("charterDialogState did not load AutonomyAct charter: %+v", dlg)
	}
	dlg.busy = true
	attBefore := dlg.attempt
	dlg.syncRequest(screen{
		PageLifetime:  2,
		CharterDialog: charterDialogRequest{seq: 1, project: proj},
	})
	if dlg.busy || dlg.attempt == attBefore {
		t.Fatalf("charterDialogState stayed stuck busy across page hide: %+v", dlg)
	}
}
