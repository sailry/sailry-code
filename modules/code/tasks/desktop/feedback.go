package desktop

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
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

func feedbackFor(c *ui.Context, scope string) *feedbackSelection {
	w := windowFor(c)
	if w.feedback[scope] == nil {
		w.feedback[scope] = &feedbackSelection{contact: scopeContactKey(scope)}
	}
	return w.feedback[scope]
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
		windowFor(c).feedbackChanged.bump()
		app.Panel.Show(native.PanelTab{Kind: panelKindFeedback})
		app.PanelOpen = true
		app.Notify()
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
		app.Notify()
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
	ui.Box().Style(style.Width(13), style.Height(13), style.Radius(7), style.BorderWidth(1), style.BorderColor(tone), style.Align(style.Center), style.Justify(style.Center)).Children(func() { ui.Box().Style(style.Width(3), style.Height(3), style.Radius(2), style.Background(tone)) })
}

func (b *boardView) issueRow(c *ui.Context, item service.TriageItem, open func()) {
	pal := theme.Of(c)
	row := ui.ButtonBase().Key(item.ID).Style(style.Width(style.Fill), style.Padding(7, 8), style.Gap(8), style.Radius(pal.Radius)).Label(item.Title).Style(style.Cursor(style.CursorPointer)).OnClick(open)
	row.Style(style.Hover(style.Background(pal.Hover)))
	row.Children(func() {
		issueMark(c)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Row().Key("heading").Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Text(item.Title).Style(style.Grow(1), style.MinWidth(0), style.FontSize(kit.RowFont), style.TextColor(pal.Foreground), style.SingleLine(true), style.Ellipsis("…"))
				if item.UpdatedAt > 0 {
					ui.Text(i18n.Ago(c, time.UnixMilli(item.UpdatedAt), time.Now())).Style(style.FontSize(kit.RowFont), style.TextColor(pal.SecondaryInk()), style.SingleLine(true))
				}
			})
			if caption := cmp.Or(b.issueCaption(item), item.Author, item.Ref.Provider); caption != "" {
				ui.Text(caption).Style(style.Width(style.Fill), style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground), style.SingleLine(true), style.Ellipsis("…"))
			}
		})
	})
}

func renderFeedbackPanel(c *ui.Context, b *boardView, sel *feedbackSelection) {
	renderPromotion(c, b)
	projection := b.observe(c)
	w := mountTaskWindow(c)
	doc := newFeedbackDocument()
	ui.Dynamic(func() {
		projection.data.read()
		w.feedbackChanged.read()
		pal := theme.Of(c)
		items := b.openIssues(sel.contact, sel.project)
		if len(items) == 0 {
			sel.item = 0
			doc.reset()
			ui.Column().Key("empty").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(12)).Children(func() {
				ui.Box().Key("mark").Style(style.Width(48), style.Height(48), style.Radius(pal.RadiusLg), style.Background(pal.Secondary), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Icon(icons.Inbox).Style(style.FontSize(24), style.TextColor(pal.MutedForeground))
				})
				ui.Text(i18n.T(c, "tasks_feedback_empty")).Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground))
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
		ui.Column().Key("feedback").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0)).Children(func() {
			// Match the right hover inset to the space above each 32 DIP button.
			ui.Row().Key("toolbar").Style(style.Width(style.Fill), style.Height(44), style.Padding(0, 6, 0, kit.PanelInset), style.Shrink(0), style.Gap(6), style.Align(style.Center)).Children(func() {
				mark := icons.Brand(current.Ref.Provider)
				if mark == nil {
					mark = icons.Inbox
				}
				ui.Icon(mark).Style(style.FontSize(16), style.TextColor(pal.SecondaryInk()), style.Shrink(0))
				caption := cmp.Or(b.issueCaption(current), current.Ref.Provider, i18n.T(c, "tasks_feedback_title"))
				source := ui.Text(caption).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(kit.RowFont), style.TextColor(pal.SecondaryInk()))
				if current.Ref.Provider != "" && caption != current.Ref.Provider {
					kit.Tooltip(c, source, current.Ref.Provider+"  "+caption)
				}
				renderFeedbackActions(c, b, current)
			})
			ui.ScrollView().Key(*sel).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
				ui.Column().Key("body").Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(4, kit.PanelInset, 16, kit.PanelInset), style.Gap(12)).Children(func() {
					doc.detail(c, b, current)
					if len(items) == 1 {
						return
					}
					ui.Box().Key("divider").Style(style.Width(style.Fill), style.Height(1), style.Background(pal.WorkspaceBorder()), style.Margin(4, 0, 0, 0))
					ui.Column().Key("others").Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(i18n.T(c, "tasks_feedback_other")).Style(style.FontSize(kit.RowFont), style.TextColor(pal.SecondaryInk()), style.Margin(0, 0, 4, 0))
						for i, item := range items {
							if i != idx {
								b.issueRow(c, item, func() { sel.item = item.ID; w.feedbackChanged.bump() })
							}
						}
					})
				})
			})
		})
	})
}

func (d *feedbackDocument) detail(c *ui.Context, b *boardView, item service.TriageItem) {
	pal := theme.Of(c)
	ui.Column().Key("heading").Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6)).Children(func() {
		ui.Text(item.Title).Style(style.Width(style.Fill), style.FontSize(kit.DialogTitleFont), style.TextColor(pal.Foreground), style.LineHeight(1.45))
		ui.Row().Key("meta").Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(6)).Children(func() {
			issueMark(c)
			ui.Text(i18n.T(c, "tasks_feedback_pending")).Style(style.FontSize(kit.RowFont), style.TextColor(pal.Success), style.SingleLine(true), style.Shrink(0))
			if item.Author != "" {
				ui.Text(item.Author).Style(style.Margin(0, 0, 0, 6), style.FontSize(kit.RowFont), style.TextColor(pal.SecondaryInk()), style.SingleLine(true), style.MinWidth(0), style.Ellipsis("…"), style.Grow(1))
			} else {
				ui.Spacer()
			}
			if item.UpdatedAt > 0 {
				ui.Text(i18n.Ago(c, time.UnixMilli(item.UpdatedAt), time.Now())).Style(style.SingleLine(true), style.FontSize(kit.RowFont), style.TextColor(pal.SecondaryInk()), style.Shrink(0))
			}
		})
	})
	d.render(c, b, item, nil)
}

func renderFeedbackActions(c *ui.Context, b *boardView, item service.TriageItem) {
	actions := ui.Row().Key("actions").Style(style.Gap(2), style.Shrink(0), style.Align(style.Center))
	busy := ui.NewSignal(false)
	projection := b.observe(c)
	locked := func() bool { projection.access.read(); return busy.Get() || !b.canWriteTasks() }
	actions.Children(func() {
		kit.IconButton(c, icons.Tasks, i18n.T(c, "tasks_feedback_promote"), 32, false).Key("promote").Disabled(locked).OnClick(func() { b.beginPromotion(c, item, false) })
		kit.IconButton(c, icons.CircleX, i18n.T(c, "tasks_feedback_dismiss"), 32, false).Key("dismiss").Disabled(locked).OnClick(func() {
			busy.Set(true)
			b.dismissTriage(c, item.Project, item.ID, func(err error) {
				busy.Set(false)
				if err != nil {
					kit.Toast(c, kit.Failed, err.Error())
				}
			})
		})
	})
}

// The panel owns one request across unrelated board updates. A selection
// change or unmount retires it, including any result waiting on the UI queue.
type feedbackDocument struct {
	node       protocol.NodeID
	binding    uint64
	item       service.TriageItem
	data       *ui.Signal[*feedbackResult]
	cancel     context.CancelFunc
	stopRetry  func()
	retryAfter time.Time
}

type feedbackResult struct {
	Detail  service.TriageDetail `json:"detail"`
	Warning string               `json:"warning"`
}

func newFeedbackDocument() *feedbackDocument {
	d := &feedbackDocument{}
	ui.OnCleanup(d.reset)
	return d
}

func (d *feedbackDocument) reset() {
	if d.cancel != nil {
		d.cancel()
	}
	if d.stopRetry != nil {
		d.stopRetry()
	}
	*d = feedbackDocument{}
}

func (d *feedbackDocument) load(c *ui.Context, b *boardView, item service.TriageItem) *ui.Signal[*feedbackResult] {
	services, binding := b.boundServices()
	old := d.item
	same := d.data != nil && d.binding == binding && d.node == services.Node && old.Project == item.Project && old.SourceID == item.SourceID &&
		old.ID == item.ID && old.UpdatedSeq == item.UpdatedSeq && old.UpdatedAt == item.UpdatedAt
	if same {
		if d.retryAfter.IsZero() || c.Now().Before(d.retryAfter) {
			return d.data
		}
		d.retryAfter = time.Time{}
	} else {
		d.reset()
		d.binding, d.item = binding, item
		d.data = ui.NewSignal(&feedbackResult{Detail: service.FallbackTriageDetail(item)})
	}
	d.request(c, b, services, !same)
	return d.data
}

func (d *feedbackDocument) request(c *ui.Context, b *boardView, services view.Services, retry bool) {
	// The first retry may resolve a previously unbound node.
	d.node = services.Node
	data, item, binding := d.data, d.item, d.binding
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	d.cancel = cancel
	complete := func(full feedbackResult, err error) {
		c.Post(func() {
			defer cancel()
			if d.data != data || binding != b.bindingID() || ctx.Err() == context.Canceled {
				return
			}
			if ctx.Err() != nil {
				err = ctx.Err()
			}
			if err == nil && full.Detail.ItemID == item.ID {
				data.Set(&full)
				return
			}
			// Retry once even if the board stays unchanged. Further attempts
			// require a later refresh and are rate-limited for this selection.
			if retry {
				d.stopRetry = c.After(time.Second, func() {
					current, currentBinding := b.boundServices()
					if d.data == data && binding == currentBinding {
						d.stopRetry = nil
						d.request(c, b, current, false)
					}
				})
			} else {
				d.retryAfter = c.Now().Add(3 * time.Second)
			}
			fallback := feedbackResult{Detail: service.FallbackTriageDetail(item)}
			if err != nil {
				fallback.Warning = err.Error()
			}
			data.Set(&fallback)
		})
	}
	if services.Async == nil || services.Execute == nil || services.Prepare == nil || !services.Async(func() {
		if ctx.Err() == context.Canceled || binding != b.bindingID() {
			cancel()
			return
		}
		if err := ctx.Err(); err != nil {
			complete(feedbackResult{}, err)
			return
		}
		full, err := callTasksModule[feedbackResult](services, ctx, "triage_detail", item.Project, sourceInput(item.Project, map[string]any{"id": item.ID}))
		complete(full, err)
	}) {
		complete(feedbackResult{}, fmt.Errorf("tasks service unavailable"))
	}
}

func (d *feedbackDocument) render(c *ui.Context, b *boardView, item service.TriageItem, metadata func()) {
	data := d.load(c, b, item)
	block := ui.Column().Key(item.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(10))
	pal := theme.Of(c)
	block.Children(func() {
		ui.Dynamic(func() {
			value := data.Get()
			detail := value.Detail
			var longBody string
			if body := strings.TrimSpace(detail.BodyMarkdown); body != "" && body != strings.TrimSpace(item.Title) {
				if strings.Count(body, "\n") >= 6 || utf8.RuneCountInString(body) > 350 || strings.Contains(body, "```") {
					preview := taskRecordPreviewLine(body)
					if preview != "" && preview != item.Title {
						ui.Text(preview).Style(style.Width(style.Fill), style.MaxLines(2), style.Ellipsis("…"), style.FontSize(kit.RowFont))
					}
					longBody = body
				} else {
					kit.Markdown(c, body, kit.MarkdownProps{Variant: kit.MarkdownChat}).Key("body").Style(style.Width(style.Fill))
				}
			}
			renderFeedbackFacts(c, detail)
			if metadata != nil {
				if len(detail.Facts) > 0 {
					ui.Box().Key("metadata-rule").Style(style.Width(style.Fill), style.Height(1), style.Shrink(0), style.Background(pal.Separator()))
				}
				metadata()
			}
			if longBody != "" {
				feedbackSection(c, service.TriageDetailSection{ID: "body", Markdown: longBody})
			}
			for _, section := range detail.Sections {
				feedbackSection(c, section)
			}
			if warning := strings.TrimSpace(value.Warning); warning != "" {
				hint := ui.Text(i18n.T(c, "tasks_feedback_detail_unavailable")).Style(style.Width(style.Fill), style.FontSize(kit.RowFont), style.TextColor(pal.SecondaryInk()))
				kit.Tooltip(c, hint, warning)
			}
		})
	})
}

func feedbackMeta(parts ...string) []string {
	fields := parts[:0]
	for _, part := range parts {
		if value := strings.TrimSpace(part); value != "" {
			fields = append(fields, value)
		}
	}
	return fields
}

// Keep identifiers and counts separate so truncation never cuts a rule in half.
func feedbackMetaRow(c *ui.Context, fields []string, compact bool) {
	if len(fields) == 0 {
		return
	}
	p := theme.Of(c)
	row := ui.Row().Style(style.MinWidth(0), style.Align(style.Center), style.Gap(10))
	if compact {
		row.Style(style.Grow(1), style.Basis(0))
	} else {
		row.Style(style.Width(style.Fill), style.Wrap(true))
	}
	row.Children(func() {
		for i, field := range fields {
			// Keep each separator with its label when the detail pane wraps.
			cell := ui.Row().Key(i).Style(style.MinWidth(0), style.Gap(10), style.Align(style.Center))
			if compact && i == 0 && len(fields) == 3 {
				cell.Style(style.MaxWidth(style.Percent(30)))
			}
			cell.Children(func() {
				if i > 0 {
					ui.Box().Style(style.Width(1), style.Height(13), style.Shrink(0), style.Background(p.Input))
				}
				label := ui.Text(field).Style(style.FontSize(kit.RowFont), style.TextColor(p.MutedForeground), style.MinWidth(0), style.FontFeatures("tnum"))
				if compact {
					label.Style(style.SingleLine(true), style.Ellipsis("…"))
					kit.Tooltip(c, label, field)
				}
			})
		}
	})
}

// Only convert timestamps with an explicit zone. Unstructured source text
// and dates without a time zone must not acquire an assumed offset.
func feedbackTime(raw string, zone *time.Location, layout string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	for _, format := range []string{time.RFC3339, "2006-01-02 15:04 UTC", "2006-01-02 15:04:05 UTC"} {
		if stamp, err := time.Parse(format, value); err == nil {
			return stamp.In(zone).Format(layout)
		}
	}
	return raw
}

// Keep the searchable description intact and only shorten the list caption.
func feedbackPreview(c *ui.Context, item service.TriageItem, source string) []string {
	ref := strings.TrimSpace(item.Ref.Key)
	summary := service.FallbackTriageDetail(item)
	for _, fact := range summary.Facts {
		if fact.Label == "Events" {
			return feedbackMeta(source, ref, i18n.T(c, "tasks_feedback_events", "count", fact.Value))
		}
	}
	line := taskRecordPreviewLine(summary.BodyMarkdown)
	if line == item.Title || strings.HasPrefix(line, "{") || strings.HasPrefix(line, "Location:") {
		line = ""
	}
	if utf8.RuneCountInString(line) > 72 {
		line = string([]rune(line)[:72]) + "…"
	}
	return feedbackMeta(source, ref, line)
}

func feedbackField(c *ui.Context, label string, values ...string) {
	fields := feedbackMeta(values...)
	if len(fields) == 0 {
		return
	}
	p := theme.Of(c)
	ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(10), style.Align(style.Start)).Children(func() {
		ui.Text(label).Style(style.Width(78), style.FontSize(kit.RowFont), style.TextColor(p.MutedForeground))
		if len(fields) == 1 {
			ui.Text(fields[0]).Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.FontSize(kit.RowFont), style.TextColor(p.Foreground))
		} else {
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() { feedbackMetaRow(c, fields, false) })
		}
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
		ui.Row().Key("impact").Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true), style.Align(style.Center), style.Gap(8)).Children(func() {
			for _, tag := range tags {
				ink := p.MutedForeground
				switch strings.ToLower(tag.Value) {
				case "error", "fatal", "critical":
					ink = p.Danger
				case "warning", "high":
					ink = p.Warning
				}
				label := i18n.T(c, factLabels[tag.Label]) + " " + tag.Value
				kit.Tag(c, label).Style(style.TextColor(ink), style.Background(ink.Alpha(.09)))
			}
			if len(counts) > 0 {
				ui.Column().Key("counts").Style(style.MinWidth(0)).Children(func() { feedbackMetaRow(c, counts, false) })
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
		feedbackField(c, label, feedbackTime(f.Value, time.Local, "2006-01-02 15:04"), feedbackTime(f.SubValue, time.Local, "2006-01-02 15:04"))
	}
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
	section := ui.Column().Key(s.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6))
	open := ui.NewSignal(len(s.Frames) > 0 || s.Kind == service.TriageDetailSectionMarkdown && utf8.RuneCountInString(s.Markdown) < 240)
	section.Children(func() {
		ui.Box().Key("rule").Style(style.Width(style.Fill), style.Height(1), style.Shrink(0), style.Background(p.Separator()))
		label := heading
		if count > 0 {
			label = fmt.Sprintf("%s (%d)", heading, count)
		}
		kit.InspectorButton(c, label).Key("toggle").Style(style.MinHeight(38)).Expanded(open).OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
			icon := func() *ui.SVG {
				if open.Get() {
					return icons.ChevronDown
				}
				return icons.ChevronRight
			}
			ui.Icon(icon).Style(style.FontSize(14), style.TextColor(p.MutedForeground))
			ui.Text(heading).Style(style.FontSize(kit.RowFont), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
			if count > 0 {
				kit.Tag(c, fmt.Sprint(count)).Style(style.Shrink(0))
			}
		})
		ui.Dynamic(func() {
			if !open.Get() {
				return
			}
			text := func(value string) {
				if value != "" {
					ui.Text(value).Style(style.Width(style.Fill), style.FontSize(kit.RowFont), style.LineHeight(1.45), style.TextColor(p.MutedForeground))
				}
			}
			markdown := func(value string) {
				if value != "" {
					kit.Markdown(c, value, kit.MarkdownProps{Variant: kit.MarkdownChat}).Style(style.Width(style.Fill))
				}
			}
			markdown(s.Markdown)
			// Structured frames and the raw code are alternate representations.
			if len(s.Frames) == 0 {
				text(s.Code)
			} else {
				feedbackStack(c, s.Frames)
			}
			for _, pair := range s.Items {
				feedbackField(c, pair.Key, feedbackTime(pair.Value, time.Local, "2006-01-02 15:04"))
			}
			for _, event := range s.Events {
				var repeats string
				if event.Folded > 1 {
					repeats = fmt.Sprintf("× %d", event.Folded)
				}
				feedbackMetaRow(c, feedbackMeta(event.Author, event.Kind, feedbackTime(event.Time, time.Local, "15:04"), event.Title, repeats), false)
				markdown(event.Body)
			}
		})
	})
}
