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
	b.bindTaskContact(sctx)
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
	b.bindTaskContact(sctx)
	// Render active Project Reports / External Sources dialogs over the window.
	renderCharterDialog(c, b, sctx.CanWrite)
	renderSourcesDialog(c, b, sctx.CanWrite)

	waiting, _, running, _ := b.contactTasks(sctx.Contact.Key)
	var preReviewing []service.Item
	for _, it := range running {
		if b.itemIsPreReviewing(it) {
			preReviewing = append(preReviewing, it)
		}
	}
	for _, it := range waiting {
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

func (b *boardView) buildInspectorSections(c *ui.Context, sctx bot.SlotContext) []bot.InspectorSection {
	b.bindTaskContact(sctx)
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
	if label, act := taskReviewAction(c, bv, item); act != nil {
		m.Separator()
		if m.Item(label).Chosen() {
			unavailable := i18n.T(c, "tasks_prompt_unavailable")
			run(func() {
				if !act() {
					kit.Toast(c, kit.Failed, unavailable)
				}
			})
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
	canWrite := sctx == nil || sctx.CanWrite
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
	savedMsg := i18n.T(c, "tasks_charter_saved")
	saveLead := func(ch service.Charter, lead string) {
		if !sctx.CanWrite {
			return
		}
		ch.Lead = lead
		bv.saveCharter(ch, ch.Revision, func(err error) {
			if err != nil {
				bv.postFailedToast(err.Error())
				return
			}
			bv.postToast(kit.Done, savedMsg)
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

	bindTip := i18n.T(c, "tasks_bind_project")
	ui.Column(c.Key("projects-tab")).FillWidth().Gap(4).Children(func() {
		ui.Row(c.Key("head")).FillWidth().Height(30).Padding(0, 4, 0, 8).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c.Key("t"), i18n.T(c, "tasks_bound_projects")).FontSize(kit.RowFont).TextColor(pal.HeadingInk()).Grow(1).MinWidth(0)
			kit.MenuButton(c.Key("bind-project"), "tasks-card-bind-"+contactKey, func(b ui.Element) {
				kit.IconLook(c, b.Disabled(!sctx.CanWrite || !hasUnbound), icons.Plus, bindTip, "", 24, false)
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
			ui.Box(c.Key("empty-wrap")).FillWidth().Padding(4, 8).Children(func() {
				kit.EmptyBox(c, "empty", i18n.T(c, "tasks_projects_empty"))
			})
			return
		}

		for _, proj := range bound {
			project := proj
			sources := bv.projectEngineeringSources(project.ProjectID)
			row := ui.Row(c.Key(project.ProjectID.String())).FillWidth().Padding(6, 8).Radius(pal.Radius).Gap(8).AlignItems(ui.Center)
			if row.Hovered() {
				row.Background(pal.Hover)
			}
			row.Children(func() {
				openBtn := ui.ButtonBase(c.Key("open")).Label(cmp.Or(project.Name, i18n.T(c, "tasks_no_project"))).Grow(1).Shrink(1).MinWidth(0).Gap(8).
					Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer).OnClick(func() {
					closeThen(func() { bv.openCharterDialog(project.ProjectID) })
				})
				openBtn.Children(func() {
					ui.Icon(c.Key("folder"), icons.Folder).FontSize(16).TextColor(pal.HeadingInk()).Shrink(0)
					ui.Column(c.Key("info")).Grow(1).Shrink(1).MinWidth(0).Gap(kit.TitleGap).Children(func() {
						ui.Text(c.Key("name"), cmp.Or(project.Name, i18n.T(c, "tasks_no_project"))).FontSize(kit.RowFont).TextColor(pal.Foreground).SingleLine().Ellipsis("…")
						if len(sources) > 0 {
							ui.Text(c.Key("src"), i18n.T(c, "tasks_sources_count", "count", len(sources))).FontSize(kit.CaptionFont).TextColor(pal.MutedForeground).SingleLine()
						}
					})
				})
				cfgLabel := i18n.T(c, "tasks_project_configure")
				srcLabel := i18n.T(c, "tasks_project_sources")
				fbLabel := i18n.T(c, "tasks_project_feedback")
				unbindLabel := i18n.T(c, "tasks_unbind_project")
				kit.MenuButton(c.Key("more"), "tasks-proj-more-"+project.ProjectID.String(), func(b ui.Element) {
					kit.IconLook(c, b, icons.EllipsisVertical, cfgLabel, "", 28, false)
					b.TextColor(pal.HeadingInk())
				}, func(m *kit.Menu) {
					if m.Item(cfgLabel).Chosen() {
						closeThen(func() { bv.openCharterDialog(project.ProjectID) })
					}
					if m.Item(srcLabel).Chosen() {
						closeThen(func() { bv.openSourcesDialog(project.ProjectID) })
					}
					if m.Item(fbLabel).Chosen() {
						closeThen(func() {
							if bv.router != nil {
								bv.router.openProjectFeedback(project.ProjectID)
							}
						})
					}
					m.Separator()
					if m.Item(unbindLabel).Disabled(!sctx.CanWrite).Chosen() {
						saveLead(project.Charter, service.LeadBot)
					}
				}, kit.MenuOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd})
			})
		}
	})
}

func (b *boardView) buildProfileStats(c *ui.Context, sctx bot.SlotContext) []bot.ProfileStat {
	b.bindTaskContact(sctx)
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

func renderStatusDot(c *ui.Context, status service.Status) {
	pal := theme.Of(c)
	dot := ui.Box(c.Key("dot")).Size(8, 8).Radius(4).Shrink(0)
	switch status {
	case service.InProgress:
		dot.Background(pal.Primary)
	case service.InReview:
		dot.Background(pal.Warning)
	case service.Done:
		dot.Background(pal.Success)
	case service.Failed:
		dot.Background(pal.Danger)
	default:
		dot.Border(1, pal.MutedForeground)
	}
}

// Resolve the target through the active Bot slot. Never place a draft in a
// different contact's conversation when the requested desk is unavailable.
func (b *boardView) bindTaskContact(s bot.SlotContext) {
	b.attachSlotContext(s.Services, s.Invalidate)
	b.setActiveContact(s.Contact.Key)
	b.mu.Lock()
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

func taskReviewAction(c *ui.Context, bv *boardView, it service.Item) (string, func() bool) {
	if !it.NeedsOwnerAction() {
		return "", nil
	}
	action := it.RequestedReviewAction()
	if !it.NeedsOwnerReview() {
		action = service.OwnerActionReply
	}
	if action == service.OwnerActionReply {
		prompt := i18n.T(c, "tasks_prompt_reply", "id", it.ID)
		return i18n.T(c, "tasks_menu_reply"), func() bool {
			if bv.fillTaskPrompt(it, prompt) {
				return true
			}
			return bv.openTaskContact(it)
		}
	}
	if it.Status == service.Done {
		action = service.OwnerActionConfirm
	}
	switch action {
	case service.OwnerActionConfirm, service.OwnerActionMerge:
		prompt := i18n.T(c, "tasks_prompt_"+action, "id", it.ID, "rev", it.Revision)
		return i18n.T(c, "tasks_menu_"+action), func() bool { return bv.fillTaskPrompt(it, prompt) }
	}
	return "", nil
}
