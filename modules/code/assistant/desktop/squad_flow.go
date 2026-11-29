package desktop

import (
	"errors"
	"fmt"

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
		}
		ui.Text(c, i18n.T(c, caption, "round", fmt.Sprint(flow.Round), "max", fmt.Sprint(flow.MaxRounds))).FontSize(m.title).TextColor(pal.Foreground)
		for i, step := range flow.Steps {
			ui.Column(c.Key(i)).FillWidth().Gap(m.tight).Children(func() {
				row := i18n.T(c, "assistant_flow_"+string(step.Kind)) + " / " + taskOwnerName(c, s, "role:"+step.Role.String())
				status := "pending"
				for _, attempt := range flow.Attempts {
					if attempt.Round == flow.Round && attempt.Step == i {
						status = attempt.Status
					}
				}
				ui.Text(c, row+" ("+i18n.T(c, "assistant_flow_"+status)+")").FontSize(m.title).TextColor(pal.Foreground)
				for attemptIndex, attempt := range flow.Attempts {
					if attempt.Step == i && attempt.Round == flow.Round && attempt.Result != "" {
						ui.Text(c.Key(attemptIndex), attempt.Result).Wrap().Selectable().FontSize(m.caption).TextColor(pal.Description())
					}
				}
				if !s.CanWrite || a.ControlStep == nil || item.Status == service.Done {
					return
				}
				running := flow.Status == protocol.TeamFlowRunning
				awaiting := flow.Status == protocol.TeamFlowAwaitingDecision
				changeMember := awaiting || running && i > flow.Current
				if running && !changeMember {
					return
				}
				run := func(action string, role *protocol.RoleID) {
					a.ControlStep(item, i, action, role, func(err error) { taskUIOf(c).finish(c, err, i18n.T(c, "assistant_flow_updated")) })
				}
				ui.Row(c.Key("actions")).FillWidth().Wrap().Gap(m.tight).AlignItems(ui.Center).Children(func() {
					if !running {
						kit.Secondary(c.Key("retry"), i18n.T(c, "assistant_flow_retry")).OnClick(func() { run("retry", nil) })
					}
					if awaiting && (flow.Current < 0 || flow.Current == i) {
						kit.Secondary(c.Key("skip"), i18n.T(c, "assistant_flow_skip")).OnClick(func() { run("skip", nil) })
					}
					if changeMember && len(flow.Members) > 1 {
						var options []kit.SelectOption
						for _, member := range flow.Members {
							id := member.ID.String()
							if member.ID != step.Role {
								options = append(options, kit.SelectOption{Value: id, Label: taskOwnerName(c, s, "role:"+id)})
							}
						}
						selected := ""
						id := fmt.Sprintf("squad-step-%d-%s-%d", s.View, flow.Turn.String(), i)
						_, changed := kit.SelectField(c.Key("member"), id, &selected, kit.SelectProps{Label: i18n.T(c, "assistant_flow_reassign"), Placeholder: i18n.T(c, "assistant_flow_reassign"), Options: options})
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
	})
}
