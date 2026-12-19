//go:build mygo1

package resources

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (v *View) recoveryActions(c *ui.Context) {
	label := i18n.T("resource_check_result")
	message := i18n.T("resource_check_without_repeating")
	manual := v.pending.request == ""
	if manual {
		label = i18n.T("resource_verified_refresh")
		message = i18n.T("resource_may_have_run")
	}
	viewport.Scroll(c).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
		ui.Show(func() bool { return v.signals.busy.Get() || v.signals.issue.Get() != "" }, func() { v.statusLine(c) }, func() { note(c, message) })
	})
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Height(48), s.Shrink(0)).Children(func() {
		if manual && v.dirty() {
			ui.Button(i18n.T("resource_copy_draft")).Style(s.Grow(1), s.Basis(0), s.Height(s.Fill), s.Radius(16)).Disabled(v.signals.busy).OnClick(v.event(func() { v.copyText(c, v.draft) }))
		}
		primary(c, label).Style(s.Grow(1), s.Basis(0), s.Height(s.Fill), s.Radius(16)).Disabled(v.signals.busy).OnClick(v.event(v.check))
	})
}
