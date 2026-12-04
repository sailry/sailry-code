package desktop

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

const (
	panelKindTaskDetail native.PanelKind = "tasks_detail"
	panelKindTimeline   native.PanelKind = "tasks_timeline"
	panelKindFeedback   native.PanelKind = "tasks_feedback"
	panelKindSession    native.PanelKind = "tasks_session"
)

type taskLinkRouter struct {
	bv    *boardView
	mu    sync.RWMutex
	hosts []*native.App
}

func newTaskLinkRouter(bv *boardView) *taskLinkRouter {
	return &taskLinkRouter{bv: bv}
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
	app := r.activeApp()
	if app == nil || id == 0 {
		return
	}
	tabID := fmt.Sprintf("task:%d", id)
	app.Panel.Show(native.PanelTab{Kind: panelKindTaskDetail, ID: tabID})
	app.PanelOpen = true
}

func (r *taskLinkRouter) openInbox(id uint64) {
	app := r.activeApp()
	if app == nil {
		return
	}
	tabID := fmt.Sprintf("inbox:%d", id)
	app.Panel.Show(native.PanelTab{Kind: panelKindFeedback, ID: tabID})
	app.PanelOpen = true
}

func (r *taskLinkRouter) openSession(sessionID string) {
	app := r.activeApp()
	if app == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	app.Panel.Show(native.PanelTab{Kind: panelKindSession, ID: sessionID})
	app.PanelOpen = true
}

func (r *taskLinkRouter) register(assembly *native.Assembly) {
	if assembly == nil {
		return
	}
	assembly.RegisterLinkHandler(native.LinkRoute{Kind: native.LinkScheme, Name: "sailry-task"}, r.handleTaskScheme)
	assembly.RegisterLinkHandler(native.LinkRoute{Kind: native.LinkScheme, Name: "sailry-inbox"}, r.handleInboxScheme)
	assembly.RegisterLinkHandler(native.LinkRoute{Kind: native.LinkScheme, Name: "sailry-session"}, r.handleSessionScheme)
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
	r.openSession(candidate)
	return nil
}

func registerTaskPanelResources(assembly *native.Assembly, bv *boardView, router *taskLinkRouter) {
	if assembly == nil {
		return
	}
	bind := func(host native.PanelResourceHost) {
		router.attachApp(host.App)
	}
	botScope := func(state *native.PanelState) bool {
		return state != nil && strings.HasPrefix(state.Scope, "page/"+string(PageID))
	}
	assembly.RegisterPanelResource(native.PanelResource{
		Kind:      panelKindTaskDetail,
		Label:     "tasks_tab_tasks",
		Icon:      icons.Tasks,
		Available: botScope,
		Render: func(c *ui.Context, _ *native.PanelState, tab native.PanelTab) {
			renderTaskDetailPanel(c, bv, tab)
		},
	}, bind)
	assembly.RegisterPanelResource(native.PanelResource{
		Kind:      panelKindTimeline,
		Label:     "tasks_timeline_title",
		Icon:      icons.Tasks,
		Available: botScope,
		Render: func(c *ui.Context, _ *native.PanelState, tab native.PanelTab) {
			renderTimelinePanel(c, bv, tab)
		},
	}, bind)
	assembly.RegisterPanelResource(native.PanelResource{
		Kind:      panelKindFeedback,
		Label:     "tasks_feedback_title",
		Icon:      icons.Inbox,
		Available: botScope,
		Render: func(c *ui.Context, _ *native.PanelState, tab native.PanelTab) {
			renderFeedbackPanel(c, bv, tab)
		},
	}, bind)
	assembly.RegisterPanelResource(native.PanelResource{
		Kind:      panelKindSession,
		Label:     "tasks_session_title",
		Icon:      icons.Terminal,
		Available: botScope,
		Render: func(c *ui.Context, _ *native.PanelState, tab native.PanelTab) {
			renderSessionPanel(c, tab)
		},
	}, bind)
}

func renderTaskDetailPanel(c *ui.Context, bv *boardView, tab native.PanelTab) {
	pal := theme.Of(c)
	rawID := strings.TrimPrefix(tab.ID, "task:")
	id, _ := strconv.ParseUint(rawID, 10, 64)
	item, found := bv.item(id)
	if !found {
		ui.Column(c.Key("not-found")).Fill().Center().Padding(24).Children(func() {
			ui.Text(c, i18n.T(c, "tasks_detail_not_found")).FontSize(14).TextColor(pal.MutedForeground)
		})
		return
	}
	ui.Scroll(c.Key("task-detail-scroll")).Fill().Children(func() {
		ui.Column(c.Key("body")).FillWidth().Padding(16).Gap(12).Children(func() {
			ui.Row(c.Key("head")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				renderStatusDot(c, item.Status)
				ui.Text(c.Key("title"), fmt.Sprintf("#T-%d %s", item.ID, strings.TrimSpace(item.Title))).
					FontSize(16).FontWeight(600).TextColor(pal.Foreground).Grow(1).MinWidth(0)
				ui.Text(c.Key("status"), statusLabel(c, item.Status)).FontSize(14).TextColor(pal.MutedForeground)
			})
			if desc := strings.TrimSpace(item.Description); desc != "" {
				ui.Text(c.Key("desc"), desc).FontSize(14).TextColor(pal.Foreground)
			}
			field := func(key, label, value string) {
				if strings.TrimSpace(value) == "" {
					return
				}
				ui.Column(c.Key(key)).FillWidth().Gap(4).Padding(10, 12).Radius(8).
					Background(pal.Foreground.Alpha(0.04)).Children(func() {
					ui.Text(c.Key("l"), label).FontSize(14).FontWeight(600).TextColor(pal.HeadingInk())
					ui.Text(c.Key("v"), value).FontSize(14).TextColor(pal.Foreground)
				})
			}
			field("branch", i18n.T(c, "tasks_detail_branch"), item.Branch)
			field("ask", i18n.T(c, "tasks_detail_owner_ask"), item.OwnerAsk)
			field("input", i18n.T(c, "tasks_detail_needs_input"), item.NeedsInput)
			field("failure", i18n.T(c, "tasks_detail_failure"), item.FailureReason)
			field("progress", i18n.T(c, "tasks_detail_progress"), item.Progress)
			field("delivery", i18n.T(c, "tasks_detail_delivery"), item.Delivery)
		})
	})
}

func renderTimelinePanel(c *ui.Context, bv *boardView, tab native.PanelTab) {
	pal := theme.Of(c)
	waiting, abnormal, running, recentDone := bv.contactTasks(tab.ID)
	ui.Scroll(c.Key("timeline-scroll")).Fill().Children(func() {
		ui.Column(c.Key("body")).FillWidth().Padding(16).Gap(8).Children(func() {
			ui.Text(c.Key("title"), i18n.T(c, "tasks_timeline_title")).FontSize(16).FontWeight(600).TextColor(pal.Foreground)
			renderInspectorTasks(c, waiting, abnormal, running, recentDone)
		})
	})
}

func renderFeedbackPanel(c *ui.Context, bv *boardView, _ native.PanelTab) {
	pal := theme.Of(c)
	st := bv.snapshot()
	var openTriage []service.TriageItem
	for _, tr := range st.TriageItems {
		if tr.Status == service.TriageOpen {
			openTriage = append(openTriage, tr)
		}
	}
	ui.Scroll(c.Key("feedback-scroll")).Fill().Children(func() {
		ui.Column(c.Key("body")).FillWidth().Padding(16).Gap(8).Children(func() {
			ui.Text(c.Key("title"), i18n.T(c, "tasks_feedback_title")).FontSize(16).FontWeight(600).TextColor(pal.Foreground)
			if len(openTriage) == 0 {
				ui.Text(c.Key("empty"), i18n.T(c, "tasks_feedback_empty")).FontSize(14).TextColor(pal.MutedForeground)
				return
			}
			for _, tr := range openTriage {
				ui.Column(c.Key(tr.ID)).FillWidth().Gap(2).Padding(8, 10).Radius(8).
					Background(pal.Foreground.Alpha(0.04)).Children(func() {
					ui.Text(c.Key("t"), tr.Title).FontSize(14).FontWeight(600).TextColor(pal.Foreground)
					if tr.Summary != "" {
						ui.Text(c.Key("s"), tr.Summary).FontSize(14).TextColor(pal.MutedForeground).MaxLines(2).Ellipsis("…")
					}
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
