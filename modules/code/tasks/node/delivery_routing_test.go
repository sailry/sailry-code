package tasksnode

import (
	"context"
	"slices"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type routingHost struct {
	*stage2ToolHost
	first protocol.SessionID
}

func (h *routingHost) DefaultDirectorySession(context.Context, string, string, string) (protocol.SessionID, error) {
	return h.first, nil
}

func TestDeliveryFollowsCurrentConversationOfOrigin(t *testing.T) {
	for _, kind := range []string{assistant.BotDeskAssociation, assistant.SquadDeskAssociation} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			project := protocol.ProjectID{1}
			role := protocol.RoleProfile{ID: protocol.RoleID{2}, Name: "Engineer", Revision: 1}
			group := protocol.TeamProfile{ID: protocol.TeamID{3}, Name: "Review", Revision: 1, Lead: &role.ID, Members: []protocol.RoleID{role.ID}}
			first, origin, latest, background := protocol.SessionID{4}, protocol.SessionID{5}, protocol.SessionID{6}, protocol.SessionID{7}
			id, key := role.ID.String(), "role:"+role.ID.String()
			if kind == assistant.SquadDeskAssociation {
				id, key = group.ID.String(), "team:"+group.ID.String()
			}
			discussion := protocol.Session{ID: origin, Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: kind, ID: id}}
			lead := protocol.Session{ID: background, Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: protocol.ProjectLeadAssociationKind, ID: "project:" + project.String()}}
			lead.Roles.Execution = protocol.ConversationExecutionTeam
			lead.Roles.Profiles = []protocol.RoleProfile{role}
			if kind == assistant.SquadDeskAssociation {
				lead.Roles.Team = &protocol.TeamReference{ID: group.ID, Revision: 1}
			} else {
				lead.Roles.SelectedRole = role.ID
			}
			store := assistant.NewStore(t.TempDir())
			svc := &BoardService{store: store}
			host := &routingHost{first: first, stage2ToolHost: &stage2ToolHost{p2FakeHost: p2FakeHost{svc: svc, fakeCommandCenterHost: fakeCommandCenterHost{
				projects: map[protocol.ProjectID]string{project: "Example"}, roles: []protocol.RoleProfile{role}, teams: []protocol.TeamProfile{group}, storedSessions: map[protocol.SessionID]protocol.Session{origin: discussion, background: lead}, directorySessions: map[string]protocol.SessionID{id: latest},
			}}}}
			svc.host = host
			ch, err := store.SaveCharter(assistant.Charter{Project: project, Lead: key}, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = store.BindCharterSession(project, background, ch.LeadGeneration); err != nil {
				t.Fatal(err)
			}
			item := assistant.Item{ID: 1, Title: "Delivery", Session: origin, Project: project, Owner: key}
			if kind == assistant.SquadDeskAssociation {
				item.SourceGroup = key
				item.Owner = "role:" + role.ID.String()
			}
			assertTarget := func(want protocol.SessionID) {
				t.Helper()
				if got := svc.resolveDeskDeliveryTargets(ctx, item); len(got) != 1 || got[0] != want {
					t.Fatalf("got targets %v, want %v", got, want)
				}
			}
			assertTarget(first)
			host.first = origin
			assertTarget(origin)
			host.first = first
			discussion.Archived = true
			host.storedSessions[origin] = discussion
			assertTarget(first)
			delete(host.storedSessions, origin)
			assertTarget(first)
			item.Session = background
			assertTarget(first)
			stale := lead
			stale.ID = protocol.SessionID{10}
			host.storedSessions[stale.ID] = stale
			item.Session = stale.ID
			if got := svc.resolveDeskDeliveryTargets(ctx, item); len(got) != 0 {
				t.Fatalf("stale project lead routed to %v", got)
			}
			inv := native.AgentInvocation{Session: lead}
			inv.Turn.Roles = lead.Roles
			inv.Turn.Config.Mode = protocol.WorkModeCode
			wake := leadEventOrigin()
			wake.Module = assistantModuleID
			inv.Run.TurnOrigin = &wake
			tools, err := (module{}).ToolsForTurn(ctx, host, &inv)
			if err != nil || !slices.ContainsFunc(tools, func(tool native.Tool) bool { return tool.Definition.Name == "escalate_to_owner" }) {
				t.Fatalf("lead escalation tool unavailable: %v", err)
			}
			inv.Turn.Roles.SelectedRole = protocol.RoleID{99}
			if botConversation(&inv) {
				t.Fatal("mismatched speaker inherited lead tools")
			}

		})
	}
}

type archivingDeliveryHost struct {
	*routingHost
	next protocol.SessionID
}

func (h *archivingDeliveryHost) PostTaskDelivery(ctx context.Context, post native.TaskDeliveryPost) (bool, error) {
	if h.next != (protocol.SessionID{}) && post.RequireActive {
		sess := h.storedSessions[post.Session]
		sess.Archived = true
		h.storedSessions[post.Session] = sess
		h.first, h.next = h.next, protocol.SessionID{}
		return false, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "archived"}
	}
	return h.routingHost.PostTaskDelivery(ctx, post)
}

func TestArchiveDuringDeliveryRetriesOnceAndDeduplicates(t *testing.T) {
	ctx := t.Context()
	first, second := protocol.SessionID{1}, protocol.SessionID{2}
	role := protocol.RoleProfile{ID: protocol.NewRoleID(), Name: "Writer", Revision: 1}
	host := &archivingDeliveryHost{routingHost: &routingHost{stage2ToolHost: &stage2ToolHost{}, first: first}, next: second}
	host.roles = []protocol.RoleProfile{role}
	host.storedSessions = map[protocol.SessionID]protocol.Session{first: {ID: first, Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.BotDeskAssociation, ID: role.ID.String()}}}
	svc := &BoardService{host: host, store: assistant.NewStore(t.TempDir())}
	key := "role:" + role.ID.String()
	item := assistant.Item{ID: 1, Session: first, Owner: key}
	for range 2 {
		svc.postSignedTaskAlert(ctx, item, "review", "Check the delivery")
	}
	if len(host.deliveries) != 1 || host.deliveries[0].Session != second {
		t.Fatalf("expected one alert in the new default: %+v", host.deliveries)
	}

}

type switchingTurnHost struct {
	*routingHost
	next     protocol.SessionID
	failure  *protocol.Fault
	attempts []native.ModuleTurn
}

func (h *switchingTurnHost) QueueModuleTurn(ctx context.Context, req native.ModuleTurn) (protocol.TurnID, error) {
	h.attempts = append(h.attempts, req)
	if len(h.attempts) == 1 {
		h.first = h.next
		return protocol.TurnID{}, h.failure
	}
	return h.routingHost.QueueModuleTurn(ctx, req)
}

func TestDeskTurnFollowsSwitchOnlyOnDefiniteRejection(t *testing.T) {
	first, next := protocol.SessionID{1}, protocol.SessionID{2}
	role := protocol.RoleProfile{ID: protocol.NewRoleID(), Name: "Writer", Revision: 1}
	for _, failure := range []*protocol.Fault{{Code: protocol.ErrorCodeExpired}, {Code: protocol.ErrorCodeNotFound}, {Code: protocol.ErrorCodeUnavailable}} {
		h := &switchingTurnHost{routingHost: &routingHost{stage2ToolHost: &stage2ToolHost{}, first: first}, next: next, failure: failure}
		h.roles = []protocol.RoleProfile{role}
		req := native.ModuleTurn{Message: protocol.ConversationInput{Text: "Report"}, IdempotencyKey: "daily"}
		session, turn, err := queueDeskTurn(t.Context(), h, nil, "role:"+role.ID.String(), req)
		if failure.Code == protocol.ErrorCodeUnavailable {
			if err != failure || len(h.attempts) != 1 {
				t.Fatalf("ambiguous failure retried: %v, %v", err, h.attempts)
			}
			continue
		}
		if err != nil || session != next || turn == (protocol.TurnID{}) || len(h.attempts) != 2 || h.attempts[0].Session != first || h.attempts[1].Session != next || h.attempts[1].IdempotencyKey != req.IdempotencyKey {
			t.Fatalf("switch after %s: %v, %v, %v", failure.Code, session, err, h.attempts)
		}
	}
}

func TestTaskUpdatesAndNoticesFollowContactWithoutMovingExecution(t *testing.T) {
	ctx := t.Context()
	origin, next, execution := protocol.SessionID{1}, protocol.SessionID{2}, protocol.SessionID{3}
	role := protocol.RoleProfile{ID: protocol.NewRoleID(), Name: "Engineer", Revision: 1}
	host := &routingHost{stage2ToolHost: &stage2ToolHost{}, first: origin}
	host.roles = []protocol.RoleProfile{role}
	host.storedSessions = map[protocol.SessionID]protocol.Session{origin: {ID: origin, Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.BotDeskAssociation, ID: role.ID.String()}}}
	svc := &BoardService{host: host, store: assistant.NewStore(t.TempDir())}
	host.svc = svc
	item, err := svc.store.Create(assistant.Draft{Node: protocol.NodeID{1}, Project: protocol.ProjectID{1}, Title: "Review", Session: origin, Owner: "role:" + role.ID.String()})
	if err != nil {
		t.Fatal(err)
	}
	board := taskBoard{svc: svc}
	card := assistant.ProjectTaskCard{Item: item.ID, Revision: item.Revision, Owner: item.Owner, Project: item.Project}
	board.AfterProjectTaskBoardWrite(ctx, card, item.Revision)
	if len(host.deliveries) != 0 {
		t.Fatal("unchanged assignment was announced")
	}
	board.AfterProjectTaskBoardWrite(ctx, card, 0)
	host.first = next
	item.Assignment = execution
	item.WorkRevision = 2
	svc.postSignedTaskDelivery(ctx, item, protocol.TaskFeedbackProgress, "Checking")
	svc.postSignedTaskDelivery(ctx, item, protocol.TaskFeedbackDelivered, "Finished")
	if len(host.deliveries) != 3 || host.deliveries[0].Session != origin || host.deliveries[1].Session != next || host.deliveries[2].Session != next {
		t.Fatalf("task deliveries: %+v", host.deliveries)
	}
	notice := assistant.InboxItem{ID: 1, Item: item.ID, Project: item.Project, Session: execution, Kind: assistant.InboxReview}
	publishInboxNotice(ctx, host, notice)
	notice.Kind = assistant.InboxApproval
	publishInboxNotice(ctx, host, notice)
	if len(host.published) != 2 || host.published[0].Session == nil || *host.published[0].Session != next || host.published[1].Session == nil || *host.published[1].Session != execution {
		t.Fatalf("notice links: %+v", host.published)
	}
}
