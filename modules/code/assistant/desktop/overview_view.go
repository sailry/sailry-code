package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// renderOverviewTitle is the Shell header's title: the period tabs alone,
// as Inbox's kind tabs; the navigation already names the page.
func renderOverviewTitle(c *ui.Context, s screen, a screenActions) {
	if a.SelectOverviewPeriod == nil {
		ui.Text(c.Key("overview-title"), i18n.T(c, "assistant_overview")).FontSize(kit.RowFont).
			TextColor(theme.Of(c).Foreground).SingleLine().Shrink(0)
		return
	}
	selected := int(s.OverviewPeriod)
	options := []string{
		i18n.T(c, "assistant_overview_period_7d"),
		i18n.T(c, "assistant_overview_period_30d"),
	}
	seg := kit.Segmented(c, "overview-period", &selected, options, kit.SegmentedProps{}).
		Label(i18n.T(c, "assistant_overview_period")).Shrink(0)
	if seg.Changed() && selected != int(s.OverviewPeriod) {
		a.SelectOverviewPeriod(overviewUsagePeriod(selected))
	}
}

// renderOverviewHeader fills the Shell header's trailing slot with the
// daily digest's settings, an icon button as a project's settings are.
func renderOverviewHeader(c *ui.Context, s screen, a screenActions) {
	if a.OpenDigestDialog == nil {
		return
	}
	label := i18n.T(c, "assistant_digest_settings")
	kit.IconButtonHint(c.Key("owner-digest"), icons.Settings2, label, digestScheduleLabel(c, s.DigestConfig), metricsOf(c).control, false).
		Disabled(!s.CanWrite).OnClick(a.OpenDigestDialog)
}

func renderOverviewView(c *ui.Context, s screen, a screenActions) {
	m := metricsOf(c)
	root := ui.Column(c.Key("overview-view")).FillWidth().Grow(1).Basis(0).MinHeight(0).MinWidth(0)
	root.Children(func() {
		// Every project on the host is listed, led in the default mode until
		// its lead is set: the overview is empty only without projects.
		if len(s.CharterProjects) == 0 {
			ui.Column(c.Key("empty")).FillWidth().Grow(1).Justify(ui.Center).Padding(m.pane).Children(func() {
				kit.Result(c, kit.ResultProps{
					Icon:     icons.Grid2,
					Title:    i18n.T(c, "assistant_overview_empty"),
					SubTitle: i18n.T(c, "assistant_overview_empty_hint"),
				})
			})
			return
		}

		ui.Scroll(c.Key("scroll")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			ui.Column(c.Key("inner")).FillWidth().Padding(m.inset).Children(func() {
				ui.Row(c.Key("grid")).FillWidth().Wrap().Gap(m.laneGap).AlignItems(ui.Stretch).Children(func() {
					for _, proj := range s.CharterProjects {
						proj := proj
						renderOverviewProjectCard(c, proj, s.OverviewPeriod, s.OverviewUsageLoading, s.OverviewUsageFailed, a)
					}
				})
			})
		})
	})
}

func renderOverviewProjectCard(
	c *ui.Context,
	proj projectNavRow,
	period overviewUsagePeriod,
	usageLoading bool,
	usageFailed bool,
	a screenActions,
) {
	p, m := theme.Of(c), metricsOf(c)
	card := ui.ButtonBase(c.Key(proj.ProjectID.String())).Label(proj.Name).
		Grow(1).Basis(c.Theme().Space(82)).MinWidth(c.Theme().Space(72)).MaxWidth(c.Theme().Space(120)).
		Radius(p.RadiusLg).Border(1, p.Border).Padding(m.inset).
		FocusRingColor(p.Ring).Cursor(ui.CursorPointer).OnClick(func() {
		if a.OpenProject != nil {
			a.OpenProject(proj.ProjectID)
		}
	})
	card.Background(cardFill(c, card.Hovered()))
	card.Children(func() {
		ui.Column(c.Key("body")).FillWidth().Gap(m.cardInset).Children(func() {
			// Header: avatar, project name, lead name, health badge.
			ui.Row(c.Key("head")).FillWidth().Gap(m.item).AlignItems(ui.Center).Children(func() {
				renderAvatarAt(c, proj.LeadRow, m.avatar)
				ui.Column(c.Key("names")).Grow(1).Shrink(1).MinWidth(0).Gap(kit.TitleGap).Children(func() {
					ui.Text(c.Key("project"), proj.Name).FontSize(kit.RowFont).TextColor(p.Foreground).SingleLine().Ellipsis("…").MinWidth(0)
					ui.Text(c.Key("lead"), proj.LeadRow.displayName(c)).FontSize(kit.RowFont).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").MinWidth(0)
				})
				kit.Badge(c.Key("health"), healthLabel(c, proj.Charter.Health), healthBadgeTone(proj.Charter.Health)).Shrink(0)
			})

			// Status + timestamp + open inbox pill.
			ui.Column(c.Key("status-block")).FillWidth().Gap(kit.TitleGap).Children(func() {
				status := proj.Charter.Status
				ink := p.Foreground
				if status == "" {
					status = i18n.T(c, "assistant_overview_no_status")
					ink = p.Description()
				}
				ui.Text(c.Key("status"), status).FillWidth().FontSize(kit.RowFont).TextColor(ink).SingleLine().Ellipsis("…")
				ui.Row(c.Key("meta")).FillWidth().Gap(m.item).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					if proj.Charter.StatusAt > 0 {
						st := ui.Text(c.Key("at"), taskStamp(c, proj.Charter.StatusAt, 0)).FontSize(m.caption).TextColor(p.Description()).SingleLine()
						kit.Tooltip(c, st, taskFullStamp(proj.Charter.StatusAt))
					} else {
						ui.Text(c.Key("autonomy"), autonomyLabel(c, proj.Charter.Autonomy)).FontSize(kit.RowFont).TextColor(p.Description()).SingleLine()
					}
					if proj.OpenInbox > 0 {
						badgeText := i18n.T(c, "assistant_overview_open_inbox", "count", fmt.Sprint(proj.OpenInbox))
						tone := kit.Info
						if proj.Waiting {
							tone = kit.Caution
						}
						kit.Badge(c.Key("inbox"), badgeText, tone).Shrink(0)
					}
				})
				// Health trend strip, Act standing-grant cue, and Sailry session cost.
				ui.Row(c.Key("signals")).FillWidth().Gap(m.item).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Row(c.Key("left")).Gap(m.item).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
						if len(proj.HealthTrend) > 0 {
							barW, barH := c.Theme().Space(1.5), c.Theme().Space(2.5)
							strip := ui.Row(c.Key("trend")).Gap(m.hair).AlignItems(ui.Center).Shrink(0)
							strip.Children(func() {
								for i, h := range proj.HealthTrend {
									ui.Box(c.Key(i)).Size(barW, barH).Radius(barW / 2).Background(healthTone(p, h)).Shrink(0)
								}
							})
							kit.Tooltip(c, strip, healthTrendTooltip(c, proj.HealthTrend))
						}
						if proj.Charter.Autonomy == service.AutonomyAct {
							if len(proj.StandingGrants) > 0 {
								grantBadge := ui.Row(c.Key("grant")).Gap(m.tight).AlignItems(ui.Center).Shrink(0)
								grantBadge.Children(func() {
									kit.Badge(c.Key("autonomy"), autonomyLabel(c, service.AutonomyAct), kit.Neutral).Shrink(0)
									kit.Badge(c.Key("pill"), i18n.T(c, "assistant_overview_grant_active"), kit.Positive).Shrink(0)
								})
								kit.Tooltip(c, grantBadge, standingGrantSummaryTooltip(c, proj.StandingGrants[0], len(proj.StandingGrants)-1))
							} else {
								grantBadge := ui.Row(c.Key("grant")).Gap(m.tight).AlignItems(ui.Center).Shrink(0)
								grantBadge.Children(func() {
									kit.Badge(c.Key("autonomy"), autonomyLabel(c, service.AutonomyAct), kit.Neutral).Shrink(0)
									kit.Badge(c.Key("pill"), i18n.T(c, "assistant_overview_grant_none"), kit.Caution).Shrink(0)
								})
								kit.Tooltip(c, grantBadge, i18n.T(c, "assistant_charter_grant_hint"))
							}
						}
					})
					costText, priced := formatProjectCostUSD(proj.Usage)
					costInk := p.Description()
					if priced {
						costInk = p.MutedForeground
					}
					costEl := ui.Text(c.Key("cost"), costText).FontSize(kit.RowFont).TextColor(costInk).SingleLine().Shrink(0)
					kit.Tooltip(c, costEl, projectUsageTooltip(c, period, proj.Usage, usageLoading, usageFailed))
				})
			})

			ui.Box(c.Key("sep")).FillWidth().Height(1).Background(p.Separator())

			// Progress across the board, then a cell per lane.
			total := proj.Counts.Todo + proj.Counts.InProgress + proj.Counts.InReview + proj.Counts.Done
			ui.Row(c.Key("progress")).FillWidth().Gap(m.item).AlignItems(ui.Center).Children(func() {
				track := ui.Row(c.Key("track")).Grow(1).Height(c.Theme().Space(1)).Radius(c.Theme().Space(0.5)).Background(p.Separator())
				track.Children(func() {
					if total > 0 && proj.Counts.Done > 0 {
						ui.Box(c.Key("fill")).Grow(float32(proj.Counts.Done)).Basis(0).FillHeight().Radius(c.Theme().Space(0.5)).Background(p.Success)
					}
					if rest := total - proj.Counts.Done; rest > 0 || total == 0 {
						ui.Box(c.Key("rest")).Grow(float32(max(rest, 1))).Basis(0)
					}
				})
				ui.Text(c.Key("pct"), fmt.Sprintf("%d/%d", proj.Counts.Done, total)).FontSize(kit.RowFont).TextColor(p.MutedForeground).SingleLine().Shrink(0)
			})
			lanes := []struct {
				status service.Status
				count  int
			}{
				{service.Todo, proj.Counts.Todo},
				{service.InProgress, proj.Counts.InProgress},
				{service.InReview, proj.Counts.InReview},
				{service.Done, proj.Counts.Done},
			}
			ui.Row(c.Key("lanes")).FillWidth().Gap(m.item).Children(func() {
				for _, lane := range lanes {
					ui.Column(c.Key(string(lane.status))).Grow(1).Basis(0).MinWidth(0).Gap(kit.TitleGap).
						Padding(m.tight, m.item).Radius(p.Radius).Background(p.Separator().Alpha(0.35)).Children(func() {
						ui.Text(c.Key("c"), fmt.Sprint(lane.count)).FontSize(kit.RowFont).TextColor(p.Foreground).SingleLine()
						ui.Row(c.Key("l")).Gap(m.tight).AlignItems(ui.Center).MinWidth(0).Children(func() {
							statusDot(c, lane.status)
							ui.Text(c.Key("t"), statusLabel(c, lane.status)).FontSize(kit.RowFont).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").MinWidth(0)
						})
					})
				}
			})
		})
	})
}
