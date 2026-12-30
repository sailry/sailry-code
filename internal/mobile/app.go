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
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/identity"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/term"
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
	reader          *linkedDocument
	long, savedLong bool
	win             *mygo.Window
	path            string
	mode            mygo.ThemeSource
	bars            mygo.BarStyle
	brand           string
	page            route
	tab, filter     int
	recipient       string
	groupParent     inbox.Bot
	appUI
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
	retrySaved            bool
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
	retiringDrafts        int
	terminal              *term.View
	panel                 *pageOwner
	sample                wire.Object
	parent                route
}

func Start() {
	go cleanupImageShares()
	i18n.Set(mygo.App.Locale())
	a := newApp()
	off := mygo.App.OnLocaleChanged(func(tag string) { i18n.Set(tag); a.localeChanged() })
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
	a.win = mygo.NewWindow(mygo.WindowOptions{Title: "Sailry", Width: 402, Height: 874, Content: a.content()})
	configured := preferences.Get("notifications", &a.alerts.enabled)
	a.alerts.askOnConnect = runtime.GOOS == "android" && !configured
	a.background.enabled = runtime.GOOS == "android"
	preferences.Get("backgroundMessaging", &a.background.enabled)
	offClick := mygo.App.OnNotificationClick(a.openNotification)
	offActive := mygo.App.OnDidBecomeActive(a.action(a.resume))
	offNetwork := mygo.Network.OnChanged(func(n mygo.NetworkStatus) { a.networkChanged(n); a.changed() })
	offInactive := mygo.App.OnDidResignActive(func() {
		defer a.changed()
		a.inactive = true
		a.repo.Flush()
		if a.cam != nil {
			a.back()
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
		a.changed()
	}
}

func newApp() *app {
	return &app{page: pairing, mode: mygo.ThemeSystem, drafts: map[string]*composer{}, appUI: newAppUI()}
}

func (a *app) reset() {
	if a.stopPair != nil {
		a.stopPair()
		a.stopPair = nil
	}
	a.discovering, a.lost, a.recheckNetwork = false, false, false
	a.retrySaved = false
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
	a.retiringDrafts = 0
	a.resetScroll()
	a.project, a.bot = nil, inbox.Bot{}
	a.sample = nil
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
				a.changed()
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
	defer a.changed()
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
			a.showDevices()
		} else if a.connecting != nil || a.retrySaved {
			a.reset()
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
		return a.busy || a.code || a.connecting != nil || a.retrySaved || a.client != nil || a.demo != nil || len(a.peers) > 0
	default:
		return true
	}
}

func (a *app) action(fn func()) func() {
	return func() { fn(); a.changed() }
}
