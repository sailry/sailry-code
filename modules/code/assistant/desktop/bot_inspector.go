package desktop

import (
	"fmt"
	"strconv"
	"strings"
	"time"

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

// contactNotebook is one Bot's notes: the contact's own, or a squad
// member's with that member's row.
type contactNotebook struct {
	ID        string
	Member    *recipientRow
	UpdatedAt int64
}

// contactMember is a squad member with the flow steps it takes.
type contactMember struct {
	Row   recipientRow
	Lead  bool
	Steps []string // flow step kinds, in flow order
}

type contactInfo struct {
	Notebooks    []contactNotebook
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
	model, summary := contact.Role.Model, contact.Role.Description
	if row.Group == "team" {
		model, summary = contact.Team.Model, contact.Team.Description
	}
	if model == "" {
		model = i18n.T(c, "assistant_contact_default_model")
	}
	renderInspectorSummary(c, inspectorSummary{
		Name: row.displayName(c), Summary: summary, Meta: []inspectorMeta{{Text: model}},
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
					renderInspectorRow(c, fmt.Sprint(item.ID), i == 0, inspectorRow{Title: item.Title, Detail: screenProjectName(s, item.Project), Open: open,
						Trailing: func() { statusPill(c, item.Status) }})
				}
			})
		})
	}
	tasks("assistant_contact_active", contact.Active, true)
	if contact.Work.Total > 0 {
		renderBotWaiting(c, &contact.Work, a)
	}
	if len(contact.Work.Projects) > 0 {
		renderBotProjects(c, contact.Work.Projects, a)
	}
	if len(contact.Members) > 0 {
		renderContactMembers(c, contact.Members)
	}
	tasks("assistant_contact_done", contact.Done, false)
	renderContactMemory(c, contact.Notebooks, a)
}

// renderContactMembers lists a squad's members with their avatars, the
// flow steps each takes, and which one is captain.
func renderContactMembers(c *ui.Context, members []contactMember) {
	inspectorSection(c, "members", i18n.T(c, "assistant_contact_members"), nil, func() {
		inspectorGroup(c, "member-rows", func() {
			for i, m := range members {
				steps := make([]string, len(m.Steps))
				for j, kind := range m.Steps {
					steps[j] = i18n.T(c, "assistant_flow_"+kind)
				}
				renderInspectorRow(c, m.Row.Key, i == 0, inspectorRow{
					Leading: func() { renderAvatarAt(c, m.Row, 24) },
					Title:   m.Row.displayName(c), Detail: strings.Join(steps, " · "),
					Trailing: func() {
						if m.Lead {
							inspectorPill(c, "lead", i18n.T(c, "assistant_contact_captain"), theme.Of(c).Primary)
						}
					},
				})
			}
		})
	})
}

// renderContactMemory lists the notebooks behind a contact: its own, or
// each squad member's, with when they last changed; a row opens its editor.
func renderContactMemory(c *ui.Context, notes []contactNotebook, a screenActions) {
	if len(notes) == 0 {
		return
	}
	inspectorSection(c, "memory", i18n.T(c, "assistant_contact_memory"), nil, func() {
		inspectorGroup(c, "notes", func() {
			for i, note := range notes {
				var open func()
				if a.OpenContactEditor != nil {
					open = func() { a.OpenContactEditor("memory", note.ID) }
				}
				title, detail := i18n.T(c, "assistant_contact_notebook"), i18n.T(c, "assistant_contact_memory_none")
				if note.UpdatedAt > 0 {
					detail = i18n.T(c, "assistant_contact_memory_updated", "when", time.UnixMilli(note.UpdatedAt).Local().Format("2006-01-02 15:04"))
				}
				r := inspectorRow{Title: title, Detail: detail, Open: open}
				if m := note.Member; m != nil {
					r.Title, r.Leading = m.displayName(c), func() { renderAvatarAt(c, *m, 24) }
				}
				renderInspectorRow(c, note.ID, i == 0, r)
			}
		})
	})
}
