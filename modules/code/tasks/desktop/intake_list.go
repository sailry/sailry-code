//go:build !mygo1

package desktop

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (v *intakeWindow) intakeFilters(c *ui.Context) {
	searchWidth, ownerWidth := float32(180), float32(142)
	if v.tab == sourcesTab {
		searchWidth, ownerWidth = 220, 190
	}
	search := i18n.T(c, "tasks_queue_search")
	ui.TextInput(c.Key("search"), &v.query).Label(search).Placeholder(search).Width(searchWidth).MinWidth(0).Shrink(1)
	label := i18n.T(c, "tasks_queue_all_contacts")
	opts := append([]kit.SelectOption{{Label: label}}, v.b.contactOptions(c)...)
	owner, _ := kit.SelectField(c.Key("owner"), "intake-contact", &v.filterOwner, kit.SelectProps{Label: label, Options: opts, Placeholder: label})
	owner.Width(ownerWidth).MinWidth(0).Shrink(1)
	if v.tab == sourcesTab {
		return
	}
	label = i18n.T(c, "tasks_queue_all_sources")
	_, sources := v.b.intakeData(sourcesTab)
	opts = []kit.SelectOption{{Label: label}}
	for _, r := range sources {
		opts = append(opts, kit.SelectOption{Label: r.title, Value: r.key})
	}
	source, _ := kit.SelectField(c.Key("source"), "intake-source", &v.filterSource, kit.SelectProps{Label: label, Options: opts, Placeholder: label})
	source.Width(142).MinWidth(0).Shrink(1)
}

func (v *intakeWindow) render(c *ui.Context) {
	pal := theme.Of(c)
	if v.copyResult != "" {
		outcome := kit.Done
		if v.copyResult == "tasks_inbox_copy_failed" {
			outcome = kit.Failed
		}
		kit.Toast(c, outcome, i18n.T(c, v.copyResult))
		v.copyResult = ""
	}
	if v.reporting() {
		v.loadReports(c)
	}
	ui.Column(c.Key("intake")).Fill().MinWidth(0).Children(func() {
		toolbar := ui.Row(c.Key("toolbar")).FillWidth().PaddingX(kit.PanelInset).Height(52).Gap(6).AlignItems(ui.Center)
		toolbar.Children(func() {
			if v.tab == sourcesTab {
				ui.Text(c, i18n.T(c, sourcesTab)).FontSize(kit.RowFont).TextColor(pal.Foreground)
				ui.Spacer(c)
				v.intakeFilters(c)
				kit.IconButton(c.Key("add-source"), icons.Plus, i18n.T(c, "tasks_sources_add"), 32, false).Shrink(0).Disabled(!v.b.canWriteTasks()).OnClick(func() { v.b.editSource(c, nil, v.filterOwner) })
				return
			} else {
				tabs := []string{pendingTab, confirmTab, processedTab}
				if v.reporting() {
					tabs = []string{plansTab, deliveriesTab}
				}
				for _, key := range tabs {
					label := i18n.T(c, key)
					visible := label
					if toolbar.Bounds().W < 700 {
						switch key {
						case pendingTab:
							visible = i18n.T(c, "tasks_tab_triage")
						case confirmTab:
							visible = i18n.T(c, "tasks_tab_review")
						case processedTab:
							visible = i18n.T(c, "tasks_tab_history")
						}
					}
					ink := pal.MutedForeground
					if v.tab == key {
						ink = pal.Foreground
					}
					tab := ui.ButtonBase(c.Key(key)).Label(label).Height(52).PaddingX(6).MinWidth(0).Shrink(1).Cursor(ui.CursorPointer).OnClick(func() { v.switchTab(key) })
					tab.Children(func() {
						ui.Column(c).Height(52).Children(func() {
							ui.Row(c).Grow(1).AlignItems(ui.Center).Children(func() { ui.Text(c, visible).FontSize(kit.RowFont).TextColor(ink).SingleLine().Ellipsis("…") })
							if v.tab != key {
								ink = ink.Alpha(0)
							}
							ui.Box(c).FillWidth().Height(2).Radius(1).Background(ink)
						})
					})
				}
			}
			ui.Spacer(c)
			if v.reporting() {
				v.reportControls(c, toolbar.Bounds().W)
			} else {
				v.intakeFilters(c)
			}
		})
		if v.reporting() && toolbar.Bounds().W < 540 {
			ui.Row(c.Key("report-filters")).FillWidth().Padding(8, kit.PanelInset, 10, kit.PanelInset).Gap(6).AlignItems(ui.Center).Children(func() { v.reportFilters(c) })
		}
		ui.Box(c).Height(1).MarginX(kit.PanelInset).Background(pal.Separator())
		v.choose(c)
		if v.reporting() && v.reports.problem != "" {
			ui.Text(c, v.reports.problem).FontSize(kit.RowFont).TextColor(pal.Danger).Padding(kit.PanelInset).FillWidth()
		}
		if v.reporting() && v.reports.loading && len(v.rows) == 0 {
			ui.Box(c).FillWidth().Grow(1).Center().Children(func() { kit.Loader(c, 22) })
		} else if len(v.rows) == 0 {
			label, icon := "tasks_queue_empty", icons.Inbox
			if v.query != "" || v.filterOwner != "" || v.filterSource != "" {
				label, icon = "tasks_queue_no_matches", icons.Search
			} else {
				switch v.tab {
				case plansTab:
					label, icon = "tasks_plans_empty", icons.Clock
				case deliveriesTab:
					label, icon = "tasks_deliveries_empty", icons.FileText
				case pendingTab:
					label = "tasks_queue_clear"
				case confirmTab:
					label, icon = "tasks_queue_no_review", icons.CircleCheck
				case processedTab:
					label, icon = "tasks_queue_history", icons.ListChecks
				case sourcesTab:
					label, icon = "tasks_subscription_empty", icons.Plug
				}
			}
			result := kit.ResultProps{Icon: icon, Title: i18n.T(c, label)}
			if label == "tasks_plans_empty" && v.reports.problem == "" {
				result.Extra = func() {
					kit.Secondary(c.Key("create-first"), i18n.T(c, "tasks_plan_new")).Disabled(v.reports.busy || !v.b.canWriteTasks()).OnClick(func() { v.newReport(c) })
				}
			}
			kit.Result(c.Key("empty"), result).FillWidth().Grow(1).Justify(ui.Center)
		} else {
			now := time.Now()
			today, yesterday := dayKey(now.UnixMilli()), dayKey(now.AddDate(0, 0, -1).UnixMilli())
			v.list.Key = v.listKey
			wrap := ui.Column(c.Key(v.tab)).FillWidth().Grow(1).MinHeight(0)
			wrap.Children(func() {
				parent := wrap.Bounds().W
				ui.List(c.Key("rows"), &v.list, len(v.display), func(i int) {
					idx := v.display[i]
					divider := idx >= 0 && i+1 < len(v.display) && v.display[i+1] >= 0 && !v.picked(v.rows[v.display[i+1]].key)
					bottom := float32(2)
					if divider {
						bottom--
					}
					ui.Column(c.Key("content")).FillWidth().Padding(0, 0, bottom, 0).Children(func() {
						if idx >= 0 {
							v.row(c, v.rows[idx], parent)
							if divider {
								ui.Box(c.Key("divider")).Height(1).Margin(0, 8, 0, 54).Background(pal.Separator())
							}
							return
						}
						day := v.rows[^idx].day
						name := day
						if day == today {
							name = i18n.T(c, "tasks_queue_today")
						} else if day == yesterday {
							name = i18n.T(c, "tasks_queue_yesterday")
						}
						chev := icons.ChevronDown
						if v.folded[day] {
							chev = icons.ChevronRight
						}
						ui.ButtonBase(c.Key(day)).FillWidth().Height(40).Gap(6).PaddingX(12).Label(name).Expanded(!v.folded[day]).Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer).OnClick(func() { v.folded[day] = !v.folded[day]; v.groupsDirty = true }).Children(func() {
							ui.Icon(c, chev).FontSize(14).TextColor(pal.MutedForeground)
							ui.Text(c, name).FontSize(kit.RowFont).TextColor(pal.MutedForeground)
						})
					})
				}).Fill().Padding(8)
			})
		}
	})
	if v.tab == pendingTab && len(v.rows) > 0 && !c.FocusTakesText() && v.modal == 0 && len(v.selection.dismiss) == 0 && !promotionOf(c).open && !sourcesDialogOf(c).open {
		if c.Shortcut(ui.Cmd, ui.KeyA) || c.Shortcut(ui.Ctrl, ui.KeyA) {
			v.selectAll()
			c.Invalidate()
		}
		if v.selection.keys != nil && c.Shortcut(0, ui.KeyEscape) {
			v.selectOne(v.selected)
			c.Invalidate()
		}
	}
	v.confirmDismiss(c)
	v.renderTaskDialog(c)
	if v.reporting() {
		v.reportDialog(c)
		return
	}
	renderSourcesDialog(c, v.b, v.b.canWriteTasks())
	renderPromotion(c, v.b)
	if src := v.deleting; src != nil {
		open := true
		closeDialog := func() { v.deleting = nil }
		title := i18n.T(c, "tasks_remove_source")
		kit.Dialog(c.Key("delete-source"), &open, func() {
			kit.DialogHeader(c, title)
			ui.Text(c, feedLabel(src)).FontSize(kit.RowFont).FillWidth()
			ui.Text(c, i18n.T(c, "tasks_remove_hint")).FontSize(kit.RowFont).FillWidth().TextColor(pal.MutedForeground)
			kit.DialogFooter(c, func() {
				kit.Secondary(c.Key("cancel"), i18n.T(c, "tasks_charter_cancel")).OnClick(closeDialog)
				kit.PrimaryBusy(c.Key("confirm"), i18n.T(c, "tasks_sources_delete"), !v.b.canWriteTasks(), false).OnClick(func() {
					closeDialog()
					v.b.deleteEngineeringSource(src.Project, src.ID, src.Revision, v.b.intakeResult)
				})
			})
		}, kit.DialogOptions{Close: closeDialog}).Label(title).Width(420)
		if !open {
			closeDialog()
		}
	}
}

func (v *intakeWindow) renderTaskDialog(c *ui.Context) {
	if v.modal != 0 {
		open := true
		w, _ := c.Size()
		kit.Dialog(c.Key("intake-task"), &open, func() {
			renderTaskDetail(c, v.b, v.b.router, native.PanelTab{Kind: panelKindTaskDetail, ID: fmt.Sprintf("task:%d", v.modal)}, true)
		}, kit.DialogOptions{Bleed: true, Close: v.closeTask}).Width(min(w-48, taskDialogWidth)).Label(i18n.T(c, "tasks_detail_dialog"))
		if !open {
			v.closeTask()
		}
	}
}

func intakeTag(c *ui.Context, key string) {
	p := theme.Of(c)
	tone := p.SecondaryInk()
	switch key {
	case "tasks_delivery_sent", "tasks_queue_enabled", "tasks_queue_synced", "tasks_queue_accepted", processedTab:
		tone = p.Success
	case "tasks_queue_split", "tasks_queue_linked":
		tone = p.Info
	case "tasks_delivery_failed", "tasks_queue_failed", "tasks_queue_blocked":
		tone = p.Danger
	case "tasks_start_pending", "tasks_queue_authorize", "tasks_queue_review", "tasks_queue_decide", confirmTab:
		tone = p.Warning
	}
	kit.Tag(c, i18n.T(c, key)).Radius(5).Padding(1, 6).TextColor(tone).Background(tone.Alpha(.09)).Shrink(0)
}

func (v *intakeWindow) row(c *ui.Context, r intakeRow, width float32) {
	p := theme.Of(c)
	if r.tab == sourcesTab && v.b.sourcePolling(r.source) {
		r.status = "tasks_sync_busy"
	}
	label := i18n.T(c, r.status)
	name := feedLabel(r.feed)
	provider := ""
	if r.feed != nil {
		provider = r.feed.Kind.Provider()
		if r.feed.Kind == service.SourceKindBitable {
			provider = "feishu"
		}
		if r.tab == sourcesTab {
			name = engineeringSourceLabel(c, r.feed.Kind)
			if r.feed.Kind == service.SourceKindPlugin {
				name = r.feed.PackageID
			}
		}
	} else if r.feedback != nil {
		provider = r.feedback.Ref.Provider
		name = provider
	}
	if r.tab == sourcesTab && r.title == r.body {
		r.body = v.b.projectName(r.feed.Project)
	}
	if v.reporting() {
		name = r.source
	}
	meta, found := v.b.executorInfo(r.owner)
	titleColor := p.Foreground
	line := ui.ButtonBase(c.Key(r.key)).Label(strings.Join([]string{r.title, label, name, meta.Name}, " ")).FillWidth().MinWidth(0).Height(70).PaddingX(9).Gap(12).Radius(8).AlignItems(ui.Center).Cursor(ui.CursorPointer)
	if line.Clicked() {
		v.pick(r.key, line.ClickModifiers())
		if app := v.b.router.activeApp(); app != nil {
			app.RevealDetails()
		}
	}
	if r.feedback != nil || r.notice != nil {
		line.ContextMenu(func(m *ui.Menu) { v.inboxMenu(c, m, r) })
	}
	line.AccessSelected(v.picked(r.key))
	if v.picked(r.key) {
		line.Background(p.Primary.Alpha(.11))
		titleColor = p.Primary
	} else if line.Hovered() {
		line.Background(p.Hover)
	}
	line.Children(func() {
		ui.Box(c.Key("mark")).Size(34, 34).Radius(p.Radius).Background(p.Secondary).Center().Shrink(0).Children(func() {
			mark := icons.Brand(provider)
			if mark == nil {
				mark = icons.Plug
				if r.notice != nil {
					mark = icons.Tasks
					switch r.notice.Kind {
					case service.InboxReview:
						mark = icons.ListChecks
					case service.InboxApproval:
						mark = icons.Shield
					case service.InboxBlocked:
						mark = icons.TriangleAlert
					case service.InboxDecision:
						mark = icons.ShieldQuestion
					}
				}
			}
			if r.plan != nil {
				mark = icons.Clock
			} else if r.delivery != nil {
				mark = icons.FileText
			}
			ui.Icon(c, mark).FontSize(20).TextColor(p.Foreground)
		})
		ui.Column(c.Key("summary")).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, r.title).FillWidth().FontSize(kit.RowFont).TextColor(titleColor).SingleLine().Ellipsis("…")
			ui.Row(c).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(10).Children(func() {
				if r.status != pendingTab {
					intakeTag(c, r.status)
				}
				if r.feedback != nil {
					if width < 475 {
						name = ""
					}
					feedbackMetaRow(c.Key("feedback-meta"), feedbackPreview(c, *r.feedback, name), true)
					return
				}
				if name != "" && width >= 475 {
					ui.Text(c, name).FontSize(kit.RowFont).TextColor(p.MutedForeground).MaxWidthPercent(28).SingleLine().Ellipsis("…")
					if r.body != "" {
						ui.Box(c).Width(1).Height(13).Background(p.Input)
					}
				}
				if r.body != "" {
					body := strings.ReplaceAll(r.body, "\n", " ")
					if r.delivery != nil && r.delivery.State == "sent" {
						body = taskMarkdownPreview(r.body)
					}
					ui.Text(c, body).FontSize(kit.RowFont).TextColor(p.SecondaryInk()).Grow(1).Basis(0).MinWidth(0).SingleLine().Ellipsis("…")
				}
			})
		})
		ui.Column(c.Key("stamp")).AlignSelf(ui.Start).Margin(12, 0, 0, 0).AlignItems(ui.End).Gap(4).MaxWidthPercent(25).Children(func() {
			if r.at != 0 {
				stamp := time.UnixMilli(r.at).Format("15:04")
				if v.reporting() {
					stamp = reportStamp(r.at, r.plan)
				} else if v.tab == sourcesTab {
					stamp = i18n.Ago(c, time.UnixMilli(r.at), time.Now())
				}
				ui.Text(c, stamp).FontSize(kit.RowFont).TextColor(p.SecondaryInk()).SingleLine()
			}
			if found {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					renderExecutorAvatar(c, meta, 18)
					if width >= 760 || v.reporting() && width >= 470 {
						ui.Text(c, meta.Name).FontSize(kit.RowFont).TextColor(p.MutedForeground).MinWidth(0).SingleLine().Ellipsis("…")
					}
				})
			}
		})
	})
}

func (v *intakeWindow) details(c *ui.Context) {
	p := theme.Of(c)
	r := v.choose(c)
	if r == nil {
		return
	}
	if v.tab == pendingTab && len(v.selection.keys) > 1 {
		v.selectionDetails(c)
		return
	}
	if v.reporting() {
		v.reportDetails(c, r)
		return
	}
	b := v.b
	can := b.canWriteTasks()
	ui.Column(c.Key(r.key)).Fill().MinWidth(0).Children(func() {
		ui.Scroll(c.Key("content")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Padding(0, kit.PanelInset, kit.PanelInset, kit.PanelInset).Gap(14).Children(func() {
				ui.Row(c).FillWidth().Height(52).AlignItems(ui.Center).Gap(8).Children(func() {
					name := feedLabel(r.feed)
					if r.tab == sourcesTab {
						name = engineeringSourceLabel(c, r.feed.Kind)
					}
					if name == "" {
						name = i18n.T(c, "tasks_queue_detail")
					}
					ui.Text(c, name).FontSize(kit.RowFont).TextColor(p.MutedForeground).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
					if r.tab == sourcesTab && b.sourcePolling(r.source) {
						intakeTag(c, "tasks_sync_busy")
					} else {
						intakeTag(c, r.status)
					}
				})
				ui.Text(c, r.title).FontSize(kit.DialogTitleFont).TextColor(p.Foreground).FillWidth()
				if r.feedback == nil && r.body != "" && r.title != r.body {
					ui.Text(c, r.body).FontSize(kit.RowFont).LineHeight(1.6).FillWidth().TextColor(p.Foreground)
				}
				field := func(label, value string) { feedbackField(c, i18n.T(c, label), value) }
				metadata := func() {
					if r.feedback != nil {
						field("tasks_queue_author", r.feedback.Author)
						field("tasks_queue_reference", cmp.Or(r.feedback.Ref.Key, r.feedback.Ref.ID))
					}
					if r.owner == service.LeadDefaultGroup {
						field("tasks_queue_owner", i18n.T(c, "tasks_queue_group"))
					} else if meta, ok := b.executorInfo(r.owner); ok {
						field("tasks_queue_owner", meta.Name)
					}
					var names []string
					if r.notice != nil && r.notice.SourceStart() {
						names = append(names, b.projectName(r.notice.Project))
					} else if r.feed != nil {
						for _, id := range r.feed.ExecutionProjects() {
							if name := b.projectName(id); name != "" {
								names = append(names, name)
							}
						}
					} else if r.feedback != nil {
						names = append(names, b.projectName(r.feedback.Project))
					} else if r.notice != nil {
						names = append(names, b.projectName(r.notice.Project))
					}
					if len(names) == 0 && r.feed != nil {
						names = append(names, i18n.T(c, "tasks_no_project"))
					}
					field("tasks_queue_scope", strings.Join(names, ", "))
					if r.at != 0 {
						field("tasks_queue_updated", time.UnixMilli(r.at).Format("2006-01-02 15:04"))
					}
				}
				if r.feedback != nil {
					renderFeedbackDocument(c, b.getServices(), *r.feedback, metadata)
				} else {
					metadata()
				}
				if r.tab == sourcesTab {
					src := *r.feed
					field("tasks_queue_plugin", src.PackageID)
					field("tasks_handling", modeLabel(c, src.Mode))
					field("tasks_instructions", src.Instructions)
					if src.Account != (protocol.ConnectorAccountID{}) {
						for _, acc := range b.connectorAccounts(false) {
							if src.Account == acc.ID {
								field("tasks_sources_account", cmp.Or(acc.Label, acc.Account))
								break
							}
						}
					}
					var feeds, actions []string
					if src.IncludeIssues {
						feeds = append(feeds, "Issues")
					}
					if src.IncludePRs {
						label := "Pull requests"
						if src.Kind == service.SourceKindGitLabProject {
							label = "Merge requests"
						}
						feeds = append(feeds, label)
					}
					if src.IncludeCI {
						feeds = append(feeds, i18n.T(c, "tasks_sources_ci"))
					}
					field("tasks_sources_feeds", strings.Join(feeds, ", "))
					field("tasks_sources_branch", src.Branch)
					field("tasks_table_field", src.ResultField)
					if src.TwoWay.CommentOnDelivered {
						actions = append(actions, i18n.T(c, "tasks_sources_two_way_delivered"))
					}
					if src.TwoWay.CommentOnDone {
						actions = append(actions, i18n.T(c, "tasks_sources_two_way_done"))
					}
					if src.TwoWay.CloseIssueOnDone {
						actions = append(actions, i18n.T(c, "tasks_sources_two_way_close"))
					}
					field("tasks_sources_writeback", cmp.Or(strings.Join(actions, "\n"), i18n.T(c, "tasks_sources_off")))
					if src.Cursor.LastError != "" {
						ui.Text(c, src.Cursor.LastError).FontSize(kit.RowFont).TextColor(p.Danger).FillWidth()
					}
				}
				for _, it := range r.linkedTasks() {
					text := fmt.Sprintf("#T-%d  %s", it.ID, it.Title)
					kit.InspectorButton(c.Key(it.ID), text).OnClick(func() { v.modal = it.ID }).Children(func() {
						ui.Text(c, text).FontSize(kit.RowFont).TextColor(p.Primary).SingleLine().Ellipsis("…").MinWidth(0).Grow(1)
					})
				}
			})
		})
		if r.tab != sourcesTab && r.tab != pendingTab && r.task == nil && r.notice == nil {
			return
		}
		ui.Box(c).Height(1).MarginX(kit.PanelInset).Background(p.Separator())
		footer := taskActions(c).Padding(kit.PanelInset)
		footer.Children(func() {
			switch {
			case r.tab == sourcesTab:
				src := *r.feed
				kit.IconButton(c.Key("delete"), icons.Trash, i18n.T(c, "tasks_sources_delete"), 32, false).Disabled(!can).OnClick(func() { v.deleting = r.feed })
				ui.Spacer(c)
				kit.IconButton(c.Key("edit"), icons.Pencil, i18n.T(c, "tasks_subscription_edit"), 32, false).Disabled(!can).OnClick(func() { v.b.editSource(c, r.feed, "") })
				if src.Kind == service.SourceKindWebhook {
					kit.IconButton(c.Key("copy-url"), icons.Copy, i18n.T(c, "tasks_hook_copy"), 32, false).Disabled(!can || !src.Enabled).OnClick(func() { b.copyWebhook(src.ID, i18n.T(c, "tasks_hook_unavailable")) })
				}
				if src.Kind.Polled() {
					if b.sourcePolling(src.ID) {
						kit.BusyAction(c.Key("sync"), i18n.T(c, "tasks_sync_busy")).Size(32, 32)
					} else {
						kit.IconButton(c.Key("sync"), icons.RotateCw, i18n.T(c, "tasks_sources_poll_now"), 32, false).Disabled(!can || !src.Enabled).OnClick(func() { b.syncSource(src) })
					}
				}
				ico, name := icons.Play, "tasks_subscription_resume"
				if src.Enabled {
					ico, name = icons.Square, "tasks_subscription_pause"
				}
				kit.IconButton(c.Key("toggle"), ico, i18n.T(c, name), 32, false).Disabled(!can).OnClick(func() {
					src.Enabled = !src.Enabled
					b.saveEngineeringSource(src, src.Revision, func(_ service.ProjectSource, err error) { b.intakeResult(err) })
				})
				kit.IconButton(c.Key("view"), icons.Inbox, i18n.T(c, "tasks_feedback_view"), 32, false).OnClick(func() {
					v.filterSource = r.source
					v.filterOwner = ""
					v.query = ""
					for _, tab := range []string{pendingTab, confirmTab, processedTab} {
						v.switchTab(tab)
						if v.choose(c) != nil {
							return
						}
					}
					v.switchTab(pendingTab)
				})
			case r.tab == pendingTab:
				t := *r.feedback
				kit.IconButton(c.Key("dismiss"), icons.CircleX, i18n.T(c, "tasks_feedback_dismiss"), 32, false).Disabled(!can).OnClick(func() { b.dismissTriage(t.Project, t.ID, b.intakeResult) })
				kit.IconButton(c.Key("link"), icons.ListChecks, i18n.T(c, "tasks_queue_link"), 32, false).Disabled(!can).OnClick(func() { b.beginPromotion(c, t, true) })
				kit.PrimaryBusy(c.Key("convert"), i18n.T(c, "tasks_feedback_promote"), !can, false).OnClick(func() { b.beginPromotion(c, t, false) })
			case r.notice != nil && r.notice.SourceStart():
				v.noticeAction(c, *r.notice, can)
			case r.task != nil:
				if r.tab == confirmTab && r.task.NeedsOwnerReview() {
					if label, act := taskReviewAction(c, footer, b, *r.task, can); act != nil {
						kit.IconButton(c.Key("task"), icons.ListChecks, i18n.T(c, "tasks_menu_open"), 32, false).OnClick(func() { v.modal = r.task.ID })
						kit.PrimaryBusy(c.Key("review"), label, !can, b.reviewActionPending(r.task.ID)).OnClick(act)
						return
					}
				}
				kit.PrimaryBusy(c.Key("task"), i18n.T(c, "tasks_menu_open"), false, false).OnClick(func() { v.modal = r.task.ID })
			case r.notice != nil:
				v.noticeAction(c, *r.notice, can)
			}
		})
	})
}

func (b *boardView) intakeResult(err error) {
	if err != nil {
		b.postFailedToast(err.Error())
	}
}
