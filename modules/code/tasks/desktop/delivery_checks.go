//go:build !mygo1

package desktop

import (
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func renderStackedField(c *ui.Context, key, label string, required bool, body func()) {
	pal := theme.Of(c)
	ui.Column(c.Key(key)).FillWidth().Gap(kit.FormLabelGap).Children(func() {
		ui.Row(c.Key("lbl")).Gap(2).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("t"), label).FontSize(kit.RowFont).TextColor(pal.Foreground)
			if required {
				ui.Text(c.Key("req"), "*").FontSize(kit.RowFont).TextColor(pal.Danger)
			}
		})
		body()
	})
}

type deliveryChecks struct {
	project                 service.Charter
	node                    protocol.NodeID
	name, commands, problem string
	busy                    bool
}

func checksForWindow(c *ui.Context) *deliveryChecks {
	return ui.Local(c.Root(), "tasks-delivery-checks", func() deliveryChecks { return deliveryChecks{} })
}

func (b *boardView) deliveryCheckMenu(host native.ProjectWorkflowHost) {
	available := func(p *native.ProjectMenuProject) bool {
		return !p.Offline && p.Host == b.getServices().Node.String() && b.canWriteTasks()
	}
	open := func(c *ui.Context, p *native.ProjectMenuProject) {
		id, err := protocol.ParseProjectID(p.ID)
		if err != nil || !available(p) {
			return
		}
		ch := b.charterFor(id)
		*checksForWindow(c) = deliveryChecks{node: b.getServices().Node, project: ch, name: p.Name, commands: ch.AcceptanceCommands}
		c.Invalidate()
	}
	host.RegisterMenu(native.ProjectMenuAction{Order: 40,
		Context: func(c *ui.Context, m *ui.Menu, p *native.ProjectMenuProject) {
			if available(p) && m.Item(i18n.T(c, "tasks_checks_title")).Chosen() {
				open(c, p)
			}
		},
		BeforeCopy: func(c *ui.Context, m *native.ProjectOverflowMenu, p *native.ProjectMenuProject) {
			if available(p) && m.Item(i18n.T(c, "tasks_checks_title")).Icon(icons.ListChecks).Chosen() {
				open(c, p)
			}
		},
	})
}

func renderDeliverySettings(c *ui.Context, b *boardView, node protocol.NodeID) {
	d := checksForWindow(c)
	if d.project.Project == (protocol.ProjectID{}) || d.node != node {
		return
	}
	open := true
	closeDialog := func() {
		if !d.busy {
			*d = deliveryChecks{}
		}
	}
	title := i18n.T(c, "tasks_checks_title")
	label := i18n.T(c, "tasks_charter_checks")
	locked := d.busy || !b.canWriteTasks() || b.getServices().Node != node
	pal := theme.Of(c)
	w, _ := c.Size()
	kit.Dialog(c.Key("delivery-checks"), &open, func() {
		kit.DialogHeader(c, title)
		ui.Text(c, d.name).FillWidth().FontSize(kit.RowFont).SingleLine().Ellipsis("…")
		ui.Text(c, i18n.T(c, "tasks_charter_checks_hint")).FillWidth().FontSize(kit.RowFont).TextColor(pal.Description())
		ui.TextArea(c.Key("commands"), &d.commands).Label(label).Placeholder("go test ./...").FillWidth().Height(128).Disabled(locked)
		if d.problem != "" {
			ui.Text(c, d.problem).FillWidth().FontSize(kit.RowFont).TextColor(pal.Danger)
		}
		kit.DialogFooter(c, func() {
			kit.Secondary(c.Key("cancel"), i18n.T(c, "tasks_charter_cancel")).Disabled(d.busy).OnClick(closeDialog)
			msg := i18n.T(c, "tasks_checks_saved")
			kit.PrimaryBusy(c.Key("save"), i18n.T(c, "tasks_charter_save"), locked || d.commands == d.project.AcceptanceCommands, d.busy).OnClick(func() {
				ch := d.project
				ch.AcceptanceCommands = d.commands
				d.busy = true
				b.saveDeliveryChecks(ch, func(err error) {
					d.busy = false
					if err != nil {
						d.problem = err.Error()
						return
					}
					closeDialog()
					b.postToast(kit.Done, msg)
				})
			})
		})
	}, kit.DialogOptions{Close: closeDialog}).Label(title).Width(min(520, w-32))
	if !open {
		closeDialog()
	}
}
