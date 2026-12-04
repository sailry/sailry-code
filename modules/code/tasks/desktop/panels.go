package desktop

import (
	"cmp"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	panelKindTaskDetail native.PanelKind = "tasks_detail"
	panelKindTimeline   native.PanelKind = "tasks_timeline"
	panelKindFeedback   native.PanelKind = "tasks_feedback"
	panelKindSession    native.PanelKind = "tasks_session"
)

type timelineFilter int

const (
	timelineFilterAll timelineFilter = iota
	timelineFilterWaiting
	timelineFilterRunning
	timelineFilterAbnormal
	timelineFilterDone
)

type taskLinkRouter struct {
	bv    *boardView
	mu    sync.RWMutex
	hosts []*native.App
}

func newTaskLinkRouter(bv *boardView) *taskLinkRouter {
	r := &taskLinkRouter{bv: bv}
	if bv != nil {
		bv.router = r
	}
	return r
}

func (r *taskLinkRouter) attachApp(app *native.App) {
	if r == nil || app == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.hosts {
		if existing == app {
			return
		}
	}
	r.hosts = append(r.hosts, app)
}

func (r *taskLinkRouter) activeApp() *native.App {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.hosts) == 0 {
		return nil
	}
	return r.hosts[len(r.hosts)-1]
}

func (r *taskLinkRouter) openTask(id uint64) {
	if r == nil || id == 0 {
		return
	}
	services := r.bv.getServices()
	if services.OpenPanelTab != nil {
		item, found := r.bv.item(id)
		title := fmt.Sprintf("#%d", id)
		busy := false
		if found {
			if t := strings.TrimSpace(item.Title); t != "" {
				title = fmt.Sprintf("#%d %s", item.ID, t)
			}
			busy = r.bv.itemHasRunningSession(item)
		}
		services.OpenPanelTab(view.PanelTabSpec{
			Kind:  string(panelKindTaskDetail),
			Key:   fmt.Sprintf("task:%d", id),
			Title: title,
			Icon:  icons.Tasks,
			Busy:  busy,
			Render: func(c *ui.Context) {
				renderTaskDetailPanel(c, r.bv, r, native.PanelTab{Kind: panelKindTaskDetail, ID: fmt.Sprintf("task:%d", id)})
			},
		})
		return
	}
	app := r.activeApp()
	if app == nil {
		return
	}
	app.Panel.Show(native.PanelTab{Kind: panelKindTaskDetail, ID: fmt.Sprintf("task:%d", id)})
	app.PanelOpen = true
}

func (r *taskLinkRouter) openTimeline(contactKey string, initial timelineFilter) {
	if r == nil || strings.TrimSpace(contactKey) == "" {
		return
	}
	services := r.bv.getServices()
	if services.OpenPanelTab != nil {
		title := "Tasks"
		if meta, ok := r.bv.executorInfo(contactKey); ok && meta.Name != "" {
			title = meta.Name
		}
		services.OpenPanelTab(view.PanelTabSpec{
			Kind:  string(panelKindTimeline),
			Key:   "timeline:" + contactKey,
			Title: title,
			Icon:  icons.Tasks,
			Render: func(c *ui.Context) {
				renderTimelinePanel(c, r.bv, r, contactKey, initial)
			},
		})
		return
	}
	app := r.activeApp()
	if app == nil {
		return
	}
	app.Panel.Show(native.PanelTab{Kind: panelKindTimeline, ID: contactKey})
	app.PanelOpen = true
}

func (r *taskLinkRouter) openProjectFeedback(project protocol.ProjectID) {
	if r == nil {
		return
	}
	services := r.bv.getServices()
	if services.OpenPanelTab != nil {
		title := cmp.Or(r.bv.projectName(project), "Feedback")
		services.OpenPanelTab(view.PanelTabSpec{
			Kind:  string(panelKindFeedback),
			Key:   "feedback:" + project.String(),
			Title: title,
			Icon:  icons.Inbox,
			Render: func(c *ui.Context) {
				renderFeedbackPanel(c, r.bv, project)
			},
		})
		return
	}
	app := r.activeApp()
	if app == nil {
		return
	}
	app.Panel.Show(native.PanelTab{Kind: panelKindFeedback, ID: project.String()})
	app.PanelOpen = true
}

func (r *taskLinkRouter) openInbox(id uint64) {
	r.openProjectFeedback(protocol.ProjectID{})
}

func (r *taskLinkRouter) openSession(node protocol.NodeID, sessionID protocol.SessionID) {
	if r == nil || sessionID == (protocol.SessionID{}) {
		return
	}
	services := r.bv.getServices()
	if node == (protocol.NodeID{}) {
		node = services.Node
	}
	title := ""
	if r.bv != nil {
		for _, item := range r.bv.itemsForSession(sessionID) {
			if t := strings.TrimSpace(item.Title); t != "" {
				title = t
				break
			}
		}
	}
	if services.OpenPanelTab != nil && services.MountConversation != nil {
		if title == "" {
			title = "Execution session"
		}
		tabKey := "session/" + node.String() + "/" + sessionID.String()
		services.OpenPanelTab(view.PanelTabSpec{
			Kind:  string(panelKindSession),
			Key:   tabKey,
			Title: title,
			Icon:  icons.Terminal,
			Render: func(c *ui.Context) {
				renderEmbeddedSessionPanel(c, r.bv, node, sessionID)
			},
		})
		return
	}
	if services.OpenSession != nil {
		services.OpenSession(node, sessionID)
		return
	}
	app := r.activeApp()
	if app == nil {
		return
	}
	app.Panel.Show(native.PanelTab{Kind: panelKindSession, ID: sessionID.String()})
	app.PanelOpen = true
}

func renderEmbeddedSessionPanel(c *ui.Context, bv *boardView, node protocol.NodeID, sessionID protocol.SessionID) {
	pal := theme.Of(c)
	services := bv.getServices()
	openFull := i18n.T(c, "tasks_session_open_page")
	body := ui.Column(c.Key("session-panel-" + sessionID.String())).Fill().MinWidth(0).MinHeight(0).Clip()
	body.Children(func() {
		live := ui.Column(c.Key("live")).Fill().MinWidth(0).MinHeight(0)
		mounted := ui.Local(live, "tasks-session-panel", func() view.Conversation {
			if services.MountConversation == nil {
				return view.Conversation{}
			}
			return services.MountConversation(view.ConversationSpec{
				Node:              node,
				Session:           sessionID,
				HideNewSession:    true,
				HideHistory:       true,
				HideModelControls: true,
				CanSend: func() bool {
					return services.Connected == nil || services.Connected()
				},
			})
		})
		if mounted.Close != nil {
			live.OnUnmount(mounted.Close)
		}
		live.Children(func() {
			current := sessionID
			if mounted.SelectedSession != nil {
				if sel := mounted.SelectedSession(); sel != (protocol.SessionID{}) {
					current = sel
				}
			}
			if current != (protocol.SessionID{}) && services.OpenSession != nil {
				ui.Row(c.Key("bar")).FillWidth().Shrink(0).Padding(6, 8, 0, 8).AlignItems(ui.Center).Children(func() {
					ui.Box(c.Key("gap")).Grow(1)
					kit.IconButton(c.Key("open-page"), icons.Maximize, openFull, 28, false).
						TextColor(pal.HeadingInk()).OnClick(func() {
						services.OpenSession(node, current)
					})
				})
			}
			if mounted.Render == nil {
				ui.Box(c.Key("unavailable")).Fill().Padding(16).Children(func() {
					kit.EmptyBox(c, "empty", i18n.T(c, "tasks_detail_not_found"))
				})
				return
			}
			mounted.Render(c)
		})
	})
}

func (r *taskLinkRouter) register(assembly *native.Assembly) {
	if assembly == nil {
		return
	}
	assembly.RegisterLinkScheme(native.LinkSchemeSpec{
		Scheme:    "sailry-task",
		Clickable: true,
		Handler:   r.handleTaskScheme,
		Decorate: func(c *ui.Context, _ protocol.NodeID, dest string) (native.LinkDecoration, bool) {
			tip := ""
			if candidate, ok := extractSchemeTarget(dest, "sailry-task"); ok && r.bv != nil {
				if id, ok := parseTaskToken(candidate); ok {
					if it, found := r.bv.item(id); found {
						tip = strings.TrimSpace(it.Title)
					}
				} else if it, found := r.bv.itemByWorkID(candidate); found {
					tip = strings.TrimSpace(it.Title)
				}
			}
			if tip == "" && c != nil {
				tip = i18n.T(c, "tasks_timeline_title")
			}
			return native.LinkDecoration{
				Icon:    icons.ListChecks,
				Tooltip: tip,
			}, true
		},
	})
	assembly.RegisterLinkScheme(native.LinkSchemeSpec{
		Scheme:    "sailry-inbox",
		Clickable: true,
		Handler:   r.handleInboxScheme,
		Decorate: func(c *ui.Context, _ protocol.NodeID, dest string) (native.LinkDecoration, bool) {
			tip := ""
			if candidate, ok := extractSchemeTarget(dest, "sailry-inbox"); ok && r.bv != nil {
				if id, err := strconv.ParseUint(candidate, 10, 64); err == nil && id != 0 {
					for _, inb := range r.bv.snapshot().Inbox {
						if inb.ID == id {
							tip = strings.TrimSpace(inb.Title)
							break
						}
					}
				}
			}
			if tip == "" && c != nil {
				tip = i18n.T(c, "tasks_feedback_title")
			}
			return native.LinkDecoration{
				Icon:    icons.Inbox,
				Tooltip: tip,
			}, true
		},
	})
	assembly.RegisterLinkScheme(native.LinkSchemeSpec{
		Scheme:    "sailry-session",
		Clickable: true,
		Handler:   r.handleSessionScheme,
		Decorate: func(c *ui.Context, _ protocol.NodeID, _ string) (native.LinkDecoration, bool) {
			tip := ""
			if c != nil {
				tip = i18n.T(c, "tasks_session_title")
			}
			return native.LinkDecoration{
				Icon:    icons.Terminal,
				Tooltip: tip,
			}, true
		},
	})
}

func parseTaskToken(raw string) (uint64, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimLeft(s, "#")
	if len(s) >= 2 && (s[0] == 'T' || s[0] == 't') && s[1] == '-' {
		s = s[2:]
	}
	if s == "" {
		return 0, false
	}
	id, err := strconv.ParseUint(s, 10, 64)
	if err != nil || id == 0 {
		return 0, false
	}
	return id, true
}

func extractSchemeTarget(rawURL, wantScheme string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(parsed.Scheme, wantScheme) {
		return "", false
	}
	candidate := strings.Trim(parsed.Host, "/")
	if candidate == "" {
		candidate = strings.Trim(parsed.Opaque, "/")
	}
	if candidate == "" {
		candidate = strings.Trim(parsed.Path, "/")
	}
	if slash := strings.IndexByte(candidate, '/'); slash >= 0 {
		candidate = candidate[:slash]
	}
	candidate = strings.TrimSpace(candidate)
	return candidate, candidate != ""
}

func (r *taskLinkRouter) handleTaskScheme(_ *ui.Context, target native.LinkTarget, _ native.LinkActions) error {
	candidate, ok := extractSchemeTarget(target.URL, "sailry-task")
	if !ok {
		return nil
	}
	if id, ok := parseTaskToken(candidate); ok {
		r.openTask(id)
		return nil
	}
	if item, ok := r.bv.itemByWorkID(candidate); ok {
		r.openTask(item.ID)
	}
	return nil
}

func (r *taskLinkRouter) handleInboxScheme(_ *ui.Context, target native.LinkTarget, _ native.LinkActions) error {
	candidate, ok := extractSchemeTarget(target.URL, "sailry-inbox")
	if !ok {
		return nil
	}
	id, err := strconv.ParseUint(candidate, 10, 64)
	if err != nil || id == 0 {
		return nil
	}
	r.openInbox(id)
	return nil
}

func (r *taskLinkRouter) handleSessionScheme(_ *ui.Context, target native.LinkTarget, _ native.LinkActions) error {
	candidate, ok := extractSchemeTarget(target.URL, "sailry-session")
	if !ok {
		return nil
	}
	var sid protocol.SessionID
	if err := sid.UnmarshalText([]byte(candidate)); err == nil {
		r.openSession(target.Node, sid)
	}
	return nil
}

func scopeContactKey(scope string) string {
	_, rest, ok := strings.Cut(scope, "#bot:")
	if !ok {
		return ""
	}
	_, contactKey, ok := strings.Cut(rest, ":")
	if !ok {
		return ""
	}
	return strings.TrimSpace(contactKey)
}

func isBotChatPanelScope(state *native.PanelState) bool {
	return state != nil && strings.HasPrefix(state.Scope, "page/"+string(PageID)+"#bot:")
}

func isGroupChatPanelScope(state *native.PanelState) bool {
	return isBotChatPanelScope(state) && strings.Contains(state.Scope, ":team:")
}

func registerTaskPanelResources(assembly *native.Assembly, bv *boardView, router *taskLinkRouter) {
	if assembly == nil {
		return
	}
	bind := func(host native.PanelResourceHost) {
		router.attachApp(host.App)
	}
	// Task detail and execution session tabs open dynamically on click via
	// services.OpenPanelTab and are intentionally NOT registered as manual
	// right-panel "+" picker entries. Only Timeline (Order 25) and Group-only
	// Project Feedback (Order 30) appear in the picker, after Browser (10)
	// and Terminal (20).
	assembly.RegisterPanelResource(native.PanelResource{
		Kind:      panelKindTimeline,
		Label:     "tasks_tab_tasks",
		Icon:      icons.Tasks,
		Order:     25,
		Keystroke: "secondary-shift-k",
		Available: isBotChatPanelScope,
		Open: func(state *native.PanelState) {
			state.Show(native.PanelTab{Kind: panelKindTimeline})
		},
		Render: func(c *ui.Context, state *native.PanelState, tab native.PanelTab) {
			contactKey := strings.TrimSpace(tab.ID)
			if contactKey == "" && state != nil {
				contactKey = scopeContactKey(state.Scope)
			}
			renderTimelinePanel(c, bv, router, contactKey, timelineFilterAll)
		},
	}, bind)
	assembly.RegisterPanelResource(native.PanelResource{
		Kind:      panelKindFeedback,
		Label:     "tasks_feedback_title",
		Icon:      icons.Inbox,
		Order:     30,
		Keystroke: "secondary-shift-j",
		Available: isGroupChatPanelScope,
		Open: func(state *native.PanelState) {
			state.Show(native.PanelTab{Kind: panelKindFeedback})
		},
		Render: func(c *ui.Context, _ *native.PanelState, tab native.PanelTab) {
			var pid protocol.ProjectID
			_ = pid.UnmarshalText([]byte(tab.ID))
			renderFeedbackPanel(c, bv, pid)
		},
	}, bind)
}

func statusPillColors(pal *theme.Palette, status service.Status) (fg, bg ui.Color) {
	switch status {
	case service.Done:
		return pal.Success, pal.Success.Alpha(0.14)
	case service.Failed:
		return pal.Danger, pal.Danger.Alpha(0.14)
	case service.InReview:
		return pal.Warning, pal.Warning.Alpha(0.14)
	case service.InProgress:
		return pal.Primary, pal.Primary.Alpha(0.14)
	default:
		return pal.MutedForeground, pal.Secondary
	}
}

func renderTaskDetailSection(c *ui.Context, key, heading string, count int, body func()) {
	pal := theme.Of(c)
	ui.Column(c.Key(key)).FillWidth().MinWidth(0).Gap(10).Margin(18, 0, 0, 0).Padding(14, 0, 0, 0).
		BorderWidth(1, 0, 0, 0).BorderColor(pal.Border).Children(func() {
		ui.Row(c.Key("h")).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, heading).FontSize(14).TextColor(pal.MutedForeground).SingleLine()
			if count > 0 {
				ui.Text(c.Key("n"), fmt.Sprint(count)).FontSize(14).TextColor(pal.HeadingInk()).SingleLine()
			}
		})
		body()
	})
}

func renderTaskNumberedList(c *ui.Context, key string, items []string) {
	pal := theme.Of(c)
	ink := pal.Foreground.Alpha(0.86)
	ui.Column(c.Key(key)).FillWidth().Gap(8).Children(func() {
		for i, line := range items {
			ui.Row(c.Key(i)).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
				ui.Box(c.Key("n")).Size(20, 20).Radius(6).Margin(1, 0, 0, 0).Background(pal.Foreground.Alpha(0.06)).Center().Shrink(0).Children(func() {
					ui.Text(c, fmt.Sprint(i+1)).FontSize(12).TextColor(pal.MutedForeground).SingleLine()
				})
				ui.Text(c.Key("t"), line).FontSize(14).LineHeight(1.6).TextColor(ink).Grow(1).Shrink(1).MinWidth(0)
			})
		}
	})
}

func renderTaskDetailPanel(c *ui.Context, bv *boardView, router *taskLinkRouter, tab native.PanelTab) {
	pal := theme.Of(c)
	faint := pal.HeadingInk()
	rawID := strings.TrimPrefix(tab.ID, "task:")
	id, _ := strconv.ParseUint(rawID, 10, 64)
	item, found := bv.item(id)
	if !found {
		ui.Column(c.Key("not-found")).Fill().Center().Padding(24).Children(func() {
			ui.Text(c, i18n.T(c, "tasks_detail_not_found")).FontSize(14).TextColor(pal.MutedForeground)
		})
		return
	}
	projName := bv.projectName(item.Project)
	records := bv.taskRecords(item.ID)
	running := bv.itemHasRunningSession(item)
	ui.Scroll(c.Key("task-detail-scroll")).Fill().Children(func() {
		ui.Column(c.Key("body")).FillWidth().MinWidth(0).Padding(20, 22, 28, 22).Children(func() {
			// Top bar: status pill + monospace #ID + optional vertical overflow menu.
			ui.Row(c.Key("top")).FillWidth().MinHeight(28).AlignItems(ui.Center).Gap(8).Children(func() {
				fg, bg := statusPillColors(pal, item.Status)
				ui.Row(c.Key("status")).Height(24).PaddingX(9).Radius(12).Gap(6).Background(bg).AlignItems(ui.Center).Shrink(0).Children(func() {
					if running {
						kit.Loader(c, 12)
					} else {
						ui.Box(c.Key("dot")).Size(6, 6).Radius(3).Background(fg)
					}
					ui.Text(c, statusLabel(c, item.Status)).FontSize(14).TextColor(fg).SingleLine()
				})
				ui.Text(c.Key("id"), fmt.Sprintf("#%d", item.ID)).FontSize(14).Font("monospace").TextColor(faint).SingleLine().Shrink(0)
				ui.Spacer(c)
				if !item.Finished() {
					menuID := fmt.Sprintf("task-detail-more-%d", item.ID)
					kit.MenuButton(c.Key("more"), menuID, func(b ui.Element) {
						open := kit.MenuOpen(c, menuID)
						kit.IconLook(c, b, icons.EllipsisVertical, i18n.T(c, "tasks_menu_cancel"), "", 28, open)
						b.TextColor(faint)
					}, func(m *kit.Menu) {
						if m.Item(i18n.T(c, "tasks_menu_cancel")).Danger().Chosen() {
							bv.cancelTask(item, func(err error) {
								if err != nil {
									kit.Toast(c, kit.Failed, err.Error())
								}
							})
						}
					})
				}
			})

			// Title: clean editorial weight (not heavy bold).
			ui.Text(c.Key("title"), strings.TrimSpace(item.Title)).
				FontSize(18).FontWeight(500).LineHeight(1.4).TextColor(pal.Foreground).FillWidth().Margin(12, 0, 0, 0)

			// Muted metadata line: executor, project, branch, updated time, separated by faint dots.
			ui.Row(c.Key("meta")).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Margin(8, 0, 0, 0).Children(func() {
				sep := func(key string) { ui.Box(c.Key(key)).Size(3, 3).Radius(1.5).Background(faint) }
				first := true
				part := func(key string, draw func()) {
					if !first {
						sep(key + "-sep")
					}
					first = false
					draw()
				}
				execKey := cmp.Or(item.ContactExecutor(), item.SourceGroup)
				if meta, ok := bv.executorInfo(execKey); ok && meta.Name != "" {
					part("exec", func() {
						ui.Row(c.Key("exec")).Gap(6).AlignItems(ui.Center).Children(func() {
							if meta.Kind == "group" {
								kit.SquadAvatar(c, meta.ID, meta.MemberAvatars, 20)
							} else {
								kit.BotAvatar(c, cmp.Or(meta.Icon, kit.BotAvatarFor(meta.ID)), 20)
							}
							ui.Text(c, meta.Name).FontSize(14).TextColor(faint).SingleLine()
						})
					})
				}
				if projName != "" {
					part("proj", func() {
						ui.Text(c.Key("proj"), projName).FontSize(14).TextColor(faint).SingleLine()
					})
				}
				if branch := strings.TrimSpace(item.Branch); branch != "" {
					part("branch", func() {
						ui.Row(c.Key("branch")).Gap(4).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, icons.GitBranch).FontSize(13).TextColor(faint)
							ui.Text(c, branch).FontSize(14).Font("monospace").TextColor(faint).SingleLine()
						})
					})
				}
				if item.UpdatedAt > 0 {
					part("at", func() {
						ui.Text(c.Key("at"), kit.FormatTimestampMs(item.UpdatedAt)).FontSize(14).FontFeatures("tnum").TextColor(faint).SingleLine()
					})
				}
			})

			// Linked execution session card: opens embedded right-panel session tab without leaving Bot chat.
			if item.Assignment != (protocol.SessionID{}) && router != nil {
				ui.Column(c.Key("linked-session")).FillWidth().Padding(10, 12).Gap(6).Radius(12).Margin(14, 0, 0, 0).
					Background(pal.Foreground.Alpha(0.03)).Border(1, pal.Border).Children(func() {
					ui.Text(c.Key("label"), i18n.T(c, "tasks_detail_sessions")).FontSize(14).TextColor(faint).SingleLine()
					sessTitle := cmp.Or(strings.TrimSpace(item.Title), i18n.T(c, "tasks_session_title"))
					row := ui.ButtonBase(c.Key("open-session")).Label(sessTitle).FillWidth().MinWidth(0).
						Padding(7, 8).Radius(8).Gap(10).AlignItems(ui.Center).Cursor(ui.CursorPointer).
						OnClick(func() {
							router.openSession(cmp.Or(item.ExecutionNode, item.Node), item.Assignment)
						})
					if row.Hovered() {
						row.Background(pal.Hover)
					}
					row.Children(func() {
						ui.Row(c.Key("icon")).Size(16, 16).Center().Shrink(0).Children(func() {
							switch {
							case running:
								kit.Loader(c, 13)
							case item.Status == service.Done:
								ui.Icon(c, icons.Check).FontSize(14).TextColor(pal.Success)
							case item.Status == service.Failed:
								ui.Icon(c, icons.TriangleAlert).FontSize(14).TextColor(pal.Danger)
							default:
								renderStatusDot(c, item.Status)
							}
						})
						ui.Text(c.Key("title"), sessTitle).FontSize(14).TextColor(pal.Foreground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
						ui.Icon(c.Key("open"), icons.ChevronRight).FontSize(14).TextColor(faint).Shrink(0)
					})
				})
			}

			// Decision box when waiting on owner confirmation or reply.
			if item.NeedsOwnerAction() {
				ui.Column(c.Key("decision")).FillWidth().Gap(8).Padding(12, 14).Radius(12).Margin(18, 0, 0, 0).
					Background(pal.Warning.Alpha(0.06)).Border(1, pal.Warning.Alpha(0.35)).Children(func() {
					headKey := "tasks_detail_owner_ask"
					if strings.TrimSpace(item.OwnerAsk) == "" && strings.TrimSpace(item.NeedsInput) != "" {
						headKey = "tasks_detail_needs_input"
					}
					ui.Text(c.Key("ask-head"), i18n.T(c, headKey)).FontSize(14).TextColor(pal.Warning).SingleLine()
					ask := cmp.Or(strings.TrimSpace(item.OwnerAsk), strings.TrimSpace(item.NeedsInput))
					if ask != "" {
						ui.Text(c.Key("ask"), ask).FontSize(14).LineHeight(1.6).TextColor(pal.Foreground.Alpha(0.9)).FillWidth()
					}
					if item.Status == service.InReview && item.NeedsOwnerReview() {
						ui.Row(c.Key("actions")).Gap(8).Margin(4, 0, 0, 0).Children(func() {
							label := i18n.T(c, "tasks_menu_confirm")
							if item.OwnerAction == service.OwnerActionMerge {
								label = i18n.T(c, "tasks_menu_merge")
							}
							kit.Primary(c.Key("accept"), label, false).Children(func() {
								ui.Text(c, label)
							}).OnClick(func() {
								bv.acceptTask(item, func(err error) {
									if err != nil {
										kit.Toast(c, kit.Failed, err.Error())
									}
								})
							})
							if !item.Finished() {
								kit.Secondary(c.Key("cancel"), i18n.T(c, "tasks_menu_cancel")).OnClick(func() {
									bv.cancelTask(item, func(err error) {
										if err != nil {
											kit.Toast(c, kit.Failed, err.Error())
										}
									})
								})
							}
						})
					}
				})
			}

			// Description rendered as Markdown so inline code / backticks look crisp.
			if desc := strings.TrimSpace(item.Description); desc != "" {
				ui.Column(c.Key("desc")).FillWidth().MinWidth(0).Margin(20, 0, 0, 0).Children(func() {
					kit.Markdown(c.Key("md"), desc, kit.MarkdownProps{Variant: kit.MarkdownChat}).FillWidth()
				})
			}

			mdSection := func(key, label, value string) {
				trimmed := strings.TrimSpace(value)
				if trimmed == "" {
					return
				}
				renderTaskDetailSection(c, key, label, 0, func() {
					kit.Markdown(c.Key("md"), trimmed, kit.MarkdownProps{Variant: kit.MarkdownChat}).FillWidth()
				})
			}
			mdSection("failure", i18n.T(c, "tasks_detail_failure"), item.FailureReason)
			mdSection("progress", i18n.T(c, "tasks_detail_progress"), item.Progress)
			mdSection("delivery", i18n.T(c, "tasks_detail_delivery"), item.Delivery)

			// Structured report sections (Done / Skipped).
			if sections := item.ReportSections.Items(); len(sections) > 0 {
				for idx, sec := range sections {
					s := sec
					renderTaskDetailSection(c, fmt.Sprintf("sec-%d", idx), s.Title, 0, func() {
						if s.Desc != "" {
							ui.Text(c.Key("d"), s.Desc).FontSize(14).LineHeight(1.6).TextColor(pal.MutedForeground).FillWidth()
						}
						if s.Content != "" {
							kit.Markdown(c.Key("body"), s.Content, kit.MarkdownProps{Variant: kit.MarkdownChat}).FillWidth()
						}
					})
				}
			}

			// Acceptance criteria numbered list.
			if criteria := item.AcceptanceCriteria.Items(); len(criteria) > 0 {
				renderTaskDetailSection(c, "criteria", i18n.T(c, "tasks_detail_criteria"), len(criteria), func() {
					renderTaskNumberedList(c, "list", criteria)
				})
			}

			// Chronological task activity timeline.
			if len(records) > 0 {
				renderTaskDetailSection(c, "timeline", i18n.T(c, "tasks_detail_timeline"), len(records), func() {
					ui.Column(c.Key("rows")).FillWidth().Gap(6).Children(func() {
						for idx, rec := range records {
							ui.Row(c.Key(idx)).FillWidth().Gap(8).Padding(2, 0).AlignItems(ui.Center).Children(func() {
								ui.Text(c.Key("kind"), string(rec.Kind)).FontSize(14).TextColor(pal.Foreground.Alpha(0.86)).SingleLine()
								if rec.Text != "" {
									ui.Text(c.Key("note"), rec.Text).FontSize(14).TextColor(pal.MutedForeground).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
								} else {
									ui.Spacer(c)
								}
								if stamp := kit.FormatTimestampMs(rec.At); stamp != "" {
									ui.Text(c.Key("at"), stamp).FontSize(12).FontFeatures("tnum").TextColor(faint).SingleLine()
								}
							})
						}
					})
				})
			}
		})
	})
}

func renderTimelinePanel(c *ui.Context, bv *boardView, router *taskLinkRouter, contactKey string, initial timelineFilter) {
	pal := theme.Of(c)
	waiting, abnormal, running, recentDone := bv.contactTasks(contactKey)
	root := ui.Column(c.Key("timeline-" + contactKey)).Fill()
	filter := ui.Local(root, "filter", func() int { return int(initial) })
	root.Children(func() {
		ui.Column(c.Key("head")).FillWidth().Padding(14, 16, 8, 16).Gap(8).Children(func() {
			ui.Text(c.Key("title"), i18n.T(c, "tasks_timeline_title")).FontSize(16).FontWeight(600).TextColor(pal.Foreground)
			labels := []string{
				i18n.T(c, "tasks_timeline_all"),
				i18n.T(c, "tasks_waiting"),
				i18n.T(c, "tasks_running"),
				i18n.T(c, "tasks_abnormal"),
				i18n.T(c, "tasks_done"),
			}
			kit.Segmented(c.Key("seg"), "tasks-timeline-filter-"+contactKey, filter, labels, kit.SegmentedProps{Block: true}).FillWidth()
		})
		ui.Scroll(c.Key("scroll")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			ui.Column(c.Key("body")).FillWidth().Padding(0, 12, 16, 12).Gap(4).Children(func() {
				switch timelineFilter(*filter) {
				case timelineFilterWaiting:
					renderTaskGroups(c, bv, router, contactKey, waiting, nil, nil, nil, nil, nil, true)
				case timelineFilterRunning:
					renderTaskGroups(c, bv, router, contactKey, nil, nil, running, nil, nil, nil, true)
				case timelineFilterAbnormal:
					renderTaskGroups(c, bv, router, contactKey, nil, abnormal, nil, nil, nil, nil, true)
				case timelineFilterDone:
					renderTaskGroups(c, bv, router, contactKey, nil, nil, nil, recentDone, nil, nil, true)
				default:
					renderTaskGroups(c, bv, router, contactKey, waiting, abnormal, running, recentDone, nil, nil, true)
				}
			})
		})
	})
}

func renderFeedbackPanel(c *ui.Context, bv *boardView, project protocol.ProjectID) {
	pal := theme.Of(c)
	st := bv.snapshot()
	var openTriage []service.TriageItem
	for _, tr := range st.TriageItems {
		if tr.Status != service.TriageOpen {
			continue
		}
		if project != (protocol.ProjectID{}) && tr.Project != project {
			continue
		}
		openTriage = append(openTriage, tr)
	}
	ui.Scroll(c.Key("feedback-scroll")).Fill().Children(func() {
		ui.Column(c.Key("body")).FillWidth().Padding(16).Gap(10).Children(func() {
			ui.Text(c.Key("title"), i18n.T(c, "tasks_feedback_title")).FontSize(16).FontWeight(600).TextColor(pal.Foreground)
			if len(openTriage) == 0 {
				kit.EmptyBox(c, "empty", i18n.T(c, "tasks_feedback_empty"))
				return
			}
			for _, tr := range openTriage {
				item := tr
				ui.Column(c.Key(item.ID)).FillWidth().Gap(8).Padding(12, 14).Radius(10).
					Background(pal.Foreground.Alpha(0.03)).Border(1, pal.Border).Children(func() {
					ui.Text(c.Key("t"), item.Title).FontSize(14).FontWeight(500).TextColor(pal.Foreground)
					if item.Summary != "" {
						ui.Text(c.Key("s"), item.Summary).FontSize(14).LineHeight(1.55).TextColor(pal.MutedForeground).MaxLines(3).Ellipsis("…")
					}
					ui.Row(c.Key("actions")).Gap(8).Margin(4, 0, 0, 0).Children(func() {
						promoteLabel := i18n.T(c, "tasks_feedback_promote")
						kit.Primary(c.Key("promote"), promoteLabel, false).Children(func() {
							ui.Text(c, promoteLabel)
						}).OnClick(func() {
							bv.promoteTriage(item.Project, item.ID, func(err error) {
								if err != nil {
									kit.Toast(c, kit.Failed, err.Error())
								}
							})
						})
						kit.Secondary(c.Key("dismiss"), i18n.T(c, "tasks_feedback_dismiss")).OnClick(func() {
							bv.dismissTriage(item.Project, item.ID, func(err error) {
								if err != nil {
									kit.Toast(c, kit.Failed, err.Error())
								}
							})
						})
					})
				})
			}
		})
	})
}

func renderSessionPanel(c *ui.Context, tab native.PanelTab) {
	pal := theme.Of(c)
	ui.Column(c.Key("session-panel")).Fill().Padding(16).Gap(8).Children(func() {
		ui.Text(c.Key("title"), i18n.T(c, "tasks_session_title")).FontSize(16).FontWeight(600).TextColor(pal.Foreground)
		ui.Text(c.Key("id"), tab.ID).FontSize(14).TextColor(pal.MutedForeground)
	})
}
