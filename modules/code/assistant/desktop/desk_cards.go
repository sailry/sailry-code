package desktop

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type deskTaskReference struct {
	Item    uint64
	Work    protocol.RequestID
	Project protocol.ProjectID
	Title   string
}

func completedDeskTask(call view.ConversationToolCall) (deskTaskReference, bool) {
	switch call.Name {
	case "create_project_todo":
		var result service.ProjectTaskCard
		if json.Unmarshal(call.Result, &result) == nil && result.Item != 0 && result.Project != (protocol.ProjectID{}) {
			return deskTaskReference{Item: result.Item, Project: result.Project, Title: result.Title}, true
		}
	case "dispatch_project_task":
		var result struct {
			Title   string             `json:"title"`
			Project protocol.ProjectID `json:"project"`
			Work    *struct {
				ID    protocol.RequestID `json:"id"`
				Title string             `json:"title"`
			} `json:"work"`
		}
		if json.Unmarshal(call.Result, &result) == nil && result.Work != nil && result.Work.ID != (protocol.RequestID{}) && result.Project != (protocol.ProjectID{}) {
			title := result.Title
			if title == "" {
				title = result.Work.Title
			}
			return deskTaskReference{Work: result.Work.ID, Project: result.Project, Title: title}, true
		}
	}
	return deskTaskReference{}, false
}

func (p *workbench) deskTask(scope service.Scope, ref deskTaskReference) (service.Item, bool) {
	if scope.Node != p.services.Node {
		return service.Item{}, false
	}
	for _, item := range p.items {
		if item.Node == scope.Node && item.Project == ref.Project && (ref.Item != 0 && item.ID == ref.Item || ref.Work != (protocol.RequestID{}) && item.WorkID == ref.Work) {
			return item, true
		}
	}
	return service.Item{}, false
}

func (p *workbench) deskTools(scope service.Scope) *view.ConversationToolObserver {
	completed := func(call view.ConversationToolCall, readonly bool) *view.ActionCard {
		ref, valid := completedDeskTask(call)
		if !valid {
			return nil
		}
		return &view.ActionCard{Body: func(c *ui.Context) { p.renderDeskTaskCard(c, scope, ref, readonly) }}
	}
	return &view.ConversationToolObserver{
		Names:           []string{"dispatch_project_task", "create_project_todo"},
		Present:         func(call view.ConversationToolCall) *view.ActionCard { return completed(call, false) },
		PresentReadOnly: func(call view.ConversationToolCall) *view.ActionCard { return completed(call, true) },
		PresentApproval: func(call view.ConversationToolCall, confirm, cancel func()) *view.ActionCard {
			if call.Name != "dispatch_project_task" && call.Name != "create_project_todo" {
				return nil
			}
			var args struct {
				Project protocol.ProjectID `json:"project"`
				Title   string             `json:"title"`
				Message string             `json:"message"`
			}
			if json.Unmarshal(call.Arguments, &args) != nil {
				return nil
			}
			title := strings.TrimSpace(args.Title)
			if title == "" {
				title = strings.TrimSpace(args.Message)
			}
			return &view.ActionCard{Body: func(c *ui.Context) {
				if scope.Node != p.services.Node {
					return
				}
				renderDeskCard(c, p.projectNameFor(args.Project), title, i18n.T(c, "assistant_contact_awaiting"), "", func() {
					label := i18n.T(c, "assistant_contact_confirm_dispatch")
					kit.Primary(c.Key("confirm"), label, confirm == nil).OnClick(confirm)
					kit.Secondary(c.Key("cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(cancel == nil).OnClick(cancel)
				})
			}}
		},
	}
}

func renderDeskCard(c *ui.Context, project, title, status, step string, actions func()) {
	pal := theme.Of(c)
	ui.Column(c.Key("card")).FillWidth().MinWidth(0).Padding(12).Gap(6).Radius(10).Border(1, pal.Border).Background(pal.Surface).Children(func() {
		ui.Row(c.Key("header")).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
			if project != "" {
				kit.Tag(c.Key("project"), project)
			}
			ui.Text(c.Key("title"), title).FontSize(14).FontWeight(600).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			if status != "" {
				kit.Tag(c.Key("status"), status)
			}
		})
		if step != "" {
			ui.Text(c.Key("step"), step).FontSize(12).TextColor(pal.Description())
		}
		if actions != nil {
			ui.Row(c.Key("actions")).Wrap().Gap(6).Children(actions)
		}
	})
}

func (p *workbench) renderDeskTaskCard(c *ui.Context, scope service.Scope, ref deskTaskReference, readonly bool) {
	if scope.Node != p.services.Node {
		return
	}
	item, found := p.deskTask(scope, ref)
	title, status, step := ref.Title, "", ""
	if found {
		title = item.Title
		status = statusLabel(c, item.Status)
		if p.projection.CardMeta[item.ID].WorkState == cardWorkAwaitingApproval {
			status = i18n.T(c, "assistant_contact_awaiting")
		}
		if flow := item.Flow; flow != nil && flow.Status != protocol.TeamFlowCompleted {
			if flow.Current < 0 {
				step = i18n.T(c, "assistant_flow_lead")
			} else if flow.Current < len(flow.Steps) {
				step = i18n.T(c, "assistant_flow_"+string(flow.Steps[flow.Current].Kind))
			}
			if flow.Status == protocol.TeamFlowRunning && flow.QueuePaused {
				status = i18n.T(c, "assistant_contact_paused")
			}
			if flow.Status == protocol.TeamFlowAwaitingDecision || item.NeedsInput != "" {
				status = i18n.T(c, "assistant_contact_awaiting")
			}
		} else if item.NeedsInput != "" {
			status = i18n.T(c, "assistant_contact_awaiting")
		}
	}
	renderDeskCard(c, p.projectNameFor(ref.Project), title, status, step, func() {
		if !found {
			return
		}
		kit.Secondary(c.Key("open"), i18n.T(c, "assistant_contact_open")).OnClick(func() {
			current, ok := p.deskTask(scope, ref)
			if !ok {
				return
			}
			if session := p.cardSource(current); session != nil && current.Assignment != (protocol.SessionID{}) && p.services.OpenSession != nil {
				p.services.OpenSession(scope.Node, session.ID)
			} else {
				p.openItem(current)
			}
		})
		if readonly || scope.Target != sailry && item.ContactExecutor() != scope.Target {
			return
		}
		if taskStartable(item) && item.WorkExecutor == "" && item.Project != (protocol.ProjectID{}) && taskAgentOwner(item.Owner) {
			kit.Primary(c.Key("start"), i18n.T(c, "assistant_contact_confirm_start"), !p.projection.CanWrite).OnClick(func() {
				state := taskUIOf(c)
				msg := i18n.T(c, "assistant_task_started")
				p.startTask(item, taskFormOf(item), func(err error) { state.finish(c, err, msg) })
			})
		} else if item.Status == service.InReview && (item.Flow == nil || item.Flow.Status != protocol.TeamFlowAwaitingDecision) {
			kit.Primary(c.Key("accept"), i18n.T(c, "assistant_task_accept"), !p.projection.CanWrite).OnClick(func() {
				success := i18n.T(c, "assistant_task_accepted")
				uiState := taskUIOf(c)
				p.acceptTask(item, func(err error) { uiState.finish(c, err, success) })
			})
		} else if p.projection.CardMeta[item.ID].WorkState == cardWorkAwaitingApproval || item.NeedsInput != "" || item.Flow != nil && item.Flow.Status == protocol.TeamFlowAwaitingDecision {
			kit.Primary(c.Key("review"), i18n.T(c, "assistant_contact_review"), false).OnClick(func() { p.openItem(item) })
		}
	})
}
