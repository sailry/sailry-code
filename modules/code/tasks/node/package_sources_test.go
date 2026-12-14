package tasksnode

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/kernel"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

type pluginChannelTestHost struct {
	*workHost
	roles         []protocol.RoleProfile
	teams         []protocol.TeamProfile
	actionPkgs    map[string][]string
	started       []native.ModuleSessionStart
	turns         []native.ModuleTurn
	latestSession map[string]protocol.SessionID
	notified      []string
	events        *native.EventBus
	wsStatuses    []native.PluginWebSocketStatus
	wsPlugins     []native.WorkSourcePlugin
	reconciled    []native.PluginWebSocketSpec
	posts         []native.TaskDeliveryPost
}

func newPluginChannelTestHost(t *testing.T, projects map[protocol.ProjectID]string) (*pluginChannelTestHost, *BoardService, *assistant.Store) {
	t.Helper()
	base, svc, store := newWorkHost(t, projects)
	base.user = protocol.User{ID: protocol.UserID{1}, Local: true, State: "active"}
	h := &pluginChannelTestHost{
		workHost:      base,
		actionPkgs:    map[string][]string{},
		latestSession: map[string]protocol.SessionID{},
		events:        native.NewEventBus(),
	}
	svc.host = h
	return h, svc, store
}

func (h *pluginChannelTestHost) PostTaskDelivery(_ context.Context, post native.TaskDeliveryPost) (bool, error) {
	h.posts = append(h.posts, post)
	return true, nil
}

func (h *pluginChannelTestHost) ListRoles(context.Context) ([]protocol.RoleProfile, error) {
	return slices.Clone(h.roles), nil
}

func (h *pluginChannelTestHost) ListTeams(context.Context) ([]protocol.TeamProfile, error) {
	return slices.Clone(h.teams), nil
}

func (h *pluginChannelTestHost) EnabledPackageNamesForAction(_ context.Context, action string) ([]string, error) {
	return slices.Clone(h.actionPkgs[action]), nil
}

func (h *pluginChannelTestHost) LatestDirectorySession(_ context.Context, namespace, kind, id string) (protocol.SessionID, error) {
	return h.latestSession[namespace+":"+kind+":"+id], nil
}

func (h *pluginChannelTestHost) StartModuleSession(_ context.Context, req native.ModuleSessionStart) (protocol.SessionID, error) {
	h.started = append(h.started, req)
	sid := protocol.SessionID{byte(10 + len(h.started))}
	if req.Start.Association != nil {
		key := req.Start.Association.Namespace + ":" + req.Start.Association.Kind + ":" + req.Start.Association.ID
		h.latestSession[key] = sid
	}
	return sid, nil
}

func (h *pluginChannelTestHost) QueueModuleTurn(_ context.Context, in native.ModuleTurn) (protocol.TurnID, error) {
	h.turns = append(h.turns, in)
	return protocol.TurnID{byte(20 + len(h.turns))}, nil
}

func (h *pluginChannelTestHost) EnabledWorkSourcePlugins(context.Context) ([]native.WorkSourcePlugin, error) {
	return slices.Clone(h.wsPlugins), nil
}

func (h *pluginChannelTestHost) ReconcilePluginWebSockets(_ context.Context, specs []native.PluginWebSocketSpec) error {
	h.reconciled = slices.Clone(specs)
	return nil
}

func (h *pluginChannelTestHost) PluginWebSocketStatuses() []native.PluginWebSocketStatus {
	return slices.Clone(h.wsStatuses)
}

func (h *pluginChannelTestHost) NotifyPluginWorkSourceDelivery(_ context.Context, pkg, sourceID string) error {
	h.notified = append(h.notified, pkg+":"+sourceID)
	return nil
}

func (h *pluginChannelTestHost) Events() *native.EventBus {
	return h.events
}

func TestLegacyPluginChannelOwnerMessageRoutesToBotAndReplies(t *testing.T) {
	host, svc, _ := newPluginChannelTestHost(t, nil)
	roleID := protocol.RoleID{7}
	host.roles = []protocol.RoleProfile{{ID: roleID, Name: "Maya Chen", Revision: 2}}
	host.actionPkgs[sourcePackageAction] = []string{"wecom-bot"}
	host.actionPkgs[sourceOwnerCommandAction] = []string{"wecom-bot"}

	// Old bot channels still receive their replies. New bindings belong to groups.
	savePayload, _ := json.Marshal(map[string]any{
		"kind":                 assistant.SourceKindPlugin,
		"package_id":           "wecom-bot",
		"target":               "chat_ops_1",
		"target_recipient":     "role:" + roleID.String(),
		"allow_owner_commands": true,
		"owner_external_id":    "u_owner_1",
		"config":               map[string]string{"corp_id": "ww123"},
		"enabled":              true,
	})
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	_, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{
		Scope:  protocol.NativeModuleScopeProfile,
		Action: "source_save",
		Input:  savePayload,
	})
	if err == nil {
		t.Fatal("created a new bot channel")
	}
	var legacy assistant.ProjectSource
	if err := json.Unmarshal(savePayload, &legacy); err != nil {
		t.Fatal(err)
	}
	saved, err := svc.store.SaveProjectSource(legacy, 0)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Project != (protocol.ProjectID{}) || saved.TargetRecipient != "role:"+roleID.String() || !saved.AllowOwnerCommands || saved.OwnerExternalID != "u_owner_1" {
		t.Fatalf("unexpected saved source: %+v", saved)
	}

	// 2. Verify source_contact_list returns the bound channel for this Bot.
	listPayload, _ := json.Marshal(map[string]any{"recipient": "role:" + roleID.String()})
	rawList, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{
		Scope:  protocol.NativeModuleScopeProfile,
		Action: "source_contact_list",
		Input:  listPayload,
	})
	if err != nil {
		t.Fatalf("source_contact_list failed: %v", err)
	}
	var listRes struct {
		Sources []assistant.ProjectSource `json:"sources"`
	}
	if err := json.Unmarshal(rawList, &listRes); err != nil || len(listRes.Sources) != 1 || listRes.Sources[0].ID != saved.ID {
		t.Fatalf("unexpected source_contact_list: %+v err=%v", listRes, err)
	}

	// 3. Plugin queries bindings with zero project and receives contact-bound source.
	mod := module{}
	rawBindings, err := mod.CallPackageSource(context.Background(), host, "wecom-bot", protocol.ProjectID{}, "bindings", nil)
	if err != nil {
		t.Fatalf("bindings failed: %v", err)
	}
	var bindingsRes struct {
		Bindings []struct {
			SourceID           string            `json:"source_id"`
			TargetRecipient    string            `json:"target_recipient"`
			AllowOwnerCommands bool              `json:"allow_owner_commands"`
			OwnerExternalID    string            `json:"owner_external_id"`
			Config             map[string]string `json:"config"`
		} `json:"bindings"`
	}
	if err := json.Unmarshal(rawBindings, &bindingsRes); err != nil || len(bindingsRes.Bindings) != 1 {
		t.Fatalf("unexpected bindings: %s err=%v", rawBindings, err)
	}
	if bindingsRes.Bindings[0].Config["corp_id"] != "ww123" || bindingsRes.Bindings[0].TargetRecipient != "role:"+roleID.String() {
		t.Fatalf("unexpected binding fields: %+v", bindingsRes.Bindings[0])
	}

	// 4. Plugin reports an owner @Bot message -> routes to Bot's bot_desk session.
	msgPayload, _ := json.Marshal(map[string]any{
		"source_id":     saved.ID,
		"event_id":      "evt-1",
		"external_id":   "msg-1",
		"sender_id":     "u_owner_1",
		"text":          "check deploy status",
		"mentioned_bot": true,
	})
	rawReport, err := mod.CallPackageSource(context.Background(), host, "wecom-bot", protocol.ProjectID{}, "report_owner_message", msgPayload)
	if err != nil {
		t.Fatalf("report_owner_message failed: %v", err)
	}
	var reportRes struct {
		Duplicate bool               `json:"duplicate"`
		SessionID protocol.SessionID `json:"session"`
		TurnID    protocol.TurnID    `json:"turn"`
	}
	if err := json.Unmarshal(rawReport, &reportRes); err != nil {
		t.Fatal(err)
	}
	if reportRes.Duplicate || reportRes.SessionID == (protocol.SessionID{}) || reportRes.TurnID == (protocol.TurnID{}) {
		t.Fatalf("unexpected report result: %+v", reportRes)
	}
	if len(host.started) != 1 || host.started[0].Start.Association == nil || host.started[0].Start.Association.Kind != assistant.BotDeskAssociation {
		t.Fatalf("expected bot_desk session start, got %+v", host.started)
	}
	if len(host.turns) != 1 || host.turns[0].Origin.Label != externalChannelOrigin("wecom-bot").Label || !host.turns[0].AutoStart {
		t.Fatalf("unexpected queued turn: %+v", host.turns)
	}

	// Replay with same external_id is deduplicated.
	rawDup, err := mod.CallPackageSource(context.Background(), host, "wecom-bot", protocol.ProjectID{}, "report_owner_message", msgPayload)
	if err != nil {
		t.Fatalf("duplicate report_owner_message failed: %v", err)
	}
	var dupRes struct {
		TurnID protocol.TurnID `json:"turn"`
	}
	if err := json.Unmarshal(rawDup, &dupRes); err != nil || dupRes.TurnID != reportRes.TurnID || len(host.turns) != 1 {
		t.Fatalf("expected duplicate suppression, got %s turns=%d", rawDup, len(host.turns))
	}

	// 5. Subscribe to EventBus for work.delivery.queued and complete the turn.
	var busEvents []native.WorkDeliveryEvent
	kit, err := kernel.Start(t.Context(), kernel.Module{ID: "delivery-test", Register: func(s *kernel.Scope) error {
		return kernel.On(s, native.EventWorkDeliveryQueued, func(_ context.Context, ev native.WorkDeliveryEvent) error {
			busEvents = append(busEvents, ev)
			return nil
		})
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := kit.Close(); err != nil {
			t.Error(err)
		}
	})
	host.events = kit.Events()
	mod.OnTurnCompleted(context.Background(), host, native.TurnCompletionEvent{
		Session:   reportRes.SessionID,
		Turn:      reportRes.TurnID,
		Status:    protocol.ConversationStatusCompleted,
		ReplyText: "Done! Build passed.",
	})
	if len(busEvents) != 1 || busEvents[0].Package != "wecom-bot" || busEvents[0].SourceID != saved.ID || busEvents[0].Event != "turn_reply" || busEvents[0].ExternalID != "msg-1" {
		t.Fatalf("expected EventWorkDeliveryQueued on bus, got %+v", busEvents)
	}

	// 6. Plugin claims the queued turn_reply effect and acks it.
	claimID := protocol.NewRequestID().String()
	claimPayload, _ := json.Marshal(map[string]any{"source_id": saved.ID, "claim_id": claimID})
	rawClaim, err := mod.CallPackageSource(context.Background(), host, "wecom-bot", protocol.ProjectID{}, "claim", claimPayload)
	if err != nil {
		t.Fatalf("claim failed: %v", err)
	}
	var claimRes struct {
		CanSend  bool `json:"can_send"`
		Delivery *struct {
			ID         string `json:"id"`
			Event      string `json:"event"`
			ExternalID string `json:"external_id"`
			Summary    string `json:"summary"`
		} `json:"delivery"`
	}
	if err := json.Unmarshal(rawClaim, &claimRes); err != nil || !claimRes.CanSend || claimRes.Delivery == nil {
		t.Fatalf("expected 1 turn_reply delivery, got %s err=%v", rawClaim, err)
	}
	d := claimRes.Delivery
	if d.Event != "turn_reply" || d.ExternalID != "msg-1" || d.Summary != "Done! Build passed." {
		t.Fatalf("unexpected delivery payload: %+v", d)
	}
	ackPayload, _ := json.Marshal(map[string]any{
		"source_id":   saved.ID,
		"claim_id":    claimID,
		"delivery_id": d.ID,
		"outcome":     "succeeded",
		"receipt":     "reply-msg-1",
	})
	if _, err := mod.CallPackageSource(context.Background(), host, "wecom-bot", protocol.ProjectID{}, "ack", ackPayload); err != nil {
		t.Fatalf("ack failed: %v", err)
	}

	// 7. Delete contact-bound source with Project == 0.
	delPayload, _ := json.Marshal(map[string]any{
		"id":                saved.ID,
		"expected_revision": saved.Revision,
	})
	if _, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{
		Scope:  protocol.NativeModuleScopeProfile,
		Action: "source_delete",
		Input:  delPayload,
	}); err != nil {
		t.Fatalf("source_delete for contact-bound source failed: %v", err)
	}
}

func TestPluginChannelOwnerMessageRoutesToGroup(t *testing.T) {
	host, _, store := newPluginChannelTestHost(t, nil)
	teamID := protocol.TeamID{9}
	host.teams = []protocol.TeamProfile{{ID: teamID, Name: "Core Squad", Revision: 3}}
	host.actionPkgs[sourcePackageAction] = []string{"feishu-plugin"}
	host.actionPkgs[sourceOwnerCommandAction] = []string{"feishu-plugin"}

	saved, err := store.SaveProjectSource(assistant.ProjectSource{
		Kind:               assistant.SourceKindPlugin,
		PackageID:          "feishu-plugin",
		Target:             "oc_group_9",
		TargetRecipient:    "team:" + teamID.String(),
		AllowOwnerCommands: true,
		OwnerExternalID:    "ou_owner_9",
		Enabled:            true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}

	mod := module{}
	msgPayload, _ := json.Marshal(map[string]any{
		"source_id":   saved.ID,
		"event_id":    "evt-group-1",
		"external_id": "msg-group-1",
		"sender_id":   "ou_owner_9",
		"text":        "sync release checklist",
		"direct":      true,
	})
	if _, err := mod.CallPackageSource(context.Background(), host, "feishu-plugin", protocol.ProjectID{}, "report_owner_message", msgPayload); err != nil {
		t.Fatalf("group report_owner_message failed: %v", err)
	}
	if len(host.started) != 1 || host.started[0].Start.Association == nil || host.started[0].Start.Association.Kind != assistant.SquadDeskAssociation {
		t.Fatalf("expected squad_desk session start, got %+v", host.started)
	}
	if len(host.turns) != 1 || host.turns[0].Message.Text != "sync release checklist" {
		t.Fatalf("unexpected group turn: %+v", host.turns)
	}
}

func TestPluginChannelOwnerMessageSecurityGuards(t *testing.T) {
	host, _, store := newPluginChannelTestHost(t, nil)
	roleID := protocol.RoleID{3}
	host.roles = []protocol.RoleProfile{{ID: roleID, Name: "SecBot", Revision: 1}}
	host.actionPkgs[sourcePackageAction] = []string{"wecom-bot"}

	saved, err := store.SaveProjectSource(assistant.ProjectSource{
		Kind:               assistant.SourceKindPlugin,
		PackageID:          "wecom-bot",
		Target:             "chat_sec",
		TargetRecipient:    "role:" + roleID.String(),
		AllowOwnerCommands: true,
		OwnerExternalID:    "u_owner",
		Enabled:            true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	mod := module{}

	// 1. Missing work.sources.owner_command permission.
	payload, _ := json.Marshal(map[string]any{
		"source_id":     saved.ID,
		"event_id":      "evt-m1",
		"external_id":   "m1",
		"sender_id":     "u_owner",
		"text":          "run",
		"mentioned_bot": true,
	})
	if _, err := mod.CallPackageSource(context.Background(), host, "wecom-bot", protocol.ProjectID{}, "report_owner_message", payload); err == nil {
		t.Fatal("expected rejection without work.sources.owner_command grant")
	}

	// Grant permission now.
	host.actionPkgs[sourceOwnerCommandAction] = []string{"wecom-bot"}

	// 2. Sender mismatch.
	badSender, _ := json.Marshal(map[string]any{
		"source_id":     saved.ID,
		"event_id":      "evt-m2",
		"external_id":   "m2",
		"sender_id":     "u_attacker",
		"text":          "run",
		"mentioned_bot": true,
	})
	if _, err := mod.CallPackageSource(context.Background(), host, "wecom-bot", protocol.ProjectID{}, "report_owner_message", badSender); err == nil {
		t.Fatal("expected rejection on sender mismatch")
	}

	// 3. Neither mentioned_bot nor direct.
	noMention, _ := json.Marshal(map[string]any{
		"source_id":   saved.ID,
		"event_id":    "evt-m3",
		"external_id": "m3",
		"sender_id":   "u_owner",
		"text":        "random chatter",
	})
	if _, err := mod.CallPackageSource(context.Background(), host, "wecom-bot", protocol.ProjectID{}, "report_owner_message", noMention); err == nil {
		t.Fatal("expected rejection when neither mentioned_bot nor direct")
	}

	// 4. AllowOwnerCommands disabled on source.
	saved.AllowOwnerCommands = false
	if _, err := store.SaveProjectSource(saved, saved.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := mod.CallPackageSource(context.Background(), host, "wecom-bot", protocol.ProjectID{}, "report_owner_message", payload); err == nil {
		t.Fatal("expected rejection when AllowOwnerCommands is false")
	}
	if len(host.turns) != 0 {
		t.Fatalf("unauthorized messages queued %d turns", len(host.turns))
	}
}

func TestExternalChannelMembersAndReplyRouting(t *testing.T) {
	host, _, store := newPluginChannelTestHost(t, nil)
	pkg := "channel"
	team := protocol.NewTeamID()
	host.teams = []protocol.TeamProfile{{ID: team, Name: "Team", Revision: 1}}
	host.actionPkgs[sourceOwnerCommandAction] = []string{pkg}
	source, err := store.SaveProjectSource(assistant.ProjectSource{Kind: assistant.SourceKindPlugin, TargetRecipient: "team:" + team.String(), PackageID: pkg, Target: "room", Enabled: true, AllowOwnerCommands: true, ExternalMembers: []assistant.ExternalMember{
		{ExternalID: "member", Name: "Collaborator", Role: assistant.ExternalMemberMember},
		{ExternalID: "watcher", Role: assistant.ExternalMemberObserver},
		{ExternalID: "admin", Role: assistant.ExternalMemberOwner},
	}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	call := func(sender, event string, extra map[string]any) (map[string]any, error) {
		args := map[string]any{"source_id": source.ID, "event_id": event, "external_id": "msg-" + event, "sender_id": sender, "text": "Hello", "direct": true}
		for k, v := range extra {
			args[k] = v
		}
		raw, _ := json.Marshal(args)
		out, err := (module{}).CallPackageSource(t.Context(), host, pkg, protocol.ProjectID{}, "report_owner_message", raw)
		if err != nil {
			return nil, err
		}
		var result map[string]any
		err = json.Unmarshal(out, &result)
		return result, err
	}
	if _, err := call("stranger", "x", nil); err == nil {
		t.Fatal("unknown sender admitted")
	}
	if _, err := call("member", "bad", map[string]any{"sender_avatar": "http://example.com/avatar"}); err == nil {
		t.Fatal("invalid avatar accepted")
	}
	for i := 0; i < 2; i++ {
		out, err := call("member", "a", nil)
		if err != nil || out["turn"] != nil || out["inbox_id"].(float64) == 0 {
			t.Fatalf("member returned %v, %v", out, err)
		}
	}
	if len(host.posts) != 1 || host.posts[0].ExternalSender.Name != "Collaborator" || host.posts[0].ExternalSender.Channel != pkg {
		t.Fatalf("member posts: %+v", host.posts)
	}
	out, err := call("watcher", "b", nil)
	if err != nil || out["inbox_id"] != float64(0) || len(host.posts) != 2 || len(host.turns) != 0 {
		t.Fatalf("observer returned %v, %v", out, err)
	}
	out, err = call("admin", "c", map[string]any{"sender_name": "Owner", "channel_name": "IM", "thread_id": "thread", "reply_to": "original"})
	if err != nil || len(host.turns) != 1 {
		t.Fatalf("no owner turn %v, %v", out, err)
	}
	message := host.turns[0].Message
	if message.ExternalSender.Name != "Owner" || message.ExternalSender.Channel != "IM" || message.ThreadID != "thread" {
		t.Fatal(message)
	}
	var turn protocol.TurnID
	err = turn.UnmarshalText([]byte(out["turn"].(string)))
	if err != nil {
		t.Fatal(err)
	}
	module{}.OnTurnCompleted(t.Context(), host, native.TurnCompletionEvent{Turn: turn, ReplyText: "Done"})
	delivery, canSend, err := store.ClaimSourceEffect(source, "claim")
	if err != nil || !canSend || delivery.ThreadID != "thread" || delivery.ReplyTo != "original" {
		t.Fatalf("reply routing: %+v %v", delivery, err)
	}
}

func TestClientSourceSecretRedactionWeixinQROwnerAndEarlyTurnCompletion(t *testing.T) {
	proj := protocol.ProjectID{0x44, 1}
	host, svc, store := newPluginChannelTestHost(t, map[protocol.ProjectID]string{proj: "Vault"})
	team := protocol.NewTeamID()
	host.teams = []protocol.TeamProfile{{ID: team, Name: "Ops", Revision: 1}}
	teamKey := "team:" + team.String()
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")

	const secretBotToken = "wx_super_secret_bot_token_999"
	const secretAppSecret = "feishu_super_secret_app_secret_888"

	// 1. Save QR-paired WeChat channel via source_save with owner_external_id in config:
	// promotes OwnerExternalID + AllowOwnerCommands and redacts bot_token in RPC response.
	wxPayload, _ := json.Marshal(map[string]any{
		"project":          proj,
		"kind":             assistant.SourceKindChannel,
		"driver":           "weixin",
		"target_recipient": teamKey,
		"enabled":          true,
		"config": map[string]string{
			"bot_token":         secretBotToken,
			"bot_id":            "bot@im.bot",
			"base_url":          "https://ilinkai.weixin.qq.com",
			"owner_external_id": "wx_owner_u1@im.wechat",
		},
	})
	rawSave, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{
		Scope:  protocol.NativeModuleScopeProfile,
		Action: "source_save",
		Input:  wxPayload,
	})
	if err != nil {
		t.Fatalf("weixin source_save failed: %v", err)
	}
	if strings.Contains(string(rawSave), secretBotToken) {
		t.Fatalf("source_save leaked bot_token in response: %s", rawSave)
	}
	var savedWX assistant.ProjectSource
	if err := json.Unmarshal(rawSave, &savedWX); err != nil {
		t.Fatal(err)
	}
	if !savedWX.AllowOwnerCommands || savedWX.OwnerExternalID != "wx_owner_u1@im.wechat" || !slices.Contains(savedWX.ConfiguredSecrets, "bot_token") {
		t.Fatalf("unexpected saved weixin source: %+v", savedWX)
	}

	// Also save a Feishu channel with app_secret directly in store to verify command_center_list,
	// source_contact_list, and source_poll_now never leak bot_token or app_secret.
	if _, err := store.SaveProjectSource(assistant.ProjectSource{
		Project:         proj,
		Kind:            assistant.SourceKindChannel,
		Driver:          "feishu",
		Target:          "oc_sec_1",
		TargetRecipient: teamKey,
		Enabled:         true,
		Config:          map[string]string{"app_id": "cli_sec1", "app_secret": secretAppSecret},
	}, 0); err != nil {
		t.Fatal(err)
	}

	rawCC, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{
		Scope: protocol.NativeModuleScopeProfile, Action: "command_center_list", ReadOnly: true, Input: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("command_center_list: %v", err)
	}
	if strings.Contains(string(rawCC), secretBotToken) || strings.Contains(string(rawCC), secretAppSecret) {
		t.Fatalf("command_center_list leaked channel secret: %s", rawCC)
	}
	var ccRes struct {
		Sources []assistant.ProjectSource `json:"sources"`
	}
	if err := json.Unmarshal(rawCC, &ccRes); err != nil || len(ccRes.Sources) != 2 {
		t.Fatalf("unexpected command_center_list sources: %+v (%v)", ccRes.Sources, err)
	}
	for _, s := range ccRes.Sources {
		if len(s.ConfiguredSecrets) == 0 {
			t.Fatalf("expected ConfiguredSecrets populated in command_center_list, got %+v", s)
		}
	}

	listIn, _ := json.Marshal(map[string]any{"recipient": teamKey})
	rawContact, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{
		Scope: protocol.NativeModuleScopeProfile, Action: "source_contact_list", ReadOnly: true, Input: listIn,
	})
	if err != nil {
		t.Fatalf("source_contact_list: %v", err)
	}
	if strings.Contains(string(rawContact), secretBotToken) || strings.Contains(string(rawContact), secretAppSecret) {
		t.Fatalf("source_contact_list leaked channel secret: %s", rawContact)
	}
	var contactRes struct {
		Sources []assistant.ProjectSource `json:"sources"`
	}
	if err := json.Unmarshal(rawContact, &contactRes); err != nil || len(contactRes.Sources) != 2 {
		t.Fatalf("unexpected source_contact_list: %+v (%v)", contactRes.Sources, err)
	}
	for _, s := range contactRes.Sources {
		if len(s.ConfiguredSecrets) == 0 {
			t.Fatalf("expected ConfiguredSecrets populated in source_contact_list, got %+v", s)
		}
	}

	pollIn, _ := json.Marshal(map[string]any{"project": proj})
	rawPoll, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{
		Scope: protocol.NativeModuleScopeProfile, Action: "source_poll_now", Input: pollIn,
	})
	if err != nil {
		t.Fatalf("source_poll_now: %v", err)
	}
	if strings.Contains(string(rawPoll), secretBotToken) || strings.Contains(string(rawPoll), secretAppSecret) {
		t.Fatalf("source_poll_now leaked channel secret: %s", rawPoll)
	}

	// 2. Interactive local-user Sailry turn clears LeadBot FeedbackSummaries, and command_center_index returns waiting_counts.
	if _, err := store.SaveCharter(assistant.Charter{Project: proj, Lead: assistant.LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkFeedbackSummary(proj, 12345); err != nil {
		t.Fatal(err)
	}
	sailryInv := &native.AgentInvocation{
		Session: protocol.Session{
			ID: protocol.SessionID{0x55},
			Association: &protocol.ConversationAssociation{
				Namespace: "sailry-code",
				Kind:      "group_chat",
				ID:        "sailry",
			},
		},
	}
	sailryInv.Session.Roles.Execution = protocol.ConversationExecutionModel
	if _, err := (module{}).ToolsForTurn(t.Context(), host, sailryInv); err != nil {
		t.Fatalf("ToolsForTurn Sailry: %v", err)
	}
	if ch, _, _ := store.ReadCharter(proj); ch.FeedbackSummaryAt != 0 {
		t.Fatalf("expected Sailry interactive turn to clear FeedbackSummaryAt, got %d", ch.FeedbackSummaryAt)
	}

	// Verify command_center_index exposes waiting_counts via ComputeContactWaitingCounts.
	if _, _, _, err := store.UpsertEscalation(assistant.InboxItem{
		Key: "esc-idx-1", Kind: assistant.InboxDecision, Project: proj, Title: "Pick region", Body: "US or EU?", CreatedAt: 200,
	}); err != nil {
		t.Fatal(err)
	}
	rawIdx, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{
		Scope: protocol.NativeModuleScopeProfile, Action: "command_center_index", ReadOnly: true, Input: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("command_center_index: %v", err)
	}
	var idxRes struct {
		WaitingCounts map[string]int `json:"waiting_counts"`
	}
	if err := json.Unmarshal(rawIdx, &idxRes); err != nil || idxRes.WaitingCounts[assistant.LeadBot] < 1 {
		t.Fatalf("expected waiting_counts[%q] >= 1 in command_center_index, got %+v (%v)", assistant.LeadBot, idxRes, err)
	}

	// 3. Routed task-linked InboxItem (whose project is not in allowed catalog) is accessible in local profile scope.
	remoteProj := protocol.ProjectID{0x99, 0x99}
	_, routedItem, _, err := store.ImportNodeWorkDetailed(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.RequestID{0x71}, Project: remoteProj, Session: new(protocol.SessionID{0x72}),
		ExecutionNode: new(protocol.NodeID{9}), State: protocol.ProjectTaskWorkNeedsInput,
		Detail: "Which credentials?", Title: "Routed question", Revision: 1, UpdatedAt: 100, ModelExecutor: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	routedInbox, _, _, err := store.UpsertTaskBlockedInbox(remoteProj, routedItem.ID, 1, protocol.SessionID{0x72}, "Routed blocked", "Which credentials?", 100)
	if err != nil {
		t.Fatal(err)
	}
	resolveIn, _ := json.Marshal(map[string]any{"id": routedInbox.ID})
	if _, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{
		Scope: protocol.NativeModuleScopeProfile, Action: "inbox_resolve", Input: resolveIn,
	}); err != nil {
		t.Fatalf("local profile inbox_resolve on routed task-linked inbox item failed: %v", err)
	}

	// 4. Synchronize preReviewTurns when OnTurnCompleted fires BEFORE QueueModuleTurn returns.
	earlyTurn := protocol.TurnID{0xaa, 0x01}
	svc.beginPreReviewQueue()
	svc.handleOwnerPreReviewTurnCompleted(t.Context(), host, native.TurnCompletionEvent{
		Turn: earlyTurn, Status: protocol.ConversationStatusCompleted, ReplyText: "Done early",
	})
	earlyEv, completedEarly := svc.finishPreReviewQueue(earlyTurn, 1, nil)
	if !completedEarly || earlyEv.Turn != earlyTurn {
		t.Fatalf("expected early completion captured before QueueModuleTurn returned, got completed=%v ev=%+v", completedEarly, earlyEv)
	}
	if _, leaked := svc.popPreReviewTurn(native.TurnCompletionEvent{Turn: earlyTurn}); leaked {
		t.Fatal("early completed turn leaked into preReviewTurns")
	}
}

func TestWeixinQRRePairingAndExplicitAllowOwnerCommandsFalse(t *testing.T) {
	proj := protocol.ProjectID{0x45, 1}
	host, svc, store := newPluginChannelTestHost(t, map[protocol.ProjectID]string{proj: "WeixinPair"})
	team := protocol.NewTeamID()
	host.teams = []protocol.TeamProfile{{ID: team, Name: "Ops", Revision: 1}}
	teamKey := "team:" + team.String()
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")

	saveSource := func(payload map[string]any) (assistant.ProjectSource, error) {
		raw, _ := json.Marshal(payload)
		out, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{
			Scope:  protocol.NativeModuleScopeProfile,
			Action: "source_save",
			Input:  raw,
		})
		if err != nil {
			return assistant.ProjectSource{}, err
		}
		var saved assistant.ProjectSource
		if err := json.Unmarshal(out, &saved); err != nil {
			t.Fatal(err)
		}
		return saved, nil
	}

	// 1. Explicit allow_owner_commands: false on initial QR save keeps AllowOwnerCommands=false while promoting OwnerExternalID.
	explicitFalseSrc, err := saveSource(map[string]any{
		"project":              proj,
		"kind":                 assistant.SourceKindChannel,
		"driver":               "weixin",
		"target_recipient":     teamKey,
		"enabled":              true,
		"allow_owner_commands": false,
		"config": map[string]string{
			"bot_token":         "tok_false_init",
			"bot_id":            "bot_false@im.bot",
			"owner_external_id": "old_user@im.wechat",
		},
	})
	if err != nil {
		t.Fatalf("initial save with explicit allow_owner_commands=false failed: %v", err)
	}
	if explicitFalseSrc.OwnerExternalID != "old_user@im.wechat" || explicitFalseSrc.AllowOwnerCommands {
		t.Fatalf("expected OwnerExternalID=old_user@im.wechat and AllowOwnerCommands=false, got %+v", explicitFalseSrc)
	}

	// 2. Re-pairing (ExpectedRevision > 0) when form still carries old OwnerExternalID updates OwnerExternalID to new QR user.
	repaired, err := saveSource(map[string]any{
		"id":                   explicitFalseSrc.ID,
		"expected_revision":    explicitFalseSrc.Revision,
		"project":              proj,
		"kind":                 assistant.SourceKindChannel,
		"driver":               "weixin",
		"target_recipient":     teamKey,
		"enabled":              true,
		"owner_external_id":    "old_user@im.wechat",
		"allow_owner_commands": true,
		"config": map[string]string{
			"bot_token":         "tok_repaired",
			"bot_id":            "bot_false@im.bot",
			"owner_external_id": "new_user@im.wechat",
		},
	})
	if err != nil {
		t.Fatalf("weixin QR re-pairing failed: %v", err)
	}
	if repaired.OwnerExternalID != "new_user@im.wechat" || !repaired.AllowOwnerCommands {
		t.Fatalf("expected re-paired OwnerExternalID=new_user@im.wechat and AllowOwnerCommands=true, got %+v", repaired)
	}

	// 3. Re-pairing with explicit allow_owner_commands: false and empty owner_external_id updates owner and keeps false.
	repairedFalse, err := saveSource(map[string]any{
		"id":                   repaired.ID,
		"expected_revision":    repaired.Revision,
		"project":              proj,
		"kind":                 assistant.SourceKindChannel,
		"driver":               "weixin",
		"target_recipient":     teamKey,
		"enabled":              true,
		"allow_owner_commands": false,
		"config": map[string]string{
			"bot_id":            "bot_false@im.bot",
			"owner_external_id": "third_user@im.wechat",
		},
	})
	if err != nil {
		t.Fatalf("second weixin QR re-pairing failed: %v", err)
	}
	if repairedFalse.OwnerExternalID != "third_user@im.wechat" || repairedFalse.AllowOwnerCommands {
		t.Fatalf("expected OwnerExternalID=third_user@im.wechat and AllowOwnerCommands=false, got %+v", repairedFalse)
	}

	// 4. Legacy channel guard still blocks promoting a group-less source via QR owner on ExpectedRevision > 0.
	host.actionPkgs[sourcePackageAction] = []string{"weixin-plugin"}
	groupless, err := store.SaveProjectSource(assistant.ProjectSource{
		Project:   proj,
		Kind:      assistant.SourceKindPlugin,
		PackageID: "weixin-plugin",
		Target:    "room-no-group",
		Enabled:   true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := saveSource(map[string]any{
		"id":                groupless.ID,
		"expected_revision": groupless.Revision,
		"project":           proj,
		"kind":              assistant.SourceKindPlugin,
		"package_id":        "weixin-plugin",
		"driver":            "weixin",
		"target":            "room-no-group",
		"enabled":           true,
		"config": map[string]string{
			"owner_external_id": "sneaky_owner@im.wechat",
		},
	}); err == nil || !strings.Contains(err.Error(), "require a group") {
		t.Fatalf("expected group-less weixin QR owner update to require a group, got %v", err)
	}
}
