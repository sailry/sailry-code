//go:build mygo1

package contacts

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

// Only navigation and command state switch page sections. Field edits and
// changes to the roster do not replace the scroll view or its native editors.
type viewSignals = ui.Signal[viewState]

type viewState struct {
	body    bodyMode
	confirm bool
	notice  string
}

func (v *View) state() viewState {
	return viewState{body: v.mode(), confirm: v.confirm, notice: v.notice}
}

func (v *View) publish() {
	if v.signals != nil {
		v.signals.Set(v.state())
	}
}

var (
	centered   = s.Of(s.Align(s.Center), s.Justify(s.Center))
	fillBody   = s.Of(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0))
	flexWidth  = s.Of(s.Grow(1), s.Basis(0), s.MinWidth(0))
	singleLine = s.Of(s.SingleLine(true), s.Ellipsis("…"))
)

func action(title string, ink s.Color, fn func()) {
	ui.Row().Style(s.MinWidth(44), s.MinHeight(44), centered).KeepFocus().Role(ui.RoleButton).Label(title).OnClick(fn).Children(func() {
		ui.Text(title).Style(s.FontSize(15), s.TextColor(ink))
	})
}

// The shell may bind navigation depth before mounting the editor.
func (v *View) binding() *viewSignals {
	if v.signals == nil {
		v.signals = ui.NewSignal(v.state())
	}
	return v.signals
}

func (v *View) choosingModel() bool { return v.binding().Get().body == modelPicker }

func (v *View) Draw(c *ui.Context) {
	if v.scroll == nil {
		v.scroll = ui.NewScrollState()
	}
	state := v.binding().Get
	var inputs form.Fields
	t := &s.Palette
	ui.Row().Style(s.Width(s.Fill), s.Height(56), s.Shrink(0), s.PaddingX(16), s.Align(s.Center), s.Gap(6)).Children(func() {
		ui.Box().Style(s.Size(44), centered, s.Radius(22), s.Background(t.Surface)).Role(ui.RoleButton).Label(i18n.T("common_back")).OnClick(v.back).Children(func() {
			ui.Icon(backIcon).Style(s.Size(21), s.TextColor(t.Text))
		})
		ui.DynamicOn(v.choosingModel, func(bool) { viewport.PageTitle(c, v.title(), v.Recovering) })
		ui.Show(func() bool { p := state(); return p.body == editing && !p.confirm }, func() {
			action(i18n.T("common_save"), t.Accent, inputs.Guard(c, v.save))
		}, func() { ui.Box().Style(s.Width(44)) })
	})
	ui.Show(func() bool { p := state(); return p.notice != "" && !(p.body == editing && p.confirm) }, func() {
		ui.Text(func() string { return state().notice }).Style(s.Padding(8, 18), s.TextColor(t.Warning), s.FontSize(14))
	})
	ui.DynamicOn(func() bodyMode { return state().body }, func(mode bodyMode) {
		switch mode {
		case unavailable:
			if v.notice == "" {
				ui.Text(i18n.T("contact_unavailable")).Style(s.Padding(8, 18), s.FontSize(15), s.TextColor(t.TextMuted))
			}
		case working:
			ui.Text(v.status()).Style(s.FontSize(14), s.TextColor(t.TextMuted), s.Padding(8, 18))
		case pending:
			action(i18n.T("common_check_result"), t.Accent, inputs.Guard(c, v.save))
		case modelPicker:
			v.modelList(c)
		case editing:
			v.editor(c, &inputs)
		}
	})
}

func field(inputs *form.Fields, label, placeholder string, dst *string, multi bool) ui.Element {
	t := &s.Palette
	ui.Text(label).Style(s.FontSize(14), s.TextColor(t.TextMuted))
	value := ui.NewSignal(*dst)
	var el ui.Element
	if multi {
		el = inputs.TextArea(value).Placeholder(placeholder).Style(s.Height(94), s.PaddingY(12))
	} else {
		el = inputs.Input(value).Placeholder(placeholder).Style(s.Height(46))
	}
	return el.Label(placeholder).OnChange(func() { *dst = value.Peek() }).Style(s.Width(s.Fill), s.Radius(14), s.FontSize(16), s.PaddingX(13), s.TextColor(t.Text), s.BorderWidth(0), s.Background(t.SurfaceHover))
}

func (v *View) editor(c *ui.Context, inputs *form.Fields) {
	t := &s.Palette
	placeholder, remove := v.labels()
	viewport.Fade(c, ui.ScrollView().Key("editor"), v.scroll, 0).Style(fillBody).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12, 16, 16, 16), s.Gap(14)).Children(func() {
			if v.kind == "role" {
				v.portraits(c)
			}
			viewport.Card(c).Style(s.Padding(16), s.Gap(9)).Children(func() {
				field(inputs, i18n.T("common_name"), placeholder, &v.name, false).Label(i18n.T("contact_enter_name"))
				field(inputs, i18n.T("common_description"), i18n.T("contact_short_introduction"), &v.description, false)
				if v.kind == "role" {
					v.modelRow()
				}
				field(inputs, i18n.T("contact_instructions"), i18n.T("contact_role_and_responsibilities"), &v.instructions, true)
			})
			if v.kind == "team" {
				v.roster(c)
			}
			if v.revision > 0 {
				ui.Row().Style(s.Width(s.Fill), s.Height(48), centered, s.Radius(16), s.Background(t.Danger.Alpha(.09))).Role(ui.RoleButton).Label(i18n.T("contact_remove")).OnClick(v.askRemove).Children(func() {
					ui.Text(remove).Style(s.FontSize(16), s.TextColor(t.Danger))
				})
			}
		})
	})
	ui.Show(func() bool { return v.signals.Get().confirm }, func() { v.confirmRemove(c, remove) })
}

func (v *View) confirmRemove(c *ui.Context, title string) {
	t := &s.Palette
	dismiss := func() { v.Back() }
	fraction := func() float32 { return removalFraction(c.Size().Get().Height, c.SafeArea().Get().Bottom) }
	ui.DynamicOn(fraction, func(f float32) {
		viewport.Drawer(c, title, f, dismiss, func() {
			viewport.DrawerHeader(c, title, "", dismiss)
			viewport.Scroll(c).Style(fillBody).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Radius(18), s.Padding(16), s.Background(t.Surface), s.Gap(8)).Children(func() {
					ui.Text(v.removalMessage()).Style(s.FontSize(15), s.LineHeight(1.5), s.TextColor(t.TextMuted))
					if v.notice != "" {
						ui.Text(v.notice).Style(s.FontSize(14), s.TextColor(t.Warning))
					}
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Height(48), s.Shrink(0), s.Gap(10)).Children(func() {
				for i, name := range []string{i18n.T("common_cancel"), i18n.T("contact_confirm_removal")} {
					bg, ink, run := t.Surface, t.Text, dismiss
					if i == 1 {
						bg, ink, run = t.Danger.Alpha(.1), t.Danger, v.save
					}
					ui.Box().Style(flexWidth, s.Height(48), centered, s.Radius(16), s.Background(bg)).Role(ui.RoleButton).Label(name).OnClick(run).Children(func() {
						ui.Text(name).Style(s.FontSize(15), s.TextColor(ink))
					})
				}
			})
		})
	})
}
