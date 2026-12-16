package desktop

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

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
	mode       int
	frames     []service.TriageStackFrame
	json       string
	copyResult string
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
	tools := ui.Row(c.Key("tools")).FillWidth().AlignItems(ui.Center).Gap(8)
	v := ui.Local(tools, "view", func() stackView { return stackView{} })
	if v.copyResult != "" {
		outcome := kit.Done
		if v.copyResult == "tasks_feedback_stack_copy_failed" {
			outcome = kit.Failed
		}
		kit.Toast(c, outcome, i18n.T(c, v.copyResult))
		v.copyResult = ""
	}
	tools.Children(func() {
		kit.Segmented(c, "stack-mode", &v.mode, []string{i18n.T(c, "tasks_feedback_frames"), "JSON"}, kit.SegmentedProps{})
		ui.Spacer(c)
		kit.IconButton(c.Key("copy"), icons.Copy, i18n.T(c, "tasks_feedback_stack_copy"), 32, false).OnClick(func() {
			c.WriteClipboardThen(v.encoded(frames), func(err error) {
				v.copyResult = "tasks_feedback_stack_copied"
				if err != nil {
					v.copyResult = "tasks_feedback_stack_copy_failed"
				}
			})
		})
	})
	if v.mode == 1 {
		box := ui.Column(c.Key("json")).FillWidth().MinWidth(0).Height(320).PaddingY(6).Radius(p.Radius).Background(p.Secondary).Clip()
		kit.Code(c, box, v.encoded(frames), kit.CodeOptions{Language: editor.LanguageNamed("json"), Wrap: true, Fill: true})
		return
	}
	ui.Column(c.Key("frames")).FillWidth().MinWidth(0).Gap(2).Children(func() {
		n := 1
		for i, f := range frames {
			if f.Header != "" {
				ui.Text(c.Key(^i), f.Header).FillWidth().FontSize(kit.RowFont).TextColor(p.Foreground).PaddingY(6)
			}
			stackRow(c.Key(i), n, f)
			n += max(1, f.Folded)
		}
	})
}

func stackRow(c *ui.Context, number int, f service.TriageStackFrame) {
	p := theme.Of(c)
	row := ui.Row(c).FillWidth().MinWidth(0).Gap(10).Padding(6, 8).AlignItems(ui.Start).Radius(p.Radius)
	if f.InApp && f.Culprit {
		row.Background(p.Primary.Alpha(.06))
	}
	row.Children(func() {
		ui.Text(c, fmt.Sprintf("%02d", number)).FontSize(kit.RowFont).FontFeatures("tnum").MinWidth(22).Shrink(0).TextColor(p.SecondaryInk())
		guide := p.Separator()
		if f.InApp {
			guide = p.Primary
		}
		ui.Box(c).Width(2).AlignSelf(ui.Stretch).Radius(1).Background(guide).Shrink(0)
		if f.Folded > 0 {
			label := i18n.T(c, "tasks_feedback_skipped", "count", f.Folded)
			if f.Folded == 1 {
				label = i18n.T(c, "tasks_feedback_unnamed")
			}
			ui.Text(c, label).Grow(1).MinWidth(0).FontSize(kit.RowFont).TextColor(p.MutedForeground)
			return
		}
		name, module := stackSymbol(f.Function)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(3).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				label := ui.Text(c, name).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontSize(kit.RowFont).TextColor(p.Foreground)
				kit.Tooltip(c, label, f.Function)
				if f.InApp {
					kit.Tag(c, i18n.T(c, "tasks_feedback_in_app")).Shrink(0)
				}
			})
			location := f.Location
			if location == "" {
				location = module
			}
			if location != "" && location != f.Function {
				label := ui.Text(c, location).FillWidth().SingleLine().Ellipsis("…").FontSize(kit.RowFont).TextColor(p.MutedForeground)
				kit.Tooltip(c, label, location)
			}
			if f.ContextLine != "" {
				ui.Text(c, f.ContextLine).FillWidth().FontSize(kit.RowFont).TextColor(p.SecondaryInk()).MaxLines(2).Ellipsis("…")
			}
		})
	})
}
