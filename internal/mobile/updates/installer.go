package updates

import (
	"context"
	"errors"
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type installer interface {
	cache(context.Context) (string, error)
	install(context.Context, string, int) (permission bool, err error)
}

type androidInstaller struct{}

func (androidInstaller) cache(ctx context.Context) (string, error) {
	var result struct {
		Path string `json:"path"`
	}
	err := mygo.Native("sailryUpdate").Call(ctx, "cache", nil, &result)
	return result.Path, err
}

func (androidInstaller) install(ctx context.Context, name string, build int) (bool, error) {
	var result struct {
		Permission bool `json:"permission"`
		Invalid    bool `json:"invalid"`
	}
	err := mygo.Native("sailryUpdate").Call(ctx, "install", map[string]any{"name": name, "build": build}, &result)
	if result.Invalid {
		return false, errVerification
	}
	return result.Permission, err
}

type transfer struct {
	apk               asset
	stop              context.CancelFunc
	progress          progress
	ready, installing bool
	message           i18n.Key
}

func (v *View) startDownload() {
	if v.demo || v.app.os != "android" || v.app.preview || v.state != available || v.checking || v.stop != nil || v.ready || v.ctx.Err() != nil || v.apk.filename() == "" {
		return
	}
	ctx, cancel := context.WithCancel(v.ctx)
	v.stop, v.progress, v.message = cancel, progress{}, ""
	a, accelerated := v.apk, v.source == 1
	go func() {
		dir, err := v.installer.cache(ctx)
		if err == nil {
			err = download(ctx, v.transport, dir, a, accelerated, func(p progress) {
				v.post(func() {
					if ctx.Err() == nil {
						v.progress = p
					}
				})
			})
		}
		v.post(func() {
			if ctx.Err() != nil {
				return
			}
			cancel()
			v.stop = nil
			switch {
			case errors.Is(err, errVerification):
				v.message = i18n.Key("update_verification_failed")
			case err != nil:
				v.message = i18n.Key("update_download_failed")
			default:
				v.ready = true
			}
		})
	}()
}

func (v *View) cancelDownload() {
	if v.stop != nil {
		v.stop()
		v.stop = nil
		v.progress = progress{}
	}
}

func (v *View) install() {
	if !v.ready || v.installing || v.ctx.Err() != nil {
		return
	}
	v.installing, v.message = true, ""
	name, build := v.apk.filename(), v.build
	go func() {
		permission, err := v.installer.install(v.ctx, name, build)
		v.post(func() {
			if v.ctx.Err() != nil {
				return
			}
			v.installing = false
			switch {
			case errors.Is(err, errVerification):
				v.ready = false
				v.message = i18n.Key("update_verification_failed")
			case err != nil:
				v.message = i18n.Key("update_install_failed")
			case permission:
				v.message = i18n.Key("update_permission")
			}
		})
	}()
}

func (v *View) downloadControls(c *ui.Context) {
	t := c.Theme()
	if !v.ready {
		viewport.Segments(c, []string{i18n.T("update_direct"), i18n.T("update_mirror")}, v.source, v.stop != nil, func(index int) { v.source = index })
	}
	if v.stop != nil {
		percent := v.progress.bytes * 100 / v.apk.Size
		ui.Box(c).FillWidth().Height(6).Radius(3).Background(t.SurfaceHover).Children(func() { ui.Box(c).Height(6).WidthPercent(float32(percent)).Radius(3).Background(t.Accent) })
		ui.Text(c, fmt.Sprintf("%d%%   %.1f / %.1f MiB", percent, float64(v.progress.bytes)/(1<<20), float64(v.apk.Size)/(1<<20))).FontSize(14).TextColor(t.TextMuted)
		if v.progress.fallback {
			ui.Text(c, i18n.T("update_fallback")).FontSize(14).TextColor(t.TextMuted)
		}
	}
	if v.message != "" {
		ui.Text(c, v.message.Text()).FontSize(14).TextColor(t.Warning)
	}
	title, action := i18n.T("update_download"), v.startDownload
	switch {
	case v.installing:
		title = i18n.T("update_installing")
	case v.ready:
		title, action = i18n.T("update_install"), v.install
	case v.stop != nil:
		title, action = i18n.T("common_cancel"), v.cancelDownload
	}
	ui.Row(c).FillWidth().Height(46).Center().Radius(14).Background(t.Accent.Alpha(.1)).Role(ui.RoleButton).Label(title).Disabled(v.installing).OnClick(action).Children(func() { ui.Text(c, title).FontSize(16).TextColor(t.Accent) })
}
