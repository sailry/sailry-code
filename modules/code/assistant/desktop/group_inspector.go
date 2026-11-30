package desktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func sourceMoreMenu(c *ui.Context, id string, disabled bool, items func(*kit.Menu)) {
	kit.MenuButton(c.Key("more"), "assistant-more-"+id, func(b ui.Element) {
		kit.IconLook(c, b.Disabled(disabled), icons.EllipsisVertical, i18n.T(c, "assistant_task_more"), "", 28, false)
	}, items, kit.MenuOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd})
}

func renderGroupRow(c *ui.Context, key, title string, tags []string, open func(), actions func()) {
	p := theme.Of(c)
	ui.Row(c.Key(key)).FillWidth().Padding(8, 10).AlignItems(ui.Center).Gap(6).Children(func() {
		inspectorRowBase(c, "body", title, open).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			ui.Column(c.Key("content")).FillWidth().Gap(4).MinWidth(0).Children(func() {
				ui.Text(c.Key("title"), title).FontSize(kit.RowFont).TextColor(p.Foreground).SingleLine().Ellipsis("…").FillWidth()
				kit.Tags(c.Key("tags"), tags...)
			})
		})
		if actions != nil {
			actions()
		}
	})
}

func channelLabel(c *ui.Context, s screen, src service.ProjectSource) string {
	if src.Kind == service.SourceKindChannel {
		return i18n.T(c, "assistant_channel_driver_"+src.Driver)
	}
	return pluginLabel(c, s, src.PackageID)
}

func renderChannelStatus(c *ui.Context, s screen, src service.ProjectSource) {
	connection := src.ID
	if src.Kind == service.SourceKindPlugin {
		if !slices.ContainsFunc(s.SourcePlugins, func(p workSourcePluginView) bool { return p.Package == src.PackageID && p.HasWebSocket }) {
			return
		}
		connection = src.WebSocketConnectionKey()
	}
	key, tone := "assistant_source_ws_disconnected", theme.Of(c).Description()
	var detail string
	for _, status := range s.SourceWSStatuses {
		if status.Package != src.ChannelKey() || status.ConnectionKey != connection {
			continue
		}
		if status.Connected {
			key, tone = "assistant_source_ws_connected", theme.Of(c).Success
		}
		detail = status.LastError
		break
	}
	hint := i18n.T(c, key)
	if detail != "" {
		hint += "\n" + detail
	}
	dot := ui.Box(c.Key("status")).Size(8, 8).Radius(4).Background(tone).Role(ui.RoleImage).Label(hint)
	kit.Tooltip(c, dot, hint)
}

func renderGroupChannels(c *ui.Context, s screen, row recipientRow, a screenActions) {
	d := channelUIOf(c)
	tasks := taskUIOf(c)
	var bound []service.ProjectSource
	for _, src := range s.Sources {
		if src.Kind.Channel() && src.TargetRecipient == row.Key {
			bound = append(bound, src)
		}
	}
	inspectorSection(c, "channels", i18n.T(c, "assistant_contact_channels"), func() {
		kit.Secondary(c.Key("add"), i18n.T(c, "assistant_channel_add")).Disabled(!s.CanWrite).OnClick(func() {
			d.edit(s, row.Key, service.ProjectSource{})
			if a.RefreshSourceAccounts != nil {
				a.RefreshSourceAccounts()
			}
		})
	}, func() {
		if len(bound) == 0 {
			switch {
			case s.SourceAccountsLoading:
				inspectorEmpty(c, i18n.T(c, "assistant_channel_loading"))
			case s.SourceAccountsError != "":
				inspectorEmpty(c, s.SourceAccountsError)
			case len(s.BuiltinDrivers) == 0 && len(s.SourcePlugins) == 0 && len(s.SourcePackages) == 0:
				inspectorEmpty(c, i18n.T(c, "assistant_channel_plugins_empty"))
				if a.OpenPluginMarket != nil {
					kit.Secondary(c.Key("market"), i18n.T(c, "assistant_channel_market")).OnClick(a.OpenPluginMarket)
				}
			default:
				inspectorEmpty(c, i18n.T(c, "assistant_channel_empty"))
			}
			return
		}
		inspectorGroup(c, "channels", func() {
			for _, src := range bound {
				var tags []string
				if src.Target != "" {
					tags = append(tags, src.Target)
				} else {
					for _, k := range []string{"bot_id", "app_id"} {
						if id := strings.TrimSpace(src.Config[k]); id != "" {
							tags = append(tags, id)
							break
						}
					}
				}
				if src.Project != (protocol.ProjectID{}) {
					if name := screenProjectName(s, src.Project); name != "" {
						tags = append(tags, name)
					}
				}
				if !src.Enabled {
					tags = append(tags, i18n.T(c, "assistant_source_disabled"))
				}
				edit := func() {
					d.edit(s, row.Key, src)
					if a.RefreshSourceAccounts != nil {
						a.RefreshSourceAccounts()
					}
				}
				renderGroupRow(c, src.ID, channelLabel(c, s, src), tags, nil, func() {
					if src.Enabled {
						renderChannelStatus(c, s, src)
					}
					sourceMoreMenu(c, src.ID, !s.CanWrite, func(m *kit.Menu) {
						if m.Item(i18n.T(c, "assistant_task_edit")).Chosen() {
							edit()
						}
						m.Separator()
						if m.Item(i18n.T(c, "assistant_source_delete")).Chosen() {
							target := src
							d.host, d.lifetime = s.Host, s.PageLifetime
							d.deleting = &target
						}
					})
				})
			}
		})
	})
	if src := d.deleting; src != nil && src.TargetRecipient == row.Key && d.host == s.Host && d.lifetime == s.PageLifetime {
		open := true
		choice := kit.Confirm(c.Key("confirm"), &open, kit.Confirmation{Title: i18n.T(c, "assistant_source_delete_title"),
			Message: i18n.T(c, "assistant_source_delete_message", "source", sourceDisplayTarget(*src)),
			Buttons: []string{i18n.T(c, "assistant_group_cancel"), i18n.T(c, "assistant_source_delete_confirm")}, Cancel: 0, Default: 0, Destructive: []int{1}})
		if choice == 1 && s.CanWrite && a.DeleteProjectSource != nil {
			a.DeleteProjectSource(src.Project, src.ID, src.Revision, func(err error) {
				if err == nil && a.RefreshSourceAccounts != nil {
					a.RefreshSourceAccounts()
				}
				tasks.finish(c, err, i18n.T(c, "assistant_source_deleted"))
			})
		}
		if choice >= 0 || !open {
			d.deleting = nil
		}
	}
}

func renderGroupProjects(c *ui.Context, s screen, row recipientRow, a screenActions) {
	tasks := taskUIOf(c)
	save := func(ch service.Charter, lead string) {
		if !s.CanWrite || a.SaveCharter == nil {
			return
		}
		ch.Lead = lead
		a.SaveCharter(s.Host, ch, ch.Revision, func(err error) { tasks.finish(c, err, i18n.T(c, "assistant_charter_saved")) })
	}
	inspectorSection(c, "responsible-projects", i18n.T(c, "assistant_group_projects"), func() {
		label := i18n.T(c, "assistant_group_bind_project")
		kit.MenuButton(c.Key("bind"), "assistant-bind-"+row.Key, func(b ui.Element) {
			kit.SecondaryLook(c, b.Label(label)).Disabled(!s.CanWrite || !slices.ContainsFunc(s.CharterProjects, func(p projectNavRow) bool { return p.Charter.Lead != row.Key })).Children(func() {
				ui.Text(c, label).FontSize(kit.CaptionFont).TextColor(theme.Of(c).Foreground).SingleLine()
			})
		}, func(m *kit.Menu) {
			for _, p := range s.CharterProjects {
				if p.Charter.Lead != row.Key && m.Item(p.Name).Chosen() {
					save(p.Charter, row.Key)
				}
			}
		}, kit.MenuOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd, MaxHeight: 320})
	}, func() {
		found := false
		for _, p := range s.CharterProjects {
			if p.Charter.Lead != row.Key {
				continue
			}
			found = true
			tags := []string{}
			for _, src := range s.Sources {
				if src.Project == p.ProjectID && src.Enabled && src.TargetRecipient == "" {
					label := sourceKindLabel(c, src.Kind)
					if src.Kind == service.SourceKindPlugin {
						label = pluginLabel(c, s, src.PackageID)
					}
					if !slices.Contains(tags, label) {
						tags = append(tags, label)
					}
				}
			}
			state := "assistant_group_checks_off"
			if p.Charter.HeartbeatEnabled() {
				state = "assistant_group_checks_on"
			}
			tags = append(tags, i18n.T(c, state))
			open := func() {
				if a.OpenCharterDialog != nil {
					a.OpenCharterDialog(p.ProjectID)
				}
			}
			renderGroupRow(c, p.ProjectID.String(), p.Name, tags, open, func() {
				sourceMoreMenu(c, p.ProjectID.String(), false, func(m *kit.Menu) {
					if m.Item(i18n.T(c, "assistant_project_settings")).Chosen() {
						open()
					}
					if m.Item(i18n.T(c, "assistant_group_sources")).Chosen() && a.OpenSourcesDialog != nil {
						a.OpenSourcesDialog(p.ProjectID)
					}
					m.Separator()
					if m.Item(i18n.T(c, "assistant_group_unbind")).Disabled(!s.CanWrite).Chosen() {
						save(p.Charter, service.LeadBot)
					}
				})
			})
		}
		if !found {
			inspectorEmpty(c, i18n.T(c, "assistant_group_no_projects"))
		}
	})
}

func (p *workbench) groupWaiting(s screen, taskIDs map[uint64]bool) []inboxRow {
	projects := map[protocol.ProjectID]bool{}
	for _, ch := range s.Charters {
		if ch.Lead == s.Identity.Key {
			projects[ch.Project] = true
		}
	}
	triaged := map[uint64]bool{}
	var waiting []inboxRow
	for _, item := range p.triage {
		if item.Status != service.TriageOpen || !projects[item.Project] {
			continue
		}
		triaged[item.ID] = true
		waiting = append(waiting, inboxRow{InboxItem: service.InboxItem{Kind: service.InboxDecision, Title: item.Title, Project: item.Project, SourceID: item.SourceID, CreatedAt: item.UpdatedAt},
			FeedbackKey: fmt.Sprintf("issue-%s-%d", item.Project, item.ID), FeedbackProvider: item.Ref.Provider, ProjectName: p.projectNameFor(item.Project)})
	}
	for _, row := range s.Inbox {
		if row.remote() || row.TriageID != 0 && triaged[row.TriageID] {
			continue
		}
		if (row.SourceID != "" || strings.HasPrefix(row.Key, "source:")) && (projects[row.Project] || row.Recipient == s.Identity.Key) {
			row.FeedbackKey = row.Node.String() + "/" + inboxRowKey(row)
			waiting = append(waiting, row)
		} else if taskIDs[row.Item] {
			waiting = append(waiting, row)
		}
	}
	slices.SortStableFunc(waiting, compareInboxRows)
	return waiting
}

func groupFeedbackTags(c *ui.Context, s screen, row inboxRow) []string {
	label := row.FeedbackProvider
	for _, src := range s.Sources {
		if src.ID != row.SourceID {
			continue
		}
		label = sourceKindLabel(c, src.Kind)
		if src.Kind.Channel() {
			label = channelLabel(c, s, src)
		}
		break
	}
	var tags []string
	if label != "" {
		tags = append(tags, label)
	}
	if row.ProjectName != "" {
		tags = append(tags, row.ProjectName)
	}
	return tags
}
