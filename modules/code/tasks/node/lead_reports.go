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
	block, err := json.Marshal(report)
	if err != nil {
		return err
	}
	var session protocol.SessionID
	if lead == assistant.LeadBot {
		session, err = ensureSailrySession(ctx, host, svc)
	} else {
		session, err = channelContactSession(ctx, host, lead)
	}
	if err != nil {
		if faultIs(err, protocol.ErrorCodePermissionDenied) || faultIs(err, protocol.ErrorCodeInvalidRequest) {
			// The lead was removed; its projects report again once rebound.
			return svc.store.AdvanceLeadReport(lead, maxID)
		}
		return err
	}
	speaker, speakerRole := leadSpeaker(ctx, host, lead)
	if _, err := host.PostTaskDelivery(ctx, native.TaskDeliveryPost{
		Session:     session,
		DedupKey:    fmt.Sprintf("lead-report:%s:%d", lead, maxID),
		Speaker:     speaker,
		SpeakerRole: speakerRole,
		Text:        "```" + assistant.LeadReportBlock + "\n" + string(block) + "\n```",
	}); err != nil {
		return err
	}
	return svc.store.AdvanceLeadReport(lead, maxID)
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
