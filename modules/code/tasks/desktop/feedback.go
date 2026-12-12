package desktop

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type feedbackSelection struct {
	contact string
	project protocol.ProjectID
	item    uint64
}

type feedbackKey string

func feedbackFor(c *ui.Context, scope string) *feedbackSelection {
	return ui.Local(c.Root(), feedbackKey(scope), func() feedbackSelection { return feedbackSelection{contact: scopeContactKey(scope)} })
}

func (r *taskLinkRouter) openProjectFeedback(project protocol.ProjectID) {
	r.openFeedback(nil, feedbackSelection{project: project})
}

func (r *taskLinkRouter) openFeedback(c *ui.Context, sel feedbackSelection) {
	if r == nil || r.bv == nil {
		return
	}
	app := r.activeApp()
	if c != nil && app != nil && isBotChatPanelScope(app.Panel) && app.Panel.RegisteredResource(panelKindFeedback) && scopeContactKey(app.Panel.Scope) == sel.contact {
		*feedbackFor(c, app.Panel.Scope) = sel
		app.Panel.Show(native.PanelTab{Kind: panelKindFeedback})
		app.PanelOpen = true
		return
	}
	services := r.bv.getServices()
	if services.OpenPanelTab != nil {
		title := cmp.Or(r.bv.projectName(sel.project), "Feedback")
		kind, key := string(panelKindFeedback), "feedback:"+cmp.Or(sel.contact, sel.project.String())
		if c != nil {
			title = i18n.T(c, "tasks_project_feedback")
		}
		services.OpenPanelTab(view.PanelTabSpec{
			Kind: kind, Key: key, Title: title, Icon: icons.Inbox,
			Render: func(c *ui.Context) { renderFeedbackPanel(c, r.bv, &sel) },
		})
		return
	}
	if app != nil && app.Panel != nil {
		app.Panel.Show(native.PanelTab{Kind: panelKindFeedback, ID: sel.project.String()})
		app.PanelOpen = true
	}
}

func (b *boardView) openIssues(contact string, project protocol.ProjectID) []service.TriageItem {
	st := b.snapshot()
	owners := make(map[protocol.ProjectID]string, len(st.Charters))
	for _, ch := range st.Charters {
		owners[ch.Project] = service.NormalizeContactKey(ch.Lead)
	}
	contacts := make(map[string]string)
	for _, src := range st.Sources {
		if src.Kind.Polled() {
			contacts[src.ID] = src.SubscriptionContact
		}
	}
	var items []service.TriageItem
	for _, item := range st.TriageItems {
		if item.Status != service.TriageOpen || project != (protocol.ProjectID{}) && item.Project != project || contact != "" && cmp.Or(item.SubscriptionContact, contacts[item.SourceID], owners[item.Project]) != contact {
			continue
		}
		items = append(items, item)
	}
	slices.SortStableFunc(items, func(a, b service.TriageItem) int { return cmp.Compare(b.UpdatedAt, a.UpdatedAt) })
	return items
}

func (b *boardView) issueCaption(item service.TriageItem) string {
	label := b.projectName(item.Project)
	if ref := cmp.Or(item.Ref.Key, item.Ref.ID); ref != "" {
		label += "  #" + strings.TrimPrefix(ref, "#")
	}
	return strings.TrimSpace(label)
}

func issueMark(c *ui.Context) {
	tone := theme.Of(c).Success
	ui.Box(c).Size(13, 13).Radius(7).Border(1, tone).Center().Children(func() { ui.Box(c).Size(3, 3).Radius(2).Background(tone) })
}

func (b *boardView) issueRow(c *ui.Context, item service.TriageItem, open func()) {
	pal := theme.Of(c)
	row := ui.ButtonBase(c.Key(item.ID)).FillWidth().Padding(7, 8).Gap(8).Radius(pal.Radius).Label(item.Title).Cursor(ui.CursorPointer).OnClick(open)
	if row.Hovered() {
		row.Background(pal.Hover)
	}
	row.Children(func() {
		issueMark(c)
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Row(c.Key("heading")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, item.Title).Grow(1).MinWidth(0).FontSize(kit.RowFont).TextColor(pal.Foreground).SingleLine().Ellipsis("…")
				if item.UpdatedAt > 0 {
					ui.Text(c, i18n.Ago(c, time.UnixMilli(item.UpdatedAt), time.Now())).FontSize(kit.CaptionFont).TextColor(pal.SecondaryInk()).SingleLine()
				}
			})
			ui.Text(c, b.issueCaption(item)).FillWidth().FontSize(kit.RowFont).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…")
		})
	})
}

func renderFeedbackPanel(c *ui.Context, b *boardView, sel *feedbackSelection) {
	pal := theme.Of(c)
	items := b.openIssues(sel.contact, sel.project)
	if len(items) == 0 {
		sel.item = 0
		ui.Column(c.Key("empty")).Fill().Center().Gap(12).Children(func() {
			ui.Box(c.Key("mark")).Size(48, 48).Radius(pal.RadiusLg).Background(pal.Secondary).Center().Children(func() {
				ui.Icon(c, icons.Inbox).FontSize(24).TextColor(pal.MutedForeground)
			})
			ui.Text(c, i18n.T(c, "tasks_feedback_empty")).FontSize(kit.RowFont).TextColor(pal.MutedForeground)
		})
		return
	}
	idx := slices.IndexFunc(items, func(it service.TriageItem) bool { return it.ID == sel.item })
	if idx < 0 {
		sel.item = 0
	}
	// The shell supplies the outer gutter. Pin the selected issue above the list.
	ui.Scroll(c.Key(*sel)).Fill().Children(func() {
		ui.Column(c.Key("body")).FillWidth().MinWidth(0).Padding(12, 0, 16, 0).Gap(12).Children(func() {
			if idx >= 0 {
				renderFeedbackDetail(c, b, items[idx])
				if len(items) > 1 {
					ui.Text(c, i18n.T(c, "tasks_feedback_other")).FontSize(kit.RowFont).TextColor(pal.MutedForeground)
				}
			}
			for i, item := range items {
				if i == idx {
					continue
				}
				ui.Column(c.Key(item.ID)).FillWidth().MinWidth(0).Padding(12).Gap(10).Radius(pal.RadiusLg).Background(pal.Foreground.Alpha(0.03)).Border(1, pal.Border).Children(func() {
					ui.ButtonBase(c.Key("summary")).Label(item.Title).FillWidth().MinWidth(0).Cursor(ui.CursorPointer).OnClick(func() { sel.item = item.ID }).Children(func() {
						ui.Column(c).FillWidth().MinWidth(0).Gap(6).Children(func() {
							ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
								issueMark(c)
								ui.Text(c, b.issueCaption(item)).FontSize(kit.RowFont).TextColor(pal.MutedForeground).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
								ui.Icon(c, icons.ChevronRight).FontSize(14).TextColor(pal.SecondaryInk())
							})
							ui.Text(c, item.Title).FillWidth().FontSize(kit.RowFont).TextColor(pal.Foreground)
							if item.Summary != "" {
								ui.Text(c, item.Summary).FillWidth().FontSize(kit.RowFont).LineHeight(1.55).TextColor(pal.MutedForeground).MaxLines(3).Ellipsis("…")
							}
						})
					})
					renderFeedbackActions(c, b, item)
				})
			}
		})
	})
}

func renderFeedbackDetail(c *ui.Context, b *boardView, item service.TriageItem) {
	pal := theme.Of(c)
	ui.Row(c.Key("meta")).FillWidth().Gap(7).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icons.Folder).FontSize(16).TextColor(pal.MutedForeground)
		ui.Text(c, b.projectName(item.Project)).FontSize(kit.RowFont).TextColor(pal.MutedForeground).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
		ref := item.Ref.Provider
		if id := cmp.Or(item.Ref.Key, item.Ref.ID); id != "" {
			ref += " #" + strings.TrimPrefix(id, "#")
		}
		ui.Text(c, ref).MaxWidth(160).SingleLine().Ellipsis("…").FontSize(kit.RowFont).TextColor(pal.MutedForeground)
	})
	ui.Text(c, item.Title).FillWidth().FontSize(kit.DialogTitleFont).TextColor(pal.Foreground)
	ui.Row(c.Key("status")).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		issueMark(c)
		ui.Text(c, i18n.T(c, "tasks_feedback_pending")).FontSize(kit.RowFont).TextColor(pal.Success)
		ui.Spacer(c)
		if item.UpdatedAt > 0 {
			ui.Text(c, i18n.Ago(c, time.UnixMilli(item.UpdatedAt), time.Now())).FontSize(kit.CaptionFont).TextColor(pal.SecondaryInk())
		}
	})
	if item.Author != "" {
		ui.Text(c, item.Author).FontSize(kit.RowFont).TextColor(pal.MutedForeground)
	}
	renderFeedbackBody(c, b.getServices(), item)
	renderFeedbackActions(c, b, item)
}

func renderFeedbackActions(c *ui.Context, b *boardView, item service.TriageItem) {
	actions := ui.Row(c.Key("actions")).FillWidth().Gap(8).Wrap()
	busy := ui.Local(actions, "saving", func() bool { return false })
	done := func(err error) {
		*busy = false
		if err != nil {
			b.postFailedToast(err.Error())
		}
	}
	actions.Children(func() {
		kit.PrimaryBusy(c.Key("promote"), i18n.T(c, "tasks_feedback_promote"), *busy, *busy).Grow(1).OnClick(func() { *busy = true; b.promoteTriage(item.Project, item.ID, done) })
		kit.Secondary(c.Key("dismiss"), i18n.T(c, "tasks_feedback_dismiss")).Disabled(*busy).OnClick(func() { *busy = true; b.dismissTriage(item.Project, item.ID, done) })
	})
}

// The command center only returns a short excerpt. Keep the detailed fetch
// local to this item and revision, including when selection changes in flight.
func renderFeedbackBody(c *ui.Context, services view.Services, item service.TriageItem) {
	type result struct {
		Detail  service.TriageDetail `json:"detail"`
		Warning string               `json:"warning"`
	}
	block := ui.Column(c.Key("feedback-content")).FillWidth().Gap(8)
	type version struct {
		project protocol.ProjectID
		id, seq uint64
		updated int64
	}
	data := ui.Local(block, version{item.Project, item.ID, item.UpdatedSeq, item.UpdatedAt}, func() *result {
		res := &result{Detail: service.FallbackTriageDetail(item)}
		if services.Async != nil && services.Post != nil && services.Execute != nil && services.Prepare != nil {
			services.Async(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				full, err := callTasksModule[result](services, ctx, "triage_detail", item.Project, map[string]any{"project": item.Project, "id": item.ID})
				services.Post(func(*ui.Context) {
					if err != nil {
						res.Warning = err.Error()
					} else if full.Detail.ItemID == item.ID {
						*res = full
					}
				})
			})
		}
		return res
	})
	pal := theme.Of(c)
	block.Children(func() {
		detail := (*data).Detail
		text := func(s string) {
			if strings.TrimSpace(s) != "" {
				ui.Text(c, s).FillWidth().FontSize(kit.RowFont).LineHeight(1.55).TextColor(pal.MutedForeground)
			}
		}
		markdown := func(s string) {
			if strings.TrimSpace(s) != "" {
				kit.Markdown(c, s, kit.MarkdownProps{Variant: kit.MarkdownChat}).FillWidth()
			}
		}
		markdown(detail.BodyMarkdown)
		for _, section := range detail.Sections {
			if section.Title != "" {
				ui.Text(c, section.Title).FillWidth().FontSize(kit.RowFont).TextColor(pal.Foreground)
			}
			markdown(section.Markdown)
			text(section.Code)
			for _, pair := range section.Items {
				text(pair.Key + "  " + pair.Value)
			}
			for _, frame := range section.Frames {
				text(cmp.Or(frame.Header, frame.Function) + "  " + frame.Location)
				text(frame.ContextLine)
			}
			for _, event := range section.Events {
				text(strings.TrimSpace(event.Author + "  " + event.Time + "  " + event.Title))
				markdown(event.Body)
			}
		}
		text((*data).Warning)
	})
}
