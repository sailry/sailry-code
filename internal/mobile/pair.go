package mobile

import (
	"context"
	"strings"

	"github.com/egoist/mygo/plugins/camera"
	"github.com/egoist/mygo/plugins/permissionflow"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type pairingStep int

const (
	pairSetup pairingStep = iota
	pairPreview
	pairFailed
	pairCode
)

func (a *app) pairingStep() pairingStep {
	switch {
	case a.page == scanning:
		return pairPreview
	case a.busy:
		return pairSetup
	case a.connecting != nil || a.retrySaved:
		return pairFailed
	case a.code:
		return pairCode
	default:
		return pairSetup
	}
}

func (a *app) closeCamera() {
	a.cameraFailed = false
	if a.cancelCamera != nil {
		a.cancelCamera()
		a.cancelCamera = nil
	}
	if a.cam != nil {
		a.cam.Destroy()
		a.cam = nil
	}
}

func (a *app) openCamera() {
	a.notice = ""
	a.page = scanning
	ctx, cancel := context.WithCancel(context.Background())
	a.cancelCamera = cancel
	go func() {
		status, err := permissionflow.Request(ctx, permissionflow.Camera)
		a.post(ctx, func() {
			if err != nil || status != permissionflow.Granted {
				a.cameraUnavailable()
				return
			}
			a.previewCamera(ctx)
		})
	}()
}

func (a *app) previewCamera(ctx context.Context) {
	cam, err := camera.New(a.win, camera.Options{OnCode: func(code camera.Code) {
		a.post(ctx, func() {
			if a.cam == nil || a.page != scanning {
				return
			}
			pin, origin, err := wire.ParseQR(code.Text)
			if err != nil {
				a.notice = i18n.T("pair_scan_sailry_code")
				return
			}
			a.closeCamera()
			a.page = pairing
			a.connect(pin, origin, nil)
		})
	}})
	if err != nil {
		a.cameraUnavailable()
		return
	}
	a.cam, a.page = cam, scanning
}

func (a *app) cameraUnavailable() {
	a.closeCamera()
	a.cameraFailed = true
}

func (a *app) pinChanged() {
	a.notice = ""
	// Keep one extra character so an overlong paste cannot submit its prefix.
	if len(a.pin) > 6 || strings.Trim(a.pin, "0123456789") != "" {
		a.pin = ""
		a.notice = i18n.T("connection_enter_six_digits")
		return
	}
	if len(a.pin) == 6 {
		a.connect(a.pin, "", nil)
	}
}

func (a *app) enterCode() {
	a.closeCamera()
	a.code, a.page, a.pin, a.notice = true, pairing, "", ""
}

var numberIcon = glyph("<path d='M5 9h15M4 15h15M10 4l-3 16M17 4l-3 16'/>")
var scannerCorners = ui.MustParseSVG([]byte(`<svg viewBox="0 0 200 200" xmlns="http://www.w3.org/2000/svg" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round"><path d="M2 25V17Q2 2 17 2H25M175 2H183Q198 2 198 17V25M198 175V183Q198 198 183 198H175M25 198H17Q2 198 2 183V175"/></svg>`))
