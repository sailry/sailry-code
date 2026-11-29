package desktop

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// botInspectorKind marks the details of a Bot's own chat: the built-in one's
// or an owner Bot's. A Bot has no members; it shows what it leads instead.
const botInspectorKind = "bot"

// botInspectorWaiting is how many waiting items the inspector lists; View
// all opens the Inbox for the rest.
const botInspectorWaiting = 5

// botInfo is what a Bot's inspector shows.
type botInfo struct {
	Bot      service.Bot
	Builtin  bool
	Projects []projectNavRow
	Waiting  []inboxRow // every open item in scope, newest first
	Total    int
}

// botID is the Bot a chat target names: "sailry" is the built-in one.
func botID(target string) (string, bool) {
	if target == sailry {
		return service.DefaultBotID, true
	}
	return service.LeadBotID(target)
}

// buildBotInfo scopes the projects and waiting items to the Bot: every
// chartered project for the built-in one, the projects it leads otherwise.
func buildBotInfo(s screen, id string) *botInfo {
	info := &botInfo{Bot: service.Bot{ID: id}, Builtin: id == service.DefaultBotID}
	for _, b := range s.Bots {
		if b.ID == id {
			info.Bot = b
		}
	}
	lead := service.BotLead(id)
	inScope := map[protocol.ProjectID]bool{}
	for _, row := range s.CharterProjects {
		if info.Builtin || row.Charter.Lead == lead {
			info.Projects = append(info.Projects, row)
			inScope[row.ProjectID] = true
		}
	}
	for _, row := range s.Inbox {
		if row.remote() || !info.Builtin && !inScope[row.Project] {
			continue
		}
		info.Total++
		info.Waiting = append(info.Waiting, row)
	}
	return info
}

type botWaitFilterKey struct{}

// renderBotInspector is a Bot chat's details: its summary; the projects it
// leads as cards with health, latest status and board progress; the teams
// and roles it can hand work to; and the items waiting for the owner,
// filtered by kind.
func renderBotInspector(c *ui.Context, s screen, info recipientInfo, a screenActions) {
	bot := info.Bot
	if bot == nil {
		return
	}
	p := theme.Of(c)
	desc := bot.Bot.Instructions
	if desc == "" && bot.Builtin {
		desc = i18n.T(c, "assistant_inspector_sailry_desc")
	}
	head := inspectorSummary{
		Avatar:  func() { renderAvatarMoving(c, info.Identity, 40, kit.BotIdle) },
		Name:    info.Identity.displayName(c),
		Pill:    i18n.T(c, "assistant_bot_custom"),
		Summary: desc,
	}
	if bot.Builtin {
		head.Pill, head.Tone = i18n.T(c, "assistant_bot_default"), p.Primary
	}
	model := i18n.T(c, "assistant_bot_model_default")
	if bot.Bot.Model != nil && bot.Bot.Model.Model != "" {
		model = bot.Bot.Model.Model
	}
	head.Meta = append(head.Meta, inspectorMeta{Icon: icons.Flash, Text: model})
	vis := i18n.T(c, "assistant_bot_visibility_shared")
	if bot.Bot.Visibility == protocol.ProjectVisibilityPrivate {
		vis = i18n.T(c, "assistant_bot_visibility_private")
	}
	head.Meta = append(head.Meta, inspectorMeta{Icon: icons.User, Text: vis})
	if s.multiHost() {
		if host := s.hostTag(s.Host); host != "" {
			head.Meta = append(head.Meta, inspectorMeta{Icon: icons.Network, Text: host})
		}
	}
	if a.OpenBotDialog != nil {
		head.Action = func() {
			kit.IconButton(c.Key("edit"), icons.Settings2, i18n.T(c, "assistant_bot_settings"), 28, false).
				Disabled(!s.CanWrite).OnClick(func() { a.OpenBotDialog(bot.Bot.ID) })
		}
	}

	ui.Column(c.Key("bot-inspector")).FillWidth().MinWidth(0).Children(func() {
		renderInspectorSummary(c, head)
		renderBotProjects(c, s, bot, a)
		renderBotRoster(c, s)
		renderBotWaiting(c, bot, a)
	})
}

func renderBotProjects(c *ui.Context, s screen, bot *botInfo, a screenActions) {
	p := theme.Of(c)
	var assign func()
	if a.OpenCharterDialog != nil && !bot.Builtin && hasUncharteredProject(s) && s.CanWrite {
		assign = func() {
			inspectorLink(c, "assign", i18n.T(c, "assistant_bot_assign_lead"), func() { a.OpenCharterDialog(protocol.ProjectID{}) })
		}
	}
	inspectorSection(c, "projects", i18n.T(c, "assistant_bot_projects"), len(bot.Projects), assign, func() {
		if len(bot.Projects) == 0 {
			inspectorEmpty(c, i18n.T(c, "assistant_bot_projects_empty"))
			return
		}
		for _, row := range bot.Projects {
			row := row
			var open func()
			if a.OpenProject != nil {
				open = func() { a.OpenProject(row.ProjectID) }
			}
			card := inspectorRowBase(c, "proj-"+row.ProjectID.String(), row.Name, open)
			if open != nil && card.Hovered() {
				card.Background(p.Hover)
			} else {
				inspectorMaterial(c, card)
			}
			card.FillWidth().MinWidth(0).Padding(12).Radius(10).Border(1, p.Border).Children(func() {
				ui.Column(c.Key("body")).FillWidth().MinWidth(0).Gap(8).Children(func() {
					ui.Row(c.Key("head")).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, icons.Folder).FontSize(16).TextColor(p.MutedForeground).Shrink(0)
						ui.Text(c.Key("name"), row.Name).FontSize(inspText).FontWeight(600).TextColor(p.Foreground).
							SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
						if row.Charter.Health != service.HealthUnknown {
							inspectorPill(c, "health", healthLabel(c, row.Charter.Health), healthTone(p, row.Charter.Health))
						}
					})
					status, ink := row.Charter.Status, p.MutedForeground
					if status == "" {
						status, ink = i18n.T(c, "assistant_overview_no_status"), p.Description()
					}
					ui.Text(c.Key("status"), status).FillWidth().FontSize(inspSmall).TextColor(ink).SingleLine().Ellipsis("…")
					renderBoardProgress(c, row.Counts)
				})
			})
		}
	})
}

// renderBoardProgress is a project's board as one bar, done then active,
// with how many of its tasks are done.
func renderBoardProgress(c *ui.Context, n service.LaneCounts) {
	p := theme.Of(c)
	total := n.Todo + n.InProgress + n.InReview + n.Done
	active := n.InProgress + n.InReview
	ui.Row(c.Key("progress")).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Row(c.Key("track")).Grow(1).Height(6).Radius(3).Background(p.Secondary).Clip().Children(func() {
			if n.Done > 0 {
				ui.Box(c.Key("done")).Grow(float32(n.Done)).Basis(0).FillHeight().Background(p.Success)
			}
			if active > 0 {
				ui.Box(c.Key("active")).Grow(float32(active)).Basis(0).FillHeight().Background(p.Warning)
			}
			if rest := n.Todo; rest > 0 || total == 0 {
				ui.Box(c.Key("rest")).Grow(float32(max(rest, 1))).Basis(0)
			}
		})
		ui.Text(c.Key("count"), i18n.T(c, "assistant_bot_progress", "done", n.Done, "total", total)).
			FontSize(inspCaption).TextColor(p.MutedForeground).SingleLine().Shrink(0)
	})
}

func renderBotWaiting(c *ui.Context, bot *botInfo, a screenActions) {
	p := theme.Of(c)
	filter := ui.Local(c.Root(), botWaitFilterKey{}, func() service.InboxKind { return "" })
	counts := map[service.InboxKind]int{}
	for _, row := range bot.Waiting {
		counts[row.Kind]++
	}
	kinds := []service.InboxKind{service.InboxBlocked, service.InboxDecision, service.InboxApproval, service.InboxReview, service.InboxBrief}
	if *filter != "" && counts[*filter] == 0 {
		*filter = ""
	}
	mark := func() {
		if bot.Total > 0 {
			inspectorPill(c, "count", fmt.Sprint(bot.Total), p.Warning)
		}
	}
	var all func()
	if bot.Total > 0 && a.ShowInbox != nil {
		all = func() { inspectorLink(c, "all", i18n.T(c, "assistant_bot_waiting_all"), a.ShowInbox) }
	}
	inspectorSectionWith(c, "waiting", i18n.T(c, "assistant_bot_waiting"), mark, all, func() {
		if bot.Total == 0 {
			inspectorEmpty(c, i18n.T(c, "assistant_bot_waiting_empty"))
			return
		}
		ui.Row(c.Key("filters")).FillWidth().Wrap().Gap(6).Role(ui.RoleRadioGroup).Label(i18n.T(c, "assistant_bot_waiting")).Children(func() {
			chip := func(key string, kind service.InboxKind, label string, n int) {
				on := *filter == kind
				b := ui.ButtonBase(c.Key(key)).Label(label).Role(ui.RoleRadio).AccessSelected(on).Cursor(ui.CursorPointer).
					FocusRingColor(p.Ring).Padding(2, 8).Radius(999).Border(1, p.Border).Gap(4).AlignItems(ui.Center).
					OnClick(func() { *filter = kind })
				fill, ink := inspectorWell(p), p.MutedForeground
				if on {
					fill, ink = p.Selected(), p.Foreground
				} else if b.Hovered() {
					fill = p.Hover
				}
				b.Background(fill).Children(func() {
					ui.Text(c.Key("label"), label).FontSize(inspCaption).TextColor(ink).SingleLine()
					ui.Text(c.Key("n"), fmt.Sprint(n)).FontSize(inspCaption).FontWeight(600).TextColor(p.Foreground).SingleLine()
				})
			}
			chip("all", "", i18n.T(c, "assistant_inbox_filter_all"), bot.Total)
			for _, kind := range kinds {
				if counts[kind] > 0 {
					chip(string(kind), kind, inboxKindLabel(c, kind), counts[kind])
				}
			}
		})
		inspectorGroup(c, "rows", func() {
			shown := 0
			for _, row := range bot.Waiting {
				if *filter != "" && row.Kind != *filter || shown == botInspectorWaiting {
					continue
				}
				row := row
				detail := inboxKindLabel(c, row.Kind)
				if row.ProjectName != "" {
					detail += " · " + row.ProjectName
				}
				var open func()
				if a.OpenInboxItem != nil {
					open = func() { a.OpenInboxItem(row) }
				}
				renderInspectorRow(c, inboxRowKey(row), shown == 0, inspectorRow{
					Leading: func() {
						ui.Box(c.Key("sev")).Width(4).Height(32).Radius(2).Background(inboxKindTone(p, row.Kind))
					},
					Title: row.Title, Detail: detail, Open: open,
					Trailing: func() {
						if row.CreatedAt > 0 {
							ui.Text(c.Key("at"), clockStamp(row.CreatedAt)).FontSize(inspCaption).TextColor(p.Description()).SingleLine()
						}
					},
				})
				shown++
			}
		})
	})
}

// botRosterStack is how many avatars a roster row stacks before "+N".
const botRosterStack = 5

// renderBotRoster is the teams and roles a Bot can hand work to: a row of
// each kind with their names and their avatars stacked.
func renderBotRoster(c *ui.Context, s screen) {
	var teams, roles []recipientRow
	for _, r := range s.Recipients {
		switch r.Group {
		case "team":
			teams = append(teams, r)
		case "role":
			roles = append(roles, r)
		}
	}
	inspectorSection(c, "roster", i18n.T(c, "assistant_bot_roster"), len(teams)+len(roles), nil, func() {
		if len(teams)+len(roles) == 0 {
			inspectorEmpty(c, i18n.T(c, "assistant_bot_roster_empty"))
			return
		}
		inspectorGroup(c, "roster-rows", func() {
			first := true
			for _, kind := range []struct {
				key   string
				label string
				rows  []recipientRow
			}{{"teams", "assistant_bot_roster_teams", teams}, {"roles", "assistant_bot_roster_roles", roles}} {
				if len(kind.rows) == 0 {
					continue
				}
				names := make([]string, len(kind.rows))
				for i, r := range kind.rows {
					names[i] = r.displayName(c)
				}
				rows := kind.rows
				renderInspectorRow(c, kind.key, first, inspectorRow{
					Title:    i18n.T(c, kind.label) + " " + strconv.Itoa(len(rows)),
					Detail:   strings.Join(names, i18n.T(c, "assistant_bot_roster_sep")),
					Trailing: func() { avatarStack(c, rows, 24) },
				})
				first = false
			}
		})
	})
}

// avatarStack is the first botRosterStack avatars overlapping by a third,
// each ringed in the well's color, then "+N" for the rest.
func avatarStack(c *ui.Context, rows []recipientRow, size float32) {
	p := theme.Of(c)
	ring := inspectorMaterialTone(p)
	overlap := -size / 3
	ui.Row(c.Key("stack")).Shrink(0).AlignItems(ui.Center).Children(func() {
		for i, r := range rows {
			if i == botRosterStack {
				break
			}
			cell := ui.Box(c.Key(r.Key)).Size(size+4, size+4).Radius((size + 4) / 2).Background(ring).Center().Shrink(0)
			if i > 0 {
				cell.Margin(0, 0, 0, overlap)
			}
			cell.Children(func() { renderAvatarAt(c, r, size) })
		}
		if more := len(rows) - botRosterStack; more > 0 {
			ui.Box(c.Key("more")).Size(size+4, size+4).Radius((size+4)/2).Background(ring).Margin(0, 0, 0, overlap).Center().Shrink(0).
				Children(func() {
					ui.Box(c.Key("count")).Size(size, size).Radius(size / 2).Background(p.Secondary).Center().Children(func() {
						ui.Text(c.Key("n"), "+"+strconv.Itoa(more)).FontSize(inspCaption).TextColor(p.MutedForeground).SingleLine()
					})
				})
		}
	})
}
