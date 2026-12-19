//go:build mygo1

package updates

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type viewTheme = s.Colors
type viewColor = s.Color

// Signals belong to the page, not to individual release cards. A check may
// finish before the first mount, or while another page covers this one.
type viewSignals struct {
	result       *ui.Signal[checkResult]
	browserError *ui.Signal[bool]
	source       *ui.Signal[int]
	mode         *ui.Signal[downloadMode]
	progress     *ui.Signal[progress]
	message      *ui.Signal[i18n.Key]
}

func (v *View) publish() {
	if b := v.signals; b != nil {
		b.result.Set(v.checkResult)
		b.browserError.Set(v.browserError)
		b.source.Set(v.source)
		b.mode.Set(v.mode())
		b.progress.Set(v.progress)
		b.message.Set(v.message)
	}
}

var (
	centered   = s.Of(s.Align(s.Center), s.Justify(s.Center))
	singleLine = s.Of(s.SingleLine(true), s.Ellipsis("…"))
	flexTitle  = s.Of(s.MinWidth(0), s.Grow(1), s.Basis(0), s.FontSize(16), s.TextColor(s.Palette.Text))
	accentRow  = s.Of(s.Width(s.Fill), centered, s.Radius(14), s.Background(s.Palette.Accent.Alpha(.1)))
)

func detail(icon *ui.SVG, title, value string, tint s.Color) {
	ui.Row().Style(s.Width(s.Fill), s.Height(56), s.Align(s.Center), s.Gap(10)).Children(func() {
		ui.Icon(icon).Style(s.Size(20), s.TextColor(s.Palette.Text))
		ui.Text(title).Style(flexTitle, s.MaxLines(2))
		ui.Text(value).Style(singleLine, s.MaxWidth(s.Percent(50)), s.FontSize(14), s.TextColor(tint),
			s.When(tint != s.Palette.TextMuted, s.Background(tint.Alpha(.1)), s.Padding(5, 9), s.Radius(10)))
	})
}

func (v *View) Draw(c *ui.Context) {
	if v.signals == nil {
		v.signals = &viewSignals{
			result: ui.NewSignal(v.checkResult), browserError: ui.NewSignal(v.browserError),
			source: ui.NewSignal(v.source), mode: ui.NewSignal(v.mode()),
			progress: ui.NewSignal(v.progress), message: ui.NewSignal(v.message),
		}
	}
	b := v.signals
	t := &s.Palette
	ui.Row().Style(s.Width(s.Fill), s.Height(56), s.Shrink(0), s.Align(s.Center), s.PaddingX(16), s.Gap(8)).Children(func() {
		ui.Box().Style(s.Size(44), s.Shrink(0), centered, s.Radius(22), s.Background(t.Surface)).Role(ui.RoleButton).Label(i18n.T("common_back")).OnClick(v.exit).Children(func() {
			ui.Icon(backIcon).Style(s.Size(21), s.TextColor(t.Text))
		})
		viewport.PageTitle(c, i18n.T("profile_version_and_updates"), v.Recovering)
		ui.Box().Style(s.Width(44))
	})
	viewport.Scroll(c).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12, 16, 24, 16), s.Gap(14)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.PaddingY(30), s.Gap(11)).Children(func() {
				if v.Mark != nil {
					ui.Box().Style(s.Size(56), s.Radius(18), centered, s.Background(t.Surface), s.Shadow(s.BoxShadow{Y: 5, Blur: 20, Spread: -3, Color: t.Text.Alpha(.1)})).Children(func() {
						ui.Image(v.Mark).Style(s.Size(46))
					})
				}
				ui.Text("Sailry").Style(s.FontSize(22), s.TextColor(t.Text))
				ui.Text(v.app.versionLabel()).Style(s.FontSize(15), s.TextColor(t.TextMuted))
			})
			ui.Column().Style(s.Width(s.Fill), s.Radius(21), s.PaddingX(16), s.Background(t.Surface)).Children(func() {
				detail(phoneIcon, i18n.T("update_current_version"), v.app.version, t.TextMuted)
				ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(t.Border))
				ui.DynamicOn(b.result.Get, func(r checkResult) {
					status, tone := r.result(t)
					detail(checkIcon, i18n.T("update_check_result"), status, tone)
				})
			})
			ui.DynamicOn(b.result.Get, func(r checkResult) {
				if r.failed {
					ui.Text(v.failureMessage()).Style(s.FontSize(14), s.TextColor(t.TextMuted), s.PaddingX(6))
				} else if r.tag != "" && r.state != current {
					v.releaseInfo(c, r)
				}
			})
			ui.Show(func() bool { mode := b.mode.Get(); return mode != downloading && mode != installing }, func() {
				title := func() string { return b.result.Get().checkTitle() }
				ui.Row().Style(s.Width(s.Fill), s.Height(48), centered, s.Radius(17), s.Background(t.Surface)).Role(ui.RoleButton).Label(title).
					Disabled(func() bool { return b.result.Get().checking }).OnClick(v.check).Children(func() {
					ui.Text(title).Style(s.FontSize(16), s.TextColor(t.Text))
				})
			})
		})
	})
}

func (v *View) releaseInfo(c *ui.Context, r checkResult) {
	t := &s.Palette
	ui.Column().Style(s.Width(s.Fill), s.Radius(21), s.Padding(16), s.Gap(12), s.Background(t.Surface)).Children(func() {
		value, note := r.releaseText(v.app)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(i18n.T("update_latest_stable_release")).Style(flexTitle, singleLine)
			ui.Text(value).Style(s.FontSize(14), s.TextColor(t.TextMuted), s.MaxWidth(s.Percent(55)), singleLine)
		})
		if note != "" {
			ui.Text(note).Style(s.FontSize(14), s.LineHeight(1.5), s.TextColor(t.TextMuted))
		}
		if v.app.os == "android" {
			if r.state == available {
				v.downloadControls(c, v.apk.Size)
			}
			return
		}
		title := i18n.T("update_view_releases_on_github")
		ui.Row().Style(accentRow, s.Height(44)).Role(ui.RoleButton).Label(title).OnClick(v.visit).Children(func() {
			ui.Text(title).Style(s.FontSize(15), s.TextColor(t.Accent))
		})
		ui.Show(v.signals.browserError, func() {
			ui.Text(i18n.T("update_browser_failed")).Style(s.FontSize(14), s.TextColor(t.Warning))
		})
	})
}

func (v *View) downloadControls(c *ui.Context, size int64) {
	b := v.signals
	t := &s.Palette
	ui.DynamicOn(b.mode.Get, func(mode downloadMode) {
		if mode == downloadIdle || mode == downloading {
			ui.DynamicOn(b.source.Get, func(index int) {
				viewport.Segments(c, []string{i18n.T("update_direct"), i18n.T("update_mirror")}, index, mode == downloading, v.chooseSource)
			})
		}
		if mode == downloading {
			ui.Box().Style(s.Width(s.Fill), s.Height(6), s.Radius(3), s.Background(t.SurfaceHover)).Children(func() {
				ui.Box().Style(s.Height(6), s.Width(func() s.Length { return s.Percent(float32(b.progress.Get().percent(size))) }), s.Radius(3), s.Background(t.Accent))
			})
			ui.Text(func() string { return b.progress.Get().label(size) }).Style(s.FontSize(14), s.TextColor(t.TextMuted))
			ui.Show(func() bool { return b.progress.Get().fallback }, func() {
				ui.Text(i18n.T("update_fallback")).Style(s.FontSize(14), s.TextColor(t.TextMuted))
			})
		}
		ui.DynamicOn(b.message.Get, func(message i18n.Key) {
			if message != "" {
				ui.Text(message.Text()).Style(s.FontSize(14), s.TextColor(t.Warning))
			}
		})
		title, action := mode.action(v)
		ui.Row().Style(accentRow, s.Height(46)).Role(ui.RoleButton).Label(title).Disabled(mode == installing).OnClick(action).Children(func() {
			ui.Text(title).Style(s.FontSize(16), s.TextColor(t.Accent))
		})
	})
}
