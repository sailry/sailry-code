package tasksnode

import (
	"encoding/json"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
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
