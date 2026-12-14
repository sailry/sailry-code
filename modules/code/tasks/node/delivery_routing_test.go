package tasksnode

import (
	"context"
	"slices"
	"strings"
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

func TestDeliveryStaysInOriginAndInspectionUsesDefault(t *testing.T) {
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
			ch, err := store.SaveCharter(assistant.Charter{Project: project, Lead: key, Heartbeat: 30}, 0)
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
				if got := svc.resolveDeskDeliveryTargets(ctx, item, false); len(got) != 1 || got[0] != want {
					t.Fatalf("got targets %v, want %v", got, want)
				}
			}
			assertTarget(origin)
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
			if got := svc.resolveDeskDeliveryTargets(ctx, item, false); len(got) != 0 {
				t.Fatalf("stale project lead routed to %v", got)
			}
			inv := native.AgentInvocation{Session: lead}
			inv.Turn.Roles = lead.Roles
			inv.Turn.Config.Mode = protocol.WorkModeCode
			wake := heartbeatOrigin()
			wake.Module = assistantModuleID
			inv.Run.TurnOrigin = &wake
			tools, err := (module{}).ToolsForTurn(ctx, host, &inv)
			if err != nil || !slices.ContainsFunc(tools, func(tool native.Tool) bool { return tool.Definition.Name == "triage_external_item" }) {
				t.Fatalf("lead triage tool unavailable: %v", err)
			}
			inv.Turn.Roles.SelectedRole = protocol.RoleID{99}
			if botConversation(&inv) {
				t.Fatal("mismatched speaker inherited lead tools")
			}
			ev := native.TurnCompletionEvent{Session: background, Turn: protocol.TurnID{8}, Status: protocol.ConversationStatusCompleted, ReplyText: "## Inspection\n\n- Filed an issue", OriginLabel: wake.Label, OriginModule: wake.Module}
			(module{}).OnTurnCompleted(ctx, host, ev)
			(module{}).OnTurnCompleted(ctx, host, ev)
			wantText := "Example\n\n" + ev.ReplyText
			if len(host.deliveries) != 1 || host.deliveries[0].Session != first || host.deliveries[0].Text != wantText {
				t.Fatalf("inspection delivery = %+v, want readable Markdown %q", host.deliveries, wantText)
			}
			if strings.Contains(host.deliveries[0].Text, "```report") {
				t.Fatalf("inspection delivery must not use a report card block: %q", host.deliveries[0].Text)
			}
			ev.Turn = protocol.TurnID{9}
			ev.Status = protocol.ConversationStatusCancelled
			(module{}).OnTurnCompleted(ctx, host, ev)
			if len(host.deliveries) != 1 {
				t.Fatal("cancelled inspection posted a summary")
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
	first, second, third := protocol.SessionID{1}, protocol.SessionID{2}, protocol.SessionID{3}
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
	host.next = third
	for range 2 {
		if err := svc.postLeadDelivery(ctx, host, key, native.TaskDeliveryPost{Session: host.first, DedupKey: "report", Text: "Brief"}); err != nil {
			t.Fatal(err)
		}
	}
	if len(host.deliveries) != 2 || host.deliveries[1].Session != third {
		t.Fatalf("expected one brief in the new default: %+v", host.deliveries)
	}
}
