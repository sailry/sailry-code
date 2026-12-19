//go:build !mygo1

package desktop

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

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

func (b *boardView) contactPicker(c *ui.Context, value *string, locked bool) {
	label := i18n.T(c, "tasks_queue_owner")
	renderStackedField(c, "owner", label, true, func() {
		opts := b.contactOptions(c)
		if *value != "" && !slices.ContainsFunc(opts, func(o kit.SelectOption) bool { return o.Value == *value }) {
			meta, _ := b.executorInfo(*value)
			opts = append(opts, kit.SelectOption{Value: *value, Label: cmp.Or(meta.Name, i18n.T(c, "tasks_queue_configured"))})
		}
		kit.SelectField(c.Key("owner"), "intake-owner", value, kit.SelectProps{Label: label, Placeholder: i18n.T(c, "tasks_queue_choose_owner"), Options: opts, Disabled: locked})
	})
}

func projectPicker(c *ui.Context, label string, rows []projectNavRow, selected *[]protocol.ProjectID, fixed protocol.ProjectID, locked, required bool) {
	pal := theme.Of(c)
	renderStackedField(c, "scope", label, required, func() {
		if len(rows) == 0 && !required {
			return
		}
		if len(rows) == 0 {
			kit.SidebarEmptyRow(c, i18n.T(c, "tasks_subscription_project_needed"))
			return
		}
		ui.Scroll(c.Key("list")).FillWidth().Height(float32(min(len(rows), 4)*38 + 8)).Radius(pal.Radius).Background(pal.Secondary).Children(func() {
			ui.Column(c).FillWidth().Padding(4).Gap(2).Children(func() {
				for _, p := range rows {
					id := p.ProjectID
					checked := slices.Contains(*selected, id)
					line := ui.ButtonBase(c.Key(id.String())).Label(p.Name).FillWidth().Height(36).PaddingX(10).Gap(8).Radius(pal.Radius).AlignItems(ui.Center).Justify(ui.Start).Disabled(locked || fixed == id).Cursor(ui.CursorPointer)
					ink := pal.Foreground
					if checked {
						ink = pal.Primary
						line.Background(ink.Alpha(.1))
					} else if line.Hovered() {
						line.Background(pal.Hover)
					}
					line.OnClick(func() {
						if locked || id == fixed {
							return
						}
						if i := slices.Index(*selected, id); i >= 0 {
							*selected = slices.Delete(*selected, i, i+1)
						} else {
							*selected = append(*selected, id)
						}
					}).Children(func() {
						ui.Icon(c, icons.FileTreeFolderOpen).FontSize(17).TextColor(ink)
						ui.Text(c, p.Name).FontSize(kit.RowFont).TextColor(ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
						if checked {
							ui.Icon(c, icons.CircleCheck).FontSize(16).TextColor(ink)
						} else {
							ui.Box(c).Size(14, 14).Radius(4).Border(1, pal.MutedForeground)
						}
					})
				}
			})
		})
	})
}

type promotionKey struct{}

type promotion struct {
	open, busy, link                bool
	item                            service.TriageItem
	items                           []service.TriageItem
	owner, title, problem, existing string
	query                           string
	scope, selected                 []protocol.ProjectID
}

func promotionOf(c *ui.Context) *promotion {
	return ui.Local(c.Root(), promotionKey{}, func() promotion { return promotion{} })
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
	d := promotionOf(c)
	if !d.open {
		return
	}
	locked := d.busy || !b.canWriteTasks()
	closeDialog := func() {
		if !d.busy {
			d.open = false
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
	w, h := c.Size()
	open := true
	var linked *service.Item
	kit.Dialog(c.Key("promotion"), &open, func() {
		kit.DialogHeader(c, title)
		ui.Scroll(c.Key("choices")).MaxHeight(max(200, h-218)).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Gap(kit.FormFieldGap).Children(func() {
				if d.link {
					var opts []kit.SelectOption
					items := b.snapshot().Items
					query := strings.ToLower(strings.TrimSpace(d.query))
					for i := range items {
						it := &items[i]
						label := fmt.Sprintf("#T-%d  %s", it.ID, it.Title)
						if !slices.Contains(d.scope, it.Project) || it.Status == service.Cancelled || query != "" && !strings.Contains(strings.ToLower(label), query) {
							continue
						}
						key := fmt.Sprint(it.ID)
						opts = append(opts, kit.SelectOption{Value: key, Label: label})
						if key == d.existing {
							linked = it
						}
					}
					search := i18n.T(c, "tasks_queue_link_search")
					ui.SearchField(c.Key("task-search"), &d.query).Placeholder(search).Label(search).FillWidth()
					if len(opts) == 0 {
						kit.EmptyBox(c, "empty", i18n.T(c, "tasks_empty"))
					} else {
						kit.SelectField(c.Key("task"), "link-task", &d.existing, kit.SelectProps{Label: title, Placeholder: i18n.T(c, "tasks_queue_link_choose"), Options: opts, Disabled: locked})
					}
				} else {
					if len(d.items) == 1 {
						label := i18n.T(c, "tasks_queue_title")
						renderStackedField(c, "title", label, true, func() { ui.TextInput(c.Key("title"), &d.title).Label(label).FillWidth().Disabled(locked) })
					} else {
						ui.Text(c, i18n.T(c, "tasks_feedback_multi_create")).FillWidth().FontSize(kit.RowFont).TextColor(theme.Of(c).MutedForeground)
					}
					b.contactPicker(c, &d.owner, locked)
					rows := slices.DeleteFunc(b.availableProjects(), func(row projectNavRow) bool { return !slices.Contains(d.scope, row.ProjectID) })
					projectPicker(c, i18n.T(c, "tasks_queue_execute"), rows, &d.selected, protocol.ProjectID{}, locked, true)
					ui.Text(c, i18n.T(c, "tasks_queue_hint")).FontSize(kit.RowFont).TextColor(theme.Of(c).MutedForeground).FillWidth()
				}
				if d.problem != "" {
					ui.Text(c, d.problem).FontSize(kit.RowFont).TextColor(theme.Of(c).Danger).FillWidth()
				}
			})
		})
		kit.DialogFooter(c, func() {
			kit.Secondary(c.Key("cancel"), i18n.T(c, "tasks_charter_cancel")).Disabled(d.busy).OnClick(closeDialog)
			disabled := locked || d.link && linked == nil || !d.link && (len(d.items) == 1 && strings.TrimSpace(d.title) == "" || d.owner == "" || len(d.selected) == 0)
			kit.PrimaryBusy(c.Key("submit"), submit, disabled, d.busy).OnClick(func() {
				if disabled {
					return
				}
				d.busy = true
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
				b.runAsyncMutation(func(s view.Services) error {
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
						return
					}
					closeDialog()
					if dispatchFailed {
						b.postFailedToast(failed)
					}
				})
			})
		})
	}, kit.DialogOptions{Close: closeDialog}).Width(min(526, w-40)).Label(title)
	if !open {
		closeDialog()
	}
}

func (v *intakeWindow) noticeAction(c *ui.Context, m service.InboxItem, can bool) {
	if m.SourceStart() && m.State == service.InboxOpen {
		busy := ui.Local(c.Root(), "source-dispatch", func() bool { return false })
		run := func(action string) {
			if *busy {
				return
			}
			*busy = true
			req := map[string]any{"id": m.ID}
			if action == "source_start" {
				req["locale"] = c.Locale()
			}
			v.b.runAsyncMutation(func(s view.Services) error {
				_, err := callTasksModule[json.RawMessage](s, context.Background(), action, m.Project, req)
				return err
			}, func(err error) { *busy = false; v.b.intakeResult(err) })
		}
		kit.Secondary(c.Key("keep"), i18n.T(c, "tasks_keep")).Disabled(!can || *busy).OnClick(func() { run("inbox_resolve") })
		kit.PrimaryBusy(c.Key("start"), i18n.T(c, "tasks_dispatch"), !can || *busy, *busy).OnClick(func() { run("source_start") })
		return
	}
	action, key := "inbox_resolve", "tasks_queue_resolve"
	if m.State != service.InboxOpen {
		action, key = "inbox_reopen", "tasks_queue_reopen"
	}
	kit.Secondary(c.Key(action), i18n.T(c, key)).Disabled(!can).OnClick(func() {
		v.b.runAsyncMutation(func(s view.Services) error {
			_, err := callTasksModule[json.RawMessage](s, context.Background(), action, m.Project, map[string]any{"id": m.ID})
			return err
		}, v.b.intakeResult)
	})
}

func (b *boardView) copyWebhook(id, unavailable string) {
	s := b.getServices()
	if s.Post == nil || s.Async == nil {
		return
	}
	if !s.Async(func() {
		url, err := callTasksModule[string](s, context.Background(), "source_webhook_url", protocol.ProjectID{}, map[string]string{"id": id})
		if err != nil {
			b.intakeResult(err)
			return
		}
		s.Post(func(c *ui.Context) {
			if c != nil && url != "" {
				c.WriteClipboard(url)
				kit.Toast(c, kit.Done, i18n.T(c, "tasks_hook_copied"))
			}
		})
	}) {
		b.postFailedToast(unavailable)
	}
}
