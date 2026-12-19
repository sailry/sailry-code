package updates

import (
	"context"
	"errors"

	"github.com/egoist/mygo"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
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
	v.publish()
	a, accelerated := v.apk, v.source == 1
	go func() {
		dir, err := v.installer.cache(ctx)
		if err == nil {
			err = download(ctx, v.transport, dir, a, accelerated, func(p progress) {
				v.post(func() {
					if ctx.Err() == nil {
						v.progress = p
						v.publish()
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
			v.publish()
		})
	}()
}

func (v *View) cancelDownload() {
	if v.stop != nil {
		v.stop()
		v.stop = nil
		v.progress = progress{}
		v.publish()
	}
}

func (v *View) install() {
	if !v.ready || v.installing || v.ctx.Err() != nil {
		return
	}
	v.installing, v.message = true, ""
	v.publish()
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
			v.publish()
		})
	}()
}
