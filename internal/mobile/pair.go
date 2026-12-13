package mobile

import (
	"context"
	"strings"

	"github.com/egoist/mygo/plugins/camera"
	"github.com/egoist/mygo/plugins/permissionflow"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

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
		if ctx.Err() != nil || a.cam == nil || a.page != scanning {
			return
		}
		pin, origin, err := wire.ParseQR(code.Text)
		if err != nil {
			a.notice = i18n.T("pair_scan_sailry_code")
			a.win.Invalidate()
			return
		}
		a.closeCamera()
		a.page = pairing
		a.connect(pin, origin, nil)
		a.win.Invalidate()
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

func (a *app) enterCode() {
	a.closeCamera()
	a.code, a.page, a.pin, a.notice = true, pairing, "", ""
}

var numberIcon = glyph("<path d='M5 9h15M4 15h15M10 4l-3 16M17 4l-3 16'/>")
var scannerCorners = ui.MustParseSVG([]byte(`<svg viewBox="0 0 200 200" xmlns="http://www.w3.org/2000/svg" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round"><path d="M2 25V17Q2 2 17 2H25M175 2H183Q198 2 198 17V25M198 175V183Q198 198 183 198H175M25 198H17Q2 198 2 183V175"/></svg>`))

func (a *app) pairView(c *ui.Context) {
	switch {
	case a.page == scanning:
		a.scannerView(c)
	case a.busy:
		a.connectView(c)
	case a.connecting != nil:
		a.peerError(c)
	case a.code:
		a.pinView(c)
	default:
		a.connectView(c)
	}
}

func (a *app) connectHeader(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().PaddingX(12).Height(56).AlignItems(ui.Center).Shrink(0).Children(func() {
		if a.handlesBack() {
			circle(c, i18n.T("common_back"), arrow, a.back)
		}
		ui.Box(c).Absolute().Left(70).Right(70).Height(56).Center().Children(func() {
			label(c, i18n.T("pair_connect_device"), 18, t.Text)
		})
		ui.Box(c).Grow(1)
		if !a.busy && (len(a.peers) != 0 || a.demo != nil) {
			inlineAction(c, i18n.T("device_paired"), nil, a.showDevices)
		}
	})
}

// The same drawing works at all device scales, including when reconnecting.
func pairArt(c *ui.Context) {
	t := c.Theme()
	frame := t.Text.Mix(t.Accent, .12)
	ui.Box(c).Size(206, 206).Center().Children(func() {
		for _, d := range []float32{206, 154, 102} {
			ui.Box(c).Absolute().Size(d, d).Left((206-d)/2).Top((206-d)/2).Radius(d/2).Border(1, t.Accent.Alpha(.11))
		}
		ui.Box(c).Absolute().Left(74).Top(130).Size(38, 32).Radius(4).Background(t.TextMuted.Alpha(.6))
		ui.Box(c).Absolute().Left(55).Top(160).Size(76, 5).Radius(3).Background(t.TextMuted.Alpha(.55))
		ui.Box(c).Absolute().Left(14).Top(44).Size(153, 102).Center().Radius(13).Border(4, frame).
			LinearGradient(ui.LinearGradient{Angle: 140, From: t.Surface.Mix(t.Accent, .14), To: t.Surface}).
			Shadow(0, 9, 24, 0, dockShadow).Children(func() {
			ui.Image(c, mark).Size(41, 41)
		})
		ui.Box(c).Absolute().Right(15).Top(67).Size(59, 108).Center().Radius(15).Background(t.Surface.Mix(t.Accent, .04)).Border(4, frame).
			Shadow(0, 7, 18, 0, dockShadow).Children(func() {
			ui.Box(c).Absolute().Width(20).Height(4).Top(7).Left(19).Radius(2).Background(frame)
			icon(c, scan, 29, t.Accent)
		})
	})
}

func (a *app) connectView(c *ui.Context) {
	t := c.Theme()
	a.connectHeader(c)
	_, height := c.Size()
	top, _, bottom, _ := c.SafeArea()
	viewport.Scroll(c).FillWidth().Grow(1).Basis(0).Children(func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(min(30, max(8, (height-top-bottom-640)/4)), 20, 24, 20).Gap(14).Children(func() {
			if height-top-bottom >= 540 {
				pairArt(c)
			}
			if a.busy {
				name := i18n.T("common_connecting")
				if a.connecting != nil {
					name = i18n.With("pair_connecting_to", "device", deviceName(a.connecting))
				}
				label(c, name, 23, t.Text).MaxWidthPercent(100).Ellipsis("…")
				ui.Row(c).Center().Gap(7).Children(func() {
					ui.Spinner(c).Size(16, 16).TextColor(t.TextMuted)
					label(c, i18n.T("pair_syncing_chats"), 15, t.TextMuted)
				})
				pairButton(c, nil, i18n.T("common_cancel"), false, a.back)
				return
			}
			label(c, i18n.T("pair_connect_your_computer"), 24, t.Text)
			ui.Text(c, i18n.T("pair_setup_hint")).TextColor(t.TextMuted).TextAlign(ui.Center).FontSize(15).LineHeight(1.65)
			ui.Box(c).Height(8)
			pairButton(c, scan, i18n.T("pair_scan_qr"), true, a.openCamera)
			pairButton(c, numberIcon, i18n.T("pair_enter_pairing_code"), false, a.enterCode)
			if a.notice != "" {
				hint(c, a.notice)
			}
		})
	})
}

func pairButton(c *ui.Context, glyph *ui.SVG, title string, primary bool, action func()) {
	t := c.Theme()
	surface, ink := t.Surface, t.Text
	if primary {
		surface, ink = viewport.Primary(t)
	}
	button(ui.Row(c.Key(title)).FillWidth().Height(52).Center().Gap(8).Radius(16).Background(surface), title, action).Children(func() {
		if glyph != nil {
			icon(c, glyph, 20, ink)
		}
		label(c, title, 16, ink)
	})
}

func (a *app) pinView(c *ui.Context) {
	t := c.Theme()
	a.headerAction(c, i18n.T("pair_pairing_code"), func() {
		circle(c, i18n.T("pair_scan_qr"), scan, a.openCamera)
	})
	_, h := c.Size()
	top, _, bottom, _ := c.SafeArea()
	room := h - top - bottom
	viewport.Scroll(c).FillWidth().Grow(1).Basis(0).Children(func() {
		panel := ui.Column(c).FillWidth().Padding(min(65, max(10, (room-275)/3)), 16, 18, 16).AlignItems(ui.Center).Gap(16)
		if room < 270 {
			panel.PaddingY(5).Gap(8)
		}
		panel.Children(func() {
			if room >= 270 {
				label(c, i18n.T("pair_code_hint"), 23, t.Text)
			}
			if room >= 178 {
				label(c, i18n.T("pair_code_location"), 14, t.TextMuted)
			}
			if room >= 270 {
				ui.Box(c).Height(8)
			}
			a.pinField(c)
			if a.notice != "" {
				ui.Text(c, a.notice).TextColor(t.Danger).TextAlign(ui.Center).FontSize(15)
			}
		})
	})
}

// One real field handles paste, editing and the native number keyboard.
// The cells are presentation only and never interrupt keyboard focus.
func (a *app) pinField(c *ui.Context) {
	t := c.Theme()
	ui.Box(c).FillWidth().MaxWidth(410).Height(60).Children(func() {
		field := form.Input(c, &a.pin).Fill().Label(i18n.T("pair_six_digits")).Keyboard(ui.KeyboardNumber).MaxLength(7).
			AutoFocus().FocusRing(false).TextColor(ui.Color{}).CaretColor(ui.Color{}).SelectionColor(ui.Color{}).Background(ui.Color{}).Border(0, ui.Color{})
		field.OnChange(func() {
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
		})
		ui.Row(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Gap(6).IgnoreInput(true).Children(func() {
			for i := range 6 {
				edge := ui.Color{}
				if field.Focused() && i == len(a.pin) {
					edge = t.Accent
				}
				ui.Box(c.Key(i)).Grow(1).Basis(0).MinWidth(0).Height(60).Center().Radius(15).Background(t.Surface).Border(2, edge).Children(func() {
					if i < len(a.pin) {
						label(c, a.pin[i:i+1], 23, t.Text)
					}
				})
			}
		})
	})
}

func (a *app) scannerView(c *ui.Context) {
	t := c.Theme()
	if a.cameraFailed {
		a.header(c, i18n.T("pair_scan_qr_code"))
		emptyState(c, cameraIcon, i18n.T("pair_camera_unavailable"), "", i18n.T("pair_use_pairing_code"), a.enterCode)
		return
	}
	ui.Row(c).Height(56).PaddingX(12).FillWidth().AlignItems(ui.Center).Children(func() {
		button(ui.Box(c).Size(44, 44).Radius(22).Background(t.Text.Alpha(.1)).Center(), i18n.T("common_close"), a.back).Children(func() { icon(c, closeIcon, 20, t.Text) })
		label(c, i18n.T("pair_scan_qr_code"), 18, t.Text).Grow(1).Basis(0).TextAlign(ui.Center)
		ui.Box(c).Width(44)
	})
	w, h := c.Size()
	top, _, bottom, _ := c.SafeArea()
	size := max(72, min(330, w-72, h-top-bottom-200))
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Center().Gap(18).FillWidth().Children(func() {
		title := a.notice
		if title == "" {
			title = i18n.T("pair_align_code_hint")
		}
		label(c, title, 15, t.TextMuted)
		ui.Box(c).Size(size, size).Center().Children(func() {
			// MyGo hosts the native AVCaptureSession or CameraX surface in
			// its platform view slot. The framing stays outside the preview.
			if a.cam != nil {
				ui.WebView(c, a.cam).Size(size-8, size-8)
			} else {
				ui.Spinner(c).Size(24, 24).TextColor(t.TextMuted)
			}
			ui.Icon(c, scannerCorners).Absolute().Left(0).Top(0).Size(size, size).TextColor(t.Text).IgnoreInput(true)
		})
	})
	ui.Row(c).Height(68).FillWidth().Center().Children(func() {
		title := i18n.T("pair_use_pairing_code")
		button(ui.Row(c).Height(46).Center().PaddingX(19).Gap(7).Radius(23).Background(t.Text.Alpha(.12)), title, a.enterCode).Children(func() {
			icon(c, numberIcon, 18, t.Text)
			label(c, title, 15, t.Text)
		})
	})
}

func (a *app) peerError(c *ui.Context) {
	a.connectHeader(c)
	peer := a.connecting
	emptyState(c, offlineIcon, i18n.With("pair_connect_failed", "device", deviceName(peer)), "", i18n.T("common_retry"), func() { a.connect("", "", peer) })
}
