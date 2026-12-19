//go:build mygo1

package resources

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (v *View) circleButton[D ui.BoolValue](c *ui.Context, icon *ui.SVG, title string, disabled D, tap func()) {
	t := &s.Palette
	ui.Box().Style(s.Size(44, 44), centered, s.Radius(22), s.Background(t.Surface)).KeepFocus().Role(ui.RoleButton).Label(title).Disabled(disabled).OnClick(v.event(tap)).Children(func() {
		ui.Icon(icon).Style(s.Size(21, 21), s.TextColor(t.Text))
	})
}
func (v *View) statusLine(c *ui.Context) {
	b := v.signals
	ui.Show(func() bool { return b.issue.Get() != "" }, func() { ui.Text(b.issue).Style(s.FontSize(14), s.TextColor(s.Palette.Danger)) })
	ui.Show(b.busy, func() { note(c, i18n.T("resource_working")) })
}

func (v *View) Draw(c *ui.Context) {
	b := v.mount(c)
	ui.Column().Style(s.Size(s.Fill), s.Padding(0, 16, 12, 16), s.Gap(10)).Children(func() {
		ui.Row().Style(s.Height(56), s.Shrink(0), s.Align(s.Center), s.Gap(8)).Children(func() {
			v.circleButton(c, backIcon, i18n.T("common_back"), false, func() {
				if !v.Back() {
					v.exit()
				}
			})
			ui.DynamicOn(b.heading.Get, func(headingKey) { v.heading(c) })
			if v.section == "git" {
				v.gitMore(c)
			} else if v.section == "files" {
				ui.Show(func() bool {
					return !b.unavailable.Get() && !b.matches.Get() && (v.client != nil && b.heading.Get().tree != "" || v.sample != nil)
				}, func() { v.circleButton(c, refreshIcon, i18n.T("common_refresh"), b.busy, v.reloadFiles) }, func() { ui.Box().Style(s.Width(44)) })
			} else {
				ui.Box().Style(s.Width(44))
			}
		})
		ui.Show(b.unavailable, func() { v.unavailableFiles(c) }, func() {
			ui.Show(func() bool { return !b.detail.Get() }, func() { v.statusLine(c) })
			switch v.section {
			case "files":
				v.drawFiles(c)
			case "git":
				v.drawGit(c)
			case "ports":
				v.drawPorts(c)
			}
		})
	})
	ui.DynamicOn(b.drawer.Get, func(key drawerKey) {
		if key == (drawerKey{}) {
			return
		}
		back, body := func() { v.Back() }, func() { v.drawDetail(c) }
		if key.pending == nil && v.markupFile() {
			document.Page(c, key.title, back, body)
			return
		}
		fraction := float32(.765)
		if key.pending != nil {
			fraction = .36
		} else if v.section == "git" && key.path == "" {
			fraction = v.gitFraction(c)
		}
		viewport.Drawer(c, key.title, fraction, back, body)
	})
	ui.Show(b.menu, func() { v.fileActions(c) })
	ui.DynamicOn(b.ask.Get, func(a *confirmation) {
		if a != nil {
			v.confirmationSheet(c, a)
		}
	})
}

func (v *View) fileActions(c *ui.Context) {
	h := c.Size().Peek().Height
	bottom := c.SafeArea().Peek().Bottom
	rows := float32(4)
	if v.client != nil {
		rows++
	}
	if !v.canEdit() {
		rows--
	}
	if !v.canTrash() {
		rows--
	}
	if !canShare && v.sample == nil {
		rows--
	}
	viewport.Drawer(c, v.detailTitle(), (100+rows*57+bottom)/max(h, 1), func() { v.Back() }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(44), s.Shrink(0), s.Align(s.Center), s.Gap(8)).Children(func() {
			text(c, v.detailTitle(), 17, s.Palette.Text).Style(s.Grow(1), s.Basis(0), s.Ellipsis("…"))
			viewport.DrawerClose(c, i18n.T("resource_close_menu"), false, func() { v.Back() })
		})
		v.documentMenu(c)
	})
}

func (v *View) drawDetail(c *ui.Context) {
	t := &s.Palette
	var inputs form.Fields
	ui.Row().Style(s.Width(s.Fill), s.Height(46), s.Shrink(0), s.Gap(8), s.Align(s.Center)).Children(func() {
		close := func() {
			ui.DynamicOn(v.signals.writing.Get, func(writing bool) { viewport.DrawerClose(c, i18n.T("common_close"), writing, func() { v.Back() }) })
		}
		if v.gitActionSheet() {
			text(c, v.detailTitle(), 17, t.Text).Style(s.Grow(1), s.Basis(0), s.Ellipsis("…"))
			close()
			return
		}
		close()
		if v.file != nil && v.pending == nil {
			ui.DynamicOn(v.signals.document.Get, func(documentKey) { v.documentTitle(c); v.documentAction(c, &inputs) })
			return
		}
		text(c, v.detailTitle(), 17, t.Text).Style(s.Grow(1), s.Basis(0), s.TextAlign(s.Center), s.Ellipsis("…"))
		switch {
		case v.pending != nil:
			ui.Box().Style(s.Width(44))
		case v.section == "git":
			v.gitDetailAction(c)
		default:
			ui.Box().Style(s.Width(44))
		}
	})
	if v.pending != nil {
		v.recoveryActions(c)
		return
	}
	v.statusLine(c)
	if v.file != nil {
		ui.DynamicOn(v.signals.document.Get, func(documentKey) { v.document(c, &inputs) })
	} else {
		v.gitDetail(c)
	}
}

func text(c *ui.Context, value string, size float32, color s.Color) ui.Element {
	return ui.Text(value).Style(s.FontSize(size), s.TextColor(color), s.MinWidth(0), s.SingleLine(true))
}
func note(c *ui.Context, value string) {
	ui.Text(value).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
}
func (v *View) rows(c *ui.Context, n int, draw func(int)) {
	viewport.Frame(c).Children(func() {
		if n == 0 {
			ui.Show(func() bool { return !v.signals.busy.Get() && v.signals.issue.Get() == "" }, func() {
				ui.Box().Style(s.Size(s.Fill), centered).Children(func() { note(c, i18n.T("resource_no_items")) })
			})
			return
		}
		v.list.mount(c, n, func(i int) {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				draw(i)
				if i < n-1 {
					divider(c)
				}
			})
		}).Style(s.Size(s.Fill))
	})
}
