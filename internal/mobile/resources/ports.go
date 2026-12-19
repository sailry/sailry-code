package resources

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

type mapping struct {
	remote, local int
	cancel        context.CancelFunc
}

func (m mapping) url() string { return fmt.Sprintf("http://127.0.0.1:%d", m.local) }

type ports struct {
	port     string
	mappings []mapping
}

func (v *View) forward() {
	if v.busy || v.pending != nil || v.ask != nil || v.ctx.Err() != nil || v.client == nil && v.sample == nil {
		return
	}
	remote, err := strconv.Atoi(strings.TrimSpace(v.port))
	if err != nil || remote < 1 || remote > 65535 {
		v.issue = i18n.T("port_range_hint")
		return
	}
	for _, m := range v.mappings {
		if m.remote == remote {
			v.issue = i18n.T("port_already_forwarded")
			return
		}
	}
	if v.client == nil {
		// The preview never opens a socket or launches a browser on local ports.
		local := 51828
		for slices.ContainsFunc(v.mappings, func(m mapping) bool { return m.local == local }) {
			local++
		}
		if local > 65535 {
			return
		}
		v.mappings = append(v.mappings, mapping{remote: remote, local: local})
		v.issue, v.port = "", ""
		return
	}
	f, ok := v.client.(interface {
		Forward(context.Context, int) (int, error)
	})
	if !ok {
		v.issue = i18n.T("port_forwarding_unavailable")
		return
	}
	ctx, cancel := context.WithCancel(v.ctx)
	v.issue, v.busy = "", true
	go func() {
		local, err := f.Forward(ctx, remote)
		if ctx.Err() != nil {
			return
		}
		v.post(func() {
			if ctx.Err() != nil {
				return
			}
			v.busy = false
			if err != nil || local < 1 || local > 65535 {
				cancel()
				v.issue = i18n.T("port_forwarding_failed")
				return
			}
			v.mappings = append(v.mappings, mapping{remote, local, cancel})
			v.port = ""
		})
	}()
}

func (v *View) stopMapping(m mapping) {
	v.confirmRemoval(i18n.T("port_stop_title"), i18n.With("port_stop_warning", "port", strconv.Itoa(m.local)), i18n.T("port_stop_forwarding"), func() {
		for i, current := range v.mappings {
			if current.local == m.local && current.remote == m.remote {
				if current.cancel != nil {
					current.cancel()
				}
				v.mappings = slices.Delete(v.mappings, i, i+1)
				return
			}
		}
	})
}
