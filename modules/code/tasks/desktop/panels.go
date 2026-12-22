package desktop

import (
	"cmp"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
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
	bv          *boardView
	mu          sync.RWMutex
	host        *native.App
	sessionTabs map[string]view.Conversation
	tabs        map[string]*liveTaskTab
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
	r.host = app
}

func (r *taskLinkRouter) activeApp() *native.App {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.host
}

func (r *taskLinkRouter) openTask(id uint64) {
	if r == nil || id == 0 {
		return
	}
	services := r.bv.getServices()
	if services.OpenPanelTab != nil {
		titleFor := func() string {
			if item, found := r.bv.item(id); found {
				if t := strings.TrimSpace(item.Title); t != "" {
					return fmt.Sprintf("#%d %s", item.ID, t)
				}
			}
			return fmt.Sprintf("#%d", id)
		}
		busyFor := func() bool {
			item, found := r.bv.item(id)
			return found && r.bv.itemIsBusy(item)
		}
		r.openLive(services, titleFor, busyFor, view.PanelTabSpec{
			Kind:      string(panelKindTaskDetail),
			OwnsInset: true,
			Key:       fmt.Sprintf("task:%d", id),
			Title:     titleFor(),
			TitleFunc: titleFor,
			Icon:      icons.Tasks,
			OnClose:   func() { r.bv.releaseTaskDetail(id) },
			Busy:      busyFor(),
			BusyFunc:  busyFor,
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
	app.Notify()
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
	app.Notify()
}

func (r *taskLinkRouter) openInbox(id uint64) {
	if r != nil && r.bv != nil && id != 0 {
		for _, inb := range r.bv.snapshot().Inbox {
			if inb.ID == id {
				if inb.Item != 0 {
					r.openTask(inb.Item)
					return
				}
				r.openProjectFeedback(inb.Project)
				return
			}
		}
	}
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
	if services.OpenPanelTab != nil && services.MountConversation != nil {
		titleFor := func() string {
			if r.bv != nil {
				if title, _, _ := r.bv.sessionActivity(node, sessionID); title != "" {
					return title
				}
				for _, item := range r.bv.itemsForSession(node, sessionID) {
					if t := strings.TrimSpace(item.Title); t != "" {
						return t
					}
				}
			}
			return "Execution session"
		}
		busyFor := func() bool {
			return r.bv != nil && r.bv.sessionRunning(node, sessionID)
		}
		scope := cmp.Or(r.bv.activeScope(), "default")
		tabKey := "session/" + scope + "/" + node.String() + "/" + sessionID.String()
		r.mu.Lock()
		if r.sessionTabs == nil {
			r.sessionTabs = make(map[string]view.Conversation)
		}
		mounted, exists := r.sessionTabs[tabKey]
		if !exists || mounted.Render == nil {
			mounted = services.MountConversation(view.ConversationSpec{
				Node:           node,
				Session:        sessionID,
				ReadOnly:       true,
				HideNewSession: true,
				HideHistory:    true,
				HideTurnMenus:  true,
			})
			if mounted.Render != nil {
				r.sessionTabs[tabKey] = mounted
			}
		}
		r.mu.Unlock()
		r.openLive(services, titleFor, busyFor, view.PanelTabSpec{
			Kind:      string(panelKindSession),
			Key:       tabKey,
			Title:     titleFor(),
			TitleFunc: titleFor,
			Icon:      icons.Terminal,
			Busy:      busyFor(),
			BusyFunc:  busyFor,
			Render: func(c *ui.Context) {
				renderEmbeddedSessionPanel(c, r.bv, node, sessionID, mounted)
			},
			OnClose: func() {
				r.mu.Lock()
				cur, ok := r.sessionTabs[tabKey]
				if ok {
					delete(r.sessionTabs, tabKey)
				}
				r.mu.Unlock()
				if ok && cur.Close != nil {
					cur.Close()
				}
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
	app.Notify()
}

func (r *taskLinkRouter) openArtifact(node protocol.NodeID, sessionID protocol.SessionID, artifactID protocol.ArtifactID, title string) {
	if r == nil || sessionID == (protocol.SessionID{}) || artifactID == (protocol.ArtifactID{}) {
		return
	}
	services := r.bv.getServices()
	if node == (protocol.NodeID{}) {
		node = services.Node
	}
	if services.OpenArtifact != nil && services.OpenArtifact(node, sessionID, artifactID, title) {
		return
	}
	r.openSession(node, sessionID)
}

func renderEmbeddedSessionPanel(c *ui.Context, bv *boardView, node protocol.NodeID, sessionID protocol.SessionID, mounted view.Conversation) {
	services := bv.getServices()
	body := ui.Column().Key("session-panel-"+sessionID.String()).Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Overflow(style.Clip))
	body.Children(func() {
		live := ui.Column().Key("live").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0))
		live.Children(func() {
			current := sessionID
			if mounted.SelectedSession != nil {
				if sel := mounted.SelectedSession(); sel != (protocol.SessionID{}) {
					current = sel
				}
			}
			if current != (protocol.SessionID{}) && services.OpenSession != nil {
				ui.Row().Key("bar").Style(style.Width(style.Fill), style.Shrink(0), style.Padding(6, 8, 0, 8), style.Align(style.Center)).Children(func() {
					ui.Box().Key("gap").Style(style.Grow(1))
					ui.Dynamic(func() {
						kit.IconButton(c, icons.Maximize, i18n.T(c, "tasks_session_open_page"), 28, false).Key("open-page").
							Style(style.TextColor(theme.Of(c).Foreground)).OnClick(func() { services.OpenSession(node, current) })
					})
				})
			}
			if mounted.Render == nil {
				ui.Box().Key("unavailable").Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16)).Children(func() {
					ui.Dynamic(func() { kit.EmptyBox(c, "empty", i18n.T(c, "tasks_detail_not_found")) })
				})
				return
			}
			mounted.Render(c)
		})
	})
}

func (r *taskLinkRouter) markdownProps(c *ui.Context, node protocol.NodeID) kit.MarkdownProps {
	props := kit.MarkdownProps{Variant: kit.MarkdownChat}
	if r == nil {
		return props
	}
	props.DecorateLink = func(dest string) (*ui.SVG, style.Color, string, bool) {
		switch {
		case strings.HasPrefix(dest, "sailry-task:"):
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
			return icons.ListChecks, style.Color{}, tip, true
		case strings.HasPrefix(dest, "sailry-session:"):
			tip := ""
			if c != nil {
				tip = i18n.T(c, "tasks_session_title")
			}
			return icons.Terminal, style.Color{}, tip, true
		case strings.HasPrefix(dest, "sailry-artifact:"):
			tip := ""
			if sid, aid, ok := parseArtifactLinkTarget(dest); ok && r.bv != nil {
				tip = r.bv.cachedArtifactTitle(sid, aid)
			}
			if tip == "" && c != nil {
				tip = i18n.T(c, "tasks_artifact_title")
			}
			return icons.FileText, style.Color{}, tip, true
		case strings.HasPrefix(dest, "sailry-inbox:"):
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
			return icons.Inbox, style.Color{}, tip, true
		}
		return nil, style.Color{}, "", false
	}
	props.OnLink = func(dest string) {
		switch {
		case strings.HasPrefix(dest, "sailry-task:"):
			_ = r.handleTaskScheme(c, native.LinkTarget{Node: node, URL: dest}, native.LinkActions{})
		case strings.HasPrefix(dest, "sailry-session:"):
			_ = r.handleSessionScheme(c, native.LinkTarget{Node: node, URL: dest}, native.LinkActions{})
		case strings.HasPrefix(dest, "sailry-artifact:"):
			_ = r.handleArtifactScheme(c, native.LinkTarget{Node: node, URL: dest}, native.LinkActions{})
		case strings.HasPrefix(dest, "sailry-inbox:"):
			_ = r.handleInboxScheme(c, native.LinkTarget{Node: node, URL: dest}, native.LinkActions{})
		case ui.SafeToOpen(dest):
			c.OpenURL(dest)
		}
	}
	return props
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
	assembly.RegisterLinkScheme(native.LinkSchemeSpec{
		Scheme:    "sailry-artifact",
		Clickable: true,
		Handler:   r.handleArtifactScheme,
		Decorate: func(c *ui.Context, _ protocol.NodeID, dest string) (native.LinkDecoration, bool) {
			tip := ""
			if sid, aid, ok := parseArtifactLinkTarget(dest); ok && r.bv != nil {
				tip = r.bv.cachedArtifactTitle(sid, aid)
			}
			if tip == "" && c != nil {
				tip = i18n.T(c, "tasks_artifact_title")
			}
			return native.LinkDecoration{
				Icon:    icons.FileText,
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

func parseArtifactLinkTarget(rawURL string) (protocol.SessionID, protocol.ArtifactID, bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(parsed.Scheme, "sailry-artifact") {
		return protocol.SessionID{}, protocol.ArtifactID{}, false
	}
	var sessionRaw, artifactRaw string
	if host := strings.Trim(parsed.Host, "/"); host != "" {
		sessionRaw = host
		artifactRaw = strings.Trim(parsed.Path, "/")
	} else {
		raw := strings.Trim(cmp.Or(parsed.Opaque, parsed.Path), "/")
		var ok bool
		sessionRaw, artifactRaw, ok = strings.Cut(raw, "/")
		if !ok {
			return protocol.SessionID{}, protocol.ArtifactID{}, false
		}
	}
	if slash := strings.IndexByte(artifactRaw, '/'); slash >= 0 {
		artifactRaw = artifactRaw[:slash]
	}
	var sid protocol.SessionID
	var aid protocol.ArtifactID
	if err := sid.UnmarshalText([]byte(strings.TrimSpace(sessionRaw))); err != nil || sid == (protocol.SessionID{}) {
		return protocol.SessionID{}, protocol.ArtifactID{}, false
	}
	if err := aid.UnmarshalText([]byte(strings.TrimSpace(artifactRaw))); err != nil || aid == (protocol.ArtifactID{}) {
		return protocol.SessionID{}, protocol.ArtifactID{}, false
	}
	return sid, aid, true
}

func (r *taskLinkRouter) handleArtifactScheme(_ *ui.Context, target native.LinkTarget, _ native.LinkActions) error {
	sid, aid, ok := parseArtifactLinkTarget(target.URL)
	if !ok {
		return nil
	}
	node := cmp.Or(target.Node, r.bv.getServices().Node)
	var route protocol.NodeID
	for _, it := range r.bv.snapshot().Items {
		n, id := r.bv.process(it)
		if id != sid || (it.Node != node && n != node) {
			continue
		}
		if route != (protocol.NodeID{}) && route != n {
			return nil
		}
		route = n
	}
	title := r.bv.cachedArtifactTitle(sid, aid)
	r.openArtifact(cmp.Or(route, node), sid, aid, title)
	return nil
}

func (r *taskLinkRouter) handleSessionScheme(_ *ui.Context, target native.LinkTarget, _ native.LinkActions) error {
	candidate, ok := extractSchemeTarget(target.URL, "sailry-session")
	if !ok {
		return nil
	}
	var sid protocol.SessionID
	if err := sid.UnmarshalText([]byte(candidate)); err == nil {
		node := cmp.Or(target.Node, r.bv.getServices().Node)
		var route protocol.NodeID
		for _, it := range r.bv.snapshot().Items {
			n, id := r.bv.process(it)
			if id != sid || (it.Node != node && n != node) {
				continue
			}
			if route != (protocol.NodeID{}) && route != n {
				return nil
			}
			route = n
		}
		r.openSession(cmp.Or(route, node), sid)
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

func registerTaskPanelResources(assembly *native.Assembly, bv *boardView, router *taskLinkRouter) {
	if assembly == nil {
		return
	}
	bind := func(host native.PanelResourceHost) {
		router.attachApp(host.App)
	}
	// Task detail and execution session tabs open dynamically on click via
	// services.OpenPanelTab and are intentionally NOT registered as manual
	// right-panel "+" picker entries. Only Timeline (Order 25) and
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
		OwnsInset: true,
		Label:     "tasks_feedback_title",
		Icon:      icons.Inbox,
		Order:     30,
		Keystroke: "secondary-shift-j",
		Available: isBotChatPanelScope,
		Open: func(state *native.PanelState) {
			state.Show(native.PanelTab{Kind: panelKindFeedback})
		},
		Render: func(c *ui.Context, state *native.PanelState, tab native.PanelTab) {
			sel := feedbackFor(c, state.Scope)
			if tab.ID != "" {
				var pid protocol.ProjectID
				_ = pid.UnmarshalText([]byte(tab.ID))
				sel = feedbackFor(c, state.Scope+"/project/"+tab.ID)
				sel.contact, sel.project = "", pid
			}
			renderFeedbackPanel(c, bv, sel)
		},
	}, bind)
}

func taskStatus(c *ui.Context, bv *boardView, item service.Item) (string, style.Color, style.Color) {
	pal := theme.Of(c)
	switch {
	case bv.itemIsPreReviewing(item):
		return i18n.T(c, "tasks_reviewing"), pal.Info, pal.Info.Alpha(0.14)
	case !item.Finished() && strings.TrimSpace(item.NeedsInput) != "" || item.RequestedReviewAction() == service.OwnerActionReply:
		return i18n.T(c, "tasks_detail_needs_input"), pal.Warning, pal.Warning.Alpha(0.14)
	case item.NeedsOwnerReview():
		return i18n.T(c, "tasks_in_review"), pal.Warning, pal.Warning.Alpha(0.14)
	default:
		fg, bg := statusPillColors(pal, item.Status)
		return statusLabel(c, item.Status), fg, bg
	}
}

func statusPillColors(pal *theme.Palette, status service.Status) (fg, bg style.Color) {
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

func renderTaskDetailSection(c *ui.Context, key, heading string, summaryReady bool, body func()) {
	pal := theme.Of(c)
	section := ui.Column().Key(key).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Margin(20, 0, 0, 0))
	open := ui.NewSignal(key != "background" && key != "dialog-activity")
	section.Children(func() {
		if key == "timeline" || key == "dialog-activity" {
			ui.Box().Key("divider").Style(style.Width(style.Fill), style.Height(1), style.Background(pal.WorkspaceBorder()), style.Margin(0, 0, 8, 0))
		}
		btn := ui.ButtonBase().Key("toggle").Label(heading).Expanded(open).Style(style.Width(style.Fill), style.MinWidth(0), style.Height(24), style.Gap(6), style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer))
		ink := pal.MutedForeground
		btn.Group()
		btn.OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
			ui.Icon(func() *ui.SVG {
				if open.Get() {
					return icons.ChevronDown
				}
				return icons.ChevronRight
			}).Style(style.FontSize(14), style.TextColor(ink), style.GroupHover(style.TextColor(pal.Foreground)), style.Shrink(0))

			ui.Text(heading).Key("h").Style(style.FontSize(kit.RowFont), style.TextColor(ink), style.GroupHover(style.TextColor(pal.Foreground)), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
			if summaryReady {
				ui.Icon(icons.CircleCheck).Style(style.FontSize(14), style.TextColor(pal.Success), style.Shrink(0))
				ui.Text(i18n.T(c, "tasks_detail_summary_ready")).Style(style.FontSize(kit.BadgeFont), style.SingleLine(true), style.TextColor(pal.Success), style.Shrink(0))
			}
		})
		ui.Dynamic(func() {
			if open.Get() {
				body()
			}
		})
	})
}

func taskRecordTitle(c *ui.Context, rec service.TaskRecord, bv *boardView) string {
	switch rec.Kind {
	case service.RecordCreated:
		return i18n.T(c, "tasks_record_created")
	case service.RecordEdited:
		return i18n.T(c, "tasks_record_edited")
	case service.RecordMoved:
		if rec.Status != "" && rec.Status != rec.PreviousStatus {
			return i18n.T(c, "tasks_record_moved", "stage", statusLabel(c, rec.Status))
		}
		if rec.Owner == rec.PreviousOwner {
			return i18n.T(c, "tasks_record_updated")
		}
		fallthrough
	case service.RecordReassigned:
		owner := strings.TrimSpace(rec.Owner)
		if owner == "" {
			return i18n.T(c, "tasks_record_owner_cleared")
		}
		if bv != nil {
			if meta, ok := bv.executorInfo(owner); ok && meta.Name != "" {
				owner = meta.Name
			}
		}
		return i18n.T(c, "tasks_record_reassigned", "owner", owner)
	case service.RecordSessionLinked, service.RecordExecutionLinked:
		return i18n.T(c, "tasks_record_linked")
	case service.RecordExecutionEvent:
		switch rec.State {
		case service.ExecutionStarted:
			return i18n.T(c, "tasks_record_started")
		case service.ExecutionDelivered:
			return i18n.T(c, "tasks_record_delivered")
		default:
			return i18n.T(c, "tasks_record_execution")
		}
	case service.RecordNodeWork:
		if rec.Status != "" && rec.Status != rec.PreviousStatus {
			return i18n.T(c, "tasks_record_moved", "stage", statusLabel(c, rec.Status))
		}
		if rec.WorkState == protocol.ProjectTaskWorkSubmitted {
			// A retained submission is not necessarily an applied delivery.
			return i18n.T(c, "tasks_record_submission_received")
		}
		return i18n.T(c, "tasks_record_execution")
	case service.RecordStartIntent:
		return i18n.T(c, "tasks_record_start_requested")
	case service.RecordStartFailed:
		return i18n.T(c, "tasks_record_start_failed")
	case service.RecordProgress:
		return i18n.T(c, "tasks_detail_progress")
	case service.RecordNeedsInput:
		return i18n.T(c, "tasks_detail_needs_input")
	case service.RecordInputAnswered:
		return i18n.T(c, "tasks_record_input_answered")
	case service.RecordDelivered:
		return i18n.T(c, "tasks_record_delivered")
	case service.RecordReturned:
		return i18n.T(c, "tasks_record_returned")
	case service.RecordAccepted:
		return i18n.T(c, "tasks_record_accepted")
	default:
		return i18n.T(c, "tasks_record_updated")
	}
}

func taskRecordVisual(pal *theme.Palette, rec service.TaskRecord) (*ui.SVG, style.Color) {
	switch rec.Kind {
	case service.RecordCreated:
		return icons.Plus, pal.MutedForeground
	case service.RecordEdited:
		return icons.Pencil, pal.MutedForeground
	case service.RecordAccepted, service.RecordDelivered:
		return icons.Check, pal.Success
	case service.RecordReturned:
		return icons.Undo, pal.Warning
	case service.RecordStartFailed:
		return icons.CircleX, pal.Danger
	case service.RecordNeedsInput:
		return icons.TriangleAlert, pal.Warning
	case service.RecordInputAnswered:
		return icons.Check, pal.Primary
	case service.RecordReassigned:
		return icons.CircleUser, pal.MutedForeground
	case service.RecordSessionLinked, service.RecordExecutionLinked:
		return icons.Inbox, pal.MutedForeground
	case service.RecordStartIntent:
		return icons.Play, pal.Primary
	case service.RecordExecutionEvent:
		switch rec.State {
		case service.ExecutionDelivered:
			return icons.Check, pal.Success
		case service.ExecutionStarted:
			return icons.Play, pal.Primary
		default:
			return icons.Terminal, pal.Primary
		}
	case service.RecordMoved, service.RecordNodeWork:
		if rec.Kind == service.RecordMoved && rec.Status == rec.PreviousStatus && rec.Owner != rec.PreviousOwner {
			return icons.CircleUser, pal.MutedForeground
		}
		if rec.WorkState == protocol.ProjectTaskWorkSubmitted {
			if rec.Status == service.InReview && rec.Status != rec.PreviousStatus {
				return icons.Check, pal.Success
			}
			return icons.Terminal, pal.MutedForeground
		}
		if rec.Status == service.Done {
			return icons.Check, pal.Success
		}
		if rec.Status == service.Failed {
			return icons.CircleX, pal.Danger
		}
		if rec.Status == service.InReview {
			return icons.TriangleAlert, pal.Warning
		}
		return icons.Terminal, pal.Primary
	default:
		return icons.Pencil, pal.MutedForeground
	}
}

func renderTaskNumberedList(c *ui.Context, key string, items []string) {
	pal := theme.Of(c)
	ink := pal.Foreground.Alpha(0.86)
	ui.Column().Key(key).Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		for i, line := range items {
			ui.Row().Key(i).Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Start)).Children(func() {
				ui.Box().Key("n").Style(style.MinWidth(17), style.Height(17), style.PaddingX(3), style.Radius(5), style.Margin(1, 0, 0, 0), style.Background(pal.Foreground.Alpha(0.06)), style.Align(style.Center), style.Justify(style.Center), style.Shrink(0)).Children(func() {
					ui.Text(fmt.Sprint(i+1)).Style(style.FontSize(kit.CountFont), style.TextColor(pal.MutedForeground), style.SingleLine(true))
				})
				ui.Text(line).Key("t").Style(style.FontSize(kit.RowFont), style.LineHeight(1.6), style.TextColor(ink), style.Grow(1), style.Shrink(1), style.MinWidth(0))
			})
		}
	})
}

func renderDeliveryChecks(c *ui.Context, bv *boardView, item service.Item) {
	check := item.Acceptance
	required := bv.needsDeliveryCheck(item)
	changed := required && check.State == "passed"
	run := required && check.State != "running" && item.PreReviewTurn == (protocol.TurnID{}) && bv.canWriteTasks()
	if check.State == "" && !run {
		return
	}
	pal := theme.Of(c)
	state, ink := i18n.T(c, "tasks_checks_blocked"), pal.Warning
	switch {
	case changed:
		state = i18n.T(c, "tasks_checks_changed")
	case check.State == "", check.State == "pending":
		state, ink = i18n.T(c, "tasks_checks_not_run"), pal.MutedForeground
	case check.State == "running":
		state, ink = i18n.T(c, "tasks_checks_running"), pal.Info
	case check.State == "failed":
		state, ink = i18n.T(c, "tasks_checks_failed"), pal.Danger
	case check.State == "passed":
		state, ink = i18n.T(c, "tasks_checks_passed"), pal.Success
	}
	renderTaskDetailSection(c, "checks", i18n.T(c, "tasks_detail_checks"), false, func() {
		ui.Row().Key("check-status").Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(state).Style(style.FontSize(kit.RowFont), style.TextColor(ink), style.Shrink(0))
			if sha := check.Commit; sha != "" {
				label := ui.Text(sha[:min(8, len(sha))]).Style(style.Font("monospace"), style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
				kit.Tooltip(c, label, sha)
			}
			if run {
				ui.Spacer()
				label := i18n.T(c, "tasks_checks_retry")
				if changed || check.State == "" || check.State == "pending" {
					label = i18n.T(c, "tasks_checks_run")
				}
				binding := bv.bindingID()
				kit.Secondary(c, label).Key("recheck").Disabled(bv.reviewActionPending(item.ID)).
					OnClick(func() {
						if binding == bv.bindingID() {
							bv.submitReviewAction(item, "card_recheck")
						}
					})
			}
		})
		if detail := strings.TrimSpace(check.Detail); !changed && detail != "" && (!item.NeedsOwnerAction() || detail != strings.TrimSpace(item.OwnerAsk)) {
			ui.Text(detail).Key("detail").Style(style.Width(style.Fill), style.MinWidth(0), style.FontSize(kit.RowFont), style.LineHeight(1.5), style.TextColor(pal.Description()))
		}
	})
}

// Keep related actions together at their natural width. Narrow panes can
// wrap the group without shrinking the buttons or clipping their labels.
func taskActions(c *ui.Context) ui.Element {
	return ui.Row().Key("actions").Style(style.Width(style.Fill), style.MinWidth(0), style.Shrink(0), style.Wrap(true), style.Gap(8), style.Align(style.Center), style.Justify(style.End))
}

func renderTaskDetailPanel(c *ui.Context, bv *boardView, router *taskLinkRouter, tab native.PanelTab) {
	renderTaskDetail(c, bv, router, tab, false)
}

// A board publication can concern an entirely different task. Keep the
// mounted document until one of its own inputs changes.
type taskDocument struct {
	item                            service.Item
	binding                         uint64
	found, busy, known              bool
	project, reviewer, sessionTitle string
	owner                           executorMeta
	node                            protocol.NodeID
	session                         protocol.SessionID
}

func (b *boardView) document(id uint64) taskDocument {
	item, found := b.item(id)
	d := taskDocument{item: item, binding: b.bindingID(), found: found}
	if found {
		d.project = b.projectName(item.Project)
		d.owner, _ = b.executorInfo(cmp.Or(item.ContactExecutor(), item.SourceGroup))
		if b.itemIsPreReviewing(item) && !item.PendingDeliveryCheck() {
			r, _ := b.executorInfo(cmp.Or(item.ReviewerRole, item.SourceGroup, item.ContactExecutor()))
			d.reviewer = r.Name
		}
		d.node, d.session = b.process(item)
		d.sessionTitle, d.busy, d.known = b.sessionActivity(d.node, d.session)
	}
	return d
}

func sameTaskDocument(a, b taskDocument) bool {
	return a.item == b.item && a.binding == b.binding && a.found == b.found &&
		a.busy == b.busy && a.known == b.known && a.project == b.project && a.reviewer == b.reviewer &&
		a.sessionTitle == b.sessionTitle && a.node == b.node && a.session == b.session &&
		sameExecutor(a.owner, b.owner)
}

func sameExecutor(a, b executorMeta) bool {
	return a.Key == b.Key && a.Kind == b.Kind && a.ID == b.ID &&
		a.Name == b.Name && a.Icon == b.Icon && slices.Equal(a.MemberAvatars, b.MemberAvatars)
}

type taskDetailLayout struct {
	inset             float32
	split, pairFields bool
}

func renderTaskDetail(c *ui.Context, bv *boardView, router *taskLinkRouter, tab native.PanelTab, dialog bool) {
	projection := bv.observe(c)
	scroll := ui.NewScrollState()
	var selection *taskAskSelectionState
	var selectedRevision, selectedBinding uint64
	id, _ := strconv.ParseUint(strings.TrimPrefix(tab.ID, "task:"), 10, 64)
	detail := projection.detail(id)
	document := ui.NewMemoFunc(func() taskDocument {
		projection.data.read()
		return bv.document(id)
	}, sameTaskDocument)
	layout := ui.NewMemo(func() taskDetailLayout {
		w := c.Size().Get().Width
		if dialog {
			if wideTaskDialog(w) {
				return taskDetailLayout{inset: 24, split: true}
			}
			return taskDetailLayout{inset: 16, pairFields: w >= 432}
		}
		if w >= 360 {
			return taskDetailLayout{inset: 18}
		}
		return taskDetailLayout{inset: kit.PanelInset}
	})
	ui.Dynamic(func() {
		pal := theme.Of(c)
		faint := pal.SecondaryInk()
		doc := document.Get()
		item := doc.item
		if !doc.found {
			ui.Column().Key("not-found").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(24)).Children(func() {
				ui.Text(i18n.T(c, "tasks_detail_not_found")).Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground))
			})
			return
		}
		projName := doc.project
		running := doc.busy
		reviewing := bv.itemIsPreReviewing(item)
		waitingInput := !item.Finished() && strings.TrimSpace(item.NeedsInput) != ""

		title := strings.TrimSpace(item.Title)
		description := strings.TrimSpace(item.Description)
		hasDelivery := strings.TrimSpace(item.Delivery) != "" || strings.TrimSpace(item.PendingDelivery) != ""
		mdProps := router.markdownProps(c, item.Node)
		ask := cmp.Or(strings.TrimSpace(item.OwnerAsk), strings.TrimSpace(item.NeedsInput))
		options := waitingInput && !item.NeedsOwnerReview()
		// Keep lengthy prompts in the document so the action never crowds out the scroll area.
		longAsk := strings.Contains(ask, "\n") || shouldCollapseTaskMarkdown(ask, 48)
		panel := ui.Column().Key(tab.ID).Style(style.Width(style.Fill), style.MinHeight(0), style.MinWidth(0))
		var titleRef ui.Element
		if binding := bv.bindingID(); selection == nil || selectedRevision != item.Revision || selectedBinding != binding {
			selection = newAskSelection()
			selectedRevision, selectedBinding = item.Revision, binding
		}
		l := layout.Get()
		inset := l.inset
		if dialog {
			panel.Style(style.MaxHeight(func() float32 { return min(c.Size().Get().Height-52, 680) }))
		} else {
			panel.Style(style.Height(style.Fill))
		}
		panel.Children(func() {
			header := ui.Row().Key("top").Style(style.Width(style.Fill), style.MinWidth(0), style.Height(44), style.Padding(12, inset, 4, inset), style.Shrink(0), style.Align(style.Center), style.Gap(8))
			if dialog {
				// Align the status with the dialog close control and reserve its hit area.
				header.Style(style.Height(52), style.Padding(0, 48, 0, inset), style.BorderWidth(0, 0, 1, 0), style.BorderColor(pal.WorkspaceBorder()))
			}
			header.Children(func() {
				if dialog {
					label := ui.Text(i18n.T(c, "tasks_detail_dialog")).Key("kind").Style(style.FontSize(kit.RowFont), style.TextColor(faint), style.MinWidth(0), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…"))
					kit.Tooltip(c, label, i18n.T(c, "tasks_detail_dialog"))
					ui.Text("/").Style(style.FontSize(kit.RowFont), style.TextColor(faint))
					ui.Text(fmt.Sprintf("#T-%d", item.ID)).Key("id").Style(style.FontSize(kit.RowFont), style.FontFeatures("tnum"), style.TextColor(faint), style.SingleLine(true), style.Shrink(0))
					ui.Spacer()
				} else {
					ui.Text(fmt.Sprintf("#%d", item.ID)).Key("id").Style(style.FontSize(kit.RowFont), style.FontFeatures("tnum"), style.TextColor(faint), style.SingleLine(true), style.Shrink(0))
					ui.Show(func() bool {
						scroll.Y()
						bounds, bar := titleRef.Bounds(), header.Bounds()
						return bounds.H > 0 && bounds.Y+bounds.H <= bar.Y+bar.H+4
					}, func() {

						ui.Text(title).Key("compact-title").Style(style.FontSize(kit.RowFont), style.TextColor(pal.Foreground), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					})
				}
				pillLabel, fg, bg := taskStatus(c, bv, item)
				ui.Row().Key("status").Style(style.Height(24), style.PaddingX(9), style.Radius(12), style.Gap(6), style.Background(bg), style.Align(style.Center), style.Shrink(0)).Children(func() {
					if running || reviewing {
						kit.Loader(c, 12)
					} else {
						ui.Box().Key("dot").Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(fg))
					}
					ui.Text(pillLabel).Style(style.FontSize(kit.RowFont), style.TextColor(fg), style.SingleLine(true))
				})
			})

			body := func() {
				ui.Column().Key("body").Style(style.Width(style.Fill), style.MinWidth(0)).Children(func() {
					if !dialog {
						ui.Text(title).Key("title").Ref(&titleRef).Style(style.Width(style.Fill), style.MinWidth(0), style.FontSize(kit.PageTitleFont), style.LineHeight(1.4), style.TextColor(pal.Foreground))
						ui.Row().Key("meta").Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true), style.Gap(12), style.Align(style.Center), style.Margin(8, 0, 0, 0)).Children(func() {
							if meta := doc.owner; meta.Name != "" {
								ui.Row().Key("exec").Style(style.MinWidth(0), style.Shrink(1), style.Gap(6), style.Align(style.Center)).Children(func() {
									if meta.Kind == "group" {
										kit.SquadAvatar(c, meta.ID, meta.MemberAvatars, 18)
									} else {
										kit.BotAvatar(c, cmp.Or(meta.Icon, kit.BotAvatarFor(meta.ID)), 18)
									}
									ui.Text(meta.Name).Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
								})
							}
							if projName != "" {
								ui.Row().Key("proj").Style(style.MinWidth(0), style.Shrink(1), style.Gap(4), style.Align(style.Center)).Children(func() {
									ui.Icon(icons.Folder).Style(style.FontSize(13), style.TextColor(faint))
									ui.Text(projName).Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
								})
							}
							if branch := strings.TrimSpace(item.Branch); branch != "" {
								ui.Row().Key("branch").Style(style.MinWidth(0), style.Shrink(1), style.Gap(4), style.Align(style.Center)).Children(func() {
									ui.Icon(icons.GitBranch).Style(style.FontSize(13), style.TextColor(faint))
									ui.Text(branch).Style(style.FontSize(kit.RowFont), style.Font("monospace"), style.TextColor(pal.MutedForeground), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
								})
							}
							if item.UpdatedAt > 0 {
								ui.Row().Key("at").Style(style.Gap(4), style.Align(style.Center)).Children(func() {
									ui.Icon(icons.Clock).Style(style.FontSize(13), style.TextColor(faint))
									ui.Text(kit.FormatTimestampMs(item.UpdatedAt)).Style(style.FontSize(kit.RowFont), style.FontFeatures("tnum"), style.TextColor(pal.MutedForeground), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
								})
							}
						})

						ui.Box().Key("rule").Style(style.Width(style.Fill), style.Height(1), style.Margin(16, 0, 0, 0), style.Background(pal.WorkspaceBorder()))
					} else if description != "" && !hasDelivery {
						ui.Column().Key("intro").Style(style.Width(style.Fill), style.MinWidth(0), style.Margin(14, 0, 0, 0)).Children(func() { kit.Markdown(c, description, mdProps).Key("desc").Style(style.Width(style.Fill)) })
					}
					// The Bot is preparing the delivery summary.
					if reviewing && !item.PendingDeliveryCheck() {
						bodyText := i18n.T(c, "tasks_pre_review_detail_body_generic")
						if strings.TrimSpace(doc.reviewer) != "" {
							bodyText = i18n.T(c, "tasks_pre_review_detail_body", "reviewer", doc.reviewer)
						}
						ui.Column().Key("pre-review").Style(style.Width(style.Fill), style.Gap(6), style.Padding(12, 14), style.Radius(pal.RadiusLg), style.Margin(14, 0, 0, 0), style.Background(pal.Info.Alpha(0.06)), style.BorderWidth(1), style.BorderColor(pal.Info.Alpha(0.35))).Children(func() {
							ui.Row().Key("head").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
								kit.Loader(c, 13)
								ui.Text(i18n.T(c, "tasks_pre_review_detail_title")).Key("title").Style(style.FontSize(kit.RowFont), style.TextColor(pal.Info), style.SingleLine(true))
							})
							ui.Text(bodyText).Key("body").Style(style.FontSize(kit.RowFont), style.LineHeight(1.6), style.TextColor(pal.Foreground.Alpha(0.9)), style.Width(style.Fill))
						})
					}

					if item.NeedsOwnerAction() && (options || longAsk) {
						decision := ui.Column().Key("decision").Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Margin(16, 0, 0, 0))
						decision.Children(func() {
							if !options {
								ui.Text(i18n.T(c, "tasks_detail_owner_ask")).Key("prompt-label").Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground))
							}
							kit.Markdown(c, ask, mdProps).Key("ask").Style(style.Width(style.Fill))
							if options {
								renderTaskAskOptions(c, selection, bv, item, item.NeedsInputOptions.Slice(), nil, false)
							}
						})
					}
					mdSection := func(key, label, value string, collapseRunes int) {
						trimmed := strings.TrimSpace(value)
						if trimmed == "" {
							return
						}
						if dialog && (key == "delivery" || key == "pending-delivery") {
							ui.Column().Key(key).Style(style.Width(style.Fill), style.MinWidth(0), style.Margin(16, 0, 0, 0), style.Gap(8)).Children(func() {
								ui.Row().Key("heading").Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(6)).Children(func() {
									ui.Text(label).Style(style.FontSize(kit.RowFont), style.TextColor(faint), style.Grow(1), style.MinWidth(0))
									if key == "delivery" && item.PreReviewStatus == service.PreReviewPassed {
										ui.Icon(icons.CircleCheck).Style(style.FontSize(14), style.TextColor(pal.Success))
										ui.Text(i18n.T(c, "tasks_detail_summary_ready")).Style(style.FontSize(kit.BadgeFont), style.TextColor(pal.Success))
									}
								})
								kit.Markdown(c, trimmed, mdProps).Key("md").Style(style.Width(style.Fill))
							})
							return
						}
						renderTaskDetailSection(c, key, label, key == "delivery" && item.PreReviewStatus == service.PreReviewPassed, func() {
							if collapseRunes > 0 {
								renderCollapsibleTaskMarkdown(c, "md", trimmed, collapseRunes, mdProps)
								return
							}
							kit.Markdown(c, trimmed, mdProps).Key("md").Style(style.Width(style.Fill))
						})
					}
					mdSection("failure", i18n.T(c, "tasks_detail_failure"), item.FailureReason, 0)
					mdSection("progress", i18n.T(c, "tasks_detail_progress"), item.Progress, 0)

					ui.Dynamic(func() {
						projection.access.read()
						detail.review.read()
						renderDeliveryChecks(c, bv, item)
					})
					mdSection("delivery", i18n.T(c, "tasks_detail_delivery"), item.Delivery, 260)
					mdSection("pending-delivery", i18n.T(c, "tasks_detail_pending_delivery"), item.PendingDelivery, 260)
					if node, session := doc.node, doc.session; session != (protocol.SessionID{}) && router != nil {
						liveTitle, busy, known := doc.sessionTitle, doc.busy, doc.known
						sessTitle := cmp.Or(strings.TrimSpace(liveTitle), title)
						if sessTitle == "" || dialog && sessTitle == title {
							sessTitle = i18n.T(c, "tasks_detail_sessions")
						}
						row := ui.ButtonBase().Key("open-session").Label(sessTitle).Style(style.Width(style.Fill), style.MinWidth(0), style.Height(38), style.Margin(12, 0, 0, 0), style.PaddingX(10), style.Background(pal.Foreground.Alpha(0.045)), style.Radius(pal.Radius), style.Gap(9), style.Align(style.Center), style.Cursor(style.CursorPointer)).
							OnClick(func() {
								router.openSession(node, session)
							})
						row.Style(style.Hover(style.Background(pal.Hover)))
						row.Children(func() {
							ui.Row().Key("icon").Style(style.Width(16), style.Height(16), style.Align(style.Center), style.Justify(style.Center), style.Shrink(0)).Children(func() {
								switch {
								case busy:
									kit.Loader(c, 13)
								case item.Status == service.Done:
									ui.Icon(icons.Check).Style(style.FontSize(14), style.TextColor(pal.Success))
								case item.Status == service.Failed:
									ui.Icon(icons.TriangleAlert).Style(style.FontSize(14), style.TextColor(pal.Danger))
								default:
									ui.Icon(icons.Terminal).Style(style.FontSize(14), style.TextColor(faint))
								}
							})
							ui.Text(sessTitle).Key("title").Style(style.FontSize(kit.RowFont), style.TextColor(pal.Foreground), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0))
							ui.Show(func() bool {
								return known && sessTitle != i18n.T(c, "tasks_detail_sessions") && row.Size().Get().Width >= 316
							}, func() {
								ui.Text(i18n.T(c, "tasks_detail_sessions")).Key("label").Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground), style.SingleLine(true), style.Shrink(0))
							})
							if !known && !item.Finished() {
								ui.Text(i18n.T(c, "tasks_session_unknown")).Key("unknown").Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground), style.SingleLine(true), style.Shrink(0))
							}
							ui.Icon(icons.ChevronRight).Key("open").Style(style.FontSize(14), style.TextColor(faint), style.Shrink(0))
						})
					}
					ui.Dynamic(func() {
						detail.artifacts.read()
						if artifacts := bv.taskArtifacts(item); len(artifacts) > 0 {
							renderTaskDetailSection(c, "artifacts", i18n.T(c, "tasks_detail_artifacts"), false, func() {
								ui.Column().Key("artifact-cards").Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8)).Children(func() {
									for _, art := range artifacts {
										a := art
										title := cmp.Or(strings.TrimSpace(a.Title), i18n.T(c, "tasks_artifact_title"))
										summary := strings.TrimSpace(a.Summary)
										card := ui.ButtonBase().Key(a.ID.String()).Label(title).Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(10, 12), style.Radius(pal.RadiusLg), style.Background(pal.Foreground.Alpha(0.03)), style.BorderWidth(1), style.BorderColor(pal.Border), style.Cursor(style.CursorPointer))
										card.Style(style.Hover(style.Background(pal.Hover)))
										card.OnClick(func() {
											node, _ := bv.process(item)
											router.openArtifact(node, item.Assignment, a.ID, title)
										}).Children(func() {
											ui.Row().Key("row").Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(10)).Children(func() {
												ui.Icon(icons.FileText).Key("icon").Style(style.FontSize(16), style.TextColor(pal.MutedForeground), style.Shrink(0))
												ui.Column().Key("meta").Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
													ui.Text(title).Key("title").Style(style.FontSize(kit.RowFont), style.TextColor(pal.Foreground), style.SingleLine(true), style.Ellipsis("…"), style.Width(style.Fill))
													if summary != "" {
														ui.Text(summary).Key("summary").Style(style.FontSize(kit.CaptionFont), style.TextColor(pal.MutedForeground), style.SingleLine(true), style.Ellipsis("…"), style.Width(style.Fill))
													}
												})
												ui.Icon(icons.ChevronRight).Key("open").Style(style.FontSize(14), style.TextColor(pal.MutedForeground), style.Shrink(0))
											})
										})
									}
								})
							})
						}
					})

					// Structured report sections (collapsible: title + desc shown by default, full content on click).
					if sections := item.ReportSections.Items(); len(sections) > 0 {
						renderTaskDetailSection(c, "sections", i18n.T(c, "tasks_detail_sections"), false, func() {
							ui.Column().Key("cards").Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8)).Children(func() {
								for idx, sec := range sections {
									renderTaskReportSection(c, idx, sec, mdProps)
								}
							})
						})
					}

					if criteria := item.AcceptanceCriteria.Items(); len(criteria) > 0 {
						if dialog {
							renderDialogCriteria(c, criteria, mdProps)
						} else {
							renderTaskDetailSection(c, "criteria", i18n.T(c, "tasks_detail_criteria"), false, func() {
								renderTaskNumberedList(c, "list", criteria)
							})
						}
					}
					if !dialog {
						mdSection("desc", i18n.T(c, "tasks_detail_description"), item.Description, 220)
					} else if hasDelivery && description != "" {
						renderTaskDetailSection(c, "background", i18n.T(c, "tasks_detail_background"), false, func() { kit.Markdown(c, description, mdProps).Key("md").Style(style.Width(style.Fill)) })
					}
					// Activity records are stored oldest first.
					ui.Dynamic(func() {
						detail.history.read()
						records, historyFailed := bv.taskRecords(item.ID)
						if historyFailed || len(records) > 0 {
							key := "timeline"
							if dialog {
								key = "dialog-activity"
							}
							renderTaskDetailSection(c, key, i18n.T(c, "tasks_detail_timeline"), false, func() {
								if historyFailed {
									taskActions(c).Children(func() {
										kit.Secondary(c, i18n.T(c, "tasks_detail_retry_activity")).Key("retry").OnClick(func() { bv.retryTaskRecords(item.ID) })
									})
									return
								}
								renderTaskActivity(c, bv, records, mdProps)
							})
						}
					})
				})
			}
			if dialog {
				renderTaskDialogBody(c, doc, l, body)
			} else {
				kit.InspectorScroll(c).TrackScroll(scroll).Key("task-detail-scroll").Style(style.Padding(4, inset, 20, inset)).Children(body)
			}

			if item.NeedsOwnerAction() && !options {
				if longAsk {
					ask = ""
				}
				ui.Dynamic(func() {
					projection.access.read()
					detail.review.read()
					renderTaskDecisionFooter(c, bv, item, ask, mdProps, inset, dialog, l.split)
				})
			} else if options {
				taskDecisionBar(c, "ask-footer", inset, dialog).Children(func() {
					renderTaskAskOptions(c, selection, bv, item, item.NeedsInputOptions.Slice(), nil, true)
				})
			}
		})
	})
}

func taskDecisionBar(c *ui.Context, key string, inset float32, dialog bool) ui.Element {
	footer := ui.Column().Key(key).Style(style.Width(style.Fill), style.MinWidth(0), style.Shrink(0), style.Gap(12), style.Padding(13, inset, 16, inset), style.BorderWidth(1, 0, 0, 0), style.BorderColor(theme.Of(c).WorkspaceBorder()))
	if dialog {
		footer.Style(style.PaddingRight(18))
	}
	return footer
}

func renderTaskDecisionFooter(c *ui.Context, bv *boardView, item service.Item, ask string, props kit.MarkdownProps, inset float32, dialog, inline bool) {
	label, act := taskReviewAction(c, bv, item, bv.canWriteTasks())
	binding := bv.bindingID()
	canCancel := !item.Finished() && bv.canWriteTasks()
	if act == nil && ask == "" && !canCancel {
		return
	}
	pal := theme.Of(c)

	footer := taskDecisionBar(c, "footer", inset, dialog)
	if inline {
		footer.Style(style.Direction(style.Horizontal), style.Align(style.Center), style.Justify(style.End))
	}
	footer.Children(func() {
		if ask != "" {
			question := ui.Row().Key("question").Style(style.MinWidth(0), style.Gap(8), style.Align(style.Start))
			if inline {
				question.Style(style.Grow(1), style.Basis(0))
			} else {
				question.Style(style.Width(style.Fill))
			}
			question.Children(func() {
				if !dialog {
					ui.Icon(icons.ShieldQuestion).Style(style.FontSize(16), style.TextColor(pal.MutedForeground)).Style(style.MarginTop(4)).Style(style.Shrink(0))
				}
				ui.Column().Key("text").Style(style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() { kit.Markdown(c, ask, props).Key("ask").Style(style.Width(style.Fill)) })
			})
		}
		if act == nil && !canCancel {
			return
		}
		busy := bv.reviewActionPending(item.ID)
		var actions ui.Element
		if inline {
			actions = ui.Row().Key("actions").Style(style.Gap(8), style.Align(style.Center), style.Shrink(0))
		} else {
			actions = taskActions(c)
		}
		actions.Children(func() {
			if canCancel {
				kit.Secondary(c, i18n.T(c, "tasks_menu_cancel")).Key("cancel").Disabled(busy).OnClick(func() {
					if binding != bv.bindingID() {
						return
					}
					bv.cancelTask(c, item, func(err error) {
						if err != nil {
							kit.Toast(c, kit.Failed, err.Error())
						}
					})
				})
			}
			if act != nil {
				kit.PrimaryBusy(c, label, false, busy).Key("act").OnClick(act)
			}
		})
	})
}

const taskActivityCollapseRuneLimit = 120

func shouldCollapseTaskMarkdown(raw string, maxRunes int) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	if maxRunes > 0 && len([]rune(trimmed)) > maxRunes {
		return true
	}
	if strings.Contains(trimmed, "```") {
		return true
	}
	lines := 0
	for _, line := range strings.Split(trimmed, "\n") {
		lt := strings.TrimSpace(line)
		if lt == "" {
			continue
		}
		lines++
		if lines > 4 {
			return true
		}
		if strings.HasPrefix(lt, "|") && strings.Contains(lt, "---") {
			return true
		}
	}
	return false
}

func renderCollapsibleTaskMarkdown(c *ui.Context, key, raw string, maxRunes int, mdProps kit.MarkdownProps) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return
	}
	if !shouldCollapseTaskMarkdown(trimmed, maxRunes) {
		kit.Markdown(c, trimmed, mdProps).Key(key).Style(style.Width(style.Fill))
		return
	}
	pal := theme.Of(c)
	card := ui.Column().Key(key).Style(style.Width(style.Fill), style.MinWidth(0), style.Radius(pal.RadiusLg), style.Background(pal.Foreground.Alpha(0.03)), style.BorderWidth(1), style.BorderColor(pal.Border), style.Overflow(style.Clip))
	expanded := ui.NewSignal(false)
	preview := taskRecordPreviewLine(trimmed)
	card.Children(func() {
		btn := ui.ButtonBase().Key("toggle").Label(preview).Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(10, 12), style.Cursor(style.CursorPointer))
		btn.Style(style.Hover(style.Background(pal.Hover)))
		btn.OnClick(func() { expanded.Set(!expanded.Peek()) }).Children(func() {
			ui.Row().Key("row").Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Text(preview).Key("preview").Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0))
				chev := func() *ui.SVG {
					if expanded.Get() {
						return icons.ChevronDown
					}
					return icons.ChevronRight
				}
				ui.Icon(chev).Key("chev").Style(style.FontSize(14), style.TextColor(pal.MutedForeground), style.Shrink(0))
			})
		})
		ui.Show(expanded, func() {
			ui.Column().Key("body").Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(10, 12, 12, 12), style.BorderWidth(1, 0, 0, 0), style.BorderColor(pal.Border)).Children(func() {
				kit.Markdown(c, trimmed, mdProps).Key("md").Style(style.Width(style.Fill))
			})
		})
	})
}

var markdownLinkPattern = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)

func taskRecordPreviewLine(note string) string {
	for _, line := range strings.Split(note, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		trimmed = strings.TrimLeft(trimmed, "#>-* ")
		trimmed = markdownLinkPattern.ReplaceAllString(trimmed, "$1")
		trimmed = strings.ReplaceAll(trimmed, "**", "")
		trimmed = strings.ReplaceAll(trimmed, "__", "")
		trimmed = strings.ReplaceAll(trimmed, "`", "")
		trimmed = strings.TrimSpace(trimmed)
		if trimmed != "" {
			return trimmed
		}
	}
	return strings.TrimSpace(note)
}

func renderTaskActivity(c *ui.Context, bv *boardView, records []service.TaskRecord, mdProps kit.MarkdownProps) {
	p := theme.Of(c)
	const nodeSize float32 = 20
	ui.Column().Key("activity-list").Role(ui.RoleList).Label(i18n.T(c, "tasks_detail_timeline")).Style(style.Width(style.Fill), style.Shrink(0)).Children(func() {
		for pos := 0; pos < len(records); pos++ {
			idx := len(records) - 1 - pos
			rec := records[idx]
			icon, tone := taskRecordVisual(p, rec)
			last := pos == len(records)-1
			bottomPad := float32(16)
			if last {
				bottomPad = 0
			}
			note := strings.TrimSpace(rec.Text)
			ui.Row().Key(idx).Role(ui.RoleListItem).Style(style.Width(style.Fill), style.Shrink(0), style.Gap(10), style.Align(style.Stretch)).Children(func() {
				ui.Column().Key("rail").Style(style.Width(nodeSize), style.Shrink(0), style.Align(style.Center)).Children(func() {
					ui.Box().Key("node").Style(style.Width(nodeSize), style.Height(nodeSize), style.Shrink(0), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Icon(icon).Key("icon").Style(style.FontSize(16), style.TextColor(tone))
					})
					if !last {
						ui.Box().Key("line").Style(style.Width(1), style.Grow(1), style.Margin(4, 0, 4, 0), style.Background(p.Border))
					}
				})
				ui.Column().Key("record").Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3), style.Padding(0, 0, bottomPad, 0)).Children(func() {
					ui.Row().Key("head").Style(style.Width(style.Fill), style.MinHeight(nodeSize), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(taskRecordTitle(c, rec, bv)).Key("title").Style(style.FontSize(kit.RowFont), style.TextColor(p.Foreground), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0))
						if stamp := kit.FormatTimestampMs(rec.At); stamp != "" {
							ui.Text(stamp).Key("at").Style(style.FontSize(kit.RowFont), style.FontFeatures("tnum"), style.TextColor(p.SecondaryInk()), style.SingleLine(true), style.Shrink(0))
						}
					})
					if note != "" {
						collapsible := strings.Contains(note, "\n") || utf8.RuneCountInString(note) > taskActivityCollapseRuneLimit
						if !collapsible {
							kit.Markdown(c, note, mdProps).Key("note").Style(style.Width(style.Fill), style.Opacity(0.8))
						} else {
							card := ui.Column().Key("note-card").Style(style.Width(style.Fill), style.MinWidth(0))
							expanded := ui.NewSignal(false)
							preview := taskRecordPreviewLine(note)
							card.Children(func() {
								btn := ui.ButtonBase().Key("toggle").Label(preview).Style(style.Width(style.Fill), style.MinWidth(0), style.PaddingY(3), style.Radius(p.Radius), style.Cursor(style.CursorPointer))
								btn.Style(style.Hover(style.Background(p.Hover)))
								btn.OnClick(func() { expanded.Set(!expanded.Peek()) }).Children(func() {
									ui.Row().Key("toggle-row").Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(8)).Children(func() {
										ui.Text(preview).Key("preview").Style(style.FontSize(kit.RowFont), style.TextColor(p.MutedForeground), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0))
										chev := func() *ui.SVG {
											if expanded.Get() {
												return icons.ChevronDown
											}
											return icons.ChevronRight
										}
										ui.Icon(chev).Key("chev").Style(style.FontSize(14), style.TextColor(p.MutedForeground), style.Shrink(0))
									})
								})
								ui.Show(expanded, func() {
									ui.Column().Key("body").Style(style.Width(style.Fill), style.MinWidth(0)).Children(func() {
										kit.Markdown(c, note, mdProps).Key("note").Style(style.Width(style.Fill), style.Opacity(0.8))
									})
								})
							})
						}
					}
				})
			})
		}
	})
}

func renderTaskReportSection(c *ui.Context, idx int, sec service.TaskSection, mdProps kit.MarkdownProps) {
	pal := theme.Of(c)
	title := strings.TrimSpace(sec.Title)
	desc := strings.TrimSpace(sec.Desc)
	content := strings.TrimSpace(sec.Content)
	card := ui.Column().Key(fmt.Sprintf("sec-%d", idx)).Style(style.Width(style.Fill), style.MinWidth(0), style.Radius(pal.RadiusLg), style.Background(pal.Foreground.Alpha(0.03)), style.BorderWidth(1), style.BorderColor(pal.Border), style.Overflow(style.Clip))
	expanded := ui.NewSignal(false)
	card.Children(func() {
		if content == "" {
			ui.Column().Key("head").Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(10, 12), style.Gap(4)).Children(func() {
				if title != "" {
					ui.Text(title).Key("t").Style(style.FontSize(kit.RowFont), style.LineHeight(1.4), style.TextColor(pal.Foreground), style.Width(style.Fill))
				}
				if desc != "" {
					ui.Text(desc).Key("d").Style(style.FontSize(kit.RowFont), style.LineHeight(1.55), style.TextColor(pal.MutedForeground), style.Width(style.Fill))
				}
			})
			return
		}
		btn := ui.ButtonBase().Key("toggle").Label(cmp.Or(title, desc)).Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(10, 12), style.Cursor(style.CursorPointer))
		btn.Style(style.Hover(style.Background(pal.Hover)))
		btn.OnClick(func() {
			expanded.Set(!expanded.Peek())
		}).Children(func() {
			ui.Row().Key("row").Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Start), style.Gap(10)).Children(func() {
				ui.Column().Key("head").Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					if title != "" {
						ui.Text(title).Key("t").Style(style.FontSize(kit.RowFont), style.LineHeight(1.4), style.TextColor(pal.Foreground), style.Width(style.Fill))
					}
					if desc != "" {
						ui.Text(desc).Key("d").Style(style.FontSize(kit.RowFont), style.LineHeight(1.55), style.TextColor(pal.MutedForeground), style.Width(style.Fill))
					}
				})
				chev := func() *ui.SVG {
					if expanded.Get() {
						return icons.ChevronDown
					}
					return icons.ChevronRight
				}
				ui.Box().Key("chev").Style(style.Padding(3, 0, 0, 0), style.Shrink(0)).Children(func() {
					ui.Icon(chev).Style(style.FontSize(14), style.TextColor(pal.Foreground))
				})
			})
		})
		ui.Show(expanded, func() {
			ui.Column().Key("body-wrap").Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(10, 12, 12, 12), style.BorderWidth(1, 0, 0, 0), style.BorderColor(pal.Border)).Children(func() {
				kit.Markdown(c, content, mdProps).Key("body").Style(style.Width(style.Fill))
			})
		})
	})
}

// Board updates also cover other contacts and hidden groups. Keep the
// displayed tasks and their action bindings until one of their inputs changes.
type timelineData struct {
	rows    contactTaskRows
	binding uint64
	day     string
	details []timelineDetail
}

type timelineDetail struct {
	owner       executorMeta
	project     string
	busy, check bool
}

func (b *boardView) timeline(contact string, filter timelineFilter) timelineData {
	rows := b.contactTasks(contact)
	switch filter {
	case timelineFilterWaiting:
		rows = contactTaskRows{waiting: rows.waiting}
	case timelineFilterRunning:
		rows = contactTaskRows{running: rows.running}
	case timelineFilterAbnormal:
		rows = contactTaskRows{abnormal: rows.abnormal}
	case timelineFilterDone:
		rows = contactTaskRows{done: rows.done}
	}
	count := len(rows.waiting) + len(rows.abnormal) + len(rows.running) + len(rows.done)
	out := timelineData{rows: rows, binding: b.bindingID(), day: dayKey(time.Now().UnixMilli()), details: make([]timelineDetail, 0, count)}
	add := func(group []service.Item, running bool) {
		for _, it := range group {
			owner, _ := b.executorInfo(cmp.Or(it.ContactExecutor(), it.SourceGroup))
			out.details = append(out.details, timelineDetail{
				owner: owner, project: b.projectName(it.Project),
				busy: running && b.itemHasRunningSession(it), check: b.needsDeliveryCheck(it),
			})
		}
	}
	add(rows.waiting, false)
	add(rows.abnormal, false)
	add(rows.running, true)
	add(rows.done, false)
	return out
}

func sameTimeline(a, b timelineData) bool {
	return a.binding == b.binding && a.day == b.day &&
		slices.Equal(a.rows.waiting, b.rows.waiting) && slices.Equal(a.rows.abnormal, b.rows.abnormal) &&
		slices.Equal(a.rows.running, b.rows.running) && slices.Equal(a.rows.done, b.rows.done) &&
		slices.EqualFunc(a.details, b.details, func(x, y timelineDetail) bool {
			return x.project == y.project && x.busy == y.busy && x.check == y.check && sameExecutor(x.owner, y.owner)
		})
}

func renderTimelinePanel(c *ui.Context, bv *boardView, router *taskLinkRouter, contactKey string, initial timelineFilter) {
	pal := theme.Of(c)
	projection := bv.observe(c)
	root := ui.Column().Key("timeline-"+contactKey).Style(style.Width(style.Fill), style.Height(style.Fill))
	filter := ui.NewSignal(int(initial))
	root.Children(func() {
		ui.Column().Key("head").Style(style.Width(style.Fill), style.Padding(14, 16, 8, 16), style.Gap(8)).Children(func() {
			ui.Text(i18n.T(c, "tasks_timeline_title")).Key("title").Style(style.FontSize(kit.DialogTitleFont), style.TextColor(pal.Foreground))
			labels := []string{
				i18n.T(c, "tasks_timeline_all"),
				i18n.T(c, "tasks_waiting"),
				i18n.T(c, "tasks_running"),
				i18n.T(c, "tasks_abnormal"),
				i18n.T(c, "tasks_closed"),
			}
			kit.Segmented(c, "tasks-timeline-filter-"+contactKey, filter, labels, kit.SegmentedProps{Block: true}).Key("seg").Style(style.Width(style.Fill))
		})
		ui.ScrollView().Key("scroll").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
			ui.Column().Key("body").Style(style.Width(style.Fill), style.Padding(0, 12, 16, 12), style.Gap(4)).Children(func() {
				visible := ui.NewMemoFunc(func() timelineData {
					projection.data.read()
					return bv.timeline(contactKey, timelineFilter(filter.Get()))
				}, sameTimeline)
				ui.Dynamic(func() {
					rows := visible.Get().rows
					renderTaskGroups(c, bv, router, contactKey, rows.waiting, rows.abnormal, rows.running, rows.done, nil, nil, true)
				})
			})
		})
	})
}
