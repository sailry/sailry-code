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
)

// botInspectorWaiting is how many waiting items the inspector lists; View
// all opens the Inbox for the rest.
const botInspectorWaiting = 5

// botInfo is what a Bot's inspector shows.
type botInfo struct {
	Projects []projectNavRow
	Waiting  []inboxRow // every open item in scope, newest first
	Total    int
}

// buildBotInfo projects the local projects and open decisions in Sailry's inspector.
func buildBotInfo(s screen) *botInfo {
	info := &botInfo{Projects: s.CharterProjects}
	for _, row := range s.Inbox {
		if row.remote() {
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
	head := inspectorSummary{
		Avatar: func() { renderAvatarMoving(c, info.Identity, 40, kit.BotIdle) },
		Name:   i18n.T(c, assistantBotNameKey), Summary: i18n.T(c, "assistant_inspector_sailry_desc"),
	}

	ui.Column(c.Key("bot-inspector")).FillWidth().MinWidth(0).Children(func() {
		renderInspectorSummary(c, head)
		renderBotProjects(c, bot.Projects, a)
		renderBotRoster(c, s)
		renderBotWaiting(c, bot, a)
	})
}

// renderBotProjects is a section of project cards: health, latest status
// and board progress.
func renderBotProjects(c *ui.Context, projects []projectNavRow, a screenActions) {
	p := theme.Of(c)
	inspectorSection(c, "projects", i18n.T(c, "assistant_projects"), nil, func() {
		if len(projects) == 0 {
			inspectorEmpty(c, i18n.T(c, "assistant_bot_projects_empty"))
			return
		}
		for _, row := range projects {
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
						ui.Text(c.Key("name"), row.Name).FontSize(metricsOf(c).title).TextColor(p.Foreground).
							SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
						if row.Charter.Health != service.HealthUnknown {
							inspectorPill(c, "health", healthLabel(c, row.Charter.Health), healthTone(p, row.Charter.Health))
						}
					})
					status, ink := row.Charter.Status, p.MutedForeground
					if status == "" {
						status, ink = i18n.T(c, "assistant_overview_no_status"), p.Description()
					}
					ui.Text(c.Key("status"), status).FillWidth().FontSize(metricsOf(c).title).TextColor(ink).SingleLine().Ellipsis("…")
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
			FontSize(metricsOf(c).title).TextColor(p.MutedForeground).SingleLine().Shrink(0)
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
	var all func()
	if bot.Total > 0 && a.ShowInbox != nil {
		all = func() { inspectorLink(c, "all", i18n.T(c, "assistant_bot_waiting_all"), a.ShowInbox) }
	}
	inspectorSection(c, "waiting", i18n.T(c, "assistant_bot_waiting"), all, func() {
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
					ui.Text(c.Key("label"), label).FontSize(metricsOf(c).title).TextColor(ink).SingleLine()
					ui.Text(c.Key("n"), fmt.Sprint(n)).FontSize(metricsOf(c).caption).TextColor(p.Foreground).SingleLine()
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
							ui.Text(c.Key("at"), clockStamp(row.CreatedAt)).FontSize(metricsOf(c).title).TextColor(p.Description()).SingleLine()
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
	inspectorSection(c, "roster", i18n.T(c, "assistant_bot_roster"), nil, func() {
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
					Title:    i18n.T(c, kind.label),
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
						ui.Text(c.Key("n"), "+"+strconv.Itoa(more)).FontSize(metricsOf(c).caption).TextColor(p.MutedForeground).SingleLine()
					})
				})
		}
	})
}

// contactMember describes a member the squad can choose for a task.
type contactMember struct {
	Row         recipientRow
	Description string
}

type contactInfo struct {
	Memory       *contactMemoryRead
	Role         roleMeta
	Team         teamMeta
	Members      []contactMember
	Active, Done []service.Item
	// Work is the contact's projects and the owner's open items on its
	// tasks, drawn like Sailry's.
	Work botInfo
}

// renderContactInspector is a Bot's or squad's details in Sailry's
// vocabulary: the summary, what it works on now, what waits on the owner
// in its work, its projects, a squad's members, what it finished lately and
// its memory. Sections without content stay out.
func renderContactInspector(c *ui.Context, s screen, info recipientInfo, a screenActions) {
	contact, row := info.Contact, info.Identity
	summary := contact.Role.Description
	if row.Group == "team" {
		summary = strings.TrimSpace(contact.Team.Description)
		if summary == "" {
			summary = i18n.T(c, "assistant_squad_no_description")
		}
	}
	renderInspectorSummary(c, inspectorSummary{
		Name: row.displayName(c), Summary: summary,
		Avatar: func() { renderAvatarMoving(c, row, 40, kit.BotIdle) },
	})
	tasks := func(key string, items []service.Item, empty bool) {
		if len(items) == 0 && !empty {
			return
		}
		inspectorSection(c, key, i18n.T(c, key), nil, func() {
			if len(items) == 0 {
				inspectorEmpty(c, i18n.T(c, "assistant_contact_no_tasks"))
				return
			}
			inspectorGroup(c, "cards", func() {
				for i, item := range items {
					var open func()
					if a.OpenTaskByID != nil {
						open = func() { a.OpenTaskByID(item.ID) }
					}
					detail := screenProjectName(s, item.Project)
					if row.Group == "team" {
						if assignee := groupTaskAssigneeName(c, s, contact, item); assignee != "" {
							if detail != "" {
								detail += " · " + assignee
							} else {
								detail = assignee
							}
						}
					}
					renderInspectorRow(c, fmt.Sprint(item.ID), i == 0, inspectorRow{Title: item.Title, Detail: detail, Open: open,
						Trailing: func() { statusPill(c, item.Status) }})
				}
			})
		})
	}
	if len(contact.Members) > 0 {
		renderContactMembers(c, contact.Members)
	}
	tasks("assistant_contact_active", contact.Active, true)
	renderBotWaiting(c, &contact.Work, a)
	if len(contact.Work.Projects) > 0 {
		renderBotProjects(c, contact.Work.Projects, a)
	}
	tasks("assistant_contact_done", contact.Done, false)
	renderContactChannels(c, s, row.Key)
	renderContactMemory(c, s, info, a)
}

func renderContactChannels(c *ui.Context, s screen, recipientKey string) {
	if recipientKey == "" {
		return
	}
	var bound []service.ProjectSource
	for _, src := range s.Sources {
		if src.Kind == service.SourceKindPlugin && src.TargetRecipient == recipientKey {
			bound = append(bound, src)
		}
	}
	if len(bound) == 0 {
		return
	}
	pluginLabels := map[string]string{}
	for _, pl := range s.SourcePlugins {
		if pl.Declaration != nil {
			if loc := localizedPluginText(c, pl.Declaration.Label); loc != "" {
				pluginLabels[pl.Package] = loc
			}
		}
	}
	inspectorSection(c, "channels", i18n.T(c, "assistant_contact_channels"), nil, func() {
		inspectorGroup(c, "channel-rows", func() {
			for i, src := range bound {
				title := src.PackageID
				if label, ok := pluginLabels[src.PackageID]; ok {
					title = label
				}
				detail := src.Target
				if proj := screenProjectName(s, src.Project); proj != "" {
					if detail != "" {
						detail += " · " + proj
					} else {
						detail = proj
					}
				}
				renderInspectorRow(c, src.ID, i == 0, inspectorRow{
					Title:  title,
					Detail: detail,
				})
			}
		})
	})
}

// renderContactMembers lists a squad's members with their avatars and the
// descriptions the squad assigns their work by.
func renderContactMembers(c *ui.Context, members []contactMember) {
	inspectorSection(c, "members", i18n.T(c, "assistant_contact_members"), nil, func() {
		inspectorGroup(c, "member-rows", func() {
			for i, m := range members {
				renderInspectorRow(c, m.Row.Key, i == 0, inspectorRow{
					Leading: func() { renderAvatarAt(c, m.Row, 24) },
					Title:   m.Row.displayName(c), Detail: m.Description,
				})
			}
		})
	})
}

func groupTaskAssigneeName(c *ui.Context, s screen, contact *contactInfo, item service.Item) string {
	exec := strings.TrimSpace(item.WorkExecutor)
	if exec == "" {
		exec = strings.TrimSpace(item.Owner)
	}
	if exec == "" || strings.HasPrefix(exec, "team:") {
		return ""
	}
	for _, r := range s.Recipients {
		if r.Key == exec {
			return r.displayName(c)
		}
	}
	if contact != nil {
		for _, m := range contact.Members {
			if m.Row.Key == exec {
				return m.Row.displayName(c)
			}
		}
	}
	return ""
}
