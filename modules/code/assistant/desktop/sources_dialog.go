package desktop

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type sourcesDialogState struct {
	open                                      bool
	pageLifetime                              uint64
	project                                   protocol.ProjectID
	editingForm                               bool
	sourceID                                  string
	expectedRevision                          uint64
	kind                                      service.SourceKind
	accountKey                                string
	enabled                                   bool
	target, packageID, feishuApp, feishuOwner string
	owner                                     string
	repo                                      string
	branch                                    string
	labelsText                                string
	includeIssues                             bool
	includePRs                                bool
	includeCI                                 bool
	sentryOrg                                 string
	sentryProject                             string
	sentryQuery                               string
	commentOnDone                             bool
	closeIssueOnDone                          bool
	commentOnDelivered                        bool
	deleteAsk                                 bool
	deleteTarget                              service.ProjectSource
	busy                                      bool
	polling                                   bool
	problem                                   string
	attempt                                   int
	pollAttempt                               int
	// The open form's Cancel and Save, drawn in the settings' footer in
	// place of their own; set each frame the form is drawn.
	formCancel, formSubmit func()
	formLocked             bool
}

type sourcesUIKey struct{}

func sourcesUIOf(c *ui.Context) *sourcesDialogState {
	return ui.Local(c.Root(), sourcesUIKey{}, func() sourcesDialogState { return sourcesDialogState{} })
}

func (f *sourcesDialogState) close() {
	f.open = false
	f.editingForm = false
	f.deleteAsk = false
	f.deleteTarget = service.ProjectSource{}
	f.busy = false
	f.polling = false
	f.problem = ""
	f.attempt++
	f.pollAttempt++
}

func (f *sourcesDialogState) startAdd(s screen) {
	f.editingForm = true
	f.deleteAsk = false
	f.deleteTarget = service.ProjectSource{}
	f.sourceID = ""
	f.expectedRevision = 0
	f.kind = service.SourceKindGitHubRepo
	f.accountKey = defaultAccountKeyForKind(s.SourceAccounts, f.kind)
	f.enabled = true
	f.target, f.packageID, f.feishuApp, f.feishuOwner = "", "", "", ""
	f.owner = ""
	f.repo = ""
	f.branch = ""
	f.labelsText = ""
	f.includeIssues = true
	f.includePRs = true
	f.includeCI = false
	f.sentryOrg = ""
	f.sentryProject = ""
	f.sentryQuery = "is:unresolved"
	f.commentOnDone = true
	f.closeIssueOnDone = false
	f.commentOnDelivered = false
	f.problem = ""
}

func (f *sourcesDialogState) startEdit(src service.ProjectSource) {
	f.editingForm = true
	f.deleteAsk = false
	f.deleteTarget = service.ProjectSource{}
	f.sourceID = src.ID
	f.expectedRevision = src.Revision
	f.kind = src.Kind
	f.accountKey = src.Account.String()
	f.enabled = src.Enabled
	f.target, f.packageID, f.feishuApp, f.feishuOwner = src.Target, src.PackageID, src.FeishuAppID, src.FeishuOwner
	f.owner = src.Owner
	f.repo = src.Repo
	f.branch = src.Branch
	f.labelsText = strings.Join(src.Labels, ", ")
	f.includeIssues = src.IncludeIssues
	f.includePRs = src.IncludePRs
	f.includeCI = src.IncludeCI
	f.sentryOrg = src.SentryOrg
	f.sentryProject = src.SentryProject
	f.sentryQuery = src.SentryQuery
	f.commentOnDone = src.TwoWay.CommentOnDone
	f.closeIssueOnDone = src.TwoWay.CloseIssueOnDone
	f.commentOnDelivered = src.TwoWay.CommentOnDelivered
	f.problem = ""
}

func accountMatchesSourceKind(acct protocol.ConnectorAccountSummary, kind service.SourceKind) bool {
	switch kind {
	case service.SourceKindGitHubRepo:
		return strings.EqualFold(string(acct.Kind), string(protocol.ConnectorKindGitHub))
	case service.SourceKindSentryProject:
		return strings.EqualFold(string(acct.Kind), string(protocol.ConnectorKindSentry))
	default:
		return false
	}
}

func defaultAccountKeyForKind(accounts []protocol.ConnectorAccountSummary, kind service.SourceKind) string {
	for _, acct := range accounts {
		if acct.Enabled && accountMatchesSourceKind(acct, kind) {
			return acct.ID.String()
		}
	}
	for _, acct := range accounts {
		if accountMatchesSourceKind(acct, kind) {
			return acct.ID.String()
		}
	}
	return ""
}

func sourceAccountSelectOptions(accounts []protocol.ConnectorAccountSummary, kind service.SourceKind) []kit.SelectOption {
	var out []kit.SelectOption
	for _, acct := range accounts {
		if !accountMatchesSourceKind(acct, kind) {
			continue
		}
		label := strings.TrimSpace(acct.Label)
		if acct.AccountName != "" {
			if label != "" {
				label += " (" + acct.AccountName + ")"
			} else {
				label = acct.AccountName
			}
		}
		if label == "" {
			label = string(acct.Kind)
		}
		if len(acct.AllowedHosts) > 0 && acct.AllowedHosts[0] != "" {
			label += " — " + acct.AllowedHosts[0]
		}
		out = append(out, kit.SelectOption{
			Value: acct.ID.String(),
			Label: label,
		})
	}
	return out
}

func parseLabelsCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if clean := strings.TrimSpace(part); clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

func sourceDisplayTarget(src service.ProjectSource) string {
	switch src.Kind {
	case service.SourceKindGitHubRepo:
		target := src.Owner + "/" + src.Repo
		if src.Branch != "" {
			target += " (" + src.Branch + ")"
		}
		return target
	case service.SourceKindSentryProject:
		return src.SentryOrg + "/" + src.SentryProject
	case service.SourceKindPlugin:
		return src.PackageID + " / " + src.Target
	case service.SourceKindFeishu:
		return src.Target
	default:
		return src.ID
	}
}

func sourceKindLabel(c *ui.Context, kind service.SourceKind) string {
	switch kind {
	case service.SourceKindGitHubRepo:
		return i18n.T(c, "assistant_source_kind_github")
	case service.SourceKindSentryProject:
		return i18n.T(c, "assistant_source_kind_sentry")
	case service.SourceKindFeishu:
		return i18n.T(c, "assistant_source_feishu")
	case service.SourceKindPlugin:
		return i18n.T(c, "assistant_source_plugin")
	default:
		return string(kind)
	}
}

func sourceSwitchRow(c *ui.Context, key, title string, value *bool, locked bool) {
	if locked {
		current := *value
		kit.SwitchRow(c, key, title, "", &current)
		return
	}
	kit.SwitchRow(c, key, title, "", value)
}

// sync drops a hidden page's stuck save or sync, and the form when the
// settings move to another project.
func (f *sourcesDialogState) sync(project protocol.ProjectID, pageLifetime uint64) {
	if f.pageLifetime != pageLifetime {
		f.pageLifetime = pageLifetime
		if f.busy || f.polling {
			f.busy, f.polling = false, false
			f.attempt++
			f.pollAttempt++
		}
	}
	if f.project != project {
		f.close()
		f.project = project
	}
}

// sourceFormOpen reports whether the sources pane shows its add/edit form,
// whose actions then take the settings' footer.
func (f *sourcesDialogState) sourceFormOpen() bool { return f.editingForm && f.formSubmit != nil }

// renderSourceFormActions is the open source form's Cancel and Save source.
func renderSourceFormActions(c *ui.Context, f *sourcesDialogState) {
	kit.Secondary(c.Key("source-cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(f.busy).OnClick(f.formCancel)
	kit.PrimaryBusy(c.Key("source-save"), i18n.T(c, "assistant_source_save"), f.formLocked, f.busy).OnClick(f.formSubmit)
}

// renderSourcesPane is project settings' external sources section: the
// sources list with sync and add, or the add/edit form in its place. Each
// change saves at once, apart from the settings' own Save; the form's own
// Cancel and Save source replace those in the footer while it is open.
func renderSourcesPane(c *ui.Context, s screen, a screenActions, project protocol.ProjectID) {
	f := sourcesUIOf(c)
	f.sync(project, s.PageLifetime)
	p, m := theme.Of(c), metricsOf(c)
	tasks := taskUIOf(c)
	locked := f.busy || f.polling || !s.CanWrite

	var projectSources []service.ProjectSource
	for _, src := range s.Sources {
		if src.Project == f.project {
			projectSources = append(projectSources, src)
		}
	}
	// Pick the first matching connector account once accounts load.
	if f.editingForm && f.accountKey == "" && len(s.SourceAccounts) > 0 {
		f.accountKey = defaultAccountKeyForKind(s.SourceAccounts, f.kind)
	}
	cancel := func() {
		if !f.busy {
			f.editingForm, f.problem = false, ""
		}
	}
	submitForm := func() {
		if locked || a.SaveProjectSource == nil {
			return
		}
		acctID, err := protocol.ParseConnectorAccountID(strings.TrimSpace(f.accountKey))
		if f.kind.Polled() && (err != nil || acctID == (protocol.ConnectorAccountID{})) {
			f.problem = i18n.T(c, "assistant_source_account_required")
			return
		}
		draft := service.ProjectSource{
			ID: f.sourceID, Project: f.project, Kind: f.kind, Account: acctID, Enabled: f.enabled,
			Target: strings.TrimSpace(f.target), PackageID: f.packageID, FeishuAppID: strings.TrimSpace(f.feishuApp), FeishuOwner: strings.TrimSpace(f.feishuOwner),
			Owner: strings.TrimSpace(f.owner), Repo: strings.TrimSpace(f.repo), Branch: strings.TrimSpace(f.branch),
			IncludeIssues: f.includeIssues, IncludePRs: f.includePRs, IncludeCI: f.includeCI,
			Labels:    parseLabelsCSV(f.labelsText),
			SentryOrg: strings.TrimSpace(f.sentryOrg), SentryProject: strings.TrimSpace(f.sentryProject), SentryQuery: strings.TrimSpace(f.sentryQuery),
			TwoWay: service.SourceTwoWay{CommentOnDone: f.commentOnDone, CloseIssueOnDone: f.closeIssueOnDone, CommentOnDelivered: f.commentOnDelivered},
		}
		f.busy, f.problem = true, ""
		f.attempt++
		attempt := f.attempt
		a.SaveProjectSource(draft, f.expectedRevision, func(err error) {
			if f.attempt != attempt {
				return
			}
			f.busy = false
			if err != nil {
				f.problem = err.Error()
				return
			}
			tasks.finish(c, nil, i18n.T(c, "assistant_source_saved"))
			f.editingForm, f.problem = false, ""
		})
	}
	pollNow := func(sourceID string) {
		if locked || a.PollProjectSources == nil {
			return
		}
		f.polling, f.problem = true, ""
		f.pollAttempt++
		attempt := f.pollAttempt
		a.PollProjectSources(f.project, sourceID, func(newCount int, err error) {
			if f.pollAttempt != attempt {
				return
			}
			f.polling = false
			if err != nil {
				f.problem = err.Error()
				return
			}
			tasks.finish(c, nil, i18n.T(c, "assistant_source_synced", "count", fmt.Sprint(newCount)))
		})
	}
	pane := ui.Column(c.Key("sources-pane")).FillWidth().Gap(m.inset)
	if f.editingForm {
		pane.OnShortcut(ui.Cmd, ui.KeyEnter, submitForm)
		pane.OnShortcut(0, ui.KeyEscape, cancel)
	}
	pane.Children(func() {
		if !f.editingForm {
			ui.Row(c.Key("actions")).FillWidth().Gap(m.item).Justify(ui.End).AlignItems(ui.Center).Children(func() {
				if slices.ContainsFunc(projectSources, func(src service.ProjectSource) bool { return src.Kind.Polled() && src.Enabled }) && a.PollProjectSources != nil {
					kit.Secondary(c.Key("sync-all"), i18n.T(c, "assistant_source_sync_now")).
						Disabled(locked).OnClick(func() { pollNow("") })
				}
				if len(projectSources) < service.MaxProjectSources {
					kit.Secondary(c.Key("add"), i18n.T(c, "assistant_source_add")).Disabled(locked).OnClick(func() {
						f.startAdd(s)
						if a.RefreshSourceAccounts != nil {
							a.RefreshSourceAccounts()
						}
					})
				}
			})
			renderSourcesList(c, a, f, projectSources, locked, pollNow)
		} else {
			renderSourceEditForm(c, s, a, f, locked, submitForm)
			f.formCancel, f.formSubmit, f.formLocked = cancel, submitForm, locked
		}
		if f.problem != "" {
			ui.Text(c.Key("problem"), f.problem).FillWidth().FontSize(kit.RowFont).TextColor(p.Danger)
		}
	})
	if f.deleteAsk {
		target := f.deleteTarget
		choice := kit.Confirm(c.Key("source-delete"), &f.deleteAsk, kit.Confirmation{
			Title:       i18n.T(c, "assistant_source_delete_title"),
			Message:     i18n.T(c, "assistant_source_delete_message", "source", sourceDisplayTarget(target)),
			Buttons:     []string{i18n.T(c, "assistant_group_cancel"), i18n.T(c, "assistant_source_delete_confirm")},
			Default:     0,
			Cancel:      0,
			Destructive: []int{1},
		})
		if choice == 1 && !f.busy && a.DeleteProjectSource != nil {
			f.busy, f.problem = true, ""
			f.attempt++
			attempt := f.attempt
			a.DeleteProjectSource(target.Project, target.ID, target.Revision, func(err error) {
				if f.attempt != attempt {
					return
				}
				f.busy = false
				if err != nil {
					f.problem = err.Error()
					return
				}
				tasks.finish(c, nil, i18n.T(c, "assistant_source_deleted"))
			})
		}
		if choice >= 0 {
			f.deleteTarget = service.ProjectSource{}
		}
	}
}

func renderSourcesList(
	c *ui.Context,
	a screenActions,
	f *sourcesDialogState,
	sources []service.ProjectSource,
	locked bool,
	pollNow func(string),
) {
	p, m := theme.Of(c), metricsOf(c)
	if len(sources) == 0 {
		ui.Column(c.Key("empty")).FillWidth().Padding(m.pane, m.inset).Gap(m.item).Center().Children(func() {
			kit.Result(c, kit.ResultProps{
				Icon:     icons.Network,
				Title:    i18n.T(c, "assistant_sources_empty"),
				SubTitle: i18n.T(c, "assistant_sources_empty_hint"),
			})
		})
		return
	}
	for _, src := range sources {
		src := src
		ui.Column(c.Key(src.ID)).FillWidth().Padding(m.cardInset).Gap(kit.TitleGap).
			Radius(p.RadiusLg).Border(1, p.Border).Background(subtleSurfaceFill(p)).Children(func() {
			ui.Row(c.Key("top")).FillWidth().Gap(m.item).AlignItems(ui.Center).Children(func() {
				kit.Badge(c.Key("kind"), sourceKindLabel(c, src.Kind), kit.Neutral).Shrink(0)
				ui.Text(c.Key("target"), sourceDisplayTarget(src)).FontSize(kit.RowFont).TextColor(p.Foreground).
					SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
				if !src.Enabled {
					kit.Badge(c.Key("paused"), i18n.T(c, "assistant_source_disabled"), kit.Neutral).Shrink(0)
				}
				if src.Kind.Polled() && a.PollProjectSources != nil {
					kit.IconButton(c.Key("sync"), icons.RotateCw, i18n.T(c, "assistant_source_sync_now"), m.control, false).
						Disabled(locked || f.polling).OnClick(func() { pollNow(src.ID) })
				}
				kit.Secondary(c.Key("edit"), i18n.T(c, "assistant_task_edit")).Disabled(locked).OnClick(func() {
					f.startEdit(src)
					if a.RefreshSourceAccounts != nil {
						a.RefreshSourceAccounts()
					}
				})
				if a.DeleteProjectSource != nil {
					delBtn := kit.IconButton(c.Key("delete"), icons.Trash, i18n.T(c, "assistant_source_delete"), m.control, false).
						Disabled(locked).OnClick(func() {
						f.deleteAsk = true
						f.deleteTarget = src
					})
					kit.Tooltip(c, delBtn, i18n.T(c, "assistant_source_delete"))
				}
			})

			var meta []string
			if src.Kind == service.SourceKindGitHubRepo {
				if src.IncludeIssues {
					meta = append(meta, i18n.T(c, "assistant_source_include_issues"))
				}
				if src.IncludePRs {
					meta = append(meta, i18n.T(c, "assistant_source_include_prs"))
				}
				if src.IncludeCI {
					meta = append(meta, i18n.T(c, "assistant_source_include_ci"))
				}
			} else if src.SentryQuery != "" {
				meta = append(meta, src.SentryQuery)
			}
			if src.Kind.Polled() && src.Cursor.LastPolledAt > 0 {
				meta = append(meta, i18n.T(c, "assistant_source_last_synced", "time", taskStamp(c, src.Cursor.LastPolledAt, 0)))
			} else if src.Kind.Polled() {
				meta = append(meta, i18n.T(c, "assistant_source_never_synced"))
			}
			kit.Tags(c.Key("meta"), meta...)

			if src.Cursor.LastError != "" {
				ui.Text(c.Key("err"), src.Cursor.LastError).FillWidth().FontSize(kit.RowFont).TextColor(p.Danger).MaxLines(2).Ellipsis("…")
			}
			for _, id := range slices.Sorted(maps.Keys(src.UnconfirmedWrites)) {
				detail := i18n.T(c, "assistant_source_inspect_write", "target", src.UnconfirmedWrites[id])
				ui.Text(c.Key("unconfirmed-"+id), detail).FillWidth().FontSize(kit.RowFont).TextColor(p.Danger)
			}
		})
	}
}

func renderSourceEditForm(
	c *ui.Context,
	s screen,
	a screenActions,
	f *sourcesDialogState,
	locked bool,
	submit func(),
) {
	p, m := theme.Of(c), metricsOf(c)

	taskStackField(c, "kind", i18n.T(c, "assistant_source_kind"), func() {
		kinds := []service.SourceKind{service.SourceKindGitHubRepo, service.SourceKindSentryProject, service.SourceKindFeishu, service.SourceKindPlugin}
		labels := []string{
			sourceKindLabel(c, service.SourceKindGitHubRepo),
			sourceKindLabel(c, service.SourceKindSentryProject), sourceKindLabel(c, service.SourceKindFeishu), sourceKindLabel(c, service.SourceKindPlugin),
		}
		kindIdx := 0
		for i, k := range kinds {
			if k == f.kind {
				kindIdx = i
				break
			}
		}
		seg := kit.Segmented(c, "kind-seg", &kindIdx, labels, kit.SegmentedProps{Disabled: locked || f.expectedRevision > 0}).
			Label(i18n.T(c, "assistant_source_kind"))
		if seg.Changed() && kindIdx >= 0 && kindIdx < len(kinds) && kinds[kindIdx] != f.kind {
			f.kind = kinds[kindIdx]
			f.accountKey = defaultAccountKeyForKind(s.SourceAccounts, f.kind)
			f.problem = ""
		}
	})

	if f.kind.Polled() {
		taskStackField(c, "account", i18n.T(c, "assistant_source_account"), func() {
			options := sourceAccountSelectOptions(s.SourceAccounts, f.kind)
			ui.Row(c.Key("acct-row")).FillWidth().Gap(m.tight).AlignItems(ui.Center).Children(func() {
				ui.Box(c.Key("dd")).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					el, changed := kit.SelectField(c.Key("account-dd"), "assistant-source-account", &f.accountKey, kit.SelectProps{
						Label:       i18n.T(c, "assistant_source_account"),
						Placeholder: i18n.T(c, "assistant_source_choose_account"),
						Options:     options,
						Disabled:    locked,
					})
					el.FillWidth()
					if changed {
						f.problem = ""
					}
				})
				if a.RefreshSourceAccounts != nil {
					kit.IconButton(c.Key("refresh"), icons.RotateCw, i18n.T(c, "assistant_source_refresh_accounts"), m.control, false).
						Disabled(s.SourceAccountsLoading).OnClick(a.RefreshSourceAccounts)
				}
			})
			if len(options) == 0 {
				hint := i18n.T(c, "assistant_source_no_accounts")
				if s.SourceAccountsError != "" {
					hint = s.SourceAccountsError
				}
				ui.Text(c.Key("no-acct"), hint).FontSize(kit.RowFont).TextColor(p.Description())
			}
		})

	}
	sourceSwitchRow(c, "enabled", i18n.T(c, "assistant_source_enabled"), &f.enabled, locked)

	switch f.kind {
	case service.SourceKindFeishu, service.SourceKindPlugin:
		field := func(key string, value *string, readOnly bool) {
			label := i18n.T(c, key)
			taskField(c, key, label, func() {
				ui.TextInput(c.Key(key+"-input"), value).Label(label).FillWidth().Disabled(locked || readOnly).OnSubmit(submit)
			})
		}
		existing := f.expectedRevision > 0
		if f.kind == service.SourceKindFeishu {
			field("assistant_source_app_id", &f.feishuApp, existing)
			field("assistant_source_group_id", &f.target, existing)
			field("assistant_source_owner_open", &f.feishuOwner, false)
			app := strings.ToUpper(strings.TrimSpace(f.feishuApp))
			if app == "" {
				app = "CLI_<APP_ID>"
			}
			ui.Text(c.Key("secret-hint"), i18n.T(c, "assistant_source_secret_env", "key", "SAILRY_FEISHU_APP_SECRET_FILE_"+app)).FontSize(kit.RowFont).TextColor(p.Description())
		} else {
			opts := make([]kit.SelectOption, 0, len(s.SourcePackages))
			for _, name := range s.SourcePackages {
				opts = append(opts, kit.SelectOption{Value: name, Label: name})
			}
			taskField(c, "plugin", i18n.T(c, "assistant_source_plugin"), func() {
				el, _ := kit.SelectField(c.Key("plugin-field"), "source-plugin", &f.packageID, kit.SelectProps{Options: opts, Label: i18n.T(c, "assistant_source_plugin"), Disabled: locked || existing})
				el.FillWidth()
			})
			field("assistant_source_target", &f.target, existing)
			sourceSwitchRow(c, "plugin-delivered", i18n.T(c, "assistant_source_comment_on_delivered"), &f.commentOnDelivered, locked)
			sourceSwitchRow(c, "plugin-done", i18n.T(c, "assistant_source_comment_on_done"), &f.commentOnDone, locked)
		}
	case service.SourceKindGitHubRepo:
		ui.Row(c.Key("gh-repo-row")).FillWidth().Gap(m.item).AlignItems(ui.Start).Children(func() {
			taskField(c, "owner", i18n.T(c, "assistant_source_owner"), func() {
				ui.TextInput(c.Key("owner-in"), &f.owner).
					Label(i18n.T(c, "assistant_source_owner")).
					Placeholder("org").FillWidth().Disabled(locked).OnSubmit(submit)
			})
			taskField(c, "repo", i18n.T(c, "assistant_source_repo"), func() {
				ui.TextInput(c.Key("repo-in"), &f.repo).
					Label(i18n.T(c, "assistant_source_repo")).
					Placeholder("repo").FillWidth().Disabled(locked).OnSubmit(submit)
			})
		})
		ui.Row(c.Key("gh-filter-row")).FillWidth().Gap(m.item).AlignItems(ui.Start).Children(func() {
			taskField(c, "branch", i18n.T(c, "assistant_source_branch"), func() {
				ui.TextInput(c.Key("branch-in"), &f.branch).
					Label(i18n.T(c, "assistant_source_branch")).
					Placeholder("main").FillWidth().Disabled(locked).OnSubmit(submit)
			})
			taskField(c, "labels", i18n.T(c, "assistant_source_labels"), func() {
				ui.TextInput(c.Key("labels-in"), &f.labelsText).
					Label(i18n.T(c, "assistant_source_labels")).
					Placeholder("bug, p0").FillWidth().Disabled(locked).OnSubmit(submit)
			})
		})
		taskStackField(c, "poll-feeds", i18n.T(c, "assistant_source_feeds"), func() {
			ui.Column(c.Key("feeds-col")).FillWidth().Children(func() {
				sourceSwitchRow(c, "issues", i18n.T(c, "assistant_source_include_issues"), &f.includeIssues, locked)
				sourceSwitchRow(c, "prs", i18n.T(c, "assistant_source_include_prs"), &f.includePRs, locked)
				sourceSwitchRow(c, "ci", i18n.T(c, "assistant_source_include_ci"), &f.includeCI, locked)
			})
		})
		taskStackField(c, "two-way", i18n.T(c, "assistant_source_two_way"), func() {
			ui.Column(c.Key("tw-col")).FillWidth().Children(func() {
				sourceSwitchRow(c, "comment-done", i18n.T(c, "assistant_source_comment_on_done"), &f.commentOnDone, locked)
				sourceSwitchRow(c, "close-done", i18n.T(c, "assistant_source_close_on_done"), &f.closeIssueOnDone, locked)
				sourceSwitchRow(c, "comment-delivered", i18n.T(c, "assistant_source_comment_on_delivered"), &f.commentOnDelivered, locked)
			})
		})

	case service.SourceKindSentryProject:
		ui.Row(c.Key("sentry-row")).FillWidth().Gap(m.item).AlignItems(ui.Start).Children(func() {
			taskField(c, "org", i18n.T(c, "assistant_source_sentry_org"), func() {
				ui.TextInput(c.Key("org-in"), &f.sentryOrg).
					Label(i18n.T(c, "assistant_source_sentry_org")).
					Placeholder("org-slug").FillWidth().Disabled(locked).OnSubmit(submit)
			})
			taskField(c, "project", i18n.T(c, "assistant_source_sentry_project"), func() {
				ui.TextInput(c.Key("proj-in"), &f.sentryProject).
					Label(i18n.T(c, "assistant_source_sentry_project")).
					Placeholder("project-slug").FillWidth().Disabled(locked).OnSubmit(submit)
			})
		})
		taskStackField(c, "query", i18n.T(c, "assistant_source_sentry_query"), func() {
			ui.TextInput(c.Key("query-in"), &f.sentryQuery).
				Label(i18n.T(c, "assistant_source_sentry_query")).
				Placeholder("is:unresolved").FillWidth().Disabled(locked).OnSubmit(submit)
		})
		taskStackField(c, "two-way", i18n.T(c, "assistant_source_two_way"), func() {
			sourceSwitchRow(c, "note-delivered", i18n.T(c, "assistant_source_comment_on_delivered"), &f.commentOnDelivered, locked)
			sourceSwitchRow(c, "note-done", i18n.T(c, "assistant_source_comment_on_done"), &f.commentOnDone, locked)
			sourceSwitchRow(c, "resolve-done", i18n.T(c, "assistant_source_resolve_on_done"), &f.closeIssueOnDone, locked)
		})
	}
}
