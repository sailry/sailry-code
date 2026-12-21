package mobile

import (
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type appUI struct {
	changes     *ui.Signal[struct{}]
	language    *ui.Signal[string]
	scroll      [4]*ui.ScrollState
	directories [2]*ui.ScrollState
	list        *ui.ScrollState
	inboxList   interface {
		Visible() (int, int)
		ScrollTo(int, s.Alignment)
	}
}

func newAppUI() appUI {
	state := appUI{changes: ui.NewSignal(struct{}{}), language: ui.NewSignal(i18n.Language())}
	state.resetScroll()
	return state
}
func (state *appUI) resetScroll() {
	for i := range state.scroll {
		state.scroll[i] = ui.NewScrollState()
	}
	for i := range state.directories {
		state.directories[i] = state.scroll[i+1]
	}
	state.list = state.scroll[0]
	state.inboxList = nil
}

// State is mutated by UI handlers and posted model snapshots. Each binding
// selects its own values; ordinary changes never remount the page or window.
func (a *app) observe() {
	if a.changes != nil {
		a.changes.Get()
	}
}
func (a *app) changed() {
	// Publish the authenticated descriptor with the model, before any reader
	// (including a PDF sheet) evaluates availability or save actions.
	if p, th := a.reader, a.thread; p != nil && p.attachment != nil && th != nil && p.attachmentVersion != th.timelineVersion && p.source.Session == th.chat.ID && p.ctx.Err() == nil {
		// Cache misses too: a suspended reader catches up once on return.
		p.attachmentVersion = th.timelineVersion
		if attachmentRevision(*p.attachment) == "" {
			*p.attachment = th.liveAttachment(*p.attachment)
		}
	}
	if a.changes != nil {
		a.changes.Notify()
	}
}
func (a *app) localeChanged()        { a.language.Set(i18n.Language()) }
func (a *app) content() mygo.Content { return ui.View(func() { a.view(ui.Current()) }) }

func (a *app) view(c *ui.Context) {
	if a.changes == nil {
		a.appUI = newAppUI()
	}
	type appearance struct {
		brand  string
		mode   mygo.ThemeSource
		camera bool
	}
	ui.Watch(func() appearance {
		a.observe()
		return appearance{a.brand, a.mode, a.page == scanning && !a.cameraFailed}
	}, func(v, _ appearance) {
		colors := a.color()
		switch {
		case v.camera || v.mode == mygo.ThemeDark:
			c.SetTheme(colors.night)
		case v.mode == mygo.ThemeSystem:
			c.SetThemes(colors.day, colors.night)
		default:
			c.SetTheme(colors.day)
		}
	})
	ui.Watch(func() bool { return c.Theme().Dark }, func(dark, _ bool) {
		bars := mygo.BarStyleDark
		if dark {
			bars = mygo.BarStyleLight
		}
		if a.bars != bars {
			a.bars = bars
			if a.win != nil {
				mygo.SystemBars.SetStyle(bars)
			}
		}
	})
	ui.Watch(func() time.Time { a.observe(); return a.retryUntil }, func(deadline, _ time.Time) {
		if deadline.IsZero() {
			return
		}
		expire := func() {
			if a.retryUntil == deadline {
				a.retryUntil = time.Time{}
				a.changed()
			}
		}
		if delay := deadline.Sub(c.Now()); delay > 0 {
			ui.OnCleanup(c.After(delay, expire))
		} else {
			expire()
		}
	})
	ui.Watch(func() bool { a.observe(); return a.reader != nil && a.reader.ctx.Err() != nil }, func(expired, _ bool) {
		if expired {
			a.closeDocuments()
			a.changed()
		}
	})
	ui.Watch(func() string { a.observe(); return a.alerts.toast }, func(message, _ string) {
		if message != "" {
			a.alerts.toast = ""
			c.Toast(message)
			a.changed()
		}
	})
	ui.Show(func() bool { a.observe(); return a.handlesBack() }, func() {
		ui.Shortcut(0, ui.KeyBack, a.back)
		ui.Show(func() bool { a.observe(); return a.page != terminal }, func() { ui.Shortcut(0, ui.KeyEscape, a.back) })
	})
	a.navigation(c)
	type readerKey struct {
		document *linkedDocument
		language string
	}
	ui.DynamicOn(func() readerKey {
		a.observe()
		if a.reader == nil {
			return readerKey{}
		}
		return readerKey{a.reader, a.language.Get()}
	}, func(k readerKey) {
		if p := k.document; p != nil && p.ctx.Err() == nil {
			a.documentSheet(c, p)
		}
	})
}

func (a *app) pageContent(c *ui.Context) {
	ui.DynamicOn(func() string { a.observe(); return a.deviceSheet }, func(sheet string) {
		if sheet != "" {
			a.devicePanel(c)
		}
	})
	a.pageHeader(c)
	ui.DynamicOn(func() string { a.observe(); return a.notice }, func(text string) {
		if text != "" {
			hint(c, text)
		}
	})
	page, tab := a.page, a.tab
	if page == composeChat || page == contact || page == project {
		a.directoryView(c)
		return
	}
	if page == home || page == archived || page == devices {
		ui.Show(func() bool {
			a.observe()
			return page == home && a.homePlaceholder() || page == archived && len(a.overview.Archived) == 0
		}, func() {
			if page == home {
				a.emptyHome(c)
			} else {
				emptyState(c, archiveIcon, i18n.T("archive_empty"), "", i18n.T("archive_back_to_messages"), a.action(func() { a.page, a.tab = home, 0 }))
			}
		}, func() {
			if page == home && tab == 0 {
				ui.Show(func() bool { a.observe(); return a.searching }, func() { a.searchResults(c) }, func() { a.messagesView(c) })
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0), s.Padding(4, 16, 2, 16), s.Gap(viewport.CardGap)).Children(func() {
				if page == home {
					a.homeSummary(c)
					switch tab {
					case 1:
						a.contacts(c)
						return
					case 2:
						a.projects(c)
						return
					}
				}
				if page == archived {
					a.archivedView(c)
					return
				}
				a.pageScroll(c, 0)
			})
		})
		return
	}
	a.pageScroll(c, 16)
}
func (a *app) pageScroll(c *ui.Context, pad float32) {
	body := ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0))
	top, bottom, gap := float32(8), float32(32), float32(16)
	switch a.page {
	case home:
		viewport.Fade(c, body, a.scroll[a.tab], dockClearance).Style(s.ClipInset(s.Inset{Radius: 22}))
		top, bottom, gap = 0, dockClearance-6, viewport.CardGap
	case devices:
		viewport.Fade(c, body, nil, 0).Style(s.ClipInset(s.Inset{Radius: 22}))
		top, bottom, gap = 0, 10, viewport.CardGap
	default:
		viewport.Fade(c, body, nil, 0)
	}
	body.Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(top, pad, bottom, pad), s.Gap(gap)).Children(func() {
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
