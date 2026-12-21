package desktop

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (b *boardView) contactOptions(c *ui.Context) []kit.SelectOption {
	cat := b.liveCatalog()
	opts := make([]kit.SelectOption, 0, len(cat.teams)+len(cat.roles))
	if len(cat.roles) > 0 {
		opts = append(opts, kit.SelectOption{Label: i18n.T(c, "tasks_queue_group"), Value: service.LeadDefaultGroup})
	}
	for _, team := range cat.teams {
		opts = append(opts, kit.SelectOption{Label: team.Name, Value: "team:" + team.ID.String()})
	}
	for _, role := range cat.roles {
		opts = append(opts, kit.SelectOption{Label: role.Name, Value: "role:" + role.ID.String()})
	}
	return opts
}

func (b *boardView) contactPicker(c *ui.Context, value *string, locked bool, changed ...func()) {
	label := i18n.T(c, "tasks_queue_owner")
	renderStackedField(c, "owner", label, true, func() {
		opts := b.contactOptions(c)
		if *value != "" && !slices.ContainsFunc(opts, func(o kit.SelectOption) bool { return o.Value == *value }) {
			meta, _ := b.executorInfo(*value)
			opts = append(opts, kit.SelectOption{Value: *value, Label: cmp.Or(meta.Name, i18n.T(c, "tasks_queue_configured"))})
		}
		kit.SelectField(c, "intake-owner", draftField(value, changed...), kit.SelectProps{Label: label, Placeholder: i18n.T(c, "tasks_queue_choose_owner"), Options: opts, Disabled: locked})
	})
}

func projectPicker(c *ui.Context, label string, rows []projectNavRow, selected *[]protocol.ProjectID, fixed protocol.ProjectID, locked, required bool, changed func()) {
	pal := theme.Of(c)
	renderStackedField(c, "scope", label, required, func() {
		if len(rows) == 0 && !required {
			return
		}
		if len(rows) == 0 {
			kit.SidebarEmptyRow(c, i18n.T(c, "tasks_subscription_project_needed"))
			return
		}
		ui.ScrollView().Key("list").Style(style.Width(style.Fill), style.Height(float32(min(len(rows), 4)*38+8)), style.Radius(pal.Radius), style.Background(pal.Secondary)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(4), style.Gap(2)).Children(func() {
				for _, p := range rows {
					id := p.ProjectID
					var picked revision
					ui.Dynamic(func() {
						picked.read()
						checked := slices.Contains(*selected, id)
						line := ui.ButtonBase().Key(id.String()).Label(p.Name).Style(style.Width(style.Fill), style.Height(36), style.PaddingX(10), style.Gap(8), style.Radius(pal.Radius), style.Align(style.Center), style.Justify(style.Start)).Disabled(locked || fixed == id).Style(style.Cursor(style.CursorPointer))
						ink := pal.Foreground
						if checked {
							ink = pal.Primary
							line.Style(style.Background(ink.Alpha(.1)))
						} else {
							line.Style(style.Hover(style.Background(pal.Hover)))
						}
						line.OnClick(func() {
							if locked || id == fixed {
								return
							}
							defer picked.bump()
							defer changed()
							if i := slices.Index(*selected, id); i >= 0 {
								*selected = slices.Delete(*selected, i, i+1)
							} else {
								*selected = append(*selected, id)
							}
						}).Children(func() {
							ui.Icon(icons.FileTreeFolderOpen).Style(style.FontSize(17), style.TextColor(ink))
							ui.Text(p.Name).Style(style.FontSize(kit.RowFont), style.TextColor(ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
							if checked {
								ui.Icon(icons.CircleCheck).Style(style.FontSize(16), style.TextColor(ink))
							} else {
								ui.Box().Style(style.Width(14), style.Height(14), style.Radius(4), style.BorderWidth(1), style.BorderColor(pal.MutedForeground))
							}
						})
					})
				}
			})
		})
	})
}

type promotion struct {
	validity                        revision
	open, busy, link                bool
	item                            service.TriageItem
	items                           []service.TriageItem
	owner, title, problem, existing string
	query                           string
	scope, selected                 []protocol.ProjectID
}

func promotionOf(c *ui.Context) *promotion {
	return &windowFor(c).promotion
}

func (b *boardView) beginPromotion(c *ui.Context, t service.TriageItem, link bool) {
	b.promoteSelection(c, []service.TriageItem{t}, link)
}

func (b *boardView) promoteSelection(c *ui.Context, items []service.TriageItem, link bool) {
	d := promotionOf(c)
	if d.busy || len(items) == 0 {
		return
	}
	if len(items) > service.MaxFeedbackBatch {
		kit.Toast(c, kit.Failed, i18n.T(c, "tasks_feedback_batch_limit", "limit", service.MaxFeedbackBatch))
		return
	}
	t := items[0]
	defer windowFor(c).promoteEditor.bump()
	*d = promotion{open: true, link: link, item: t, items: items, title: t.Title}
	sources := b.snapshot().Sources
	var available []protocol.ProjectID
	for i, item := range items {
		scope := []protocol.ProjectID{item.Project}
		owner := item.SubscriptionContact
		for _, src := range sources {
			if src.ID == item.SourceID && src.Project == item.Project {
				scope = src.ExecutionProjects()
				owner = cmp.Or(owner, src.SubscriptionContact)
				break
			}
		}
		if item.Project == (protocol.ProjectID{}) && (len(scope) == 0 || scope[0] == (protocol.ProjectID{})) {
			if available == nil {
				for _, row := range b.availableProjects() {
					available = append(available, row.ProjectID)
				}
			}
			scope = slices.Clone(available)
		}
		if owner == "" {
			owner = service.NormalizeContactKey(b.charterFor(item.Project).Lead)
			if owner == service.LeadBot {
				owner = ""
			}
		}
		if i == 0 {
			d.scope, d.owner = scope, owner
		} else {
			d.scope = slices.DeleteFunc(d.scope, func(id protocol.ProjectID) bool { return !slices.Contains(scope, id) })
			if d.owner != owner {
				d.owner = ""
			}
		}
	}
	if slices.Contains(d.scope, t.Project) {
		d.selected = []protocol.ProjectID{t.Project}
	}
	if len(items) > 1 && len(d.scope) == 0 {
		d.open = false
		kit.Toast(c, kit.Failed, i18n.T(c, "tasks_feedback_no_scope"))
	}
}

func renderPromotion(c *ui.Context, b *boardView) {
	win := mountTaskWindow(c)
	projection := b.observe(c)
	lastBinding := b.bindingID()
	ui.Watch(projection.binding.read, func(_, _ uint64) {
		next := b.bindingID()
		if next == lastBinding {
			return
		}
		lastBinding = next
		if win.promotion.open || win.promotion.busy {
			win.promotion.open, win.promotion.busy, win.promotion.problem = false, false, ""
			win.promoteEditor.bump()
		}
	})
	ui.Dynamic(func() {
		win.promoteEditor.read()
		d := &win.promotion
		if !d.open {
			return
		}
		binding := b.bindingID()
		projection.access.read()
		locked := d.busy || !b.canWriteTasks()
		closeDialog := func() {
			if !d.busy {
				d.open = false
				win.promoteEditor.bump()
			}
		}
		title, submit := i18n.T(c, "tasks_feedback_promote"), i18n.T(c, "tasks_queue_create")
		if d.link {
			title = i18n.T(c, "tasks_queue_link")
			submit = title
		}
		if len(d.items) > 1 {
			title = i18n.T(c, "tasks_feedback_convert_many", "count", len(d.items))
			if d.link {
				title = i18n.T(c, "tasks_feedback_link_many", "count", len(d.items))
			}
		}
		size := c.Size()
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(show, _ bool) {
			if !show {
				closeDialog()
			}
		})

		cancel := i18n.T(c, "tasks_charter_cancel")
		kit.Dialog(c, open, func(panel ui.Element) {
			panel.Label(title).Style(style.Width(func() float32 { return min(526, size.Get().Width-40) }))
			kit.DialogHeader(c, title)
			ui.ScrollView().Key("choices").Style(style.MaxHeight(func() float32 { return max(200, size.Get().Height-218) }), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(kit.FormFieldGap)).Children(func() {
					ui.Dynamic(func() {
						if d.link {
							search := i18n.T(c, "tasks_queue_link_search")
							queryText := draftField(&d.query, d.validity.bump)
							ui.SearchField(queryText).Placeholder(search).Label(search).Style(style.Width(style.Fill))
							ui.Dynamic(func() {
								var opts []kit.SelectOption
								items := b.snapshot().Items
								query := strings.ToLower(strings.TrimSpace(queryText.Get()))
								for i := range items {
									it := &items[i]
									label := fmt.Sprintf("#T-%d  %s", it.ID, it.Title)
									if !slices.Contains(d.scope, it.Project) || it.Status == service.Cancelled || query != "" && !strings.Contains(strings.ToLower(label), query) {
										continue
									}
									key := fmt.Sprint(it.ID)
									opts = append(opts, kit.SelectOption{Value: key, Label: label})
								}

								if len(opts) == 0 {
									kit.EmptyBox(c, "empty", i18n.T(c, "tasks_empty"))
								} else {
									kit.SelectField(c, "link-task", draftField(&d.existing, d.validity.bump), kit.SelectProps{Label: title, Placeholder: i18n.T(c, "tasks_queue_link_choose"), Options: opts, Disabled: locked})
								}
							})
						} else {
							if len(d.items) == 1 {
								label := i18n.T(c, "tasks_queue_title")
								renderStackedField(c, "title", label, true, func() {
									ui.TextInput(draftField(&d.title, d.validity.bump)).Label(label).Style(style.Width(style.Fill)).Disabled(locked)
								})
							} else {
								ui.Text(i18n.T(c, "tasks_feedback_multi_create")).Style(style.Width(style.Fill), style.FontSize(kit.RowFont), style.TextColor(theme.Of(c).MutedForeground))
							}
							b.contactPicker(c, &d.owner, locked, d.validity.bump)
							rows := slices.DeleteFunc(b.availableProjects(), func(row projectNavRow) bool { return !slices.Contains(d.scope, row.ProjectID) })
							projectPicker(c, i18n.T(c, "tasks_queue_execute"), rows, &d.selected, protocol.ProjectID{}, locked, true, d.validity.bump)
							ui.Text(i18n.T(c, "tasks_queue_hint")).Style(style.FontSize(kit.RowFont), style.TextColor(theme.Of(c).MutedForeground), style.Width(style.Fill))
						}
						if d.problem != "" {
							ui.Text(d.problem).Style(style.FontSize(kit.RowFont), style.TextColor(theme.Of(c).Danger), style.Width(style.Fill))
						}
					})
				})
			})
			kit.DialogFooter(c, func() {
				kit.Secondary(c, cancel).Key("cancel").Disabled(d.busy).OnClick(closeDialog)
				ui.Dynamic(func() {
					d.validity.read()
					var linked *service.Item
					if d.link {
						items := b.snapshot().Items
						for i := range items {
							it := &items[i]
							if fmt.Sprint(it.ID) == d.existing && slices.Contains(d.scope, it.Project) && it.Status != service.Cancelled && strings.Contains(strings.ToLower(fmt.Sprintf("#T-%d  %s", it.ID, it.Title)), strings.ToLower(strings.TrimSpace(d.query))) {
								linked = it
								break
							}
						}
					}
					disabled := locked || d.link && linked == nil || !d.link && (len(d.items) == 1 && strings.TrimSpace(d.title) == "" || d.owner == "" || len(d.selected) == 0)
					kit.PrimaryBusy(c, submit, disabled, d.busy).Key("submit").OnClick(func() {
						if disabled || d.busy || binding != b.bindingID() || !b.canWriteTasks() {
							return
						}
						d.busy = true
						win.promoteEditor.bump()
						t := d.item
						req := sourceInput(t.Project, map[string]any{"id": t.ID, "targets": slices.Clone(d.selected), "title": d.title, "owner": d.owner})
						if d.link {
							req["targets"] = []protocol.ProjectID{linked.Project}
							req["link"] = linked.ID
							req["owner"] = ""
						} else {
							req["dispatch"] = true
							req["locale"] = c.Locale()
						}
						if len(d.items) > 1 {
							delete(req, "id")
							delete(req, "title")
							delete(req, "project")
							refs := make([]service.FeedbackTarget, 0, len(d.items))
							for _, item := range d.items {
								refs = append(refs, service.FeedbackTarget{Project: item.Project, ID: item.ID})
							}
							req["batch"] = refs
						}
						failed := i18n.T(c, "tasks_queue_dispatch_failed")
						var dispatchFailed bool
						b.runAsyncMutation(c, func(s view.Services) error {
							out, err := callTasksModule[struct {
								Failed *int `json:"dispatch_failed"`
							}](s, context.Background(), "triage_promote", protocol.ProjectID{}, req)
							// Older hosts create the card but leave a dispatch request open.
							dispatchFailed = req["dispatch"] == true && (out.Failed == nil || *out.Failed > 0)
							return err
						}, func(err error) {
							d.busy = false
							if err != nil {
								d.problem = err.Error()
								win.promoteEditor.bump()
								return
							}
							closeDialog()
							if dispatchFailed {
								kit.Toast(c, kit.Failed, failed)
							}
						})
					})
				})
			})
		}, kit.DialogOptions{Close: closeDialog})
	})
}

func (v *intakeWindow) noticeAction(c *ui.Context, m service.InboxItem, can bool) {
	if m.SourceStart() && m.State == service.InboxOpen {
		busy := ui.NewSignal(false)
		finish := intakeCompletion(c)
		run := func(action string) {
			if busy.Peek() {
				return
			}
			busy.Set(true)
			req := map[string]any{"id": m.ID}
			if action == "source_start" {
				req["locale"] = c.Locale()
			}
			v.b.runAsyncMutation(c, func(s view.Services) error {
				_, err := callTasksModule[json.RawMessage](s, context.Background(), action, m.Project, req)
				return err
			}, func(err error) { busy.Set(false); finish(err) })
		}
		ui.Dynamic(func() {
			kit.Secondary(c, i18n.T(c, "tasks_keep")).Key("keep").Disabled(!can || busy.Get()).OnClick(func() { run("inbox_resolve") })
			kit.PrimaryBusy(c, i18n.T(c, "tasks_dispatch"), !can || busy.Get(), busy.Get()).Key("start").OnClick(func() { run("source_start") })
		})
		return
	}
	action, key := "inbox_resolve", "tasks_queue_resolve"
	if m.State != service.InboxOpen {
		action, key = "inbox_reopen", "tasks_queue_reopen"
	}
	kit.Secondary(c, i18n.T(c, key)).Key(action).Disabled(!can).OnClick(func() {
		v.b.runAsyncMutation(c, func(s view.Services) error {
			_, err := callTasksModule[json.RawMessage](s, context.Background(), action, m.Project, map[string]any{"id": m.ID})
			return err
		}, intakeCompletion(c))
	})
}

func (b *boardView) copyWebhook(id, unavailable string) {
	s := b.getServices()
	if s.Post == nil || s.Async == nil || !b.canWriteTasks() {
		return
	}
	if !s.Async(func() {
		url, err := callTasksModule[string](s, context.Background(), "source_webhook_url", protocol.ProjectID{}, map[string]string{"id": id})
		if err != nil {
			b.postFailedToast(err.Error())
			return
		}
		s.Post(func(c *ui.Context) {
			if c != nil && url != "" && b.getServices().Node == s.Node && b.canWriteTasks() {
				c.WriteClipboard(url)
				kit.Toast(c, kit.Done, i18n.T(c, "tasks_hook_copied"))
			}
		})
	}) {
		b.postFailedToast(unavailable)
	}
}
