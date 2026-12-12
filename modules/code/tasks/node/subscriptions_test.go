package tasksnode

import (
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestSubscriptionAndInspectionShareProjectPoll(t *testing.T) {
	project := protocol.ProjectID{1}
	now := time.Now()
	ch := assistant.Charter{Project: project}
	standalone, ok := desiredProjectPoll(ch, true, 1, now)
	if !ok || standalone.Timing != everyDispatchTiming(30, now) {
		t.Fatal(standalone)
	}
	ch.Lead = "role:" + protocol.NewRoleID().String()
	ch.Heartbeat = 60
	ch.Brief.Enabled = true
	combined, ok := desiredProjectPoll(ch, true, 2, now)
	if !ok || combined.Key != standalone.Key || combined.Timing != everyDispatchTiming(60, now) {
		t.Fatal(combined)
	}
	ch.InspectionPaused = true
	paused, ok := desiredProjectPoll(ch, true, 3, now)
	if !ok || paused.Timing != standalone.Timing || ch.HeartbeatEnabled() {
		t.Fatal(paused)
	}
	if _, ok := desiredBriefSchedule(ch, 1); ok {
		t.Fatal("paused brief still scheduled")
	}
	if _, ok := desiredProjectPoll(ch, false, 4, now); ok {
		t.Fatal("unnecessary project poll")
	}
}

func TestLegacySubscriptionSurvivesPauseAndKeepsFeedback(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	project := protocol.ProjectID{1}
	contact := "role:" + protocol.NewRoleID().String()
	ch, err := store.SaveCharter(assistant.Charter{Project: project, Lead: contact, Autonomy: assistant.AutonomyPropose, Heartbeat: 30}, 0)
	if err != nil {
		t.Fatal(err)
	}
	src, err := store.SaveProjectSource(assistant.ProjectSource{Project: project, Enabled: true, Kind: assistant.SourceKindRSSFeed, FeedURL: "https://feed.example.test/rss"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	ch.InspectionPaused = true
	if _, err := store.SaveCharter(ch, ch.Revision); err != nil {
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
		if len(host.schedules) != 1 || host.schedules[heartbeatScheduleKey(project)].Revision != 1 {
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
	if err := reconcileProjectPoll(t.Context(), host, store, assistant.Charter{Project: project}); err != nil || len(host.schedules) != 0 {
		t.Fatal(host.schedules, err)
	}
}
