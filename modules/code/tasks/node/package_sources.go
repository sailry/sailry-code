package tasksnode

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
	"unicode"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

var _ native.PackageSourceProvider = module{}

const sourcePackageAction = "work.sources"
const sourceOwnerCommandAction = string(protocol.PluginActionWorkSourcesOwnerCommand)

type pluginSourceBinding struct {
	Purpose            string                     `json:"purpose"`
	SourceID           string                     `json:"source_id"`
	Target             string                     `json:"target"`
	Project            string                     `json:"project,omitempty"`
	TargetRecipient    string                     `json:"target_recipient,omitempty"`
	AllowOwnerCommands bool                       `json:"allow_owner_commands,omitempty"`
	OwnerExternalID    string                     `json:"owner_external_id,omitempty"`
	ExternalMembers    []assistant.ExternalMember `json:"external_members,omitempty"`
	Config             map[string]string          `json:"config,omitempty"`
}

func pluginBinding(s assistant.ProjectSource) pluginSourceBinding {
	b := pluginSourceBinding{
		SourceID: s.ID, Target: s.Target, TargetRecipient: s.TargetRecipient,
		AllowOwnerCommands: s.AllowOwnerCommands, OwnerExternalID: s.OwnerExternalID,
		ExternalMembers: s.ExternalMembers, Config: s.Config,
	}
	b.Purpose = "channel"
	if s.TaskSource() {
		b.Purpose = "task"
	}
	if s.Project != (protocol.ProjectID{}) {
		b.Project = s.Project.String()
	}
	return b
}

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
		bindings := []pluginSourceBinding{}
		for _, s := range all {
			if s.Kind == assistant.SourceKindPlugin && s.PackageID == pkg && s.Enabled {
				if project == (protocol.ProjectID{}) && s.Project != (protocol.ProjectID{}) {
					if err := host.CheckProjectAccess(ctx, s.Project, false); err != nil {
						continue
					}
				}
				bindings = append(bindings, pluginBinding(s))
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
		r, fresh, err := svc.store.ReceiveSourceReport(host.LocalNodeID(), src, in, false, nowOrWall(host).UnixMilli())
		if err != nil {
			return nil, mapStoreErr(err)
		}
		if fresh {
			svc.routeFeedback(ctx, host, src, r.Triage)
		}
		return json.Marshal(map[string]any{"triage_id": r.Triage, "inbox_id": r.Inbox})

	case "report_owner_message":
		var in channelMessageInput
		if err := decodeSourceInput(raw, &in); err != nil {
			return nil, err
		}
		return receiveChannelMessage(ctx, host, svc, src, pkg, in)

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

type channelMessageInput struct {
	SourceID       string `json:"source_id"`
	EventID        string `json:"event_id"`
	ExternalID     string `json:"external_id"`
	SenderID       string `json:"sender_id"`
	SenderName     string `json:"sender_name,omitempty"`
	OpaqueSenderID bool   `json:"-"`
	SenderAvatar   string `json:"sender_avatar,omitempty"`
	ChannelName    string `json:"channel_name,omitempty"`
	Target         string `json:"target,omitempty"`
	ThreadID       string `json:"thread_id,omitempty"`
	ReplyTo        string `json:"reply_to,omitempty"`
	MentionedBot   bool   `json:"mentioned_bot,omitempty"`
	Direct         bool   `json:"direct,omitempty"`
	Text           string `json:"text"`
}

func receiveChannelMessage(ctx context.Context, host native.Host, svc *BoardService, src assistant.ProjectSource, pkg string, in channelMessageInput) (json.RawMessage, error) {
	body := strings.TrimSpace(in.Text)
	if body == "" {
		return nil, invalidCall("owner message text is required")
	}
	openGroupChannel := src.Kind == assistant.SourceKindChannel && strings.HasPrefix(src.TargetRecipient, "team:") && src.OwnerExternalID == "" && len(src.ExternalMembers) == 0
	member, known := src.ExternalMemberByID(in.SenderID)
	if !known {
		if openGroupChannel && (in.MentionedBot || in.Direct) {
			member = assistant.ExternalMember{ExternalID: in.SenderID, Role: assistant.ExternalMemberMember}
		} else {
			return nil, permissionDenied("sender is not authorized for this binding")
		}
	}
	if member.Role == assistant.ExternalMemberOwner {
		if !src.AllowOwnerCommands || (!in.MentionedBot && !in.Direct) {
			return nil, permissionDenied("owner commands require an enabled binding and a mention or direct message")
		}
		if src.Kind == assistant.SourceKindPlugin {
			allowedPkgs, err := host.EnabledPackageNamesForAction(ctx, sourceOwnerCommandAction)
			if err != nil {
				return nil, err
			}
			if !slices.Contains(allowedPkgs, pkg) {
				return nil, permissionDenied("plugin does not hold work.sources.owner_command action")
			}
		}
	} else if !strings.HasPrefix(src.TargetRecipient, "team:") {
		return nil, permissionDenied("external member messages require a group")
	}
	owner := src.AllowOwnerCommands && known && member.Role == assistant.ExternalMemberOwner
	if len(in.SenderName) > 128 || len(in.ChannelName) > 64 || strings.ContainsFunc(in.SenderName+in.ChannelName, unicode.IsControl) || !assistant.ValidSenderAvatar(in.SenderAvatar) ||
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(in.SenderID)), "system:") {
		return nil, invalidCall("invalid external sender information")
	}
	sender := protocol.ConversationExternalSender{ExternalID: in.SenderID, Name: strings.TrimSpace(in.SenderName), Channel: strings.TrimSpace(in.ChannelName), AvatarURL: in.SenderAvatar}
	if sender.Name == "" {
		sender.Name = member.Name
	}
	if sender.Name == "" && !in.OpaqueSenderID {
		sender.Name = in.SenderID
	}
	if sender.AvatarURL == "" {
		sender.AvatarURL = member.AvatarURL
	}
	if sender.Channel == "" {
		sender.Channel = pkg
		if catalog, ok := host.(native.WorkSourcePluginHost); ok {
			plugins, err := catalog.EnabledWorkSourcePlugins(ctx)
			if err != nil {
				return nil, err
			}
			for _, p := range plugins {
				if p.Package == pkg && p.Declaration != nil && p.Declaration.Label.Label != "" {
					sender.Channel = assistant.TruncateUTF8Bytes(p.Declaration.Label.Label, 128)
					break
				}
			}
		}
	}
	if err := sender.Validate(); err != nil {
		return nil, invalidCall(err.Error())
	}
	svc.channelAdmission.Lock()
	defer svc.channelAdmission.Unlock()
	now := nowOrWall(host)
	title := assistant.TruncateUTF8Bytes(compactLine(body, 120), 256)
	receipt, err := svc.store.IngestSourceReport(host.LocalNodeID(), src, assistant.SourceReport{
		Sender:     &sender,
		Role:       member.Role,
		Target:     in.Target,
		ThreadID:   in.ThreadID,
		ReplyTo:    in.ReplyTo,
		SourceID:   src.ID,
		EventID:    in.EventID,
		ExternalID: in.ExternalID,
		Title:      title,
		Body:       body,
	}, owner, now.UnixMilli())
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if receipt.Turn != (protocol.TurnID{}) {
		result := map[string]any{"turn": receipt.Turn.String(), "target_recipient": src.TargetRecipient}
		if receipt.Session != (protocol.SessionID{}) {
			result["session"] = receipt.Session.String()
		}
		return json.Marshal(result)
	}
	idemKey := fmt.Sprintf("assistant:channel:%x", sha256.Sum256([]byte(src.Binding+"\x00"+in.EventID)))
	if !owner && receipt.Posted {
		return json.Marshal(map[string]any{"session": receipt.Session.String(), "target_recipient": src.TargetRecipient, "inbox_id": receipt.Inbox, "triage_id": receipt.Triage})
	}
	if owner && receipt.Posted {
		return json.Marshal(map[string]any{"handled": true, "session": receipt.Session.String(), "target_recipient": src.TargetRecipient})
	}
	sessionID := receipt.Session
	if src.TargetRecipient != "" && sessionID == (protocol.SessionID{}) {
		sessionID, err = channelContactSession(ctx, host, src.TargetRecipient)
		if err != nil {
			return nil, err
		}
		if err = svc.store.RecordChannelSession(src, in.EventID, sessionID, false); err != nil {
			return nil, mapStoreErr(err)
		}
	}
	if !owner {
		post := native.TaskDeliveryPost{Session: sessionID, DedupKey: idemKey, Text: body, ExternalSender: &sender}
		if _, hasBot := native.ServiceFor(host, bot.ModuleID); hasBot {
			_, err = bot.PostExternalMessage(ctx, host, post)
		} else {
			_, err = host.PostTaskDelivery(ctx, post)
		}
		if err != nil {
			return nil, err
		}
		if err = svc.store.RecordChannelSession(src, in.EventID, sessionID, true); err != nil {
			return nil, mapStoreErr(err)
		}
		return json.Marshal(map[string]any{"session": sessionID.String(), "target_recipient": src.TargetRecipient, "inbox_id": receipt.Inbox, "triage_id": receipt.Triage})
	}
	if now.Sub(time.UnixMilli(receipt.FirstSeenAt)) >= 7*24*time.Hour {
		return nil, invalidCall("owner message replay window expired")
	}
	if owner && src.AllowOwnerCommands && known && member.Role == assistant.ExternalMemberOwner {
		if handled, replyText, mutatedBoard, cmdErr := handleOwnerIMCommand(ctx, host, svc, src, sessionID, body); cmdErr != nil {
			return nil, cmdErr
		} else if handled {
			replyTo := in.ReplyTo
			if replyTo == "" {
				replyTo = in.ExternalID
			}
			if eff, queued, qerr := svc.store.QueueChannelEffect(src, in.Target, in.ThreadID, replyTo, in.EventID, "turn_reply", "Action", replyText); qerr == nil && queued {
				_ = emitPluginWorkDelivery(ctx, host, src.PackageID, src.ID, eff.Event, eff.ExternalID)
			}
			if err = svc.store.RecordChannelSession(src, in.EventID, sessionID, true); err != nil {
				return nil, mapStoreErr(err)
			}
			if mutatedBoard {
				if pub, ok := host.(native.ProjectTaskWorkPublisher); ok {
					_ = pub.NotifyProjectTaskWorkChanged(ctx)
				}
			}
			return json.Marshal(map[string]any{
				"handled":          true,
				"session":          sessionID.String(),
				"target_recipient": src.TargetRecipient,
			})
		}
	}
	input := protocol.DefaultConversationInput()
	input.Text = body
	input.ExternalSender = &sender
	input.ThreadID, input.ReplyTo = in.ThreadID, in.ReplyTo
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

	sessionID, turnID, err := queueChannelOwnerInput(ctx, host, svc, sessionID, input, pkg, idemKey)
	if err != nil {
		return nil, err
	}
	if err := svc.store.RecordSourceTurn(src, in.EventID, turnID, sessionID); err != nil {
		return nil, mapStoreErr(err)
	}
	return json.Marshal(map[string]any{
		"turn":             turnID.String(),
		"session":          sessionID.String(),
		"target_recipient": src.TargetRecipient,
	})

}

func queueChannelOwnerInput(
	ctx context.Context,
	host native.Host,
	svc *BoardService,
	session protocol.SessionID,
	input protocol.ConversationInput,
	pkg string,
	idempotencyKey string,
) (protocol.SessionID, protocol.TurnID, error) {
	origin := externalChannelOrigin(pkg)

	if session != (protocol.SessionID{}) {
		req := native.ModuleTurn{Session: session, Message: input, Origin: origin, IdempotencyKey: idempotencyKey, AutoStart: true}
		turn, err := queueContactTurn(ctx, host, req)
		return session, turn, err
	}
	return queueSailryInput(ctx, host, svc, input, origin, idempotencyKey)
}

// Only the directory's registered module may enqueue a contact turn.
func queueContactTurn(ctx context.Context, host native.Host, req native.ModuleTurn) (protocol.TurnID, error) {
	if _, hasBot := native.ServiceFor(host, bot.ModuleID); hasBot {
		return bot.QueueContactTurn(ctx, host, req)
	}
	return host.QueueModuleTurn(ctx, req)
}

func channelContactSession(ctx context.Context, host native.Host, recipient string) (protocol.SessionID, error) {
	if _, hasBot := native.ServiceFor(host, bot.ModuleID); hasBot {
		return bot.EnsureContactSession(ctx, host, recipient)
	}
	if idText, isRole := strings.CutPrefix(recipient, "role:"); isRole {
		var roleID protocol.RoleID
		if err := roleID.UnmarshalText([]byte(idText)); err != nil {
			return protocol.SessionID{}, invalidCall("invalid target Bot ID")
		}
		roles, err := host.ListRoles(ctx)
		if err != nil {
			return protocol.SessionID{}, err
		}
		var role *protocol.RoleProfile
		for i := range roles {
			if roles[i].ID == roleID {
				role = &roles[i]
				break
			}
		}
		if role == nil {
			return protocol.SessionID{}, permissionDenied("target Bot was removed")
		}
		sessionID, err := bot.DefaultDirectorySession(ctx, host, "sailry-code", assistant.BotDeskAssociation, roleID.String())
		if err != nil {
			return protocol.SessionID{}, err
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
				return protocol.SessionID{}, startErr
			}
		}
		return sessionID, nil
	}

	if idText, isTeam := strings.CutPrefix(recipient, "team:"); isTeam {
		var teamID protocol.TeamID
		if err := teamID.UnmarshalText([]byte(idText)); err != nil {
			return protocol.SessionID{}, invalidCall("invalid target group ID")
		}
		teams, err := host.ListTeams(ctx)
		if err != nil {
			return protocol.SessionID{}, err
		}
		var team *protocol.TeamProfile
		for i := range teams {
			if teams[i].ID == teamID {
				team = &teams[i]
				break
			}
		}
		if team == nil {
			return protocol.SessionID{}, permissionDenied("target group was removed")
		}
		sessionID, err := bot.DefaultDirectorySession(ctx, host, "sailry-code", assistant.SquadDeskAssociation, teamID.String())
		if err != nil {
			return protocol.SessionID{}, err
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
				return protocol.SessionID{}, startErr
			}
		}
		return sessionID, nil
	}

	return protocol.SessionID{}, invalidCall("invalid channel recipient")
}
