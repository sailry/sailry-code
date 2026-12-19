//go:build !mygo1

package mobile

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type appUI struct {
	scroll      [4]ui.ScrollState
	directories [2]ui.ListState
	list        ui.ListState
}

func newAppUI() appUI       { return appUI{} }
func (a *app) resetScroll() { a.appUI = appUI{} }
func (a *app) observe()     {}
func (a *app) changed() {
	if a.win != nil {
		a.win.Invalidate()
	}
}
func (a *app) localeChanged()        { a.changed() }
func (a *app) content() mygo.Content { return ui.View(a.view) }
func (a *app) view(c *ui.Context) {
	if left := a.retryUntil.Sub(c.Now()); left > 0 {
		c.After(left)
	} else {
		a.retryUntil = time.Time{}
	}
	colors := a.color()
	dark := a.mode == mygo.ThemeDark || a.mode == mygo.ThemeSystem && c.Theme().Dark || a.page == scanning && !a.cameraFailed
	theme, bars := colors.day, mygo.BarStyleDark
	if dark {
		theme, bars = colors.night, mygo.BarStyleLight
	}
	c.SetTheme(theme)
	// The OS appearance may differ from the app override or camera surface.
	if a.bars != bars {
		a.bars = bars
		if a.win != nil {
			mygo.SystemBars.SetStyle(bars)
		}
	}
	if a.alerts.toast != "" {
		c.Toast(a.alerts.toast)
		a.alerts.toast = ""
	}
	if a.handlesBack() {
		c.OnShortcut(0, ui.KeyBack, a.back)
		if a.page != terminal {
			c.OnShortcut(0, ui.KeyEscape, a.back)
		}
	}
	a.navigation(c)
	if p := a.reader; p != nil {
		if p.ctx.Err() != nil {
			a.closeDocuments()
		} else {
			a.documentSheet(c, p)
		}
	}
}

func (a *app) pageContent(c *ui.Context) {
	if a.deviceSheet != "" {
		a.devicePanel(c)
	}
	a.pageHeader(c)
	if a.notice != "" {
		hint(c, a.notice)
	}
	if a.page == home && a.homePlaceholder() {
		a.emptyHome(c)
		return
	}
	if a.page == archived && len(a.overview.Archived) == 0 {
		emptyState(c, archiveIcon, i18n.T("archive_empty"), "", i18n.T("archive_back_to_messages"), func() {
			a.page, a.tab = home, 0
		})
		return
	}
	if a.page == home && a.tab == 0 {
		if a.searching {
			a.searchResults(c)
		} else {
			a.messagesView(c)
		}
		return
	}
	if a.page == composeChat || a.page == contact || a.page == project {
		a.directoryView(c)
		return
	}
	if a.page == home || a.page == archived || a.page == devices {
		ui.Column(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Padding(4, 16, 2, 16).Gap(viewport.CardGap).Children(func() {
			if a.page == home {
				a.homeSummary(c)
				switch a.tab {
				case 1:
					a.contacts(c)
					return
				case 2:
					a.projects(c)
					return
				}
			}
			if a.page == archived {
				a.archivedView(c)
				return
			}
			a.pageScroll(c, 0)
		})
		return
	}
	a.pageScroll(c, 16)
}

func (a *app) pageScroll(c *ui.Context, pad float32) {
	body := ui.Scroll(c.Key(a.tab)).FillWidth().Grow(1).Basis(0).MinHeight(0)
	bottom := float32(32)
	top, gap := float32(8), float32(16)
	switch {
	case a.page == home:
		viewport.Fade(c, body, &a.scroll[a.tab], dockClearance).ClipInset(0, 0, 0, 0, 22)
		top, bottom, gap = 0, dockClearance-6, viewport.CardGap
	case a.page == devices:
		viewport.Fade(c, body, nil, 0).ClipInset(0, 0, 0, 0, 22)
		top, bottom, gap = 0, 10, viewport.CardGap
	default:
		viewport.Fade(c, body, nil, 0)
	}
	body.Children(func() {
		ui.Column(c).FillWidth().Padding(top, pad, bottom, pad).Gap(gap).Children(func() {
			switch a.page {
			case devices:
				a.deviceView(c)
			case themes:
				a.appearanceView(c)
			case home:
				a.preferencesView(c)
			}
		})
	})
}
