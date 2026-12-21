package updates

import (
	"context"
	"fmt"
	"net/http"
	"runtime"
	"strconv"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/identity"
	"github.com/sailry/sailry-code/internal/product"
)

var backIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M15 6l-6 6 6 6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`))

type checkResult struct {
	checking, failed bool
	tag              string
	build            int
	state            status
}

type View struct {
	Recovering func() bool
	checkResult
	transfer
	signals            *viewSignals
	source             int
	installer          installer
	app                installed
	Mark               *ui.SVG
	ctx                context.Context
	cancel             context.CancelFunc
	demo, browserError bool
	post               func(func())
	exit               func()
	transport          http.RoundTripper
	open               func(string) error
}

func New(parent context.Context, demo bool, post func(func()), exit func()) *View {
	ctx, cancel := context.WithCancel(parent)
	v := &View{installer: androidInstaller{},
		app: installed{os: runtime.GOOS, arch: runtime.GOARCH, version: product.Version, build: identity.Build, preview: identity.Preview()},
		ctx: ctx, cancel: cancel, demo: demo, post: post, exit: exit, open: mygo.Shell.OpenExternal,
	}
	if v.app.os == "android" && !v.app.preview && !demo {
		v.check()
	}
	return v
}

func (v *View) Back() bool { return false }
func (v *View) Close()     { v.cancel() }

func (v *View) check() {
	if v.checking || v.stop != nil || v.installing || v.ctx.Err() != nil {
		return
	}
	if v.demo {
		v.failed = true
		v.publish()
		return
	}
	v.transfer = transfer{}
	v.checkResult, v.browserError = checkResult{checking: true}, false
	v.publish()
	go func() {
		r, err := latest(v.ctx, v.transport)
		if v.ctx.Err() != nil {
			return
		}
		v.post(func() {
			if v.ctx.Err() == nil {
				v.checked(r, err)
			}
		})
	}()
}

func (v *View) checked(r release, err error) {
	v.checkResult = checkResult{failed: err != nil, tag: r.Tag}
	v.build, v.state = r.match(v.app)
	if v.app.os == "android" && v.state == available {
		for _, a := range r.Assets {
			if a.Name == androidAPK {
				v.apk = a
				break
			}
		}
		if v.apk.filename() == "" {
			v.state = unavailable
		}
	}
	v.publish()
}

func (v *View) visit() {
	if !v.demo && v.app.os != "android" && v.ctx.Err() == nil {
		v.browserError = v.open(releasePage(v.tag)) != nil
		v.publish()
	}
}

func outline(path string) *ui.SVG {
	return ui.MustParseSVG([]byte("<svg viewBox='0 0 24 24' xmlns='http://www.w3.org/2000/svg' fill='none' stroke='currentColor' stroke-width='1.7' stroke-linecap='round' stroke-linejoin='round'>" + path + "</svg>"))
}

var (
	phoneIcon = outline("<rect x='6' y='2' width='12' height='20' rx='2'/><path d='M11 18h2'/>")
	checkIcon = outline("<path d='M20 11a8 8 0 0 0-13.5-5L4 9m0-5v5h5M4 13a8 8 0 0 0 13.5 5l2.5-3m0 5v-5h-5'/>")
)

func (v checkResult) result(t *s.Colors) (string, s.Color) {
	switch {
	case v.checking:
		return i18n.T("update_checking"), t.TextMuted
	case v.failed:
		return i18n.T("update_check_failed"), t.Danger
	case v.tag == "":
		return i18n.T("update_not_checked"), t.TextMuted
	case v.state == available:
		return i18n.T("update_update_available"), t.Accent
	case v.state == current:
		return i18n.T("update_up_to_date"), t.Success
	default:
		return i18n.T("update_unavailable"), t.TextMuted
	}
}

func (app installed) versionLabel() string {
	version := app.version + " (" + strconv.Itoa(app.build) + ")"
	if app.preview {
		version = i18n.T("update_preview") + "  " + version
	}
	return version
}

func (v checkResult) checkTitle() string {
	switch {
	case v.checking:
		return i18n.T("update_checking")
	case v.failed:
		return i18n.T("update_try_again")
	default:
		return i18n.T("update_check_for_updates")
	}
}

func (v *View) failureMessage() string {
	if v.demo {
		return i18n.T("update_connect_to_check_for_updates")
	}
	return i18n.T("update_check_connection")
}

func (r checkResult) releaseText(app installed) (value, note string) {
	value = r.tag
	if r.build > 0 {
		value += " (" + strconv.Itoa(r.build) + ")"
	}
	switch {
	case app.preview:
		note = i18n.T("update_preview_warning")
	case r.state == unavailable:
		note = i18n.T("update_incompatible")
	case r.state == available && app.os != "android":
		note = i18n.T("update_original_channel")
	}
	return value, note
}

func (v *View) chooseSource(index int) {
	v.source = index
	v.publish()
}

type downloadMode int

const (
	downloadIdle downloadMode = iota
	downloading
	installReady
	installing
)

func (v *View) mode() downloadMode {
	switch {
	case v.installing:
		return installing
	case v.ready:
		return installReady
	case v.stop != nil:
		return downloading
	default:
		return downloadIdle
	}
}

func (mode downloadMode) action(v *View) (string, func()) {
	switch mode {
	case installing:
		return i18n.T("update_installing"), v.install
	case installReady:
		return i18n.T("update_install"), v.install
	case downloading:
		return i18n.T("common_cancel"), v.cancelDownload
	default:
		return i18n.T("update_download"), v.startDownload
	}
}

func (p progress) percent(size int64) int64 { return p.bytes * 100 / size }

func (p progress) label(size int64) string {
	return fmt.Sprintf("%d%%   %.1f / %.1f MiB", p.percent(size), float64(p.bytes)/(1<<20), float64(size)/(1<<20))
}
