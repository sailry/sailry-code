package desktop

import (
	"cmp"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// engineeringSourceKinds lists ONLY Code's engineering issue/feedback source
// kinds (GitHub, GitLab, Gitee, Gitea, Bitbucket, Linear, Jira, Sentry, RSS).
// Generic external IM channels belong exclusively to Harness modules/bot.
var engineeringSourceKinds = []service.SourceKind{
	service.SourceKindGitHubRepo,
	service.SourceKindGitLabProject,
	service.SourceKindGiteeRepo,
	service.SourceKindGiteaRepo,
	service.SourceKindBitbucketRepo,
	service.SourceKindLinearTeam,
	service.SourceKindJiraProject,
	service.SourceKindSentryProject,
	service.SourceKindRSSFeed,
}

type sourcesDialogState struct {
	open               bool
	lastSeq            uint64
	project            protocol.ProjectID
	editing            bool
	sourceID           string
	expectedRev        uint64
	kind               service.SourceKind
	target             string
	branch             string
	commentOnDelivered bool
	commentOnDone      bool
	closeIssueOnDone   bool
	busy               bool
	polling            bool
	problem            string
}

type sourcesDialogKey struct{}

func sourcesDialogOf(c *ui.Context) *sourcesDialogState {
	return ui.Local(c.Root(), sourcesDialogKey{}, func() sourcesDialogState {
		return sourcesDialogState{kind: service.SourceKindGitHubRepo}
	})
}

func (d *sourcesDialogState) sync(b *boardView) {
	seq, proj := b.pendingSourcesDialog()
	if seq == 0 || seq == d.lastSeq || proj == (protocol.ProjectID{}) {
		return
	}
	d.lastSeq = seq
	d.open = true
	d.project = proj
	d.editing = false
	d.sourceID = ""
	d.expectedRev = 0
	d.kind = service.SourceKindGitHubRepo
	d.target = ""
	d.branch = ""
	d.commentOnDelivered = false
	d.commentOnDone = false
	d.closeIssueOnDone = false
	d.busy = false
	d.polling = false
	d.problem = ""
}

func (d *sourcesDialogState) startAdd() {
	d.editing = true
	d.sourceID = ""
	d.expectedRev = 0
	d.kind = service.SourceKindGitHubRepo
	d.target = ""
	d.branch = ""
	d.commentOnDelivered = false
	d.commentOnDone = false
	d.closeIssueOnDone = false
	d.problem = ""
}

func (d *sourcesDialogState) startEdit(src service.ProjectSource) {
	d.editing = true
	d.sourceID = src.ID
	d.expectedRev = src.Revision
	d.kind = src.Kind
	d.target = engineeringSourceTarget(src)
	d.branch = src.Branch
	d.commentOnDelivered = src.TwoWay.CommentOnDelivered
	d.commentOnDone = src.TwoWay.CommentOnDone
	d.closeIssueOnDone = src.TwoWay.CloseIssueOnDone
	d.problem = ""
}

func engineeringSourceTarget(src service.ProjectSource) string {
	switch src.Kind {
	case service.SourceKindGitHubRepo, service.SourceKindGiteeRepo, service.SourceKindGiteaRepo, service.SourceKindBitbucketRepo:
		if src.Owner != "" && src.Repo != "" {
			return src.Owner + "/" + src.Repo
		}
	case service.SourceKindGitLabProject:
		if src.GitLabProjectPath != "" {
			return src.GitLabProjectPath
		}
	case service.SourceKindLinearTeam:
		if src.LinearTeamKey != "" {
			return src.LinearTeamKey
		}
	case service.SourceKindJiraProject:
		if src.JiraProjectKey != "" {
			return src.JiraProjectKey
		}
	case service.SourceKindSentryProject:
		if src.SentryOrg != "" && src.SentryProject != "" {
			return src.SentryOrg + "/" + src.SentryProject
		}
	case service.SourceKindRSSFeed:
		if src.FeedURL != "" {
			return src.FeedURL
		}
	}
	return strings.TrimSpace(src.Target)
}

func engineeringSourceLabel(c *ui.Context, kind service.SourceKind) string {
	return i18n.T(c, "tasks_source_"+string(kind))
}

func renderSourcesDialog(c *ui.Context, b *boardView, canWrite bool) {
	d := sourcesDialogOf(c)
	d.sync(b)
	if !d.open {
		return
	}
	pal := theme.Of(c)
	w, h := c.Size()
	width := min(w-64, float32(520))
	projName := cmp.Or(b.projectName(d.project), i18n.T(c, "tasks_no_project"))
	sources := b.projectEngineeringSources(d.project)
	open := d.open
	closeDialog := func() {
		d.open = false
		d.editing = false
		d.busy = false
		d.problem = ""
	}

	save := func() {
		if !canWrite || d.busy {
			return
		}
		target := strings.TrimSpace(d.target)
		if target == "" {
			d.problem = "Target is required"
			return
		}
		src := service.ProjectSource{
			ID:      d.sourceID,
			Project: d.project,
			Kind:    d.kind,
			Enabled: true,
			Target:  target,
			Branch:  strings.TrimSpace(d.branch),
			TwoWay: service.SourceTwoWay{
				CommentOnDelivered: d.commentOnDelivered,
				CommentOnDone:      d.commentOnDone,
				CloseIssueOnDone:   d.closeIssueOnDone,
			},
		}
		switch d.kind {
		case service.SourceKindGitHubRepo, service.SourceKindGiteeRepo, service.SourceKindGiteaRepo, service.SourceKindBitbucketRepo:
			owner, repo, ok := strings.Cut(target, "/")
			if !ok || strings.TrimSpace(owner) == "" || strings.TrimSpace(repo) == "" {
				d.problem = "Enter owner/repo"
				return
			}
			src.Owner, src.Repo = strings.TrimSpace(owner), strings.TrimSpace(repo)
		case service.SourceKindGitLabProject:
			src.GitLabProjectPath = target
		case service.SourceKindLinearTeam:
			src.LinearTeamKey = target
		case service.SourceKindJiraProject:
			src.JiraProjectKey = target
		case service.SourceKindSentryProject:
			org, proj, ok := strings.Cut(target, "/")
			if !ok || strings.TrimSpace(org) == "" || strings.TrimSpace(proj) == "" {
				d.problem = "Enter org/project"
				return
			}
			src.SentryOrg, src.SentryProject = strings.TrimSpace(org), strings.TrimSpace(proj)
		case service.SourceKindRSSFeed:
			src.FeedURL = target
		}
		d.busy = true
		d.problem = ""
		savedMsg := i18n.T(c, "tasks_sources_saved")
		b.saveEngineeringSource(src, d.expectedRev, func(err error) {
			d.busy = false
			if err != nil {
				d.problem = err.Error()
				return
			}
			d.editing = false
			kit.Toast(c, kit.Done, savedMsg)
		})
	}

	kit.Dialog(c.Key("tasks-sources-dialog"), &open, func() {
		ui.Column(c.Key("frame")).Width(width).MaxHeight(min(h-96, 580)).Gap(14).Children(func() {
			ui.Row(c.Key("head")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Column(c.Key("titles")).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c.Key("title"), i18n.T(c, "tasks_sources_title")).FontSize(16).FontWeight(600).TextColor(pal.Foreground)
					ui.Text(c.Key("proj"), projName).FontSize(14).TextColor(pal.MutedForeground)
				})
				if !d.editing {
					kit.Secondary(c.Key("add"), i18n.T(c, "tasks_sources_add")).Disabled(!canWrite || d.busy).OnClick(func() {
						d.startAdd()
					})
				}
			})

			ui.Scroll(c.Key("body")).FillWidth().Shrink(1).MinHeight(0).Children(func() {
				ui.Column(c.Key("content")).FillWidth().Gap(10).Children(func() {
					if d.editing {
						renderStackedField(c, "kind", i18n.T(c, "tasks_sources_kind"), true, func() {
							opts := make([]kit.SelectOption, 0, len(engineeringSourceKinds))
							for _, k := range engineeringSourceKinds {
								opts = append(opts, kit.SelectOption{Value: string(k), Label: engineeringSourceLabel(c, k)})
							}
							val := string(d.kind)
							kit.SelectField(c.Key("sel"), "tasks-source-kind", &val, kit.SelectProps{
								Options:  opts,
								Disabled: d.sourceID != "" || d.busy,
							})
							d.kind = service.SourceKind(val)
						})
						renderStackedField(c, "target", i18n.T(c, "tasks_sources_target"), true, func() {
							ui.TextInput(c.Key("in"), &d.target).Label(i18n.T(c, "tasks_sources_target")).
								Placeholder(i18n.T(c, "tasks_sources_target_placeholder")).
								FillWidth().Disabled(!canWrite || d.busy)
						})
						if d.kind == service.SourceKindGitHubRepo || d.kind == service.SourceKindGitLabProject {
							renderStackedField(c, "branch", i18n.T(c, "tasks_sources_branch"), false, func() {
								ui.TextInput(c.Key("in"), &d.branch).Label(i18n.T(c, "tasks_sources_branch")).
									Placeholder("main").FillWidth().Disabled(!canWrite || d.busy)
							})
						}
						if d.kind != service.SourceKindRSSFeed {
							ui.Column(c.Key("twoway")).FillWidth().Gap(6).Children(func() {
								ui.Checkbox(c.Key("deliv"), &d.commentOnDelivered, i18n.T(c, "tasks_sources_two_way_delivered")).Disabled(!canWrite || d.busy)
								ui.Checkbox(c.Key("done"), &d.commentOnDone, i18n.T(c, "tasks_sources_two_way_done")).Disabled(!canWrite || d.busy)
								ui.Checkbox(c.Key("close"), &d.closeIssueOnDone, i18n.T(c, "tasks_sources_two_way_close")).Disabled(!canWrite || d.busy)
							})
						}
						if d.problem != "" {
							ui.Text(c.Key("err"), d.problem).FontSize(14).TextColor(pal.Danger)
						}
						return
					}

					if len(sources) == 0 {
						ui.Text(c.Key("empty"), i18n.T(c, "tasks_sources_empty")).FontSize(14).TextColor(pal.MutedForeground).Padding(12, 0)
						return
					}
					for _, s := range sources {
						src := s
						ui.Row(c.Key(src.ID)).FillWidth().Padding(8, 10).Radius(8).Gap(8).AlignItems(ui.Center).
							Background(pal.Foreground.Alpha(0.04)).Children(func() {
							ui.Column(c.Key("info")).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Text(c.Key("target"), cmp.Or(engineeringSourceTarget(src), src.ID)).FontSize(14).FontWeight(600).TextColor(pal.Foreground).SingleLine().Ellipsis("…")
								ui.Text(c.Key("kind"), engineeringSourceLabel(c, src.Kind)).FontSize(14).TextColor(pal.MutedForeground).SingleLine()
							})
							kit.IconButton(c.Key("poll"), icons.RotateCw, i18n.T(c, "tasks_sources_poll_now"), 28, false).
								Disabled(d.polling).OnClick(func() {
								d.polling = true
								b.pollEngineeringSources(src.Project, src.ID, func(count int, err error) {
									d.polling = false
									if err != nil {
										kit.Toast(c, kit.Failed, err.Error())
										return
									}
									kit.Toast(c, kit.Done, i18n.T(c, "tasks_sources_polled", "count", count))
								})
							})
							kit.IconButton(c.Key("edit"), icons.Settings2, i18n.T(c, "tasks_project_configure"), 28, false).
								Disabled(!canWrite).OnClick(func() { d.startEdit(src) })
							kit.IconButton(c.Key("del"), icons.Trash, i18n.T(c, "tasks_sources_delete"), 28, false).
								Disabled(!canWrite || d.busy).OnClick(func() {
								deletedMsg := i18n.T(c, "tasks_sources_deleted")
								b.deleteEngineeringSource(src.Project, src.ID, src.Revision, func(err error) {
									if err != nil {
										kit.Toast(c, kit.Failed, err.Error())
										return
									}
									kit.Toast(c, kit.Done, deletedMsg)
								})
							})
						})
					}
				})
			})

			ui.Row(c.Key("foot")).FillWidth().Gap(8).Justify(ui.End).Children(func() {
				if d.editing {
					kit.Secondary(c.Key("back"), i18n.T(c, "tasks_charter_cancel")).Disabled(d.busy).OnClick(func() {
						d.editing = false
						d.problem = ""
					})
					kit.PrimaryBusy(c.Key("save"), i18n.T(c, "tasks_charter_save"), !canWrite || d.busy, d.busy).OnClick(save)
				} else {
					kit.Secondary(c.Key("close"), i18n.T(c, "tasks_charter_cancel")).OnClick(closeDialog)
				}
			})
		})
	}, kit.DialogOptions{Close: closeDialog})
	if !open {
		closeDialog()
	}
}
