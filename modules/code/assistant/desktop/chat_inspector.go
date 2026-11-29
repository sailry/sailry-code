package desktop

import (
	"fmt"
	"slices"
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

const (
	inspectorMaxTasks    = 8
	inspectorMaxTimeline = 12
)

type inspectorMember struct {
	Row         recipientRow
	Description string
	ReadOnly    bool
	Model       string
}

type inspectorEvent struct {
	Item   service.Item
	Record service.TaskRecord
}

type recipientInfo struct {
	Kind         string // "sailry", "group", "team", "role", "project_lead"
	Identity     recipientRow
	Charter      *service.Charter
	ProjectName  string
	ProjectID    protocol.ProjectID
	HandleKey    string // team/role key (e.g. "ux_designer")
	Description  string
	Instructions string
	ReadOnly     bool
	Members      []inspectorMember
	Bot          *botInfo
	Tasks        []service.Item
	Timeline     []inspectorEvent
	historyKey   string
	taskIDs      []uint64
}

func (p *workbench) buildRecipientInfo(s screen) *recipientInfo {
	v := p.activeView()
	if v == viewProject && p.projectTab == projectTabLead && s.Charter != nil {
		return p.buildProjectLeadInfo(s)
	}
	if v != viewRecipient || s.Identity.Key == "" {
		return nil
	}
	info := &recipientInfo{Identity: s.Identity}
	memberKeys := map[string]bool{}
	if id, ok := botID(s.Identity.Key); ok {
		info.Kind, info.Bot = botInspectorKind, buildBotInfo(s, id)
		return info
	}
	switch {
	case s.Identity.Group == groupRecipientKind:
		info.Kind = groupRecipientKind
		if group, ok := p.data.groups[s.Identity.Key]; ok {
			for _, m := range group.Members {
				k := m.Key()
				memberKeys[k] = true
				if r, found := p.data.recipient(k); found {
					info.Members = append(info.Members, p.toInspectorMember(r.recipientRow))
					if m.Kind == service.GroupMemberTeam {
						if meta, ok := p.data.teamDetails[k]; ok {
							for _, rid := range meta.Members {
								memberKeys["role:"+rid.String()] = true
							}
						}
					}
				}
			}
		}
	case s.Identity.Group == "team":
		info.Kind = "team"
		memberKeys[s.Identity.Key] = true
		if meta, ok := p.data.teamDetails[s.Identity.Key]; ok {
			info.HandleKey = meta.Key
			info.Description = strings.TrimSpace(meta.Description)
			info.Instructions = strings.TrimSpace(meta.Instructions)
			for _, rid := range meta.Members {
				rk := "role:" + rid.String()
				memberKeys[rk] = true
				if r, found := p.data.recipient(rk); found {
					info.Members = append(info.Members, p.toInspectorMember(r.recipientRow))
				}
			}
		}
	case s.Identity.Group == "role":
		info.Kind = "role"
		memberKeys[s.Identity.Key] = true
		if meta, ok := p.data.roleDetails[s.Identity.Key]; ok {
			info.HandleKey = meta.Key
			info.Description = strings.TrimSpace(meta.Description)
			info.Instructions = strings.TrimSpace(meta.Instructions)
			info.ReadOnly = meta.ReadOnly
		}
		for _, r := range p.data.recipients {
			if r.Group != "team" {
				continue
			}
			meta := p.data.teamDetails[r.Key]
			for _, rid := range meta.Members {
				if "role:"+rid.String() == s.Identity.Key {
					info.Members = append(info.Members, p.toInspectorMember(r.recipientRow))
					break
				}
			}
		}
	}

	// Collect related tasks for this recipient/session on this Node.
	p.populateInspectorTasks(info, s.Identity.Key, s.Session, func(item service.Item) bool {
		if s.Session != (protocol.SessionID{}) && (item.Session == s.Session || item.Assignment == s.Session) {
			return true
		}
		return memberKeys[item.Owner] || memberKeys[item.WorkExecutor]
	})
	return info
}

func (p *workbench) toInspectorMember(row recipientRow) inspectorMember {
	m := inspectorMember{Row: row}
	switch row.Group {
	case "team":
		meta := p.data.teamDetails[row.Key]
		m.Description, m.Model = strings.TrimSpace(meta.Description), meta.Model
	case "role":
		meta := p.data.roleDetails[row.Key]
		m.Description, m.Model = strings.TrimSpace(meta.Description), meta.Model
		m.ReadOnly = meta.ReadOnly
	}
	return m
}

func inspectorTaskPriority(item service.Item, activeSession protocol.SessionID) int {
	if activeSession != (protocol.SessionID{}) && (item.Session == activeSession || item.Assignment == activeSession) {
		return 0
	}
	if item.NeedsInput != "" {
		return 1
	}
	switch item.Status {
	case service.InReview:
		return 2
	case service.InProgress:
		return 3
	case service.Todo:
		return 4
	default:
		return 5
	}
}

func (p *workbench) refreshInspectorHistory() {
	info := p.projection.Inspector
	if info == nil || info.historyKey == "" || len(info.taskIDs) == 0 {
		p.inspectorHistoryKey, p.inspectorHistory = "", nil
		return
	}
	useNode, services, store := p.useNodeBoard(), p.services, p.store
	if p.inspectorHistoryKey == info.historyKey || (store == nil && !useNode) || services.Post == nil || services.Async == nil {
		return
	}
	key := info.historyKey
	ids := slices.Clone(info.taskIDs)
	p.inspectorHistoryKey, p.inspectorHistory = key, nil
	scope := p.readContext
	if !services.Async(func() {
		var rows []service.TaskRecord
		var err error
		if useNode {
			var res struct {
				Records []service.TaskRecord `json:"records"`
			}
			res, err = callNodeBoard[struct {
				Records []service.TaskRecord `json:"records"`
			}](services, scope, "board_history", protocol.ProjectID{}, map[string]any{
				"items": ids,
				"limit": inspectorMaxTimeline,
			})
			rows = res.Records
		} else {
			rows, err = store.HistoryBatch(ids, inspectorMaxTimeline)
		}
		services.Post(func(*ui.Context) {
			if p.closed || !p.active || p.readContext != scope || p.inspectorHistoryKey != key {
				return
			}
			if err == nil {
				p.inspectorHistory = rows
			}
			p.invalidate()
		})
	}) {
		p.inspectorHistoryKey = ""
	}
}

func renderInspectorHeader(c *ui.Context, info recipientInfo) {
	p := theme.Of(c)
	titleKey := "assistant_inspector_bot"
	switch info.Kind {
	case "project_lead":
		titleKey = "assistant_inspector_project_lead"
	case groupRecipientKind:
		titleKey = "assistant_inspector_group"
	case "team":
		titleKey = "assistant_inspector_team"
	case "role":
		titleKey = "assistant_inspector_role"
	}
	ui.Row(c.Key("inspector-head")).Grow(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
		ui.Text(c, i18n.T(c, titleKey)).FontSize(kit.RowFont).TextColor(p.Foreground).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
	})
}

func renderChatInspector(c *ui.Context, s screen, a screenActions) {
	info := s.Inspector
	if info == nil {
		return
	}
	key := info.Identity.Key
	if info.Kind == "project_lead" {
		key = "project:" + info.ProjectID.String()
	}
	ui.Scroll(c.Key("inspector-scroll")).Fill().MinWidth(0).MinHeight(0).Children(func() {
		ui.Column(c.Key(key)).FillWidth().MinWidth(0).Padding(0, 0, 8, 0).Children(func() {
			if info.Kind == botInspectorKind {
				renderBotInspector(c, s, *info, a)
				return
			}
			renderInspectorProfile(c, s, *info)
			if info.Kind == "project_lead" && info.Charter != nil {
				renderLeadSchedule(c, s, *info.Charter)
			} else if info.Instructions != "" {
				inspectorSection(c, "instructions", i18n.T(c, "assistant_inspector_instructions"), 0, nil, func() {
					inspectorProse(c, "text", info.Instructions, 6)
				})
			}
			if info.Kind == groupRecipientKind && len(s.SessionMinutes) > 0 {
				renderInspectorMinutes(c, s, a)
			}
			// A project lead is a Bot: its team is whoever the work goes to.
			if info.Kind != "project_lead" {
				renderInspectorMembers(c, s, *info, a)
			}
			renderInspectorTasks(c, s, *info, a)
			renderInspectorTimeline(c, s, *info, a)
		})
	})
}

func renderInspectorProfile(c *ui.Context, s screen, info recipientInfo) {
	avatar := func() { renderAvatarMoving(c, info.Identity, 40, kit.BotIdle) }
	if info.Kind == "project_lead" && info.Charter != nil {
		charter := *info.Charter
		head := inspectorSummary{
			Avatar: avatar, Name: info.Identity.displayName(c), Summary: charter.Goal,
			Extra: func() { renderLeadStatus(c, charter) },
		}
		if info.ProjectName != "" {
			head.Meta = append(head.Meta, inspectorMeta{Icon: icons.Folder, Text: info.ProjectName})
		}
		head.Meta = append(head.Meta, inspectorMeta{Text: i18n.T(c, "assistant_inspector_autonomy", "level", autonomyLabel(c, charter.Autonomy))})
		renderInspectorSummary(c, head)
		return
	}
	badgeKey := "assistant_inspector_bot_badge"
	switch info.Kind {
	case sailry, groupRecipientKind:
		badgeKey = "assistant_inspector_group_badge"
	case "team":
		badgeKey = "assistant_team"
	case "role":
		badgeKey = "assistant_role"
	}
	desc := info.Description
	if desc == "" {
		switch info.Kind {
		case sailry:
			desc = i18n.T(c, "assistant_inspector_sailry_desc")
		case groupRecipientKind:
			desc = i18n.T(c, "assistant_inspector_group_desc", "count", strconv.Itoa(len(info.Members)))
		}
	}
	head := inspectorSummary{Avatar: avatar, Name: info.Identity.displayName(c), Pill: i18n.T(c, badgeKey), Summary: desc}
	if info.HandleKey != "" {
		head.Meta = append(head.Meta, inspectorMeta{Text: "@" + info.HandleKey})
	}
	if info.ReadOnly {
		head.Meta = append(head.Meta, inspectorMeta{Text: i18n.T(c, "assistant_inspector_readonly")})
	}
	renderInspectorSummary(c, head)
}

// renderLeadStatus is the lead's latest status in a box tinted by its
// health, the health and the time over the text; a lead that has not
// reported yet has a quiet one saying so.
func renderLeadStatus(c *ui.Context, charter service.Charter) {
	p := theme.Of(c)
	tone := healthTone(p, charter.Health)
	box := ui.Column(c.Key("status")).FillWidth().MinWidth(0).Gap(8).Padding(14).Radius(10)
	if charter.Health == service.HealthUnknown || charter.Status == "" {
		inspectorMaterial(c, box).Border(1, p.Border)
	} else {
		box.Background(tone.Alpha(0.09)).Border(1, tone.Alpha(0.3))
	}
	box.Children(func() {
		ui.Row(c.Key("head")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			inspectorDot(c, "dot", 8, tone)
			label, ink := healthLabel(c, charter.Health), tone
			if charter.Health == service.HealthUnknown {
				ink = p.MutedForeground
			}
			ui.Text(c.Key("health"), label).FontSize(inspText).FontWeight(600).TextColor(ink).SingleLine()
			ui.Box(c.Key("gap")).Grow(1)
			if charter.StatusAt > 0 {
				st := ui.Text(c.Key("at"), taskStamp(c, charter.StatusAt, 0)).FontSize(inspCaption).TextColor(p.Description()).SingleLine()
				kit.Tooltip(c, st, taskFullStamp(charter.StatusAt))
			}
		})
		if charter.Status == "" {
			ui.Text(c.Key("text"), i18n.T(c, "assistant_inspector_status_empty")).FillWidth().FontSize(inspText).TextColor(p.MutedForeground)
			return
		}
		ui.Text(c.Key("text"), charter.Status).FillWidth().FontSize(inspText).LineHeight(1.55).TextColor(p.Foreground)
	})
}

// renderLeadSchedule lists the lead's routine in a group.
func renderLeadSchedule(c *ui.Context, s screen, charter service.Charter) {
	p := theme.Of(c)
	inspectorSection(c, "schedule", i18n.T(c, "assistant_settings_schedule"), 0, nil, func() {
		inspectorGroup(c, "facts", func() {
			// The brief and the heartbeat both lead with an on/off dot.
			brief := p.Description()
			if charter.Brief.Enabled && len(charter.Brief.Weekdays) > 0 {
				brief = p.Success
			}
			inspectorFactRow(c, "brief", true, i18n.T(c, "assistant_charter_brief"), briefScheduleSummary(c, charter.Brief), &brief)
			beat := p.Description()
			if charter.HeartbeatEnabled() {
				beat = p.Success
			}
			inspectorFactRow(c, "heartbeat", false, i18n.T(c, "assistant_charter_heartbeat"), heartbeatIntervalLabel(c, charter.Heartbeat), &beat)
			used, limit := s.WakeUsage[charter.Project], charter.EffectiveDailyWakeLimit()
			inspectorFactRow(c, "budget", false, i18n.T(c, "assistant_inspector_wakes"), fmt.Sprintf("%d / %d", used, limit), nil)
		})
		if charter.ScheduleError != "" {
			ui.Text(c.Key("schedule-error"), charter.ScheduleError).FillWidth().FontSize(inspSmall).TextColor(p.Danger)
		}
	})
}

// briefScheduleSummary is a brief's days and time, naming the workweek,
// the weekend and every day as such.
func briefScheduleSummary(c *ui.Context, b service.BriefSchedule) string {
	if !b.Enabled || len(b.Weekdays) == 0 {
		return i18n.T(c, "assistant_brief_off")
	}
	days := slices.Clone(b.Weekdays)
	slices.Sort(days)
	days = slices.Compact(days)
	at := fmt.Sprintf("%02d:%02d", b.Hour, b.Minute)
	var name string
	switch {
	case slices.Equal(days, []int{1, 2, 3, 4, 5}):
		name = i18n.T(c, "assistant_brief_workdays")
	case slices.Equal(days, []int{6, 7}):
		name = i18n.T(c, "assistant_brief_weekends")
	case slices.Equal(days, []int{1, 2, 3, 4, 5, 6, 7}):
		name = i18n.T(c, "assistant_brief_everyday")
	default:
		return briefScheduleLabel(c, b)
	}
	out := name + " " + at
	if tz := strings.TrimSpace(b.Timezone); tz != "" {
		out += " " + tz
	}
	return out
}

func renderInspectorMembers(c *ui.Context, s screen, info recipientInfo, a screenActions) {
	headingKey := "assistant_inspector_members"
	switch info.Kind {
	case "team":
		headingKey = "assistant_inspector_team_members"
	case "role":
		headingKey = "assistant_inspector_member_of"
	}
	mentionable := info.Kind != "role" && !s.ReadOnly && a.Mention != nil
	inspectorSection(c, "members", i18n.T(c, headingKey), len(info.Members), nil, func() {
		if len(info.Members) == 0 {
			inspectorEmpty(c, i18n.T(c, "assistant_inspector_members_empty"))
			return
		}
		inspectorGroup(c, "rows", func() {
			for i, member := range info.Members {
				member := member
				detail := i18n.T(c, "assistant_role")
				if member.Row.Group == "team" {
					detail = i18n.T(c, "assistant_team")
				}
				if member.Model != "" {
					detail += " · " + member.Model
				}
				row := inspectorRow{
					Leading: func() { renderAvatarAt(c, member.Row, 28) },
					Title:   member.Row.displayName(c), Detail: detail,
				}
				if mentionable {
					row.Open = func() { a.Mention(member.Row) }
					row.Trailing = func() { ui.Icon(c, iconAt).FontSize(14).TextColor(theme.Of(c).Description()) }
				}
				renderInspectorRow(c, member.Row.Key, i == 0, row)
			}
		})
	})
}

func renderInspectorTasks(c *ui.Context, s screen, info recipientInfo, a screenActions) {
	inspectorSection(c, "tasks", i18n.T(c, "assistant_inspector_tasks"), len(info.Tasks), nil, func() {
		if len(info.Tasks) == 0 {
			inspectorEmpty(c, i18n.T(c, "assistant_inspector_tasks_empty"))
			return
		}
		inspectorGroup(c, "rows", func() {
			for i, item := range info.Tasks {
				item := item
				detail := statusLabel(c, item.Status)
				if s.GlobalList || info.Kind == sailry || info.Kind == groupRecipientKind {
					if project := itemProjectName(c, s, item.Project); project != "" {
						detail += " · " + project
					}
				}
				if item.NeedsInput != "" {
					detail = item.NeedsInput
				}
				row := inspectorRow{
					Leading: func() { statusMarkAt(c, item.Status, 16) },
					Title:   item.Title, Detail: detail,
					Trailing: func() { inspectorTag(c, "num", itemNumber(item.ID)) },
				}
				if a.Open != nil {
					row.Open = func() { a.Open(item) }
				}
				renderInspectorRow(c, item.ID, i == 0, row)
			}
		})
	})
}

// renderInspectorTimeline is the related tasks' records, newest first, by
// day: the time, a dot in the record's tone on a rail, the task's title,
// its number with what happened (a stage change as from → to), and the
// record's note in up to two lines.
func renderInspectorTimeline(c *ui.Context, s screen, info recipientInfo, a screenActions) {
	p := theme.Of(c)
	label := i18n.T(c, "assistant_inspector_timeline")
	inspectorSection(c, "timeline-section", label, len(info.Timeline), nil, func() {
		if len(info.Timeline) == 0 {
			inspectorEmpty(c, i18n.T(c, "assistant_inspector_timeline_empty"))
			return
		}
		days := groupByDay(c, info.Timeline, func(ev inspectorEvent) int64 { return ev.Record.At })
		ui.Column(c.Key("list")).Role(ui.RoleList).Label(label).FillWidth().MinWidth(0).Gap(4).Children(func() {
			for _, day := range days {
				ui.Text(c.Key("day-"+day.key), day.label).FontSize(inspCaption).TextColor(p.Description()).SingleLine()
				ui.Column(c.Key(day.key)).MinWidth(0).Margin(0, -8, 0, -8).Children(func() {
					for n, i := range day.rows {
						renderTimelineEntry(c, s, info.Timeline[i], i, n == len(day.rows)-1, a)
					}
				})
			}
		})
	})
}

func renderTimelineEntry(c *ui.Context, s screen, ev inspectorEvent, key int, last bool, a screenActions) {
	p := theme.Of(c)
	r := ev.Record
	var open func()
	if a.Open != nil {
		open = func() { a.Open(ev.Item) }
	}
	title := ev.Item.Title
	row := inspectorRowBase(c, key, itemNumber(ev.Item.ID)+" "+title, open)
	row.Role(ui.RoleListItem).FillWidth().MinWidth(0).Padding(0, 8).Radius(8).Gap(10).AlignItems(ui.Stretch)
	row.Children(func() {
		stamp := i18n.T(c, "assistant_task_time_unrecorded")
		if r.At > 0 {
			stamp = clockStamp(r.At)
		}
		ui.Text(c.Key("at"), stamp).Width(44).Shrink(0).Padding(9, 0, 0, 0).FontSize(inspCaption).TextColor(p.Description()).
			TextAlign(ui.End).SingleLine()
		ui.Column(c.Key("rail")).Width(14).Shrink(0).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("dot")).Size(10, 10).Radius(5).Margin(12, 0, 0, 0).Background(timelineTone(p, r)).Shrink(0)
			line := ui.Box(c.Key("line")).Width(2).Grow(1).Margin(3, 0, 0, 0).Background(p.Border)
			if last {
				line.Opacity(0)
			}
		})
		ui.Column(c.Key("body")).Grow(1).Shrink(1).MinWidth(0).Gap(3).Padding(7, 0, 12, 0).Children(func() {
			ui.Text(c.Key("title"), title).FontSize(inspText).TextColor(p.Foreground).SingleLine().Ellipsis("…").MinWidth(0)
			ui.Row(c.Key("meta")).FillWidth().MinWidth(0).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				inspectorTag(c, "num", itemNumber(ev.Item.ID))
				renderTimelineChange(c, s, r)
			})
			if note := strings.TrimSpace(r.Text); note != "" {
				ui.Text(c.Key("note"), note).FillWidth().FontSize(inspSmall).LineHeight(1.5).TextColor(p.MutedForeground).
					MaxLines(2).Ellipsis("…")
			}
		})
	})
}

// renderTimelineChange is what a record did: a stage change as two dotted
// stages, from → to, anything else as its title.
func renderTimelineChange(c *ui.Context, s screen, r service.TaskRecord) {
	p := theme.Of(c)
	stage := func(key string, status service.Status, ink ui.Color) {
		ui.Row(c.Key(key)).Gap(5).AlignItems(ui.Center).Shrink(0).Children(func() {
			inspectorDot(c, "dot", 7, taskStageTone(p, status))
			ui.Text(c.Key("label"), statusLabel(c, status)).FontSize(inspCaption).TextColor(ink).SingleLine()
		})
	}
	moved := (r.Kind == service.RecordMoved || r.Kind == service.RecordNodeWork) &&
		slices.Contains(boardStages[:], r.Status) && r.Status != r.PreviousStatus
	if !moved {
		text := taskRecordTitle(c, r, s)
		if strings.TrimSpace(text) == "" {
			text = i18n.T(c, "assistant_task_record_updated")
		}
		ui.Text(c.Key("what"), text).FontSize(inspCaption).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		return
	}
	if slices.Contains(boardStages[:], r.PreviousStatus) {
		stage("from", r.PreviousStatus, p.MutedForeground)
		ui.Text(c.Key("arrow"), "→").FontSize(inspCaption).TextColor(p.Description()).SingleLine()
	}
	stage("to", r.Status, p.Foreground)
}

// timelineTone is a record's dot: its stage's color for a stage change,
// the record's tone otherwise, and a new task's violet.
func timelineTone(p *theme.Palette, r service.TaskRecord) ui.Color {
	if r.Kind == service.RecordCreated {
		return p.Primary
	}
	if r.Kind == service.RecordEdited {
		return p.MutedForeground
	}
	return taskRecordTone(p, r)
}
