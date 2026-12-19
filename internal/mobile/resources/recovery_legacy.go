//go:build !mygo1

package resources

import (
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
	viewport.Scroll(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
		if v.busy || v.issue != "" {
			v.statusLine(c)
		} else {
			note(c, message)
		}
	})
	ui.Row(c).FillWidth().Gap(10).Height(48).Shrink(0).Children(func() {
		if manual && v.dirty() {
			ui.Button(c, i18n.T("resource_copy_draft")).Grow(1).Basis(0).FillHeight().Radius(16).Disabled(v.busy).OnClick(func() { v.copyText(c, v.draft) })
		}
		primary(c, label).Grow(1).Basis(0).FillHeight().Radius(16).Disabled(v.busy).OnClick(v.check)
	})
}
