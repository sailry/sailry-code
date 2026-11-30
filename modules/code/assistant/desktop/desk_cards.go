package desktop

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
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
	case "triage_external_item":
		var result struct {
			Item service.Item `json:"item"`
		}
		if json.Unmarshal(call.Result, &result) == nil && result.Item.ID != 0 && result.Item.Project != (protocol.ProjectID{}) {
			return deskTaskReference{Item: result.Item.ID, Project: result.Item.Project, Title: result.Item.Title}, true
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
		Names:           []string{"dispatch_project_task", "create_project_todo", "triage_external_item"},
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
				(view.ActionCard{
					Badge:      p.projectNameFor(args.Project),
					Title:      title,
					Status:     i18n.T(c, "assistant_contact_awaiting"),
					StatusTone: view.CardToneWarning,
					Buttons: []view.CardButton{
						{Label: i18n.T(c, "assistant_contact_confirm_dispatch"), Primary: true, Disabled: confirm == nil, Run: confirm},
						{Label: i18n.T(c, "assistant_group_cancel"), Disabled: cancel == nil, Run: cancel},
					},
				}).Render(c)
			}}
		},
	}
}

func deskItemMatchesTarget(item service.Item, target string) bool {
	if strings.HasPrefix(target, "team:") {
		return item.BelongsToGroup(target)
	}
	return item.ContactExecutor() == target
}

func (p *workbench) renderDeskTaskCard(c *ui.Context, scope service.Scope, ref deskTaskReference, readonly bool) {
	if scope.Node != p.services.Node {
		return
	}
	item, found := p.deskTask(scope, ref)
	card := view.ActionCard{
		Badge: p.projectNameFor(ref.Project),
		Title: ref.Title,
	}
	if ref.Item != 0 {
		card.Code = "#T-" + strconv.FormatUint(ref.Item, 10)
	}
	if found {
		card.Code = "#T-" + strconv.FormatUint(item.ID, 10)
		card.Title = item.Title
		card.Status, card.StatusTone = taskCardStatus(c, item, p.projection.CardMeta[item.ID])
		open := func() {
			current, ok := p.deskTask(scope, ref)
			if !ok {
				return
			}
			if session := p.cardSource(current); session != nil && current.Assignment != (protocol.SessionID{}) && p.services.OpenSession != nil {
				p.services.OpenSession(scope.Node, session.ID)
			} else {
				p.openItem(current)
			}
		}
		card.Open = open
		card.Buttons = append(card.Buttons, view.CardButton{Label: i18n.T(c, "assistant_contact_open"), Run: open})
		if !readonly && (scope.Target == sailry || deskItemMatchesTarget(item, scope.Target)) {
			if taskStartable(item) && item.WorkExecutor == "" && item.Project != (protocol.ProjectID{}) && taskAgentOwner(item.Owner) {
				card.Buttons = append(card.Buttons, view.CardButton{
					Label:    i18n.T(c, "assistant_contact_confirm_start"),
					Primary:  true,
					Disabled: !p.projection.CanWrite,
					Run: func() {
						state := taskUIOf(c)
						msg := i18n.T(c, "assistant_task_started")
						p.startTask(item, taskFormOf(item), func(err error) { state.finish(c, err, msg) })
					},
				})
			} else if item.Status == service.InReview {
				card.Buttons = append(card.Buttons, view.CardButton{
					Label:    i18n.T(c, "assistant_task_accept"),
					Primary:  true,
					Disabled: !p.projection.CanWrite,
					Run: func() {
						success := i18n.T(c, "assistant_task_accepted")
						uiState := taskUIOf(c)
						p.acceptTask(item, func(err error) { uiState.finish(c, err, success) })
					},
				})
			} else if p.projection.CardMeta[item.ID].WorkState == cardWorkAwaitingApproval || item.NeedsInput != "" {
				card.Buttons = append(card.Buttons, view.CardButton{
					Label:   i18n.T(c, "assistant_contact_review"),
					Primary: true,
					Run:     func() { p.openItem(item) },
				})
			}
		}
	}
	card.Render(c)
}
