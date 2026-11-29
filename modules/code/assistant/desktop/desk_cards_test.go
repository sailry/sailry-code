package desktop

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestDispatchResultTracksTheBoardAndOpensTheAdmittedExecution(t *testing.T) {
	node, project, work := protocol.NodeID{1}, protocol.ProjectID{2}, protocol.RequestID{3}
	source, session := protocol.SessionID{4}, protocol.SessionID{5}
	execution := independentWork(t, session[0], project, view.Session{ID: source}, "completed")
	execution.ProjectTask.Task = &work
	item := service.Item{Node: node, Project: project, ID: 1, Status: service.InProgress, WorkID: work, Title: "Change the heading", Session: source, Assignment: session}
	p := workbench{services: view.Services{Node: node}, items: []service.Item{item}, data: catalog{
		projects:     []projectEntry{{id: project, projectRow: projectRow{Name: "Atlas"}}},
		cardSessions: map[protocol.SessionID]*view.Session{session: &execution},
	}, projection: screen{CanWrite: true}}
	var opened protocol.SessionID
	var writes int
	p.services.OpenSession = func(n protocol.NodeID, id protocol.SessionID) {
		if n != node {
			t.Fatal("opened on a different host")
		}
		opened = id
	}
	p.services.Prepare = func(protocol.Command) protocol.Request { writes++; return protocol.Request{} }
	result, _ := json.Marshal(map[string]any{"project": project, "work": map[string]any{"id": work}})
	cat := i18n.New(Locales)
	observer := p.deskTools(service.Scope{Node: node, Target: sailry})
	call := view.ConversationToolCall{Name: "dispatch_project_task", Result: result}
	card := observer.Present(call)
	if card == nil {
		t.Fatal("missing dispatch result")
	}
	tester := ui.NewTester(func(c *ui.Context) { i18n.Bind(c, cat); theme.Apply(c, "", theme.Light); card.Body(c) }, 700, 260)
	tester.SetLocale("en")
	tester.Frame()
	if !tester.HasText("Atlas") || !tester.HasText("Change the heading") {
		t.Fatal(tester.Texts())
	}
	if err := tester.Click("Open"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if opened != session {
		t.Fatalf("opened %v, want %v", opened, session)
	}
	p.items[0].Status = service.InReview
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleButton, "Accept"); !ok {
		t.Fatal("live card did not offer acceptance")
	}
	card = observer.PresentReadOnly(call)
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleButton, "Accept"); ok {
		t.Fatal("archived card allowed edits")
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "Open"); !ok || writes != 0 {
		t.Fatalf("history open = %t, board-render commands = %d", ok, writes)
	}
}

func TestDeskProposalUsesOnlyItsExistingApproval(t *testing.T) {
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	p := workbench{services: view.Services{Node: node}}
	actions := p.deskTools(service.Scope{Node: node, Target: sailry})
	args, _ := json.Marshal(map[string]any{"project": project, "title": "Fix login"})
	call := view.ConversationToolCall{Name: "dispatch_project_task", Arguments: args}
	var confirmed, cancelled int
	card := actions.PresentApproval(call, func() { confirmed++ }, func() { cancelled++ })
	cat := i18n.New(Locales)
	w := ui.NewTester(func(c *ui.Context) { i18n.Bind(c, cat); theme.Apply(c, "", theme.Light); card.Body(c) }, 580, 200)
	w.SetLocale("en")
	w.Frame()
	if confirmed != 0 || cancelled != 0 || !w.HasText("Fix login") {
		t.Fatal("an unconfirmed proposal caused a side effect")
	}
	if err := w.Click("Confirm dispatch"); err != nil {
		t.Fatal(err)
	}
	w.Frame()
	if confirmed != 1 || cancelled != 0 {
		t.Fatalf("approval callbacks = %d, %d", confirmed, cancelled)
	}
}

func TestBoardCardKeepsAnArchivedContactSource(t *testing.T) {
	node := protocol.NodeID{1}
	role := protocol.RoleProfile{ID: protocol.RoleID{2}, Name: "Reviewer"}
	source := view.Session{ID: protocol.SessionID{3}, Archived: true, Association: &view.ConversationAssociation{Namespace: assistantNamespace, Kind: service.BotDeskAssociation, ID: role.ID.String()}}
	source.Roles.Profiles = []protocol.RoleProfile{role}
	item := service.Item{ID: 1, Node: node, Session: source.ID, Assignment: protocol.SessionID{4}}
	var spec view.ConversationSpec
	p := workbench{services: view.Services{Node: node, MountConversation: func(s view.ConversationSpec) view.Conversation { spec = s; return view.Conversation{} }}, data: catalog{connected: true, cardSessions: map[protocol.SessionID]*view.Session{source.ID: &source}}}
	facts := p.taskPaneFacts(item)
	if facts.SourceSession != source.ID {
		t.Fatal("the task lost its source when the contact was deleted")
	}
	w := ui.NewTester(func(c *ui.Context) { p.renderTaskSource(c, boardTask{item: item, facts: facts}) }, 640, 320)
	w.Frame()
	if !spec.ReadOnly || spec.Session != source.ID || !spec.Match(source) || spec.Tools.PresentReadOnly == nil {
		t.Fatal("source link did not mount the authorized contact history")
	}
}

func TestContactTaskReceiptKeepsItsLinkAfterReassignment(t *testing.T) {
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	const builder, reviewer = "role:builder", "role:reviewer"
	item := service.Item{ID: 7, Node: node, Project: project, Title: "Fix the route", Owner: reviewer, Status: service.Todo}
	p := workbench{services: view.Services{Node: node}, items: []service.Item{item}, projection: screen{CanWrite: true}}
	catalog := i18n.New(Locales)
	window := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		p.renderDeskTaskCard(c, service.Scope{Node: node, Target: builder}, deskTaskReference{Item: item.ID, Project: project}, false)
	}, 600, 240)
	window.SetLocale("en")
	window.Frame()
	if _, start := window.AccessByRole(ui.RoleButton, "Confirm start"); start {
		t.Fatal("a contact offered to dispatch a task reassigned to another Bot")
	}
	if err := window.Click("Open"); err != nil {
		t.Fatal(err)
	}
	if p.boardItem != item.ID {
		t.Fatalf("historical task opened %d", p.boardItem)
	}
	p.items[0].Status, p.items[0].WorkExecutor = service.InReview, builder
	window.Frame()
	if _, accept := window.AccessByRole(ui.RoleButton, "Accept"); !accept {
		t.Fatal("the contact lost its executed task after its board owner changed")
	}
}
