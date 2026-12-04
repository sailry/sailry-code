package desktop

import (
	"cmp"
	"fmt"
	"slices"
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
	waiting, abnormal, running, _ := b.contactTasks(contact.Key)
	waitingCount := b.contactWaitingCount(contact.Node, contact.Key)
	if waitingCount == 0 {
		waitingCount = len(waiting)
	}
	return bot.SidebarBadge{
		WaitingCount: waitingCount,
		Running:      len(running) > 0,
		Failed:       len(abnormal) > 0,
	}
}

func (b *boardView) buildOverviewMeta(c *ui.Context, sctx bot.SlotContext) *bot.OverviewMeta {
	b.attachSlotContext(sctx.Services, sctx.Invalidate)
	waiting, abnormal, running, _ := b.contactTasks(sctx.Contact.Key)
	waitingCount := b.contactWaitingCount(sctx.Node, sctx.Contact.Key)
	if waitingCount == 0 {
		waitingCount = len(waiting)
	}
	attentionCount := waitingCount + len(abnormal)
	badge := attentionCount
	if badge == 0 {
		badge = len(running)
	}
	return &bot.OverviewMeta{
		Icon:       icons.Tasks,
		Active:     len(running) > 0,
		Badge:      badge,
		Attention:  attentionCount > 0,
		EmptyLabel: i18n.T(c, "tasks_empty"),
	}
}

func (b *boardView) renderAboveChatChips(c *ui.Context, sctx bot.SlotContext) {
	b.attachSlotContext(sctx.Services, sctx.Invalidate)
	// Render active Charter / Engineering Sources dialogs over the window.
	renderCharterDialog(c, b, sctx.CanWrite)
	renderSourcesDialog(c, b, sctx.CanWrite)

	linked := b.itemsForSession(sctx.Contact.SessionID)
	if len(linked) == 0 {
		return
	}
	pal := theme.Of(c)
	ui.Row(c.Key("tasks-linked-chips")).FillWidth().Wrap().Gap(6).Padding(4, 12, 4, 12).Children(func() {
		for _, item := range linked {
			it := item
			label := fmt.Sprintf("#T-%d %s", it.ID, strings.TrimSpace(it.Title))
			chip := ui.ButtonBase(c.Key(it.ID)).Label(label).Padding(4, 8).Radius(8).Gap(6).AlignItems(ui.Center).
				Background(pal.Foreground.Alpha(0.05)).Cursor(ui.CursorPointer).
				OnClick(func() {
					if b.router != nil {
						b.router.openTask(it.ID)
					}
				})
			if chip.Hovered() {
				chip.Background(pal.Hover)
			}
			chip.Children(func() {
				if b.itemHasRunningSession(it) {
					kit.Loader(c, 10)
				} else {
					renderStatusDot(c, it.Status)
				}
				ui.Text(c.Key("id"), fmt.Sprintf("#T-%d", it.ID)).FontSize(14).FontWeight(600).TextColor(pal.Foreground).SingleLine()
				if title := strings.TrimSpace(it.Title); title != "" {
					ui.Text(c.Key("t"), title).FontSize(14).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…")
				}
			})
		}
	})
}

func (b *boardView) buildInspectorSections(c *ui.Context, sctx bot.SlotContext) []bot.InspectorSection {
	b.attachSlotContext(sctx.Services, sctx.Invalidate)
	waiting, abnormal, running, recentDone := b.contactTasks(sctx.Contact.Key)
	hasTasks := len(waiting)+len(abnormal)+len(running)+len(recentDone) > 0
	taskCount := len(waiting) + len(abnormal) + len(running)

	allProjects := b.charterProjects()
	contactKey := cmp.Or(service.NormalizeContactKey(sctx.Contact.Key), sctx.Contact.Key)
	var boundProjects []projectNavRow
	for _, proj := range allProjects {
		if service.NormalizeContactKey(proj.Charter.Lead) == contactKey {
			boundProjects = append(boundProjects, proj)
		}
	}

	tasksSection := bot.InspectorSection{
		ID:        "tasks",
		Title:     i18n.T(c, "tasks_tab_tasks"),
		Tab:       true,
		Order:     10,
		Empty:     !hasTasks,
		GroupOnly: false,
		Badge:     taskCount,
		Render: func(c *ui.Context, closePopover func()) {
			showEmpty := sctx.Contact.Kind == "group"
			renderTaskGroups(c, b, b.router, contactKey, waiting, abnormal, running, recentDone, &sctx, closePopover, showEmpty)
		},
	}

	projectsSection := bot.InspectorSection{
		ID:        "projects",
		Title:     i18n.T(c, "tasks_tab_projects"),
		Tab:       true,
		Order:     30,
		Empty:     len(boundProjects) == 0,
		GroupOnly: true,
		Badge:     len(boundProjects),
		Render: func(c *ui.Context, closePopover func()) {
			renderProjectsTab(c, b, sctx, allProjects, boundProjects, closePopover)
		},
	}

	return []bot.InspectorSection{tasksSection, projectsSection}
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
			header := ui.Row(c.Key("head")).FillWidth().Height(30).Padding(0, 4, 0, 0).Radius(8).AlignItems(ui.Center).Gap(2)
			headerHovered := header.Hovered()
			header.Children(func() {
				parts = ui.CollapsibleBase(c, open)
				parts.Trigger.Label(heading).Grow(1).Shrink(1).MinWidth(0).Height(30).Padding(0, 4, 0, 8).Gap(6).Radius(8).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Children(func() {
					ui.Text(c.Key("title"), heading).FontSize(14).TextColor(pal.HeadingInk()).SingleLine().Shrink(1).MinWidth(0)
					ui.Box(c.Key("gap")).Grow(1)
				})
				jump := kit.IconButton(c.Key("timeline-jump"), icons.Tasks, i18n.T(c, "tasks_view_timeline"), 24, false).
					TextColor(pal.HeadingInk()).OnClick(func() { openTimeline(filter) })
				chevron := ui.ButtonBase(c.Key("chevron-btn")).Label(heading).Size(24, 24).Center().Radius(6).Cursor(ui.CursorPointer).
					OnClick(func() { *open = !*open })
				if !headerHovered && !parts.Trigger.Hovered() && !jump.Hovered() && !chevron.Hovered() {
					jump.Opacity(0)
					chevron.Opacity(0)
				}
				chevron.Children(func() {
					ui.Icon(c.Key("chevron"), icons.ChevronDown).FontSize(12).TextColor(pal.HeadingInk()).Rotate(-90 * (1 - parts.Progress()))
				})
			})
			parts.Panel(func() {
				ui.Column(c.Key("rows")).FillWidth().Gap(2).Children(func() {
					for _, it := range items {
						item := it
						row := ui.ButtonBase(c.Key(item.ID)).Label(item.Title).FillWidth().MinWidth(0).Padding(7, 8).Radius(8).Gap(10).
							AlignItems(ui.Center).Cursor(ui.CursorPointer).OnClick(func() { openItem(item) })
						if row.Hovered() {
							row.Background(pal.Hover)
						}
						row.ContextMenu(func(m *ui.Menu) {
							renderTaskContextMenu(c, m, bv, router, item, sctx, closePopover)
						})
						row.Children(func() {
							ui.Row(c.Key("status-slot")).Size(14, 14).Center().Shrink(0).Children(func() {
								if filter == timelineFilterRunning && (bv.itemHasRunningSession(item) || item.PreReviewStatus == service.PreReviewPending) {
									kit.Loader(c, 12)
								} else {
									ui.Box(c.Key("dot")).Size(7, 7).Radius(3.5).Background(tone).Shrink(0)
								}
							})
							ui.Column(c.Key("lines")).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
								ui.Row(c.Key("top")).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
									ui.Text(c.Key("t"), item.Title).FontSize(kit.RowFont).TextColor(pal.BodyInk()).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
									ui.Text(c.Key("id"), fmt.Sprintf("#%d", item.ID)).FontSize(kit.CaptionFont).FontFeatures("tnum").TextColor(pal.SecondaryInk()).SingleLine().Shrink(0)
								})
								note, at := detail(item)
								execKey := cmp.Or(item.ContactExecutor(), item.SourceGroup)
								execMeta, hasExec := bv.executorInfo(execKey)
								projName := bv.projectName(item.Project)
								if hasExec || projName != "" || note != "" || at > 0 {
									ui.Row(c.Key("meta")).FillWidth().MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
										if hasExec {
											renderExecutorAvatar(c, execMeta, 16)
										}
										var parts []string
										if filter == timelineFilterWaiting {
											parts = []string{note, execMeta.Name, projName}
										} else {
											parts = []string{execMeta.Name, projName, note}
										}
										leftText := joinNonEmpty(parts)
										if leftText != "" {
											ui.Text(c.Key("b"), leftText).FontSize(kit.CaptionFont).TextColor(pal.SecondaryInk()).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
										} else {
											ui.Spacer(c)
										}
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
		return "", it.CreatedAt
	})
	renderGroup("done", i18n.T(c, "tasks_recent_done"), pal.Success, timelineFilterDone, recentDone, func(it service.Item) (string, int64) {
		return "", it.UpdatedAt
	})

	hasAny := len(waiting)+len(abnormal)+len(running)+len(recentDone) > 0
	if showEmpty && !hasAny {
		ui.Column(c.Key("empty")).FillWidth().Center().Padding(24, 12).Children(func() {
			ui.Text(c, i18n.T(c, "tasks_empty")).FontSize(14).TextColor(pal.MutedForeground)
		})
	}
	return hasAny
}

func renderTaskContextMenu(c *ui.Context, m *ui.Menu, bv *boardView, router *taskLinkRouter, item service.Item, sctx *bot.SlotContext, closePopover func()) {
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
	if item.Status == service.InReview && item.NeedsOwnerReview() {
		m.Separator()
		label := i18n.T(c, "tasks_menu_confirm")
		if item.OwnerAction == service.OwnerActionMerge {
			label = i18n.T(c, "tasks_menu_merge")
		}
		if m.Item(label).Chosen() {
			run(func() {
				bv.acceptTask(item, func(err error) {
					if err != nil {
						kit.Toast(c, kit.Failed, err.Error())
					}
				})
			})
		}
		if m.Item(i18n.T(c, "tasks_menu_rework")).Chosen() {
			run(func() {
				if sctx != nil && sctx.Mention != nil {
					sctx.Mention("entity", fmt.Sprintf("task:%d", item.ID))
				}
			})
		}
	}
	m.Separator()
	if item.Assignment != (protocol.SessionID{}) && m.Item(i18n.T(c, "tasks_menu_view_process")).Chosen() {
		run(func() {
			if router != nil {
				router.openSession(cmp.Or(item.ExecutionNode, item.Node), item.Assignment)
			}
		})
	}
	if m.Item(i18n.T(c, "tasks_menu_copy_number")).Chosen() {
		c.WriteClipboard(fmt.Sprintf("#T-%d", item.ID))
	}
	canWrite := sctx == nil || sctx.CanWrite
	if !item.Finished() && canWrite {
		m.Separator()
		if m.Item(i18n.T(c, "tasks_menu_cancel")).Danger().Chosen() {
			run(func() {
				bv.cancelTask(item, func(err error) {
					if err != nil {
						kit.Toast(c, kit.Failed, err.Error())
					}
				})
			})
		}
	}
}

func renderProjectsTab(
	c *ui.Context,
	bv *boardView,
	sctx bot.SlotContext,
	allProjects []projectNavRow,
	bound []projectNavRow,
	closePopover func(),
) {
	pal := theme.Of(c)
	contactKey := cmp.Or(service.NormalizeContactKey(sctx.Contact.Key), sctx.Contact.Key)
	saveLead := func(ch service.Charter, lead string) {
		if !sctx.CanWrite {
			return
		}
		savedMsg := i18n.T(c, "tasks_charter_saved")
		ch.Lead = lead
		bv.saveCharter(ch, ch.Revision, func(err error) {
			if err != nil {
				kit.Toast(c, kit.Failed, err.Error())
				return
			}
			kit.Toast(c, kit.Done, savedMsg)
		})
	}
	closeThen := func(run func()) {
		if closePopover != nil {
			closePopover()
		}
		run()
	}

	hasUnbound := slices.ContainsFunc(allProjects, func(pr projectNavRow) bool {
		return service.NormalizeContactKey(pr.Charter.Lead) != contactKey
	})

	ui.Column(c.Key("projects-tab")).FillWidth().Gap(4).Children(func() {
		ui.Row(c.Key("head")).FillWidth().Height(30).Padding(0, 4, 0, 8).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c.Key("t"), i18n.T(c, "tasks_bound_projects")).FontSize(14).TextColor(pal.HeadingInk()).Grow(1).MinWidth(0)
			kit.MenuButton(c.Key("bind-project"), "tasks-card-bind-"+contactKey, func(b ui.Element) {
				kit.IconLook(c, b.Disabled(!sctx.CanWrite || !hasUnbound), icons.Plus, i18n.T(c, "tasks_bind_project"), "", 24, false)
				b.TextColor(pal.HeadingInk())
			}, func(m *kit.Menu) {
				for _, proj := range allProjects {
					if service.NormalizeContactKey(proj.Charter.Lead) != contactKey && m.Item(proj.Name).Chosen() {
						saveLead(proj.Charter, contactKey)
					}
				}
			}, kit.MenuOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd, MaxHeight: 320})
		})

		if len(bound) == 0 {
			ui.Column(c.Key("empty")).FillWidth().Center().Padding(20, 12).Children(func() {
				ui.Text(c, i18n.T(c, "tasks_projects_empty")).FontSize(14).TextColor(pal.MutedForeground)
			})
			return
		}

		for _, proj := range bound {
			project := proj
			sources := bv.projectEngineeringSources(project.ProjectID)
			ui.Row(c.Key(project.ProjectID.String())).FillWidth().Padding(6, 8).Radius(8).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c.Key("folder"), icons.Folder).FontSize(16).TextColor(pal.HeadingInk()).Shrink(0)
				ui.Column(c.Key("info")).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c.Key("name"), cmp.Or(project.Name, i18n.T(c, "tasks_no_project"))).FontSize(14).TextColor(pal.Foreground).SingleLine().Ellipsis("…")
					if len(sources) > 0 {
						ui.Text(c.Key("src"), i18n.T(c, "tasks_sources_count", "count", len(sources))).FontSize(12).TextColor(pal.MutedForeground).SingleLine()
					}
				})
				kit.MenuButton(c.Key("more"), "tasks-proj-more-"+project.ProjectID.String(), func(b ui.Element) {
					kit.IconLook(c, b, icons.EllipsisVertical, i18n.T(c, "tasks_project_configure"), "", 28, false)
					b.TextColor(pal.HeadingInk())
				}, func(m *kit.Menu) {
					if m.Item(i18n.T(c, "tasks_project_configure")).Chosen() {
						closeThen(func() { bv.openCharterDialog(project.ProjectID) })
					}
					if m.Item(i18n.T(c, "tasks_project_sources")).Chosen() {
						closeThen(func() { bv.openSourcesDialog(project.ProjectID) })
					}
					if m.Item(i18n.T(c, "tasks_project_feedback")).Chosen() {
						closeThen(func() {
							if bv.router != nil {
								bv.router.openProjectFeedback(project.ProjectID)
							}
						})
					}
					m.Separator()
					if m.Item(i18n.T(c, "tasks_unbind_project")).Disabled(!sctx.CanWrite).Chosen() {
						saveLead(project.Charter, service.LeadBot)
					}
				}, kit.MenuOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd})
			})
		}
	})
}

func (b *boardView) buildProfileStats(c *ui.Context, sctx bot.SlotContext) []bot.ProfileStat {
	b.attachSlotContext(sctx.Services, sctx.Invalidate)
	waiting, _, running, _ := b.contactTasks(sctx.Contact.Key)
	waitingCount := b.contactWaitingCount(sctx.Node, sctx.Contact.Key)
	if waitingCount == 0 {
		waitingCount = len(waiting)
	}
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
			Value: fmt.Sprint(len(running)),
		},
	}
}

func (b *boardView) buildPromptStarters(c *ui.Context, _ bot.ContactView) []view.ConversationPrompt {
	keys := []string{"tasks_prompt_today", "tasks_prompt_triage", "tasks_prompt_review", "tasks_prompt_plan"}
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

func joinNonEmpty(parts []string) string {
	var out []string
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return strings.Join(out, " · ")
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

func statusTone(status service.Status) kit.Tone {
	switch status {
	case service.Done:
		return kit.Positive
	case service.InProgress:
		return kit.Caution
	case service.InReview:
		return kit.Info
	case service.Failed:
		return kit.Negative
	default:
		return kit.Neutral
	}
}

func renderStatusDot(c *ui.Context, status service.Status) {
	pal := theme.Of(c)
	dot := ui.Box(c.Key("dot")).Size(8, 8).Radius(4).Shrink(0)
	switch status {
	case service.InProgress:
		dot.Background(pal.Warning)
	case service.InReview:
		dot.Background(pal.Info)
	case service.Done:
		dot.Background(pal.Success)
	case service.Failed:
		dot.Background(pal.Danger)
	default:
		dot.Border(1, pal.MutedForeground)
	}
}

func healthLabel(c *ui.Context, h service.Health) string {
	switch h {
	case service.HealthOnTrack:
		return i18n.T(c, "tasks_health_on_track")
	case service.HealthAtRisk:
		return i18n.T(c, "tasks_health_at_risk")
	case service.HealthOffTrack:
		return i18n.T(c, "tasks_health_off_track")
	default:
		return i18n.T(c, "tasks_health_unknown")
	}
}
