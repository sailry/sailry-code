//go:build mygo1

package resources

import (
	"fmt"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (v *View) drawPorts(c *ui.Context) {
	t := &s.Palette
	viewport.Scroll(c).Style(s.Size(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(15), s.PaddingBottom(20)).Children(func() {
			viewport.Card(c).Style(s.Padding(16), s.Gap(11)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					tile(c, plugIcon, t.Success)
					host := v.computer
					if host == "" {
						host = i18n.T("common_computer")
					}
					text(c, host, 16, t.Text).Style(s.Grow(1), s.Basis(0), s.Ellipsis("…"))
					if v.projectName != "" {
						text(c, v.projectName, 14, t.TextMuted).Style(s.MaxWidth(s.Percent(42)), s.Padding(4, 9), s.Background(t.SurfaceHover), s.Radius(10))
					}
				})
				name := i18n.T("port_remote")
				note(c, name)
				var inputs form.Fields
				b := v.signals
				submit := inputs.Guard(c, v.event(v.forward))
				inputs.Input(b.port).Keyboard(ui.KeyboardNumber).ReturnKey(ui.ReturnGo).Placeholder(i18n.T("port_example")).OnSubmit(submit).OnChange(func() { v.port = b.port.Peek() }).Label(name).Style(s.Width(s.Fill), s.FontSize(16), s.Radius(14), s.BorderWidth(0), s.Background(t.SurfaceHover), s.Height(48)).Disabled(b.busy)
				primary(c, i18n.T("port_forward")).Style(s.Height(44), s.Width(s.Fill), s.Radius(15)).KeepFocus().Disabled(func() bool { return b.busy.Get() || inputs.IsComposing() || v.client == nil && v.sample == nil }).OnClick(submit)
			})
			ui.DynamicOn(v.signals.mappings.Get, func(n int) {
				if n == 0 {
					return
				}
				ui.Text(i18n.T("port_active_forwarding")).Style(s.PaddingTop(6), s.TextColor(t.TextMuted), s.FontSize(14))
				sectionCard(c, func() {
					for i, m := range v.mappings {
						if i > 0 {
							divider(c)
						}
						v.mappingRow(c, m)
					}
				})
			})
		})
	})
}

func (v *View) mappingRow(c *ui.Context, m mapping) {
	t := &s.Palette
	ui.Column().Style(s.Padding(6, 16, 12, 16), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Align(s.Center)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Padding(4, 10), s.Radius(10), s.Background(t.Success.Alpha(.11))).Children(func() {
				ui.Box().Style(s.Size(7, 7), s.Radius(4), s.Background(t.Success))
				text(c, i18n.T("port_forwarding"), 14, t.Success)
			})
			ui.Box().Style(s.Grow(1))
			v.link(c, i18n.T("port_stop_forwarding"), t.Accent, v.signals.busy, func() { v.stopMapping(m) })
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.PaddingBottom(14)).Children(func() {
			for i, title := range []string{i18n.T("port_remote"), i18n.T("port_local")} {
				if i == 1 {
					glyph(c, arrowIcon, 19, t.Text)
				}
				ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(10)).Children(func() {
					port := m.remote
					align := s.Start
					if i == 1 {
						port = m.local
						align = s.End
					}
					text(c, title, 14, t.TextMuted).Style(s.AlignSelf(align))
					text(c, strconv.Itoa(port), 16, t.Text).Style(s.Font("monospace"), s.AlignSelf(align))
				})
			}
		})
		ui.Box().Style(s.Height(1), s.Background(t.Border))
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.PaddingTop(8), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Height(44), s.MinWidth(164), s.Align(s.Center), s.Gap(5), s.Grow(1)).Role(ui.RoleButton).Label(i18n.T("port_copy_address")).OnClick(v.event(func() { v.copyText(c, m.url()) })).Children(func() {
				text(c, fmt.Sprintf("127.0.0.1:%d", m.local), 15, t.Text).Style(s.Font("monospace"))
				glyph(c, copyIcon, 16, t.TextMuted)
			})
			title := i18n.T("port_open_browser")
			ui.Box().Style(s.Height(44), s.PaddingX(12), s.Radius(14), s.Background(t.Accent.Alpha(.09)), centered).Role(ui.RoleButton).Label(title).OnClick(v.event(func() {
				if v.client == nil {
					c.Toast(i18n.T("port_connect_first"))
					return
				}
				c.OpenURLThen(m.url(), func(err error) {
					if err != nil && v.ctx.Err() == nil {
						v.issue = i18n.T("port_browser_unavailable")
						v.publish()
					}
				})
			})).Children(func() { text(c, title, 15, t.Accent) })
		})
	})
}
