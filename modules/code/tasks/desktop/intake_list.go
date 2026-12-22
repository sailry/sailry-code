package desktop

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (v *intakeWindow) intakeFilters(c *ui.Context) {
	searchWidth, ownerWidth := float32(180), float32(142)
	if v.tab == sourcesTab {
		searchWidth, ownerWidth = 220, 190
	}
	search := i18n.T(c, "tasks_queue_search")
	ui.TextInput(draftField(&v.query, v.filters.bump)).Placeholder(search).Label(search).Style(style.Width(searchWidth), style.MinWidth(0), style.Shrink(1))
	label := i18n.T(c, "tasks_queue_all_contacts")
	opts := append([]kit.SelectOption{{Label: label}}, v.b.contactOptions(c)...)
	owner := kit.SelectField(c, "intake-contact", draftField(&v.filterOwner, v.filters.bump), kit.SelectProps{Label: label, Options: opts, Placeholder: label})
	owner.Style(style.Width(ownerWidth), style.MinWidth(0), style.Shrink(1))
	if v.tab == sourcesTab {
		return
	}
	label = i18n.T(c, "tasks_queue_all_sources")
	_, sources := v.b.intakeData(sourcesTab)
	opts = []kit.SelectOption{{Label: label}}
	for _, r := range sources {
		opts = append(opts, kit.SelectOption{Label: r.title, Value: r.key})
	}
	source := kit.SelectField(c, "intake-source", draftField(&v.filterSource, v.filters.bump), kit.SelectProps{Label: label, Options: opts, Placeholder: label})
	source.Style(style.Width(142), style.MinWidth(0), style.Shrink(1))
}

// The intake index owns immutable rows. A board notification can also
// change project names or executor avatars without replacing that index.
// Session activity is unrelated to both the list and the detail pane.
func (v *intakeWindow) intakeCatalog(projection *boardProjection) func() liveCatalog {
	return ui.NewMemoFunc(func() liveCatalog {
		projection.data.read()
		cat := v.b.liveCatalog()
		cat.sessions = nil
		return cat
	}, func(a, b liveCatalog) bool { return reflect.DeepEqual(a, b) }).Get
}

func (v *intakeWindow) render(c *ui.Context) {
	projection := v.b.observe(c)
	// Selecting the initial tab writes selection and tab signals. Do it in
	// the watch callback, not while building rows or resolving shell slots.
	ui.Watch(projection.data.read, func(_, _ uint64) { v.resolveOpening() })
	// The shell caches workspace slots. Notify only when the header label or
	// availability of the details pane changes, never on every row selection.
	if v.app != nil {
		type workspace struct {
			tab        string
			hasDetails bool
		}
		ui.Watch(func() workspace {
			projection.data.read()
			v.tabs.read()
			v.filters.read()
			v.foldChanged.read()
			v.reports.rowsChanged.read()
			return workspace{v.tab, v.hasSelection()}
		}, func(_, _ workspace) { v.app.Notify() })
	}

	ui.Show(func() bool { v.tabs.read(); return v.reporting() }, func() { v.watchReports(c) })

	ui.Column().Key("intake").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0)).Children(func() {
		toolbar := ui.Row().Key("toolbar").Style(style.Width(style.Fill), style.PaddingX(kit.PanelInset), style.Height(52), style.Gap(6), style.Align(style.Center))
		compact := ui.NewMemo(func() bool { return toolbar.Size().Get().Width < 700 })
		stackFilters := ui.NewMemo(func() bool { return toolbar.Size().Get().Width < 540 })
		toolbar.Children(func() {
			ui.Dynamic(func() {
				v.tabs.read()
				pal := theme.Of(c)
				if v.tab == sourcesTab {
					projection.access.read()
					ui.Text(i18n.T(c, sourcesTab)).Style(style.FontSize(kit.RowFont), style.TextColor(pal.Foreground))
					ui.Spacer()
					v.intakeFilters(c)
					kit.IconButton(c, icons.Plus, i18n.T(c, "tasks_sources_add"), 32, false).Key("add-source").Style(style.Shrink(0)).Disabled(!v.b.canWriteTasks()).OnClick(func() { v.b.editSource(c, nil, v.filterOwner) })
					return
				} else {
					tabs := []string{pendingTab, confirmTab, processedTab}
					if v.reporting() {
						tabs = []string{plansTab, deliveriesTab}
					}
					for _, key := range tabs {
						label := i18n.T(c, key)
						visible := label
						if compact.Get() {
							switch key {
							case pendingTab:
								visible = i18n.T(c, "tasks_tab_triage")
							case confirmTab:
								visible = i18n.T(c, "tasks_tab_review")
							case processedTab:
								visible = i18n.T(c, "tasks_tab_history")
							}
						}
						ink := pal.MutedForeground
						if v.tab == key {
							ink = pal.Foreground
						}
						tab := ui.ButtonBase().Key(key).Label(label).Style(style.Height(52), style.PaddingX(6), style.MinWidth(0), style.Shrink(1), style.Cursor(style.CursorPointer)).OnClick(func() { v.switchTab(key) })
						tab.Children(func() {
							ui.Column().Style(style.Height(52)).Children(func() {
								ui.Row().Style(style.Grow(1), style.Align(style.Center)).Children(func() {
									ui.Text(visible).Style(style.FontSize(kit.RowFont), style.TextColor(ink), style.SingleLine(true), style.Ellipsis("…"))
								})
								if v.tab != key {
									ink = ink.Alpha(0)
								}
								ui.Box().Style(style.Width(style.Fill), style.Height(2), style.Radius(1), style.Background(ink))
							})
						})
					}
				}
				ui.Spacer()
				if v.reporting() {
					v.reportControls(c, stackFilters.Get())
				} else {
					v.intakeFilters(c)
				}
			})
		})
		ui.Dynamic(func() {
			v.tabs.read()
			if v.reporting() && stackFilters.Get() {
				ui.Row().Key("report-filters").Style(style.Width(style.Fill), style.Padding(8, kit.PanelInset, 10, kit.PanelInset), style.Gap(6), style.Align(style.Center)).Children(func() { v.reportFilters(c) })
			}
		})
		ui.Box().Style(style.Height(1), style.MarginX(kit.PanelInset), style.Background(func() style.Color { return theme.Of(c).Separator() }))
		catalog := v.intakeCatalog(projection)
		page := ui.NewMemo(func() *intakeRow {
			v.tabs.read()
			// Reports publish through rowsChanged in choose. Reading their
			// index here would replay the last poll on the next board update.
			if v.reporting() {
				return nil
			}
			projection.data.read()
			if rows := v.currentRows(); len(rows) > 0 {
				return &rows[0]
			}
			return nil
		})
		ui.Dynamic(func() {
			page.Get()
			catalog()
			if v.reporting() {
				v.reports.busyChanged.read()
				projection.access.read()
			}
			v.choose(c)
			if v.reporting() && v.reports.problem != "" {
				ui.Text(v.reports.problem).Style(style.FontSize(kit.RowFont), style.TextColor(func() style.Color { return theme.Of(c).Danger }), style.Padding(kit.PanelInset), style.Width(style.Fill))
			}
			if v.reporting() && v.reports.loading && v.reports.updated.IsZero() && len(v.rows) == 0 {
				ui.Box().Style(style.Width(style.Fill), style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() { kit.Loader(c, 22) })
			} else if len(v.rows) == 0 {
				label, icon := "tasks_queue_empty", icons.Inbox
				if v.query != "" || v.filterOwner != "" || v.filterSource != "" {
					label, icon = "tasks_queue_no_matches", icons.Search
				} else {
					switch v.tab {
					case plansTab:
						label, icon = "tasks_plans_empty", icons.Clock
					case deliveriesTab:
						label, icon = "tasks_deliveries_empty", icons.FileText
					case pendingTab:
						label = "tasks_queue_clear"
					case confirmTab:
						label, icon = "tasks_queue_no_review", icons.CircleCheck
					case processedTab:
						label, icon = "tasks_queue_history", icons.ListChecks
					case sourcesTab:
						label, icon = "tasks_subscription_empty", icons.Plug
					}
				}
				result := kit.ResultProps{Icon: icon, Title: i18n.T(c, label)}
				if label == "tasks_plans_empty" && v.reports.problem == "" {
					result.Extra = func() {
						kit.Secondary(c, i18n.T(c, "tasks_plan_new")).Key("create-first").Disabled(v.reports.busy || !v.b.canWriteTasks()).OnClick(func() { v.newReport(c) })
					}
				}
				kit.Result(c, result).Key("empty").Style(style.Width(style.Fill), style.Grow(1), style.Justify(style.Center))
			} else {
				now := time.Now()
				today, yesterday := dayKey(now.UnixMilli()), dayKey(now.AddDate(0, 0, -1).UnixMilli())
				if v.list == nil {
					v.list = ui.NewScrollState()
				}
				wrap := ui.Column().Key(v.tab).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
				wrap.Children(func() {
					layout := ui.NewMemo(func() intakeRowLayout {
						w := wrap.Size().Get().Width
						return intakeRowLayout{w >= 475, w >= 760 || v.reporting() && w >= 470}
					})
					rows := v.rows
					display := slices.Clone(v.display)
					ui.List(display, func(idx int) string {
						if idx < 0 {
							return "date/" + rows[^idx].day
						}
						return rows[idx].key
					}, func(idx int, row ui.ListRow) {
						state := ui.NewMemo(func() intakeRowState {
							if idx < 0 {
								return intakeRowState{}
							}
							i := row.Index()
							v.selectionChanged.read()
							r := intakeRowState{picked: v.picked(rows[idx].key)}
							r.divider = i+1 < len(display) && display[i+1] >= 0 && !v.picked(rows[display[i+1]].key)
							if rows[idx].tab == sourcesTab {
								projection.polling.read()
								r.polling = v.b.sourcePolling(rows[idx].source)
							}
							return r
						})
						ui.Dynamic(func() {
							r := state.Get()
							divider := r.divider
							bottom := float32(2)
							if divider {
								bottom--
							}
							ui.Column().Key("content").Style(style.Width(style.Fill), style.Padding(0, 0, bottom, 0)).Children(func() {
								if idx >= 0 {
									v.row(c, rows[idx], layout.Get(), r)
									if divider {
										ui.Box().Key("divider").Style(style.Height(1), style.Margin(0, 8, 0, 54), style.Background(func() style.Color { return theme.Of(c).Separator() }))
									}
									return
								}
								day := rows[^idx].day
								name := day
								if day == today {
									name = i18n.T(c, "tasks_queue_today")
								} else if day == yesterday {
									name = i18n.T(c, "tasks_queue_yesterday")
								}
								chev := icons.ChevronDown
								if v.folded[day] {
									chev = icons.ChevronRight
								}
								ui.ButtonBase().Key(day).Style(style.Width(style.Fill), style.Height(40), style.Gap(6), style.PaddingX(12)).Label(name).Expanded(!v.folded[day]).Style(style.Justify(style.Start), style.Align(style.Center), style.Cursor(style.CursorPointer)).OnClick(func() { v.folded[day] = !v.folded[day]; v.groupsDirty = true; v.foldChanged.bump() }).Children(func() {
									ui.Icon(chev).Style(style.FontSize(14), style.TextColor(func() style.Color { return theme.Of(c).MutedForeground }))
									ui.Text(name).Style(style.FontSize(kit.RowFont), style.TextColor(func() style.Color { return theme.Of(c).MutedForeground }))
								})
							})
						})
					}).TrackScroll(v.list).Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(8))
				})
			}
		})
	})
	allowed := func() bool {
		return v.tab == pendingTab && len(v.rows) > 0 && !c.FocusTakesText() && v.modal == 0 && len(v.selection.dismiss) == 0 && !promotionOf(c).open && !sourcesDialogOf(c).open
	}
	all := func() {
		if allowed() {
			v.selectAll()
		}
	}
	ui.Shortcut(ui.Cmd, ui.KeyA, all)
	if ui.Cmd != ui.Ctrl {
		ui.Shortcut(ui.Ctrl, ui.KeyA, all)
	}
	ui.Shortcut(0, ui.KeyEscape, func() {
		if allowed() && v.selection.keys != nil {
			v.selectOne(v.selected)
			v.selectionChanged.bump()
		}
	})
	lastBinding := v.b.bindingID()
	ui.Watch(projection.binding.read, func(_, _ uint64) {
		next := v.b.bindingID()
		if next == lastBinding {
			return
		}
		lastBinding = next
		if v.deleting != nil {
			v.deleting = nil
			v.deleteChanged.bump()
		}
		if v.selection.busy {
			v.selection.busy = false
			v.selectionChanged.bump()
		}
		if len(v.selection.dismiss) > 0 {
			v.selection.dismiss = nil
			v.dismissChanged.bump()
		}
		if v.modal != 0 {
			v.modal = 0
			v.modalChanged.bump()
		}
	})
	ui.Dynamic(func() { v.dismissChanged.read(); v.confirmDismiss(c) })

	v.renderTaskDialog(c)
	v.reportDialog(c)
	renderSourcesDialog(c, v.b)
	renderPromotion(c, v.b)
	ui.Dynamic(func() {
		v.deleteChanged.read()
		if src := v.deleting; src != nil {
			binding := v.b.bindingID()
			projection.access.read()
			open := ui.NewSignal(true)
			closeDialog := func() { v.deleting = nil; v.deleteChanged.bump() }
			ui.Watch(open.Get, func(show, _ bool) {
				if !show {
					closeDialog()
				}
			})
			title := i18n.T(c, "tasks_remove_source")
			hint := i18n.T(c, "tasks_remove_hint")
			cancel := i18n.T(c, "tasks_charter_cancel")
			confirm := i18n.T(c, "tasks_sources_delete")
			kit.Dialog(c, open, func(panel ui.Element) {
				panel.Label(title).Style(style.Width(420))
				kit.DialogHeader(c, title)
				ui.Text(feedLabel(src)).Style(style.FontSize(kit.RowFont), style.Width(style.Fill))
				ui.Text(hint).Style(style.FontSize(kit.RowFont), style.Width(style.Fill), style.TextColor(func() style.Color { return theme.Of(c).MutedForeground }))
				kit.DialogFooter(c, func() {
					kit.Secondary(c, cancel).Key("cancel").OnClick(closeDialog)
					kit.PrimaryBusy(c, confirm, !v.b.canWriteTasks(), false).Key("confirm").OnClick(func() {
						if binding != v.b.bindingID() || !v.b.canWriteTasks() {
							return
						}
						closeDialog()
						v.b.deleteEngineeringSource(c, src.Project, src.ID, src.Revision, intakeCompletion(c))
					})
				})
			}, kit.DialogOptions{Close: closeDialog})
		}
	})
}

func (v *intakeWindow) renderTaskDialog(c *ui.Context) {
	ui.Dynamic(func() {
		v.modalChanged.read()
		if v.modal != 0 {
			open := ui.NewSignal(true)
			ui.Watch(open.Get, func(show, _ bool) {
				if !show {
					v.closeTask()
				}
			})
			kit.Dialog(c, open, func(panel ui.Element) {
				panel.Style(style.Width(func() float32 { return min(c.Size().Get().Width-48, taskDialogWidth) })).Label(func() string { return i18n.T(c, "tasks_detail_dialog") })
				renderTaskDetail(c, v.b, v.b.router, native.PanelTab{Kind: panelKindTaskDetail, ID: fmt.Sprintf("task:%d", v.modal)}, true)
			}, kit.DialogOptions{Bleed: true, Close: v.closeTask})
		}
	})
}

func intakeTag(c *ui.Context, key string) {
	p := theme.Of(c)
	tone := p.SecondaryInk()
	switch key {
	case "tasks_delivery_sent", "tasks_queue_enabled", "tasks_queue_synced", "tasks_queue_accepted", processedTab:
		tone = p.Success
	case "tasks_queue_split", "tasks_queue_linked":
		tone = p.Info
	case "tasks_delivery_failed", "tasks_queue_failed", "tasks_queue_blocked":
		tone = p.Danger
	case "tasks_start_pending", "tasks_queue_authorize", "tasks_queue_review", "tasks_queue_decide", confirmTab:
		tone = p.Warning
	}
	kit.Tag(c, i18n.T(c, key)).Style(style.Radius(5), style.Padding(1, 6), style.TextColor(tone), style.Background(tone.Alpha(.09)), style.Shrink(0))
}

type intakeRowLayout struct{ source, owner bool }
type intakeRowState struct{ picked, divider, polling bool }

func (v *intakeWindow) row(c *ui.Context, r intakeRow, layout intakeRowLayout, state intakeRowState) {
	p := theme.Of(c)
	if state.polling {
		r.status = "tasks_sync_busy"
	}
	label := i18n.T(c, r.status)
	name := feedLabel(r.feed)
	provider := ""
	if r.feed != nil {
		provider = r.feed.Kind.Provider()
		if r.feed.Kind == service.SourceKindBitable {
			provider = "feishu"
		}
		if r.tab == sourcesTab {
			name = engineeringSourceLabel(c, r.feed.Kind)
			if r.feed.Kind == service.SourceKindPlugin {
				name = r.feed.PackageID
			}
		}
	} else if r.feedback != nil {
		provider = r.feedback.Ref.Provider
		name = provider
	}
	if r.tab == sourcesTab && r.title == r.body {
		r.body = v.b.projectName(r.feed.Project)
	}
	if v.reporting() {
		name = r.source
	}
	meta, found := v.b.executorInfo(r.owner)
	titleColor := p.Foreground
	line := ui.ButtonBase().Key(r.key).Label(strings.Join([]string{r.title, label, name, meta.Name}, " ")).Style(style.Width(style.Fill), style.MinWidth(0), style.Height(70), style.PaddingX(9), style.Gap(12), style.Radius(8), style.Align(style.Center), style.Cursor(style.CursorPointer))
	line.OnClick(func() {
		v.pick(r.key, c.Modifiers())
		v.selectionChanged.bump()
		if app := v.b.router.activeApp(); app != nil {
			app.RevealDetails()
			app.Notify()
		}
	})
	if r.feedback != nil || r.notice != nil {
		line.ContextMenu(func(m *ui.Menu) { v.inboxMenu(c, m, r) })
	}
	line.AccessSelected(state.picked)
	if state.picked {
		line.Style(style.Background(p.Primary.Alpha(.11)))
		titleColor = p.Primary
	} else {
		line.Style(style.Hover(style.Background(p.Hover)))
	}
	line.Children(func() {
		ui.Box().Key("mark").Style(style.Width(34), style.Height(34), style.Radius(p.Radius), style.Background(p.Secondary), style.Align(style.Center), style.Justify(style.Center), style.Shrink(0)).Children(func() {
			mark := icons.Brand(provider)
			if mark == nil {
				mark = icons.Plug
				if r.notice != nil {
					mark = icons.Tasks
					switch r.notice.Kind {
					case service.InboxReview:
						mark = icons.ListChecks
					case service.InboxApproval:
						mark = icons.Shield
					case service.InboxBlocked:
						mark = icons.TriangleAlert
					case service.InboxDecision:
						mark = icons.ShieldQuestion
					}
				}
			}
			if r.plan != nil {
				mark = icons.Clock
			} else if r.delivery != nil {
				mark = icons.FileText
			}
			ui.Icon(mark).Style(style.FontSize(20), style.TextColor(p.Foreground))
		})
		ui.Column().Key("summary").Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(4)).Children(func() {
			ui.Text(r.title).Style(style.Width(style.Fill), style.FontSize(kit.RowFont), style.TextColor(titleColor), style.SingleLine(true), style.Ellipsis("…"))
			ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(10)).Children(func() {
				if r.status != pendingTab {
					intakeTag(c, r.status)
				}
				if r.feedback != nil {
					if !layout.source {
						name = ""
					}
					feedbackMetaRow(c, feedbackPreview(c, *r.feedback, name), true)
					return
				}
				if name != "" && layout.source {
					ui.Text(name).Style(style.FontSize(kit.RowFont), style.TextColor(p.MutedForeground), style.MaxWidth(style.Percent(28)), style.SingleLine(true), style.Ellipsis("…"))
					if r.body != "" {
						ui.Box().Style(style.Width(1), style.Height(13), style.Background(p.Input))
					}
				}
				if r.body != "" {
					body := strings.ReplaceAll(r.body, "\n", " ")
					if r.delivery != nil && r.delivery.State == "sent" {
						body = taskRecordPreviewLine(r.body)
					}
					ui.Text(body).Style(style.FontSize(kit.RowFont), style.TextColor(p.SecondaryInk()), style.Grow(1), style.Basis(0), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
				}
			})
		})
		ui.Column().Key("stamp").Style(style.AlignSelf(style.Start), style.Margin(12, 0, 0, 0), style.Align(style.End), style.Gap(4), style.MaxWidth(style.Percent(25))).Children(func() {
			if r.at != 0 {
				stamp := time.UnixMilli(r.at).Format("15:04")
				if v.reporting() {
					stamp = reportStamp(r.at, r.plan)
				} else if v.tab == sourcesTab {
					stamp = i18n.Ago(c, time.UnixMilli(r.at), time.Now())
				}
				ui.Text(stamp).Style(style.FontSize(kit.RowFont), style.TextColor(p.SecondaryInk()), style.SingleLine(true))
			}
			if found {
				ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
					renderExecutorAvatar(c, meta, 18)
					if layout.owner {
						ui.Text(meta.Name).Style(style.FontSize(kit.RowFont), style.TextColor(p.MutedForeground), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					}
				})
			}
		})
	})
}

func (v *intakeWindow) details(c *ui.Context) {
	projection := v.b.observe(c)
	catalog := v.intakeCatalog(projection)
	doc := newFeedbackDocument()
	type detailSelection struct {
		row      *intakeRow
		group    uint64
		multiple bool
	}
	selected := ui.NewMemo(func() detailSelection {
		projection.data.read()
		rev := v.selectionChanged.read()
		r := v.choose(c)
		if v.tab == pendingTab && len(v.selection.keys) > 1 {
			return detailSelection{row: r, group: rev, multiple: true}
		}
		return detailSelection{row: r}
	})
	ui.Dynamic(func() {
		catalog()
		projection.access.read()
		p := theme.Of(c)
		selection := selected.Get()
		r, multiple := selection.row, selection.multiple
		if r == nil || r.feedback == nil || multiple || v.reporting() {
			doc.reset()
		}
		if r == nil {
			return
		}
		if multiple {
			v.selectionDetails(c)
			return
		}
		if v.reporting() {
			v.reports.busyChanged.read()
			v.reportDetails(c, r)
			return
		}
		b := v.b
		can := b.canWriteTasks()
		ui.Column().Key(r.key).Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0)).Children(func() {
			ui.ScrollView().Key("content").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(0, kit.PanelInset, kit.PanelInset, kit.PanelInset), style.Gap(14)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Height(52), style.Align(style.Center), style.Gap(8)).Children(func() {
						name := feedLabel(r.feed)
						if r.tab == sourcesTab {
							name = engineeringSourceLabel(c, r.feed.Kind)
						}
						if name == "" {
							name = i18n.T(c, "tasks_queue_detail")
						}
						ui.Text(name).Style(style.FontSize(kit.RowFont), style.TextColor(p.MutedForeground), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
						ui.Dynamic(func() {
							if r.tab == sourcesTab {
								projection.polling.read()
								if b.sourcePolling(r.source) {
									intakeTag(c, "tasks_sync_busy")
									return
								}
							}
							intakeTag(c, r.status)
						})
					})
					ui.Text(r.title).Style(style.FontSize(kit.DialogTitleFont), style.TextColor(p.Foreground), style.Width(style.Fill))
					if r.feedback == nil && r.body != "" && r.title != r.body {
						ui.Text(r.body).Style(style.FontSize(kit.RowFont), style.LineHeight(1.6), style.Width(style.Fill), style.TextColor(p.Foreground))
					}
					field := func(label, value string) { feedbackField(c, i18n.T(c, label), value) }
					metadata := func() {
						if r.feedback != nil {
							field("tasks_queue_author", r.feedback.Author)
							field("tasks_queue_reference", cmp.Or(r.feedback.Ref.Key, r.feedback.Ref.ID))
						}
						if r.owner == service.LeadDefaultGroup {
							field("tasks_queue_owner", i18n.T(c, "tasks_queue_group"))
						} else if meta, ok := b.executorInfo(r.owner); ok {
							field("tasks_queue_owner", meta.Name)
						}
						var names []string
						if r.notice != nil && r.notice.SourceStart() {
							names = append(names, b.projectName(r.notice.Project))
						} else if r.feed != nil {
							for _, id := range r.feed.ExecutionProjects() {
								if name := b.projectName(id); name != "" {
									names = append(names, name)
								}
							}
						} else if r.feedback != nil {
							names = append(names, b.projectName(r.feedback.Project))
						} else if r.notice != nil {
							names = append(names, b.projectName(r.notice.Project))
						}
						if len(names) == 0 && r.feed != nil {
							names = append(names, i18n.T(c, "tasks_no_project"))
						}
						field("tasks_queue_scope", strings.Join(names, ", "))
						if r.at != 0 {
							field("tasks_queue_updated", time.UnixMilli(r.at).Format("2006-01-02 15:04"))
						}
					}
					if r.feedback != nil {
						doc.render(c, b, *r.feedback, metadata)
					} else {
						metadata()
					}
					if r.tab == sourcesTab {
						src := *r.feed
						field("tasks_queue_plugin", src.PackageID)
						field("tasks_handling", modeLabel(c, src.Mode))
						field("tasks_instructions", src.Instructions)
						if src.Account != (protocol.ConnectorAccountID{}) {
							account := ui.NewMemo(func() string {
								projection.accounts.read()
								for _, acc := range b.connectorAccounts(false) {
									if acc.ID == src.Account {
										return strings.TrimSpace(cmp.Or(acc.Label, acc.Account))
									}
								}
								return ""
							})
							ui.Dynamic(func() { field("tasks_sources_account", account.Get()) })
						}
						var feeds, actions []string
						if src.IncludeIssues {
							feeds = append(feeds, "Issues")
						}
						if src.IncludePRs {
							label := "Pull requests"
							if src.Kind == service.SourceKindGitLabProject {
								label = "Merge requests"
							}
							feeds = append(feeds, label)
						}
						if src.IncludeCI {
							feeds = append(feeds, i18n.T(c, "tasks_sources_ci"))
						}
						field("tasks_sources_feeds", strings.Join(feeds, ", "))
						field("tasks_sources_branch", src.Branch)
						field("tasks_table_field", src.ResultField)
						if src.TwoWay.CommentOnDelivered {
							actions = append(actions, i18n.T(c, "tasks_sources_two_way_delivered"))
						}
						if src.TwoWay.CommentOnDone {
							actions = append(actions, i18n.T(c, "tasks_sources_two_way_done"))
						}
						if src.TwoWay.CloseIssueOnDone {
							actions = append(actions, i18n.T(c, "tasks_sources_two_way_close"))
						}
						field("tasks_sources_writeback", cmp.Or(strings.Join(actions, "\n"), i18n.T(c, "tasks_sources_off")))
						if src.Cursor.LastError != "" {
							ui.Text(src.Cursor.LastError).Style(style.FontSize(kit.RowFont), style.TextColor(p.Danger), style.Width(style.Fill))
						}
					}
					for _, it := range r.linkedTasks() {
						text := fmt.Sprintf("#T-%d  %s", it.ID, it.Title)
						kit.InspectorButton(c, text).Key(it.ID).OnClick(func() { v.modal = it.ID; v.modalChanged.bump() }).Children(func() {
							ui.Text(text).Style(style.FontSize(kit.RowFont), style.TextColor(p.Primary), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1))
						})
					}
				})
			})
			if r.tab != sourcesTab && r.tab != pendingTab && r.task == nil && r.notice == nil {
				return
			}
			ui.Box().Style(style.Height(1), style.MarginX(kit.PanelInset), style.Background(p.Separator()))
			footer := taskActions(c).Style(style.Padding(kit.PanelInset))
			footer.Children(func() {
				ui.Dynamic(func() {
					if r.tab == sourcesTab {
						projection.polling.read()
					}
					if r.task != nil {
						projection.detail(r.task.ID).review.read()
					}
					switch {
					case r.tab == sourcesTab:
						src := *r.feed
						kit.IconButton(c, icons.Trash, i18n.T(c, "tasks_sources_delete"), 32, false).Key("delete").Disabled(!can).OnClick(func() { v.deleting = r.feed; v.deleteChanged.bump() })
						ui.Spacer()
						kit.IconButton(c, icons.Pencil, i18n.T(c, "tasks_subscription_edit"), 32, false).Key("edit").Disabled(!can).OnClick(func() { v.b.editSource(c, r.feed, "") })
						if src.Kind == service.SourceKindWebhook {
							kit.IconButton(c, icons.Copy, i18n.T(c, "tasks_hook_copy"), 32, false).Key("copy-url").Disabled(!can || !src.Enabled).OnClick(func() { b.copyWebhook(src.ID, i18n.T(c, "tasks_hook_unavailable")) })
						}
						if src.Kind.Polled() {
							if b.sourcePolling(src.ID) {
								kit.BusyAction(c, i18n.T(c, "tasks_sync_busy")).Key("sync").Style(style.Width(32), style.Height(32))
							} else {
								kit.IconButton(c, icons.RotateCw, i18n.T(c, "tasks_sources_poll_now"), 32, false).Key("sync").Disabled(!can || !src.Enabled).OnClick(func() { b.syncSource(src) })
							}
						}
						ico, name := icons.Play, "tasks_subscription_resume"
						if src.Enabled {
							ico, name = icons.Square, "tasks_subscription_pause"
						}
						kit.IconButton(c, ico, i18n.T(c, name), 32, false).Key("toggle").Disabled(!can).OnClick(func() {
							src.Enabled = !src.Enabled
							finish := intakeCompletion(c)
							b.saveEngineeringSource(c, src, src.Revision, func(_ service.ProjectSource, err error) { finish(err) })
						})
						kit.IconButton(c, icons.Inbox, i18n.T(c, "tasks_feedback_view"), 32, false).Key("view").OnClick(func() {
							v.filterSource = r.source
							v.filterOwner = ""
							v.query = ""
							for _, tab := range []string{pendingTab, confirmTab, processedTab} {
								v.switchTab(tab)
								if v.choose(c) != nil {
									return
								}
							}
							v.switchTab(pendingTab)
						})
					case r.tab == pendingTab:
						t := *r.feedback
						kit.IconButton(c, icons.CircleX, i18n.T(c, "tasks_feedback_dismiss"), 32, false).Key("dismiss").Disabled(!can).OnClick(func() { b.dismissTriage(c, t.Project, t.ID, intakeCompletion(c)) })
						kit.IconButton(c, icons.ListChecks, i18n.T(c, "tasks_queue_link"), 32, false).Key("link").Disabled(!can).OnClick(func() { b.beginPromotion(c, t, true) })
						kit.PrimaryBusy(c, i18n.T(c, "tasks_feedback_promote"), !can, false).Key("convert").OnClick(func() { b.beginPromotion(c, t, false) })
					case r.notice != nil && r.notice.SourceStart():
						v.noticeAction(c, *r.notice, can)
					case r.task != nil:
						if r.tab == confirmTab && r.task.NeedsOwnerReview() {
							if label, act := taskReviewAction(c, b, *r.task, can); act != nil {
								kit.IconButton(c, icons.ListChecks, i18n.T(c, "tasks_menu_open"), 32, false).Key("task").OnClick(func() { v.modal = r.task.ID; v.modalChanged.bump() })
								kit.PrimaryBusy(c, label, false, b.reviewActionPending(r.task.ID)).Key("review").OnClick(act)
								return
							}
						}
						kit.PrimaryBusy(c, i18n.T(c, "tasks_menu_open"), false, false).Key("task").OnClick(func() { v.modal = r.task.ID; v.modalChanged.bump() })
					case r.notice != nil:
						v.noticeAction(c, *r.notice, can)
					}
				})
			})
		})
	})
}

func intakeCompletion(c *ui.Context) func(error) {
	return func(err error) {
		if err != nil {
			kit.Toast(c, kit.Failed, err.Error())
		}
	}
}
