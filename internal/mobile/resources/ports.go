package resources

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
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

func (v *View) drawPorts(c *ui.Context) {
	t := c.Theme()
	viewport.Scroll(c).Fill().Children(func() {
		ui.Column(c).FillWidth().Gap(15).PaddingBottom(20).Children(func() {
			viewport.Card(c).Padding(16).Gap(11).Children(func() {
				ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					tile(c, plugIcon, t.Success)
					host := v.computer
					if host == "" {
						host = i18n.T("common_computer")
					}
					text(c, host, 16, t.Text).Grow(1).Basis(0).Ellipsis("…")
					if v.projectName != "" {
						text(c, v.projectName, 14, t.TextMuted).MaxWidthPercent(42).Padding(4, 9).Background(t.SurfaceHover).Radius(10)
					}
				})
				name := i18n.T("port_remote")
				note(c, name)
				var inputs form.Fields
				enter := inputs.Editor(c, &v.port, false).Keyboard(ui.KeyboardNumber).ReturnKey(ui.ReturnGo).Label(name).Placeholder(i18n.T("port_example")).FillWidth().FontSize(16).Radius(14).Border(0, t.Border).Background(t.SurfaceHover).Height(48).Disabled(v.busy).Submitted()
				btn := primary(c, i18n.T("port_forward")).Height(44).FillWidth().Radius(15).Disabled(v.busy || inputs.Composing || v.client == nil && v.sample == nil)
				if btn.Clicked() || enter && !inputs.Composing {
					v.forward()
				}
			})
			if len(v.mappings) > 0 {
				ui.Text(c, i18n.T("port_active_forwarding")).PaddingTop(6).TextColor(t.TextMuted).FontSize(14)
				sectionCard(c, func() {
					for i, m := range v.mappings {
						if i > 0 {
							divider(c)
						}
						v.mappingRow(c.Key(m.local), m)
					}
				})
			}
		})
	})
}

func (v *View) mappingRow(c *ui.Context, m mapping) {
	t := c.Theme()
	ui.Column(c).Padding(6, 16, 12, 16).Gap(6).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(4, 10).Radius(10).Background(t.Success.Alpha(.11)).Children(func() {
				ui.Box(c).Size(7, 7).Radius(4).Background(t.Success)
				text(c, i18n.T("port_forwarding"), 14, t.Success)
			})
			ui.Box(c).Grow(1)
			link(c, i18n.T("port_stop_forwarding"), t.Accent, v.busy, func() { v.stopMapping(m) })
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).PaddingBottom(14).Children(func() {
			for i, title := range []string{i18n.T("port_remote"), i18n.T("port_local")} {
				if i == 1 {
					glyph(c, arrowIcon, 19, t.Text)
				}
				ui.Column(c).Grow(1).Basis(0).Gap(10).Children(func() {
					port := m.remote
					align := ui.Start
					if i == 1 {
						port = m.local
						align = ui.End
					}
					text(c, title, 14, t.TextMuted).AlignSelf(align)
					text(c, strconv.Itoa(port), 16, t.Text).Font("monospace").AlignSelf(align)
				})
			}
		})
		ui.Box(c).Height(1).Background(t.Border)
		ui.Row(c).AlignItems(ui.Center).Gap(6).PaddingTop(8).Wrap().Children(func() {
			ui.Row(c).Height(44).MinWidth(164).AlignItems(ui.Center).Gap(5).Grow(1).Role(ui.RoleButton).Label(i18n.T("port_copy_address")).OnClick(func() { v.copyText(c, m.url()) }).Children(func() {
				text(c, fmt.Sprintf("127.0.0.1:%d", m.local), 15, t.Text).Font("monospace")
				glyph(c, copyIcon, 16, t.TextMuted)
			})
			title := i18n.T("port_open_browser")
			ui.Box(c).Height(44).PaddingX(12).Radius(14).Background(t.Accent.Alpha(.09)).Center().Role(ui.RoleButton).Label(title).OnClick(func() {
				if v.client == nil {
					c.Toast(i18n.T("port_connect_first"))
					return
				}
				c.OpenURLThen(m.url(), func(err error) {
					if err != nil && v.ctx.Err() == nil {
						v.issue = i18n.T("port_browser_unavailable")
					}
				})
			}).Children(func() { text(c, title, 15, t.Accent) })
		})
	})
}
