// Package mobile implements the native, remote-only Sailry client.
package mobile

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/camera"
	"github.com/egoist/mygo/plugins/preferences"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/identity"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/term"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type route int

const (
	home route = iota
	pairing
	devices
	scanning
	composeChat
	contact
	project
	chat
	terminal
	themes
	details
	archived
)

type app struct {
	reader                *linkedDocument
	long, savedLong       bool
	win                   *mygo.Window
	path                  string
	mode                  mygo.ThemeSource
	bars                  mygo.BarStyle
	brand                 string
	page                  route
	tab, filter           int
	recipient             string
	groupParent           inbox.Bot
	scroll                [4]ui.ScrollState
	directories           [2]ui.ListState
	query, notice, pin    string
	searching, code, busy bool
	cameraFailed          bool
	cam                   *camera.Camera
	cancelCamera          context.CancelFunc
	peers                 []wire.Object
	address, demoReturn   wire.Object
	host                  context.Context
	disconnect            context.CancelFunc
	profile               sync.Mutex
	stopPair              context.CancelFunc
	preferred             string
	discovering, lost     bool
	suspended             map[string]map[string]*composer
	controller            *wire.Controller
	refreshing, removing  bool
	recheckNetwork        bool
	device, connecting    wire.Object
	deviceSheet           string
	pairFromDevices       bool
	restoring             string
	alerts                notificationState
	background            backgroundMessaging
	inactive              bool
	retryUntil            time.Time
	client                wire.Client
	overview              inbox.Overview
	modeCache             map[modePackage][]wire.Object
	repo                  *inbox.Repository
	outbox                *inbox.Outbox
	demo                  map[string][]inbox.Message
	bot                   inbox.Bot
	project               wire.Object
	thread                *thread
	drafts                map[string]*composer
	terminal              *term.View
	panel                 *pageOwner
	sample                wire.Object
	parent                route
	list                  ui.ListState
}

func Start() {
	i18n.Set(mygo.App.Locale())
	off := mygo.App.OnLocaleChanged(i18n.Set)
	a := newApp()
	preferences.Get("appearance", &a.mode)
	preferences.Get("brandColor", &a.brand)
	preferences.Get("longTask", &a.long)
	preferences.Get("mobileRoute", &a.preferred)
	mygo.Theme.SetSource(a.mode)
	// Production keeps the controller path, key and peer directory used
	// by earlier phone builds. Preview installs have an isolated profile.
	dir, err := os.UserConfigDir()
	if identity.Preview() {
		dir, err = mygo.App.Path(mygo.PathUserData)
	}
	if err == nil {
		a.path = filepath.Join(dir, "controller")
	}
	a.win = mygo.NewWindow(mygo.WindowOptions{Title: "Sailry", Width: 402, Height: 874, Content: ui.View(a.view)})
	configured := preferences.Get("notifications", &a.alerts.enabled)
	a.alerts.askOnConnect = runtime.GOOS == "android" && !configured
	a.background.enabled = runtime.GOOS == "android"
	preferences.Get("backgroundMessaging", &a.background.enabled)
	offClick := mygo.App.OnNotificationClick(a.openNotification)
	offActive := mygo.App.OnDidBecomeActive(a.resume)
	offNetwork := mygo.Network.OnChanged(a.networkChanged)
	offInactive := mygo.App.OnDidResignActive(func() {
		a.inactive = true
		a.repo.Flush()
		if a.cam != nil {
			a.back()
			a.win.Invalidate()
		}
	})
	a.win.OnClosed(func() {
		offNetwork()
		offActive()
		offClick()
		offInactive()
		off()
		a.reset()
	})
	if a.path != "" && wire.HasSavedPeers(a.path) {
		a.connect("", "", nil)
	}
}

func newApp() *app {
	return &app{page: pairing, mode: mygo.ThemeSystem, drafts: map[string]*composer{}}
}

func (a *app) reset() {
	if a.stopPair != nil {
		a.stopPair()
		a.stopPair = nil
	}
	a.discovering, a.lost, a.recheckNetwork = false, false, false
	a.closeCamera()
	a.closeThread()
	a.closePanels()
	if a.terminal != nil {
		a.terminal.Close()
		a.terminal = nil
	}
	if a.disconnect != nil {
		a.disconnect()
		a.disconnect = nil
	}
	a.host = nil
	a.retryUntil = time.Time{}
	if a.alerts.enabled && a.win != nil && a.controller != nil {
		mygo.ClearNotifications()
	}
	a.alerts.reset()
	a.controller, a.device, a.connecting = nil, nil, nil
	a.syncBackground()
	a.deviceSheet, a.pairFromDevices = "", false
	a.removing, a.refreshing, a.restoring = false, false, ""
	if a.demo != nil {
		a.long = a.savedLong
	}
	a.demo, a.address, a.client, a.demoReturn = nil, nil, nil, nil
	a.overview = inbox.Overview{}
	a.modeCache = nil
	a.repo, a.outbox = nil, nil
	a.drafts = map[string]*composer{}
	a.scroll = [4]ui.ScrollState{}
	a.directories = [2]ui.ListState{}
	a.project, a.bot = nil, inbox.Bot{}
	a.sample = nil
	a.list = ui.ListState{}
	a.parent = home
	a.recipient = ""
	a.groupParent = inbox.Bot{}
	a.busy, a.code, a.searching = false, false, false
	a.query, a.notice, a.pin = "", "", ""
	a.tab, a.filter, a.page = 0, 0, pairing
}

func (a *app) post(ctx context.Context, update func()) {
	if ctx.Err() == nil {
		a.win.Update(func() {
			if ctx.Err() == nil {
				update()
			}
		})
	}
}

// A busy renderer only needs the newest complete snapshot. Keep at most one
// pending dispatch per observer. Ordered terminal deltas bypass this path.
func latest[T any](a *app, ctx context.Context, apply func(T)) func(T) {
	var pending bool
	var mu sync.Mutex
	var value T
	return func(next T) {
		mu.Lock()
		value = next
		schedule := !pending
		pending = true
		mu.Unlock()
		if schedule {
			a.post(ctx, func() {
				mu.Lock()
				v := value
				pending = false
				mu.Unlock()
				apply(v)
			})
		}
	}
}

func (a *app) back() {
	if a.reader != nil {
		a.dismissDocument()
		a.acknowledgeRead()
		return
	}
	a.notice = ""
	if a.deviceSheet != "" {
		a.closeDeviceSheet()
		return
	}
	switch a.page {
	case scanning:
		a.closeCamera()
		a.page = pairing
	case pairing:
		if a.code && !a.busy {
			a.code, a.pin = false, ""
			return
		}
		if a.stopPair != nil {
			a.stopPair()
			a.stopPair, a.busy, a.pin = nil, false, ""
			return
		}
		if a.busy {
			a.reset()
		} else if a.pairFromDevices {
			a.pairFromDevices, a.page = false, devices
		} else if a.host != nil && (a.client != nil || a.demo != nil) {
			a.page = home
		} else if len(a.peers) > 0 {
			a.page = devices
		}
	case devices:
		if a.removing {
			return
		}
		if a.client != nil || a.demo != nil {
			a.page = home
		} else {
			a.page = pairing
		}
	case details:
		if !a.panel.Back() {
			a.pop()
		}
	case contact:
		if a.groupParent.ID != "" {
			a.bot, a.groupParent = a.groupParent, inbox.Bot{}
			return
		}
		if a.thread != nil && a.thread.profile != nil {
			a.returnToChat()
			return
		}
		a.page = a.parent
	case project:
		a.page = a.parent
	case terminal:
		if a.terminal.Back() {
			return
		}
		a.terminal.Close()
		a.terminal = nil
		if a.thread != nil {
			a.page = chat
			a.acknowledgeRead()
		} else {
			a.page = project
		}
	case chat:
		if a.thread.leaveMenu() {
			a.acknowledgeRead()
			return
		}
		if a.thread.statusPanel != "" {
			a.thread.statusPanel = ""
			return
		}
		a.page = a.thread.from
		a.closeThread()
	case home:
		a.alerts.denied = false
		a.searching = false
		a.query = ""
	default:
		a.page = home
	}
}

// Leave the root screen's back gesture to the operating system.
func (a *app) handlesBack() bool {
	if a.reader != nil {
		return true
	}
	if a.deviceSheet != "" {
		return true
	}
	switch a.page {
	case home:
		return a.searching || a.alerts.denied
	case devices:
		return a.removing || a.client != nil || a.demo != nil
	case pairing:
		return a.busy || a.code || a.client != nil || a.demo != nil || len(a.peers) > 0
	default:
		return true
	}
}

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
