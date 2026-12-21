package desktop

import (
	"github.com/egoist/mygo/style"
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
	ui.Column().Key(key).Style(style.Width(style.Fill), style.Gap(kit.FormLabelGap)).Children(func() {
		ui.Row().Key("lbl").Style(style.Gap(2), style.Align(style.Center)).Children(func() {
			ui.Text(label).Key("t").Style(style.FontSize(kit.RowFont), style.TextColor(pal.Foreground))
			if required {
				ui.Text("*").Key("req").Style(style.FontSize(kit.RowFont), style.TextColor(pal.Danger))
			}
		})
		body()
	})
}

type deliveryChecks struct {
	validity                revision
	project                 service.Charter
	node                    protocol.NodeID
	binding                 uint64
	name, commands, problem string
	busy                    bool
}

func checksForWindow(c *ui.Context) *deliveryChecks {
	return &windowFor(c).checks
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
		services, binding := b.boundServices()
		ch := b.charterFor(id)
		if p.Host != services.Node.String() || binding != b.bindingID() {
			return
		}
		*checksForWindow(c) = deliveryChecks{node: services.Node, binding: binding, project: ch, name: p.Name, commands: ch.AcceptanceCommands}
		windowFor(c).deliveryEditor.bump()
	}
	host.RegisterMenu(native.ProjectMenuAction{Order: 40,
		Context: func(c *ui.Context, m *ui.Menu, p *native.ProjectMenuProject) {
			if available(p) {
				m.Item(i18n.T(c, "tasks_checks_title")).OnClick(func() { open(c, p) })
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
	w := mountTaskWindow(c)
	projection := b.observe(c)
	ui.Watch(projection.binding.read, func(_, _ uint64) {
		if w.checks.project.Project != (protocol.ProjectID{}) && w.checks.binding != b.bindingID() {
			w.checks = deliveryChecks{}
			w.deliveryEditor.bump()
		}
	})
	ui.Dynamic(func() {
		w.deliveryEditor.read()
		d := &w.checks
		if d.project.Project == (protocol.ProjectID{}) || d.node != node {
			return
		}
		open := ui.NewSignal(true)
		closeDialog := func() {
			if !d.busy {
				*d = deliveryChecks{}
				w.deliveryEditor.bump()
			}
		}
		title := i18n.T(c, "tasks_checks_title")
		label := i18n.T(c, "tasks_charter_checks")
		hint := i18n.T(c, "tasks_charter_checks_hint")
		cancel, msg := i18n.T(c, "tasks_charter_cancel"), i18n.T(c, "tasks_checks_saved")
		projection.access.read()
		binding := d.binding
		canSave := func() bool {
			services, current := b.boundServices()
			return !d.busy && d.project.Project != (protocol.ProjectID{}) && d.node == node && services.Node == node &&
				d.binding == binding && binding == current && b.canWriteTasks()
		}
		locked := !canSave()
		pal := theme.Of(c)
		ui.Watch(open.Get, func(show, _ bool) {
			if !show {
				closeDialog()
			}
		})
		kit.Dialog(c, open, func(panel ui.Element) {
			panel.Label(title).Style(style.Width(func() float32 { return min(520, c.Size().Get().Width-32) }))
			kit.DialogHeader(c, title)
			ui.Text(d.name).Style(style.Width(style.Fill), style.FontSize(kit.RowFont), style.SingleLine(true), style.Ellipsis("…"))
			ui.Text(hint).Style(style.Width(style.Fill), style.FontSize(kit.RowFont), style.TextColor(pal.Description()))
			ui.TextArea(draftField(&d.commands, d.validity.bump)).Placeholder("go test ./...").Label(label).Style(style.Width(style.Fill), style.Height(128)).Disabled(locked)
			if d.problem != "" {
				ui.Text(d.problem).Style(style.Width(style.Fill), style.FontSize(kit.RowFont), style.TextColor(pal.Danger))
			}
			kit.DialogFooter(c, func() {
				kit.Secondary(c, cancel).Key("cancel").Disabled(d.busy).OnClick(closeDialog)
				ui.Dynamic(func() {
					d.validity.read()
					kit.PrimaryBusy(c, i18n.T(c, "tasks_charter_save"), locked || d.commands == d.project.AcceptanceCommands, d.busy).Key("save").OnClick(func() {
						if !canSave() {
							return
						}
						ch := d.project
						ch.AcceptanceCommands = d.commands
						d.busy = true
						w.deliveryEditor.bump()
						b.saveDeliveryChecks(c, ch, func(err error) {
							d.busy = false
							if err != nil {
								d.problem = err.Error()
								w.deliveryEditor.bump()
								return
							}
							closeDialog()
							kit.Toast(c, kit.Done, msg)
						})
					})
				})
			})
		}, kit.DialogOptions{Close: closeDialog})
	})
}
