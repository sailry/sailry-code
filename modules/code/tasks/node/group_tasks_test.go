package tasksnode

import (
	"context"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type recordedChannelSink struct {
	events []protocol.TaskFeedbackEvent
}

func (s *recordedChannelSink) EmitTaskFeedback(_ context.Context, ev protocol.TaskFeedbackEvent) error {
	s.events = append(s.events, ev)
	return nil
}

func roleSessionWithProfiles(id protocol.SessionID, selected protocol.RoleID, profiles ...protocol.RoleProfile) protocol.Session {
	s := protocol.Session{ID: id}
	s.Roles.SelectedRole = selected
	s.Roles.Profiles = profiles
	return s
}

func TestPhase3ConcurrentGroupTasksIsolationAndSignedDelivery(t *testing.T) {
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{11}
	alice := protocol.RoleProfile{ID: protocol.NewRoleID(), Revision: 1, Name: "Alice", Key: "alice"}
	bob := protocol.RoleProfile{ID: protocol.NewRoleID(), Revision: 1, Name: "Bob", Key: "bob"}
	groupA := protocol.NewTeamID()
	groupB := protocol.NewTeamID()

	sessA := protocol.SessionID{0x10, 1}
	sessB := protocol.SessionID{0x10, 2}
	sessDM := protocol.SessionID{0x10, 3}
	turnA := protocol.TurnID{0x20, 1}
	turnB := protocol.TurnID{0x20, 2}

	execA := protocol.SessionID{0x30, 1}
	execB := protocol.SessionID{0x30, 2}
	execDM := protocol.SessionID{0x30, 3}
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

	store := assistant.NewStore(t.TempDir())
	host := &fakeCommandCenterHost{
		nodeID:   nodeID,
		now:      now,
		projects: map[protocol.ProjectID]string{proj: "Platform"},
		roles:    []protocol.RoleProfile{alice, bob},
		teams: []protocol.TeamProfile{
			{ID: groupA, Revision: 1, Name: "Alpha Group", Key: "alpha", Members: []protocol.RoleID{alice.ID, bob.ID}, Lead: &bob.ID},
			{ID: groupB, Revision: 1, Name: "Beta Group", Key: "beta", Members: []protocol.RoleID{alice.ID}, Lead: &alice.ID},
		},
		directorySessions: map[string]protocol.SessionID{
			groupA.String(): sessA,
			groupB.String(): sessB,
		},
		storedSessions: map[protocol.SessionID]protocol.Session{
			sessA: {
				ID:          sessA,
				Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.SquadDeskAssociation, ID: groupA.String()},
			},
			sessB: {
				ID:          sessB,
				Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.SquadDeskAssociation, ID: groupB.String()},
			},
			sessDM: {
				ID:          sessDM,
				Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.BotDeskAssociation, ID: alice.ID.String()},
			},
			execA:  roleSessionWithProfiles(execA, alice.ID, alice),
			execB:  roleSessionWithProfiles(execB, alice.ID, alice),
			execDM: roleSessionWithProfiles(execDM, alice.ID, alice),
		},
	}
	channels := assistant.NewFeedbackDispatcher(&recordedChannelSink{})
	svc := &BoardService{host: host, store: store, channels: channels, notices: assistant.NewFeedbackDispatcher()}

	aliceRef := protocol.RoleReference{ID: alice.ID, Revision: alice.Revision}
	workA := protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Project: proj, Role: &aliceRef, Source: &sessA, SourceTurn: &turnA, SourceGroup: &groupA,
		Session: &execA, Title: "Alpha API", Message: "Build Alpha API", State: protocol.ProjectTaskWorkInProgress,
		Detail: "Working", Revision: 1, CreatedAt: now.UnixMilli(), UpdatedAt: now.UnixMilli(),
	}
	workB := protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Project: proj, Role: &aliceRef, Source: &sessB, SourceTurn: &turnB, SourceGroup: &groupB,
		Session: &execB, Title: "Beta Sync", Message: "Build Beta Sync", State: protocol.ProjectTaskWorkInProgress,
		Detail: "Working", Revision: 1, CreatedAt: now.UnixMilli(), UpdatedAt: now.UnixMilli() + 10,
	}
	workDM := protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Project: proj, Role: &aliceRef, Source: &sessDM,
		Session: &execDM, Title: "Private DM chore", Message: "Private DM chore", State: protocol.ProjectTaskWorkSubmitted,
		Detail: "DM finished", Revision: 1, CreatedAt: now.UnixMilli(), UpdatedAt: now.UnixMilli() + 20,
	}
	svc.OnProjectTaskWorkReported(context.Background(), workA)
	svc.OnProjectTaskWorkReported(context.Background(), workB)
	svc.OnProjectTaskWorkReported(context.Background(), workDM)

	// Beta finishes first while Alpha is still in progress.
	workBDelivered := workB
	workBDelivered.Revision = 2
	workBDelivered.State = protocol.ProjectTaskWorkSubmitted
	workBDelivered.Detail = "Beta sync delivered"
	workBDelivered.UpdatedAt = now.UnixMilli() + 30
	svc.OnProjectTaskWorkReported(context.Background(), workBDelivered)

	// Replaying the exact same Beta delivery must produce zero duplicate messages.
	beforeReplay := len(host.deliveries)
	svc.OnProjectTaskWorkReported(context.Background(), workBDelivered)
	if len(host.deliveries) != beforeReplay {
		t.Fatalf("duplicate delivery emitted on replay: before=%d after=%d", beforeReplay, len(host.deliveries))
	}

	// Simulate removing Alice from Beta Group & renaming her while Alpha is still in flight.
	host.roles = []protocol.RoleProfile{{ID: alice.ID, Revision: 2, Name: "Alice Renamed", Key: "alice"}, bob}
	host.teams[0].Members = []protocol.RoleID{bob.ID} // Alice removed from Alpha roster mid-flight

	workADelivered := workA
	workADelivered.Revision = 2
	workADelivered.State = protocol.ProjectTaskWorkSubmitted
	workADelivered.Detail = "Alpha API delivered"
	workADelivered.UpdatedAt = now.UnixMilli() + 40
	svc.OnProjectTaskWorkReported(context.Background(), workADelivered)

	// Verify signed public deliveries went cleanly to their respective sessions with exact RoleID.
	countFor := func(session protocol.SessionID, substring string) (int, *native.TaskDeliveryPost) {
		n := 0
		var match *native.TaskDeliveryPost
		for i := range host.deliveries {
			d := &host.deliveries[i]
			if d.Session == session && strings.Contains(d.Text, substring) {
				n++
				match = d
			}
		}
		return n, match
	}
	if n, post := countFor(sessB, "Beta sync delivered"); n != 1 || post.SpeakerRole == nil || *post.SpeakerRole != alice.ID || post.Speaker != "Alice" {
		t.Fatalf("Beta delivery = (count=%d, post=%+v), want 1 signed by Alice (%s)", n, post, alice.ID)
	}
	if n, post := countFor(sessA, "Alpha API delivered"); n != 1 || post.SpeakerRole == nil || *post.SpeakerRole != alice.ID {
		t.Fatalf("Alpha delivery after member removal = (count=%d, post=%+v), want 1 signed by RoleID %s", n, post, alice.ID)
	}
	if n, _ := countFor(sessA, "DM finished"); n != 0 {
		t.Fatal("Alice's private DM delivery leaked into Group A")
	}
	if n, _ := countFor(sessB, "Alpha API delivered"); n != 0 {
		t.Fatal("Group A delivery leaked into Group B")
	}

	// Verify strict group task list isolation (DM and other-group tasks excluded).
	projects := map[protocol.ProjectID]string{proj: "Platform"}
	cardsA, err := store.ReadGroupCards(context.Background(), nodeID, "team:"+groupA.String(), projects, protocol.ReadProjectTaskInput{})
	if err != nil || len(cardsA.Tasks) != 1 || cardsA.Tasks[0].Title != "Alpha API" {
		t.Fatalf("Group A cards = %+v (%v), want only [Alpha API]", cardsA.Tasks, err)
	}
	cardsB, err := store.ReadGroupCards(context.Background(), nodeID, "team:"+groupB.String(), projects, protocol.ReadProjectTaskInput{})
	if err != nil || len(cardsB.Tasks) != 1 || cardsB.Tasks[0].Title != "Beta Sync" {
		t.Fatalf("Group B cards = %+v (%v), want only [Beta Sync]", cardsB.Tasks, err)
	}

	// Stopping / returning Group A leaves Group B untouched.
	itemA, _ := cardsA.Tasks[0], cardsB.Tasks[0]
	if _, err := store.Return(itemA.Item, itemA.Revision, "Need error handling"); err != nil {
		t.Fatal(err)
	}
	cardsB, _ = store.ReadGroupCards(context.Background(), nodeID, "team:"+groupB.String(), projects, protocol.ReadProjectTaskInput{})
	if len(cardsB.Tasks) != 1 || cardsB.Tasks[0].Status != assistant.InReview || cardsB.Tasks[0].Delivery != "Beta sync delivered" {
		t.Fatalf("returning Group A affected Group B: %+v", cardsB.Tasks)
	}
}

func TestPhase3NamedSubtasksAndSailryExternalRouting(t *testing.T) {
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{12}
	alice := protocol.RoleProfile{ID: protocol.NewRoleID(), Revision: 1, Name: "Alice", Key: "alice"}
	bob := protocol.RoleProfile{ID: protocol.NewRoleID(), Revision: 1, Name: "Bob", Key: "bob"}
	groupA := protocol.NewTeamID()
	groupB := protocol.NewTeamID()
	sessGroupA := protocol.SessionID{0x40, 1}
	sessGroupB := protocol.SessionID{0x40, 2}
	sessSailry := protocol.SessionID{0x40, 3}
	now := time.Date(2026, 11, 29, 13, 0, 0, 0, time.UTC)

	sink := &recordedChannelSink{}
	store := assistant.NewStore(t.TempDir())
	host := &fakeCommandCenterHost{
		nodeID:   nodeID,
		now:      now,
		projects: map[protocol.ProjectID]string{proj: "Core"},
		roles:    []protocol.RoleProfile{alice, bob},
		teams: []protocol.TeamProfile{
			{ID: groupA, Revision: 1, Name: "Group A", Key: "a", Members: []protocol.RoleID{alice.ID, bob.ID}, Lead: &alice.ID},
			{ID: groupB, Revision: 1, Name: "Group B", Key: "b", Members: []protocol.RoleID{bob.ID}, Lead: &bob.ID},
		},
		directorySessions: map[string]protocol.SessionID{
			groupA.String(): sessGroupA,
			groupB.String(): sessGroupB,
		},
		storedSessions: map[protocol.SessionID]protocol.Session{
			sessGroupA: {ID: sessGroupA, Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.SquadDeskAssociation, ID: groupA.String()}},
			sessGroupB: {ID: sessGroupB, Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.SquadDeskAssociation, ID: groupB.String()}},
			sessSailry: {ID: sessSailry, Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: protocol.GroupChatAssociationKind, ID: "sailry"}},
		},
	}
	sailry := host.storedSessions[sessSailry]
	sailry.Roles.Execution = protocol.ConversationExecutionModel
	host.storedSessions[sessSailry] = sailry
	svc := &BoardService{host: host, store: store, channels: assistant.NewFeedbackDispatcher(sink), notices: assistant.NewFeedbackDispatcher()}

	// 1. Two named subtasks under a coordinator goal each emit a signed delivery by their own responsible Bot.
	parentTask := protocol.NewRequestID()
	exec1, exec2 := protocol.SessionID{0x50, 1}, protocol.SessionID{0x50, 2}
	aliceRef, bobRef := protocol.RoleReference{ID: alice.ID, Revision: 1}, protocol.RoleReference{ID: bob.ID, Revision: 1}
	sub1 := protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Project: proj, Role: &aliceRef, Source: &sessGroupA, SourceGroup: &groupA, ParentTask: &parentTask,
		Session: &exec1, Title: "Subtask API", Message: "API", State: protocol.ProjectTaskWorkSubmitted, Detail: "API done", Revision: 1, CreatedAt: 1, UpdatedAt: 2,
	}
	sub2 := protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Project: proj, Role: &bobRef, Source: &sessGroupA, SourceGroup: &groupA, ParentTask: &parentTask,
		Session: &exec2, Title: "Subtask UI", Message: "UI", State: protocol.ProjectTaskWorkSubmitted, Detail: "UI done", Revision: 1, CreatedAt: 1, UpdatedAt: 3,
	}
	svc.OnProjectTaskWorkReported(context.Background(), sub1)
	svc.OnProjectTaskWorkReported(context.Background(), sub2)

	var authors []string
	for _, d := range host.deliveries {
		if d.Session == sessGroupA && strings.Contains(d.Text, "done") {
			authors = append(authors, d.Speaker)
		}
	}
	if len(authors) != 2 || authors[0] != "Alice" || authors[1] != "Bob" {
		t.Fatalf("named subtask authors in Group A = %v, want [Alice Bob]", authors)
	}

	// 2. Sailry dispatches/assigns a card to Group A: progress/delivery reach Group A (never Group B) & stay on Sailry's card.
	sailryCard, err := store.CreateProjectTaskCard(context.Background(), nodeID, protocol.CreateProjectTodoInput{
		Project: proj, Title: "Sailry -> Group A", Message: "Investigate flaky test",
		Team: &protocol.TeamSelection{ID: groupA},
	})
	if err != nil {
		t.Fatal(err)
	}
	execSailry := protocol.SessionID{0x50, 3}
	sailryStart := protocol.ProjectTaskWork{
		ID: sailryCard.Work, Project: proj, Role: &bobRef, Source: &sessSailry,
		Session: &execSailry, Title: sailryCard.Title, Message: sailryCard.Message,
		State: protocol.ProjectTaskWorkQueued, Revision: 1, CreatedAt: 1, UpdatedAt: 3,
	}
	if bound, err := store.BindProjectTaskCardStart(context.Background(), nodeID, proj, sailryCard.Item, sailryCard.Revision, sailryStart); err != nil || !bound {
		t.Fatalf("BindProjectTaskCardStart = (%v, %v)", bound, err)
	}
	sailryWork := sailryStart
	sailryWork.Revision = 2
	sailryWork.State = protocol.ProjectTaskWorkSubmitted
	sailryWork.Detail = "Fixed flake"
	sailryWork.UpdatedAt = 4
	svc.OnProjectTaskWorkReported(context.Background(), sailryWork)

	projects := map[protocol.ProjectID]string{proj: "Core"}
	groupACards, _ := store.ReadGroupCards(context.Background(), nodeID, "team:"+groupA.String(), projects, protocol.ReadProjectTaskInput{})
	groupBCards, _ := store.ReadGroupCards(context.Background(), nodeID, "team:"+groupB.String(), projects, protocol.ReadProjectTaskInput{})
	if len(groupACards.Tasks) != 3 { // sub1, sub2, sailryCard
		t.Fatalf("Group A tasks = %+v, want 3 (2 subtasks + Sailry-assigned)", groupACards.Tasks)
	}
	if len(groupBCards.Tasks) != 0 {
		t.Fatalf("Sailry->Group A leaked into Group B: %+v", groupBCards.Tasks)
	}
	foundSailryInGroupA := false
	for _, d := range host.deliveries {
		// Group A owns the task so Group A's lead (alice) reports the delivery.
		if d.Session == sessGroupA && strings.Contains(d.Text, "Fixed flake") && d.SpeakerRole != nil && *d.SpeakerRole == alice.ID {
			foundSailryInGroupA = true
		}
		if d.Session == sessGroupB {
			t.Fatalf("unexpected delivery to Group B: %+v", d)
		}
	}
	if !foundSailryInGroupA {
		t.Fatal("Sailry task assigned to Group A did not deliver signed update to Group A")
	}

	// 3. External channel task without a group preserves its original channel sink receipt and posts zero group messages.
	extDraft := assistant.Draft{
		Node: nodeID, Project: proj, Title: "Feishu Issue", Owner: "role:" + alice.ID.String(),
		ExternalRefs: []protocol.ExternalRef{{Provider: "feishu", Kind: "chat", ID: "oc_123"}},
	}
	extCard, err := store.Create(extDraft)
	if err != nil {
		t.Fatal(err)
	}
	extExec := protocol.SessionID{0x50, 4}
	extSess := protocol.SessionID{0x50, 5}
	extStart := protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Project: proj, Role: &aliceRef, Source: &extSess,
		Session: &extExec, Title: extCard.Title, Message: "Respond",
		State: protocol.ProjectTaskWorkQueued, Revision: 1, CreatedAt: 1, UpdatedAt: 4,
	}
	if bound, err := store.BindProjectTaskCardStart(context.Background(), nodeID, proj, extCard.ID, extCard.Revision, extStart); err != nil || !bound {
		t.Fatalf("BindProjectTaskCardStart(ext) = (%v, %v)", bound, err)
	}
	extWork := extStart
	extWork.Revision = 2
	extWork.State = protocol.ProjectTaskWorkSubmitted
	extWork.Detail = "Ext done"
	extWork.UpdatedAt = 5
	beforeExtDeliveries := len(host.deliveries)
	svc.OnProjectTaskWorkReported(context.Background(), extWork)
	if len(host.deliveries) != beforeExtDeliveries {
		t.Fatal("external task without group posted into a group chat")
	}
	foundExtReceipt := false
	for _, ev := range sink.events {
		if ev.Item == extCard.ID && ev.Kind == protocol.TaskFeedbackDelivered && len(ev.ExternalRefs) == 1 && ev.ExternalRefs[0].Provider == "feishu" && ev.SourceGroup == "" {
			foundExtReceipt = true
		}
	}
	if !foundExtReceipt {
		t.Fatalf("external receipt missing or altered: %+v", sink.events)
	}
}
