package desktop

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (b *boardView) decorateSidebarItem(_ *ui.Context, contact bot.ContactView) bot.SidebarBadge {
	waitingCount, abnormal, running := b.contactCounts(contact.Node, contact.Key)
	return bot.SidebarBadge{
		WaitingCount: waitingCount,
		Running:      running > 0,
		Failed:       abnormal > 0,
	}
}

func (b *boardView) buildOverviewMeta(c *ui.Context, sctx bot.SlotContext) *bot.OverviewMeta {
	b.bindTaskContact(sctx)
	waitingCount, abnormal, running := b.contactCounts(sctx.Node, sctx.Contact.Key)
	attentionCount := waitingCount + abnormal
	badge := attentionCount
	if badge == 0 {
		badge = running
	}
	return &bot.OverviewMeta{
		Icon:       icons.Tasks,
		Active:     running > 0,
		Badge:      badge,
		Attention:  attentionCount > 0,
		EmptyLabel: i18n.T(c, "tasks_empty"),
	}
}

func (b *boardView) renderAboveChatChips(c *ui.Context, sctx bot.SlotContext) {
	b.bindTaskContact(sctx)
	// Mount inspector dialogs in the active chat window.
	renderCharterDialog(c, b, sctx.CanWrite)
	renderSourcesDialog(c, b, sctx.CanWrite)

	rows := b.contactTasks(sctx.Contact.Key)
	var preReviewing []service.Item
	for _, it := range rows.running {
		if b.itemIsPreReviewing(it) {
			preReviewing = append(preReviewing, it)
		}
	}
	for _, it := range rows.waiting {
		if b.itemIsPreReviewing(it) {
			preReviewing = append(preReviewing, it)
		}
	}
	if len(preReviewing) == 0 {
		return
	}
	pal := theme.Of(c)
	ui.Row(c.Key("pre-review-banner")).FillWidth().Wrap().Padding(8, 12).Margin(8, 12, 0, 12).
		Radius(pal.RadiusLg).Background(pal.Info.Alpha(0.06)).Border(1, pal.Info.Alpha(0.30)).
		Gap(8).AlignItems(ui.Center).Children(func() {
		kit.Loader(c, 12)
		for _, it := range preReviewing {
			item := it
			label := i18n.T(c, "tasks_pre_review_banner", "id", item.ID)
			title := strings.TrimSpace(item.Title)
			btn := ui.ButtonBase(c.Key(item.ID)).Label(label).Padding(2, 6).Radius(pal.Radius).
				Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer).
				OnClick(func() {
					if b.router != nil {
						b.router.openTask(item.ID)
					}
				})
			if btn.Hovered() {
				btn.Background(pal.Hover)
			}
			btn.Children(func() {
				ui.Text(c.Key("tag"), label).FontSize(kit.CaptionFont).TextColor(pal.Info).SingleLine()
				if title != "" {
					ui.Text(c.Key("t"), title).FontSize(kit.CaptionFont).TextColor(pal.Foreground.Alpha(0.86)).SingleLine().Ellipsis("…")
				}
			})
		}
	})
}

func inspectorHint(c *ui.Context, key string) {
	label := i18n.T(c, key)
	hint := ui.Text(c.Key("hint"), label).FontSize(kit.RowFont).TextColor(theme.Of(c).SecondaryInk()).SingleLine().Ellipsis("…").MinWidth(0).MaxWidthPercent(45).Shrink(1)
	kit.Tooltip(c, hint, label)
}

func inspectorAdd(c *ui.Context, label string, enabled bool, run func()) {
	button := ui.ButtonBase(c.Key("add")).Label(label).Disabled(!enabled).OnClick(run).Height(34).MarginStart(23).
		Gap(7).Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer).TextColor(theme.Of(c).Primary)
	if !enabled {
		button.TextColor(theme.Of(c).SecondaryInk())
	}
	button.Children(func() {
		ui.Icon(c, icons.Plus).FontSize(14).Shrink(0)
		ui.Text(c, label).FontSize(kit.RowFont).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
	})
}

func (b *boardView) buildInspectorSections(c *ui.Context, sctx bot.SlotContext) []bot.InspectorSection {
	b.bindTaskContact(sctx)
	key := cmp.Or(service.NormalizeContactKey(sctx.Contact.Key), sctx.Contact.Key)
	rows := b.contactTasks(key)
	tasks := rows.all
	active := len(tasks) - len(rows.done)
	all := b.charterProjects()
	var bound []projectNavRow
	for _, p := range all {
		if service.NormalizeContactKey(p.Charter.Lead) == key {
			bound = append(bound, p)
		}
	}
	subscriptions := b.subscriptions(key)
	issues := b.openIssues(key, protocol.ProjectID{})
	canInspect := sctx.CanWrite && len(all) > 0
	inspect := func(c *ui.Context) { charterDialogOf(c).startBatch(key, sctx.Contact.Name, all) }
	subscribe := func(c *ui.Context) {
		if len(all) == 0 {
			b.postFailedToast(i18n.T(c, "tasks_subscription_project_needed"))
			return
		}
		d := sourcesDialogOf(c)
		*d = sourcesDialogState{lastSeq: d.lastSeq, open: true, contact: key, project: all[0].ProjectID}
		d.startAdd()
		b.connectorAccounts(true)
	}
	feedback := func(c *ui.Context) { b.router.openFeedback(c, feedbackSelection{contact: key}) }
	return []bot.InspectorSection{
		{ID: "tasks", Title: i18n.T(c, "tasks_tab_tasks"), Order: 10, Empty: active == 0, Count: active, Badge: active,
			Actions: func(c *ui.Context, close func()) {
				if active == 0 {
					inspectorHint(c, "tasks_empty")
				}
				kit.IconButton(c.Key("timeline"), icons.Tasks, i18n.T(c, "tasks_view_timeline"), 30, false).OnClick(func() {
					if close != nil {
						close()
					}
					b.router.openTimeline(key, timelineFilterAll)
				})
			},
			Render: func(c *ui.Context, close func()) {
				if len(tasks) == 0 {
					ui.Text(c, i18n.T(c, "tasks_history_empty")).FontSize(kit.RowFont).TextColor(theme.Of(c).MutedForeground).LineHeight(1.7).PaddingStart(23).FillWidth()
					return
				}
				kit.InspectorList(c, len(tasks), 2, func(c *ui.Context, i int) {
					item := tasks[i]
					pal := theme.Of(c)
					label, tone, _ := taskStatus(c, b, item)
					if i < len(rows.waiting) && !item.NeedsOwnerAction() {
						tone = pal.Warning
						label = i18n.T(c, "tasks_waiting")
					}
					row := kit.InspectorButton(c.Key(item.ID), item.Title)
					row.OnClick(func() {
						if close != nil {
							close()
						}
						b.router.openTask(item.ID)
					})
					bindTaskContextMenu(c, row, b, b.router, item, &sctx, close)
					row.Children(func() {
						if item.Finished() {
							ui.Icon(c, icons.Tasks).FontSize(16).Shrink(0).TextColor(pal.MutedForeground)
						} else if b.itemIsBusy(item) {
							kit.Loader(c, 16)
						} else {
							ui.Box(c).Size(7, 7).MarginX(4).Radius(4).Background(tone).Shrink(0)
						}
						title := fmt.Sprintf("#T-%d  %s", item.ID, item.Title)
						name := ui.Text(c, title).FontSize(kit.RowFont).TextColor(pal.Foreground).SingleLine().Ellipsis("…").Grow(1).Basis(0).MinWidth(0)
						kit.Tooltip(c, name, title)
						status := ui.Text(c, label).FontSize(kit.RowFont).TextColor(pal.SecondaryInk()).SingleLine().MaxWidthPercent(46).Ellipsis("…").Shrink(0)
						kit.Tooltip(c, status, label)
					})
				})
			}},
		{ID: "projects", Title: i18n.T(c, "tasks_tab_projects"), Order: 30, Count: len(bound), Empty: len(bound) == 0,
			Actions: func(c *ui.Context, close func()) {
				if len(bound) == 0 {
					inspectorHint(c, "tasks_projects_empty")
				}
				kit.IconButton(c.Key("inspect"), icons.Plus, i18n.T(c, "tasks_bind_project"), 30, false).Disabled(!canInspect).OnClick(func() { inspect(c) })
			},
			Render: func(c *ui.Context, close func()) {
				if len(bound) == 0 {
					ui.Text(c, i18n.T(c, "tasks_inspection_setup")).FontSize(kit.RowFont).TextColor(theme.Of(c).MutedForeground).LineHeight(1.7).PaddingStart(23).FillWidth()
					inspectorAdd(c, i18n.T(c, "tasks_inspection_add"), canInspect, func() { inspect(c) })
					return
				}
				kit.InspectorList(c, len(bound), 2, func(c *ui.Context, i int) { b.inspectionRow(c, bound[i], sctx.CanWrite) })
			}},
		{ID: "subscriptions", Title: i18n.T(c, "tasks_project_sources"), Order: 50, Count: len(subscriptions), Empty: len(subscriptions) == 0,
			Actions: func(c *ui.Context, _ func()) {
				kit.IconButton(c.Key("add-source"), icons.Plus, i18n.T(c, "tasks_subscription_add"), 30, false).Disabled(!sctx.CanWrite).OnClick(func() { subscribe(c) })
			},
			Render: func(c *ui.Context, _ func()) {
				if len(subscriptions) == 0 {
					inspectorAdd(c, i18n.T(c, "tasks_subscription_choose"), sctx.CanWrite, func() { subscribe(c) })
					return
				}
				kit.InspectorList(c, len(subscriptions), 2, func(c *ui.Context, i int) { b.subscriptionRow(c, key, subscriptions[i], sctx.CanWrite) })
			}},
		{ID: "feedback", Title: i18n.T(c, "tasks_project_feedback"), Order: 60, Count: len(issues), Empty: len(issues) == 0,
			Actions: func(c *ui.Context, _ func()) {
				kit.IconButton(c.Key("view-feedback"), icons.Maximize, i18n.T(c, "tasks_feedback_all"), 30, false).OnClick(func() { feedback(c) })
			},
			Render: func(c *ui.Context, close func()) {
				if len(issues) == 0 {
					pal := theme.Of(c)
					label := i18n.T(c, "tasks_feedback_view")
					row := kit.InspectorButton(c.Key("feedback"), label).OnClick(func() { feedback(c) })
					row.Children(func() {
						ui.Icon(c, icons.Inbox).FontSize(16).TextColor(pal.MutedForeground).Shrink(0)
						ui.Text(c, label).Grow(1).MinWidth(0).FontSize(kit.RowFont).TextColor(pal.Foreground).SingleLine().Ellipsis("…")
						ui.Icon(c, icons.ChevronRight).FontSize(16).TextColor(pal.MutedForeground).Shrink(0)
					})
					return
				}
				kit.InspectorList(c, len(issues), 2, func(c *ui.Context, i int) {
					item := issues[i]
					b.issueRow(c, item, func() { b.router.openFeedback(c, feedbackSelection{contact: key, item: item.ID}) })
				})
			}},
	}
}

func (b *boardView) inspectionRow(c *ui.Context, project projectNavRow, canWrite bool) {
	pal := theme.Of(c)
	ch := project.Charter
	pid := project.ProjectID
	cfg := i18n.T(c, "tasks_project_configure")
	edit := func() { b.openCharterDialog(pid) }
	kit.InspectorStatusRow(c, "tasks-proj-more-"+pid.String(), project.Name, cfg, false, edit, func() {
		ui.Box(c).Size(22, 22).Shrink(0).Center().Children(func() {
			ui.Icon(c, icons.Folder).FontSize(18).TextColor(pal.MutedForeground)
		})
		name := ui.Text(c, project.Name).FontSize(kit.RowFont).TextColor(pal.Foreground).Grow(1).Basis(0).MinWidth(0).SingleLine().Ellipsis("…")
		kit.Tooltip(c, name, project.Name)
	}, func() {
		label := i18n.T(c, "tasks_inspection_paused")
		switch {
		case ch.InspectionPaused:
			label = i18n.T(c, "tasks_paused")
		case ch.HeartbeatEnabled():
			label = heartbeatIntervalLabel(c, ch.Heartbeat)
		case ch.Brief.Enabled:
			label = i18n.T(c, "tasks_report_brief")
		}
		rate := ui.Row(c.Key("rate")).AlignItems(ui.Center).Gap(7).MinWidth(0).Shrink(1).TextColor(pal.SecondaryInk())
		kit.Tooltip(c, rate, label)
		rate.Children(func() {
			if !ch.InspectionPaused && (ch.Heartbeat > 0 || ch.Brief.Enabled) {
				ui.Icon(c, icons.Clock).FontSize(15).Shrink(0)
			}
			ui.Text(c, label).FontSize(kit.RowFont).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		})
	}, func(m *kit.Menu) {
		if m.Item(cfg).Chosen() {
			edit()
		}
		toggle := i18n.T(c, "tasks_inspection_pause")
		if ch.InspectionPaused {
			toggle = i18n.T(c, "tasks_inspection_resume")
		}
		save := func(next service.Charter) {
			msg := i18n.T(c, "tasks_charter_saved")
			b.saveCharter(next, ch.Revision, func(err error) {
				if err != nil {
					b.postFailedToast(err.Error())
					return
				}
				b.postToast(kit.Done, msg)
			})
		}
		if m.Item(toggle).Disabled(!canWrite || ch.Heartbeat == 0 && !ch.Brief.Enabled).Chosen() {
			next := ch
			next.InspectionPaused = !ch.InspectionPaused
			save(next)
		}
		m.Separator()
		if m.Item(i18n.T(c, "tasks_unbind_project")).Disabled(!canWrite).Chosen() {
			next := ch
			next.Lead = service.LeadBot
			next.InspectionPaused = true
			save(next)
		}
	})
}

func renderTaskGroups(
	c *ui.Context,
	bv *boardView,
	router *taskLinkRouter,
	contactKey string,
	waiting, abnormal, running, recentDone []service.Item,
	sctx *bot.SlotContext,
	closePopover func(),
	showEmpty bool,
) bool {
	pal := theme.Of(c)
	openItem := func(it service.Item) {
		if closePopover != nil {
			closePopover()
		}
		if router != nil {
			router.openTask(it.ID)
		}
	}
	openTimeline := func(filter timelineFilter) {
		if closePopover != nil {
			closePopover()
		}
		if router != nil {
			router.openTimeline(contactKey, filter)
		}
	}

	renderGroup := func(key, heading string, tone ui.Color, filter timelineFilter, items []service.Item, detail func(service.Item) (string, int64)) {
		if len(items) == 0 {
			return
		}
		group := ui.Column(c.Key(key)).FillWidth().Padding(0, 0, 6, 0)
		open := ui.Local(group, "open", func() bool { return true })
		group.Children(func() {
			var parts ui.CollapsibleParts
			header := ui.Row(c.Key("head")).FillWidth().Height(30).Padding(0, 4, 0, 0).Radius(pal.Radius).AlignItems(ui.Center).Gap(2)
			headerHovered := header.Hovered()
			header.Children(func() {
				parts = ui.CollapsibleBase(c, open)
				parts.Trigger.Label(heading).Grow(1).Shrink(1).MinWidth(0).Height(30).Padding(0, 4, 0, 8).Gap(6).Radius(pal.Radius).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Children(func() {
					ui.Text(c.Key("title"), heading).FontSize(kit.RowFont).TextColor(pal.HeadingInk()).SingleLine().Shrink(1).MinWidth(0)
					ui.Box(c.Key("gap")).Grow(1)
				})
				jump := kit.IconButton(c.Key("timeline-jump"), icons.Tasks, i18n.T(c, "tasks_view_timeline"), 24, false).
					TextColor(pal.HeadingInk()).OnClick(func() { openTimeline(filter) })
				chevron := ui.ButtonBase(c.Key("chevron-btn")).Label(heading).Size(24, 24).Center().Radius(pal.Radius).Cursor(ui.CursorPointer).
					OnClick(func() { *open = !*open })
				if !headerHovered && !parts.Trigger.Hovered() && !jump.Hovered() && !chevron.Hovered() {
					jump.Opacity(0)
					if *open {
						chevron.Opacity(0)
					} else {
						chevron.Opacity(0.55)
					}
				}
				chevron.Children(func() {
					ui.Icon(c.Key("chevron"), icons.ChevronDown).FontSize(12).TextColor(pal.HeadingInk()).Rotate(-90 * (1 - parts.Progress()))
				})
			})
			parts.Panel(func() {
				ui.Column(c.Key("rows")).FillWidth().Gap(2).Children(func() {
					for _, it := range items {
						item := it
						row := ui.ButtonBase(c.Key(item.ID)).Label(item.Title).FillWidth().MinWidth(0).Padding(7, 8).Radius(pal.Radius).Gap(10).
							AlignItems(ui.Center).Cursor(ui.CursorPointer).OnClick(func() { openItem(item) })
						if row.Hovered() {
							row.Background(pal.Hover)
						}
						bindTaskContextMenu(c, row, bv, router, item, sctx, closePopover)
						row.Children(func() {
							ui.Row(c.Key("status-slot")).Size(14, 14).Center().Shrink(0).Children(func() {
								if filter == timelineFilterRunning && (bv.itemHasRunningSession(item) || item.PreReviewStatus == service.PreReviewPending) {
									kit.Loader(c, 12)
								} else if item.Status == service.Cancelled {
									ui.Icon(c, icons.CircleX).FontSize(14).TextColor(pal.SecondaryInk())
								} else {
									ui.Box(c.Key("dot")).Size(7, 7).Radius(3.5).Background(tone).Shrink(0)
								}
							})
							ui.Column(c.Key("lines")).Grow(1).Shrink(1).MinWidth(0).Gap(kit.TitleGap).Children(func() {
								ui.Row(c.Key("top")).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
									ui.Text(c.Key("t"), item.Title).FontSize(kit.RowFont).TextColor(pal.BodyInk()).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
									ui.Text(c.Key("id"), fmt.Sprintf("#%d", item.ID)).FontSize(kit.CaptionFont).FontFeatures("tnum").TextColor(pal.SecondaryInk()).SingleLine().Shrink(0)
								})
								note, at := detail(item)
								if note != "" {
									ui.Text(c.Key("note"), note).FontSize(kit.CaptionFont).TextColor(pal.SecondaryInk()).SingleLine().Ellipsis("…").FillWidth()
								}
								execKey := cmp.Or(item.ContactExecutor(), item.SourceGroup)
								execMeta, hasExec := bv.executorInfo(execKey)
								projName := bv.projectName(item.Project)
								if hasExec || projName != "" || at > 0 {
									ui.Row(c.Key("meta")).FillWidth().MinWidth(0).Gap(10).AlignItems(ui.Center).Children(func() {
										ui.Row(c.Key("left")).Grow(1).Shrink(1).MinWidth(0).Gap(10).AlignItems(ui.Center).Children(func() {
											if hasExec {
												ui.Row(c.Key("exec")).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
													renderExecutorAvatar(c, execMeta, 16)
													if execMeta.Name != "" {
														ui.Text(c, execMeta.Name).FontSize(kit.CaptionFont).TextColor(pal.SecondaryInk()).SingleLine()
													}
												})
											}
											if projName != "" {
												ui.Row(c.Key("proj")).Gap(4).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
													ui.Icon(c, icons.Folder).FontSize(12).TextColor(pal.SecondaryInk()).Shrink(0)
													ui.Text(c, projName).FontSize(kit.CaptionFont).TextColor(pal.SecondaryInk()).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
												})
											}
										})
										if stamp := kit.FormatTimestampMs(at); stamp != "" {
											ui.Text(c.Key("at"), stamp).FontSize(kit.CaptionFont).FontFeatures("tnum").TextColor(pal.SecondaryInk()).SingleLine().Shrink(0)
										}
									})
								}
							})
						})
					}
				})
			})
		})
	}

	renderGroup("waiting", i18n.T(c, "tasks_waiting"), pal.Warning, timelineFilterWaiting, waiting, func(it service.Item) (string, int64) {
		return cmp.Or(strings.TrimSpace(it.OwnerAsk), strings.TrimSpace(it.NeedsInput)), it.UpdatedAt
	})
	renderGroup("abnormal", i18n.T(c, "tasks_abnormal"), pal.Danger, timelineFilterAbnormal, abnormal, func(it service.Item) (string, int64) {
		return strings.TrimSpace(it.FailureReason), it.UpdatedAt
	})
	renderGroup("running", i18n.T(c, "tasks_running"), pal.Primary, timelineFilterRunning, running, func(it service.Item) (string, int64) {
		if bv.itemIsPreReviewing(it) {
			return "", it.UpdatedAt
		}
		return "", it.CreatedAt
	})
	renderGroup("done", i18n.T(c, "tasks_recent_done"), pal.Success, timelineFilterDone, recentDone, func(it service.Item) (string, int64) {
		if it.Status == service.Cancelled {
			return statusLabel(c, it.Status), it.UpdatedAt
		}
		return "", it.UpdatedAt
	})

	hasAny := len(waiting)+len(abnormal)+len(running)+len(recentDone) > 0
	if showEmpty && !hasAny {
		ui.Box(c.Key("empty-wrap")).FillWidth().Padding(4, 8).Children(func() {
			kit.EmptyBox(c, "empty", i18n.T(c, "tasks_empty"))
		})
	}
	return hasAny
}

func bindTaskContextMenu(c *ui.Context, row ui.Element, bv *boardView, router *taskLinkRouter, item service.Item, sctx *bot.SlotContext, closePopover func()) {
	canWrite := (sctx == nil || sctx.CanWrite) && bv.canWriteTasks()
	label, act := taskReviewAction(c, row, bv, item, canWrite)
	row.ContextMenu(func(m *ui.Menu) {
		run := func(action func()) {
			if closePopover != nil {
				closePopover()
			}
			action()
		}
		if m.Item(i18n.T(c, "tasks_menu_open")).Chosen() {
			run(func() {
				if router != nil {
					router.openTask(item.ID)
				}
			})
		}
		if sctx != nil && sctx.Mention != nil && m.Item(i18n.T(c, "tasks_menu_mention")).Chosen() {
			run(func() { sctx.Mention("entity", fmt.Sprintf("task:%d", item.ID)) })
		}
		if act != nil {
			m.Separator()
			if m.Item(label).Chosen() {
				if item.RequestedReviewAction() == service.OwnerActionMerge {
					// Keep the row mounted until the confirmation completes.
					act()
				} else {
					run(act)
				}
			}
			if item.Status == service.InReview && item.NeedsOwnerReview() && item.RequestedReviewAction() != service.OwnerActionReply && sctx != nil && sctx.Mention != nil && m.Item(i18n.T(c, "tasks_menu_rework")).Chosen() {
				run(func() {
					sctx.Mention("entity", fmt.Sprintf("task:%d", item.ID))
				})
			}
		}
		m.Separator()
		node, session := bv.process(item)
		if session != (protocol.SessionID{}) && m.Item(i18n.T(c, "tasks_menu_view_process")).Chosen() {
			run(func() {
				if router != nil {
					router.openSession(node, session)
				}
			})
		}
		if m.Item(i18n.T(c, "tasks_menu_copy_number")).Chosen() {
			c.WriteClipboard(fmt.Sprintf("#T-%d", item.ID))
		}
		if !item.Finished() && canWrite {
			m.Separator()
			if m.Item(i18n.T(c, "tasks_menu_cancel")).Danger().Chosen() {
				run(func() {
					bv.cancelTask(item, func(err error) {
						if err != nil {
							bv.postFailedToast(err.Error())
						}
					})
				})
			}
		}
	})
}

func (b *boardView) buildProfileStats(c *ui.Context, sctx bot.SlotContext) []bot.ProfileStat {
	b.bindTaskContact(sctx)
	waitingCount, _, running := b.contactCounts(sctx.Node, sctx.Contact.Key)
	return []bot.ProfileStat{
		{
			Key:       "tasks-waiting",
			Label:     i18n.T(c, "tasks_waiting"),
			Value:     fmt.Sprint(waitingCount),
			Attention: waitingCount > 0,
		},
		{
			Key:   "tasks-running",
			Label: i18n.T(c, "tasks_running"),
			Value: fmt.Sprint(running),
		},
	}
}

func (b *boardView) buildPromptStarters(c *ui.Context, _ bot.ContactView) []view.ConversationPrompt {
	keys := []string{"tasks_prompt_today", "tasks_prompt_triage", "tasks_prompt_review", "tasks_prompt_dispatch"}
	out := make([]view.ConversationPrompt, len(keys))
	for i, k := range keys {
		out[i] = view.ConversationPrompt{
			Label: i18n.T(c, k),
			Text:  i18n.T(c, k+"_text"),
		}
	}
	return out
}

func renderExecutorAvatar(c *ui.Context, meta executorMeta, size float32) {
	if meta.Kind == "group" {
		kit.SquadAvatarMoving(c, meta.ID, meta.MemberAvatars, size, kit.BotIdle)
		return
	}
	icon := meta.Icon
	if icon == "" {
		icon = kit.BotAvatarFor(meta.ID)
	}
	kit.BotAvatarMoving(c, icon, size, kit.BotIdle)
}

func statusLabel(c *ui.Context, status service.Status) string {
	switch status {
	case service.Todo:
		return i18n.T(c, "tasks_todo")
	case service.InProgress:
		return i18n.T(c, "tasks_in_progress")
	case service.InReview:
		return i18n.T(c, "tasks_in_review")
	case service.Failed:
		return i18n.T(c, "tasks_failed")
	case service.Done:
		return i18n.T(c, "tasks_done")
	case service.Cancelled:
		return i18n.T(c, "tasks_cancelled")
	default:
		return string(status)
	}
}

// Resolve the target through the active Bot slot. Never place a draft in a
// different contact's conversation when the requested desk is unavailable.
func (b *boardView) bindTaskContact(s bot.SlotContext) {
	b.attachSlotContext(s.Services, s.Invalidate)
	b.setActiveContact(s.Contact.Key)
	b.mu.Lock()
	b.readOnly = !s.CanWrite
	b.openContact = func(node protocol.NodeID, key string) bool {
		if node != s.Node || key == "" || s.SelectContact == nil {
			return false
		}
		s.SelectContact(node, key)
		return true
	}
	b.mu.Unlock()
	b.setFillContactPrompt(func(node protocol.NodeID, key, draft string) bool {
		key = strings.TrimSpace(key)
		if node != s.Node || key == "" {
			return false
		}
		if s.Services.FillSessionDraft == nil {
			return s.FillContactPrompt != nil && s.FillContactPrompt(node, key, draft)
		}
		if s.Contact.Key == key {
			if s.Contact.SessionID != (protocol.SessionID{}) {
				return s.Services.FillSessionDraft(node, s.Contact.SessionID, draft)
			}
			// Brand-new contact with no persisted SessionID yet: mount/stage via FillContactPrompt.
			return s.FillContactPrompt != nil && s.FillContactPrompt(node, key, draft)
		}
		if s.Services.Snapshot == nil {
			return s.FillContactPrompt != nil && s.FillContactPrompt(node, key, draft)
		}
		snap, ok := s.Services.Snapshot(node)
		if !ok || snap == nil || (snap.Node != (protocol.NodeID{}) && snap.Node != node) {
			return false
		}
		if key == service.LeadBot {
			if chat := b.snapshot().SailryChat; chat != nil && chat.Session != (protocol.SessionID{}) {
				for _, sess := range snap.Sessions {
					if sess.ID == chat.Session && !sess.Archived {
						return s.Services.FillSessionDraft(node, sess.ID, draft)
					}
				}
			}
			return s.FillContactPrompt != nil && s.FillContactPrompt(node, key, draft)
		}
		kind, id, ok := strings.Cut(key, ":")
		if !ok || kind != "role" && kind != "team" {
			return false
		}
		desk := map[string]string{"role": "bot_desk", "team": "squad_desk"}[kind]
		var target protocol.SessionID
		var targetOrder uint64
		for _, sess := range snap.Sessions {
			a := sess.Association
			if sess.Archived || a == nil || a.Namespace != "sailry-code" || a.Kind != desk || a.ID != id || a.Members != nil || sess.Project != nil || sess.Delegation != nil || sess.Config.Resource != nil || sess.Config.Assistant != nil {
				continue
			}
			if kind == "role" && (len(sess.Roles.Profiles) != 1 || sess.Roles.Team != nil || sess.Roles.Profiles[0].ID.String() != id) || kind == "team" && (sess.Roles.Team == nil || sess.Roles.Team.ID.String() != id) {
				continue
			}
			if target == (protocol.SessionID{}) || sess.CreationOrder >= targetOrder {
				target = sess.ID
				targetOrder = sess.CreationOrder
			}
		}
		if target == (protocol.SessionID{}) {
			// Fall back to FillContactPrompt so contacts without a persisted session yet still stage drafts.
			return s.FillContactPrompt != nil && s.FillContactPrompt(node, key, draft)
		}
		if s.SelectContact != nil {
			s.SelectContact(node, key)
		}
		return s.Services.FillSessionDraft(node, target, draft)
	})
	b.setSendContactPrompt(func(node protocol.NodeID, key, text string) bool {
		key = strings.TrimSpace(key)
		text = strings.TrimSpace(text)
		if node != s.Node || key == "" || text == "" {
			return false
		}
		if s.Contact.Key == key && s.Contact.SessionID != (protocol.SessionID{}) && s.Services.SendMessage != nil {
			if s.Services.SendMessage(node, s.Contact.SessionID, view.SendMessageRequest{Text: text}) {
				return true
			}
		}
		if s.SendContactPrompt != nil {
			return s.SendContactPrompt(node, key, text)
		}
		if s.Services.SendMessage == nil || s.Services.Snapshot == nil {
			return false
		}
		snap, ok := s.Services.Snapshot(node)
		if !ok || snap == nil || (snap.Node != (protocol.NodeID{}) && snap.Node != node) {
			return false
		}
		if key == service.LeadBot {
			if chat := b.snapshot().SailryChat; chat != nil && chat.Session != (protocol.SessionID{}) {
				for _, sess := range snap.Sessions {
					if sess.ID == chat.Session && !sess.Archived {
						return s.Services.SendMessage(node, sess.ID, view.SendMessageRequest{Text: text})
					}
				}
			}
			return false
		}
		kind, id, ok := strings.Cut(key, ":")
		if !ok || kind != "role" && kind != "team" {
			return false
		}
		desk := map[string]string{"role": "bot_desk", "team": "squad_desk"}[kind]
		var target protocol.SessionID
		var targetOrder uint64
		for _, sess := range snap.Sessions {
			a := sess.Association
			if sess.Archived || a == nil || a.Namespace != "sailry-code" || a.Kind != desk || a.ID != id || a.Members != nil || sess.Project != nil || sess.Delegation != nil || sess.Config.Resource != nil || sess.Config.Assistant != nil {
				continue
			}
			if kind == "role" && (len(sess.Roles.Profiles) != 1 || sess.Roles.Team != nil || sess.Roles.Profiles[0].ID.String() != id) || kind == "team" && (sess.Roles.Team == nil || sess.Roles.Team.ID.String() != id) {
				continue
			}
			if target == (protocol.SessionID{}) || sess.CreationOrder >= targetOrder {
				target = sess.ID
				targetOrder = sess.CreationOrder
			}
		}
		if target == (protocol.SessionID{}) {
			return false
		}
		if s.SelectContact != nil {
			s.SelectContact(node, key)
		}
		return s.Services.SendMessage(node, target, view.SendMessageRequest{Text: text})
	})
}

func taskReviewAction(c *ui.Context, anchor ui.Element, bv *boardView, item service.Item, canWrite bool) (string, func()) {
	if !item.NeedsOwnerAction() {
		return "", nil
	}
	action := item.RequestedReviewAction()
	if !item.NeedsOwnerReview() || action == service.OwnerActionReply {
		prompt := i18n.T(c, "tasks_prompt_reply", "id", item.ID)
		unavailable := i18n.T(c, "tasks_prompt_unavailable")
		return i18n.T(c, "tasks_menu_reply"), func() {
			if !bv.fillTaskPrompt(item, prompt) && !bv.openTaskContact(item) {
				kit.Toast(c, kit.Failed, unavailable)
			}
		}
	}
	if !canWrite || bv.needsDeliveryCheck(item) {
		return "", nil
	}
	if item.Status == service.Done || action == service.OwnerActionConfirm {
		return i18n.T(c, "tasks_menu_confirm"), func() { bv.acceptTask(item) }
	}
	if action != service.OwnerActionMerge {
		return "", nil
	}
	label := i18n.T(c, "tasks_menu_merge")
	type mergeTarget struct {
		revision       uint64
		branch, commit string
	}
	target := mergeTarget{item.Revision, item.Branch, item.ReviewCommit}
	pending := ui.Local(anchor, "merge", func() mergeTarget { return mergeTarget{} })
	if *pending != target {
		*pending = mergeTarget{}
	}
	if pending.revision != 0 {
		open := true
		answer := kit.Confirm(c.Key("merge").Key(item.ID).Key(item.Revision), &open, kit.Confirmation{
			Title:   label,
			Message: i18n.T(c, "tasks_merge_message", "id", item.ID, "branch", item.Branch, "commit", item.ReviewCommit),
			Buttons: []string{i18n.T(c, "tasks_charter_cancel"), i18n.T(c, "tasks_merge_confirm")},
			Default: 0, Cancel: 0,
		})
		if !open || answer >= 0 {
			*pending = mergeTarget{}
			if answer == 1 {
				bv.acceptTask(item)
			}
		}
	}
	unavailable := i18n.T(c, "tasks_merge_unavailable")
	return label, func() {
		if strings.TrimSpace(item.Branch) == "" || strings.TrimSpace(item.ReviewCommit) == "" {
			kit.Toast(c, kit.Failed, unavailable)
			return
		}
		*pending = target
		c.Invalidate()
	}
}
