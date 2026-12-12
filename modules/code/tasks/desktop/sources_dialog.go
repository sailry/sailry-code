package desktop

import (
	"cmp"
	"fmt"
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
	contact            string
	open               bool
	lastSeq            uint64
	project            protocol.ProjectID
	editing            bool
	sourceID           string
	expectedRev        uint64
	kind               service.SourceKind
	accountKey         string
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
	d.contact = ""
	d.lastSeq = seq
	d.open = true
	d.project = proj
	d.editing = false
	d.sourceID = ""
	d.expectedRev = 0
	d.kind = service.SourceKindGitHubRepo
	d.accountKey = ""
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
	d.accountKey = ""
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
	if src.Account != (protocol.ConnectorAccountID{}) {
		d.accountKey = src.Account.String()
	} else {
		d.accountKey = ""
	}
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

func connectorKindForSource(kind service.SourceKind) string {
	switch kind {
	case service.SourceKindGitHubRepo:
		return "github"
	case service.SourceKindGitLabProject:
		return "gitlab"
	case service.SourceKindGiteeRepo:
		return "gitee"
	case service.SourceKindGiteaRepo:
		return "gitea"
	case service.SourceKindBitbucketRepo:
		return "bitbucket"
	case service.SourceKindLinearTeam:
		return "linear"
	case service.SourceKindJiraProject:
		return "jira"
	case service.SourceKindSentryProject:
		return "sentry"
	case service.SourceKindRSSFeed:
		return "http"
	default:
		return ""
	}
}

func matchingConnectorAccounts(all []connectorAccountOption, kind service.SourceKind) []connectorAccountOption {
	want := connectorKindForSource(kind)
	if want == "" {
		return nil
	}
	var out []connectorAccountOption
	for _, acc := range all {
		if strings.EqualFold(strings.TrimSpace(acc.Kind), want) {
			out = append(out, acc)
		}
	}
	return out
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
	sources := b.projectEngineeringSources(d.project)
	open := d.open
	closeDialog := func() {
		if d.busy {
			return
		}
		d.open = false
		d.editing = false
		d.problem = ""
	}

	targetRequiredMsg := i18n.T(c, "tasks_sources_err_target_required")
	ownerRepoErrMsg := i18n.T(c, "tasks_sources_err_owner_repo")
	orgProjErrMsg := i18n.T(c, "tasks_sources_err_org_project")
	noAccErrMsg := i18n.T(c, "tasks_sources_no_account")
	savedMsg := i18n.T(c, "tasks_sources_saved")
	save := func() {
		if !canWrite || d.busy {
			return
		}
		target := strings.TrimSpace(d.target)
		if target == "" {
			d.problem = targetRequiredMsg
			return
		}
		var src service.ProjectSource
		if d.sourceID != "" {
			for _, existing := range sources {
				if existing.ID == d.sourceID {
					src = existing
					break
				}
			}
		}
		src.ID = d.sourceID
		src.Project = d.project
		src.Kind = d.kind
		if rawAcc := strings.TrimSpace(d.accountKey); rawAcc != "" {
			if accID, err := protocol.ParseConnectorAccountID(rawAcc); err == nil {
				src.Account = accID
			}
		} else if d.kind == service.SourceKindRSSFeed {
			src.Account = protocol.ConnectorAccountID{}
		}
		if d.kind != service.SourceKindRSSFeed && src.Account == (protocol.ConnectorAccountID{}) {
			d.problem = noAccErrMsg
			return
		}
		if d.sourceID == "" {
			src.Enabled = true
		}
		if d.contact != "" {
			src.SubscriptionContact = d.contact
		}
		src.Target = target
		src.Branch = strings.TrimSpace(d.branch)
		src.TwoWay = service.SourceTwoWay{
			CommentOnDelivered: d.commentOnDelivered,
			CommentOnDone:      d.commentOnDone,
			CloseIssueOnDone:   d.closeIssueOnDone,
		}
		switch d.kind {
		case service.SourceKindGitHubRepo, service.SourceKindGiteeRepo, service.SourceKindGiteaRepo, service.SourceKindBitbucketRepo:
			owner, repo, ok := strings.Cut(target, "/")
			if !ok || strings.TrimSpace(owner) == "" || strings.TrimSpace(repo) == "" {
				d.problem = ownerRepoErrMsg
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
				d.problem = orgProjErrMsg
				return
			}
			src.SentryOrg, src.SentryProject = strings.TrimSpace(org), strings.TrimSpace(proj)
		case service.SourceKindRSSFeed:
			src.FeedURL = target
		}
		d.busy = true
		d.problem = ""
		b.saveEngineeringSource(src, d.expectedRev, func(err error) {
			d.busy = false
			if err != nil {
				d.problem = err.Error()
				return
			}
			d.editing = false
			if d.contact != "" {
				closeDialog()
			}
			b.postToast(kit.Done, savedMsg)
		})
	}

	title := i18n.T(c, "tasks_sources_title")
	if d.contact != "" {
		title = i18n.T(c, "tasks_subscription_add")
		if d.sourceID != "" {
			title = i18n.T(c, "tasks_subscription_edit")
		}
	}
	kit.Dialog(c.Key("tasks-sources-dialog"), &open, func() {
		kit.DialogHeader(c, title)

		ui.Scroll(c.Key("body")).FillWidth().MaxHeight(min(max(h-220, 220), 600)).Children(func() {
			ui.Column(c.Key("content")).FillWidth().Gap(kit.FormFieldGap).Children(func() {
				if d.editing {
					if d.contact != "" {
						label := i18n.T(c, "tasks_subscription_project")
						renderStackedField(c, "project", label, true, func() {
							var opts []kit.SelectOption
							for _, p := range b.charterProjects() {
								opts = append(opts, kit.SelectOption{Value: p.ProjectID.String(), Label: p.Name})
							}
							value := d.project.String()
							_, changed := kit.SelectField(c.Key("project-picker"), "tasks-subscription-project", &value, kit.SelectProps{Label: label, Options: opts, Disabled: d.busy || !canWrite || d.sourceID != ""})
							if changed {
								if pid, err := protocol.ParseProjectID(value); err == nil {
									d.project = pid
									d.problem = ""
								}
							}
						})
					}
					renderStackedField(c, "kind", i18n.T(c, "tasks_sources_kind"), true, func() {
						opts := make([]kit.SelectOption, 0, len(engineeringSourceKinds))
						for _, k := range engineeringSourceKinds {
							opts = append(opts, kit.SelectOption{Value: string(k), Label: engineeringSourceLabel(c, k)})
						}
						val := string(d.kind)
						_, changed := kit.SelectField(c.Key("sel"), "tasks-source-kind", &val, kit.SelectProps{
							Options:  opts,
							Disabled: d.sourceID != "" || d.busy,
						})
						if changed {
							d.kind = service.SourceKind(val)
							d.accountKey = ""
							d.problem = ""
							b.connectorAccounts(true)
						}
					})
					accounts := matchingConnectorAccounts(b.connectorAccounts(false), d.kind)
					if d.kind != service.SourceKindRSSFeed || len(accounts) > 0 {
						renderStackedField(c, "account", i18n.T(c, "tasks_sources_account"), d.kind != service.SourceKindRSSFeed, func() {
							if len(accounts) == 0 {
								ui.Text(c.Key("no-acc"), i18n.T(c, "tasks_sources_no_account")).FontSize(kit.RowFont).TextColor(pal.MutedForeground)
								return
							}
							accOpts := make([]kit.SelectOption, 0, len(accounts)+1)
							if d.kind == service.SourceKindRSSFeed {
								accOpts = append(accOpts, kit.SelectOption{Value: "", Label: i18n.T(c, "tasks_sources_no_auth")})
							}
							for _, acc := range accounts {
								label := cmp.Or(strings.TrimSpace(acc.Label), strings.TrimSpace(acc.Account), acc.ID.String())
								accOpts = append(accOpts, kit.SelectOption{Value: acc.ID.String(), Label: label})
							}
							if d.accountKey == "" && d.kind != service.SourceKindRSSFeed && len(accounts) > 0 {
								d.accountKey = accounts[0].ID.String()
							}
							kit.SelectField(c.Key("acc-sel"), "tasks-source-account", &d.accountKey, kit.SelectProps{
								Options:  accOpts,
								Disabled: !canWrite || d.busy,
							})
						})
					}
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
						ui.Column(c.Key("twoway")).FillWidth().Gap(10).Children(func() {
							ui.Checkbox(c.Key("deliv"), &d.commentOnDelivered, i18n.T(c, "tasks_sources_two_way_delivered")).Disabled(!canWrite || d.busy)
							ui.Checkbox(c.Key("done"), &d.commentOnDone, i18n.T(c, "tasks_sources_two_way_done")).Disabled(!canWrite || d.busy)
							ui.Checkbox(c.Key("close"), &d.closeIssueOnDone, i18n.T(c, "tasks_sources_two_way_close")).Disabled(!canWrite || d.busy)
						})
					}
					if d.problem != "" {
						ui.Text(c.Key("err"), d.problem).FontSize(kit.RowFont).TextColor(pal.Danger)
					}
					return
				}

				if len(sources) == 0 {
					kit.EmptyBox(c, "empty", i18n.T(c, "tasks_sources_empty"))
					return
				}
				for _, s := range sources {
					src := s
					ui.Row(c.Key(src.ID)).FillWidth().Padding(8, 10).Radius(pal.Radius).Gap(8).AlignItems(ui.Center).
						Background(pal.Foreground.Alpha(0.04)).Children(func() {
						ui.Column(c.Key("info")).Grow(1).MinWidth(0).Gap(kit.TitleGap).Children(func() {
							ui.Text(c.Key("target"), cmp.Or(engineeringSourceTarget(src), src.ID)).FontSize(kit.RowFont).TextColor(pal.Foreground).SingleLine().Ellipsis("…")
							ui.Text(c.Key("kind"), engineeringSourceLabel(c, src.Kind)).FontSize(kit.RowFont).TextColor(pal.MutedForeground).SingleLine()
						})
						polledTpl := i18n.T(c, "tasks_sources_polled", "count", "__COUNT__")
						deletedMsg := i18n.T(c, "tasks_sources_deleted")
						kit.IconButton(c.Key("poll"), icons.RotateCw, i18n.T(c, "tasks_sources_poll_now"), 28, false).
							Disabled(d.polling).OnClick(func() {
							d.polling = true
							b.pollEngineeringSources(src.Project, src.ID, func(count int, err error) {
								d.polling = false
								if err != nil {
									b.postFailedToast(err.Error())
									return
								}
								b.postToast(kit.Done, strings.ReplaceAll(polledTpl, "__COUNT__", fmt.Sprint(count)))
							})
						})
						kit.IconButton(c.Key("edit"), icons.Settings2, i18n.T(c, "tasks_project_configure"), 28, false).
							Disabled(!canWrite).OnClick(func() {
							b.connectorAccounts(true)
							d.startEdit(src)
						})
						kit.IconButton(c.Key("del"), icons.Trash, i18n.T(c, "tasks_sources_delete"), 28, false).
							Disabled(!canWrite || d.busy).OnClick(func() {
							d.busy = true
							b.deleteEngineeringSource(src.Project, src.ID, src.Revision, func(err error) {
								d.busy = false
								if err != nil {
									b.postFailedToast(err.Error())
									return
								}
								b.postToast(kit.Done, deletedMsg)
							})
						})
					})
				}
			})
		})

		kit.DialogFooter(c, func() {
			if d.editing {
				kit.Secondary(c.Key("back"), i18n.T(c, "tasks_charter_cancel")).Disabled(d.busy).OnClick(func() {
					if d.contact != "" {
						closeDialog()
						return
					}
					d.editing = false
					d.problem = ""
				})
				kit.PrimaryBusy(c.Key("save"), i18n.T(c, "tasks_charter_save"), !canWrite || d.busy, d.busy).OnClick(save)
			} else {
				kit.Secondary(c.Key("close"), i18n.T(c, "tasks_charter_cancel")).OnClick(closeDialog)
				addLabel := i18n.T(c, "tasks_sources_add")
				kit.Primary(c.Key("add"), addLabel, !canWrite || d.busy).OnClick(func() {
					b.connectorAccounts(true)
					d.startAdd()
				}).Children(func() {
					ui.Text(c, addLabel).FontSize(kit.RowFont)
				})
			}
		})
	}, kit.DialogOptions{Close: closeDialog}).Width(width).Label(title)
	if !open {
		closeDialog()
	}
}
