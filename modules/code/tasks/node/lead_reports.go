package tasksnode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	sdklogging "github.com/sailry/sailry-harness/sdk/logging"
	"strings"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	wakeTopicLeadReport       = "lead.report"
	leadReportSchedulePrefix  = "lead-report/"
	leadReportCollectInterval = 5 * time.Minute
)

type leadReportPayload struct {
	Lead string `json:"lead"`
}

// scheduleLeadReport makes lead's chat receive one combined report a few
// minutes after the first new brief, so briefs filed meanwhile join it.
func scheduleLeadReport(ctx context.Context, host native.Host, lead string) {
	lead = strings.TrimSpace(lead)
	if host == nil || lead == "" {
		return
	}
	key := leadReportSchedulePrefix + lead
	now := nowOrWall(host)
	existing, err := host.ListWakeSchedules(ctx, key)
	if err != nil {
		sdklogging.Warn("tasks", "schedule_lead_report", sdklogging.ErrorDetail(err))
		return
	}
	var rev uint64
	for _, s := range existing {
		if s.Key != key {
			continue
		}
		if pending, ok := onceTimingData(s.Timing); s.Enabled && ok && pending.AtMs > now.UnixMilli() {
			return
		}
		rev = s.Revision
	}
	payload, _ := json.Marshal(leadReportPayload{Lead: lead})
	if _, err := host.SetWakeSchedule(ctx, native.WakeSchedule{
		Key:      key,
		Revision: rev,
		Enabled:  true,
		Topic:    wakeTopicLeadReport,
		Payload:  payload,
		Timing:   protocol.DispatchTiming{Kind: "once", Data: protocol.DispatchTimingOncePayload{AtMs: now.Add(leadReportCollectInterval).UnixMilli()}},
		Missed:   native.WakeMissedCoalesce,
	}); err != nil {
		sdklogging.Warn("tasks", "schedule_lead_report", sdklogging.ErrorDetail(err))
	}
}

// handleLeadReportWake posts the briefs lead's brief-enabled projects filed
// since its last report as one card per project in lead's own chat: the
// Group's, a Bot's, or Sailry's. Briefs without changes are left out.
func handleLeadReportWake(ctx context.Context, host native.Host, event native.WakeEvent) error {
	if host == nil {
		return nil
	}
	var payload leadReportPayload
	if len(bytes.TrimSpace(event.Payload)) == 0 || json.Unmarshal(event.Payload, &payload) != nil || strings.TrimSpace(payload.Lead) == "" {
		return nil
	}
	lead := strings.TrimSpace(payload.Lead)
	svc, ok := boardServiceFor(host)
	if !ok || svc.store == nil {
		return nil
	}
	allowed, err := authorizedProjects(ctx, host)
	if err != nil {
		return err
	}
	reports, maxID, err := svc.store.PendingLeadReport(lead, func(r assistant.Report) bool {
		_, visible := allowed[r.Project]
		return !visible || r.Summary == noChangeBriefSummary
	})
	if err != nil {
		return err
	}
	if len(reports) == 0 {
		return svc.store.AdvanceLeadReport(lead, maxID)
	}
	report := assistant.LeadReport{At: nowOrWall(host).UnixMilli()}
	for _, r := range reports {
		report.Projects = append(report.Projects, assistant.LeadReportProject{
			Project: r.Project, Name: allowed[r.Project], Health: r.Health, Summary: r.Summary,
			Done: r.Done, Doing: r.Doing, Risks: r.Risks, Next: r.Next, Items: r.Items,
		})
	}
	session, err := svc.leadDeliverySession(ctx, host, lead)
	if err != nil {
		if faultIs(err, protocol.ErrorCodePermissionDenied) || faultIs(err, protocol.ErrorCodeInvalidRequest) {
			// The lead was removed; its projects report again once rebound.
			return svc.store.AdvanceLeadReport(lead, maxID)
		}
		return err
	}
	speaker, speakerRole := leadSpeaker(ctx, host, lead)
	if err := svc.postLeadDelivery(ctx, host, lead, native.TaskDeliveryPost{
		Session:     session,
		DedupKey:    fmt.Sprintf("lead-report:%s:%d", lead, maxID),
		Speaker:     speaker,
		SpeakerRole: speakerRole,
		Text:        formatLeadReport(report),
	}); err != nil {
		return err
	}
	return svc.store.AdvanceLeadReport(lead, maxID)
}

func formatLeadReport(report assistant.LeadReport) string {
	var text strings.Builder
	text.WriteString("# Daily report")
	for _, project := range report.Projects {
		text.WriteString("\n\n## ")
		name := strings.TrimSpace(project.Name)
		if name == "" {
			name = project.Project.String()
		}
		text.WriteString(name)
		if project.Health != "" {
			text.WriteString("\n\nHealth: ")
			text.WriteString(strings.ReplaceAll(string(project.Health), "_", " "))
		}
		if summary := strings.TrimSpace(project.Summary); summary != "" {
			text.WriteString("\n\n")
			text.WriteString(summary)
		}
		for _, section := range []struct {
			name  string
			items []string
		}{{"Done", project.Done}, {"Doing", project.Doing}, {"Risks", project.Risks}, {"Next", project.Next}} {
			items := make([]string, 0, len(section.items))
			for _, item := range section.items {
				if item = strings.TrimSpace(item); item != "" {
					items = append(items, item)
				}
			}
			if len(items) == 0 {
				continue
			}
			text.WriteString("\n\n### ")
			text.WriteString(section.name)
			for _, item := range items {
				text.WriteString("\n- ")
				text.WriteString(item)
			}
		}
	}
	return text.String()
}

// leadSpeaker names who speaks for lead in its chat: a Group's lead member
// or the Bot itself; Sailry uses its own default speaker.
func leadSpeaker(ctx context.Context, host native.Host, lead string) (string, *protocol.RoleID) {
	roleName := func(id protocol.RoleID) (string, *protocol.RoleID) {
		roles, err := host.ListRoles(ctx)
		if err != nil {
			return "", nil
		}
		for _, r := range roles {
			if r.ID == id {
				copied := id
				return r.Name, &copied
			}
		}
		return "", nil
	}
	if idText, ok := strings.CutPrefix(lead, "team:"); ok {
		teams, err := host.ListTeams(ctx)
		if err != nil {
			return "", nil
		}
		for _, team := range teams {
			if team.ID.String() == idText && team.Lead != nil {
				return roleName(*team.Lead)
			}
		}
		return "", nil
	}
	if idText, ok := strings.CutPrefix(lead, "role:"); ok {
		var id protocol.RoleID
		if id.UnmarshalText([]byte(idText)) == nil {
			return roleName(id)
		}
	}
	return "", nil
}

// leadDeliverySession is the visible destination. Background execution keeps
// its project-scoped context and never borrows a user's active conversation.
func (s *BoardService) leadDeliverySession(ctx context.Context, host native.Host, lead string) (protocol.SessionID, error) {
	if lead == assistant.LeadBot {
		return ensureSailrySession(ctx, host, s)
	}
	return channelContactSession(ctx, host, lead)
}

func (s *BoardService) postLeadDelivery(ctx context.Context, host native.Host, lead string, post native.TaskDeliveryPost) error {
	return postRoutedDelivery(post.Session, func(target protocol.SessionID) error {
		post.RequireActive = true
		post.Session = target
		_, err := host.PostTaskDelivery(ctx, post)
		return err
	}, func() (protocol.SessionID, error) {
		return s.leadDeliverySession(ctx, host, lead)
	})
}

func (s *BoardService) deliverInspectionSummary(ctx context.Context, host native.Host, ev native.TurnCompletionEvent) error {
	text := strings.TrimSpace(ev.ReplyText)
	if ev.Status != protocol.ConversationStatusCompleted || text == "" || text == noChangeBriefSummary {
		return nil
	}
	sess, err := host.ReadSession(ctx, ev.Session)
	if err != nil {
		return err
	}
	project, ok := sess.Association.ProjectLeadID()
	if !ok || sess.Association.Namespace != "sailry-code" || sess.Archived {
		return nil
	}
	charter, found, err := s.store.ReadCharter(project)
	if err != nil || !found || charter.Session != ev.Session || !sessionMatchesLeadRoster(sess, charter.Lead) {
		return err
	}
	if err := host.CheckProjectAccess(ctx, project, false); err != nil {
		return err
	}
	target, err := s.leadDeliverySession(ctx, host, charter.Lead)
	if err != nil {
		return err
	}
	if name := projectNameFromCatalog(ctx, host, project); name != "" {
		text = escapeMarkdownLinkLabel(name) + "\n\n" + text
	}
	speaker, role := leadSpeaker(ctx, host, charter.Lead)
	return s.postLeadDelivery(ctx, host, charter.Lead, native.TaskDeliveryPost{
		Session: target, DedupKey: "inspection:" + ev.Turn.String(), Speaker: speaker, SpeakerRole: role, Text: text,
	})
}
