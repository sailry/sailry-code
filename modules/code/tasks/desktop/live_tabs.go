package desktop

import (
	"sync/atomic"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
)

// Shell tab metadata is a value in the pinned SDK. Keep it current without
// focusing the tab again or mounting a second conversation on each update.
type liveTaskTab struct {
	spec    view.PanelTabSpec
	refresh func()
	stop    func()
}

func (r *taskLinkRouter) openLive(s view.Services, title func() string, busy func() bool, spec view.PanelTabSpec) {
	key := spec.Kind + ":" + spec.Key
	if r.tabs == nil {
		r.tabs = make(map[string]*liveTaskTab)
	}
	if old := r.tabs[key]; old != nil && old.stop != nil {
		old.stop()
	}
	tab := &liveTaskTab{spec: spec}
	r.tabs[key] = tab
	tab.refresh = func() {
		if r.tabs[key] != tab || s.UpdatePanelTab == nil {
			return
		}
		t, b := title(), busy()
		if t == tab.spec.Title && b == tab.spec.Busy {
			return
		}
		tab.spec.Title, tab.spec.Busy = t, b
		s.UpdatePanelTab(tab.spec)
	}
	tab.spec.Render = func(c *ui.Context) { tab.refresh(); spec.Render(c) }
	tab.spec.OnClose = func() {
		if r.tabs[key] != tab {
			return
		}
		delete(r.tabs, key)
		if tab.stop != nil {
			tab.stop()
		}
		if spec.OnClose != nil {
			spec.OnClose()
		}
	}
	if !s.OpenPanelTab(tab.spec) {
		tab.spec.OnClose()
		return
	}
	if s.OnChange != nil && s.UpdatePanelTab != nil && s.Post != nil {
		var queued atomic.Bool
		tab.stop = s.OnChange(func() {
			if queued.CompareAndSwap(false, true) && !s.Post(func(*ui.Context) { queued.Store(false); tab.refresh() }) {
				queued.Store(false)
			}
		})
	}
}

func (r *taskLinkRouter) refreshTabs() {
	for _, tab := range r.tabs {
		tab.refresh()
	}
}
