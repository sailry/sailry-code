package desktop

import (
	"cmp"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type contactRow struct {
	recipientRow
	Node             protocol.NodeID
	LastActivity     int64
	Chatted, Running bool
}

func sailryRow(s screen) recipientRow {
	for _, row := range s.Recipients {
		if row.Key == sailry {
			row.Name, row.nameKey = "Sailry", assistantBotNameKey
			return row
		}
	}
	return recipientRow{Key: sailry, Name: "Sailry", nameKey: assistantBotNameKey}
}

func projectContacts(node protocol.NodeID, roster []recipient, sessions []view.Session) []contactRow {
	type activity struct {
		last    int64
		current *view.Session
	}
	desks := make(map[string]activity)
	for i := range sessions {
		session := &sessions[i]
		key := deskRecipient(*session)
		if key == "" {
			continue
		}
		info := desks[key]
		if !session.Archived && (info.current == nil || preferConversation(*session, *info.current)) {
			info.current = session
		}
		if run := session.Activity.Run; run != nil {
			if run.StartedMs != nil {
				info.last = max(info.last, *run.StartedMs)
			}
			if run.FinishedMs != nil {
				info.last = max(info.last, *run.FinishedMs)
			}
		}
		desks[key] = info
	}
	var rows []contactRow
	for _, r := range roster {
		if r.Group != "role" && r.Group != "team" {
			continue
		}
		row := contactRow{recipientRow: r.recipientRow, Node: node}
		if desk, found := desks[r.Key]; found {
			row.Chatted, row.LastActivity = true, desk.last
			row.Waiting = desk.current != nil && desk.current.Activity.Waiting != nil
		}
		rows = append(rows, row)
	}
	return rows
}

func (p *workbench) sidebarContacts() []contactRow {
	running, waiting := make(map[string]bool), make(map[string]bool)
	mark := func(key string, status service.Status) {
		if key == "" {
			return
		}
		switch status {
		case service.InProgress:
			running[key] = true
		case service.InReview:
			waiting[key] = true
		}
	}
	for _, item := range p.items {
		if item.Node != p.services.Node {
			continue
		}
		mark(item.ContactExecutor(), item.Status)
		if item.SourceGroup != "" {
			mark(item.SourceGroup, item.Status)
		}
	}
	rows := slices.Concat(p.data.contacts, p.data.remoteContacts)
	for i := range rows {
		row := &rows[i]
		if row.Node == p.services.Node {
			row.Running, row.Waiting = running[row.Key], row.Waiting || waiting[row.Key]
		} else {
			index := p.hosts.index[row.Node]
			row.Running = slices.Contains(index.RunningOwners, row.Key)
			row.Waiting = row.Waiting || slices.Contains(index.WaitingOwners, row.Key)
		}
	}
	slices.SortFunc(rows, func(a, b contactRow) int {
		if a.Chatted != b.Chatted {
			if a.Chatted {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(b.LastActivity, a.LastActivity), strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Key, b.Key), strings.Compare(a.Node.String(), b.Node.String()))
	})
	return rows
}

func contactTime(c *ui.Context, at int64) string {
	if at <= 0 {
		return ""
	}
	age := max(time.Since(time.UnixMilli(at)), 0)
	switch {
	case age < time.Minute:
		return i18n.T(c, "sidebar_age_seconds", "count", int(age.Seconds()))
	case age < time.Hour:
		return i18n.T(c, "sidebar_age_minutes", "count", int(age.Minutes()))
	case age < 24*time.Hour:
		return i18n.T(c, "sidebar_age_hours", "count", int(age.Hours()))
	default:
		return i18n.T(c, "sidebar_age_days", "count", int(age.Hours()/24))
	}
}

func (p *workbench) chatSidebarSections(c *ui.Context, a screenActions) []native.SidebarSection {
	s := p.projection
	count := func(n int) func(*ui.Context) {
		if n == 0 {
			return nil
		}
		return func(c *ui.Context) { kit.Badge(c.Key("count"), fmt.Sprint(n), kit.Neutral) }
	}
	top := native.SidebarSection{Key: "assistant-navigation", Top: true, Rows: []native.SidebarSectionRow{
		{Key: "board", Title: i18n.T(c, "assistant_board"), Selected: s.View == viewBoard, Leading: func(c *ui.Context) { ui.Icon(c, boardNavIcon).FontSize(16) }, Trailing: count(s.BoardActiveCount), Open: a.ShowBoard},
		{Key: "activity", Title: i18n.T(c, "assistant_contact_activity"), Selected: s.View == viewInbox, Leading: func(c *ui.Context) { ui.Icon(c, icons.Inbox).FontSize(16) }, Trailing: count(s.OpenInboxCount), Open: a.ShowInbox},
	}}
	open := func(kind string) func() {
		return func() {
			if p.services.OpenRosterEditor != nil {
				p.services.OpenRosterEditor(p.services.Node, kind, "")
			}
		}
	}
	entries := []native.SidebarMenuEntry{
		{Label: i18n.T(c, "assistant_contact_new_bot"), Run: open("bot")},
		{Label: i18n.T(c, "assistant_contact_new_squad"), Run: open("group")},
		{Label: i18n.T(c, "assistant_contact_template"), Run: open("templates")},
	}
	// Bots lists user-configured Bots (capped at 5 before "Show more") and keeps
	// its section header and "+" menu even when empty.
	section := native.SidebarSection{Key: "assistant-bots", Title: i18n.T(c, "assistant_bots"), AddLabel: i18n.T(c, "assistant_contact_add"), AddMenu: entries, Limit: 5}
	// Group chats always keep their section heading and add button even when empty.
	squads := native.SidebarSection{Key: "assistant-squads", Title: i18n.T(c, "assistant_squads"), AddLabel: entries[1].Label, Add: entries[1].Run, AddInPlace: true}
	for _, contact := range s.Contacts {
		into := &section
		if contact.Group == "team" {
			into = &squads
		}
		var menu []native.SidebarMenuEntry
		if contact.ID != "" && p.services.OpenRosterEditor != nil {
			node, id := contact.Node, contact.ID
			editKind, deleteKind := "bot", "delete-bot"
			if contact.Group == "team" {
				editKind, deleteKind = "group", "delete-group"
			}
			menu = []native.SidebarMenuEntry{
				{Label: i18n.T(c, "assistant_contact_edit"), Run: func() { p.services.OpenRosterEditor(node, editKind, id) }},
				{Label: i18n.T(c, "assistant_contact_delete"), Danger: true, Run: func() { p.services.OpenRosterEditor(node, deleteKind, id) }},
			}
		}
		into.Rows = append(into.Rows, native.SidebarSectionRow{
			Key: contact.Node.String() + "/" + contact.Key, Title: contact.Name,
			Selected: s.View == viewRecipient && s.Host == contact.Node && s.Selected == contact.Key,
			Leading:  func(c *ui.Context) { renderAvatarAt(c, contact.recipientRow, 16) },
			Trailing: func(c *ui.Context) {
				pal, m := theme.Of(c), metricsOf(c)
				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					if contact.Running || contact.Waiting {
						tone := pal.Success
						label := "assistant_running_badge"
						if contact.Waiting {
							tone = pal.Warning
							label = "assistant_waiting_badge"
						}
						dot := ui.Box(c.Key("status")).Size(6, 6).Radius(3).Background(tone)
						kit.Tooltip(c, dot, i18n.T(c, label))
					}
					if label := s.hostTag(contact.Node); label != "" {
						ui.Text(c.Key("host"), label).FontSize(m.title).TextColor(pal.Description()).SingleLine()
					}
					if label := contactTime(c, contact.LastActivity); label != "" {
						ui.Text(c.Key("time"), label).FontSize(12).TextColor(pal.MutedForeground.Alpha(0.6)).SingleLine()
					}
				})
			},
			Open: func() { p.switchHost(contact.Node, func() { p.selectRecipient(contact.Key) }) },
			Menu: menu,
		})
	}
	return []native.SidebarSection{top, section, squads}
}

func (p *workbench) projectOwner(pr *native.ProjectMenuProject) (protocol.NodeID, protocol.ProjectID, bool) {
	if pr == nil {
		return protocol.NodeID{}, protocol.ProjectID{}, false
	}
	project, err := protocol.ParseProjectID(pr.ID)
	node := p.hosts.base.Node
	if node == (protocol.NodeID{}) {
		node = p.services.Node
	}
	if pr.Host != "" {
		peer, parseErr := hex.DecodeString(pr.Host)
		if parseErr != nil || len(peer) != len(node) {
			return protocol.NodeID{}, protocol.ProjectID{}, false
		}
		copy(node[:], peer)
	}
	return node, project, err == nil
}

func (p *workbench) projectBadge(c *ui.Context, pr *native.ProjectMenuProject) string {
	node, project, valid := p.projectOwner(pr)
	if !valid {
		return ""
	}
	health := service.HealthUnknown
	if node == p.services.Node {
		if charter, found := p.charterFor(project); found {
			health = charter.Health
		}
	} else {
		for _, row := range p.hosts.index[node].Projects {
			if row.ID == project {
				health = row.Charter.Health
				break
			}
		}
	}
	// Only a project that needs a look is marked, so a mark stands out; on
	// track and not yet judged leave the row plain.
	if health != service.HealthAtRisk && health != service.HealthOffTrack {
		return ""
	}
	label := healthLabel(c, health)
	dot := ui.Box(c).Role(ui.RoleImage).Label(label).Size(6, 6).Radius(3).Background(healthTone(theme.Of(c), health))
	kit.Tooltip(c, dot, label)
	return label
}

func (p *workbench) projectSettingsEntry(c *ui.Context, pr *native.ProjectMenuProject) native.SidebarMenuEntry {
	node, project, valid := p.projectOwner(pr)
	if !valid || pr.Offline {
		return native.SidebarMenuEntry{}
	}
	return native.SidebarMenuEntry{Label: i18n.T(c, "assistant_project_settings") + "…", Run: func() {
		p.switchHost(node, func() { p.openCharterDialog(project) })
	}}
}

var boardNavIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2.5"/><path d="M9 4v16M15 4v16"/></svg>`))

// hostTag is node's tag on navigation rows: empty with a single host.
func (s screen) hostTag(node protocol.NodeID) string {
	if !s.multiHost() {
		return ""
	}
	for _, h := range s.Hosts {
		if h.Node == node {
			return h.Label
		}
	}
	return ""
}
