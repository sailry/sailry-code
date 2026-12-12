package desktop

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (d *charterDialogState) startBatch(lead, name string, projects []projectNavRow) {
	*d = charterDialogState{open: true, lastSeq: d.lastSeq, lead: lead, contactName: name, batch: slices.Clone(projects), selected: make(map[protocol.ProjectID]bool), briefDays: [7]bool{true, true, true, true, true}, briefHour: 9, briefMinute: 30, heartbeat: 30}
}

func (d *charterDialogState) apply(ch service.Charter) service.Charter {
	if d.batch != nil {
		ch.InspectionPaused = false
	} else if ch.Project == d.project {
		ch.AcceptanceCommands = d.acceptanceCommands
	}
	ch.Lead = d.lead
	ch.Brief = d.buildBrief()
	ch.Heartbeat = d.heartbeat
	return ch
}

func (d *charterDialogState) setChecked(id protocol.ProjectID, checked bool) {
	if checked {
		d.selected[id] = true
	} else {
		delete(d.selected, id)
	}
}

func (d *charterDialogState) filteredProjects() []projectNavRow {
	query := strings.ToLower(strings.TrimSpace(d.query))
	var visible []projectNavRow
	for _, row := range d.batch {
		if strings.Contains(strings.ToLower(row.Name), query) {
			visible = append(visible, row)
		}
	}
	return visible
}

func (d *charterDialogState) renderProjects(c *ui.Context, b *boardView, locked bool) {
	pal := theme.Of(c)
	label := i18n.T(c, "tasks_inspection_search")
	open := true
	ui.Column(c.Key("projects")).FillWidth().Gap(6).Children(func() {
		visible := d.filteredProjects()
		all := len(visible) > 0
		for _, project := range visible {
			all = all && d.selected[project.ProjectID]
		}
		ui.Row(c.Key("all")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, i18n.T(c, "tasks_inspection_pick")).FontSize(kit.RowFont).TextColor(pal.Foreground)
			kit.Tag(c, i18n.T(c, "tasks_inspection_selected", "count", len(d.selected)))
			ui.Spacer(c)
			action := i18n.T(c, "tasks_inspection_all")
			if all {
				action = i18n.T(c, "tasks_inspection_deselect")
			}
			kit.Ghost(c.Key("all"), action, false).Height(28).Disabled(locked || len(visible) == 0).OnClick(func() {
				for _, row := range visible {
					d.setChecked(row.ProjectID, !all)
				}
			}).Children(func() { ui.Text(c, action).FontSize(kit.RowFont).TextColor(pal.Primary) })
		})
		kit.SidebarSearch(c.Key("search"), &d.query, &open, label, label, i18n.T(c, "tasks_inspection_clear"))
		if len(visible) == 0 {
			kit.SidebarEmptyRow(c, i18n.T(c, "tasks_inspection_none"))
		}
		ui.Scroll(c.Key("choices")).FillWidth().Height(float32(min(len(visible), 4) * 36)).Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				for _, project := range visible {
					ui.Row(c.Key(project.ProjectID.String())).FillWidth().Height(36).AlignItems(ui.Center).Gap(8).Children(func() {
						checked := d.selected[project.ProjectID]
						if ui.Checkbox(c.Key("project"), &checked, project.Name).Disabled(locked).Grow(1).MinWidth(0).Changed() {
							d.setChecked(project.ProjectID, checked)
						}
						lead := project.Charter.Lead
						if lead == d.lead {
							kit.Tag(c, i18n.T(c, "tasks_inspection_current"))
						} else if lead != "" && lead != service.LeadBot {
							info, _ := b.executorInfo(lead)
							ui.Text(c, cmp.Or(info.Name, i18n.T(c, "tasks_inspection_assigned"))).MaxWidth(160).SingleLine().Ellipsis("…").FontSize(kit.RowFont).TextColor(pal.MutedForeground)
						}
					})
				}
			})
		})
		for _, row := range d.batch {
			if d.selected[row.ProjectID] && row.Charter.Lead != "" && row.Charter.Lead != service.LeadBot && row.Charter.Lead != d.lead {
				ui.Text(c, i18n.T(c, "tasks_inspection_transfer", "name", d.contactName)).FillWidth().FontSize(kit.RowFont).TextColor(pal.Warning)
				break
			}
		}
		ui.Divider(c).FillWidth().Background(pal.Separator())
	})
}

// Snapshot drafts on the UI thread. Each save uses the revision shown when
// the picker opened. Retrying a partial batch must skip completed writes.
func (d *charterDialogState) saveBatch(b *boardView, done func(error)) {
	var drafts []projectNavRow
	for _, p := range d.batch {
		if d.selected[p.ProjectID] {
			p.Charter = d.apply(p.Charter)
			drafts = append(drafts, p)
		}
	}
	saved := make(map[protocol.ProjectID]bool)
	var retry service.Charter
	b.runAsyncMutation(func(services view.Services) error {
		for _, p := range drafts {
			ch, err := saveCharterWith(services, p.Charter, p.Charter.Revision)
			if err != nil {
				// The node can persist the charter before scheduling fails.
				retry = ch
				return fmt.Errorf("%s: %w", p.Name, err)
			}
			saved[p.ProjectID] = true
		}
		return nil
	}, func(err error) {
		if retry.Revision != 0 {
			for i := range d.batch {
				if d.batch[i].ProjectID == retry.Project {
					d.batch[i].Charter = retry
				}
			}
		}
		for id := range saved {
			delete(d.selected, id)
		}
		d.batch = slices.DeleteFunc(d.batch, func(row projectNavRow) bool { return saved[row.ProjectID] })
		done(err)
	})
}
