package desktop

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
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

func (b *boardView) decorateSidebarItem(c *ui.Context, contact bot.ContactView) bot.SidebarBadge {
	if c != nil {
		b.observe(c).data.read()
	}
	waitingCount, abnormal, running := b.contactCounts(contact.Node, contact.Key)
	return bot.SidebarBadge{
		WaitingCount: waitingCount,
		Running:      running > 0,
		Failed:       abnormal > 0,
	}
}

func (b *boardView) buildOverviewMeta(c *ui.Context, sctx bot.SlotContext) *bot.OverviewMeta {
	if c != nil {
		b.observe(c).data.read()
	}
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
	renderSourcesDialog(c, b)

	projection := b.observe(c)
	ui.Dynamic(func() {
		projection.data.read()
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
		ui.Row().Key("pre-review-banner").Style(style.Width(style.Fill), style.Wrap(true), style.Padding(8, 12), style.Margin(8, 12, 0, 12), style.Radius(pal.RadiusLg), style.Background(pal.Info.Alpha(0.06)), style.BorderWidth(1), style.BorderColor(pal.Info.Alpha(0.30)), style.Gap(8), style.Align(style.Center)).Children(func() {
			kit.Loader(c, 12)
			for _, it := range preReviewing {
				item := it
				label := i18n.T(c, "tasks_pre_review_banner", "id", item.ID)
				title := strings.TrimSpace(item.Title)
				btn := ui.ButtonBase().Key(item.ID).Label(label).Style(style.Padding(2, 6), style.Radius(pal.Radius), style.Gap(6), style.Align(style.Center), style.Cursor(style.CursorPointer)).
					OnClick(func() {
						if b.router != nil {
							b.router.openTask(item.ID)
						}
					})
				btn.Style(style.Hover(style.Background(pal.Hover)))
				btn.Children(func() {
					ui.Text(label).Key("tag").Style(style.FontSize(kit.CaptionFont), style.TextColor(pal.Info), style.SingleLine(true))
					if title != "" {
						ui.Text(title).Key("t").Style(style.FontSize(kit.CaptionFont), style.TextColor(pal.Foreground.Alpha(0.86)), style.SingleLine(true), style.Ellipsis("…"))
					}
				})
			}
		})
	})
}

func inspectorHint(c *ui.Context, key string) {
	label := i18n.T(c, key)
	hint := ui.Text(label).Key("hint").Style(style.FontSize(kit.RowFont), style.TextColor(theme.Of(c).SecondaryInk()), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.MaxWidth(style.Percent(45)), style.Shrink(1))
	kit.Tooltip(c, hint, label)
}

func inspectorAdd(c *ui.Context, label string, enabled bool, run func()) {
	button := ui.ButtonBase().Key("add").Label(label).Disabled(!enabled).OnClick(run).Style(style.Height(34), style.MarginStart(23), style.Gap(7), style.Justify(style.Start), style.Align(style.Center), style.Cursor(style.CursorPointer), style.TextColor(theme.Of(c).Primary))
	if !enabled {
		button.Style(style.TextColor(theme.Of(c).SecondaryInk()))
	}
	button.Children(func() {
		ui.Icon(icons.Plus).Style(style.FontSize(14), style.Shrink(0))
		ui.Text(label).Style(style.FontSize(kit.RowFont), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
	})
}

func (b *boardView) buildInspectorSections(c *ui.Context, sctx bot.SlotContext) []bot.InspectorSection {
	if c != nil {
		b.observe(c).data.read()
	}
	b.bindTaskContact(sctx)
	key := cmp.Or(service.NormalizeContactKey(sctx.Contact.Key), sctx.Contact.Key)
	rows := b.contactTasks(key)
	tasks := rows.all
	active := len(tasks) - len(rows.done)
	subscriptions := b.subscriptions(key)
	issues := b.openIssues(key, protocol.ProjectID{})
	subscribe := func(c *ui.Context) { b.editSource(c, nil, key) }
	feedback := func(c *ui.Context) { b.router.openFeedback(c, feedbackSelection{contact: key}) }
	return []bot.InspectorSection{
		{ID: "tasks", Title: i18n.T(c, "tasks_tab_tasks"), Order: 10, Empty: active == 0, Count: active, Badge: active,
			Actions: func(c *ui.Context, close func()) {
				if active == 0 {
					inspectorHint(c, "tasks_empty")
				}
				kit.IconButton(c, icons.Tasks, i18n.T(c, "tasks_view_timeline"), 30, false).Key("timeline").OnClick(func() {
					if close != nil {
						close()
					}
					b.router.openTimeline(key, timelineFilterAll)
				})
			},
			Render: func(c *ui.Context, close func()) {
				if len(tasks) == 0 {
					ui.Text(i18n.T(c, "tasks_history_empty")).Style(style.FontSize(kit.RowFont), style.TextColor(theme.Of(c).MutedForeground), style.LineHeight(1.7), style.PaddingStart(23), style.Width(style.Fill))
					return
				}
				kit.InspectorList(c, len(tasks), 2, func(c *ui.Context, i int) {
					item := tasks[i]
					ui.Dynamic(func() {
						pal := theme.Of(c)
						label, tone, _ := taskStatus(c, b, item)
						if i < len(rows.waiting) && !item.NeedsOwnerAction() {
							tone = pal.Warning
							label = i18n.T(c, "tasks_waiting")
						}
						row := kit.InspectorButton(c, item.Title).Key(item.ID)
						row.OnClick(func() {
							if close != nil {
								close()
							}
							b.router.openTask(item.ID)
						})
						bindTaskContextMenu(c, row, b, b.router, item, &sctx, close)
						row.Children(func() {
							if item.Finished() {
								ui.Icon(icons.Tasks).Style(style.FontSize(16), style.Shrink(0), style.TextColor(pal.MutedForeground))
							} else if b.itemIsBusy(item) {
								kit.Loader(c, 16)
							} else {
								ui.Box().Style(style.Width(7), style.Height(7), style.MarginX(4), style.Radius(4), style.Background(tone), style.Shrink(0))
							}
							title := fmt.Sprintf("#T-%d  %s", item.ID, item.Title)
							name := ui.Text(title).Style(style.FontSize(kit.RowFont), style.TextColor(pal.Foreground), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Basis(0), style.MinWidth(0))
							kit.Tooltip(c, name, title)
							status := ui.Text(label).Style(style.FontSize(kit.RowFont), style.TextColor(pal.SecondaryInk()), style.SingleLine(true), style.MaxWidth(style.Percent(46)), style.Ellipsis("…"), style.Shrink(0))
							kit.Tooltip(c, status, label)
						})
					})
				})
			}},
		{ID: "subscriptions", Title: i18n.T(c, "tasks_project_sources"), Order: 50, Count: len(subscriptions), Empty: len(subscriptions) == 0,
			Actions: func(c *ui.Context, _ func()) {
				kit.IconButton(c, icons.Plus, i18n.T(c, "tasks_subscription_add"), 30, false).Key("add-source").Disabled(!sctx.CanWrite).OnClick(func() { subscribe(c) })
			},
			Render: func(c *ui.Context, _ func()) {
				if len(subscriptions) == 0 {
					inspectorAdd(c, i18n.T(c, "tasks_subscription_choose"), sctx.CanWrite, func() { subscribe(c) })
					return
				}
				kit.InspectorList(c, len(subscriptions), 2, func(c *ui.Context, i int) { b.subscriptionRow(c, subscriptions[i], sctx.CanWrite) })
			}},
		{ID: "feedback", Title: i18n.T(c, "tasks_project_feedback"), Order: 60, Count: len(issues), Empty: len(issues) == 0,
			Actions: func(c *ui.Context, _ func()) {
				kit.IconButton(c, icons.Maximize, i18n.T(c, "tasks_feedback_all"), 30, false).Key("view-feedback").OnClick(func() { feedback(c) })
			},
			Render: func(c *ui.Context, close func()) {
				if len(issues) == 0 {
					pal := theme.Of(c)
					label := i18n.T(c, "tasks_feedback_view")
					row := kit.InspectorButton(c, label).Key("feedback").OnClick(func() { feedback(c) })
					row.Children(func() {
						ui.Icon(icons.Inbox).Style(style.FontSize(16), style.TextColor(pal.MutedForeground), style.Shrink(0))
						ui.Text(label).Style(style.Grow(1), style.MinWidth(0), style.FontSize(kit.RowFont), style.TextColor(pal.Foreground), style.SingleLine(true), style.Ellipsis("…"))
						ui.Icon(icons.ChevronRight).Style(style.FontSize(16), style.TextColor(pal.MutedForeground), style.Shrink(0))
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

	renderGroup := func(key, heading string, tone style.Color, filter timelineFilter, items []service.Item, detail func(service.Item) (string, int64)) {
		if len(items) == 0 {
			return
		}
		group := ui.Column().Key(key).Style(style.Width(style.Fill), style.Padding(0, 0, 6, 0))
		open := ui.NewSignal(true)
		group.Children(func() {
			var parts *ui.CollapsibleParts
			header := ui.Row().Key("head").Style(style.Width(style.Fill), style.Height(30), style.Padding(0, 4, 0, 0), style.Radius(pal.Radius), style.Align(style.Center), style.Gap(2))
			header.Group()
			header.Children(func() {
				parts = ui.CollapsibleBase(open)
				parts.Trigger.Label(heading).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Height(30), style.Padding(0, 4, 0, 8), style.Gap(6), style.Radius(pal.Radius), style.Align(style.Center), style.Cursor(style.CursorPointer)).Children(func() {
					ui.Text(heading).Key("title").Style(style.FontSize(kit.RowFont), style.TextColor(pal.HeadingInk()), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
					ui.Box().Key("gap").Style(style.Grow(1))
				})
				jump := kit.IconButton(c, icons.Tasks, i18n.T(c, "tasks_view_timeline"), 24, false).Key("timeline-jump").
					Style(style.TextColor(pal.HeadingInk())).OnClick(func() { openTimeline(filter) })
				chevron := ui.ButtonBase().Key("chevron-btn").Label(heading).Style(style.Width(24), style.Height(24), style.Align(style.Center), style.Justify(style.Center), style.Radius(pal.Radius), style.Cursor(style.CursorPointer)).
					OnClick(func() { open.Set(!open.Peek()) })
				jump.Style(style.Opacity(0), style.GroupHover(style.Opacity(1)))
				chevron.Style(style.Opacity(func() float32 {
					if open.Get() {
						return 0
					}
					return .55
				}), style.GroupHover(style.Opacity(1)))
				chevron.Children(func() {
					ui.Icon(icons.ChevronDown).Key("chevron").Style(style.FontSize(12), style.TextColor(pal.HeadingInk())).Style(style.Rotate(func() float32 {
						if open.Get() {
							return 0
						}
						return -90
					}))
				})
			})
			parts.Panel(func(ui.Element) {
				ui.Dynamic(func() {
					ui.Column().Key("rows").Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
						for _, it := range items {
							item := it
							row := ui.ButtonBase().Key(item.ID).Label(item.Title).Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(7, 8), style.Radius(pal.Radius), style.Gap(10), style.Align(style.Center), style.Cursor(style.CursorPointer)).OnClick(func() { openItem(item) })
							row.Style(style.Hover(style.Background(pal.Hover)))
							bindTaskContextMenu(c, row, bv, router, item, sctx, closePopover)
							row.Children(func() {
								ui.Row().Key("status-slot").Style(style.Width(14), style.Height(14), style.Align(style.Center), style.Justify(style.Center), style.Shrink(0)).Children(func() {
									if filter == timelineFilterRunning && (bv.itemHasRunningSession(item) || item.PreReviewStatus == service.PreReviewPending) {
										kit.Loader(c, 12)
									} else if item.Status == service.Cancelled {
										ui.Icon(icons.CircleX).Style(style.FontSize(14), style.TextColor(pal.SecondaryInk()))
									} else {
										ui.Box().Key("dot").Style(style.Width(7), style.Height(7), style.Radius(3.5), style.Background(tone), style.Shrink(0))
									}
								})
								ui.Column().Key("lines").Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(kit.TitleGap)).Children(func() {
									ui.Row().Key("top").Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
										ui.Text(item.Title).Key("t").Style(style.FontSize(kit.RowFont), style.TextColor(pal.BodyInk()), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0))
										ui.Text(fmt.Sprintf("#%d", item.ID)).Key("id").Style(style.FontSize(kit.CaptionFont), style.FontFeatures("tnum"), style.TextColor(pal.SecondaryInk()), style.SingleLine(true), style.Shrink(0))
									})
									note, at := detail(item)
									if note != "" {
										ui.Text(note).Key("note").Style(style.FontSize(kit.CaptionFont), style.TextColor(pal.SecondaryInk()), style.SingleLine(true), style.Ellipsis("…"), style.Width(style.Fill))
									}
									execKey := cmp.Or(item.ContactExecutor(), item.SourceGroup)
									execMeta, hasExec := bv.executorInfo(execKey)
									projName := bv.projectName(item.Project)
									if hasExec || projName != "" || at > 0 {
										ui.Row().Key("meta").Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(10), style.Align(style.Center)).Children(func() {
											ui.Row().Key("left").Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(10), style.Align(style.Center)).Children(func() {
												if hasExec {
													ui.Row().Key("exec").Style(style.Gap(4), style.Align(style.Center), style.Shrink(0)).Children(func() {
														renderExecutorAvatar(c, execMeta, 16)
														if execMeta.Name != "" {
															ui.Text(execMeta.Name).Style(style.FontSize(kit.CaptionFont), style.TextColor(pal.SecondaryInk()), style.SingleLine(true))
														}
													})
												}
												if projName != "" {
													ui.Row().Key("proj").Style(style.Gap(4), style.Align(style.Center), style.Shrink(1), style.MinWidth(0)).Children(func() {
														ui.Icon(icons.Folder).Style(style.FontSize(12), style.TextColor(pal.SecondaryInk()), style.Shrink(0))
														ui.Text(projName).Style(style.FontSize(kit.CaptionFont), style.TextColor(pal.SecondaryInk()), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
													})
												}
											})
											if stamp := kit.FormatTimestampMs(at); stamp != "" {
												ui.Text(stamp).Key("at").Style(style.FontSize(kit.CaptionFont), style.FontFeatures("tnum"), style.TextColor(pal.SecondaryInk()), style.SingleLine(true), style.Shrink(0))
											}
										})
									}
								})
							})
						}
					})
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
		ui.Box().Key("empty-wrap").Style(style.Width(style.Fill), style.Padding(4, 8)).Children(func() {
			kit.EmptyBox(c, "empty", i18n.T(c, "tasks_empty"))
		})
	}
	return hasAny
}

func bindTaskContextMenu(c *ui.Context, row ui.Element, bv *boardView, router *taskLinkRouter, item service.Item, sctx *bot.SlotContext, closePopover func()) {
	allowed := func() bool { return (sctx == nil || sctx.CanWrite) && bv.canWriteTasks() }
	// Build the merge confirmation under the row's owner, not the menu.
	label, act := taskReviewAction(c, row, bv, item, true)
	reply := !item.NeedsOwnerReview() || item.RequestedReviewAction() == service.OwnerActionReply
	row.ContextMenu(func(m *ui.Menu) {
		canWrite := allowed()
		run := func(action func()) {
			if closePopover != nil {
				closePopover()
			}
			action()
		}
		m.Item(i18n.T(c, "tasks_menu_open")).OnClick(func() {
			run(func() {
				if router != nil {
					router.openTask(item.ID)
				}
			})
		})
		if sctx != nil && sctx.Mention != nil {
			m.Item(i18n.T(c, "tasks_menu_mention")).OnClick(func() {
				run(func() { sctx.Mention("entity", fmt.Sprintf("task:%d", item.ID)) })
			})
		}
		if act != nil && (reply || canWrite) {
			m.Separator()
			m.Item(label).OnClick(func() {
				if !reply && !allowed() {
					return
				}
				if item.RequestedReviewAction() == service.OwnerActionMerge {
					// Keep the row mounted until the confirmation completes.
					act()
				} else {
					run(act)
				}
			})
			if item.Status == service.InReview && item.NeedsOwnerReview() && item.RequestedReviewAction() != service.OwnerActionReply && sctx != nil && sctx.Mention != nil {
				m.Item(i18n.T(c, "tasks_menu_rework")).OnClick(func() {
					run(func() {
						sctx.Mention("entity", fmt.Sprintf("task:%d", item.ID))
					})
				})
			}
		}
		m.Separator()
		node, session := bv.process(item)
		if session != (protocol.SessionID{}) {
			m.Item(i18n.T(c, "tasks_menu_view_process")).OnClick(func() {
				run(func() {
					if router != nil {
						router.openSession(node, session)
					}
				})
			})
		}
		m.Item(i18n.T(c, "tasks_menu_copy_number")).OnClick(func() {
			c.WriteClipboard(fmt.Sprintf("#T-%d", item.ID))
		})
		if !item.Finished() && canWrite {
			m.Separator()
			m.Item(i18n.T(c, "tasks_menu_cancel")).Danger().OnClick(func() {
				if !allowed() {
					return
				}
				run(func() {
					bv.cancelTask(item, func(err error) {
						if err != nil {
							bv.postFailedToast(err.Error())
						}
					})
				})
			})
		}
	})
}

func (b *boardView) buildProfileStats(c *ui.Context, sctx bot.SlotContext) []bot.ProfileStat {
	if c != nil {
		b.observe(c).data.read()
	}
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
	b.attachSlotContext(s.Services, nil)
	b.setActiveContact(s.Contact.Key)
	b.mu.Lock()
	accessChanged := b.readOnly != !s.CanWrite
	b.readOnly = !s.CanWrite
	b.openContact = func(node protocol.NodeID, key string) bool {
		if node != s.Node || key == "" || s.SelectContact == nil {
			return false
		}
		s.SelectContact(node, key)
		return true
	}
	b.mu.Unlock()
	if accessChanged {
		b.notifyProjections(boardChange{kind: "access"})
	}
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
	open := ui.NewSignal(false)
	kit.Confirm(c, open, func() kit.Confirmation {
		return kit.Confirmation{
			Title: label, Message: i18n.T(c, "tasks_merge_message", "id", item.ID, "branch", item.Branch, "commit", item.ReviewCommit), Buttons: []string{i18n.T(c, "tasks_charter_cancel"), i18n.T(c, "tasks_merge_confirm")}, Default: 0, Cancel: 0,
		}
	}, func(answer int) {
		if answer != 1 {
			return
		}
		current, ok := bv.item(item.ID)
		if ok && (mergeTarget{current.Revision, current.Branch, current.ReviewCommit}) == target && bv.canWriteTasks() {
			bv.acceptTask(item)
		}
	})
	unavailable := i18n.T(c, "tasks_merge_unavailable")
	return label, func() {
		if strings.TrimSpace(item.Branch) == "" || strings.TrimSpace(item.ReviewCommit) == "" {
			kit.Toast(c, kit.Failed, unavailable)
			return
		}
		open.Set(true)
	}
}
