package updates

import (
	"context"
	"net/http"
	"runtime"
	"strconv"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/identity"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/product"
)

var backIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M15 6l-6 6 6 6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`))

type View struct {
	Recovering func() bool
	transfer
	source                               int
	installer                            installer
	build                                int
	app                                  installed
	state                                status
	Mark                                 *ui.SVG
	ctx                                  context.Context
	cancel                               context.CancelFunc
	demo, checking, failed, browserError bool
	tag                                  string
	post                                 func(func())
	exit                                 func()
	transport                            http.RoundTripper
	open                                 func(string) error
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
		return
	}
	v.transfer = transfer{}
	v.checking, v.failed, v.browserError, v.tag = true, false, false, ""
	go func() {
		r, err := latest(v.ctx, v.transport)
		if v.ctx.Err() != nil {
			return
		}
		v.post(func() {
			if v.ctx.Err() == nil {
				v.checking, v.failed, v.tag = false, err != nil, r.Tag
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
			}
		})
	}()
}

func (v *View) visit() {
	if !v.demo && v.app.os != "android" && v.ctx.Err() == nil {
		v.browserError = v.open(releasePage(v.tag)) != nil
	}
}

func outline(path string) *ui.SVG {
	return ui.MustParseSVG([]byte("<svg viewBox='0 0 24 24' xmlns='http://www.w3.org/2000/svg' fill='none' stroke='currentColor' stroke-width='1.7' stroke-linecap='round' stroke-linejoin='round'>" + path + "</svg>"))
}

var (
	phoneIcon = outline("<rect x='6' y='2' width='12' height='20' rx='2'/><path d='M11 18h2'/>")
	checkIcon = outline("<path d='M20 11a8 8 0 0 0-13.5-5L4 9m0-5v5h5M4 13a8 8 0 0 0 13.5 5l2.5-3m0 5v-5h-5'/>")
)

func (v *View) result(t *ui.Theme) (string, ui.Color) {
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

func detail(c *ui.Context, icon *ui.SVG, title, value string, tint ui.Color) {
	t := c.Theme()
	ui.Row(c).FillWidth().Height(56).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Icon(c, icon).Size(20, 20).TextColor(t.Text)
		ui.Text(c, title).MaxLines(2).MinWidth(0).Grow(1).Basis(0).FontSize(16).TextColor(t.Text)
		name := ui.Text(c, value).SingleLine().MaxWidthPercent(50).FontSize(14).TextColor(tint)
		if tint != t.TextMuted {
			name.Background(tint.Alpha(.1)).Padding(5, 9).Radius(10)
		}
	})
}

func (v *View) Draw(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().Height(56).Shrink(0).AlignItems(ui.Center).PaddingX(16).Gap(8).Children(func() {
		ui.Box(c).Size(44, 44).Shrink(0).Center().Radius(22).Background(t.Surface).Role(ui.RoleButton).Label(i18n.T("common_back")).OnClick(v.exit).Children(func() {
			ui.Icon(c, backIcon).Size(21, 21).TextColor(t.Text)
		})
		viewport.PageTitle(c, i18n.T("profile_version_and_updates"), v.Recovering)
		ui.Box(c).Width(44)
	})
	viewport.Scroll(c).Fill().Children(func() {
		ui.Column(c).FillWidth().Padding(12, 16, 24, 16).Gap(14).Children(func() {
			ui.Column(c).FillWidth().AlignItems(ui.Center).PaddingY(30).Gap(11).Children(func() {
				if v.Mark != nil {
					ui.Box(c).Size(56, 56).Radius(18).Center().Background(t.Surface).Shadow(0, 5, 20, -3, t.Text.Alpha(.1)).Children(func() {
						ui.Image(c, v.Mark).Size(46, 46)
					})
				}
				ui.Text(c, "Sailry").FontSize(22).TextColor(t.Text)
				version := v.app.version + " (" + strconv.Itoa(v.app.build) + ")"
				if v.app.preview {
					version = i18n.T("update_preview") + "  " + version
				}
				ui.Text(c, version).FontSize(15).TextColor(t.TextMuted)
			})
			ui.Column(c).FillWidth().Radius(21).PaddingX(16).Background(t.Surface).Children(func() {
				detail(c, phoneIcon, i18n.T("update_current_version"), v.app.version, t.TextMuted)
				ui.Box(c).FillWidth().Height(1).Background(t.Border)
				status, tone := v.result(t)
				detail(c, checkIcon, i18n.T("update_check_result"), status, tone)
			})
			if v.failed {
				message := i18n.T("update_check_connection")
				if v.demo {
					message = i18n.T("update_connect_to_check_for_updates")
				}
				ui.Text(c, message).FontSize(14).TextColor(t.TextMuted).PaddingX(6)
			} else if v.tag != "" && v.state != current {
				v.releaseInfo(c)
			}
			if v.stop != nil || v.installing {
				return
			}
			title := i18n.T("update_check_for_updates")
			if v.failed {
				title = i18n.T("update_try_again")
			}
			if v.checking {
				title = i18n.T("update_checking")
			}
			ui.Row(c).FillWidth().Height(48).Center().Radius(17).Background(t.Surface).Role(ui.RoleButton).Label(title).Disabled(v.checking).OnClick(v.check).Children(func() {
				ui.Text(c, title).FontSize(16).TextColor(t.Text)
			})
		})
	})
}

func (v *View) releaseInfo(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).FillWidth().Radius(21).Padding(16).Gap(12).Background(t.Surface).Children(func() {
		value := v.tag
		if v.build > 0 {
			value += " (" + strconv.Itoa(v.build) + ")"
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, i18n.T("update_latest_stable_release")).FontSize(16).TextColor(t.Text).Grow(1).Basis(0).MinWidth(0).SingleLine()
			ui.Text(c, value).FontSize(14).TextColor(t.TextMuted).MaxWidthPercent(55).SingleLine()
		})
		note := ""
		switch {
		case v.app.preview:
			note = i18n.T("update_preview_warning")
		case v.state == unavailable:
			note = i18n.T("update_incompatible")
		case v.state == available && v.app.os != "android":
			note = i18n.T("update_original_channel")
		}
		if note != "" {
			ui.Text(c, note).FontSize(14).LineHeight(1.5).TextColor(t.TextMuted)
		}
		if v.app.os == "android" {
			if v.state == available {
				v.downloadControls(c)
			}
			return
		}
		title := i18n.T("update_view_releases_on_github")
		ui.Row(c).FillWidth().Height(44).Center().Radius(14).Background(t.Accent.Alpha(.1)).Role(ui.RoleButton).Label(title).OnClick(v.visit).Children(func() { ui.Text(c, title).FontSize(15).TextColor(t.Accent) })
		if v.browserError {
			ui.Text(c, i18n.T("update_browser_failed")).FontSize(14).TextColor(t.Warning)
		}
	})
}
