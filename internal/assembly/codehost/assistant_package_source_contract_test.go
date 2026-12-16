package codehost_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"charm.land/fantasy"

	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestInstalledWorkSourceReportsAndReceivesTaskFeedback(t *testing.T) {
	t.Parallel()
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, nil, node.Options{Assembly: codehost.Assembly(), Model: func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) {
		return nodetest.NewScript(nodetest.Step{}), nil
	}})
	t.Cleanup(func() {
		if err := owner.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	install := func(name string, permissions ...string) protocol.PluginInfo {
		t.Helper()
		actions, err := json.Marshal(append([]string{}, permissions...))
		if err != nil {
			t.Fatal(err)
		}
		const entry = "dev.sailry.platform/host/main.js"
		return nodetest.InstallPlugin(t, owner, name, map[string]string{
			"plugin.json": `{"$schema":"` + sdktest.ManifestSchema + `","name":"` + name + `","version":"1.0.0","extensions":{"dev.sailry.platform":{"api_version":"v1","actions":` + string(actions) + `,"host":{"entry":"` + entry + `","resources":["` + entry + `"],"handlers":["exchange"]}}}}`,
			entry: `import {workSources} from 'sailry/sdk';
export async function exchange({operation, data}) {
  try {
    switch (operation) {
      case "bindings": return {value: await workSources.bindings()};
      case "message": return {value: await workSources.reportOwnerMessage(data)};
      case "report": return {value: await workSources.report(data)};
      case "claim": return {value: await workSources.claim(data)};
      case "ack": return {value: await workSources.ack(data)};
      default: throw new Error("unknown fixture operation");
    }
  } catch (error) {
    return {error: error.code || error.message};
  }
}`,
		})
	}
	provider := install("fixture-service-desk", "work.sources")
	other := install("fixture-other-desk", "work.sources")
	undeclared := install("fixture-undeclared-desk")
	project := func(name string) protocol.Project {
		t.Helper()
		return nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{Name: name, Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance()}})
	}
	alpha, beta := project("Release"), project("Design")
	bind := func(p protocol.Project, pkg protocol.PluginInfo, target string) assistant.ProjectSource {
		t.Helper()
		s, fault := callAssistantBoard[assistant.ProjectSource](t, owner, "source_save", p.ID, map[string]any{
			"project": p.ID, "kind": "plugin", "package_id": pkg.Summary.Name, "target": target, "enabled": true,
			"expected_revision": 0, "two_way": map[string]bool{"comment_on_delivered": true},
		})
		if fault != nil || s.ID == "" {
			t.Fatalf("bind %s in %s: %+v, %+v", target, p.Name, s, fault)
		}
		return s
	}
	release := bind(alpha, provider, "release-requests")
	design := bind(beta, provider, "design-requests")
	otherSource := bind(alpha, other, "other-requests")
	exchange := func(pkg protocol.PluginInfo, p protocol.Project, operation string, data any, dest any) string {
		t.Helper()
		scope := protocol.DefaultPluginContext()
		scope.Package = sdktest.PackageReference(pkg)
		if p.ID != (protocol.ProjectID{}) {
			tree := nodetest.MainWorktree(t, owner, p.ID)
			scope.Worktree = &tree
		}
		req := protocol.NewRequest(owner.ID(), nodetest.DecodeCommand(t, "call_plugin", map[string]any{"handler": "exchange", "input": map[string]any{"operation": operation, "data": data}}))
		req.Plugin = &scope
		result, fault := nodetest.Request[struct {
			Value json.RawMessage `json:"value"`
			Error string          `json:"error"`
		}](t, owner, req, nodetest.Wait)
		if fault != nil {
			t.Fatalf("invoke %s/%s in %s: %+v", pkg.Summary.Name, operation, p.Name, fault)
		}
		if result.Error != "" {
			return result.Error
		}
		if len(result.Value) == 0 {
			t.Fatalf("callback returned no %s result", operation)
		}
		if dest != nil {
			if err := json.Unmarshal(result.Value, dest); err != nil {
				t.Fatalf("decode %s result %s: %v", operation, result.Value, err)
			}
		}
		return ""
	}
	for _, entry := range []struct {
		p      protocol.Project
		pkg    protocol.PluginInfo
		source assistant.ProjectSource
	}{{alpha, provider, release}, {beta, provider, design}, {alpha, other, otherSource}} {
		var result struct {
			Bindings []struct {
				Purpose string `json:"purpose"`
				ID      string `json:"source_id"`
				Target  string `json:"target"`
			} `json:"bindings"`
		}
		if err := exchange(entry.pkg, entry.p, "bindings", nil, &result); err != "" || len(result.Bindings) != 1 || result.Bindings[0].Purpose != "task" || result.Bindings[0].ID != entry.source.ID || result.Bindings[0].Target != entry.source.Target {
			t.Fatalf("bindings for %s/%s: %+v, %s", entry.pkg.Summary.Name, entry.p.Name, result, err)
		}
	}
	if err := exchange(undeclared, alpha, "bindings", nil, nil); err == "" {
		t.Fatal("package without work.sources read project bindings")
	}
	const title = "Publish the release notes"
	report := map[string]any{"source_id": release.ID, "event_id": "evt-27", "external_id": "request-8", "thread_id": "thread-4", "reply_to": "message-9", "title": title, "body": "Include the customer-facing change."}
	foreignScopes := []struct {
		pkg protocol.PluginInfo
		p   protocol.Project
	}{{other, alpha}, {provider, beta}}
	for _, scope := range foreignScopes {
		if err := exchange(scope.pkg, scope.p, "report", report, nil); err != "permission_denied" {
			t.Fatalf("foreign report from %s/%s returned %q", scope.pkg.Summary.Name, scope.p.Name, err)
		}
	}
	type reported struct {
		Triage uint64 `json:"triage_id"`
		Inbox  uint64 `json:"inbox_id"`
	}
	var first, again reported
	if err := exchange(provider, alpha, "report", report, &first); err != "" || first.Inbox == 0 || first.Triage == 0 {
		t.Fatalf("report: %+v, %s", first, err)
	}
	if err := exchange(provider, alpha, "report", report, &again); err != "" || first != again {
		t.Fatalf("duplicate report changed receipt: %+v, %s", again, err)
	}
	store := assistant.NewStore(profile)
	inbox, err := store.ListInbox(alpha.ID, false)
	if err != nil || len(inbox) != 1 || inbox[0].ID != first.Inbox || inbox[0].Kind != assistant.InboxDecision || inbox[0].Title != title {
		t.Fatalf("reported inbox item: %+v, %v", inbox, err)
	}
	triage, err := store.ListTriageItems(alpha.ID, false)
	if err != nil || len(triage) != 1 || triage[0].ID != first.Triage {
		t.Fatalf("reported triage item: %+v, %v", triage, err)
	}
	foreignInbox, err := store.ListInbox(beta.ID, false)
	if err != nil || len(foreignInbox) != 0 {
		t.Fatalf("another project's inbox changed: %+v, %v", foreignInbox, err)
	}
	promoted, fault := callAssistantBoard[struct {
		Item assistant.Item `json:"item"`
	}](t, owner, "triage_promote", alpha.ID, map[string]any{"project": alpha.ID, "id": first.Triage, "owner": "self"})
	if fault != nil || promoted.Item.ID == 0 {
		t.Fatalf("promote: %+v, %+v", promoted, fault)
	}
	card, fault := callAssistantBoard[assistant.Item](t, owner, "card_move", alpha.ID, map[string]any{"item": promoted.Item.ID, "revision": promoted.Item.Revision, "status": assistant.InProgress})
	if fault != nil {
		t.Fatal(fault)
	}
	const delivery = "Published the approved release notes."
	_, fault = callAssistantBoard[assistant.Item](t, owner, "card_deliver", alpha.ID, map[string]any{"item": card.ID, "revision": card.Revision, "text": delivery})
	if fault != nil {
		t.Fatal(fault)
	}
	type claimResult struct {
		CanSend  bool `json:"can_send"`
		Delivery *struct {
			ID         string `json:"id"`
			ExternalID string `json:"external_id"`
			ThreadID   string `json:"thread_id"`
			ReplyTo    string `json:"reply_to"`
			Event      string `json:"event"`
			Detail     string `json:"detail"`
			State      string `json:"state"`
			Receipt    string `json:"receipt"`
		} `json:"delivery"`
	}
	claim := map[string]any{"source_id": release.ID, "claim_id": "worker-18"}
	var owned, repeat claimResult
	if err := exchange(provider, alpha, "claim", claim, &owned); err != "" || !owned.CanSend || owned.Delivery == nil || owned.Delivery.ID == "" || owned.Delivery.ExternalID != "request-8" || owned.Delivery.Event != "delivered" || owned.Delivery.Detail != delivery {
		t.Fatalf("callback did not receive the delivery: %+v, %s", owned, err)
	}
	if owned.Delivery.ThreadID != "thread-4" || owned.Delivery.ReplyTo != "message-9" {
		t.Fatalf("task delivery lost its original route: %+v", owned.Delivery)
	}
	if err := exchange(provider, alpha, "claim", claim, &repeat); err != "" || repeat.CanSend || repeat.Delivery == nil || repeat.Delivery.ID != owned.Delivery.ID {
		t.Fatalf("retry obtained a second send: %+v, %s", repeat, err)
	}
	for _, scope := range foreignScopes {
		if err := exchange(scope.pkg, scope.p, "claim", claim, nil); err != "permission_denied" {
			t.Fatalf("foreign claim from %s/%s returned %q", scope.pkg.Summary.Name, scope.p.Name, err)
		}
	}
	ack := map[string]any{"source_id": release.ID, "claim_id": "worker-18", "delivery_id": owned.Delivery.ID, "outcome": "succeeded", "receipt": "comment-24"}
	for _, scope := range foreignScopes {
		if err := exchange(scope.pkg, scope.p, "ack", ack, nil); err != "permission_denied" {
			t.Fatalf("foreign acknowledgement from %s/%s returned %q", scope.pkg.Summary.Name, scope.p.Name, err)
		}
	}
	for range 2 {
		var result struct {
			ID      string `json:"id"`
			Outcome string `json:"outcome"`
		}
		if err := exchange(provider, alpha, "ack", ack, &result); err != "" || result.ID != owned.Delivery.ID || result.Outcome != "succeeded" {
			t.Fatalf("ack: %+v, %s", result, err)
		}
	}
	if err := exchange(provider, alpha, "claim", claim, &repeat); err != "" || repeat.CanSend || repeat.Delivery == nil || repeat.Delivery.State != "succeeded" || repeat.Delivery.Receipt != "comment-24" {
		t.Fatalf("retained writeback receipt: %+v, %s", repeat, err)
	}
	var next claimResult
	if err := exchange(provider, alpha, "claim", map[string]any{"source_id": release.ID, "claim_id": "worker-19"}, &next); err != "" || next.CanSend || next.Delivery != nil {
		t.Fatalf("acknowledged event was offered again: %+v, %s", next, err)
	}

	// Invoke the installed package through its ordinary SDK and read the durable
	// conversation. A member may submit feedback with only the work.sources grant.
	seedP1bNodeDefaults(t, owner, nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk))
	role := nativeprotocol.DefaultRoleProfile()
	role.ID, role.Name, role.Key = nativeprotocol.NewRoleID(), "Reviewer", "reviewer"
	nodetest.Do[nativeprotocol.RoleProfile](t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{"role": role, "expected_revision": 0}))
	team := nativeprotocol.DefaultTeamProfile()
	team.ID, team.Key, team.Name = nativeprotocol.NewTeamID(), "release", "Release"
	team.Members = []nativeprotocol.RoleID{role.ID}
	nodetest.Do[nativeprotocol.TeamProfile](t, owner, nodetest.DecodeCommand(t, "put_team", map[string]any{"team": team, "expected_revision": 0}))
	lead := "team:" + team.ID.String()
	charter, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{"project": alpha.ID, "lead": lead, "autonomy": "propose"})
	if fault != nil || charter.Lead != lead {
		t.Fatalf("bind project: %+v, %v", charter, fault)
	}
	charter, fault = callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{"project": alpha.ID, "expected_revision": charter.Revision, "autonomy": "propose", "goal": "Ship release"})
	if fault != nil || charter.Lead != lead {
		t.Fatalf("edit project without changing its group: %+v, %v", charter, fault)
	}
	channel, fault := callAssistantBoard[assistant.ProjectSource](t, owner, "source_save", alpha.ID, map[string]any{
		"project": alpha.ID, "kind": "plugin", "package_id": provider.Summary.Name, "target": "release-room", "enabled": true,
		"target_recipient": "team:" + team.ID.String(), "external_members": []assistant.ExternalMember{{ExternalID: "person-8", Role: assistant.ExternalMemberMember}},
	})
	if fault != nil {
		t.Fatal(fault)
	}
	message := map[string]any{"source_id": channel.ID, "event_id": "room-event-3", "external_id": "message-3", "sender_id": "person-8", "sender_name": "River", "channel_name": "Release Desk", "thread_id": "release-2026", "text": "Please review the release."}
	var memberResult struct {
		Session protocol.SessionID `json:"session"`
		Turn    *protocol.TurnID   `json:"turn"`
		Inbox   uint64             `json:"inbox_id"`
		Triage  uint64             `json:"triage_id"`
	}
	for range 2 {
		if err := exchange(provider, alpha, "message", message, &memberResult); err != "" || memberResult.Session == (protocol.SessionID{}) || memberResult.Turn != nil || memberResult.Triage == 0 || memberResult.Inbox == 0 {
			t.Fatalf("member report: %+v, %s", memberResult, err)
		}
	}
	history := readP1bConversation(t, owner, memberResult.Session)
	if len(history.Page.Entries) != 1 || history.Page.Entries[0].Author != "user" {
		t.Fatalf("replayed channel history: %+v", history.Page.Entries)
	}
	sender := history.Page.Entries[0].ExternalSender
	if sender == nil || sender.ExternalID != "person-8" || sender.Name != "River" || sender.Channel != "Release Desk" {
		t.Fatalf("channel sender: %+v", sender)
	}

	channelPlugin := install("fixture-owner-channel", "work.sources", "work.sources.owner_command")
	channel, fault = callAssistantBoard[assistant.ProjectSource](t, owner, "source_save", protocol.ProjectID{}, map[string]any{
		"kind": "plugin", "package_id": channelPlugin.Summary.Name, "target": "release-channel", "enabled": true,
		"target_recipient": "team:" + team.ID.String(), "owner_external_id": "maintainer", "allow_owner_commands": true,
	})
	if fault != nil {
		t.Fatal(fault)
	}
	message = map[string]any{"source_id": channel.ID, "event_id": "owner-event", "external_id": "owner-message", "sender_id": "maintainer", "mentioned_bot": true, "thread_id": "release-topic", "reply_to": "parent-message", "text": "Report the status."}
	type ownerReceipt struct {
		Session protocol.SessionID `json:"session"`
		Turn    protocol.TurnID    `json:"turn"`
	}
	var admitted ownerReceipt
	if err := exchange(channelPlugin, protocol.Project{}, "message", message, &admitted); err != "" || admitted.Session != memberResult.Session || admitted.Turn == (protocol.TurnID{}) {
		t.Fatalf("group owner admission: %+v, %s", admitted, err)
	}
	assistantAwaitTurn(t, owner, protocol.QueuedTurn{ID: admitted.Turn, Session: admitted.Session}, nil)
	var duplicate ownerReceipt
	if err := exchange(channelPlugin, protocol.Project{}, "message", message, &duplicate); err != "" || duplicate.Turn != admitted.Turn {
		t.Fatalf("owner replay: %+v, %s", duplicate, err)
	}
	var response struct {
		CanSend  bool                    `json:"can_send"`
		Delivery *assistant.SourceEffect `json:"delivery"`
	}
	waitP1b(t, nodetest.Wait, "owner thread reply", func() bool {
		if err := exchange(channelPlugin, protocol.Project{}, "claim", map[string]any{"source_id": channel.ID, "claim_id": "thread-worker"}, &response); err != "" {
			t.Fatal(err)
		}
		return response.Delivery != nil
	})
	if !response.CanSend || response.Delivery.Event != "turn_reply" || response.Delivery.Summary != "Done" || response.Delivery.ThreadID != "release-topic" || response.Delivery.ReplyTo != "parent-message" {
		t.Fatalf("group owner reply: %+v", response.Delivery)
	}
}
