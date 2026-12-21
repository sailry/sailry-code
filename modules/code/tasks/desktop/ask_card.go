package desktop

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type taskAskBlockSpec struct {
	Item     uint64   `json:"item"`
	Revision uint64   `json:"revision"`
	Title    string   `json:"title"`
	Question string   `json:"question"`
	Options  []string `json:"options"`
}

func parseTaskAskBlock(raw string) (taskAskBlockSpec, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 16*1024 || trimmed[0] != '{' {
		return taskAskBlockSpec{}, false
	}
	var spec taskAskBlockSpec
	if json.Unmarshal([]byte(trimmed), &spec) != nil {
		return taskAskBlockSpec{}, false
	}
	spec.Question = strings.TrimSpace(spec.Question)
	if spec.Item == 0 || spec.Question == "" {
		return taskAskBlockSpec{}, false
	}
	cleanOpts := make([]string, 0, min(len(spec.Options), 6))
	for _, opt := range spec.Options {
		if len(cleanOpts) >= 6 {
			break
		}
		if s := strings.TrimSpace(opt); s != "" {
			cleanOpts = append(cleanOpts, s)
		}
	}
	spec.Options = cleanOpts
	return spec, true
}

type taskAskSelectionState struct {
	selected               *ui.Signal[int]
	custom                 *ui.Signal[string]
	submitting, cancelling *ui.Signal[bool]
}

func newAskSelection() *taskAskSelectionState {
	return &taskAskSelectionState{ui.NewSignal(-1), ui.NewSignal(""), ui.NewSignal(false), ui.NewSignal(false)}
}

func renderAskOptionRow(c *ui.Context, key, label string, selected, disabled bool, onClick func()) {
	pal := theme.Of(c)
	row := ui.ButtonBase().Key(key).Label(label).Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(pal.Radius), style.Gap(10), style.Align(style.Center), style.Cursor(style.CursorPointer)).Disabled(disabled).AccessSelected(selected)
	if selected {
		row.Style(style.Background(pal.Primary.Alpha(0.08)), style.BorderWidth(1), style.BorderColor(pal.Primary))
	} else {
		row.Style(style.BorderWidth(1), style.BorderColor(pal.Border))
		row.Style(style.Hover(style.Background(pal.Hover)))
	}
	row.Children(func() {
		radio := ui.Box().Key("radio").Style(style.Width(16), style.Height(16), style.Radius(8), style.Shrink(0), style.Align(style.Center), style.Justify(style.Center))
		if selected {
			radio.Style(style.BorderWidth(1.5), style.BorderColor(pal.Primary)).Children(func() {
				ui.Box().Key("dot").Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(pal.Primary))
			})
		} else {
			radio.Style(style.BorderWidth(1.5), style.BorderColor(pal.MutedForeground.Alpha(0.5)))
		}
		ui.Text(label).Key("label").Style(style.FontSize(kit.RowFont), style.LineHeight(1.45), style.Grow(1), style.MinWidth(0), style.TextColor(pal.Foreground))
	}).OnClick(onClick)
}

func renderTaskAskOptions(c *ui.Context, st *taskAskSelectionState, bv *boardView, item service.Item, options []string, onAnswered func(string), footer bool) {
	otherIdx := len(options)

	var projection *boardProjection
	var binding uint64
	if bv != nil {
		projection = bv.observe(c)
		binding = bv.bindingID()
	}
	ui.Dynamic(func() {
		if projection != nil {
			projection.access.read()
		}
		submitting := st.submitting.Get()
		busy := submitting || st.cancelling.Get() || bv == nil || !bv.canWriteTasks()
		selected := st.selected.Get()

		if !footer {
			pal := theme.Of(c)
			otherLabel := i18n.T(c, "tasks_ask_other")
			otherPlaceholder := i18n.T(c, "tasks_ask_other_placeholder")
			ui.Column().Key("opts").Style(style.Width(style.Fill), style.Gap(6), style.Margin(4, 0, 0, 0)).Children(func() {
				for i, opt := range options {
					renderAskOptionRow(c, fmt.Sprintf("opt-%d", i), opt, selected == i, busy, func() { st.selected.Set(i) })
				}
				renderAskOptionRow(c, "opt-other", otherLabel, selected == otherIdx, busy, func() { st.selected.Set(otherIdx) })
				if selected == otherIdx {
					ui.TextAreaBase(st.custom).Placeholder(otherPlaceholder).Lines(2, 4).Label(otherPlaceholder).Style(style.Width(style.Fill), style.PlaceholderColor(pal.HeadingInk()), style.FontSize(kit.RowFont), style.Padding(8, 10), style.Radius(pal.Radius), style.BorderWidth(1), style.BorderColor(pal.Border)).Disabled(busy)
				}

			})
			return
		}

		confirmLabel := i18n.T(c, "tasks_ask_confirm")
		cancelLabel := i18n.T(c, "tasks_menu_cancel")
		answerFailed := i18n.T(c, "tasks_ask_answer_failed")
		finalAnswer := ""
		switch {
		case selected >= 0 && selected < len(options):
			finalAnswer = strings.TrimSpace(options[selected])
		case selected == otherIdx:
			finalAnswer = strings.TrimSpace(st.custom.Get())
		}

		taskActions(c).Children(func() {
			if !item.Finished() {
				kit.Secondary(c, cancelLabel).Key("cancel").Disabled(busy).OnClick(func() {
					if busy || binding != bv.bindingID() || !bv.canWriteTasks() {
						return
					}
					st.cancelling.Set(true)
					bv.cancelTask(c, item, func(err error) {
						st.cancelling.Set(false)
						if err != nil {
							kit.Toast(c, kit.Failed, err.Error())
						}
					})
				})
			}
			kit.PrimaryBusy(c, confirmLabel, busy || finalAnswer == "", submitting).Key("confirm").OnClick(func() {
				if busy || finalAnswer == "" || binding != bv.bindingID() || !bv.canWriteTasks() {
					return
				}
				answer := finalAnswer
				st.submitting.Set(true)
				bv.answerTaskQuestion(c, item, answer, func(err error) {
					st.submitting.Set(false)
					if err != nil {
						msg := strings.TrimSpace(err.Error())
						if msg == "" {
							msg = answerFailed
						}
						kit.Toast(c, kit.Failed, msg)
						return
					}
					if onAnswered != nil {
						onAnswered(answer)
					}
				})
			})
		})
	})
}

func renderTaskAskBlock(c *ui.Context, bv *boardView, router *taskLinkRouter, node protocol.NodeID, raw string) bool {
	spec, ok := parseTaskAskBlock(raw)
	if !ok {
		return false
	}
	type sentState struct {
		rev    uint64
		choice string
	}
	sent := ui.NewSignal(sentState{})
	var selection *taskAskSelectionState
	var selectedRevision uint64
	var projection *boardProjection
	var binding uint64
	if bv != nil {
		projection = bv.observe(c)
		binding = bv.bindingID()
	}
	// A board poll can update unrelated cards. Keep this question's editor
	// mounted unless the source item itself changes.
	current := ui.NewMemo(func() service.Item {
		if projection == nil {
			return service.Item{}
		}
		projection.data.read()
		projection.access.read()
		if binding != bv.bindingID() {
			return service.Item{}
		}
		item, _ := bv.item(spec.Item)
		// A question may arrive at the profile desk, its originating contact,
		// or the assigned executor. An unrelated node can reuse the same ID.
		profile := bv.getServices().Node
		if node != (protocol.NodeID{}) && node != profile && node != item.Node && node != item.ExecutionNode && (profile != (protocol.NodeID{}) || item.Node != (protocol.NodeID{})) {
			return service.Item{}
		}
		return item
	})
	ui.Dynamic(func() {
		pal := theme.Of(c)
		liveItem := current.Get()
		found := liveItem.ID != 0
		active := found && !liveItem.Finished() && strings.TrimSpace(liveItem.NeedsInput) != "" &&
			(spec.Revision == 0 || liveItem.Revision == spec.Revision || strings.TrimSpace(liveItem.NeedsInput) == spec.Question)

		card := ui.Column().Key(fmt.Sprintf("task-ask-%d-%d", spec.Item, spec.Revision)).
			Style(style.Width(style.Fill), style.Gap(8), style.Padding(12, 14), style.Radius(pal.RadiusLg), style.Background(pal.Foreground.Alpha(0.03)), style.BorderWidth(1), style.BorderColor(pal.Border))
		last := sent.Get()
		if spec.Revision == 0 && active && liveItem.Revision != last.rev {
			last = sentState{}
		}
		isActive := active && (last.choice == "")

		headLabel := i18n.T(c, "tasks_detail_needs_input")
		resolvedLabel := i18n.T(c, "tasks_ask_resolved")
		if found && liveItem.Status == service.Cancelled {
			resolvedLabel = i18n.T(c, "tasks_cancelled")
		} else if found && liveItem.Status == service.Done {
			resolvedLabel = i18n.T(c, "tasks_done")
		}
		if last.choice != "" {
			resolvedLabel = last.choice
		}

		title := strings.TrimSpace(spec.Title)
		if title == "" && found {
			title = strings.TrimSpace(liveItem.Title)
		}
		options := spec.Options
		if len(options) == 0 && found && liveItem.NeedsInputOptions.Len() > 0 {
			options = liveItem.NeedsInputOptions.Slice()
		}

		card.Children(func() {
			ui.Row().Key("head").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				if isActive {
					ui.Icon(icons.TriangleAlert).Style(style.FontSize(14), style.TextColor(pal.Warning), style.Shrink(0))
					ui.Text(headLabel).Key("status").Style(style.FontSize(kit.RowFont), style.TextColor(pal.Warning), style.SingleLine(true))
				} else if found && liveItem.Status == service.Cancelled {
					ui.Icon(icons.CircleX).Style(style.FontSize(14), style.TextColor(pal.MutedForeground), style.Shrink(0))
					ui.Text(resolvedLabel).Key("status").Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground), style.SingleLine(true), style.Ellipsis("…"))
				} else {
					ui.Icon(icons.Check).Style(style.FontSize(14), style.TextColor(pal.Success), style.Shrink(0))
					ui.Text(resolvedLabel).Key("status").Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground), style.SingleLine(true), style.Ellipsis("…"))
				}
				idLabel := fmt.Sprintf("#T-%d", spec.Item)
				openBtn := ui.ButtonBase().Key("open-task").Label(idLabel).Disabled(!found || router == nil).Style(style.Padding(2, 6), style.Radius(pal.Radius), style.Gap(6), style.Align(style.Center), style.Shrink(1), style.MinWidth(0), style.Cursor(style.CursorPointer)).
					OnClick(func() {
						if router != nil && found && binding == bv.bindingID() {
							router.openTask(spec.Item)
						}
					})
				openBtn.Style(style.Hover(style.Background(pal.Hover)))
				openBtn.Children(func() {
					ui.Text(idLabel).Key("id").Style(style.FontSize(kit.RowFont), style.Font("monospace"), style.TextColor(pal.HeadingInk()), style.SingleLine(true))
					if title != "" {
						ui.Text(title).Key("title").Style(style.FontSize(kit.RowFont), style.TextColor(pal.SecondaryInk()), style.SingleLine(true), style.Ellipsis("…"))
					}
				})
			})
			kit.Markdown(c, spec.Question, router.markdownProps(c, node)).Key("q").Style(style.Width(style.Fill))
			if isActive {
				if selection == nil || selectedRevision != liveItem.Revision {
					selection = newAskSelection()
					selectedRevision = liveItem.Revision
				}
				renderTaskAskOptions(c, selection, bv, liveItem, options, nil, false)
				renderTaskAskOptions(c, selection, bv, liveItem, options, func(choice string) {
					sent.Set(sentState{liveItem.Revision, choice})
				}, true)
			}
		})
	})
	return true
}
