package tasksnode

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestPollRequiresActiveSubscription(t *testing.T) {
	project := protocol.ProjectID{1}
	now := time.Now()
	poll, ok := desiredProjectPoll(project, true, 1, now)
	if !ok || poll.Timing != everyDispatchTiming(30, now) {
		t.Fatal(poll)
	}
	if _, ok := desiredProjectPoll(project, false, 2, now); ok {
		t.Fatal("unexpected project poll")
	}
}

func TestSubscriptionRemovalKeepsFeedback(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	project := protocol.ProjectID{1}
	contact := "role:" + protocol.NewRoleID().String()
	src, err := store.SaveProjectSource(assistant.ProjectSource{Project: project, Enabled: true, SubscriptionContact: contact, Mode: assistant.SourceCollect, Kind: assistant.SourceKindRSSFeed, FeedURL: "https://feed.example.test/rss"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := hasSubscriptions(store, project); err != nil || !ok {
		t.Fatal(ok, err)
	}
	items, err := store.UpsertTriageItems(protocol.NodeID{1}, project, src.ID, []assistant.TriageItem{{
		Ref: protocol.ExternalRef{Provider: "rss", Kind: "entry", ID: "123", Revision: "r1"}, Title: "Item",
	}}, time.Now().UnixMilli())
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	if err := store.DeleteProjectSource(project, src.ID, src.Revision); err != nil {
		t.Fatal(err)
	}
	if ok, err := hasSubscriptions(store, project); err != nil || ok {
		t.Fatal(ok, err)
	}
	item, ok, err := store.ReadTriageItem(items[0].ID)
	if err != nil || !ok || item.SubscriptionContact != contact {
		t.Fatal(item, err)
	}
}

func TestStandaloneSubscriptionScheduleRestoredAndRemoved(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	project := protocol.ProjectID{1}
	host := &p2FakeHost{fakeCommandCenterHost: fakeCommandCenterHost{
		nodeID: protocol.NodeID{1}, projects: map[protocol.ProjectID]string{project: "Demo"}, now: time.Now(),
	}, svc: &BoardService{store: store}}
	src, err := store.SaveProjectSource(assistant.ProjectSource{Project: project, Enabled: true, SubscriptionContact: "role:" + protocol.NewRoleID().String(), Kind: assistant.SourceKindRSSFeed, FeedURL: "https://feed.example.test/rss"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := reconcileAllAssistantSchedules(t.Context(), host, store); err != nil {
			t.Fatal(err)
		}
		if len(host.schedules) != 1 || host.schedules[sourcePollKey(project)].Revision != 1 {
			t.Fatal(host.schedules)
		}
	}
	if _, ok, err := store.ReadCharter(project); ok || err != nil {
		t.Fatal("unexpected inspection", err)
	}
	src.Enabled = false
	if _, err := store.SaveProjectSource(src, src.Revision); err != nil {
		t.Fatal(err)
	}
	if err := reconcileProjectPoll(t.Context(), host, store, project); err != nil || len(host.schedules) != 0 {
		t.Fatal(host.schedules, err)
	}
}

func TestWorkspacePollScheduleAndRecovery(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	draft := bitableDraft()
	draft.SubscriptionContact = "role:" + protocol.NewRoleID().String()
	draft.Project = protocol.ProjectID{}
	src, err := store.SaveProjectSource(draft, 0)
	if err != nil {
		t.Fatal(err)
	}
	project := protocol.ProjectID{3}
	draft.Project = project
	draft.Table = "app1/tblB"
	if _, err := store.SaveProjectSource(draft, 0); err != nil {
		t.Fatal(err)
	}
	host := &p3FakeHost{accounts: []native.ConnectorAccountSummary{{ID: src.Account, Kind: src.Kind.ConnectorKind(), Enabled: true, BaseURL: bitableAPI}}}
	host.nodeID = protocol.NodeID{1}
	host.now = time.Now()
	host.projects = map[protocol.ProjectID]string{project: "Atlas"}
	host.svc = &BoardService{store: store, host: host}
	old := sourcePollPrefix + src.Project.String()
	host.schedules = map[string]native.WakeSchedule{old: {Key: old, Revision: 1}}
	for range 2 {
		if err := reconcileAllAssistantSchedules(t.Context(), host, store); err != nil {
			t.Fatal(err)
		}
		if len(host.schedules) != 2 || host.schedules[workspacePollKey].Revision != 1 || host.schedules[sourcePollKey(project)].Revision != 1 {
			t.Fatalf("unexpected schedules: %+v", host.schedules)
		}
	}
	schedule := host.schedules[workspacePollKey]
	if schedule.Topic != wakeTopicSourcePoll || string(schedule.Payload) != `{"workspace":true}` {
		t.Fatal(schedule)
	}
	host.httpFn = func(_ context.Context, _ protocol.ConnectorAccountID, req native.HTTPRequest) (native.HTTPResponse, error) {
		if !strings.HasPrefix(req.URL, bitableEndpoint+"?") {
			t.Fatalf("unexpected project in workspace poll: %s", req.URL)
		}
		if len(host.requests) == 1 {
			return native.HTTPResponse{StatusCode: http.StatusForbidden}, nil
		}
		return native.HTTPResponse{StatusCode: http.StatusOK, Body: []byte(`{"code":0,"data":{"items":[{"record_id":"rec1","fields":{"Title":"Checkout"}}]}}`)}, nil
	}
	wake := func(payload json.RawMessage) {
		t.Helper()
		if err := handleSourcePoll(t.Context(), host, native.WakeEvent{ID: testEventID(), Topic: schedule.Topic, Payload: payload}); err != nil {
			t.Fatal(err)
		}
	}
	wake(json.RawMessage(`{}`))
	wake(json.RawMessage(`{"workspace":true,"project":"invalid"}`))
	if len(host.requests) != 0 {
		t.Fatal("invalid wake polled the workspace")
	}
	for i := range 2 {
		wake(schedule.Payload)
		saved, ok, err := store.ReadProjectSource(src.Project, src.ID)
		if err != nil || !ok || (saved.Cursor.LastError != "") != (i == 0) {
			t.Fatalf("workspace poll cursor: %+v %v", saved.Cursor, err)
		}
	}
	if len(host.requests) != 2 || len(host.turns) != 0 {
		t.Fatal("workspace wake performed unexpected work")
	}
	src.Enabled = false
	if _, err := store.SaveProjectSource(src, src.Revision); err != nil {
		t.Fatal(err)
	}
	if err := reconcileAllAssistantSchedules(t.Context(), host, store); err != nil || len(host.schedules) != 1 || host.schedules[sourcePollKey(project)].Revision != 1 {
		t.Fatal(host.schedules, err)
	}
}

func TestManualSyncRestoresFailedSourceTimer(t *testing.T) {
	src := bitableDraft()
	role := protocol.RoleID{1}
	src.Mode = assistant.SourceCollect
	src.SubscriptionContact = "role:" + role.String()
	host := &p3FakeHost{accounts: []native.ConnectorAccountSummary{{ID: src.Account, Kind: src.Kind.ConnectorKind(), Enabled: true, BaseURL: bitableAPI}}}
	host.roles = []protocol.RoleProfile{{ID: role, Revision: 1, Name: "Support"}}
	host.now = time.Now()
	host.nodeID = protocol.NodeID{1}
	host.projects = map[protocol.ProjectID]string{src.Project: "Shop"}
	host.svc = &BoardService{host: host, store: assistant.NewStore(t.TempDir())}
	host.setScheduleErr = errors.New("unavailable")
	bc := boardCallCtx{ctx: t.Context(), host: host, s: host.svc, user: protocol.User{Local: true}, nodeID: host.nodeID}
	call := func(action string, input any) json.RawMessage {
		t.Helper()
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		bc.call = protocol.NativeModuleCall{Action: action, Input: raw}
		out, _, err := bc.callSourcesAction()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	var saved assistant.ProjectSource
	if err := json.Unmarshal(call("source_save", src), &saved); err != nil || saved.Cursor.LastError != sourceScheduleProblem || len(host.schedules) != 0 {
		t.Fatalf("missing sync error: %v %v", saved.Cursor, err)
	}
	host.setScheduleErr = nil
	host.httpFn = func(context.Context, protocol.ConnectorAccountID, native.HTTPRequest) (native.HTTPResponse, error) {
		return native.HTTPResponse{StatusCode: http.StatusOK, Body: []byte(`{"code":0,"data":{"items":[]}}`)}, nil
	}
	result := call("source_poll_now", map[string]any{"project": src.Project, "source_id": saved.ID, "summary_only": true})
	var summary map[string]json.RawMessage
	if err := json.Unmarshal(result, &summary); err != nil || string(summary["polled"]) != "1" || string(summary["new_or_changed"]) != "0" || len(summary) != 2 {
		t.Fatalf("expected only sync counts, got %s (%v)", result, err)
	}
	current, found, err := host.svc.store.ReadSourceByID(saved.ID)
	if err != nil || !found || current.Cursor.LastError != "" || len(host.requests) != 1 || !host.schedules[sourcePollKey(src.Project)].Enabled {
		t.Fatalf("sync recovery: %v %v %v", current.Cursor, host.schedules, err)
	}
}
