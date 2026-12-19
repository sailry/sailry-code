//go:build mygo1

package desktop

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func stackFrameCount(frames []service.TriageStackFrame) int {
	total := 0
	for _, f := range frames {
		total += max(1, f.Folded)
	}
	return total
}

// Keep the receiver and method together. A Rust generic may itself contain paths.
func stackSymbol(fn string) (name, module string) {
	base, _, _ := strings.Cut(fn, "<")
	base = strings.TrimSuffix(base, "::")
	if last := strings.LastIndex(base, "::"); last > 0 {
		if i := strings.LastIndex(base[:last], "::"); i > 0 {
			return fn[i+2:], fn[:i]
		}
	}
	if i := strings.LastIndex(base, "/"); i > 0 && i+1 < len(base) {
		return fn[i+1:], fn[:i]
	}
	return fn, ""
}

type stackView struct {
	frames []service.TriageStackFrame
	json   string
}

// Never reuse a previous selection's JSON after a live detail refresh.
func (v *stackView) encoded(frames []service.TriageStackFrame) string {
	if !slices.Equal(v.frames, frames) {
		var buf strings.Builder
		e := json.NewEncoder(&buf)
		e.SetEscapeHTML(false)
		e.SetIndent("", "  ")
		// Stack fields are only strings, integers and booleans.
		if err := e.Encode(frames); err != nil {
			return ""
		}
		v.json = strings.TrimSuffix(buf.String(), "\n")
		v.frames = slices.Clone(frames)
	}
	return v.json
}

func feedbackStack(c *ui.Context, frames []service.TriageStackFrame) {
	p := theme.Of(c)
	tools := ui.Row().Key("tools").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8))
	v := &stackView{}
	mode := ui.NewSignal(0)
	tools.Children(func() {
		kit.Segmented(c, "stack-mode", mode, []string{i18n.T(c, "tasks_feedback_frames"), "JSON"}, kit.SegmentedProps{})
		ui.Spacer()
		kit.IconButton(c, icons.Copy, i18n.T(c, "tasks_feedback_stack_copy"), 32, false).Key("copy").OnClick(func() {
			c.WriteClipboardThen(v.encoded(frames), func(err error) {
				if err != nil {
					kit.Toast(c, kit.Failed, i18n.T(c, "tasks_feedback_stack_copy_failed"))
				} else {
					kit.Toast(c, kit.Done, i18n.T(c, "tasks_feedback_stack_copied"))
				}
			})
		})
	})
	ui.Dynamic(func() {
		if mode.Get() == 1 {
			box := ui.Column().Key("json").Style(style.Width(style.Fill), style.MinWidth(0), style.Height(320), style.PaddingY(6), style.Radius(p.Radius), style.Background(p.Secondary), style.Overflow(style.Clip))
			kit.Code(c, box, v.encoded(frames), kit.CodeOptions{Language: editor.LanguageNamed("json"), Wrap: true, Fill: true})
			return
		}
		ui.Column().Key("frames").Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(2)).Children(func() {
			n := 1
			for i, f := range frames {
				if f.Header != "" {
					ui.Text(f.Header).Key(^i).Style(style.Width(style.Fill), style.FontSize(kit.RowFont), style.TextColor(p.Foreground), style.PaddingY(6))
				}
				stackRow(c, n, f)
				n += max(1, f.Folded)
			}
		})
	})
}

func stackRow(c *ui.Context, number int, f service.TriageStackFrame) {
	p := theme.Of(c)
	row := ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Padding(6, 5), style.Align(style.Start), style.Radius(6))
	if f.InApp {
		row.Style(style.Background(p.Primary.Alpha(.1)))
	}
	row.Children(func() {
		ui.Text(fmt.Sprintf("%02d", number)).Style(style.FontSize(kit.RowFont), style.FontFeatures("tnum"), style.MinWidth(25), style.Shrink(0), style.TextColor(p.SecondaryInk()))
		guide, ink := p.Separator(), p.Foreground
		if f.InApp {
			guide, ink = p.Primary, p.Primary
		}
		ui.Box().Style(style.Width(2), style.AlignSelf(style.Stretch), style.Radius(1), style.Background(guide), style.Shrink(0))
		if f.Folded > 0 {
			label := i18n.T(c, "tasks_feedback_skipped", "count", f.Folded)
			if f.Folded == 1 {
				label = i18n.T(c, "tasks_feedback_unnamed")
			}
			ui.Text(label).Style(style.Grow(1), style.MinWidth(0), style.FontSize(kit.RowFont), style.TextColor(p.MutedForeground))
			return
		}
		name, module := stackSymbol(f.Function)
		ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.PaddingStart(1)).Children(func() {
			label := ui.Text(name).Style(style.Width(style.Fill), style.Font("monospace"), style.FontSize(kit.RowFont), style.LineHeight(1.55), style.TextColor(ink))
			kit.Tooltip(c, label, f.Function)
			location := f.Location
			if location == "" {
				location = module
			}
			if location != "" && location != f.Function {
				label := ui.Text(location).Style(style.Width(style.Fill), style.Font("monospace"), style.FontSize(kit.RowFont), style.LineHeight(1.55), style.TextColor(p.Description()))
				kit.Tooltip(c, label, location)
			}
			if f.ContextLine != "" {
				ui.Text(f.ContextLine).Style(style.Width(style.Fill), style.FontSize(kit.RowFont), style.TextColor(p.SecondaryInk()), style.MaxLines(2), style.Ellipsis("…"))
			}
		})
	})
}
