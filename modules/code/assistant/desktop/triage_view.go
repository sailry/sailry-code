package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type projectTriageUIState struct {
	lastHost     protocol.NodeID
	project      protocol.ProjectID
	pageLifetime uint64
	showClosed   bool
	busyID       uint64
	polling      bool
	actionGen    int
	pollGen      int
}

type projectTriageUIKey struct{}

func projectTriageUIOf(c *ui.Context) *projectTriageUIState {
	return ui.Local(c.Root(), projectTriageUIKey{}, func() projectTriageUIState { return projectTriageUIState{} })
}

func (st *projectTriageUIState) syncHost(host protocol.NodeID) {
	if st.lastHost != host {
		st.lastHost = host
		st.showClosed = false
		st.busyID = 0
		st.polling = false
		st.actionGen++
		st.pollGen++
	}
}

func (st *projectTriageUIState) sync(project protocol.ProjectID, pageLifetime uint64) {
	if st.pageLifetime != pageLifetime {
		st.pageLifetime = pageLifetime
		st.busyID = 0
		st.polling = false
		st.actionGen++
		st.pollGen++
	}
	if st.project != project {
		st.project = project
		st.showClosed = false
		st.busyID = 0
		st.polling = false
		st.actionGen++
		st.pollGen++
	}
}

func triageTargetProject(s screen) protocol.ProjectID {
	if !s.GlobalList {
		return s.SelectedProject
	}
	if s.Project != "" && s.Project != boardAllProjects {
		if pid, err := protocol.ParseProjectID(s.Project); err == nil {
			return pid
		}
	}
	return protocol.ProjectID{}
}

func externalRefChipLabel(ref protocol.ExternalRef) string {
	if key := strings.TrimSpace(ref.Key); key != "" {
		return key
	}
	if _, num, ok := strings.Cut(ref.ID, "#"); ok && num != "" {
		if ref.Kind == "pull_request" {
			return "PR #" + num
		}
		return "#" + num
	}
	return ref.ID
}

func externalRefIcon(ref protocol.ExternalRef) *ui.SVG {
	switch ref.Kind {
	case "pull_request", "ci_run":
		return icons.GitBranch
	case "issue":
		return icons.Hash
	default:
		return icons.Network
	}
}

func externalRefTone(ref protocol.ExternalRef) kit.Tone {
	if ref.Kind == "ci_run" {
		return kit.Caution
	}
	return kit.Neutral
}

func ciStateTone(state string) kit.Tone {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "success", "passed", "pass", "completed", "green":
		return kit.Positive
	case "failure", "failed", "fail", "error", "timed_out", "cancelled", "canceled", "red":
		return kit.Negative
	default:
		return kit.Caution
	}
}

func externalRefKindSubtitle(c *ui.Context, ref protocol.ExternalRef) string {
	switch {
	case ref.Provider == "github" && ref.Kind == "issue":
		return i18n.T(c, "assistant_ext_github_issue")
	case ref.Provider == "github" && ref.Kind == "pull_request":
		return i18n.T(c, "assistant_ext_github_pr")
	case ref.Provider == "github" && ref.Kind == "ci_run":
		return i18n.T(c, "assistant_ext_github_ci")
	case ref.Provider == "sentry" && ref.Kind == "issue":
		return i18n.T(c, "assistant_ext_sentry_issue")
	default:
		return strings.TrimSpace(ref.Provider + " " + ref.Kind)
	}
}

func safeExternalLink(raw string) bool {
	return strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://")
}

func renderProjectTriage(c *ui.Context, s screen, a screenActions) {
	m := metricsOf(c)
	targetProject := triageTargetProject(s)
	st := projectTriageUIOf(c)
	st.syncHost(s.Host)
	st.sync(targetProject, s.PageLifetime)
	tasks := taskUIOf(c)

	var visible []service.TriageItem
	for _, it := range s.ProjectTriage {
		if !st.showClosed && it.Status != service.TriageOpen {
			continue
		}
		visible = append(visible, it)
	}

	root := ui.Column(c.Key("project-triage")).FillWidth().Grow(1).Basis(0).MinHeight(0).MinWidth(0)
	root.Children(func() {
		if len(visible) == 0 {
			ui.Column(c.Key("empty")).FillWidth().Grow(1).Justify(ui.Center).AlignItems(ui.Center).Padding(m.pane).Gap(m.item).Children(func() {
				if len(s.ProjectSources) == 0 {
					kit.Result(c, kit.ResultProps{
						Icon:     icons.Network,
						Title:    i18n.T(c, "assistant_sources_empty"),
						SubTitle: i18n.T(c, "assistant_sources_empty_hint"),
					})
					if targetProject != (protocol.ProjectID{}) && a.OpenSourcesDialog != nil {
						kit.PrimaryBusy(c.Key("setup-sources"), i18n.T(c, "assistant_sources_configure"), !s.CanWrite, false).OnClick(func() {
							a.OpenSourcesDialog(targetProject)
						})
					}
					return
				}
				kit.Result(c, kit.ResultProps{
					Icon:     icons.Inbox,
					Title:    i18n.T(c, "assistant_triage_empty"),
					SubTitle: i18n.T(c, "assistant_triage_empty_hint"),
				})
			})
			return
		}

		ui.Scroll(c.Key("list")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			ui.Column(c.Key("inner")).FillWidth().Padding(m.inset).AlignItems(ui.Center).Children(func() {
				ui.Column(c.Key("col")).FillWidth().MaxWidth(c.Theme().Space(220)).Children(func() {
					kit.ListGroup(c, "rows", func() {
						for _, item := range visible {
							renderTriageListRow(c, s, a, st, tasks, item)
						}
					})
				})
			})
		})
	})
}

// renderTriageListRow is one issue: its source's mark, the title with the
// reference, CI state and project tags, the triage summary under it, and on
// hover Open link, Dismiss and Create task. A closed issue shows its outcome
// below instead.
func renderTriageListRow(
	c *ui.Context,
	s screen,
	a screenActions,
	st *projectTriageUIState,
	tasks *taskBoardUI,
	item service.TriageItem,
) {
	p := theme.Of(c)
	locked := !s.CanWrite || st.busyID != 0 || st.polling

	var tags []string
	if s.GlobalList {
		if name := screenProjectName(s, item.Project); name != "" {
			tags = append(tags, name)
		}
	}
	tags = append(tags, externalRefChipLabel(item.Ref))
	if item.CIState != "" {
		tags = append(tags, item.CIState)
	}
	for _, lbl := range item.Labels[:min(len(item.Labels), 2)] {
		tags = append(tags, lbl)
	}
	props := kit.ListRowProps{
		Title: item.Title, Tags: tags,
		Description: strings.Join(strings.Fields(item.Summary), " "),
		Leading:     func() { kindMark(c, triageSourceIcon(item.Ref), triageSourceTone(p, item)) },
	}
	if item.UpdatedAt > 0 {
		props.Meta = taskStamp(c, item.UpdatedAt, 0)
	}
	link := safeExternalLink(item.Ref.URL)
	switch {
	case item.Status == service.TriagePromoted && item.CardID != 0 && a.OpenTaskByID != nil:
		props.Open = func() { a.OpenTaskByID(item.CardID) }
	case link:
		props.Open = func() { c.OpenURL(item.Ref.URL) }
	}
	if link {
		props.Actions = append(props.Actions, kit.ListRowAction{Icon: iconExternal, Label: i18n.T(c, "assistant_triage_open_link"), Run: func() { c.OpenURL(item.Ref.URL) }})
	}
	switch item.Status {
	case service.TriageOpen:
		if a.DismissTriageItem != nil {
			props.Actions = append(props.Actions, kit.ListRowAction{Icon: iconX, Label: i18n.T(c, "assistant_triage_dismiss"), Disabled: locked, Run: func() {
				st.busyID = item.ID
				st.actionGen++
				gen := st.actionGen
				a.DismissTriageItem(item.Project, item.ID, func(err error) {
					if st.actionGen != gen {
						return
					}
					st.busyID = 0
					if err != nil {
						tasks.finish(c, err, "")
						return
					}
					tasks.finish(c, nil, i18n.T(c, "assistant_triage_dismissed_toast"))
				})
			}})
		}
		if a.PromoteTriageItem != nil {
			props.Actions = append(props.Actions, kit.ListRowAction{Icon: icons.Plus, Label: i18n.T(c, "assistant_triage_create_task"), Disabled: locked, Run: func() {
				st.busyID = item.ID
				st.actionGen++
				gen := st.actionGen
				a.PromoteTriageItem(item.Project, item.ID, func(card service.Item, err error) {
					if st.actionGen != gen {
						return
					}
					st.busyID = 0
					if err != nil {
						tasks.finish(c, err, "")
						return
					}
					tasks.finish(c, nil, i18n.T(c, "assistant_triage_promoted_toast", "task", itemNumber(card.ID)))
				})
			}})
		}
	case service.TriagePromoted:
		props.Below = func() {
			label := i18n.T(c, "assistant_triage_promoted")
			if item.CardID != 0 {
				label += " " + itemNumber(item.CardID)
			}
			kit.Badge(c.Key("promoted"), label, kit.Positive)
		}
	case service.TriageDismissed:
		props.Below = func() {
			kit.Badge(c.Key("dismissed"), i18n.T(c, "assistant_triage_dismissed"), kit.Neutral)
		}
	}
	kit.ListRow(c, fmt.Sprintf("%s-%d", item.Project, item.ID), props)
}

// triageSourceIcon marks where an issue came from.
func triageSourceIcon(ref protocol.ExternalRef) *ui.SVG {
	switch {
	case ref.Kind == "pull_request":
		return iconGitPull
	case ref.Kind == "ci_run":
		return iconWorkflow
	case ref.Provider == "sentry":
		return iconBug
	}
	return iconIssue
}

// triageSourceTone colors an issue's mark: a failing run or an error report
// reads as danger, a closed issue as muted.
func triageSourceTone(p *theme.Palette, item service.TriageItem) ui.Color {
	switch {
	case item.Status != service.TriageOpen:
		return p.MutedForeground
	case item.Ref.Kind == "ci_run":
		switch ciStateTone(item.CIState) {
		case kit.Negative:
			return p.Danger
		case kit.Positive:
			return p.Success
		}
		return p.Warning
	case item.Ref.Provider == "sentry":
		return p.Danger
	case item.Ref.Kind == "pull_request":
		return p.Success
	}
	return p.Primary
}

// renderTriageHeader is the triage tab's controls in the Shell header's
// trailing slot: show closed items, and sync the project's sources now. The
// tab's label already carries the open count, and the header has the
// Sources button beside these.
func renderTriageHeader(c *ui.Context, s screen, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	targetProject := triageTargetProject(s)
	st := projectTriageUIOf(c)
	st.syncHost(s.Host)
	st.sync(targetProject, s.PageLifetime)
	tasks := taskUIOf(c)
	if len(s.ProjectTriage) > s.OpenTriageCount {
		toggleLabel := i18n.T(c, "assistant_triage_show_all")
		if st.showClosed {
			toggleLabel = i18n.T(c, "assistant_triage_open_only")
		}
		kit.Ghost(c.Key("toggle-closed"), toggleLabel, st.showClosed).
			Padding(m.tight, m.item).OnClick(func() {
			st.showClosed = !st.showClosed
		}).Children(func() {
			ui.Text(c, toggleLabel).FontSize(kit.RowFont).TextColor(p.MutedForeground).SingleLine()
		})
	}
	hasEnabledSources := false
	for _, src := range s.ProjectSources {
		if src.Enabled {
			hasEnabledSources = true
			break
		}
	}
	canSyncSources := len(s.ProjectSources) > 0 && a.PollProjectSources != nil &&
		(targetProject != (protocol.ProjectID{}) || (s.GlobalList && hasEnabledSources))
	if canSyncSources {
		kit.Secondary(c.Key("sync-now"), i18n.T(c, "assistant_source_sync_now")).
			Disabled(!s.CanWrite || st.polling || st.busyID != 0).OnClick(func() {
			st.polling = true
			st.pollGen++
			gen := st.pollGen
			a.PollProjectSources(targetProject, "", func(newCount int, err error) {
				if st.pollGen != gen {
					return
				}
				st.polling = false
				if err != nil {
					tasks.finish(c, err, "")
					return
				}
				tasks.finish(c, nil, i18n.T(c, "assistant_source_synced", "count", fmt.Sprint(newCount)))
			})
		})
	}
}
