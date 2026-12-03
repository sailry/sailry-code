package desktop

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	projectFeedbackPanelKind                   = "assistant-feedback"
	feedbackPanelResourceKind native.PanelKind = "assistant-feedback"
	maxTriageDetailCache                       = 64
)

func feedbackPanelResource(router *assistantLinkRouter) native.PanelResource {
	return native.PanelResource{
		Kind:  feedbackPanelResourceKind,
		Label: "assistant_records_type_feedback",
		Icon:  icons.Inbox,
		Order: 30,
		Available: func(state *native.PanelState) bool {
			return strings.HasPrefix(state.Scope, "page/"+string(PageID)+"#chat/")
		},
		Open: func(state *native.PanelState) {
			state.Show(native.PanelTab{Kind: feedbackPanelResourceKind})
		},
		Render: func(c *ui.Context, _ *native.PanelState, _ native.PanelTab) {
			wb := router.activeWorkbench()
			if wb == nil {
				inspectorEmpty(c, i18n.T(c, "assistant_feedback_empty_all"))
				return
			}
			wb.renderProjectFeedbackPanel(c, protocol.ProjectID{}, wb.selected)
		},
	}
}

func registerFeedbackPanelResource(assembly *native.Assembly, router *assistantLinkRouter) {
	assembly.RegisterPanelResource(feedbackPanelResource(router))
}

type triageDetailKey struct {
	node     protocol.NodeID
	project  protocol.ProjectID
	id       uint64
	revision string
}

type triageDetailState struct {
	detail  service.TriageDetail
	warning string
	loading bool
	loaded  bool
	seq     uint64
}

type triageDetailPayload struct {
	Detail  service.TriageDetail `json:"detail"`
	Warning string               `json:"warning,omitempty"`
}

type feedbackPanelFilterState struct {
	project  protocol.ProjectID // zero = all projects
	status   string             // "" = open (default), "all", "promoted", "dismissed"
	provider string             // "" = all sources, else lowercase provider or source ID
	search   string
}

type feedbackProjectOption struct {
	id    protocol.ProjectID
	name  string
	count int
}

type feedbackSourceOption struct {
	key      string
	label    string
	provider string
	count    int
}

// openProjectFeedbackPanel opens (or focuses) a right-panel tab inside the
// current group chat listing a project's external feedback items, keeping the
// group conversation open on the left. Falls back to Records only when the host
// exposes no right-side panel.
func (p *workbench) openProjectFeedbackPanel(c *ui.Context, projectID protocol.ProjectID, contactKey string) bool {
	if projectID == (protocol.ProjectID{}) {
		return false
	}
	if p.services.OpenPanelTab == nil {
		p.showRecords("")
		p.recordsFeedbackProject = projectID
		return true
	}
	title := i18n.T(c, "assistant_records_type_feedback")
	if name := strings.TrimSpace(p.projectNameFor(projectID)); name != "" {
		title = name + " · " + title
	}
	tabKey := "feedback-list/" + projectID.String()
	spec := view.PanelTabSpec{
		Kind:  projectFeedbackPanelKind,
		Key:   tabKey,
		Title: title,
		Icon:  icons.Inbox,
		Render: func(c *ui.Context) {
			p.renderProjectFeedbackPanel(c, projectID, contactKey)
		},
		OnClose: func() {
			if p.openFeedbackTabs != nil {
				delete(p.openFeedbackTabs, tabKey)
			}
			p.deleteProjectTriageDetails(projectID)
		},
	}
	ok := p.services.OpenPanelTab(spec)
	if ok {
		if p.openFeedbackTabs == nil {
			p.openFeedbackTabs = make(map[string]bool)
		}
		p.openFeedbackTabs[tabKey] = true
		p.invalidate()
	}
	return ok
}

func (p *workbench) closeFeedbackTabs() {
	tabs := p.openFeedbackTabs
	p.openFeedbackTabs = nil
	for key := range tabs {
		if p.services.ClosePanelTab != nil {
			p.services.ClosePanelTab(projectFeedbackPanelKind, key)
		}
		if raw, ok := strings.CutPrefix(key, "feedback-list/"); ok {
			if pid, err := protocol.ParseProjectID(raw); err == nil {
				p.deleteProjectTriageDetails(pid)
			}
		}
	}
}

func (p *workbench) deleteProjectTriageDetails(projectID protocol.ProjectID) {
	if p.triageDetails == nil || projectID == (protocol.ProjectID{}) {
		return
	}
	for k := range p.triageDetails {
		if k.project == projectID && !p.recordTabs[fmt.Sprintf("feedback/%s/%d", projectID.String(), k.id)] {
			delete(p.triageDetails, k)
		}
	}
}

func feedbackProviderDisplayName(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "sentry":
		return "Sentry"
	case "github":
		return "GitHub"
	case "bitbucket":
		return "Bitbucket"
	case "gitee":
		return "Gitee"
	case "gitea":
		return "Gitea"
	case "rss", "atom":
		return "RSS"
	case "linear":
		return "Linear"
	case "jira":
		return "Jira"
	default:
		return strings.TrimSpace(provider)
	}
}

func (p *workbench) projectFeedbackProjects() []feedbackProjectOption {
	counts := map[protocol.ProjectID]int{}
	order := []protocol.ProjectID{}
	names := map[protocol.ProjectID]string{}
	add := func(id protocol.ProjectID, name string) {
		if id == (protocol.ProjectID{}) {
			return
		}
		if _, seen := counts[id]; !seen {
			counts[id] = 0
			order = append(order, id)
		}
		if names[id] == "" {
			if trimmed := strings.TrimSpace(name); trimmed != "" {
				names[id] = trimmed
			} else if resolved := strings.TrimSpace(p.projectNameFor(id)); resolved != "" {
				names[id] = resolved
			}
		}
	}
	for _, proj := range p.projection.CharterProjects {
		add(proj.ProjectID, proj.Name)
	}
	for _, src := range p.sources {
		if src.Kind.Polled() {
			add(src.Project, "")
		}
	}
	for _, it := range p.triage {
		add(it.Project, "")
		if it.Status == service.TriageOpen {
			counts[it.Project]++
		}
	}
	out := make([]feedbackProjectOption, 0, len(order))
	for _, id := range order {
		name := names[id]
		if name == "" {
			name = id.String()
		}
		out = append(out, feedbackProjectOption{id: id, name: name, count: counts[id]})
	}
	return out
}

func (p *workbench) projectFeedbackSources(projectID protocol.ProjectID) []feedbackSourceOption {
	counts := map[string]int{}
	order := []string{}
	add := func(prov string) {
		k := strings.ToLower(strings.TrimSpace(prov))
		if k == "" {
			return
		}
		if _, seen := counts[k]; !seen {
			counts[k] = 0
			order = append(order, k)
		}
	}
	for _, src := range p.sources {
		if (projectID != (protocol.ProjectID{}) && src.Project != projectID) || !src.Kind.Polled() {
			continue
		}
		switch src.Kind {
		case service.SourceKindSentryProject:
			add("sentry")
		case service.SourceKindGitHubRepo:
			add("github")
		case service.SourceKindBitbucketRepo:
			add("bitbucket")
		case service.SourceKindGiteeRepo:
			add("gitee")
		case service.SourceKindGiteaRepo:
			add("gitea")
		case service.SourceKindRSSFeed:
			add("rss")
		}
	}
	for _, it := range p.triage {
		if projectID != (protocol.ProjectID{}) && it.Project != projectID {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(it.Ref.Provider))
		if k == "" {
			continue
		}
		add(k)
		if it.Status == service.TriageOpen {
			counts[k]++
		}
	}
	out := make([]feedbackSourceOption, 0, len(order))
	for _, k := range order {
		out = append(out, feedbackSourceOption{
			key:      k,
			label:    feedbackProviderDisplayName(k),
			provider: k,
			count:    counts[k],
		})
	}
	return out
}

func (p *workbench) projectFeedbackItems(projectID protocol.ProjectID, statusFilter, providerFilter, query string) []service.TriageItem {
	q := strings.ToLower(strings.TrimSpace(query))
	prov := strings.ToLower(strings.TrimSpace(providerFilter))
	var out []service.TriageItem
	for _, it := range p.triage {
		if projectID != (protocol.ProjectID{}) && it.Project != projectID {
			continue
		}
		switch statusFilter {
		case "", "open":
			if it.Status != service.TriageOpen {
				continue
			}
		case "promoted":
			if it.Status != service.TriagePromoted {
				continue
			}
		case "dismissed":
			if it.Status != service.TriageDismissed {
				continue
			}
		case "all":
		}
		if prov != "" && strings.ToLower(strings.TrimSpace(it.Ref.Provider)) != prov {
			continue
		}
		if q != "" {
			hay := strings.ToLower(it.Title + " " + it.Ref.Key + " " + it.Ref.Provider + " " + it.Summary)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, it)
	}
	slices.SortFunc(out, func(a, b service.TriageItem) int {
		atA := cmp.Or(a.UpdatedAt, a.FirstSeenAt)
		atB := cmp.Or(b.UpdatedAt, b.FirstSeenAt)
		return cmp.Or(cmp.Compare(atB, atA), cmp.Compare(b.ID, a.ID))
	})
	return out
}

func (p *workbench) handoffTriageItem(c *ui.Context, project protocol.ProjectID, id uint64) {
	if !p.projection.CanWrite || project == (protocol.ProjectID{}) || id == 0 {
		return
	}
	locale := ""
	var tasks *taskBoardUI
	if c != nil {
		locale = c.Locale()
		tasks = taskUIOf(c)
	}
	sentMsg := i18n.T(c, "assistant_feedback_handoff_sent")
	useNode, services, ctx := p.useNodeBoard(), p.services, p.ctx
	lead := ""
	if ch, ok := p.charterFor(project); ok {
		lead = strings.TrimSpace(ch.Lead)
	}
	p.runAfter(func() error {
		if !useNode {
			return errors.New("assistant workspace unavailable")
		}
		_, err := callNodeBoard[struct {
			Turn protocol.TurnID `json:"turn"`
		}](services, ctx, "triage_handoff", project, map[string]any{
			"project": project,
			"id":      id,
			"locale":  locale,
		})
		return err
	}, func(err error) {
		if tasks != nil {
			tasks.finish(err, sentMsg)
		}
		if err != nil {
			return
		}
		if lead != "" && (p.view != viewRecipient || p.selected != lead) {
			p.selectRecipient(lead)
		}
		p.invalidate()
	})
}

func (p *workbench) dismissFeedbackItem(c *ui.Context, item service.TriageItem) {
	if !p.projection.CanWrite || item.Project == (protocol.ProjectID{}) || item.ID == 0 {
		return
	}
	var tasks *taskBoardUI
	if c != nil {
		tasks = taskUIOf(c)
	}
	doneMsg := i18n.T(c, "assistant_feedback_dismissed")
	tabKey := fmt.Sprintf("feedback/%s/%d", item.Project, item.ID)
	p.dismissTriageItem(item.Project, item.ID, func(err error) {
		if tasks != nil {
			tasks.finish(err, doneMsg)
		}
		if err != nil {
			return
		}
		if p.services.ClosePanelTab != nil {
			p.services.ClosePanelTab(recordPanelKind, tabKey)
		}
		p.invalidate()
	})
}

func (p *workbench) feedbackContextMenu(c *ui.Context, m *ui.Menu, item service.TriageItem, includeOpen bool) {
	open := item.Status == service.TriageOpen
	canAct := p.projection.CanWrite && open
	if m.Item(i18n.T(c, "assistant_feedback_resolve")).Disabled(!canAct).Chosen() {
		p.handoffTriageItem(c, item.Project, item.ID)
	}
	if m.Item(i18n.T(c, "assistant_feedback_dismiss")).Disabled(!canAct).Chosen() {
		p.dismissFeedbackItem(c, item)
	}
	if includeOpen {
		m.Separator()
		if m.Item(i18n.T(c, "assistant_feedback_view_detail")).Chosen() {
			charter, _ := p.charterFor(item.Project)
			p.openRecordPanel(feedbackRecord(item, p.projectNameFor(item.Project), charter.Lead), p.actions)
		}
	}
}

func (p *workbench) renderProjectFeedbackPanel(c *ui.Context, projectID protocol.ProjectID, _ string) {
	pal := theme.Of(c)
	faint := pal.HeadingInk()
	keySuffix := "all"
	if projectID != (protocol.ProjectID{}) {
		keySuffix = projectID.String()
	}
	root := ui.Column(c.Key("feedback-panel-" + keySuffix)).Fill().MinWidth(0).MinHeight(0)
	st := ui.Local(root, "state", func() feedbackPanelFilterState {
		return feedbackPanelFilterState{project: projectID}
	})
	activeProject := st.project
	projects := p.projectFeedbackProjects()
	items := p.projectFeedbackItems(activeProject, st.status, st.provider, st.search)
	sources := p.projectFeedbackSources(activeProject)

	projectLabel := i18n.T(c, "assistant_feedback_all_projects")
	if activeProject != (protocol.ProjectID{}) {
		if name := strings.TrimSpace(p.projectNameFor(activeProject)); name != "" {
			projectLabel = name
		} else {
			projectLabel = activeProject.String()
		}
	}
	sourceLabel := i18n.T(c, "assistant_feedback_all_sources")
	var sourceIcon *ui.SVG = icons.Inbox
	if st.provider != "" {
		sourceLabel = feedbackProviderDisplayName(st.provider)
		if brand := icons.Brand(st.provider); brand != nil {
			sourceIcon = brand
		}
	}
	statusLabel := i18n.T(c, "assistant_records_status_waiting")
	switch st.status {
	case "all":
		statusLabel = i18n.T(c, "assistant_records_status_all")
	case "promoted":
		statusLabel = i18n.T(c, "assistant_records_status_done")
	case "dismissed":
		statusLabel = i18n.T(c, "assistant_feedback_status_ignored")
	}

	root.Children(func() {
		// Browser-address-bar style flush 40px toolbar: project filter, source switcher, search input, status filter, sync.
		ui.Row(c.Key("toolbar")).FillWidth().Height(40).Shrink(0).PaddingX(8).Gap(4).
			BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).AlignItems(ui.Center).Children(func() {
			kit.MenuButton(c.Key("project-picker"), "assistant-fb-project-"+keySuffix, func(b ui.Element) {
				b.Height(28).PaddingX(8).Radius(pal.Radius).Gap(5).AlignItems(ui.Center).MaxWidth(150)
				if b.Hovered() {
					b.Background(pal.Hover)
				}
				b.Children(func() {
					ui.Icon(c, icons.Folder).FontSize(14).TextColor(faint).Shrink(0)
					ui.Text(c, projectLabel).FontSize(14).TextColor(pal.Foreground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
					ui.Icon(c, icons.ChevronDown).FontSize(12).TextColor(faint).Shrink(0)
				})
			}, func(m *kit.Menu) {
				if m.Item(i18n.T(c, "assistant_feedback_all_projects")).Icon(icons.Folder).Checked(st.project == (protocol.ProjectID{})).Chosen() {
					st.project = protocol.ProjectID{}
					st.provider = ""
				}
				if len(projects) > 0 {
					m.Separator()
				}
				for _, opt := range projects {
					label := opt.name
					if opt.count > 0 {
						label = fmt.Sprintf("%s (%d)", opt.name, opt.count)
					}
					if m.Item(label).Icon(icons.Folder).Checked(st.project == opt.id).Chosen() {
						st.project = opt.id
						st.provider = ""
					}
				}
			}, kit.MenuOptions{At: ui.AnchorBottomStart, Self: ui.AnchorTopStart, MaxHeight: 320})

			kit.MenuButton(c.Key("source-picker"), "assistant-fb-source-"+keySuffix, func(b ui.Element) {
				b.Height(28).PaddingX(8).Radius(pal.Radius).Gap(5).AlignItems(ui.Center)
				if b.Hovered() {
					b.Background(pal.Hover)
				}
				b.Children(func() {
					ui.Icon(c, sourceIcon).FontSize(14).TextColor(faint).Shrink(0)
					ui.Text(c, sourceLabel).FontSize(14).TextColor(pal.Foreground).SingleLine()
					ui.Icon(c, icons.ChevronDown).FontSize(12).TextColor(faint).Shrink(0)
				})
			}, func(m *kit.Menu) {
				if m.Item(i18n.T(c, "assistant_feedback_all_sources")).Icon(icons.Inbox).Checked(st.provider == "").Chosen() {
					st.provider = ""
				}
				if len(sources) > 0 {
					m.Separator()
				}
				for _, opt := range sources {
					icon := icons.Inbox
					if brand := icons.Brand(opt.provider); brand != nil {
						icon = brand
					}
					label := opt.label
					if opt.count > 0 {
						label = fmt.Sprintf("%s (%d)", opt.label, opt.count)
					}
					if m.Item(label).Icon(icon).Checked(st.provider == opt.key).Chosen() {
						st.provider = opt.key
					}
				}
			}, kit.MenuOptions{At: ui.AnchorBottomStart, Self: ui.AnchorTopStart})

			searchLabel := i18n.T(c, "assistant_records_search")
			ui.SearchField(c.Key("search"), &st.search).
				Placeholder(searchLabel).
				Label(searchLabel).
				Height(28).Grow(1).MinWidth(80)

			kit.MenuButton(c.Key("status-picker"), "assistant-fb-status-"+keySuffix, func(b ui.Element) {
				b.Height(28).PaddingX(8).Radius(pal.Radius).Gap(4).AlignItems(ui.Center)
				if b.Hovered() {
					b.Background(pal.Hover)
				}
				b.Children(func() {
					ui.Text(c, statusLabel).FontSize(14).TextColor(pal.MutedForeground).SingleLine()
					ui.Icon(c, icons.ChevronDown).FontSize(12).TextColor(faint).Shrink(0)
				})
			}, func(m *kit.Menu) {
				if m.Item(i18n.T(c, "assistant_records_status_all")).Checked(st.status == "all").Chosen() {
					st.status = "all"
				}
				if m.Item(i18n.T(c, "assistant_records_status_waiting")).Checked(st.status == "" || st.status == "open").Chosen() {
					st.status = ""
				}
				if m.Item(i18n.T(c, "assistant_records_status_done")).Checked(st.status == "promoted").Chosen() {
					st.status = "promoted"
				}
				if m.Item(i18n.T(c, "assistant_feedback_status_ignored")).Checked(st.status == "dismissed").Chosen() {
					st.status = "dismissed"
				}
			}, kit.MenuOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd})

			if p.actions.PollProjectSources != nil {
				syncLabel := i18n.T(c, "assistant_source_sync_now")
				kit.IconButton(c.Key("sync"), icons.RotateCw, syncLabel, 28, false).
					Tooltip(syncLabel).Disabled(!p.projection.CanWrite).
					OnClick(func() {
						tasks := taskUIOf(c)
						syncedTpl := i18n.T(c, "assistant_source_synced", "count", pollSyncedCountPlaceholder)
						p.actions.PollProjectSources(activeProject, "", func(count int, err error) {
							if tasks != nil {
								tasks.finish(err, strings.ReplaceAll(syncedTpl, pollSyncedCountPlaceholder, fmt.Sprintf("%d", count)))
							}
						})
					})
			}
		})
		ui.Scroll(c.Key("scroll")).Grow(1).Shrink(1).FillWidth().MinHeight(0).Children(func() {
			ui.Column(c.Key("body")).FillWidth().Padding(8, 16, 24, 16).Gap(8).Children(func() {
				if len(items) == 0 {
					emptyKey := "assistant_feedback_empty"
					if activeProject == (protocol.ProjectID{}) {
						emptyKey = "assistant_feedback_empty_all"
					}
					inspectorEmpty(c, i18n.T(c, emptyKey))
					return
				}
				for _, it := range items {
					item := it
					itemCharter, _ := p.charterFor(item.Project)
					itemProjName := p.projectNameFor(item.Project)
					rec := feedbackRecord(item, itemProjName, itemCharter.Lead)
					status := feedbackStatus(&item)
					statusText := recordStatusFilterLabel(c, status)
					tone := pal.MutedForeground
					if status == recordStatusWaiting {
						tone = pal.Warning
					}
					at := cmp.Or(item.UpdatedAt, item.FirstSeenAt)
					stamp := ""
					if at > 0 {
						stamp = time.UnixMilli(at).Local().Format("01-02 15:04")
					}
					refKey := strings.TrimSpace(item.Ref.Key)
					metaText := refKey
					if activeProject == (protocol.ProjectID{}) && itemProjName != "" {
						if metaText != "" {
							metaText = itemProjName + " · " + metaText
						} else {
							metaText = itemProjName
						}
					}
					brandIcon := icons.Inbox
					if prov := strings.ToLower(strings.TrimSpace(item.Ref.Provider)); prov != "" {
						if mark := icons.Brand(prov); mark != nil {
							brandIcon = mark
						}
					}

					row := ui.Row(c.Key(fmt.Sprintf("fb-%d", item.ID))).FillWidth().MinWidth(0).
						Padding(10, 12).Gap(8).Radius(10).Border(1, pal.Border).Background(pal.Foreground.Alpha(0.025)).
						AlignItems(ui.Center)
					if row.Hovered() {
						row.Background(pal.Hover)
					}
					row.ContextMenu(func(m *ui.Menu) {
						p.feedbackContextMenu(c, m, item, true)
					})
					row.Children(func() {
						openBtn := ui.ButtonBase(c.Key("open")).Label(item.Title).Grow(1).Shrink(1).MinWidth(0).
							AlignItems(ui.Start).Gap(8).Cursor(ui.CursorPointer).OnClick(func() {
							p.openRecordPanel(rec, p.actions)
						})
						openBtn.Children(func() {
							// Dedicated left dot column so line 2 aligns cleanly under the title,
							// with optical vertical centering matching the first line's x-height.
							ui.Row(c.Key("dot-col")).Width(8).Height(20).Shrink(0).Center().Children(func() {
								ui.Box(c.Key("dot")).Size(7, 7).Radius(3.5).Margin(1.5, 0, 0, 0).Background(tone)
							})
							ui.Column(c.Key("info")).Grow(1).Shrink(1).MinWidth(0).Gap(4).Children(func() {
								ui.Row(c.Key("head")).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
									ui.Text(c.Key("title"), item.Title).FontSize(14).FontWeight(500).LineHeight(1.4).TextColor(pal.Foreground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
									ui.Text(c.Key("status"), statusText).FontSize(14).TextColor(tone).SingleLine().Shrink(0)
								})
								ui.Row(c.Key("meta")).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
									ui.Row(c.Key("source")).Gap(5).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
										ui.Icon(c.Key("brand"), brandIcon).FontSize(13).TextColor(faint).Shrink(0)
										if metaText != "" {
											ui.Text(c.Key("ref"), metaText).FontSize(12).TextColor(faint).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
										}
									})
									ui.Spacer(c)
									if stamp != "" {
										ui.Text(c.Key("at"), stamp).FontSize(12).TextColor(faint).SingleLine().Shrink(0)
									}
								})
							})
						})
						kit.MenuButton(c.Key("more"), fmt.Sprintf("assistant-fb-more-%d", item.ID), func(b ui.Element) {
							kit.IconLook(c, b, icons.EllipsisVertical, i18n.T(c, "assistant_task_more"), "", 26, false)
						}, func(m *kit.Menu) {
							open := item.Status == service.TriageOpen
							canAct := p.projection.CanWrite && open
							if m.Item(i18n.T(c, "assistant_feedback_resolve")).Disabled(!canAct).Chosen() {
								p.handoffTriageItem(c, item.Project, item.ID)
							}
							if m.Item(i18n.T(c, "assistant_feedback_dismiss")).Disabled(!canAct).Chosen() {
								p.dismissFeedbackItem(c, item)
							}
							m.Separator()
							if m.Item(i18n.T(c, "assistant_feedback_view_detail")).Chosen() {
								p.openRecordPanel(rec, p.actions)
							}
						}, kit.MenuOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd})
					})
				}
			})
		})
	})
}

func (p *workbench) triageDetailKeyFor(item service.TriageItem) triageDetailKey {
	return triageDetailKey{
		node:     p.services.Node,
		project:  item.Project,
		id:       item.ID,
		revision: strings.TrimSpace(item.Ref.Revision),
	}
}

func (p *workbench) ensureTriageDetail(item service.TriageItem, refresh bool) *triageDetailState {
	key := p.triageDetailKeyFor(item)
	if p.triageDetails == nil {
		p.triageDetails = make(map[triageDetailKey]*triageDetailState)
	}
	st := p.triageDetails[key]
	if st == nil {
		st = &triageDetailState{detail: service.FallbackTriageDetail(item)}
		p.triageDetails[key] = st
	}
	p.triageDetailSeq++
	st.seq = p.triageDetailSeq
	for len(p.triageDetails) > maxTriageDetailCache {
		var evictKey triageDetailKey
		var evictSeq uint64
		found := false
		for k, v := range p.triageDetails {
			if k == key || v.loading {
				continue
			}
			if !found || v.seq < evictSeq {
				evictKey, evictSeq, found = k, v.seq, true
			}
		}
		if !found {
			for k, v := range p.triageDetails {
				if k == key {
					continue
				}
				if !found || v.seq < evictSeq {
					evictKey, evictSeq, found = k, v.seq, true
				}
			}
		}
		if !found {
			break
		}
		delete(p.triageDetails, evictKey)
	}
	if st.loading || (st.loaded && !refresh) || p.closed {
		return st
	}
	services := p.services
	if !p.useNodeBoard() || item.Project == (protocol.ProjectID{}) || item.ID == 0 || services.Async == nil || services.Post == nil {
		st.loaded = true
		return st
	}
	st.loading = true
	scope := p.readContext
	ctx := scope
	if ctx == nil {
		ctx = p.ctx
	}
	if !services.Async(func() {
		resp, err := callNodeBoard[triageDetailPayload](services, ctx, "triage_detail", item.Project, map[string]any{
			"project": item.Project,
			"id":      item.ID,
			"refresh": refresh,
		})
		services.Post(func(*ui.Context) {
			if p.closed || p.readContext != scope || p.triageDetails[key] != st {
				st.loading = false
				return
			}
			st.loading = false
			st.loaded = true
			if err == nil && resp.Detail.ItemID != 0 {
				st.detail = resp.Detail
				st.warning = strings.TrimSpace(resp.Warning)
			} else if err != nil {
				st.warning = err.Error()
			}
			p.invalidate()
		})
	}) {
		st.loading = false
	}
	return st
}

func triageToneColor(pal *theme.Palette, tone service.TriageDetailTone) ui.Color {
	switch tone {
	case service.TriageDetailTonePositive:
		return pal.Success
	case service.TriageDetailToneCaution:
		return pal.Warning
	case service.TriageDetailToneNegative:
		return pal.Danger
	case service.TriageDetailToneInfo:
		return pal.Primary
	default:
		return pal.Foreground
	}
}

func (p *workbench) renderFeedbackDetail(c *ui.Context, e recordEntry, _ screenActions) {
	if e.Feedback == nil {
		return
	}
	item := *e.Feedback
	pal := theme.Of(c)
	faint := pal.HeadingInk()
	st := p.ensureTriageDetail(item, false)
	detail := st.detail
	open := item.Status == service.TriageOpen
	canAct := p.projection.CanWrite && open

	ui.Scroll(c.Key(e.Key)).Fill().Children(func() {
		ui.Column(c.Key("body")).FillWidth().Padding(20, 22, 28, 22).Gap(16).Children(func() {
			// Status + action bar.
			ui.Row(c.Key("top")).FillWidth().MinHeight(28).AlignItems(ui.Center).Gap(8).Children(func() {
				if label, tone := recordEntryStatus(c, e); label != "" {
					ui.Row(c.Key("status")).Height(24).PaddingX(9).Radius(12).Gap(6).Background(tone.Alpha(0.12)).AlignItems(ui.Center).Shrink(0).Children(func() {
						ui.Box(c.Key("dot")).Size(6, 6).Radius(3).Background(tone)
						ui.Text(c, label).FontSize(14).TextColor(tone).SingleLine()
					})
				}
				ui.Text(c.Key("kind"), recordKindLabel(c, e.Kind)).FontSize(14).TextColor(faint).SingleLine().Shrink(0)
				if st.loading {
					kit.Loader(c, 13)
				}
				ui.Spacer(c)
				if open {
					kit.Secondary(c.Key("dismiss"), i18n.T(c, "assistant_feedback_dismiss")).
						Height(28).Disabled(!canAct).
						OnClick(func() { p.dismissFeedbackItem(c, item) })
					kit.PrimaryBusy(c.Key("resolve"), i18n.T(c, "assistant_feedback_resolve"), false, false).
						Height(28).Disabled(!canAct).
						OnClick(func() { p.handoffTriageItem(c, item.Project, item.ID) })
				}
			})

			// Title + metadata line.
			ui.Column(c.Key("header")).FillWidth().Gap(8).Children(func() {
				ui.Text(c.Key("title"), item.Title).FontSize(18).FontWeight(600).LineHeight(1.4).TextColor(pal.Foreground).FillWidth()
				ui.Row(c.Key("by")).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					if e.Subtitle != "" {
						ui.Text(c.Key("source"), e.Subtitle).FontSize(14).TextColor(pal.MutedForeground)
					}
					if r, ok := p.data.recipient(e.ContactKey); ok {
						ui.Row(c.Key("who")).Gap(6).AlignItems(ui.Center).Children(func() {
							renderAvatarAt(c, r.recipientRow, 18)
							ui.Text(c, r.displayName(c)).FontSize(14).TextColor(pal.MutedForeground).SingleLine()
						})
					} else if name := p.recordContactDisplayName(c, e.ContactKey); name != "" {
						ui.Text(c.Key("who"), name).FontSize(14).TextColor(pal.MutedForeground).SingleLine()
					}
					if e.At > 0 {
						ui.Text(c.Key("at"), time.UnixMilli(e.At).Local().Format("01-02 15:04")).FontSize(12).TextColor(pal.MutedForeground).SingleLine()
					}
					if u := strings.TrimSpace(item.Ref.URL); u != "" {
						ui.Link(c.Key("ext"), i18n.T(c, "assistant_feedback_open_source"), u).FontSize(14).TextColor(pal.LinkInk())
					}
				})
			})

			if st.warning != "" {
				ui.Row(c.Key("warn")).FillWidth().Padding(8, 12).Gap(8).Radius(8).
					Border(1, pal.Warning.Alpha(0.35)).Background(pal.Warning.Alpha(0.08)).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, icons.TriangleAlert).FontSize(14).TextColor(pal.Warning).Shrink(0)
					ui.Text(c, st.warning).FontSize(14).TextColor(pal.MutedForeground).FillWidth()
				})
			}

			// Normalized Facts full-width grid (equal-width & equal-height cells).
			if len(detail.Facts) > 0 {
				cols := min(len(detail.Facts), 4)
				if len(detail.Facts) == 5 || len(detail.Facts) == 6 {
					cols = 3
				}
				ui.Grid(c.Key("facts")).Columns(cols).Gap(8).FillWidth().Children(func() {
					for i, fact := range detail.Facts {
						valColor := triageToneColor(pal, fact.Tone)
						ui.Column(c.Key(fmt.Sprintf("fact-%d", i))).FillWidth().MinWidth(0).Padding(10, 12).Gap(4).Radius(8).
							Border(1, pal.Border).Background(pal.Foreground.Alpha(0.025)).Justify(ui.Start).Children(func() {
							ui.Text(c, fact.Label).FontSize(14).TextColor(faint).SingleLine().Ellipsis("…")
							t := ui.Text(c, fact.Value).FontSize(16).FontWeight(500).TextColor(valColor).SingleLine().Ellipsis("…")
							if fact.Mono {
								t.Font("monospace")
							}
							if fact.SubValue != "" {
								ui.Text(c, fact.SubValue).FontSize(14).TextColor(faint).SingleLine().Ellipsis("…")
							}
						})
					}
				})
			}

			// Normalized Body Markdown.
			if body := strings.TrimSpace(detail.BodyMarkdown); body != "" {
				ui.Column(c.Key("body-md")).FillWidth().Children(func() {
					kit.Markdown(c.Key("md"), flattenHeadings(body), kit.MarkdownProps{Variant: kit.MarkdownChat}).FillWidth()
				})
			}

			// Normalized Sections (stacktrace/code, markdown, kv, timeline).
			for i, sec := range detail.Sections {
				section := sec
				secKey := fmt.Sprintf("sec-%d-%s", i, section.ID)
				ui.Column(c.Key(secKey)).FillWidth().Gap(8).Children(func() {
					if title := strings.TrimSpace(section.Title); title != "" {
						ui.Text(c.Key("title"), title).FontSize(14).TextColor(faint).FillWidth()
					}
					switch section.Kind {
					case service.TriageDetailSectionMarkdown:
						if md := strings.TrimSpace(section.Markdown); md != "" {
							kit.Markdown(c.Key("md"), flattenHeadings(md), kit.MarkdownProps{Variant: kit.MarkdownChat}).FillWidth()
						}
					case service.TriageDetailSectionCode:
						if len(section.Frames) > 0 {
							ui.Column(c.Key("frames")).FillWidth().Radius(8).Border(1, pal.Border).Background(pal.Foreground.Alpha(0.025)).Clip().Children(func() {
								for fi, fr := range section.Frames {
									last := fi == len(section.Frames)-1
									row := ui.Column(c.Key(fmt.Sprintf("fr-%d", fi))).FillWidth().Padding(8, 12).Gap(3)
									if !last {
										row.BorderWidth(0, 0, 1, 0).BorderColor(pal.Border)
									}
									if fr.Culprit {
										row.Background(pal.Danger.Alpha(0.08))
									} else if fr.InApp {
										row.Background(pal.Primary.Alpha(0.05))
									}
									row.Children(func() {
										if fr.Header != "" {
											ui.Text(c, fr.Header).FontSize(14).FontWeight(600).TextColor(pal.Foreground).FillWidth()
										}
										if fr.Folded > 0 {
											ui.Text(c, i18n.T(c, "assistant_feedback_frames_folded", "count", fr.Folded)).FontSize(14).TextColor(faint).SingleLine()
											return
										}
										if fr.Function != "" || fr.Location != "" {
											ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
												if fr.Function != "" {
													ui.Text(c, fr.Function).FontSize(14).Font("monospace").FontWeight(500).TextColor(pal.Foreground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
												}
												if fr.Location != "" {
													ui.Text(c, fr.Location).FontSize(14).Font("monospace").TextColor(faint).SingleLine().Shrink(0)
												}
											})
										}
										if line := strings.TrimSpace(fr.ContextLine); line != "" {
											ui.Text(c, line).FontSize(14).Font("monospace").TextColor(pal.MutedForeground).FillWidth()
										}
									})
								}
							})
						} else if code := strings.TrimSpace(section.Code); code != "" {
							ui.Column(c.Key("code")).FillWidth().Padding(10, 12).Radius(8).Border(1, pal.Border).Background(pal.Foreground.Alpha(0.03)).Children(func() {
								ui.Text(c, code).FontSize(14).Font("monospace").LineHeight(1.45).TextColor(pal.Foreground).FillWidth()
							})
						}
					case service.TriageDetailSectionKV:
						if len(section.Items) > 0 {
							ui.Column(c.Key("kv")).FillWidth().Radius(8).Border(1, pal.Border).Background(pal.Foreground.Alpha(0.025)).Clip().Children(func() {
								for ki, kv := range section.Items {
									last := ki == len(section.Items)-1
									row := ui.Row(c.Key(fmt.Sprintf("kv-%d", ki))).FillWidth().Padding(7, 12).Gap(12).AlignItems(ui.Start)
									if !last {
										row.BorderWidth(0, 0, 1, 0).BorderColor(pal.Border)
									}
									row.Children(func() {
										ui.Text(c, kv.Key).FontSize(14).TextColor(faint).Width(130).Shrink(0)
										val := ui.Text(c, kv.Value).FontSize(14).TextColor(pal.Foreground).Grow(1).Shrink(1).MinWidth(0)
										if kv.Mono {
											val.Font("monospace")
										}
									})
								}
							})
						}
					case service.TriageDetailSectionTimeline:
						if len(section.Events) > 0 {
							ui.Column(c.Key("events")).FillWidth().Radius(8).Border(1, pal.Border).Background(pal.Foreground.Alpha(0.025)).Clip().Children(func() {
								for ei, ev := range section.Events {
									last := ei == len(section.Events)-1
									row := ui.Column(c.Key(fmt.Sprintf("ev-%d", ei))).FillWidth().Padding(8, 12).Gap(4)
									if !last {
										row.BorderWidth(0, 0, 1, 0).BorderColor(pal.Border)
									}
									row.Children(func() {
										if ev.Folded > 0 {
											ui.Text(c, i18n.T(c, "assistant_feedback_events_folded", "count", ev.Folded)).FontSize(14).TextColor(faint).SingleLine()
											return
										}
										ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
											if ev.Kind != "" {
												ui.Text(c, ev.Kind).FontSize(14).Font("monospace").TextColor(triageToneColor(pal, ev.Tone)).SingleLine().Shrink(0)
											}
											head := cmp.Or(ev.Title, ev.Author)
											if head != "" {
												ui.Text(c, head).FontSize(14).FontWeight(500).TextColor(pal.Foreground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
											}
											if ev.Time != "" {
												ui.Text(c, ev.Time).FontSize(12).TextColor(faint).SingleLine().Shrink(0)
											}
										})
										if body := strings.TrimSpace(ev.Body); body != "" {
											ui.Text(c, body).FontSize(14).LineHeight(1.45).TextColor(pal.MutedForeground).FillWidth()
										}
									})
								}
							})
						}
					}
				})
			}
		})
	})
}
