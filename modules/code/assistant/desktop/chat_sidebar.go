package desktop

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type contactRow struct {
	recipientRow
	Node               protocol.NodeID
	SessionID          protocol.SessionID
	SessionFingerprint string
	SessionTitle       string
	Description        string
	LastActivity       int64
	Chatted, Running   bool
	Failed             bool
	WaitingCount       int
	Unread             bool
	// Replying is whether one of the contact's conversations has a turn
	// queued or running: its avatar turns a ring meanwhile.
	Replying bool
}

func sessionPreviewFingerprint(s *view.Session) string {
	if s == nil {
		return ""
	}
	var turn, status string
	var started, finished int64
	if r := s.Activity.Run; r != nil {
		turn = r.Turn.String()
		status = string(r.Status)
		if r.StartedMs != nil {
			started = *r.StartedMs
		}
		if r.FinishedMs != nil {
			finished = *r.FinishedMs
		}
	}
	return fmt.Sprintf("%d/%s/%s/%d/%d/%d", s.Revision, turn, status, started, finished, s.Activity.Attention.Revision)
}

// itemNeedsOwnerAction reports whether a task is waiting on the human boss.
func itemNeedsOwnerAction(item service.Item) bool {
	return item.NeedsOwnerAction()
}

// itemContactKey attributes a task to its owning contact: SourceGroup first,
// then ContactExecutor, then the project's charter lead.
func itemContactKey(item service.Item, leadByProj map[protocol.ProjectID]string) string {
	if key := service.NormalizeContactKey(item.SourceGroup); key != "" {
		return key
	}
	if key := service.NormalizeContactKey(item.ContactExecutor()); key != "" {
		return key
	}
	return service.NormalizeContactKey(leadByProj[item.Project])
}

func (p *workbench) contactWaitingCounts() map[string]int {
	proposals := make([]service.WaitingProposal, 0, len(p.proposals))
	for _, prop := range p.proposals {
		proposals = append(proposals, service.WaitingProposal{
			Project:   prop.Project,
			Session:   prop.Session,
			Recipient: deskRecipient(p.data.sessions[prop.Session]),
		})
	}
	var openInbox []service.InboxItem
	for _, inb := range p.inbox {
		if inb.State == service.InboxOpen {
			openInbox = append(openInbox, inb)
		}
	}
	awaitingSummary := make(map[protocol.ProjectID]bool, len(p.charters))
	for _, ch := range p.charters {
		if ch.FeedbackSummaryAt > 0 && strings.TrimSpace(ch.Lead) != "" {
			awaitingSummary[ch.Project] = true
		}
	}
	var openTriage []service.TriageItem
	for _, tr := range p.triage {
		if tr.Status == service.TriageOpen && awaitingSummary[tr.Project] {
			openTriage = append(openTriage, tr)
		}
	}
	counts := service.ComputeContactWaitingCounts(
		p.services.Node,
		p.items,
		p.charters,
		proposals,
		openInbox,
		openTriage,
	)
	if counts == nil {
		counts = make(map[string]int)
	}
	if n := counts[service.LeadBot]; n > 0 {
		counts[sailry] = n
	}
	for _, row := range p.data.contacts {
		if row.Node == p.services.Node && row.Waiting && counts[row.Key] == 0 {
			counts[row.Key] = 1
		}
	}
	if p.data.connected {
		for _, r := range p.data.recipients {
			if r.Group != "role" && r.Group != "team" {
				continue
			}
			if counts[r.Key] == 0 {
				if sess, ok := p.conversationSession(p.scopeFor(r.Key)); ok && sess.Activity.Waiting != nil {
					counts[r.Key] = 1
				}
			}
		}
	}
	return counts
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
		last     int64
		current  *view.Session
		replying bool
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
			info.replying = info.replying || !session.Archived && replyingRun(run.Status)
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
			row.Chatted, row.LastActivity, row.Replying = true, desk.last, desk.replying
			if desk.current != nil {
				row.SessionID = desk.current.ID
				row.SessionFingerprint = sessionPreviewFingerprint(desk.current)
				row.SessionTitle = desk.current.Activity.Title
				row.Waiting = desk.current.Activity.Waiting != nil
				row.Unread = desk.current.Activity.Attention.Unread
			}
			if desk.current != nil && desk.current.Activity.Run != nil {
				switch desk.current.Activity.Run.Status {
				case protocol.ConversationStatusFailed, protocol.ConversationStatusInterrupted:
					row.Failed = true
				}
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// replyingRun reports whether a run is still producing its reply.
func replyingRun(status protocol.ConversationStatus) bool {
	switch status {
	case "queued", "running", "stopping":
		return true
	}
	return false
}

func (p *workbench) sidebarContacts() []contactRow {
	running := make(map[string]bool)
	abnormal := make(map[string]bool)
	leadByProj := make(map[protocol.ProjectID]string, len(p.charters))
	for _, ch := range p.charters {
		if strings.TrimSpace(ch.Lead) != "" {
			leadByProj[ch.Project] = ch.Lead
		}
	}
	for _, item := range p.items {
		if item.Node != p.services.Node {
			continue
		}
		key := itemContactKey(item, leadByProj)
		if key == "" {
			continue
		}
		_, blocked := p.itemOpenInbox(item)
		switch p.classifyTaskState(item, blocked) {
		case taskStateRunning:
			running[key] = true
		case taskStateAbnormal:
			abnormal[key] = true
		}
	}
	waitingCount := p.contactWaitingCounts()
	rows := slices.Clone(p.data.contacts)
	for i := range rows {
		row := &rows[i]
		if row.Node != p.services.Node {
			continue
		}
		row.Running = running[row.Key]
		row.Failed = row.Failed || abnormal[row.Key]
		row.WaitingCount = waitingCount[row.Key]
		row.Waiting = row.WaitingCount > 0
		if row.Description == "" {
			if meta, ok := p.data.roleDetails[row.Key]; ok {
				row.Description = meta.Description
			} else if meta, ok := p.data.teamDetails[row.Key]; ok {
				row.Description = meta.Description
			}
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
	open := func(kind string) func() {
		return func() {
			if p.services.OpenRosterEditor != nil {
				p.services.OpenRosterEditor(p.desktopNode(), kind, "")
			}
		}
	}
	entries := []native.SidebarMenuEntry{
		{Label: i18n.T(c, "assistant_contact_new_bot"), Run: open("bot")},
		{Label: i18n.T(c, "assistant_contact_new_squad"), Run: open("group")},
		{Label: i18n.T(c, "assistant_contact_template"), Run: open("market-bots")},
	}
	recordsAction := func(c *ui.Context) {
		pal := theme.Of(c)
		active := (p.visible == nil || p.visible()) && s.View == viewRecords
		btn := kit.IconButton(c.Key("records"), recordsNavIcon, i18n.T(c, "assistant_records"), 20, active).
			OnClick(func() {
				if a.OpenRecords != nil {
					a.OpenRecords("")
				}
			})
		if !active {
			btn.TextColor(pal.HeadingInk())
		}
	}
	// Bots lists user-configured Bots (capped at 5 before "Show more") and keeps
	// its section header, permanent Records button, and "+" menu even when empty.
	section := native.SidebarSection{
		Key:          "assistant-bots",
		Title:        i18n.T(c, "assistant_bots"),
		HeaderAction: recordsAction,
		AddLabel:     i18n.T(c, "assistant_contact_add"),
		AddMenu:      entries,
		Limit:        5,
	}
	// Group chats always keep their section heading and add button even when empty.
	squads := native.SidebarSection{Key: "assistant-squads", Title: i18n.T(c, "assistant_squads"), AddLabel: entries[1].Label, Add: entries[1].Run, AddInPlace: true}
	for _, contact := range s.Contacts {
		into := &section
		if contact.Group == "team" {
			into = &squads
		}
		contactKey := contact.Key
		var menu []native.SidebarMenuEntry
		if a.OpenRecords != nil {
			menu = append(menu, native.SidebarMenuEntry{
				Label: i18n.T(c, "assistant_records_view"),
				Run:   func() { a.OpenRecords(contactKey) },
			})
		}
		if contact.ID != "" && p.services.OpenRosterEditor != nil {
			node, id := contact.Node, contact.ID
			editKind, deleteKind := "bot", "delete-bot"
			if contact.Group == "team" {
				editKind, deleteKind = "group", "delete-group"
			}
			menu = append(menu,
				native.SidebarMenuEntry{Label: i18n.T(c, "assistant_contact_edit"), Run: func() { p.services.OpenRosterEditor(node, editKind, id) }},
				native.SidebarMenuEntry{Label: i18n.T(c, "assistant_contact_delete"), Danger: true, Run: func() { p.services.OpenRosterEditor(node, deleteKind, id) }},
			)
		}
		into.Rows = append(into.Rows, native.SidebarSectionRow{
			Key: contact.Node.String() + "/" + contact.Key, Title: contact.displayName(c),
			Selected: s.View == viewRecipient && s.Host == contact.Node && s.Selected == contact.Key,
			Unread:   contact.Unread,
			Leading: func(c *ui.Context) {
				renderAvatarReplying(c, contact.recipientRow, 16, contact.Replying || contact.Running)
			},
			Trailing: func(c *ui.Context) {
				pal := theme.Of(c)
				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					dotSlot := func(key string, tone ui.Color, tip string) {
						// Match the 14px glyph slot of sidebar header buttons and project
						// row end chevrons so dots stay centered on the same vertical axis.
						slot := ui.Box(c.Key(key)).Size(14, 14).Shrink(0).Center()
						slot.Children(func() {
							ui.Box(c.Key("dot")).Size(6, 6).Radius(3).Background(tone)
						})
						kit.Tooltip(c, slot, tip)
					}
					switch {
					case contact.WaitingCount == 1:
						dotSlot("waiting-dot", pal.Warning, i18n.T(c, "assistant_waiting_badge"))
					case contact.WaitingCount > 1:
						badge := kit.Badge(c.Key("waiting"), waitingLabel(contact.WaitingCount), kit.Caution)
						kit.Tooltip(c, badge, i18n.T(c, "assistant_waiting_badge"))
					case contact.Failed:
						dotSlot("failed-dot", pal.Danger, i18n.T(c, "assistant_status_abnormal"))
					case contact.Replying || contact.Running:
						dotSlot("running-dot", pal.Primary, i18n.T(c, "assistant_card_running"))
					default:
						if label := contactTime(c, contact.LastActivity); label != "" {
							ui.Text(c.Key("time"), label).FontSize(12).TextColor(pal.SecondaryInk()).SingleLine()
						}
					}
				})
			},
			Open: func() { p.switchHost(contact.Node, func() { p.selectRecipient(contact.Key) }) },
			Menu: menu,
		})
	}
	return []native.SidebarSection{section, squads}
}

// waitingLabel is a waiting count as its badge reads, capped at 99+.
func waitingLabel(n int) string {
	if n > 99 {
		return "99+"
	}
	return strconv.Itoa(n)
}
