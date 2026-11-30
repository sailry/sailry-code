package assistantnode

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

var _ native.PackageSourceProvider = module{}

const sourcePackageAction = "work.sources"
const sourceOwnerCommandAction = string(protocol.PluginActionWorkSourcesOwnerCommand)

func decodeSourceInput(raw json.RawMessage, out any) error {
	if len(raw) > 16384 {
		return invalidCall("source payload is too large")
	}
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		return invalidCall("invalid source payload")
	}
	return nil
}

// CallPackageSource is invoked only by the package-runtime bridge. The bridge verifies the
// enabled package and its work.sources grant. The owner and project (if scoped) come from
// that authorized invocation, outside plugin-controlled JSON.
func (module) CallPackageSource(ctx context.Context, host native.Host, pkg string, project protocol.ProjectID, op string, raw json.RawMessage) (json.RawMessage, error) {
	if host == nil || pkg == "" {
		return nil, permissionDenied("plugin invocation required")
	}
	user, err := host.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	if !user.Local {
		return nil, permissionDenied("Work sources require the local owner's plugin invocation")
	}
	if project != (protocol.ProjectID{}) {
		if err := host.CheckProjectAccess(ctx, project, op != "bindings"); err != nil {
			return nil, err
		}
	}
	svc, ok := boardServiceFor(host)
	if !ok || svc.store == nil {
		return nil, invalidCall("Work service is unavailable")
	}
	if op == "bindings" {
		if err := decodeSourceInput(raw, &struct{}{}); err != nil {
			return nil, err
		}
		all, err := svc.store.ListProjectSources(project)
		if err != nil {
			return nil, err
		}
		type binding struct {
			SourceID           string            `json:"source_id"`
			Target             string            `json:"target"`
			Project            string            `json:"project,omitempty"`
			TargetRecipient    string            `json:"target_recipient,omitempty"`
			AllowOwnerCommands bool              `json:"allow_owner_commands,omitempty"`
			OwnerExternalID    string            `json:"owner_external_id,omitempty"`
			Config             map[string]string `json:"config,omitempty"`
		}
		bindings := []binding{}
		for _, s := range all {
			if s.Kind == assistant.SourceKindPlugin && s.PackageID == pkg && s.Enabled {
				projStr := ""
				if s.Project != (protocol.ProjectID{}) {
					projStr = s.Project.String()
				}
				bindings = append(bindings, binding{
					SourceID:           s.ID,
					Target:             s.Target,
					Project:            projStr,
					TargetRecipient:    s.TargetRecipient,
					AllowOwnerCommands: s.AllowOwnerCommands,
					OwnerExternalID:    s.OwnerExternalID,
					Config:             s.Config,
				})
			}
		}
		return json.Marshal(map[string]any{"bindings": bindings})
	}
	var locator struct {
		SourceID string `json:"source_id"`
	}
	if len(raw) > 16384 || json.Unmarshal(raw, &locator) != nil || locator.SourceID == "" {
		return nil, invalidCall("source ID is required")
	}
	var (
		src   assistant.ProjectSource
		found bool
	)
	if project != (protocol.ProjectID{}) {
		src, found, err = svc.store.ReadProjectSource(project, locator.SourceID)
	} else {
		src, found, err = svc.store.ReadSourceByID(locator.SourceID)
	}
	if err != nil {
		return nil, err
	}
	if !found || !src.Enabled || src.Kind != assistant.SourceKindPlugin || src.PackageID != pkg {
		return nil, permissionDenied("project source unavailable to this plugin")
	}
	if src.Project != (protocol.ProjectID{}) {
		if err := host.CheckProjectAccess(ctx, src.Project, true); err != nil {
			return nil, err
		}
	}
	switch op {
	case "report":
		var in assistant.SourceReport
		if err := decodeSourceInput(raw, &in); err != nil {
			return nil, err
		}
		r, err := svc.store.IngestSourceReport(host.LocalNodeID(), src, in, false, nowOrWall(host).UnixMilli())
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return json.Marshal(map[string]any{"triage_id": r.Triage, "inbox_id": r.Inbox})

	case "report_owner_message":
		allowedPkgs, err := host.EnabledPackageNamesForAction(ctx, sourceOwnerCommandAction)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(allowedPkgs, pkg) {
			return nil, permissionDenied("plugin does not hold work.sources.owner_command action")
		}
		if !src.AllowOwnerCommands || strings.TrimSpace(src.OwnerExternalID) == "" {
			return nil, permissionDenied("owner commands are not enabled for this source binding")
		}
		var in struct {
			SourceID     string `json:"source_id"`
			EventID      string `json:"event_id"`
			ExternalID   string `json:"external_id"`
			SenderID     string `json:"sender_id"`
			MentionedBot bool   `json:"mentioned_bot,omitempty"`
			Direct       bool   `json:"direct,omitempty"`
			Text         string `json:"text"`
		}
		if err := decodeSourceInput(raw, &in); err != nil {
			return nil, err
		}
		body := strings.TrimSpace(in.Text)
		if body == "" {
			return nil, invalidCall("owner message text is required")
		}
		if strings.TrimSpace(in.SenderID) != src.OwnerExternalID {
			return nil, permissionDenied("sender does not match the configured owner identity")
		}
		if !in.MentionedBot && !in.Direct {
			return nil, permissionDenied("owner message must mention the Bot or be a direct message")
		}
		now := nowOrWall(host)
		title := compactLine(body, 120)
		receipt, err := svc.store.IngestSourceReport(host.LocalNodeID(), src, assistant.SourceReport{
			SourceID:   src.ID,
			EventID:    in.EventID,
			ExternalID: in.ExternalID,
			Title:      title,
			Body:       body,
		}, true, now.UnixMilli())
		if err != nil {
			return nil, mapStoreErr(err)
		}
		if receipt.Turn != (protocol.TurnID{}) {
			return json.Marshal(map[string]any{
				"turn":             receipt.Turn.String(),
				"target_recipient": src.TargetRecipient,
			})
		}
		if now.Sub(time.UnixMilli(receipt.FirstSeenAt)) >= 7*24*time.Hour {
			return nil, invalidCall("owner message replay window expired")
		}
		input := protocol.DefaultConversationInput()
		input.Text = body
		if src.Project != (protocol.ProjectID{}) {
			projects, err := authorizedProjects(ctx, host)
			if err != nil {
				return nil, err
			}
			label, ok := projects[src.Project]
			if !ok {
				return nil, permissionDenied("channel project is unavailable")
			}
			projID := src.Project
			input.References = []protocol.ConversationReference{{
				Label:  label,
				Target: protocol.ConversationReferenceTarget{Kind: "project_ref", Data: &projID},
			}}
		}
		idemKey := fmt.Sprintf("assistant:channel:%x", sha256.Sum256([]byte(src.Binding+"\x00"+in.EventID)))
		sessionID, turnID, err := queueChannelOwnerInput(ctx, host, svc, src, input, pkg, idemKey)
		if err != nil {
			return nil, err
		}
		if err := svc.store.RecordSourceTurn(src, in.EventID, turnID); err != nil {
			return nil, mapStoreErr(err)
		}
		return json.Marshal(map[string]any{
			"turn":             turnID.String(),
			"session":          sessionID.String(),
			"target_recipient": src.TargetRecipient,
		})

	case "claim":
		var in struct {
			SourceID string `json:"source_id"`
			Claim    string `json:"claim_id"`
		}
		if err := decodeSourceInput(raw, &in); err != nil {
			return nil, err
		}
		e, send, err := svc.store.ClaimSourceEffect(src, in.Claim)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		if e != nil {
			e.Sequence = 0
			e.Binding = ""
			e.Claim = ""
		}
		return json.Marshal(map[string]any{"delivery": e, "can_send": send})

	case "ack":
		var in struct {
			SourceID string `json:"source_id"`
			Claim    string `json:"claim_id"`
			Delivery string `json:"delivery_id"`
			Outcome  string `json:"outcome"`
			Receipt  string `json:"receipt,omitempty"`
		}
		if err := decodeSourceInput(raw, &in); err != nil {
			return nil, err
		}
		e, err := svc.store.AckSourceEffect(src, in.Claim, in.Delivery, in.Outcome, in.Receipt)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		return json.Marshal(map[string]string{"id": e.ID, "outcome": e.State})

	default:
		return nil, invalidCall("unknown Work source operation")
	}
}

func queueChannelOwnerInput(
	ctx context.Context,
	host native.Host,
	svc *BoardService,
	src assistant.ProjectSource,
	input protocol.ConversationInput,
	pkg string,
	idempotencyKey string,
) (protocol.SessionID, protocol.TurnID, error) {
	recipient := strings.TrimSpace(src.TargetRecipient)
	origin := externalChannelOrigin(pkg)

	if idText, isRole := strings.CutPrefix(recipient, "role:"); isRole {
		var roleID protocol.RoleID
		if err := roleID.UnmarshalText([]byte(idText)); err != nil {
			return protocol.SessionID{}, protocol.TurnID{}, invalidCall("invalid target Bot ID")
		}
		roles, err := host.ListRoles(ctx)
		if err != nil {
			return protocol.SessionID{}, protocol.TurnID{}, err
		}
		var role *protocol.RoleProfile
		for i := range roles {
			if roles[i].ID == roleID {
				role = &roles[i]
				break
			}
		}
		if role == nil {
			return protocol.SessionID{}, protocol.TurnID{}, permissionDenied("target Bot was removed")
		}
		sessionID, err := host.LatestDirectorySession(ctx, "sailry-code", assistant.BotDeskAssociation, roleID.String())
		if err != nil {
			return protocol.SessionID{}, protocol.TurnID{}, err
		}
		if sessionID == (protocol.SessionID{}) {
			start := protocol.DefaultConversationStart()
			start.Project = nil
			start.Title = strings.TrimSpace(role.Name)
			if start.Title == "" {
				start.Title = "Bot"
			}
			start.Execution = protocol.ConversationExecutionTeam
			start.Role = &protocol.RoleReference{ID: role.ID, Revision: role.Revision}
			start.Association = &protocol.ConversationAssociation{
				Namespace: "sailry-code",
				Kind:      assistant.BotDeskAssociation,
				ID:        role.ID.String(),
			}
			var startErr error
			sessionID, startErr = host.StartModuleSession(ctx, native.ModuleSessionStart{
				Start:          start,
				IdempotencyKey: "channel-desk:" + recipient,
			})
			if startErr != nil {
				return protocol.SessionID{}, protocol.TurnID{}, startErr
			}
		}
		turn, err := host.QueueModuleTurn(ctx, native.ModuleTurn{
			Session:        sessionID,
			Message:        input,
			Origin:         origin,
			IdempotencyKey: idempotencyKey,
			AutoStart:      true,
		})
		return sessionID, turn, err
	}

	if idText, isTeam := strings.CutPrefix(recipient, "team:"); isTeam {
		var teamID protocol.TeamID
		if err := teamID.UnmarshalText([]byte(idText)); err != nil {
			return protocol.SessionID{}, protocol.TurnID{}, invalidCall("invalid target group ID")
		}
		teams, err := host.ListTeams(ctx)
		if err != nil {
			return protocol.SessionID{}, protocol.TurnID{}, err
		}
		var team *protocol.TeamProfile
		for i := range teams {
			if teams[i].ID == teamID {
				team = &teams[i]
				break
			}
		}
		if team == nil {
			return protocol.SessionID{}, protocol.TurnID{}, permissionDenied("target group was removed")
		}
		sessionID, err := host.LatestDirectorySession(ctx, "sailry-code", assistant.SquadDeskAssociation, teamID.String())
		if err != nil {
			return protocol.SessionID{}, protocol.TurnID{}, err
		}
		if sessionID == (protocol.SessionID{}) {
			rev := team.Revision
			start := protocol.DefaultConversationStart()
			start.Project = nil
			start.Title = strings.TrimSpace(team.Name)
			if start.Title == "" {
				start.Title = "Group"
			}
			start.Execution = protocol.ConversationExecutionTeam
			start.Team = &protocol.TeamSelection{ID: team.ID, Revision: &rev}
			start.Association = &protocol.ConversationAssociation{
				Namespace: "sailry-code",
				Kind:      assistant.SquadDeskAssociation,
				ID:        team.ID.String(),
			}
			var startErr error
			sessionID, startErr = host.StartModuleSession(ctx, native.ModuleSessionStart{
				Start:          start,
				IdempotencyKey: "channel-desk:" + recipient,
			})
			if startErr != nil {
				return protocol.SessionID{}, protocol.TurnID{}, startErr
			}
		}
		turn, err := host.QueueModuleTurn(ctx, native.ModuleTurn{
			Session:        sessionID,
			Message:        input,
			Origin:         origin,
			IdempotencyKey: idempotencyKey,
			AutoStart:      true,
		})
		return sessionID, turn, err
	}

	cfg, err := svc.store.ReadOwnerDigestConfig()
	if err != nil {
		return protocol.SessionID{}, protocol.TurnID{}, err
	}
	sailryCfg := cfg
	sailryCfg.Bot = ""
	return queueSailryInput(ctx, host, svc, sailryCfg, input, origin, idempotencyKey)
}
