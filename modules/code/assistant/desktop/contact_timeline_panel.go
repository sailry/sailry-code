package desktop

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	contactTimelinePanelKind                          = "assistant-timeline"
	contactTimelinePanelResourceKind native.PanelKind = "assistant-timeline"
)

func contactTimelinePanelResource(router *assistantLinkRouter) native.PanelResource {
	return native.PanelResource{
		Kind:  contactTimelinePanelResourceKind,
		Label: "assistant_timeline_title",
		Icon:  recordsNavIcon,
		Order: 25,
		Available: func(state *native.PanelState) bool {
			return strings.HasPrefix(state.Scope, "page/"+string(PageID)+"#chat/")
		},
		Open: func(state *native.PanelState) {
			state.Show(native.PanelTab{Kind: contactTimelinePanelResourceKind})
		},
		Render: func(c *ui.Context, _ *native.PanelState, _ native.PanelTab) {
			wb := router.activeWorkbench()
			if wb == nil {
				inspectorEmpty(c, i18n.T(c, "assistant_timeline_empty"))
				return
			}
			wb.renderContactTimelinePanel(c, wb.selected)
		},
	}
}

func registerContactTimelinePanelResource(assembly *native.Assembly, router *assistantLinkRouter) {
	assembly.RegisterPanelResource(contactTimelinePanelResource(router))
}

// openContactTimelinePanel opens (or focuses) a right-panel tab displaying a
// Bot or Group's tasks as a chronological timeline with status filtering,
// keeping the current chat open on the left. Falls back to the full Records
// page when no panel is available.
func (p *workbench) openContactTimelinePanel(c *ui.Context, contactKey string, initialStatus recordStatusFilter) bool {
	key := cmp.Or(service.NormalizeContactKey(contactKey), strings.TrimSpace(contactKey))
	if key == "" {
		return false
	}
	if p.services.OpenPanelTab == nil {
		p.showRecordsFiltered(key, initialStatus)
		return true
	}
	if p.timelineStatusFilter == nil {
		p.timelineStatusFilter = make(map[string]recordStatusFilter)
	}
	p.timelineStatusFilter[key] = initialStatus

	name := p.recordContactDisplayName(c, key)
	if r, ok := p.data.recipient(key); ok {
		name = r.displayName(c)
	}
	title := i18n.T(c, "assistant_timeline_title")
	if strings.TrimSpace(name) != "" {
		title = i18n.T(c, "assistant_timeline_tab_title", "name", name)
	}
	tabKey := "timeline/" + key
	spec := view.PanelTabSpec{
		Kind:  contactTimelinePanelKind,
		Key:   tabKey,
		Title: title,
		Icon:  recordsNavIcon,
		Render: func(c *ui.Context) {
			p.renderContactTimelinePanel(c, key)
		},
		OnClose: func() {
			if p.openTimelineTabs != nil {
				delete(p.openTimelineTabs, tabKey)
			}
			if p.timelineStatusFilter != nil {
				delete(p.timelineStatusFilter, key)
			}
		},
	}
	ok := p.services.OpenPanelTab(spec)
	if ok {
		if p.openTimelineTabs == nil {
			p.openTimelineTabs = make(map[string]bool)
		}
		p.openTimelineTabs[tabKey] = true
		p.invalidate()
	}
	return ok
}

func (p *workbench) closeTimelineTabs() {
	tabs := p.openTimelineTabs
	p.openTimelineTabs = nil
	p.timelineStatusFilter = nil
	for key := range tabs {
		if p.services.ClosePanelTab != nil {
			p.services.ClosePanelTab(contactTimelinePanelKind, key)
		}
	}
}

func (p *workbench) contactTimelineItems(contactKey string, filter recordStatusFilter) []service.Item {
	leadByProj := make(map[protocol.ProjectID]string, len(p.charters))
	for _, ch := range p.charters {
		if strings.TrimSpace(ch.Lead) != "" {
			leadByProj[ch.Project] = ch.Lead
		}
	}
	targetKey := cmp.Or(service.NormalizeContactKey(contactKey), strings.TrimSpace(contactKey))
	var out []service.Item
	for _, item := range p.items {
		if item.Node != p.services.Node {
			continue
		}
		if itemContactKey(item, leadByProj) != targetKey {
			continue
		}
		if filter != recordStatusAll {
			_, blocked := p.itemOpenInbox(item)
			switch p.classifyTaskState(item, blocked) {
			case taskStateWaiting:
				if filter != recordStatusWaiting {
					continue
				}
			case taskStateRunning:
				if filter != recordStatusRunning {
					continue
				}
			case taskStateAbnormal:
				if filter != recordStatusAbnormal {
					continue
				}
			case taskStateDone:
				if filter != recordStatusDone {
					continue
				}
			case taskStateCancelled:
				if filter != recordStatusCancelled {
					continue
				}
			}
		}
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b service.Item) int {
		atA := cmp.Or(a.UpdatedAt, a.CreatedAt)
		atB := cmp.Or(b.UpdatedAt, b.CreatedAt)
		return cmp.Or(cmp.Compare(atB, atA), cmp.Compare(b.ID, a.ID))
	})
	return out
}

func (p *workbench) renderContactTimelinePanel(c *ui.Context, contactKey string) {
	pal := theme.Of(c)
	faint := pal.HeadingInk()
	filter := recordStatusAll
	if p.timelineStatusFilter != nil {
		filter = p.timelineStatusFilter[contactKey]
	}
	items := p.contactTimelineItems(contactKey, filter)

	ui.Column(c.Key("timeline-panel-" + contactKey)).Fill().MinWidth(0).MinHeight(0).Children(func() {
		ui.Scroll(c.Key("scroll")).Grow(1).Shrink(1).FillWidth().MinHeight(0).Children(func() {
			ui.Column(c.Key("body")).FillWidth().Padding(16, 18, 24, 18).Gap(16).Children(func() {
				if len(items) == 0 {
					inspectorEmpty(c, i18n.T(c, "assistant_timeline_empty"))
					return
				}
				type dayBucket struct {
					label string
					items []service.Item
				}
				var buckets []dayBucket
				for _, it := range items {
					at := cmp.Or(it.UpdatedAt, it.CreatedAt)
					day := recordDayLabel(c, at)
					if len(buckets) == 0 || buckets[len(buckets)-1].label != day {
						buckets = append(buckets, dayBucket{label: day})
					}
					buckets[len(buckets)-1].items = append(buckets[len(buckets)-1].items, it)
				}
				for bi, bucket := range buckets {
					b := bucket
					ui.Column(c.Key(fmt.Sprintf("day-%d", bi))).FillWidth().Gap(8).Children(func() {
						ui.Text(c.Key("day-label"), b.label).FontSize(14).FontWeight(500).TextColor(faint).SingleLine()
						ui.Column(c.Key("rail-list")).Role(ui.RoleList).FillWidth().Padding(0, 0, 0, 2).Children(func() {
							for i, it := range b.items {
								item := it
								last := i == len(b.items)-1
								_, blocked := p.itemOpenInbox(item)
								state := p.classifyTaskState(item, blocked)
								statusText, tone, _ := p.bossTaskStatusBadgeFor(c, item, blocked)
								spinning := state == taskStateRunning && (p.itemHasRunningSession(item) || prereviewing(item) || item.PreReviewStatus == service.PreReviewPending)
								at := cmp.Or(item.UpdatedAt, item.CreatedAt)
								stamp := "--:--"
								if at > 0 {
									stamp = time.UnixMilli(at).Local().Format("15:04")
								}
								ownerKey := cmp.Or(item.ContactExecutor(), item.SourceGroup)
								ownerRec, hasOwnerRec := p.data.recipient(ownerKey)
								execName := ""
								if hasOwnerRec {
									execName = ownerRec.displayName(c)
								} else {
									execName = p.itemExecutorName(c, item)
								}
								var extraMeta []string
								if state == taskStateRunning {
									if subRun, subTotal := p.itemSubagentCounts(item); subRun > 0 && subTotal > 0 {
										extraMeta = append(extraMeta, i18n.T(c, "assistant_card_subagents_running", "running", subRun, "total", subTotal))
									}
								}
								if state == taskStateAbnormal {
									if reason := strings.TrimSpace(item.FailureReason); reason != "" {
										extraMeta = append(extraMeta, reason)
									}
								} else if state == taskStateWaiting {
									if ask := cmp.Or(localizedOwnerAsk(c, item.OwnerAsk), strings.TrimSpace(item.NeedsInput)); ask != "" {
										extraMeta = append(extraMeta, ask)
									}
								}

								ui.Row(c.Key(item.ID)).Role(ui.RoleListItem).FillWidth().Shrink(0).Gap(10).AlignItems(ui.Stretch).Children(func() {
									// Left timeline rail with status dot/spinner and connecting line.
									ui.Column(c.Key("rail")).Width(14).Shrink(0).AlignItems(ui.Center).Children(func() {
										ui.Row(c.Key("marker")).Size(14, 14).Margin(8, 0, 0, 0).Center().Shrink(0).Children(func() {
											if spinning {
												kit.Loader(c, 12)
											} else {
												ui.Box(c.Key("dot")).Size(8, 8).Radius(4).Background(tone)
											}
										})
										if !last {
											ui.Box(c.Key("line")).Width(1).Grow(1).Margin(4, 0, 0, 0).Background(pal.Border)
										}
									})
									padBottom := float32(8)
									if last {
										padBottom = 0
									}
									ui.Column(c.Key("card-wrap")).Grow(1).Shrink(1).MinWidth(0).Padding(0, 0, padBottom, 0).Children(func() {
										row := ui.ButtonBase(c.Key("open")).Label(item.Title).FillWidth().MinWidth(0).
											Padding(8, 10).Radius(10).Gap(4).Border(1, pal.Border).Background(pal.Foreground.Alpha(0.025)).
											Cursor(ui.CursorPointer).OnClick(func() { p.openTaskDetailPanel(item.Node, item.ID) })
										if row.Hovered() {
											row.Background(pal.Hover)
										}
										row.Children(func() {
											ui.Column(c.Key("inner")).FillWidth().MinWidth(0).Gap(5).Children(func() {
												ui.Row(c.Key("top")).FillWidth().MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
													ui.Text(c.Key("id"), fmt.Sprintf("#%d", item.ID)).FontSize(14).Font("monospace").TextColor(faint).SingleLine().Shrink(0)
													ui.Text(c.Key("title"), item.Title).FontSize(14).FontWeight(500).TextColor(pal.Foreground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
													ui.Text(c.Key("at"), stamp).FontSize(12).TextColor(faint).SingleLine().Shrink(0)
												})
												ui.Row(c.Key("sub")).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
													ui.Row(c.Key("who")).Grow(1).Shrink(1).MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
														if hasOwnerRec {
															renderAvatarAt(c, ownerRec.recipientRow, 18)
														}
														var parts []string
														if execName != "" {
															parts = append(parts, execName)
														}
														parts = append(parts, extraMeta...)
														if line := joinNonEmpty(parts); line != "" {
															ui.Text(c.Key("meta"), line).FontSize(14).TextColor(faint).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
														}
													})
													ui.Text(c.Key("status"), statusText).FontSize(14).TextColor(tone).SingleLine().Shrink(0)
												})
											})
										})
									})
								})
							}
						})
					})
				}
			})
		})
	})
}
