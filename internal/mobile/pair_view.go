package mobile

import (
	"github.com/egoist/mygo/plugins/camera"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (a *app) pairView(c *ui.Context) {
	// Only navigation between steps can replace the editor or the preview.
	ui.DynamicOn(func() pairingStep { a.observe(); return a.pairingStep() }, func(current pairingStep) {
		switch current {
		case pairPreview:
			a.scannerView(c)
		case pairFailed:
			a.peerError(c)
		case pairCode:
			a.pinView(c)
		case pairSetup:
			a.connectView(c)
		}
	})
}

func (a *app) connectHeader(c *ui.Context) {
	ui.Row().Style(s.Width(s.Fill), s.PaddingX(12), s.Height(56), s.Align(s.Center), s.Shrink(0)).Children(func() {
		ui.Show(func() bool { a.observe(); return a.handlesBack() }, func() {
			circle(c, i18n.T("common_back"), arrow, a.back)
		})
		ui.Box().Style(s.Position(s.Absolute), s.Left(70), s.Right(70), s.Height(56), centerContent).Children(func() {
			label(c, i18n.T("pair_connect_device"), 18, s.Palette.Text)
		})
		ui.Box().Style(s.Grow(1))
		ui.Show(func() bool { a.observe(); return !a.busy && (len(a.peers) != 0 || a.demo != nil) }, func() {
			inlineAction(c, i18n.T("device_paired"), nil, a.action(a.showDevices))
		})
	})
}

func pairArt(c *ui.Context) {
	t := &s.Palette
	frame := func() s.Color { t := c.Theme(); return t.Text.Mix(t.Accent, .12) }
	absolute := s.Position(s.Absolute)
	ui.Box().Style(s.Size(206), centerContent).Children(func() {
		for _, d := range []float32{206, 154, 102} {
			ui.Box().Style(absolute, s.Size(d), s.Left((206-d)/2), s.Top((206-d)/2), s.Radius(d/2), s.BorderWidth(1), s.BorderColor(t.Accent.Alpha(.11)))
		}
		ui.Box().Style(absolute, s.Left(74), s.Top(130), s.Size(38, 32), s.Radius(4), s.Background(t.TextMuted.Alpha(.6)))
		ui.Box().Style(absolute, s.Left(55), s.Top(160), s.Size(76, 5), s.Radius(3), s.Background(t.TextMuted.Alpha(.55)))
		ui.Box().Style(absolute, s.Left(14), s.Top(44), s.Size(153, 102), centerContent, s.Radius(13), s.BorderWidth(4), s.BorderColor(frame),
			s.Dynamic(func() s.Attr {
				t := c.Theme()
				return ui.GradientFill(ui.LinearGradient{Angle: 140, From: t.Surface.Mix(t.Accent, .14), To: t.Surface})
			}), s.Shadow(s.BoxShadow{Y: 9, Blur: 24, Color: dockShadow})).Children(func() {
			ui.Image(mark).Style(s.Size(41))
		})
		ui.Box().Style(absolute, s.Right(15), s.Top(67), s.Size(59, 108), centerContent, s.Radius(15), s.BorderWidth(4), s.BorderColor(frame),
			s.Background(func() s.Color { t := c.Theme(); return t.Surface.Mix(t.Accent, .04) }),
			s.Shadow(s.BoxShadow{Y: 7, Blur: 18, Color: dockShadow})).Children(func() {
			ui.Box().Style(absolute, s.Size(20, 4), s.Top(7), s.Left(19), s.Radius(2), s.Background(frame))
			icon(c, scan, 29, t.Accent)
		})
	})
}

func pairRoom(c *ui.Context) float32 {
	in := c.SafeArea().Get()
	return c.Size().Get().Height - in.Top - in.Bottom
}

func (a *app) connectView(c *ui.Context) {
	t := &s.Palette
	a.connectHeader(c)
	room := ui.NewMemo(func() float32 { return pairRoom(c) })
	viewport.Scroll(c).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(func() s.Edges {
			return s.Pad(min(30, max(8, (room.Get()-640)/4)), 20, 24, 20)
		}), s.Gap(14)).Children(func() {
			ui.Show(func() bool { return room.Get() >= 540 }, func() { pairArt(c) })
			ui.Show(func() bool { a.observe(); return a.busy }, func() {
				ui.Text(func() string {
					a.observe()
					if a.connecting != nil {
						return i18n.With("pair_connecting_to", "device", deviceName(a.connecting))
					}
					return i18n.T("common_connecting")
				}).Style(s.FontSize(23), s.TextColor(t.Text), s.MaxWidth(s.Fill), s.SingleLine(true), s.Ellipsis("…"))
				ui.Row().Style(centerContent, s.Gap(7)).Children(func() {
					ui.Spinner().Style(s.Size(16), s.TextColor(t.TextMuted))
					label(c, i18n.T("pair_syncing_chats"), 15, t.TextMuted)
				})
				pairButton(c, nil, i18n.T("common_cancel"), false, a.back)
			}, func() {
				label(c, i18n.T("pair_connect_your_computer"), 24, t.Text)
				ui.Text(i18n.T("pair_setup_hint")).Style(s.TextColor(t.TextMuted), s.TextAlign(s.Center), s.FontSize(15), s.LineHeight(1.65))
				ui.Box().Style(s.Height(8))
				pairButton(c, scan, i18n.T("pair_scan_qr"), true, a.action(a.openCamera))
				pairButton(c, numberIcon, i18n.T("pair_enter_pairing_code"), false, a.action(a.enterCode))
				ui.DynamicOn(func() string { a.observe(); return a.notice }, func(msg string) {
					if msg != "" {
						hint(c, msg)
					}
				})
			})
		})
	})
}

func pairButton(c *ui.Context, glyph *ui.SVG, title string, primary bool, action func()) {
	e := ui.Row().Key(title).Style(s.Width(s.Fill), s.Height(52), centerContent, s.Gap(8), s.Radius(16))
	if primary {
		e.Style(s.Dynamic(func() s.Attr {
			fill, ink := viewport.Primary(c.Theme())
			return s.Of(s.Background(fill), s.TextColor(ink))
		}))
	} else {
		e.Style(s.Background(s.Palette.Surface), s.TextColor(s.Palette.Text))
	}
	button(e, title, action).Children(func() {
		if glyph != nil {
			ui.Icon(glyph).Style(s.Size(20), s.Shrink(0))
		}
		ui.Text(title).Style(s.FontSize(16), s.MinWidth(0), s.SingleLine(true))
	})
}

func (a *app) pinView(c *ui.Context) {
	t := &s.Palette
	a.headerAction(c, i18n.T("pair_pairing_code"), func() {
		circle(c, i18n.T("pair_scan_qr"), scan, a.action(a.openCamera))
	})
	room := ui.NewMemo(func() float32 { return pairRoom(c) })
	tall := func() bool { return room.Get() >= 270 }
	viewport.Scroll(c).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Dynamic(func() s.Attr {
			if !tall() {
				return s.Of(s.Padding(5, 16), s.Gap(8))
			}
			return s.Of(s.Padding(min(65, max(10, (room.Get()-275)/3)), 16, 18, 16), s.Gap(16))
		})).Children(func() {
			ui.Show(tall, func() { label(c, i18n.T("pair_code_hint"), 23, t.Text) })
			ui.Show(func() bool { return room.Get() >= 178 }, func() { label(c, i18n.T("pair_code_location"), 14, t.TextMuted) })
			ui.Show(tall, func() { ui.Box().Style(s.Height(8)) })
			a.pinField(c)
			notice := ui.NewMemo(func() string { a.observe(); return a.notice })
			ui.Show(func() bool { return notice.Get() != "" }, func() {
				ui.Text(notice.Get).Style(s.TextColor(t.Danger), s.TextAlign(s.Center), s.FontSize(15))
			})
		})
	})
}

// The native field owns focus, selection and composition. Its six display
// cells follow the committed text without replacing the editor on each edit.
func (a *app) pinField(c *ui.Context) {
	t := &s.Palette
	ui.Box().Style(s.Width(s.Fill), s.MaxWidth(410), s.Height(60)).Children(func() {
		value := ui.NewSignal(a.pin)
		field := form.Input(value).Keyboard(ui.KeyboardNumber).MaxLength(7).Label(i18n.T("pair_six_digits")).AutoFocus().FocusRing(false).
			Style(s.Size(s.Fill), s.TextColor(s.Color{}), s.CaretColor(s.Color{}), s.SelectionColor(s.Color{}), s.Background(s.Color{}), s.BorderWidth(0))
		field.OnChange(a.action(func() {
			a.pin = value.Peek()
			a.pinChanged()
			value.Set(a.pin)
		}))
		ui.Row().Style(s.Position(s.Absolute), s.Insets(0), s.Gap(6)).IgnoreInput(true).Children(func() {
			for i := range 6 {
				ui.Box().Key(i).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(60), centerContent, s.Radius(15), s.Background(t.Surface),
					s.BorderWidth(2), s.BorderColor(s.Color{}), s.When(func() bool { return field.Focused() && i == len(value.Get()) }, s.BorderColor(t.Accent))).Children(func() {
					ui.Text(func() string {
						if pin := value.Get(); i < len(pin) {
							return pin[i : i+1]
						}
						return ""
					}).Style(s.FontSize(23), s.TextColor(t.Text))
				})
			}
		})
	})
}

func (a *app) scannerView(c *ui.Context) {
	t := &s.Palette
	ui.Show(func() bool { a.observe(); return a.cameraFailed }, func() {
		a.header(c, i18n.T("pair_scan_qr_code"))
		emptyState(c, cameraIcon, i18n.T("pair_camera_unavailable"), "", i18n.T("pair_use_pairing_code"), a.action(a.enterCode))
	}, func() {
		ui.Row().Style(s.Height(56), s.PaddingX(12), s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			button(ui.Box().Style(s.Size(44), s.Radius(22), s.Background(t.Text.Alpha(.1)), centerContent), i18n.T("common_close"), a.back).Children(func() { icon(c, closeIcon, 20, t.Text) })
			label(c, i18n.T("pair_scan_qr_code"), 18, t.Text).Style(s.Grow(1), s.Basis(0), s.TextAlign(s.Center))
			ui.Box().Style(s.Width(44))
		})
		size := ui.NewMemo(func() float32 { return max(72, min(330, c.Size().Get().Width-72, pairRoom(c)-200)) })
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinHeight(0), centerContent, s.Gap(18), s.Width(s.Fill)).Children(func() {
			ui.Text(func() string {
				a.observe()
				if a.notice != "" {
					return a.notice
				}
				return i18n.T("pair_align_code_hint")
			}).Style(s.FontSize(15), s.TextColor(t.TextMuted), s.SingleLine(true), s.MinWidth(0))
			ui.Box().Style(s.Size(size), centerContent).Children(func() {
				ui.DynamicOn(func() *camera.Camera { a.observe(); return a.cam }, func(cam *camera.Camera) {
					if cam != nil {
						ui.WebView(cam).Style(s.Size(func() float32 { return size.Get() - 8 }))
					} else {
						ui.Spinner().Style(s.Size(24), s.TextColor(t.TextMuted))
					}
				})
				ui.Icon(scannerCorners).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Size(size), s.TextColor(t.Text)).IgnoreInput(true)
			})
		})
		ui.Row().Style(s.Height(68), s.Width(s.Fill), centerContent).Children(func() {
			title := i18n.T("pair_use_pairing_code")
			button(ui.Row().Style(s.Height(46), centerContent, s.PaddingX(19), s.Gap(7), s.Radius(23), s.Background(t.Text.Alpha(.12))), title, a.action(a.enterCode)).Children(func() {
				icon(c, numberIcon, 18, t.Text)
				label(c, title, 15, t.Text)
			})
		})
	})
}

func (a *app) peerError(c *ui.Context) {
	a.connectHeader(c)
	ui.DynamicOn(func() string {
		a.observe()
		if a.connecting == nil {
			return i18n.T("connection_retry")
		}
		return i18n.With("pair_connect_failed", "device", deviceName(a.connecting))
	}, func(message string) {
		emptyState(c, offlineIcon, message, "", i18n.T("common_retry"), a.action(func() { a.connect("", "", a.connecting) }))
	})
}
