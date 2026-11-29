package desktop

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	assistantStandingModuleID = "assistant"
	overviewHealthTrendLimit  = 8
)

type overviewUsagePeriod int

const (
	overviewUsagePeriod7d  overviewUsagePeriod = 0
	overviewUsagePeriod30d overviewUsagePeriod = 1
)

func (period overviewUsagePeriod) days() int {
	if period == overviewUsagePeriod30d {
		return 30
	}
	return 7
}

func (period overviewUsagePeriod) label(c *ui.Context) string {
	if period == overviewUsagePeriod30d {
		return i18n.T(c, "assistant_overview_period_30d")
	}
	return i18n.T(c, "assistant_overview_period_7d")
}

// projectUsageSummary holds per-project Sailry session usage aggregated from
// Harness UsageServices (strictly Sailry sessions; never external tools).
type projectUsageSummary struct {
	HasMetrics bool
	Responses  uint64
	Tokens     *protocol.ConversationUsage
	Cost       *protocol.UsageCost
}

func (a projectUsageSummary) equal(b projectUsageSummary) bool {
	if a.HasMetrics != b.HasMetrics || a.Responses != b.Responses {
		return false
	}
	if (a.Tokens == nil) != (b.Tokens == nil) {
		return false
	}
	if a.Tokens != nil && *a.Tokens != *b.Tokens {
		return false
	}
	if (a.Cost == nil) != (b.Cost == nil) {
		return false
	}
	if a.Cost != nil && (a.Cost.UsdMicros != b.Cost.UsdMicros || a.Cost.Responses != b.Cost.Responses) {
		return false
	}
	return true
}

func equalProjectUsageMaps(a, b map[protocol.ProjectID]projectUsageSummary) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || !va.equal(vb) {
			return false
		}
	}
	return true
}

// buildProjectHealthTrends derives up to maxPoints non-unknown report health
// values per project ordered oldest -> newest.
func buildProjectHealthTrends(reports []service.Report, maxPoints int) map[protocol.ProjectID][]service.Health {
	if len(reports) == 0 || maxPoints <= 0 {
		return nil
	}
	grouped := make(map[protocol.ProjectID][]service.Report)
	for _, r := range reports {
		if r.Project == (protocol.ProjectID{}) || r.Health == service.HealthUnknown {
			continue
		}
		grouped[r.Project] = append(grouped[r.Project], r)
	}
	if len(grouped) == 0 {
		return nil
	}
	out := make(map[protocol.ProjectID][]service.Health, len(grouped))
	for pid, list := range grouped {
		slices.SortStableFunc(list, func(a, b service.Report) int {
			if a.At != b.At {
				if a.At > b.At {
					return -1
				}
				return 1
			}
			if a.ID != b.ID {
				if a.ID > b.ID {
					return -1
				}
				return 1
			}
			return 0
		})
		if len(list) > maxPoints {
			list = list[:maxPoints]
		}
		trend := make([]service.Health, len(list))
		for i := range list {
			trend[len(list)-1-i] = list[i].Health
		}
		out[pid] = trend
	}
	return out
}

func healthTrendTooltip(c *ui.Context, trend []service.Health) string {
	if len(trend) == 0 {
		return ""
	}
	parts := make([]string, len(trend))
	for i, h := range trend {
		parts[i] = healthLabel(c, h)
	}
	return i18n.T(c, "assistant_overview_health_trend_tooltip", "count", fmt.Sprint(len(trend)), "states", strings.Join(parts, " → "))
}

// matchingStandingDispatchGrants returns active standing approval grants for
// assistant project_tasks.start applicable to projectID, ordered in Harness's
// consumption priority (project-scoped before all-project, then oldest first).
func matchingStandingDispatchGrants(grants []protocol.StandingApproval, projectID protocol.ProjectID, nowMs int64) []protocol.StandingApproval {
	if len(grants) == 0 {
		return nil
	}
	var out []protocol.StandingApproval
	for _, g := range grants {
		if g.Operation != protocol.ToolOperationStartProjectTask {
			continue
		}
		if g.Module != "" && g.Module != assistantStandingModuleID {
			continue
		}
		if !g.Active(nowMs) {
			continue
		}
		if g.Scope.Project != nil {
			if projectID == (protocol.ProjectID{}) || *g.Scope.Project != projectID {
				continue
			}
		}
		out = append(out, g)
	}
	slices.SortStableFunc(out, func(a, b protocol.StandingApproval) int {
		aProj := a.Scope.Project != nil
		bProj := b.Scope.Project != nil
		if aProj != bProj {
			if aProj {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(a.CreatedAtMs, b.CreatedAtMs); c != 0 {
			return c
		}
		return strings.Compare(a.ID.String(), b.ID.String())
	})
	return out
}

func standingGrantSummaryTags(c *ui.Context, grant protocol.StandingApproval, extra int) []string {
	var parts []string
	if grant.Scope.Project != nil {
		parts = append(parts, i18n.T(c, "assistant_grant_scope_project"))
	} else {
		parts = append(parts, i18n.T(c, "assistant_grant_scope_all"))
	}
	if grant.MaxUses != nil {
		parts = append(parts, i18n.T(c, "assistant_grant_uses_bounded", "used", fmt.Sprint(grant.Uses), "max", fmt.Sprint(*grant.MaxUses)))
	} else {
		parts = append(parts, i18n.T(c, "assistant_grant_uses_count", "used", fmt.Sprint(grant.Uses)))
		parts = append(parts, i18n.T(c, "assistant_grant_uses_unlimited"))
	}
	if grant.ExpiresAtMs != nil {
		parts = append(parts, i18n.T(c, "assistant_grant_expires", "time", time.UnixMilli(*grant.ExpiresAtMs).Local().Format("2006-01-02 15:04")))
	} else {
		parts = append(parts, i18n.T(c, "assistant_grant_no_expiry"))
	}
	if extra > 0 {
		parts = append(parts, i18n.T(c, "assistant_grant_more", "count", fmt.Sprint(extra)))
	}
	return parts
}

func standingGrantSummaryTooltip(c *ui.Context, grant protocol.StandingApproval, extra int) string {
	return strings.Join(standingGrantSummaryTags(c, grant, extra), ", ")
}

// readStandingDispatchGrants performs a strictly read-only list_standing_approvals
// query on the local Node for assistant module grants. Code never creates or
// revokes standing approvals.
func readStandingDispatchGrants(ctx context.Context, services view.Services) ([]protocol.StandingApproval, error) {
	if services.Prepare == nil || services.Execute == nil {
		return nil, errors.New("standing approvals query unavailable")
	}
	cmd := protocol.Command{
		Kind: "list_standing_approvals",
		Data: protocol.CommandListStandingApprovalsPayload{
			Module:         assistantStandingModuleID,
			IncludeHistory: false,
		},
	}
	out, err := services.Execute(ctx, services.Prepare(cmd))
	if err != nil {
		return nil, err
	}
	if out.Kind != "standing_approvals" {
		return nil, errors.New("unexpected standing approvals response")
	}
	switch v := out.Data.(type) {
	case []protocol.StandingApproval:
		return slices.Clone(v), nil
	case *[]protocol.StandingApproval:
		if v == nil {
			return nil, nil
		}
		return slices.Clone(*v), nil
	default:
		raw, err := json.Marshal(out.Data)
		if err != nil {
			return nil, err
		}
		var decoded []protocol.StandingApproval
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return nil, err
		}
		return decoded, nil
	}
}

func (p *workbench) stopStandingGrantsRead() {
	if p.standingGrantsCancel != nil {
		p.standingGrantsCancel()
		p.standingGrantsCancel = nil
	}
	p.standingGrantsLoading = false
	p.standingGrantsGen++
}

func (p *workbench) refreshStandingGrants(rev uint64) {
	if !p.active || p.closed || !p.data.connected || p.services.Prepare == nil || p.services.Execute == nil || p.services.Async == nil || p.services.Post == nil {
		return
	}
	p.stopStandingGrantsRead()
	parent := p.readContext
	if parent == nil {
		parent = p.ctx
	}
	if parent == nil {
		return
	}
	services := p.services
	reqCtx, cancel := context.WithCancel(parent)
	p.standingGrantsCancel = cancel
	p.standingGrantsLoading = true
	p.standingGrantsObservedRev = rev
	p.standingGrantsFailed = false
	gen := p.standingGrantsGen
	if !services.Async(func() {
		grants, err := readStandingDispatchGrants(reqCtx, services)
		services.Post(func(*ui.Context) {
			if p.closed || !p.active || p.standingGrantsGen != gen {
				return
			}
			cancel()
			p.standingGrantsCancel = nil
			p.standingGrantsLoading = false
			if err != nil {
				p.standingGrantsFailed = true
				p.standingGrantsFailedRev = rev
				return
			}
			p.standingGrants = grants
			p.standingGrantsLoaded = true
			p.standingGrantsFailed = false
			p.standingGrantsObservedRev = rev
			p.invalidate()
		})
	}) {
		cancel()
		p.standingGrantsCancel = nil
		p.standingGrantsLoading = false
		p.standingGrantsFailed = true
		p.standingGrantsFailedRev = rev
	}
}

func floorDivInt64(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func buildOverviewUsageQuery(period overviewUsagePeriod, projects []protocol.ProjectID, now time.Time) protocol.UsageQuery {
	const (
		minuteMs int64 = 60 * 1000
		dayMs    int64 = 24 * 60 * 60 * 1000
	)
	_, sec := now.Zone()
	offsetMin := int32(sec / 60)
	shift := int64(offsetMin) * minuteMs
	nowMs := now.UnixMilli()
	endMs := (floorDivInt64(nowMs+shift, dayMs)+1)*dayMs - shift
	startMs := endMs - int64(period.days())*dayMs
	q := protocol.DefaultUsageQuery()
	q.StartMs = startMs
	q.EndMs = endMs
	q.UtcOffsetMinutes = offsetMin
	q.Dimension = protocol.UsageDimensionProject
	q.Projects = slices.Clone(projects)
	return q
}

func extractUsageProjectID(data any) (protocol.ProjectID, bool) {
	switch v := data.(type) {
	case protocol.ProjectID:
		return v, v != (protocol.ProjectID{})
	case *protocol.ProjectID:
		if v != nil && *v != (protocol.ProjectID{}) {
			return *v, true
		}
	}
	return protocol.ProjectID{}, false
}

func mergeProjectUsageGroup(dst map[protocol.ProjectID]projectUsageSummary, g protocol.UsageGroup) {
	if g.Key.Kind != "project" {
		return
	}
	pid, ok := extractUsageProjectID(g.Key.Data)
	if !ok {
		return
	}
	cur := dst[pid]
	cur.HasMetrics = true
	cur.Responses += g.Metrics.Responses
	if g.Metrics.Tokens != nil {
		if cur.Tokens == nil {
			tok := *g.Metrics.Tokens
			cur.Tokens = &tok
		} else {
			cur.Tokens.Input += g.Metrics.Tokens.Input
			cur.Tokens.Output += g.Metrics.Tokens.Output
			cur.Tokens.Reasoning += g.Metrics.Tokens.Reasoning
			cur.Tokens.CachedInput += g.Metrics.Tokens.CachedInput
		}
	}
	if g.Metrics.Cost != nil {
		if cur.Cost == nil {
			cost := protocol.UsageCost{
				UsdMicros: g.Metrics.Cost.UsdMicros,
				Responses: g.Metrics.Cost.Responses,
			}
			cur.Cost = &cost
		} else {
			cur.Cost.UsdMicros += g.Metrics.Cost.UsdMicros
			cur.Cost.Responses += g.Metrics.Cost.Responses
		}
	}
	dst[pid] = cur
}

func extractProjectUsageFromReport(report protocol.UsageReport) map[protocol.ProjectID]projectUsageSummary {
	if len(report.Groups) == 0 {
		return nil
	}
	out := make(map[protocol.ProjectID]projectUsageSummary, len(report.Groups))
	for _, g := range report.Groups {
		mergeProjectUsageGroup(out, g)
	}
	return out
}

func extractProjectUsageFromOverview(ov view.UsageOverview) map[protocol.ProjectID]projectUsageSummary {
	out := make(map[protocol.ProjectID]projectUsageSummary)
	if ov.Summary != nil {
		for _, sg := range ov.Summary.Groups {
			mergeProjectUsageGroup(out, sg.Group)
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	for _, src := range ov.Sources {
		if src.View.Report == nil {
			continue
		}
		for _, g := range src.View.Report.Groups {
			mergeProjectUsageGroup(out, g)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func overviewHasFailure(ov view.UsageOverview) bool {
	if ov.Error != nil {
		return true
	}
	if ov.Summary != nil {
		return false
	}
	if len(ov.Sources) == 0 {
		return false
	}
	for _, src := range ov.Sources {
		if src.View.Error == nil {
			return false
		}
	}
	return true
}

// formatProjectCostUSD formats micro-dollars using exact integer division
// matching Harness Statistics (e.g. 420_000 -> "$0.42"), returning "—" when
// unpriced or unavailable.
func formatProjectCostUSD(summary projectUsageSummary) (string, bool) {
	if !summary.HasMetrics || summary.Cost == nil {
		return "—", false
	}
	if summary.Cost.Responses == 0 && summary.Responses > 0 {
		return "—", false
	}
	micros := summary.Cost.UsdMicros
	text := fmt.Sprintf("$%d.%02d", micros/1_000_000, (micros%1_000_000)/10_000)
	if summary.Cost.Responses < summary.Responses {
		text += "+"
	}
	return text, true
}

func formatGroupedUint64(value uint64) string {
	s := strconv.FormatUint(value, 10)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + (len(s)-1)/3)
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
		b.WriteByte(',')
	}
	for i := rem; i < len(s); i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func projectUsageTooltip(c *ui.Context, period overviewUsagePeriod, summary projectUsageSummary, loading, failed bool) string {
	periodLabel := period.label(c)
	if summary.HasMetrics && summary.Tokens != nil {
		return i18n.T(c, "assistant_overview_cost_tooltip",
			"period", periodLabel,
			"input", formatGroupedUint64(summary.Tokens.Input),
			"output", formatGroupedUint64(summary.Tokens.Output),
			"cached", formatGroupedUint64(summary.Tokens.CachedInput),
		)
	}
	if failed {
		return i18n.T(c, "assistant_overview_cost_unavailable", "period", periodLabel)
	}
	if loading {
		return i18n.T(c, "assistant_overview_cost_loading", "period", periodLabel)
	}
	return i18n.T(c, "assistant_overview_cost_empty", "period", periodLabel)
}

func (p *workbench) nowTime() time.Time {
	if p.overviewUsageNow != nil {
		return p.overviewUsageNow()
	}
	return time.Now()
}

func (p *workbench) stopOverviewUsage(clearFailed bool) {
	p.overviewUsageGen++
	if p.overviewUsageWatch.Close != nil {
		closeFn := p.overviewUsageWatch.Close
		p.overviewUsageWatch = view.UsageWatch{}
		closeFn()
	}
	if p.overviewUsageCancel != nil {
		cancel := p.overviewUsageCancel
		p.overviewUsageCancel = nil
		cancel()
	}
	p.overviewUsageLoading = false
	p.overviewUsageActiveKey = ""
	if clearFailed {
		p.overviewUsageFailedKey = ""
		p.overviewUsageFailed = false
	}
}

func (p *workbench) selectOverviewPeriod(period overviewUsagePeriod) {
	if period != overviewUsagePeriod7d && period != overviewUsagePeriod30d {
		period = overviewUsagePeriod7d
	}
	if p.overviewPeriod == period {
		return
	}
	p.overviewPeriod = period
	p.stopOverviewUsage(true)
	p.overviewUsage = nil
	p.overviewUsageLoaded = false
	p.invalidate()
}

func overviewUsageScopeKey(node protocol.NodeID, period overviewUsagePeriod, now time.Time, demoActive bool, sampleRev uint64, projects []protocol.ProjectID) string {
	_, sec := now.Zone()
	var b strings.Builder
	fmt.Fprintf(&b, "%x|%d|%s|%d|%v|%d", node, period, now.Format("2006-01-02"), sec/60, demoActive, sampleRev)
	for _, pid := range projects {
		b.WriteByte('|')
		b.WriteString(pid.String())
	}
	return b.String()
}

func (p *workbench) syncOverviewUsage() {
	usageSvc := p.services.Usage
	inOverview := p.active && !p.closed && p.visible != nil && p.visible() && p.activeView() == viewOverview
	if !inOverview || usageSvc == nil || (usageSvc.WatchOverview == nil && usageSvc.ReadUsage == nil) {
		if p.overviewUsageActiveKey != "" || p.overviewUsageWatch.Close != nil || p.overviewUsageCancel != nil || p.overviewUsageLoading || p.overviewUsageFailedKey != "" {
			p.stopOverviewUsage(true)
		}
		return
	}

	var sampleRev uint64
	var demoActive bool
	if usageSvc.Sample != nil {
		if sample, ok := usageSvc.Sample(); ok && sample != nil {
			demoActive = true
			sampleRev = sample.Revision
		}
	}
	if !demoActive && !p.data.connected {
		if p.overviewUsageActiveKey != "" || p.overviewUsageWatch.Close != nil || p.overviewUsageCancel != nil || p.overviewUsageLoading {
			p.stopOverviewUsage(true)
		}
		return
	}

	if len(p.projection.CharterProjects) == 0 {
		if p.overviewUsageActiveKey != "" || p.overviewUsageWatch.Close != nil || p.overviewUsageCancel != nil || p.overviewUsageLoading {
			p.stopOverviewUsage(true)
		}
		p.overviewUsage = nil
		p.overviewUsageLoaded = false
		return
	}

	projectIDs := make([]protocol.ProjectID, len(p.projection.CharterProjects))
	for i, row := range p.projection.CharterProjects {
		projectIDs[i] = row.ProjectID
	}
	slices.SortFunc(projectIDs, func(a, b protocol.ProjectID) int {
		return strings.Compare(a.String(), b.String())
	})

	now := p.nowTime()
	desiredKey := overviewUsageScopeKey(p.services.Node, p.overviewPeriod, now, demoActive, sampleRev, projectIDs)
	if desiredKey == p.overviewUsageActiveKey {
		return
	}
	if desiredKey == p.overviewUsageFailedKey {
		return
	}

	p.stopOverviewUsage(false)
	parent := p.readContext
	if parent == nil {
		parent = p.ctx
	}
	if parent == nil {
		return
	}
	gen := p.overviewUsageGen
	usageCtx, cancel := context.WithCancel(parent)
	p.overviewUsageCancel = cancel
	p.overviewUsageActiveKey = desiredKey
	p.overviewUsageFailedKey = ""
	p.overviewUsageFailed = false
	p.overviewUsageLoading = true

	query := buildOverviewUsageQuery(p.overviewPeriod, projectIDs, now)
	services := p.services
	node, post := services.Node, services.Post

	if usageSvc.WatchOverview != nil && post != nil {
		watch, err := usageSvc.WatchOverview(usageCtx, node, query, func(ov view.UsageOverview, cbErr error) {
			if usageCtx.Err() != nil {
				return
			}
			var next map[protocol.ProjectID]projectUsageSummary
			failed := cbErr != nil || overviewHasFailure(ov)
			if !failed {
				next = extractProjectUsageFromOverview(ov)
			}
			post(func(*ui.Context) {
				if p.closed || !p.active || p.overviewUsageGen != gen || p.activeView() != viewOverview {
					return
				}
				if failed {
					p.stopOverviewUsage(false)
					p.overviewUsageFailedKey = desiredKey
					p.overviewUsageFailed = true
					p.overviewUsage = nil
					p.overviewUsageLoaded = false
					p.invalidate()
					return
				}
				nextLoading := !ov.Complete
				if p.overviewUsageLoaded && p.overviewUsageLoading == nextLoading && !p.overviewUsageFailed && equalProjectUsageMaps(p.overviewUsage, next) {
					return
				}
				p.overviewUsage = next
				p.overviewUsageLoaded = true
				p.overviewUsageLoading = nextLoading
				p.overviewUsageFailed = false
				p.invalidate()
			})
		})
		if err != nil {
			cancel()
			if p.overviewUsageGen == gen {
				p.stopOverviewUsage(false)
				p.overviewUsageFailedKey = desiredKey
				p.overviewUsageFailed = true
				p.overviewUsage = nil
				p.overviewUsageLoaded = false
				p.invalidate()
			}
			return
		}
		if p.overviewUsageGen != gen {
			cancel()
			if watch.Close != nil {
				watch.Close()
			}
			return
		}
		p.overviewUsageWatch = watch
		return
	}

	if usageSvc.ReadUsage != nil && services.Async != nil && post != nil {
		if !services.Async(func() {
			report, err := usageSvc.ReadUsage(usageCtx, node, query)
			if usageCtx.Err() != nil {
				return
			}
			var next map[protocol.ProjectID]projectUsageSummary
			if err == nil {
				next = extractProjectUsageFromReport(report)
			}
			post(func(*ui.Context) {
				if p.closed || !p.active || p.overviewUsageGen != gen || p.activeView() != viewOverview {
					return
				}
				if p.overviewUsageCancel != nil {
					p.overviewUsageCancel()
					p.overviewUsageCancel = nil
				}
				p.overviewUsageLoading = false
				if err != nil {
					p.overviewUsageActiveKey = ""
					p.overviewUsageFailedKey = desiredKey
					p.overviewUsageFailed = true
					p.overviewUsage = nil
					p.overviewUsageLoaded = false
					p.invalidate()
					return
				}
				if p.overviewUsageLoaded && !p.overviewUsageFailed && equalProjectUsageMaps(p.overviewUsage, next) {
					return
				}
				p.overviewUsage = next
				p.overviewUsageLoaded = true
				p.overviewUsageFailed = false
				p.invalidate()
			})
		}) {
			p.stopOverviewUsage(false)
			p.overviewUsageFailedKey = desiredKey
			p.overviewUsageFailed = true
		}
		return
	}

	p.stopOverviewUsage(false)
}
