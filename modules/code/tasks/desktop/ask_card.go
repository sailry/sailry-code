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

func renderTaskAskBlock(c *ui.Context, bv *boardView, router *taskLinkRouter, _ protocol.NodeID, raw string) bool {
	spec, ok := parseTaskAskBlock(raw)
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
		(spec.Revision == 0 || liveItem.Revision == spec.Revision)

	card := ui.Column(c.Key(fmt.Sprintf("task-ask-%d-%d", spec.Item, spec.Revision))).
		FillWidth().Gap(8).Padding(12, 14).Radius(pal.RadiusLg)
	sentChoice := ui.Local(card, "sent", func() string { return "" })
	isActive := active && (sentChoice == nil || *sentChoice == "")

	if isActive {
		card.Background(pal.Warning.Alpha(0.06)).Border(1, pal.Warning.Alpha(0.35))
	} else {
		card.Background(pal.Foreground.Alpha(0.03)).Border(1, pal.Border)
	}

	headLabel := i18n.T(c, "tasks_detail_needs_input")
	resolvedLabel := i18n.T(c, "tasks_ask_resolved")
	if found && liveItem.Status == service.Cancelled {
		resolvedLabel = i18n.T(c, "tasks_cancelled")
	} else if found && liveItem.Status == service.Done {
		resolvedLabel = i18n.T(c, "tasks_done")
	}
	if sentChoice != nil && *sentChoice != "" {
		resolvedLabel = *sentChoice
	}
	replyPrompt := i18n.T(c, "tasks_prompt_reply", "id", spec.Item)
	otherLabel := i18n.T(c, "tasks_ask_other")
	cancelLabel := i18n.T(c, "tasks_menu_cancel")
	unavailableMsg := i18n.T(c, "tasks_prompt_unavailable")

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
				ui.Icon(c, icons.TriangleAlert).FontSize(13).TextColor(pal.Warning).Shrink(0)
				ui.Text(c.Key("status"), headLabel).FontSize(kit.CaptionFont).TextColor(pal.Warning).SingleLine()
			} else {
				ui.Icon(c, icons.Check).FontSize(13).TextColor(pal.Success).Shrink(0)
				ui.Text(c.Key("status"), resolvedLabel).FontSize(kit.CaptionFont).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…")
			}
			idLabel := fmt.Sprintf("#T-%d", spec.Item)
			openBtn := ui.ButtonBase(c.Key("open-task")).Label(idLabel).Padding(2, 6).Radius(pal.Radius).
				Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer).
				OnClick(func() {
					if router != nil {
						router.openTask(spec.Item)
					}
				})
			if openBtn.Hovered() {
				openBtn.Background(pal.Hover)
			}
			openBtn.Children(func() {
				ui.Text(c.Key("id"), idLabel).FontSize(kit.CaptionFont).Font("monospace").TextColor(pal.HeadingInk()).SingleLine()
				if title != "" {
					ui.Text(c.Key("title"), title).FontSize(kit.CaptionFont).TextColor(pal.SecondaryInk()).SingleLine().Ellipsis("…")
				}
			})
		})
		kit.Markdown(c.Key("q"), spec.Question, kit.MarkdownProps{Variant: kit.MarkdownChat}).FillWidth()
		if isActive {
			ui.Row(c.Key("opts")).FillWidth().Wrap().Gap(8).Margin(2, 0, 0, 0).Children(func() {
				for i, opt := range options {
					optLabel := opt
					optPrompt := i18n.T(c, "tasks_prompt_reply_option", "id", spec.Item, "option", optLabel)
					send := func() {
						if bv == nil || !bv.sendTaskPrompt(liveItem, optPrompt) {
							kit.Toast(c, kit.Failed, unavailableMsg)
							return
						}
						if sentChoice != nil {
							*sentChoice = optLabel
						}
					}
					if i == 0 {
						kit.Primary(c.Key(fmt.Sprintf("opt-%d", i)), optLabel, false).Children(func() {
							ui.Text(c, optLabel).FontSize(kit.RowFont).SingleLine()
						}).OnClick(send)
					} else {
						kit.Secondary(c.Key(fmt.Sprintf("opt-%d", i)), optLabel).OnClick(send)
					}
				}
				kit.Secondary(c.Key("other"), otherLabel).OnClick(func() {
					if bv == nil || !bv.fillTaskPrompt(liveItem, replyPrompt) {
						kit.Toast(c, kit.Failed, unavailableMsg)
					}
				})
				kit.Secondary(c.Key("cancel"), cancelLabel).OnClick(func() {
					if bv == nil {
						return
					}
					bv.cancelTask(liveItem, func(err error) {
						if err != nil {
							bv.postFailedToast(err.Error())
						}
					})
				})
			})
		}
	})
	return true
}
