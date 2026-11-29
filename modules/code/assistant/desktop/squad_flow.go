package desktop

import (
	"errors"
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (p *workbench) controlFlowStep(item service.Item, step int, action string, role *protocol.RoleID, done func(error)) {
	if !p.writableTask(item, done) {
		return
	}
	flow := item.Flow
	services := p.services
	if flow == nil || flow.Session != item.Assignment || flow.Turn != item.WorkTurn || services.Prepare == nil || services.Execute == nil {
		done(errors.New("squad execution is unavailable"))
		return
	}
	req := services.Prepare(protocol.Command{Kind: protocol.ControlTeamFlow, Data: &protocol.CommandControlTeamFlowPayload{
		Session: flow.Session, Turn: flow.Turn, ExpectedRevision: flow.Revision, Step: step, Action: action, Role: role,
	}})
	ctx := p.ctx
	p.runAfter(func() error {
		_, err := services.Execute(ctx, req)
		return err
	}, done)
}

func renderFlowSteps(c *ui.Context, item service.Item, s screen, a taskActions) {
	flow := item.Flow
	if flow == nil {
		return
	}
	m, pal := metricsOf(c), theme.Of(c)
	ui.Column(c.Key("flow")).FillWidth().Gap(m.item).Children(func() {
		caption := "assistant_flow_round"
		if flow.Status == protocol.TeamFlowAwaitingDecision {
			caption = "assistant_flow_decision"
		} else if flow.Status == protocol.TeamFlowRunning && flow.QueuePaused {
			caption = "assistant_flow_queue_paused"
		}
		ui.Text(c, i18n.T(c, caption, "round", fmt.Sprint(flow.Round), "max", fmt.Sprint(flow.MaxRounds))).FontSize(m.title).TextColor(pal.Foreground)
		if flow.Current < 0 {
			renderFlowStep(c.Key("lead"), item, s, a, -1, flow.Lead, i18n.T(c, "assistant_flow_lead"))
		}
		for i, step := range flow.Steps {
			renderFlowStep(c.Key(i), item, s, a, i, step.Role, i18n.T(c, "assistant_flow_"+string(step.Kind)))
		}
	})
}

func renderFlowStep(c *ui.Context, item service.Item, s screen, a taskActions, index int, member protocol.RoleID, label string) {
	flow, m, pal := item.Flow, metricsOf(c), theme.Of(c)
	ui.Column(c).FillWidth().Gap(m.tight).Children(func() {
		status := "pending"
		for _, attempt := range flow.Attempts {
			if attempt.Round == flow.Round && attempt.Step == index {
				status = attempt.Status
			}
		}
		if slices.Contains(flow.SkipSteps, index) {
			status = "will_skip"
		}
		name := taskOwnerName(c, s, "role:"+member.String())
		ui.Text(c.Key("title"), label+" / "+name+" ("+i18n.T(c, "assistant_flow_"+status)+")").FontSize(m.title).TextColor(pal.Foreground)
		for i, attempt := range flow.Attempts {
			if attempt.Step == index && attempt.Round == flow.Round && attempt.Result != "" {
				ui.Text(c.Key(i), attempt.Result).Wrap().Selectable().FontSize(m.caption).TextColor(pal.Description())
			}
		}
		if intent := flow.Pending; flow.Status == protocol.TeamFlowRunning && intent != nil && intent.Step == index {
			message := i18n.T(c, "assistant_flow_queued_"+intent.Action, "bot", taskOwnerName(c, s, "role:"+intent.Role.String()))
			ui.Text(c.Key("queued"), message).Wrap().FontSize(m.caption).TextColor(pal.Description())
		}
		if a.ControlStep == nil || item.Status == service.Done {
			return
		}
		retry, skip := flow.CanControlStep(index, "retry"), flow.CanControlStep(index, "skip")
		reassign := len(flow.Members) > 1 && flow.CanControlStep(index, "reassign")
		if !retry && !skip && !reassign {
			return
		}
		state := taskUIOf(c)
		disabled := !s.CanWrite || state.flowChanging
		run := func(action string, role *protocol.RoleID) {
			if !s.CanWrite || state.flowChanging {
				return
			}
			state.flowChanging = true
			label := i18n.T(c, "assistant_flow_updated")
			a.ControlStep(item, index, action, role, func(err error) {
				state.flowChanging = false
				state.finish(c, err, label)
			})
		}
		ui.Row(c.Key("actions")).FillWidth().Wrap().Gap(m.tight).AlignItems(ui.Center).Children(func() {
			if intent := flow.Pending; flow.Status == protocol.TeamFlowAwaitingDecision && intent != nil && intent.Step == index && flow.CanControlStep(index, intent.Action) {
				label := i18n.T(c, "assistant_flow_confirm_"+intent.Action, "bot", taskOwnerName(c, s, "role:"+intent.Role.String()))
				kit.Primary(c.Key("suggestion"), label, disabled).OnClick(func() {
					var role *protocol.RoleID
					if intent.Action == "reassign" {
						role = &intent.Role
					}
					run(intent.Action, role)
				})
			}
			if retry {
				kit.Secondary(c.Key("retry"), i18n.T(c, "assistant_flow_retry")).Disabled(disabled).OnClick(func() { run("retry", nil) })
			}
			if skip {
				kit.Secondary(c.Key("skip"), i18n.T(c, "assistant_flow_skip")).Disabled(disabled).OnClick(func() { run("skip", nil) })
			}
			if reassign {
				var options []kit.SelectOption
				for _, other := range flow.Members {
					if other.ID != member {
						id := other.ID.String()
						options = append(options, kit.SelectOption{Value: id, Label: taskOwnerName(c, s, "role:"+id)})
					}
				}
				selected := ""
				fieldID := fmt.Sprintf("squad-step-%d-%s-%d", s.View, flow.Turn.String(), index)
				_, changed := kit.SelectField(c.Key("member"), fieldID, &selected, kit.SelectProps{Label: i18n.T(c, "assistant_flow_reassign"), Placeholder: i18n.T(c, "assistant_flow_reassign"), Options: options, Disabled: disabled})
				if changed {
					var assigned protocol.RoleID
					if assigned.UnmarshalText([]byte(selected)) == nil {
						run("reassign", &assigned)
					}
				}
			}
		})
	})
}
