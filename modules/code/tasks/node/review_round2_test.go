package tasksnode

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type reviewRound2Host struct {
	*workHost
	sessions     map[protocol.SessionID]protocol.Session
	latestByDir  map[string]protocol.SessionID
	deliveries   []native.TaskDeliveryPost
	failNextPost int
	postErr      error
}

func (h *reviewRound2Host) ReadSession(_ context.Context, id protocol.SessionID) (protocol.Session, error) {
	if s, ok := h.sessions[id]; ok {
		return s, nil
	}
	return protocol.Session{}, errors.New("session not found")
}

func (h *reviewRound2Host) LatestDirectorySession(_ context.Context, namespace, kind, id string) (protocol.SessionID, error) {
	return h.latestByDir[namespace+":"+kind+":"+id], nil
}

func (h *reviewRound2Host) PublishWake(_ context.Context, _ string, _ json.RawMessage, _ string) (protocol.EventID, error) {
	return protocol.EventID{}, nil
}

func (h *reviewRound2Host) PostTaskDelivery(_ context.Context, post native.TaskDeliveryPost) (bool, error) {
	if h.failNextPost > 0 {
		h.failNextPost--
		return false, h.postErr
	}
	h.deliveries = append(h.deliveries, post)
	return true, nil
}

func TestDMTaskReassignedToGroupDoesNotLeakAndExposesSession(t *testing.T) {
	project := protocol.ProjectID{1}
	base, svc, store := newWorkHost(t, map[protocol.ProjectID]string{project: "Atlas"})
	botA := protocol.NewRoleID()
	groupB := protocol.NewTeamID()
	botADesk := protocol.SessionID{10}
	groupBDesk := protocol.SessionID{11}
	execSess := protocol.SessionID{12}
	workID := protocol.NewRequestID()

	host := &reviewRound2Host{
		workHost: base,
		sessions: map[protocol.SessionID]protocol.Session{
			botADesk: {
				ID: botADesk,
				Association: &protocol.ConversationAssociation{
					Namespace: "sailry-code",
					Kind:      assistant.BotDeskAssociation,
					ID:        botA.String(),
				},
			},
			groupBDesk: {
				ID: groupBDesk,
				Association: &protocol.ConversationAssociation{
					Namespace: "sailry-code",
					Kind:      assistant.SquadDeskAssociation,
					ID:        groupB.String(),
				},
			},
		},
		latestByDir: map[string]protocol.SessionID{
			"sailry-code:" + assistant.BotDeskAssociation + ":" + botA.String():     botADesk,
			"sailry-code:" + assistant.SquadDeskAssociation + ":" + groupB.String(): groupBDesk,
		},
	}
	svc.host = host

	// 1. Bot A starts a DM task (no SourceGroup).
	work1 := protocol.ProjectTaskWork{
		ID:       workID,
		Revision: 1,
		Project:  project,
		Title:    "Audit API",
		Source:   &botADesk,
		Session:  &execSess,
		Role:     &protocol.RoleReference{ID: botA, Revision: 1},
		State:    protocol.ProjectTaskWorkNeedsInput,
		Detail:   "Which endpoint?",
	}
	svc.OnProjectTaskWorkReported(context.Background(), work1)

	items, err := store.List()
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v err=%v", items, err)
	}
	card := items[0]

	// Gap-1(a): ReadContactCards exposes Session == execSess for answer_task_question.
	cards, err := store.ReadContactCards(context.Background(), base.LocalNodeID(), "role:"+botA.String(), map[protocol.ProjectID]string{project: "Atlas"}, protocol.ReadProjectTaskInput{})
	if err != nil || len(cards.Tasks) != 1 || cards.Tasks[0].Session != execSess {
		t.Fatalf("ReadContactCards missing execution session: %+v err=%v", cards, err)
	}

	// 2. Reassign board Owner from Bot A to Group B.
	reassigned, err := store.Reassign(card.ID, card.Revision, "team:"+groupB.String())
	if err != nil {
		t.Fatal(err)
	}

	// P1-1(a): Group B coordinator must NOT pass answerableTask for Bot A's DM task.
	groupBLead := contactIdentity{key: "team:" + groupB.String(), isGroupLead: true}
	if _, err := answerableTask(svc, base.LocalNodeID(), execSess, protocol.ProjectID{}, groupBLead); err == nil {
		t.Fatal("Group B coordinator was allowed to answer Bot A's reassigned DM task")
	}

	// P1-1(b): Subsequent work update must NOT write Group B into SourceGroup.
	work2 := work1
	work2.Revision = 2
	work2.State = protocol.ProjectTaskWorkInProgress
	work2.Detail = "Continuing audit"
	svc.OnProjectTaskWorkReported(context.Background(), work2)

	updated, ok, err := store.Item(reassigned.ID)
	if err != nil || !ok {
		t.Fatalf("read item failed: ok=%v err=%v", ok, err)
	}
	if updated.SourceGroup != "" {
		t.Fatalf("reassigned DM task polluted SourceGroup=%q", updated.SourceGroup)
	}
	groupCards, err := store.ReadGroupCards(context.Background(), base.LocalNodeID(), "team:"+groupB.String(), map[protocol.ProjectID]string{project: "Atlas"}, protocol.ReadProjectTaskInput{})
	if err != nil || len(groupCards.Tasks) != 0 {
		t.Fatalf("Group B ReadGroupCards leaked Bot A's DM task: %+v err=%v", groupCards, err)
	}

	// Removing the source chat must not redirect its replies to the new label.
	delete(host.sessions, botADesk)
	replacement := protocol.SessionID{13}
	host.latestByDir["sailry-code:"+assistant.BotDeskAssociation+":"+botA.String()] = replacement
	if got := svc.resolveDeskDeliveryTargets(t.Context(), updated); len(got) != 1 || got[0] != replacement {
		t.Fatalf("deleted source fallback: %v", got)
	}
	host.sessions[botADesk] = protocol.Session{ID: botADesk, Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.BotDeskAssociation, ID: botA.String()}}

	// P1-1(c): Manually mark Done, then receive a late delivery -> must post ONLY to Bot A's DM, NEVER Group B.
	doneItem, err := store.Move(updated.ID, updated.Revision, assistant.Done)
	if err != nil {
		t.Fatal(err)
	}
	host.deliveries = nil
	work3 := work1
	work3.Revision = 3
	work3.State = protocol.ProjectTaskWorkSubmitted
	work3.Detail = "Late audit summary"
	svc.OnProjectTaskWorkReported(context.Background(), work3)

	if len(host.deliveries) != 1 || host.deliveries[0].Session != replacement {
		t.Fatalf("late delivery targeted wrong sessions (expected only Bot A DM %s): %+v (done rev=%d)", replacement, host.deliveries, doneItem.Revision)
	}
}

func TestSignedTaskDeliveryRetriesOnSameRevisionReplayAfterFailure(t *testing.T) {
	project := protocol.ProjectID{2}
	base, svc, _ := newWorkHost(t, map[protocol.ProjectID]string{project: "Beacon"})
	botID := protocol.NewRoleID()
	botDesk := protocol.SessionID{20}
	execSess := protocol.SessionID{21}

	host := &reviewRound2Host{
		workHost: base,
		sessions: map[protocol.SessionID]protocol.Session{
			botDesk: {
				ID: botDesk,
				Association: &protocol.ConversationAssociation{
					Namespace: "sailry-code",
					Kind:      assistant.BotDeskAssociation,
					ID:        botID.String(),
				},
			},
		},
		latestByDir: map[string]protocol.SessionID{
			"sailry-code:" + assistant.BotDeskAssociation + ":" + botID.String(): botDesk,
		},
		failNextPost: 1,
		postErr:      errors.New("transient store busy"),
	}
	svc.host = host

	work := protocol.ProjectTaskWork{
		ID:       protocol.NewRequestID(),
		Revision: 1,
		Project:  project,
		Title:    "Ship report",
		Source:   &botDesk,
		Session:  &execSess,
		Role:     &protocol.RoleReference{ID: botID, Revision: 1},
		State:    protocol.ProjectTaskWorkSubmitted,
		Detail:   "Final report ready",
	}
	// First report persists the board delivery revision, but signed delivery post fails.
	svc.OnProjectTaskWorkReported(context.Background(), work)
	if len(host.deliveries) != 0 {
		t.Fatalf("expected 0 deliveries on first failed post, got %+v", host.deliveries)
	}
	// Replaying the same work revision retries the idempotent signed delivery post.
	svc.OnProjectTaskWorkReported(context.Background(), work)
	if len(host.deliveries) != 1 || host.deliveries[0].Session != botDesk {
		t.Fatalf("expected signed delivery retry on same-revision replay, got %+v", host.deliveries)
	}
}
