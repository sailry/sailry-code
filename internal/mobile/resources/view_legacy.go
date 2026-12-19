//go:build !mygo1

package resources

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func circleButton(c *ui.Context, icon *ui.SVG, title string, disabled bool, tap func()) {
	t := c.Theme()
	ui.Box(c).Size(44, 44).Center().Radius(22).Background(t.Surface).KeepFocus().Role(ui.RoleButton).Label(title).Disabled(disabled).OnClick(tap).Children(func() {
		ui.Icon(c, icon).Size(21, 21).TextColor(t.Text)
	})
}
func (v *View) statusLine(c *ui.Context) {
	if v.issue != "" {
		ui.Text(c, v.issue).FontSize(14).TextColor(c.Theme().Danger)
	}
	if v.busy {
		note(c, i18n.T("resource_working"))
	}
}

func (v *View) Draw(c *ui.Context) {
	if v.toast != "" {
		c.Toast(v.toast)
		v.toast = ""
	}
	unavailable := v.section == "files" && v.listing == nil && v.matches == nil && v.issue != "" && !v.detailOpen()
	ui.Column(c).Fill().Padding(0, 16, 12, 16).Gap(10).Children(func() {
		ui.Row(c).Height(56).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
			circleButton(c, backIcon, i18n.T("common_back"), false, func() {
				if !v.Back() {
					v.exit()
				}
			})
			v.heading(c)
			switch {
			case v.section == "git":
				v.gitMore(c)
			case v.section == "files" && !unavailable && v.matches == nil && (v.client != nil && v.tree != "" || v.sample != nil):
				circleButton(c, refreshIcon, i18n.T("common_refresh"), v.busy, v.reloadFiles)
			default:
				ui.Box(c).Width(44)
			}
		})
		if unavailable {
			v.unavailableFiles(c)
			return
		}
		if !v.detailOpen() {
			v.statusLine(c)
		}
		switch v.section {
		case "files":
			v.drawFiles(c)
		case "git":
			v.drawGit(c)
		case "ports":
			v.drawPorts(c)
		}
	})
	// File edits and diffs stay mounted beneath their confirmation. Cancelling
	// must preserve the document, selection and the current scroll position.
	if v.detailOpen() && (v.ask == nil || v.pending == nil && (v.file != nil || v.diff != nil)) {
		fraction := float32(.765)
		if v.pending != nil {
			fraction = .36
		} else if v.section == "git" && v.file == nil {
			fraction = v.gitFraction(c)
		}
		back, body := func() { v.Back() }, func() { v.drawDetail(c) }
		if v.pending == nil && v.markupFile() {
			document.Page(c.Key(v.path), v.detailTitle(), back, body)
		} else {
			viewport.Drawer(c, v.detailTitle(), fraction, back, body)
		}
		if v.menu == "file" && v.ask == nil && v.pending == nil && v.file != nil {
			_, h := c.Size()
			_, _, bottom, _ := c.SafeArea()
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
			viewport.Drawer(c.Key("file-actions"), v.detailTitle(), (100+rows*57+bottom)/max(h, 1), func() { v.Back() }, func() {
				ui.Row(c).FillWidth().Height(44).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
					text(c, v.detailTitle(), 17, c.Theme().Text).Grow(1).Basis(0).Ellipsis("…")
					viewport.DrawerClose(c, i18n.T("resource_close_menu"), false, func() { v.Back() })
				})
				v.documentMenu(c)
			})
		}
	}
	if a := v.ask; a != nil {
		v.confirmationSheet(c, a)
	}
}

func (v *View) drawDetail(c *ui.Context) {
	t := c.Theme()
	var inputs form.Fields
	ui.Row(c).FillWidth().Height(46).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
		close := func() {
			viewport.DrawerClose(c, i18n.T("common_close"), v.writing, func() { v.Back() })
		}
		if v.gitActionSheet() {
			text(c, v.detailTitle(), 17, t.Text).Grow(1).Basis(0).Ellipsis("…")
			close()
			return
		}
		close()
		if v.file != nil && v.pending == nil {
			v.documentTitle(c)
			v.documentAction(c, &inputs)
			return
		}
		text(c, v.detailTitle(), 17, t.Text).Grow(1).Basis(0).TextAlign(ui.Center).Ellipsis("…")
		switch {
		case v.pending != nil:
			ui.Box(c).Width(44)
		case v.section == "git":
			v.gitDetailAction(c)
		default:
			ui.Box(c).Width(44)
		}
	})
	if v.pending != nil {
		v.recoveryActions(c)
		return
	}
	v.statusLine(c)
	if v.file != nil {
		v.document(c, &inputs)
	} else {
		v.gitDetail(c)
	}
}

func text(c *ui.Context, s string, size float32, color ui.Color) ui.Element {
	return ui.Text(c, s).FontSize(size).TextColor(color).MinWidth(0).SingleLine()
}
func note(c *ui.Context, s string) { ui.Text(c, s).FontSize(14).TextColor(c.Theme().TextMuted) }
func row(c *ui.Context, title, subtitle, tag string, tap func()) {
	t := c.Theme()
	e := ui.Row(c).Height(60).FillWidth().PaddingX(14).Gap(8).Background(t.Surface).AlignItems(ui.Center)
	if tap != nil {
		e.Role(ui.RoleButton).Label(title).OnClick(tap)
	}
	e.Children(func() {
		ui.Column(c).Grow(1).Basis(0).Gap(3).Children(func() {
			text(c, title, 16, t.Text)
			if subtitle != "" {
				text(c, subtitle, 14, t.TextMuted)
			}
		})
		if tag != "" {
			text(c, tag, 14, t.Accent)
		}
		if tap != nil {
			text(c, "›", 19, t.TextMuted)
		}
	})
}
func (v *View) rows(c *ui.Context, n int, draw func(int)) {
	viewport.Frame(c).Children(func() {
		if n == 0 {
			if !v.busy && v.issue == "" {
				ui.Box(c).Fill().Center().Children(func() { note(c, i18n.T("resource_no_items")) })
			}
			return
		}
		viewport.List(c, &v.list, n, func(i int) {
			ui.Column(c).FillWidth().Children(func() {
				draw(i)
				if i < n-1 {
					divider(c)
				}
			})
		}).Fill()
	})
}
