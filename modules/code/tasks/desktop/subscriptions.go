package desktop

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (b *boardView) subscriptions(contact string) []service.ProjectSource {
	st := b.snapshot()
	leads := map[protocol.ProjectID]string{}
	for _, ch := range st.Charters {
		leads[ch.Project] = service.NormalizeContactKey(ch.Lead)
	}
	var out []service.ProjectSource
	for _, src := range st.Sources {
		if src.Kind.Polled() && cmp.Or(src.SubscriptionContact, leads[src.Project]) == contact {
			out = append(out, src)
		}
	}
	return out
}

func (b *boardView) subscriptionRow(c *ui.Context, contact string, src service.ProjectSource, canWrite bool) {
	pal := theme.Of(c)
	target := engineeringSourceTarget(src)
	name := cmp.Or(src.Name, target, b.projectName(src.Project), src.Kind.Provider())
	editLabel := i18n.T(c, "tasks_subscription_edit")
	edit := func() {
		d := sourcesDialogOf(c)
		*d = sourcesDialogState{lastSeq: d.lastSeq, open: true, contact: contact, project: src.Project}
		d.startEdit(src)
		b.connectorAccounts(true)
	}
	kit.InspectorStatusRow(c, "issue-source-"+src.ID, name, editLabel, false, edit, func() {
		tone := pal.Success
		if !src.Enabled {
			tone = pal.SecondaryInk()
		} else if src.Cursor.LastError != "" {
			tone = pal.Warning
		}
		ui.Icon(c, icons.Inbox).FontSize(16).TextColor(tone)
		label := ui.Text(c, name).Grow(1).MinWidth(0).FontSize(kit.RowFont).TextColor(pal.Foreground).SingleLine().Ellipsis("…")
		kit.Tooltip(c, label, strings.TrimSpace(b.projectName(src.Project)+"  "+target+"  "+src.Cursor.LastError))
	}, func() {
		status := engineeringSourceLabel(c, src.Kind)
		if !src.Enabled {
			status = i18n.T(c, "tasks_paused")
		}
		ui.Text(c, status).FontSize(kit.RowFont).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…").MaxWidth(124)
	}, func(m *kit.Menu) {
		if m.Item(editLabel).Chosen() {
			edit()
		}
		if m.Item(i18n.T(c, "tasks_sources_poll_now")).Disabled(!canWrite).Chosen() {
			template := i18n.T(c, "tasks_sources_polled", "count", "__COUNT__")
			b.pollEngineeringSources(src.Project, src.ID, func(count int, err error) {
				if err != nil {
					b.postFailedToast(err.Error())
					return
				}
				b.postToast(kit.Done, strings.ReplaceAll(template, "__COUNT__", fmt.Sprint(count)))
			})
		}
		toggle := i18n.T(c, "tasks_subscription_pause")
		if !src.Enabled {
			toggle = i18n.T(c, "tasks_subscription_resume")
		}
		finish := func(err error) {
			if err != nil {
				b.postFailedToast(err.Error())
			}
		}
		if m.Item(toggle).Disabled(!canWrite).Chosen() {
			next := src
			next.Enabled = !src.Enabled
			next.SubscriptionContact = contact
			b.saveEngineeringSource(next, src.Revision, finish)
		}
		m.Separator()
		if m.Item(i18n.T(c, "tasks_subscription_remove")).Danger().Disabled(!canWrite).Chosen() {
			b.deleteEngineeringSource(src.Project, src.ID, src.Revision, finish)
		}
	})
}
