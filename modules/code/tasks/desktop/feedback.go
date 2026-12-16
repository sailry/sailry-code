package desktop

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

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
			Kind: kind, Key: key, Title: title, Icon: icons.Inbox, OwnsInset: true,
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
		if src.TaskSource() {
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
					ui.Text(c, i18n.Ago(c, time.UnixMilli(item.UpdatedAt), time.Now())).FontSize(kit.RowFont).TextColor(pal.SecondaryInk()).SingleLine()
				}
			})
			if caption := cmp.Or(b.issueCaption(item), item.Author, item.Ref.Provider); caption != "" {
				ui.Text(c, caption).FillWidth().FontSize(kit.RowFont).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…")
			}
		})
	})
}

func renderFeedbackPanel(c *ui.Context, b *boardView, sel *feedbackSelection) {
	renderPromotion(c, b)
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
		idx = 0
		sel.item = items[idx].ID
	}
	current := items[idx]
	// Keep actions above the scroll area so long descriptions never push them out of reach.
	ui.Column(c.Key("feedback")).Fill().MinWidth(0).Children(func() {
		// Match the right hover inset to the space above each 32 DIP button.
		ui.Row(c.Key("toolbar")).FillWidth().Height(44).Padding(0, 6, 0, kit.PanelInset).Shrink(0).Gap(6).AlignItems(ui.Center).Children(func() {
			mark := icons.Brand(current.Ref.Provider)
			if mark == nil {
				mark = icons.Inbox
			}
			ui.Icon(c, mark).FontSize(16).TextColor(pal.SecondaryInk()).Shrink(0)
			caption := cmp.Or(b.issueCaption(current), current.Ref.Provider, i18n.T(c, "tasks_feedback_title"))
			source := ui.Text(c, caption).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontSize(kit.RowFont).TextColor(pal.SecondaryInk())
			if current.Ref.Provider != "" && caption != current.Ref.Provider {
				kit.Tooltip(c, source, current.Ref.Provider+"  "+caption)
			}
			renderFeedbackActions(c, b, current)
		})
		ui.Scroll(c.Key(*sel)).FillWidth().Grow(1).MinHeight(0).Children(func() {
			ui.Column(c.Key("body")).FillWidth().MinWidth(0).Padding(4, kit.PanelInset, 16, kit.PanelInset).Gap(12).Children(func() {
				renderFeedbackDetail(c, b, current)
				if len(items) == 1 {
					return
				}
				ui.Box(c.Key("divider")).FillWidth().Height(1).Background(pal.WorkspaceBorder()).Margin(4, 0, 0, 0)
				ui.Column(c.Key("others")).FillWidth().MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, i18n.T(c, "tasks_feedback_other")).FontSize(kit.RowFont).TextColor(pal.SecondaryInk()).Margin(0, 0, 4, 0)
					for i, item := range items {
						if i != idx {
							b.issueRow(c, item, func() { sel.item = item.ID })
						}
					}
				})
			})
		})
	})
}

func renderFeedbackDetail(c *ui.Context, b *boardView, item service.TriageItem) {
	pal := theme.Of(c)
	ui.Column(c.Key("heading")).FillWidth().MinWidth(0).Gap(6).Children(func() {
		ui.Text(c, item.Title).FillWidth().FontSize(kit.DialogTitleFont).TextColor(pal.Foreground).LineHeight(1.45)
		ui.Row(c.Key("meta")).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(6).Children(func() {
			issueMark(c)
			ui.Text(c, i18n.T(c, "tasks_feedback_pending")).FontSize(kit.RowFont).TextColor(pal.Success).SingleLine().Shrink(0)
			if item.Author != "" {
				ui.Text(c, item.Author).Margin(0, 0, 0, 6).FontSize(kit.RowFont).TextColor(pal.SecondaryInk()).SingleLine().MinWidth(0).Ellipsis("…").Grow(1)
			} else {
				ui.Spacer(c)
			}
			if item.UpdatedAt > 0 {
				ui.Text(c, i18n.Ago(c, time.UnixMilli(item.UpdatedAt), time.Now())).SingleLine().FontSize(kit.RowFont).TextColor(pal.SecondaryInk()).Shrink(0)
			}
		})
	})
	renderFeedbackBody(c, b.getServices(), item)
}

func renderFeedbackActions(c *ui.Context, b *boardView, item service.TriageItem) {
	actions := ui.Row(c.Key("actions")).Gap(2).Shrink(0).AlignItems(ui.Center)
	busy := ui.Local(actions, "dismissing", func() bool { return false })
	locked := *busy || !b.canWriteTasks()
	actions.Children(func() {
		kit.IconButton(c.Key("promote"), icons.Tasks, i18n.T(c, "tasks_feedback_promote"), 32, false).Disabled(locked).OnClick(func() { b.beginPromotion(c, item, false) })
		kit.IconButton(c.Key("dismiss"), icons.CircleX, i18n.T(c, "tasks_feedback_dismiss"), 32, false).Disabled(locked).OnClick(func() {
			*busy = true
			b.dismissTriage(item.Project, item.ID, func(err error) {
				*busy = false
				if err != nil {
					b.postFailedToast(err.Error())
				}
			})
		})
	})
}

// The command center only returns a short excerpt. Keep the detailed fetch
// local to this item and revision, including when selection changes in flight.
func renderFeedbackBody(c *ui.Context, services view.Services, item service.TriageItem) {
	renderFeedbackDocument(c, services, item, nil)
}

func renderFeedbackDocument(c *ui.Context, services view.Services, item service.TriageItem, metadata func()) {
	type result struct {
		Detail  service.TriageDetail `json:"detail"`
		Warning string               `json:"warning"`
	}
	block := ui.Column(c.Key("feedback-content").Key(item.ID)).FillWidth().MinWidth(0).Gap(10)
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
				full, err := callTasksModule[result](services, ctx, "triage_detail", item.Project, sourceInput(item.Project, map[string]any{"id": item.ID}))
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
		var longBody string
		if body := strings.TrimSpace(detail.BodyMarkdown); body != "" && body != strings.TrimSpace(item.Title) {
			if strings.Count(body, "\n") >= 6 || utf8.RuneCountInString(body) > 350 || strings.Contains(body, "```") {
				preview := taskMarkdownPreview(body)
				if preview != "" && preview != item.Title {
					ui.Text(c, preview).FillWidth().MaxLines(2).Ellipsis("…").FontSize(kit.RowFont)
				}
				longBody = body
			} else {
				kit.Markdown(c.Key("body"), body, kit.MarkdownProps{Variant: kit.MarkdownChat}).FillWidth()
			}
		}
		renderFeedbackFacts(c, detail)
		if metadata != nil {
			metadata()
		}
		if longBody != "" {
			feedbackSection(c, service.TriageDetailSection{ID: "body", Markdown: longBody})
		}
		for i, section := range detail.Sections {
			feedbackSection(c.Key(i), section)
		}
		if warning := strings.TrimSpace((*data).Warning); warning != "" {
			hint := ui.Text(c, i18n.T(c, "tasks_feedback_detail_unavailable")).FillWidth().FontSize(kit.RowFont).TextColor(pal.SecondaryInk())
			kit.Tooltip(c, hint, warning)
		}
	})
}

// Keep the searchable description intact and only shorten the list caption.
func feedbackPreview(c *ui.Context, item service.TriageItem) string {
	ref := strings.TrimSpace(item.Ref.Key)
	summary := service.FallbackTriageDetail(item)
	for _, fact := range summary.Facts {
		if fact.Label == "Events" {
			return strings.TrimSpace(ref + "  " + i18n.T(c, "tasks_feedback_events", "count", fact.Value))
		}
	}
	line := taskMarkdownPreview(summary.BodyMarkdown)
	if line == item.Title || strings.HasPrefix(line, "{") || strings.HasPrefix(line, "Location:") {
		line = ""
	}
	if utf8.RuneCountInString(line) > 72 {
		line = string([]rune(line)[:72]) + "…"
	}
	return strings.TrimSpace(ref + "  " + line)
}

func feedbackField(c *ui.Context, label, value string) {
	if value == "" {
		return
	}
	p := theme.Of(c)
	ui.Row(c).FillWidth().MinWidth(0).Gap(10).AlignItems(ui.Start).Children(func() {
		ui.Text(c, label).Width(104).FontSize(kit.RowFont).TextColor(p.MutedForeground)
		ui.Text(c, value).Grow(1).Basis(0).MinWidth(0).FontSize(kit.RowFont).TextColor(p.Foreground)
	})
}

var factLabels = map[string]string{
	"Level": "tasks_feedback_level", "Priority": "tasks_feedback_priority", "Release": "tasks_feedback_release",
	"Platform": "tasks_feedback_platform", "Environment": "tasks_feedback_environment", "Location": "tasks_feedback_location",
	"OS": "tasks_feedback_os", "Status": "tasks_feedback_status", "Transaction": "tasks_feedback_transaction",
	"State": "tasks_feedback_status", "Reason": "tasks_detail_failure", "Comments": "tasks_feedback_comments",
	"Assignees": "tasks_feedback_assignees", "Milestone": "tasks_feedback_milestone", "Commit": "tasks_feedback_commit",
}

func renderFeedbackFacts(c *ui.Context, d service.TriageDetail) {
	p := theme.Of(c)
	var counts []string
	var fields, tags []service.TriageDetailFact
	for _, f := range d.Facts {
		if f.Value == "" {
			continue
		}
		switch f.Label {
		case "Events":
			counts = append(counts, i18n.T(c, "tasks_feedback_events", "count", f.Value))
		case "Users":
			counts = append(counts, i18n.T(c, "tasks_feedback_users", "count", f.Value))
		case "Level", "Priority":
			tags = append(tags, f)
		default:
			fields = append(fields, f)
		}
	}
	if len(counts)+len(tags) > 0 {
		ui.Row(c.Key("impact")).FillWidth().MinWidth(0).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
			for _, tag := range tags {
				ink := p.MutedForeground
				switch strings.ToLower(tag.Value) {
				case "error", "fatal", "critical":
					ink = p.Danger
				case "warning", "high":
					ink = p.Warning
				}
				label := i18n.T(c, factLabels[tag.Label]) + " " + tag.Value
				kit.Tag(c, label).TextColor(ink).Background(ink.Alpha(.09))
			}
			if len(counts) > 0 {
				ui.Text(c, strings.Join(counts, "    ")).FontSize(kit.RowFont).TextColor(p.MutedForeground)
			}
		})
	}
	if len(tags)+len(fields)+len(counts) == 0 {
		return
	}
	for _, f := range fields {
		label := f.Label
		if key := factLabels[f.Label]; key != "" {
			label = i18n.T(c, key)
		}
		feedbackField(c, label, strings.TrimSpace(f.Value+"  "+f.SubValue))
	}
	ui.Divider(c).FillWidth().Background(p.Separator())
}

var feedbackHeadings = map[string]string{
	"stacktrace": "tasks_feedback_stack", "context": "tasks_feedback_context", "request": "tasks_feedback_request",
	"breadcrumbs": "tasks_feedback_breadcrumbs", "comments": "tasks_feedback_comments", "jobs": "tasks_feedback_jobs", "body": "tasks_feedback_body",
}

func feedbackSection(c *ui.Context, s service.TriageDetailSection) {
	heading := cmp.Or(s.Title, i18n.T(c, "tasks_detail_sections"))
	if key := feedbackHeadings[s.ID]; key != "" {
		heading = i18n.T(c, key)
	}
	p := theme.Of(c)
	count := len(s.Items) + len(s.Events) + stackFrameCount(s.Frames)
	if count == 0 && strings.TrimSpace(s.Markdown) == "" && strings.TrimSpace(s.Code) == "" {
		return
	}
	section := ui.Column(c.Key(s.ID)).FillWidth().MinWidth(0).Gap(6)
	open := ui.Local(section, "expanded", func() bool {
		return s.Kind == service.TriageDetailSectionMarkdown && utf8.RuneCountInString(s.Markdown) < 240
	})
	section.Children(func() {
		ui.Divider(c).FillWidth().Background(p.Separator())
		label := heading
		if count > 0 {
			label = fmt.Sprintf("%s (%d)", heading, count)
		}
		kit.InspectorButton(c.Key("toggle"), label).Expanded(*open).OnClick(func() { *open = !*open }).Children(func() {
			icon := icons.ChevronRight
			if *open {
				icon = icons.ChevronDown
			}
			ui.Icon(c, icon).FontSize(14).TextColor(p.MutedForeground)
			ui.Text(c, heading).FontSize(kit.RowFont).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
			if count > 0 {
				kit.Tag(c, fmt.Sprint(count))
			}
		})
		if !*open {
			return
		}
		text := func(value string) {
			if value != "" {
				ui.Text(c, value).FillWidth().FontSize(kit.RowFont).LineHeight(1.45).TextColor(p.MutedForeground)
			}
		}
		markdown := func(value string) {
			if value != "" {
				kit.Markdown(c, value, kit.MarkdownProps{Variant: kit.MarkdownChat}).FillWidth()
			}
		}
		markdown(s.Markdown)
		// Structured frames and the raw code are alternate representations.
		if len(s.Frames) == 0 {
			text(s.Code)
		} else {
			feedbackStack(c.Key("stack"), s.Frames)
		}
		for _, pair := range s.Items {
			feedbackField(c, pair.Key, pair.Value)
		}
		for _, event := range s.Events {
			heading := strings.TrimSpace(strings.Join([]string{event.Author, event.Kind, event.Time, event.Title}, "  "))
			if event.Folded > 1 {
				heading += fmt.Sprintf("  × %d", event.Folded)
			}
			text(heading)
			markdown(event.Body)
		}
	})
}
