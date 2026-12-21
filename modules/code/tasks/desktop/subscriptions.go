package desktop

import (
	"cmp"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func (b *boardView) subscriptions(contact string) []service.ProjectSource {
	st := b.snapshot()
	var out []service.ProjectSource
	for _, src := range st.Sources {
		if src.TaskSource() && src.SubscriptionContact == contact {
			out = append(out, src)
		}
	}
	return out
}

func (b *boardView) subscriptionRow(c *ui.Context, src service.ProjectSource, canWrite bool) {
	projection := b.observe(c)
	pal := theme.Of(c)
	target := engineeringSourceTarget(src)
	name := cmp.Or(src.Name, target, b.projectName(src.Project), src.Kind.Provider())
	editLabel := i18n.T(c, "tasks_subscription_edit")
	edit := func() { b.editSource(c, &src, "") }
	kit.InspectorStatusRow(c, "issue-source-"+src.ID, name, editLabel, false, edit, func() {
		tone := pal.Success
		if !src.Enabled {
			tone = pal.SecondaryInk()
		} else if src.Cursor.LastError != "" {
			tone = pal.Warning
		}
		ui.Icon(icons.Inbox).Style(style.FontSize(16), style.TextColor(tone))
		label := ui.Text(name).Style(style.Grow(1), style.MinWidth(0), style.FontSize(kit.RowFont), style.TextColor(pal.Foreground), style.SingleLine(true), style.Ellipsis("…"))
		kit.Tooltip(c, label, strings.TrimSpace(b.projectName(src.Project)+"  "+target+"  "+src.Cursor.LastError))
	}, func() {
		ui.Dynamic(func() {
			projection.polling.read()
			if b.sourcePolling(src.ID) {
				kit.Loader(c, 16)
				return
			}
			status := engineeringSourceLabel(c, src.Kind)
			if !src.Enabled {
				status = i18n.T(c, "tasks_paused")
			}
			ui.Text(status).Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(124))
		})
	}, func(m *kit.Menu) {
		canWrite := canWrite && b.canWriteTasks()
		if m.Item(editLabel).Chosen() {
			edit()
		}
		if src.Kind.Polled() && m.Item(i18n.T(c, "tasks_sources_poll_now")).Disabled(!canWrite || !src.Enabled || b.sourcePolling(src.ID)).Chosen() {
			b.syncSource(src)
		}
		toggle := i18n.T(c, "tasks_subscription_pause")
		if !src.Enabled {
			toggle = i18n.T(c, "tasks_subscription_resume")
		}
		finish := func(err error) {
			if err != nil {
				kit.Toast(c, kit.Failed, err.Error())
			}
		}
		if m.Item(toggle).Disabled(!canWrite).Chosen() {
			next := src
			next.Enabled = !src.Enabled
			b.saveEngineeringSource(c, next, src.Revision, func(_ service.ProjectSource, err error) { finish(err) })
		}
		m.Separator()
		if m.Item(i18n.T(c, "tasks_subscription_remove")).Danger().Disabled(!canWrite).Chosen() {
			b.deleteEngineeringSource(c, src.Project, src.ID, src.Revision, finish)
		}
	})
}
