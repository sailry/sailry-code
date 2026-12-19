package tasksnode

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

func TestPluginSourceIntake(t *testing.T) {
	first, second := protocol.ProjectID{1}, protocol.ProjectID{2}
	host, svc, store := newPluginChannelTestHost(t, map[protocol.ProjectID]string{first: "a", second: "b"})
	role := protocol.RoleID{7}
	host.roles = []protocol.RoleProfile{{ID: role, Name: "Support", Revision: 1}}
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	call := func(action string, input any) (json.RawMessage, error) {
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		out, _, err := svc.CallWithEvents(ctx, host.LocalNodeID(), protocol.NewRequestID(), protocol.NativeModuleCall{Scope: protocol.NativeModuleScopeProfile, Action: action, Input: raw})
		return out, err
	}
	src := assistant.ProjectSource{Kind: assistant.SourceKindPlugin, PackageID: "acme.help", Project: first, Target: "bugs", Enabled: true, SubscriptionContact: "role:" + role.String()}
	if _, err := call("source_save", src); err == nil {
		t.Fatal("saved an ungranted plugin")
	}
	host.actionPkgs[sourcePackageAction] = []string{src.PackageID}
	src.AdditionalProjects = []protocol.ProjectID{{3}}
	if _, err := call("source_save", src); err == nil {
		t.Fatal("saved inaccessible project")
	}
	src.AdditionalProjects = []protocol.ProjectID{second}
	out, err := call("source_save", src)
	if err != nil {
		t.Fatal(err)
	}
	var saved assistant.ProjectSource
	if err = json.Unmarshal(out, &saved); err != nil || !saved.TaskSource() || len(saved.AdditionalProjects) != 1 {
		t.Fatalf("bad binding %s: %v", out, err)
	}
	report, _ := json.Marshal(map[string]any{"source_id": saved.ID, "event_id": "push-1", "external_id": "item-1", "title": "New bug"})
	mod := module{}
	if _, err = mod.CallPackageSource(ctx, host, "other", protocol.ProjectID{}, "report", report); err == nil {
		t.Fatal("cross-package report accepted")
	}
	raw, err := mod.CallPackageSource(ctx, host, src.PackageID, protocol.ProjectID{}, "report", report)
	if err != nil {
		t.Fatal(err)
	}
	var receipt struct {
		ID uint64 `json:"triage_id"`
	}
	if err = json.Unmarshal(raw, &receipt); err != nil || receipt.ID == 0 {
		t.Fatalf("empty receipt: %s", raw)
	}
	req := map[string]any{"id": receipt.ID, "project": first, "targets": saved.ExecutionProjects(), "owner": src.SubscriptionContact}
	delete(host.projects, second)
	if _, err = call("triage_promote", req); err == nil {
		t.Fatal("revoked project access ignored")
	}
	host.projects[second] = "b"
	if _, err = call("triage_promote", req); err != nil {
		t.Fatal(err)
	}
	items, err := store.List()
	if err != nil || len(items) != 2 || items[0].Owner != src.SubscriptionContact || items[1].Owner != src.SubscriptionContact {
		t.Fatalf("tasks %v: %v", items, err)
	}
}

func TestWorkspaceSourceBoardRoundTrip(t *testing.T) {
	pid := protocol.ProjectID{1}
	role := protocol.RoleID{2}
	base, svc, store := newPluginChannelTestHost(t, map[protocol.ProjectID]string{pid: "Store"})
	host := &sourceRoutingTestHost{pluginChannelTestHost: base}
	svc.host = host
	host.roles = []protocol.RoleProfile{{ID: role, Name: "Luna", Revision: 1}}
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	call := func(action string, req, out any) {
		t.Helper()
		input, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := svc.Call(ctx, host.LocalNodeID(), protocol.NewRequestID(), protocol.NativeModuleCall{Scope: protocol.NativeModuleScopeProfile, Action: action, Input: input})
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatalf("decode %s: %v", action, err)
			}
		}
	}
	owner := "role:" + role.String()
	src := assistant.ProjectSource{Kind: assistant.SourceKindPlugin, PackageID: "acme.help", Target: "bugs", Enabled: true, SubscriptionContact: owner, Mode: assistant.SourceCollect}
	host.actionPkgs[sourcePackageAction] = []string{src.PackageID}
	var saved assistant.ProjectSource
	call("source_save", src, &saved)
	if !saved.WorkspaceSource() {
		t.Fatal("missing workspace source")
	}
	receipt, err := store.IngestSourceReport(host.LocalNodeID(), saved, assistant.SourceReport{EventID: "push-1", ExternalID: "id-1", Title: "Cart"}, false, host.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	var before commandCenterListPayload
	call("command_center_list", struct{}{}, &before)
	if len(before.Sources) != 1 || len(before.Triage) != 1 || before.Triage[0].Status != assistant.TriageOpen {
		t.Fatalf("missing feedback: %+v", before.Triage)
	}
	call("triage_detail", map[string]uint64{"id": receipt.Triage}, nil)
	call("triage_promote", map[string]any{"id": receipt.Triage, "owner": owner, "targets": []protocol.ProjectID{pid}}, nil)
	var after commandCenterListPayload
	call("command_center_list", struct{}{}, &after)
	if len(after.Triage) != 1 || after.Triage[0].Status != assistant.TriagePromoted || len(after.Items) != 1 || after.Items[0].Project != pid {
		t.Fatalf("missing task: %+v", after.Triage)
	}
	var batch []assistant.FeedbackTarget
	for _, name := range []string{"Alpha", "Beta", "Gamma", "Delta"} {
		r, err := store.IngestSourceReport(host.LocalNodeID(), saved, assistant.SourceReport{EventID: name, ExternalID: name, Title: name}, false, host.Now().UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		batch = append(batch, assistant.FeedbackTarget{ID: r.Triage})
	}
	stale := []assistant.FeedbackTarget{batch[0], {ID: receipt.Triage}}
	if err := store.PromoteFeedbackBatch(stale, host.LocalNodeID(), []protocol.ProjectID{pid}, owner, "user", 0); err == nil {
		t.Fatal("stale batch unexpectedly succeeded")
	}
	if first, ok, err := store.ReadTriageItem(batch[0].ID); err != nil || !ok || first.Status != assistant.TriageOpen {
		t.Fatalf("failed batch left partial changes: %+v %v", first, err)
	}
	call("triage_promote", map[string]any{"batch": batch[:2], "owner": owner, "targets": []protocol.ProjectID{pid}}, nil)
	call("triage_promote", map[string]any{"batch": batch[2:3], "link": after.Items[0].ID, "targets": []protocol.ProjectID{pid}}, nil)
	var ignored struct{ Dismissed int }
	call("triage_dismiss_open", map[string]any{"ids": []uint64{batch[3].ID, batch[1].ID}}, &ignored)
	var final commandCenterListPayload
	call("command_center_list", struct{}{}, &final)
	if ignored.Dismissed != 1 || len(final.Items) != 3 {
		t.Fatalf("dismissed %d, cards %d", ignored.Dismissed, len(final.Items))
	}
	linked, _, err := store.ReadTriageItem(batch[2].ID)
	if err != nil || linked.CardID != after.Items[0].ID {
		t.Fatalf("link failed: %d %v", linked.CardID, err)
	}
	for _, m := range after.Inbox {
		if m.SourceStart() && m.State == assistant.InboxOpen {
			return
		}
	}
	t.Fatal("no dispatch decision")
}

type promotionTestHost struct {
	*pluginChannelTestHost
	failNext bool
}

func (h *promotionTestHost) QueueModuleTurn(ctx context.Context, req native.ModuleTurn) (protocol.TurnID, error) {
	if h.failNext {
		h.failNext = false
		return protocol.TurnID{}, errors.New("queue unavailable")
	}
	return h.pluginChannelTestHost.QueueModuleTurn(ctx, req)
}

func TestTriagePromoteDispatch(t *testing.T) {
	first, second := protocol.ProjectID{1}, protocol.ProjectID{2}
	base, svc, store := newPluginChannelTestHost(t, map[protocol.ProjectID]string{first: "Shop", second: "API"})
	host := &promotionTestHost{pluginChannelTestHost: base}
	svc.host = host
	role, team := protocol.RoleID{3}, protocol.TeamID{4}
	host.roles = []protocol.RoleProfile{{ID: role, Name: "Luna", Revision: 1}}
	host.teams = []protocol.TeamProfile{{ID: team, Name: "Support", Lead: &role, Members: []protocol.RoleID{role}, Revision: 1}}
	bot, group := "role:"+role.String(), "team:"+team.String()
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	src, err := store.SaveProjectSource(assistant.ProjectSource{Project: first, AdditionalProjects: []protocol.ProjectID{second}, Kind: assistant.SourceKindPlugin, PackageID: "acme.shop", Target: "bugs", Enabled: true, SubscriptionContact: bot, Mode: assistant.SourceCollect}, 0)
	if err != nil {
		t.Fatal(err)
	}
	seed := func(t *testing.T, id string) assistant.FeedbackTarget {
		t.Helper()
		r, err := store.IngestSourceReport(host.LocalNodeID(), src, assistant.SourceReport{EventID: id, ExternalID: id, Title: "External text " + id}, false, host.Now().UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		return assistant.FeedbackTarget{Project: first, ID: r.Triage}
	}
	call := func(t *testing.T, req map[string]any) (json.RawMessage, error) {
		t.Helper()
		raw, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		return svc.Call(ctx, host.LocalNodeID(), protocol.NewRequestID(), protocol.NativeModuleCall{Scope: protocol.NativeModuleScopeProfile, Action: "triage_promote", Input: raw})
	}
	promote := func(t *testing.T, req map[string]any, failed int) []assistant.Item {
		t.Helper()
		raw, err := call(t, req)
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Item     assistant.Item
			Items    []assistant.Item
			Promoted int
			Failed   *int `json:"dispatch_failed"`
		}
		if err := json.Unmarshal(raw, &out); err != nil || out.Failed == nil || *out.Failed != failed {
			t.Fatalf("want %d failed dispatches: %s, %v", failed, raw, err)
		}
		if batch, ok := req["batch"].([]assistant.FeedbackTarget); ok && out.Promoted != len(batch) {
			t.Fatalf("batch count: %s", raw)
		}
		if out.Item.ID != 0 {
			return []assistant.Item{out.Item}
		}
		return out.Items
	}
	t.Run("single", func(t *testing.T) {
		req := map[string]any{"project": first, "id": seed(t, "one").ID, "owner": bot, "dispatch": true, "locale": "zh-CN", "description": "Custom"}
		host.user.Local = false
		if _, err := call(t, req); err == nil {
			t.Fatal("remote dispatch allowed")
		}
		host.user.Local = true
		cards := promote(t, req, 0)
		if len(cards) != 1 || cards[0].Description != "Custom" || len(host.turns) != 1 || host.turns[0].IdempotencyKey != assistant.SourceStartKey(cards[0].ID) || strings.Contains(host.turns[0].Message.Text, "External text") {
			t.Fatalf("single dispatch: %+v, %+v", cards, host.turns)
		}
	})
	t.Run("multiple projects", func(t *testing.T) {
		before := len(host.turns)
		req := map[string]any{"project": first, "id": seed(t, "split").ID, "targets": src.ExecutionProjects(), "owner": group, "dispatch": true, "locale": "zh-CN"}
		delete(host.projects, second)
		if _, err := call(t, req); err == nil || len(host.turns) != before {
			t.Fatal("revoked target accepted")
		}
		host.projects[second] = "API"
		cards := promote(t, req, 0)
		if len(cards) != 2 || len(host.turns) != before+2 {
			t.Fatalf("split dispatch: %+v, %+v", cards, host.turns)
		}
		for i, card := range cards {
			turn := host.turns[before+i]
			if card.Owner != group || turn.IdempotencyKey != assistant.SourceStartKey(card.ID) || !turn.AutoStart || turn.Message.References[0].Target.Data != card.Project {
				t.Fatalf("wrong group dispatch: %+v", turn)
			}
			msg := turn.Message
			if !strings.HasPrefix(msg.Text, "请处理 @"+host.projects[card.Project]+" 的任务 #T-") || strings.Contains(msg.Text, card.Project.String()) || strings.Contains(msg.Text, "dispatch_project_task") || !strings.Contains(msg.Context, card.Project.String()) || !strings.Contains(msg.Context, "dispatch_project_task") {
				t.Fatalf("group dispatch summary or context: %+v", msg)
			}
		}
		if _, err := call(t, req); err == nil || len(host.turns) != before+2 {
			t.Fatal("replayed split promotion")
		}
	})
	t.Run("existing card and legacy response", func(t *testing.T) {
		before := len(host.turns)
		ref := seed(t, "legacy")
		req := map[string]any{"project": first, "id": ref.ID, "targets": []protocol.ProjectID{first}, "owner": bot}
		raw, err := call(t, req)
		if err != nil || strings.Contains(string(raw), "dispatch_failed") || len(host.turns) != before {
			t.Fatalf("legacy promotion changed: %s, %v", raw, err)
		}
		delete(req, "targets")
		req["dispatch"] = true
		cards := promote(t, req, 0)
		if len(cards) != 1 || len(host.turns) != before {
			t.Fatal("already promoted card dispatched")
		}
		other := seed(t, "other")
		triage, _, err := store.ReadTriageItem(other.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.AttachExternalRef(cards[0].ID, cards[0].Revision, triage.Ref); err != nil {
			t.Fatal(err)
		}
		req["id"], req["targets"] = other.ID, src.ExecutionProjects()
		split := promote(t, req, 0)
		if len(split) != 2 || split[0].ID != cards[0].ID || len(host.turns) != before+1 || host.turns[before].IdempotencyKey != assistant.SourceStartKey(split[1].ID) {
			t.Fatal("existing pending task dispatched instead of only the new task")
		}
	})
	t.Run("batch and retry", func(t *testing.T) {
		before := len(host.turns)
		batch := []assistant.FeedbackTarget{seed(t, "alpha"), seed(t, "beta")}
		stale := []assistant.FeedbackTarget{batch[0], batch[0]}
		if _, err := call(t, map[string]any{"batch": stale, "targets": src.ExecutionProjects(), "owner": bot, "dispatch": true}); err == nil || len(host.turns) != before {
			t.Fatal("invalid batch committed or dispatched before validation")
		}
		host.failNext = true
		promote(t, map[string]any{"batch": batch, "targets": src.ExecutionProjects(), "owner": bot, "dispatch": true}, 1)
		pending, err := store.ListInbox(first, false)
		if err != nil || len(pending) == 0 || !pending[0].SourceStart() || len(host.turns) != before+3 {
			t.Fatalf("pending %+v, turns %d: %v", pending, len(host.turns)-before, err)
		}
		firstItem, ok, err := store.ReadTriageItem(batch[0].ID)
		if err != nil || !ok || firstItem.CardID != pending[0].Item {
			t.Fatalf("first dispatch not left for retry: %+v, %v", firstItem, err)
		}
		promote(t, map[string]any{"batch": []assistant.FeedbackTarget{seed(t, "link")}, "targets": []protocol.ProjectID{first}, "link": pending[0].Item, "dispatch": true}, 0)
		if len(host.turns) != before+3 {
			t.Fatal("link dispatched pending task")
		}
		input, _ := json.Marshal(map[string]uint64{"id": pending[0].ID})
		if _, err := svc.Call(ctx, host.LocalNodeID(), protocol.NewRequestID(), protocol.NativeModuleCall{Scope: protocol.NativeModuleScopeProfile, Action: "source_start", Input: input}); err != nil || len(host.turns) != before+4 {
			t.Fatalf("retry: %v", err)
		}
	})
}
