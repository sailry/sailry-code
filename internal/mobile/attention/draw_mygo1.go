//go:build mygo1

package attention

import (
	"reflect"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

// Only a navigation change or a new report replaces a page. Live steps,
// notices, editing and overlays have their own bindings inside that page.
type route struct {
	focus, composing string
	item             bool
}
type viewState struct {
	route                                            route
	section                                          *taskSection
	confirm, notice, listErr, turn                   string
	reading, sending, blocked, uncertain             bool
	live, watchFailed, canGuide, hasRevision, loaded bool
	visible, readID                                  int
}
type viewSignals struct {
	state    *ui.Signal[viewState]
	requests *ui.Signal[[]request]
	selected *ui.Signal[*request]
	steps    *ui.Signal[[]inbox.Step]
}

func (v *View) state() viewState {
	return viewState{
		route: route{v.focus, v.composing, v.item != nil}, section: v.section, confirm: v.confirm,
		notice: v.notice, listErr: v.listErr, turn: v.live.turn,
		reading: v.reading, sending: v.sending, blocked: v.blocked(), uncertain: v.uncertain != nil,
		live: v.live.live, watchFailed: v.watchFailed, canGuide: v.canGuide(), hasRevision: num(v.scope, "revision") > 0,
		visible: v.visible, readID: v.readID, loaded: v.report != nil,
	}
}
func (v *View) pendingRequests() []request {
	if !v.live.live {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(v.live.requests), func(r request) bool { return v.resolved[r.id] })
}
func (v *View) currentRequest() *request {
	if r := v.selected(); r != nil && v.live.live {
		current := *r
		return &current
	}
	return nil
}
func equal[T any](a, b T) bool { return reflect.DeepEqual(a, b) }
func (v *View) publish() {
	if b := v.signals; b != nil {
		b.state.Set(v.state())
		b.requests.Set(v.pendingRequests())
		b.selected.Set(v.currentRequest())
		b.steps.Set(v.live.steps)
	}
}

func (v *View) Draw(c *ui.Context) {
	b := &viewSignals{
		state:    ui.NewSignal(v.state()),
		requests: ui.NewSignalFunc(v.pendingRequests(), equal[[]request]),
		selected: ui.NewSignalFunc(v.currentRequest(), equal[*request]),
		steps:    ui.NewSignalFunc(v.live.steps, slices.Equal[[]inbox.Step]),
	}
	v.signals = b
	// The panel owns Close. A temporarily covered page may mount again.
	ui.OnCleanup(func() {
		if v.signals == b {
			v.signals = nil
		}
	})
	state := b.state.Get
	t := &s.Palette
	ui.Row().Style(s.Width(s.Fill), s.Height(56), s.Shrink(0), s.PaddingX(16), s.Align(s.Center), s.Gap(6)).Children(func() {
		ui.Box().Style(s.Size(44), centered, s.Radius(22), s.Background(t.Surface)).Role(ui.RoleButton).Label(func() string { c.Locale(); return i18n.T("common_back") }).OnClick(func() {
			if !v.Back() {
				v.exit()
			}
		}).Children(func() { icon(backIcon, 21, t.Text) })
		ui.DynamicOn(func() string { c.Locale(); state(); b.selected.Get(); return v.heading() }, func(title string) { viewport.PageTitle(c, title, v.Recovering) })
		ui.Show(func() bool { return state().route.composing == "" && v.client != nil }, func() {
			ui.Box().Style(s.Size(44), centered, s.Radius(22), s.Background(t.Surface)).Role(ui.RoleButton).Label(func() string { c.Locale(); return i18n.T("common_refresh") }).Disabled(func() bool { p := state(); return p.blocked || p.reading }).OnClick(v.refresh).Children(func() { icon(refreshIcon, 20, t.Text) })
		}, func() { ui.Box().Style(s.Width(44)) })
	})
	ui.Show(func() bool { p := state(); return p.sending || p.notice != "" }, func() {
		ui.Text(func() string {
			p := state()
			if p.sending {
				c.Locale()
				return i18n.T("task_submitting")
			}
			return p.notice
		}).Style(s.FontSize(14), s.TextColor(t.Text), s.When(func() bool { return state().sending }, s.TextColor(t.TextMuted)), s.Padding(8, 18))
	})
	ui.Show(func() bool { p := state(); return p.uncertain && !p.sending }, func() {
		button(i18n.T("common_check_result"), t.Accent, func() {
			if op := v.uncertain; op != nil {
				v.send(*op)
			}
		})
	})
	type page struct {
		route
		locale string
	}
	ui.DynamicOn(func() page { return page{state().route, c.Locale()} }, func(p page) {
		switch {
		case p.focus != "":
			type decision struct {
				request      *request
				live, failed bool
			}
			ui.DynamicOn(func() decision { q := state(); return decision{b.selected.Get(), q.live, q.watchFailed} }, func(decision) { v.requestPage(c) })
		case p.composing == "guide":
			ui.DynamicOn(func() bool { q := state(); return q.canGuide && v.guideFor == q.turn }, func(bool) { v.composePage(c) })
		case p.composing != "":
			v.composePage(c)
		case p.item:
			type reportState struct {
				reading, loaded bool
				err             string
				generation      int
			}
			ui.DynamicOn(func() reportState { q := state(); return reportState{q.reading, q.loaded, q.listErr, q.readID} }, func(report reportState) {
				if report.reading {
					empty(taskIcon, i18n.T("task_loading_one"), "", nil)
				} else if v.report != nil {
					v.detail(c)
				} else if v.listErr != "" {
					empty(errorIcon, v.listErr, i18n.T("common_retry"), v.refresh)
				}
			})
		default:
			v.board(c)
		}
	})
	ui.DynamicOn(func() *taskSection { return state().section }, func(part *taskSection) {
		if part != nil {
			v.sectionDrawer(c, part)
		}
	})
	ui.DynamicOn(func() string { return state().confirm }, func(action string) {
		if action != "" {
			v.confirmAction(c)
		}
	})
}
