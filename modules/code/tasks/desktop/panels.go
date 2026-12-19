//go:build !mygo1

package desktop

import (
	"cmp"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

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
	pal := theme.Of(c)
	services := bv.getServices()
	openFull := i18n.T(c, "tasks_session_open_page")
	body := ui.Column(c.Key("session-panel-" + sessionID.String())).Fill().MinWidth(0).MinHeight(0).Clip()
	body.Children(func() {
		live := ui.Column(c.Key("live")).Fill().MinWidth(0).MinHeight(0)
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
						TextColor(pal.Foreground).OnClick(func() {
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

func (r *taskLinkRouter) markdownProps(c *ui.Context, node protocol.NodeID) kit.MarkdownProps {
	props := kit.MarkdownProps{Variant: kit.MarkdownChat}
	if r == nil {
		return props
	}
	props.DecorateLink = func(dest string) (*ui.SVG, ui.Color, string, bool) {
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
			return icons.ListChecks, ui.Color{}, tip, true
		case strings.HasPrefix(dest, "sailry-session:"):
			tip := ""
			if c != nil {
				tip = i18n.T(c, "tasks_session_title")
			}
			return icons.Terminal, ui.Color{}, tip, true
		case strings.HasPrefix(dest, "sailry-artifact:"):
			tip := ""
			if sid, aid, ok := parseArtifactLinkTarget(dest); ok && r.bv != nil {
				tip = r.bv.cachedArtifactTitle(sid, aid)
			}
			if tip == "" && c != nil {
				tip = i18n.T(c, "tasks_artifact_title")
			}
			return icons.FileText, ui.Color{}, tip, true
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
			return icons.Inbox, ui.Color{}, tip, true
		}
		return nil, ui.Color{}, "", false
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

func taskStatus(c *ui.Context, bv *boardView, item service.Item) (string, ui.Color, ui.Color) {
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

func renderTaskDetailSection(c *ui.Context, key, heading string, summaryReady bool, body func()) {
	pal := theme.Of(c)
	section := ui.Column(c.Key(key)).FillWidth().MinWidth(0).Gap(8).Margin(20, 0, 0, 0)
	open := ui.Local(section, "open", func() bool { return key != "background" && key != "dialog-activity" })
	section.Children(func() {
		if key == "timeline" || key == "dialog-activity" {
			ui.Box(c.Key("divider")).FillWidth().Height(1).Background(pal.WorkspaceBorder()).Margin(0, 0, 8, 0)
		}
		btn := ui.ButtonBase(c.Key("toggle")).Label(heading).Expanded(*open).FillWidth().MinWidth(0).Height(24).Gap(6).AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer)
		ink := pal.MutedForeground
		if btn.Hovered() {
			ink = pal.Foreground
		}
		btn.OnClick(func() { *open = !*open }).Children(func() {
			chev := icons.ChevronRight
			if *open {
				chev = icons.ChevronDown
			}
			ui.Icon(c, chev).FontSize(14).TextColor(ink).Shrink(0)
			ui.Text(c.Key("h"), heading).FontSize(kit.RowFont).TextColor(ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			if summaryReady {
				ui.Icon(c, icons.CircleCheck).FontSize(14).TextColor(pal.Success).Shrink(0)
				ui.Text(c, i18n.T(c, "tasks_detail_summary_ready")).FontSize(kit.BadgeFont).SingleLine().TextColor(pal.Success).Shrink(0)
			}
		})
		if *open {
			body()
		}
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

func taskRecordVisual(pal *theme.Palette, rec service.TaskRecord) (*ui.SVG, ui.Color) {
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
	ui.Column(c.Key(key)).FillWidth().Gap(8).Children(func() {
		for i, line := range items {
			ui.Row(c.Key(i)).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
				ui.Box(c.Key("n")).MinWidth(17).Height(17).PaddingX(3).Radius(5).Margin(1, 0, 0, 0).Background(pal.Foreground.Alpha(0.06)).Center().Shrink(0).Children(func() {
					ui.Text(c, fmt.Sprint(i+1)).FontSize(kit.CountFont).TextColor(pal.MutedForeground).SingleLine()
				})
				ui.Text(c.Key("t"), line).FontSize(kit.RowFont).LineHeight(1.6).TextColor(ink).Grow(1).Shrink(1).MinWidth(0)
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
		ui.Row(c.Key("check-status")).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, state).FontSize(kit.RowFont).TextColor(ink).Shrink(0)
			if sha := check.Commit; sha != "" {
				label := ui.Text(c, sha[:min(8, len(sha))]).Font("monospace").FontSize(kit.RowFont).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
				kit.Tooltip(c, label, sha)
			}
			if run {
				ui.Spacer(c)
				label := i18n.T(c, "tasks_checks_retry")
				if changed || check.State == "" || check.State == "pending" {
					label = i18n.T(c, "tasks_checks_run")
				}
				kit.Secondary(c.Key("recheck"), label).Disabled(bv.reviewActionPending(item.ID)).
					OnClick(func() { bv.submitReviewAction(item, "card_recheck") })
			}
		})
		if detail := strings.TrimSpace(check.Detail); !changed && detail != "" && (!item.NeedsOwnerAction() || detail != strings.TrimSpace(item.OwnerAsk)) {
			ui.Text(c.Key("detail"), detail).FillWidth().MinWidth(0).FontSize(kit.RowFont).LineHeight(1.5).TextColor(pal.Description())
		}
	})
}

// Keep related actions together at their natural width. Narrow panes can
// wrap the group without shrinking the buttons or clipping their labels.
func taskActions(c *ui.Context) ui.Element {
	return ui.Row(c.Key("actions")).FillWidth().MinWidth(0).Shrink(0).Wrap().Gap(8).AlignItems(ui.Center).Justify(ui.End)
}

func renderTaskDetailPanel(c *ui.Context, bv *boardView, router *taskLinkRouter, tab native.PanelTab) {
	renderTaskDetail(c, bv, router, tab, false)
}

func renderTaskDetail(c *ui.Context, bv *boardView, router *taskLinkRouter, tab native.PanelTab, dialog bool) {
	pal := theme.Of(c)
	faint := pal.SecondaryInk()
	rawID := strings.TrimPrefix(tab.ID, "task:")
	id, _ := strconv.ParseUint(rawID, 10, 64)
	item, found := bv.item(id)
	if !found {
		ui.Column(c.Key("not-found")).Fill().Center().Padding(24).Children(func() {
			ui.Text(c, i18n.T(c, "tasks_detail_not_found")).FontSize(kit.RowFont).TextColor(pal.MutedForeground)
		})
		return
	}
	projName := bv.projectName(item.Project)
	records, historyFailed := bv.taskRecords(item.ID)
	running := bv.itemHasRunningSession(item)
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
	panel := ui.Column(c.Key(tab.ID)).FillWidth().MinHeight(0).MinWidth(0)
	titleRef := ui.Local(panel, "title", func() ui.Handle { return ui.Handle{} })
	inset := float32(kit.PanelInset)
	if dialog {
		_, h := c.Size()
		panel.MaxHeight(min(h-52, 680))
		if wideTaskDialog(c) {
			inset = 24
		} else {
			inset = 16
		}
	} else {
		panel.FillHeight()
		if panel.Bounds().W >= 360 {
			inset = 18
		}
	}
	panel.Children(func() {
		header := ui.Row(c.Key("top")).FillWidth().MinWidth(0).Height(44).Padding(12, inset, 4, inset).Shrink(0).AlignItems(ui.Center).Gap(8)
		if dialog {
			// Align the status with the dialog close control and reserve its hit area.
			header.Height(52).Padding(0, 48, 0, inset).BorderWidth(0, 0, 1, 0).BorderColor(pal.WorkspaceBorder())
		}
		header.Children(func() {
			if dialog {
				label := ui.Text(c.Key("kind"), i18n.T(c, "tasks_detail_dialog")).FontSize(kit.RowFont).TextColor(faint).MinWidth(0).Shrink(1).SingleLine().Ellipsis("…")
				kit.Tooltip(c, label, i18n.T(c, "tasks_detail_dialog"))
				ui.Text(c, "/").FontSize(kit.RowFont).TextColor(faint)
				ui.Text(c.Key("id"), fmt.Sprintf("#T-%d", item.ID)).FontSize(kit.RowFont).FontFeatures("tnum").TextColor(faint).SingleLine().Shrink(0)
				ui.Spacer(c)
			} else {
				ui.Text(c.Key("id"), fmt.Sprintf("#%d", item.ID)).FontSize(kit.RowFont).FontFeatures("tnum").TextColor(faint).SingleLine().Shrink(0)
				bounds, bar := titleRef.Bounds(c), header.Bounds()
				if bounds.H > 0 && bounds.Y+bounds.H <= bar.Y+bar.H+4 {
					ui.Text(c.Key("compact-title"), title).FontSize(kit.RowFont).TextColor(pal.Foreground).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
				}
			}
			pillLabel, fg, bg := taskStatus(c, bv, item)
			ui.Row(c.Key("status")).Height(24).PaddingX(9).Radius(12).Gap(6).Background(bg).AlignItems(ui.Center).Shrink(0).Children(func() {
				if running || reviewing {
					kit.Loader(c, 12)
				} else {
					ui.Box(c.Key("dot")).Size(6, 6).Radius(3).Background(fg)
				}
				ui.Text(c, pillLabel).FontSize(kit.RowFont).TextColor(fg).SingleLine()
			})
		})

		body := func() {
			ui.Column(c.Key("body")).FillWidth().MinWidth(0).Children(func() {
				if !dialog {
					ui.Text(c.Key("title"), title).Bind(titleRef).FillWidth().MinWidth(0).
						FontSize(kit.PageTitleFont).LineHeight(1.4).TextColor(pal.Foreground)
					ui.Row(c.Key("meta")).FillWidth().MinWidth(0).Wrap().Gap(12).AlignItems(ui.Center).Margin(8, 0, 0, 0).Children(func() {
						execKey := cmp.Or(item.ContactExecutor(), item.SourceGroup)
						if meta, ok := bv.executorInfo(execKey); ok && meta.Name != "" {
							ui.Row(c.Key("exec")).MinWidth(0).Shrink(1).Gap(6).AlignItems(ui.Center).Children(func() {
								if meta.Kind == "group" {
									kit.SquadAvatar(c, meta.ID, meta.MemberAvatars, 18)
								} else {
									kit.BotAvatar(c, cmp.Or(meta.Icon, kit.BotAvatarFor(meta.ID)), 18)
								}
								ui.Text(c, meta.Name).FontSize(kit.RowFont).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
							})
						}
						if projName != "" {
							ui.Row(c.Key("proj")).MinWidth(0).Shrink(1).Gap(4).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, icons.Folder).FontSize(13).TextColor(faint)
								ui.Text(c, projName).FontSize(kit.RowFont).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
							})
						}
						if branch := strings.TrimSpace(item.Branch); branch != "" {
							ui.Row(c.Key("branch")).MinWidth(0).Shrink(1).Gap(4).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, icons.GitBranch).FontSize(13).TextColor(faint)
								ui.Text(c, branch).FontSize(kit.RowFont).Font("monospace").TextColor(pal.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
							})
						}
						if item.UpdatedAt > 0 {
							ui.Row(c.Key("at")).Gap(4).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, icons.Clock).FontSize(13).TextColor(faint)
								ui.Text(c, kit.FormatTimestampMs(item.UpdatedAt)).FontSize(kit.RowFont).FontFeatures("tnum").TextColor(pal.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
							})
						}
					})

					ui.Box(c.Key("rule")).FillWidth().Height(1).Margin(16, 0, 0, 0).Background(pal.WorkspaceBorder())
				} else if description != "" && !hasDelivery {
					ui.Column(c.Key("intro")).FillWidth().MinWidth(0).Margin(14, 0, 0, 0).Children(func() { kit.Markdown(c.Key("desc"), description, mdProps).FillWidth() })
				}
				// The Bot is preparing the delivery summary.
				if reviewing && !item.PendingDeliveryCheck() {
					reviewerKey := cmp.Or(item.ReviewerRole, item.SourceGroup, item.ContactExecutor())
					bodyText := i18n.T(c, "tasks_pre_review_detail_body_generic")
					if meta, ok := bv.executorInfo(reviewerKey); ok && strings.TrimSpace(meta.Name) != "" {
						bodyText = i18n.T(c, "tasks_pre_review_detail_body", "reviewer", meta.Name)
					}
					ui.Column(c.Key("pre-review")).FillWidth().Gap(6).Padding(12, 14).Radius(pal.RadiusLg).Margin(14, 0, 0, 0).
						Background(pal.Info.Alpha(0.06)).Border(1, pal.Info.Alpha(0.35)).Children(func() {
						ui.Row(c.Key("head")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							kit.Loader(c, 13)
							ui.Text(c.Key("title"), i18n.T(c, "tasks_pre_review_detail_title")).FontSize(kit.RowFont).TextColor(pal.Info).SingleLine()
						})
						ui.Text(c.Key("body"), bodyText).FontSize(kit.RowFont).LineHeight(1.6).TextColor(pal.Foreground.Alpha(0.9)).FillWidth()
					})
				}

				if item.NeedsOwnerAction() && (options || longAsk) {
					decision := ui.Column(c.Key("decision")).FillWidth().MinWidth(0).Gap(8).Margin(16, 0, 0, 0)
					decision.Children(func() {
						if !options {
							ui.Text(c.Key("prompt-label"), i18n.T(c, "tasks_detail_owner_ask")).FontSize(kit.RowFont).TextColor(pal.MutedForeground)
						}
						kit.Markdown(c.Key("ask"), ask, mdProps).FillWidth()
						if options {
							renderTaskAskOptions(c, panel, bv, item, item.NeedsInputOptions.Slice(), nil, false)
						}
					})
				}
				mdSection := func(key, label, value string, collapseRunes int) {
					trimmed := strings.TrimSpace(value)
					if trimmed == "" {
						return
					}
					if dialog && (key == "delivery" || key == "pending-delivery") {
						ui.Column(c.Key(key)).FillWidth().MinWidth(0).Margin(16, 0, 0, 0).Gap(8).Children(func() {
							ui.Row(c.Key("heading")).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(6).Children(func() {
								ui.Text(c, label).FontSize(kit.RowFont).TextColor(faint).Grow(1).MinWidth(0)
								if key == "delivery" && item.PreReviewStatus == service.PreReviewPassed {
									ui.Icon(c, icons.CircleCheck).FontSize(14).TextColor(pal.Success)
									ui.Text(c, i18n.T(c, "tasks_detail_summary_ready")).FontSize(kit.BadgeFont).TextColor(pal.Success)
								}
							})
							kit.Markdown(c.Key("md"), trimmed, mdProps).FillWidth()
						})
						return
					}
					renderTaskDetailSection(c, key, label, key == "delivery" && item.PreReviewStatus == service.PreReviewPassed, func() {
						if collapseRunes > 0 {
							renderCollapsibleTaskMarkdown(c, "md", trimmed, collapseRunes, mdProps)
							return
						}
						kit.Markdown(c.Key("md"), trimmed, mdProps).FillWidth()
					})
				}
				mdSection("failure", i18n.T(c, "tasks_detail_failure"), item.FailureReason, 0)
				mdSection("progress", i18n.T(c, "tasks_detail_progress"), item.Progress, 0)

				renderDeliveryChecks(c, bv, item)
				mdSection("delivery", i18n.T(c, "tasks_detail_delivery"), item.Delivery, 260)
				mdSection("pending-delivery", i18n.T(c, "tasks_detail_pending_delivery"), item.PendingDelivery, 260)
				if node, session := bv.process(item); session != (protocol.SessionID{}) && router != nil {
					liveTitle, busy, known := bv.sessionActivity(node, session)
					sessTitle := cmp.Or(strings.TrimSpace(liveTitle), title)
					if sessTitle == "" || dialog && sessTitle == title {
						sessTitle = i18n.T(c, "tasks_detail_sessions")
					}
					row := ui.ButtonBase(c.Key("open-session")).Label(sessTitle).FillWidth().MinWidth(0).
						Height(38).Margin(12, 0, 0, 0).PaddingX(10).Background(pal.Foreground.Alpha(0.045)).Radius(pal.Radius).Gap(9).AlignItems(ui.Center).Cursor(ui.CursorPointer).
						OnClick(func() {
							router.openSession(node, session)
						})
					if row.Hovered() {
						row.Background(pal.Hover)
					}
					row.Children(func() {
						ui.Row(c.Key("icon")).Size(16, 16).Center().Shrink(0).Children(func() {
							switch {
							case busy:
								kit.Loader(c, 13)
							case item.Status == service.Done:
								ui.Icon(c, icons.Check).FontSize(14).TextColor(pal.Success)
							case item.Status == service.Failed:
								ui.Icon(c, icons.TriangleAlert).FontSize(14).TextColor(pal.Danger)
							default:
								ui.Icon(c, icons.Terminal).FontSize(14).TextColor(faint)
							}
						})
						ui.Text(c.Key("title"), sessTitle).FontSize(kit.RowFont).TextColor(pal.Foreground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
						if known && sessTitle != i18n.T(c, "tasks_detail_sessions") && row.Bounds().W >= 316 {
							ui.Text(c.Key("label"), i18n.T(c, "tasks_detail_sessions")).FontSize(kit.RowFont).TextColor(pal.MutedForeground).SingleLine().Shrink(0)
						}
						if !known && !item.Finished() {
							ui.Text(c.Key("unknown"), i18n.T(c, "tasks_session_unknown")).FontSize(kit.RowFont).TextColor(pal.MutedForeground).SingleLine().Shrink(0)
						}
						ui.Icon(c.Key("open"), icons.ChevronRight).FontSize(14).TextColor(faint).Shrink(0)
					})
				}
				if artifacts := bv.taskArtifacts(item); len(artifacts) > 0 {
					renderTaskDetailSection(c, "artifacts", i18n.T(c, "tasks_detail_artifacts"), false, func() {
						ui.Column(c.Key("artifact-cards")).FillWidth().MinWidth(0).Gap(8).Children(func() {
							for _, art := range artifacts {
								a := art
								title := cmp.Or(strings.TrimSpace(a.Title), i18n.T(c, "tasks_artifact_title"))
								summary := strings.TrimSpace(a.Summary)
								card := ui.ButtonBase(c.Key(a.ID.String())).Label(title).FillWidth().MinWidth(0).
									Padding(10, 12).Radius(pal.RadiusLg).
									Background(pal.Foreground.Alpha(0.03)).Border(1, pal.Border).
									Cursor(ui.CursorPointer)
								if card.Hovered() {
									card.Background(pal.Hover)
								}
								card.OnClick(func() {
									node, _ := bv.process(item)
									router.openArtifact(node, item.Assignment, a.ID, title)
								}).Children(func() {
									ui.Row(c.Key("row")).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(10).Children(func() {
										ui.Icon(c.Key("icon"), icons.FileText).FontSize(16).TextColor(pal.MutedForeground).Shrink(0)
										ui.Column(c.Key("meta")).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
											ui.Text(c.Key("title"), title).FontSize(kit.RowFont).TextColor(pal.Foreground).SingleLine().Ellipsis("…").FillWidth()
											if summary != "" {
												ui.Text(c.Key("summary"), summary).FontSize(kit.CaptionFont).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…").FillWidth()
											}
										})
										ui.Icon(c.Key("open"), icons.ChevronRight).FontSize(14).TextColor(pal.MutedForeground).Shrink(0)
									})
								})
							}
						})
					})
				}

				// Structured report sections (collapsible: title + desc shown by default, full content on click).
				if sections := item.ReportSections.Items(); len(sections) > 0 {
					renderTaskDetailSection(c, "sections", i18n.T(c, "tasks_detail_sections"), false, func() {
						ui.Column(c.Key("cards")).FillWidth().MinWidth(0).Gap(8).Children(func() {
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
					renderTaskDetailSection(c, "background", i18n.T(c, "tasks_detail_background"), false, func() { kit.Markdown(c.Key("md"), description, mdProps).FillWidth() })
				}
				// Activity records are stored oldest first.
				if historyFailed || len(records) > 0 {
					key := "timeline"
					if dialog {
						key = "dialog-activity"
					}
					renderTaskDetailSection(c, key, i18n.T(c, "tasks_detail_timeline"), false, func() {
						if historyFailed {
							taskActions(c).Children(func() {
								kit.Secondary(c.Key("retry"), i18n.T(c, "tasks_detail_retry_activity")).OnClick(func() { bv.retryTaskRecords(item.ID) })
							})
							return
						}
						renderTaskActivity(c, bv, records, mdProps)
					})
				}
			})
		}
		if dialog {
			renderTaskDialogBody(c, bv, item, projName, inset, body)
		} else {
			kit.InspectorScroll(c.Key("task-detail-scroll")).Padding(4, inset, 20, inset).Children(body)
		}

		if item.NeedsOwnerAction() && !options {
			if longAsk {
				ask = ""
			}
			renderTaskDecisionFooter(c, panel, bv, item, ask, mdProps, inset, dialog)
		} else if options {
			taskDecisionBar(c, "ask-footer", inset, dialog).Children(func() {
				renderTaskAskOptions(c, panel, bv, item, item.NeedsInputOptions.Slice(), nil, true)
			})
		}
	})
}

func taskDecisionBar(c *ui.Context, key string, inset float32, dialog bool) ui.Element {
	footer := ui.Column(c.Key(key)).FillWidth().MinWidth(0).Shrink(0).Gap(12).Padding(13, inset, 16, inset).BorderWidth(1, 0, 0, 0).BorderColor(theme.Of(c).WorkspaceBorder())
	if dialog {
		footer.PaddingRight(18)
	}
	return footer
}

func renderTaskDecisionFooter(c *ui.Context, panel ui.Element, bv *boardView, item service.Item, ask string, props kit.MarkdownProps, inset float32, dialog bool) {
	label, act := taskReviewAction(c, panel, bv, item, bv.canWriteTasks())
	canCancel := !item.Finished() && bv.canWriteTasks()
	if act == nil && ask == "" && !canCancel {
		return
	}
	pal := theme.Of(c)
	inline := dialog && wideTaskDialog(c)
	footer := taskDecisionBar(c, "footer", inset, dialog)
	if inline {
		footer.Row().AlignItems(ui.Center).Justify(ui.End)
	}
	footer.Children(func() {
		if ask != "" {
			question := ui.Row(c.Key("question")).MinWidth(0).Gap(8).AlignItems(ui.Start)
			if inline {
				question.Grow(1).Basis(0)
			} else {
				question.FillWidth()
			}
			question.Children(func() {
				if !dialog {
					ui.Icon(c, icons.ShieldQuestion).FontSize(16).TextColor(pal.MutedForeground).MarginTop(4).Shrink(0)
				}
				ui.Column(c.Key("text")).Grow(1).Shrink(1).MinWidth(0).Children(func() { kit.Markdown(c.Key("ask"), ask, props).FillWidth() })
			})
		}
		if act == nil && !canCancel {
			return
		}
		busy := bv.reviewActionPending(item.ID)
		var actions ui.Element
		if inline {
			actions = ui.Row(c.Key("actions")).Gap(8).AlignItems(ui.Center).Shrink(0)
		} else {
			actions = taskActions(c)
		}
		actions.Children(func() {
			if canCancel {
				kit.Secondary(c.Key("cancel"), i18n.T(c, "tasks_menu_cancel")).Disabled(busy).OnClick(func() {
					bv.cancelTask(item, func(err error) {
						if err != nil {
							bv.postFailedToast(err.Error())
						}
					})
				})
			}
			if act != nil {
				kit.PrimaryBusy(c.Key("act"), label, false, busy).OnClick(act)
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

func taskMarkdownPreview(raw string) string {
	return taskRecordPreviewLine(raw)
}

func renderCollapsibleTaskMarkdown(c *ui.Context, key, raw string, maxRunes int, mdProps kit.MarkdownProps) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return
	}
	if !shouldCollapseTaskMarkdown(trimmed, maxRunes) {
		kit.Markdown(c.Key(key), trimmed, mdProps).FillWidth()
		return
	}
	pal := theme.Of(c)
	card := ui.Column(c.Key(key)).FillWidth().MinWidth(0).
		Radius(pal.RadiusLg).Background(pal.Foreground.Alpha(0.03)).Border(1, pal.Border).Clip()
	expanded := ui.Local(card, "expanded", func() bool { return false })
	preview := taskMarkdownPreview(trimmed)
	card.Children(func() {
		btn := ui.ButtonBase(c.Key("toggle")).Label(preview).FillWidth().MinWidth(0).
			Padding(10, 12).Cursor(ui.CursorPointer)
		if btn.Hovered() {
			btn.Background(pal.Hover)
		}
		btn.OnClick(func() { *expanded = !*expanded }).Children(func() {
			ui.Row(c.Key("row")).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c.Key("preview"), preview).FontSize(kit.RowFont).TextColor(pal.MutedForeground).
					SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
				chev := icons.ChevronRight
				if *expanded {
					chev = icons.ChevronDown
				}
				ui.Icon(c.Key("chev"), chev).FontSize(14).TextColor(pal.MutedForeground).Shrink(0)
			})
		})
		if *expanded {
			ui.Column(c.Key("body")).FillWidth().MinWidth(0).Padding(10, 12, 12, 12).
				BorderWidth(1, 0, 0, 0).BorderColor(pal.Border).Children(func() {
				kit.Markdown(c.Key("md"), trimmed, mdProps).FillWidth()
			})
		}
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
	ui.Column(c.Key("activity-list")).Role(ui.RoleList).Label(i18n.T(c, "tasks_detail_timeline")).FillWidth().Shrink(0).Children(func() {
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
			ui.Row(c.Key(idx)).Role(ui.RoleListItem).FillWidth().Shrink(0).Gap(10).AlignItems(ui.Stretch).Children(func() {
				ui.Column(c.Key("rail")).Width(nodeSize).Shrink(0).AlignItems(ui.Center).Children(func() {
					ui.Box(c.Key("node")).Size(nodeSize, nodeSize).Shrink(0).Center().Children(func() {
						ui.Icon(c.Key("icon"), icon).FontSize(16).TextColor(tone)
					})
					if !last {
						ui.Box(c.Key("line")).Width(1).Grow(1).Margin(4, 0, 4, 0).Background(p.Border)
					}
				})
				ui.Column(c.Key("record")).Grow(1).Shrink(1).MinWidth(0).Gap(3).Padding(0, 0, bottomPad, 0).Children(func() {
					ui.Row(c.Key("head")).FillWidth().MinHeight(nodeSize).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c.Key("title"), taskRecordTitle(c, rec, bv)).FontSize(kit.RowFont).TextColor(p.Foreground).
							SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
						if stamp := kit.FormatTimestampMs(rec.At); stamp != "" {
							ui.Text(c.Key("at"), stamp).FontSize(kit.RowFont).FontFeatures("tnum").
								TextColor(p.SecondaryInk()).SingleLine().Shrink(0)
						}
					})
					if note != "" {
						collapsible := strings.Contains(note, "\n") || utf8.RuneCountInString(note) > taskActivityCollapseRuneLimit
						if !collapsible {
							kit.Markdown(c.Key("note"), note, mdProps).FillWidth().Opacity(0.8)
						} else {
							card := ui.Column(c.Key("note-card")).FillWidth().MinWidth(0)
							expanded := ui.Local(card, "expanded", func() bool { return false })
							preview := taskRecordPreviewLine(note)
							card.Children(func() {
								btn := ui.ButtonBase(c.Key("toggle")).Label(preview).FillWidth().MinWidth(0).
									PaddingY(3).Radius(p.Radius).Cursor(ui.CursorPointer)
								if btn.Hovered() {
									btn.Background(p.Hover)
								}
								btn.OnClick(func() { *expanded = !*expanded }).Children(func() {
									ui.Row(c.Key("toggle-row")).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(8).Children(func() {
										ui.Text(c.Key("preview"), preview).FontSize(kit.RowFont).TextColor(p.MutedForeground).
											SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
										chev := icons.ChevronRight
										if *expanded {
											chev = icons.ChevronDown
										}
										ui.Icon(c.Key("chev"), chev).FontSize(14).TextColor(p.MutedForeground).Shrink(0)
									})
								})
								if *expanded {
									ui.Column(c.Key("body")).FillWidth().MinWidth(0).Children(func() {
										kit.Markdown(c.Key("note"), note, mdProps).FillWidth().Opacity(0.8)
									})
								}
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
	card := ui.Column(c.Key(fmt.Sprintf("sec-%d", idx))).FillWidth().MinWidth(0).
		Radius(pal.RadiusLg).Background(pal.Foreground.Alpha(0.03)).Border(1, pal.Border).Clip()
	expanded := ui.Local(card, "expanded", func() bool { return false })
	card.Children(func() {
		if content == "" {
			ui.Column(c.Key("head")).FillWidth().MinWidth(0).Padding(10, 12).Gap(4).Children(func() {
				if title != "" {
					ui.Text(c.Key("t"), title).FontSize(kit.RowFont).LineHeight(1.4).TextColor(pal.Foreground).FillWidth()
				}
				if desc != "" {
					ui.Text(c.Key("d"), desc).FontSize(kit.RowFont).LineHeight(1.55).TextColor(pal.MutedForeground).FillWidth()
				}
			})
			return
		}
		btn := ui.ButtonBase(c.Key("toggle")).Label(cmp.Or(title, desc)).FillWidth().MinWidth(0).
			Padding(10, 12).Cursor(ui.CursorPointer)
		if btn.Hovered() {
			btn.Background(pal.Hover)
		}
		btn.OnClick(func() {
			*expanded = !*expanded
		}).Children(func() {
			ui.Row(c.Key("row")).FillWidth().MinWidth(0).AlignItems(ui.Start).Gap(10).Children(func() {
				ui.Column(c.Key("head")).Grow(1).Shrink(1).MinWidth(0).Gap(4).Children(func() {
					if title != "" {
						ui.Text(c.Key("t"), title).FontSize(kit.RowFont).LineHeight(1.4).TextColor(pal.Foreground).FillWidth()
					}
					if desc != "" {
						ui.Text(c.Key("d"), desc).FontSize(kit.RowFont).LineHeight(1.55).TextColor(pal.MutedForeground).FillWidth()
					}
				})
				chev := icons.ChevronRight
				if *expanded {
					chev = icons.ChevronDown
				}
				ui.Box(c.Key("chev")).Padding(3, 0, 0, 0).Shrink(0).Children(func() {
					ui.Icon(c, chev).FontSize(14).TextColor(pal.Foreground)
				})
			})
		})
		if *expanded {
			ui.Column(c.Key("body-wrap")).FillWidth().MinWidth(0).Padding(10, 12, 12, 12).
				BorderWidth(1, 0, 0, 0).BorderColor(pal.Border).Children(func() {
				kit.Markdown(c.Key("body"), content, mdProps).FillWidth()
			})
		}
	})
}

func renderTimelinePanel(c *ui.Context, bv *boardView, router *taskLinkRouter, contactKey string, initial timelineFilter) {
	pal := theme.Of(c)
	rows := bv.contactTasks(contactKey)
	waiting, abnormal, running, recentDone := rows.waiting, rows.abnormal, rows.running, rows.done
	root := ui.Column(c.Key("timeline-" + contactKey)).Fill()
	filter := ui.Local(root, "filter", func() int { return int(initial) })
	root.Children(func() {
		ui.Column(c.Key("head")).FillWidth().Padding(14, 16, 8, 16).Gap(8).Children(func() {
			ui.Text(c.Key("title"), i18n.T(c, "tasks_timeline_title")).FontSize(kit.DialogTitleFont).TextColor(pal.Foreground)
			labels := []string{
				i18n.T(c, "tasks_timeline_all"),
				i18n.T(c, "tasks_waiting"),
				i18n.T(c, "tasks_running"),
				i18n.T(c, "tasks_abnormal"),
				i18n.T(c, "tasks_closed"),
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
