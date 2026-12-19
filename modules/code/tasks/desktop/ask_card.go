//go:build !mygo1

package desktop

import (
	"encoding/json"
	"fmt"
	"strings"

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

type cachedTaskAskParse struct {
	raw  string
	spec taskAskBlockSpec
	ok   bool
}

type taskAskSelectionState struct {
	itemRev    uint64
	selected   int
	custom     string
	submitting bool
	cancelling bool
}

func renderAskOptionRow(c *ui.Context, key, label string, selected, disabled bool, onClick func()) {
	pal := theme.Of(c)
	row := ui.ButtonBase(c.Key(key)).Label(label).FillWidth().Padding(10, 12).Radius(pal.Radius).
		Gap(10).AlignItems(ui.Center).Cursor(ui.CursorPointer).Disabled(disabled).AccessSelected(selected)
	if selected {
		row.Background(pal.Primary.Alpha(0.08)).Border(1, pal.Primary)
	} else {
		row.Border(1, pal.Border)
		if row.Hovered() && !disabled {
			row.Background(pal.Hover)
		}
	}
	row.Children(func() {
		radio := ui.Box(c.Key("radio")).Size(16, 16).Radius(8).Shrink(0).Center()
		if selected {
			radio.Border(1.5, pal.Primary).Children(func() {
				ui.Box(c.Key("dot")).Size(8, 8).Radius(4).Background(pal.Primary)
			})
		} else {
			radio.Border(1.5, pal.MutedForeground.Alpha(0.5))
		}
		ui.Text(c.Key("label"), label).FontSize(kit.RowFont).LineHeight(1.45).Grow(1).MinWidth(0).TextColor(pal.Foreground)
	}).OnClick(onClick)
}

func renderTaskAskOptions(c *ui.Context, scope ui.Element, bv *boardView, item service.Item, options []string, onAnswered func(string), footer bool) {
	pal := theme.Of(c)
	st := ui.Local(scope, "ask-state", func() taskAskSelectionState {
		return taskAskSelectionState{itemRev: item.Revision, selected: -1}
	})
	if st != nil && st.itemRev != item.Revision {
		st.itemRev = item.Revision
		st.selected = -1
		st.custom = ""
		st.submitting = false
		st.cancelling = false
	}

	otherIdx := len(options)
	otherLabel := i18n.T(c, "tasks_ask_other")
	otherPlaceholder := i18n.T(c, "tasks_ask_other_placeholder")
	confirmLabel := i18n.T(c, "tasks_ask_confirm")
	cancelLabel := i18n.T(c, "tasks_menu_cancel")
	answerFailed := i18n.T(c, "tasks_ask_answer_failed")

	busy := st != nil && (st.submitting || st.cancelling)
	selected := -1
	if st != nil {
		selected = st.selected
	}

	if !footer {
		ui.Column(c.Key("opts")).FillWidth().Gap(6).Margin(4, 0, 0, 0).Children(func() {
			for i, opt := range options {
				idx := i
				optLabel := opt
				renderAskOptionRow(c, fmt.Sprintf("opt-%d", i), optLabel, selected == idx, busy, func() {
					if st != nil {
						st.selected = idx
					}
				})
			}
			renderAskOptionRow(c, "opt-other", otherLabel, selected == otherIdx, busy, func() {
				if st != nil {
					st.selected = otherIdx
				}
			})
			if st != nil && st.selected == otherIdx {
				ui.TextAreaBase(c.Key("other-input"), &st.custom).
					FillWidth().Label(otherPlaceholder).Placeholder(otherPlaceholder).PlaceholderColor(pal.HeadingInk()).
					Lines(2, 4).FontSize(kit.RowFont).Padding(8, 10).Radius(pal.Radius).Border(1, pal.Border).
					Disabled(busy)
			}
		})
		return
	}

	finalAnswer := ""
	if st != nil {
		switch {
		case st.selected >= 0 && st.selected < len(options):
			finalAnswer = strings.TrimSpace(options[st.selected])
		case st.selected == otherIdx:
			finalAnswer = strings.TrimSpace(st.custom)
		}
	}
	canConfirm := !busy && finalAnswer != "" && bv != nil

	taskActions(c).Children(func() {
		reqRev := item.Revision
		if !item.Finished() {
			kit.Secondary(c.Key("cancel"), cancelLabel).Disabled(busy || bv == nil).OnClick(func() {
				if bv == nil || st == nil {
					return
				}
				st.cancelling = true
				bv.cancelTask(item, func(err error) {
					if st.itemRev == reqRev {
						st.cancelling = false
					}
					if err != nil {
						bv.postFailedToast(err.Error())
					}
				})
			})
		}
		submitting := st != nil && st.submitting
		kit.PrimaryBusy(c.Key("confirm"), confirmLabel, !canConfirm, submitting).OnClick(func() {
			if bv == nil || st == nil || finalAnswer == "" {
				return
			}
			answer := finalAnswer
			st.submitting = true
			bv.answerTaskQuestion(item, answer, func(err error) {
				if st.itemRev == reqRev {
					st.submitting = false
				}
				if err != nil {
					msg := strings.TrimSpace(err.Error())
					if msg == "" {
						msg = answerFailed
					}
					bv.postFailedToast(msg)
					return
				}
				if onAnswered != nil {
					onAnswered(answer)
				}
			})
		})
	})
}

func renderTaskAskBlock(c *ui.Context, bv *boardView, router *taskLinkRouter, node protocol.NodeID, raw string) bool {
	slot := ui.Column(c.Key("task-ask-wrap")).FillWidth()
	cache := ui.Local(slot, "parsed", func() cachedTaskAskParse { return cachedTaskAskParse{} })
	var spec taskAskBlockSpec
	var ok bool
	if cache != nil && cache.raw == raw {
		spec, ok = cache.spec, cache.ok
	} else {
		spec, ok = parseTaskAskBlock(raw)
		if cache != nil {
			*cache = cachedTaskAskParse{raw: raw, spec: spec, ok: ok}
		}
	}
	if !ok {
		return false
	}
	pal := theme.Of(c)

	var liveItem service.Item
	var found bool
	if bv != nil {
		liveItem, found = bv.item(spec.Item)
	}
	active := found && !liveItem.Finished() && strings.TrimSpace(liveItem.NeedsInput) != "" &&
		(spec.Revision == 0 || liveItem.Revision == spec.Revision || strings.TrimSpace(liveItem.NeedsInput) == spec.Question)

	card := ui.Column(c.Key(fmt.Sprintf("task-ask-%d-%d", spec.Item, spec.Revision))).
		FillWidth().Gap(8).Padding(12, 14).Radius(pal.RadiusLg).
		Background(pal.Foreground.Alpha(0.03)).Border(1, pal.Border)
	type sentState struct {
		rev    uint64
		choice string
	}
	sent := ui.Local(card, "sent", func() sentState { return sentState{} })
	if sent != nil && spec.Revision == 0 && active && liveItem.Revision != sent.rev && sent.choice != "" {
		sent.choice = ""
	}
	isActive := active && (sent == nil || sent.choice == "")

	headLabel := i18n.T(c, "tasks_detail_needs_input")
	resolvedLabel := i18n.T(c, "tasks_ask_resolved")
	if found && liveItem.Status == service.Cancelled {
		resolvedLabel = i18n.T(c, "tasks_cancelled")
	} else if found && liveItem.Status == service.Done {
		resolvedLabel = i18n.T(c, "tasks_done")
	}
	if sent != nil && sent.choice != "" {
		resolvedLabel = sent.choice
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
		ui.Row(c.Key("head")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			if isActive {
				ui.Icon(c, icons.TriangleAlert).FontSize(14).TextColor(pal.Warning).Shrink(0)
				ui.Text(c.Key("status"), headLabel).FontSize(kit.RowFont).TextColor(pal.Warning).SingleLine()
			} else if found && liveItem.Status == service.Cancelled {
				ui.Icon(c, icons.CircleX).FontSize(14).TextColor(pal.MutedForeground).Shrink(0)
				ui.Text(c.Key("status"), resolvedLabel).FontSize(kit.RowFont).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…")
			} else {
				ui.Icon(c, icons.Check).FontSize(14).TextColor(pal.Success).Shrink(0)
				ui.Text(c.Key("status"), resolvedLabel).FontSize(kit.RowFont).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…")
			}
			idLabel := fmt.Sprintf("#T-%d", spec.Item)
			openBtn := ui.ButtonBase(c.Key("open-task")).Label(idLabel).Padding(2, 6).Radius(pal.Radius).
				Gap(6).AlignItems(ui.Center).Shrink(1).MinWidth(0).Cursor(ui.CursorPointer).
				OnClick(func() {
					if router != nil {
						router.openTask(spec.Item)
					}
				})
			if openBtn.Hovered() {
				openBtn.Background(pal.Hover)
			}
			openBtn.Children(func() {
				ui.Text(c.Key("id"), idLabel).FontSize(kit.RowFont).Font("monospace").TextColor(pal.HeadingInk()).SingleLine()
				if title != "" {
					ui.Text(c.Key("title"), title).FontSize(kit.RowFont).TextColor(pal.SecondaryInk()).SingleLine().Ellipsis("…")
				}
			})
		})
		kit.Markdown(c.Key("q"), spec.Question, router.markdownProps(c, node)).FillWidth()
		if isActive {
			renderTaskAskOptions(c, card, bv, liveItem, options, nil, false)
			renderTaskAskOptions(c, card, bv, liveItem, options, func(choice string) {
				if sent != nil {
					sent.rev = liveItem.Revision
					sent.choice = choice
				}
			}, true)
		}
	})
	return true
}
