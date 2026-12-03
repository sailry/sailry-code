package desktop

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type sourcesDialogState struct {
	open                                                            bool
	pageLifetime                                                    uint64
	project                                                         protocol.ProjectID
	editingForm                                                     bool
	sourceID                                                        string
	expectedRevision                                                uint64
	kind                                                            service.SourceKind
	accountKey                                                      string
	enabled                                                         bool
	target, packageID, feishuApp, feishuOwner, channelName          string
	targetRecipient                                                 string
	allowOwnerCommands                                              bool
	ownerExternalID                                                 string
	pluginConfig                                                    map[string]string
	gitlabPath, linearTeam, linearStates, jiraKey, jiraJQL, feedURL string
	owner                                                           string
	repo                                                            string
	branch                                                          string
	labelsText                                                      string
	includeIssues                                                   bool
	includePRs                                                      bool
	includeCI                                                       bool
	sentryOrg                                                       string
	sentryProject                                                   string
	sentryQuery                                                     string
	commentOnDone                                                   bool
	closeIssueOnDone                                                bool
	commentOnDelivered                                              bool
	// advanced shows the form's optional filters and write-backs, folded
	// away unless a source being edited already uses them.
	advanced     bool
	deleteAsk    bool
	deleteTarget service.ProjectSource
	// choosingKind is a new source's first step; initialForm is the form as
	// opened, to tell unsaved changes when stepping back.
	choosingKind             bool
	initialForm              string
	discardAsk, discardClose bool
	busy                     bool
	polling                  bool
	problem                  string
	attempt                  int
	pollAttempt              int
}

type sourcesUIKey struct{}

func sourcesUIOf(c *ui.Context) *sourcesDialogState {
	return ui.Local(c.Root(), sourcesUIKey{}, func() sourcesDialogState { return sourcesDialogState{} })
}

func (f *sourcesDialogState) close() {
	f.open = false
	f.leaveForm()
	f.deleteAsk = false
	f.deleteTarget = service.ProjectSource{}
	f.busy = false
	f.polling = false
	f.problem = ""
	f.attempt++
	f.pollAttempt++
}

func (f *sourcesDialogState) startAdd() {
	f.editingForm, f.choosingKind = true, true
	f.deleteAsk, f.deleteTarget = false, service.ProjectSource{}
	f.discardAsk, f.discardClose = false, false
	f.sourceID, f.expectedRevision = "", 0
	f.problem = ""
}

// chooseKind opens a new source's form for kind with its defaults.
func (f *sourcesDialogState) chooseKind(s screen, kind service.SourceKind) {
	f.choosingKind = false
	f.kind = kind
	f.accountKey = defaultAccountKeyForKind(s.SourceAccounts, kind)
	f.enabled = true
	f.target, f.packageID, f.feishuApp, f.feishuOwner, f.channelName = "", "", "", "", ""
	f.targetRecipient, f.allowOwnerCommands, f.ownerExternalID, f.pluginConfig = "", false, "", map[string]string{}
	f.gitlabPath, f.linearTeam, f.linearStates, f.jiraKey, f.jiraJQL, f.feedURL = "", "", "", "", "", ""
	f.owner, f.repo, f.branch, f.labelsText = "", "", "", ""
	f.includeIssues = kind != service.SourceKindBitbucketRepo
	f.includePRs = true
	f.includeCI = kind == service.SourceKindBitbucketRepo
	f.sentryOrg, f.sentryProject, f.sentryQuery = "", "", "is:unresolved"
	f.commentOnDone, f.closeIssueOnDone, f.commentOnDelivered = false, false, false
	f.problem = ""
	f.initialForm = f.formKey()
}

// formKey is the form's content, to tell unsaved changes.
func (f *sourcesDialogState) formKey() string {
	return fmt.Sprint(f.kind, f.accountKey, f.enabled, f.target, f.packageID, f.feishuApp, f.feishuOwner, f.channelName,
		f.targetRecipient, f.allowOwnerCommands, f.ownerExternalID, f.pluginConfig, f.gitlabPath, f.linearTeam, f.linearStates,
		f.jiraKey, f.jiraJQL, f.feedURL, f.owner, f.repo, f.branch, f.labelsText, f.includeIssues, f.includePRs, f.includeCI,
		f.sentryOrg, f.sentryProject, f.sentryQuery, f.commentOnDone, f.closeIssueOnDone, f.commentOnDelivered)
}

// back steps from a source to the list, asking first when its form has
// changes; closeAll then also closes project settings.
func (f *sourcesDialogState) back(closeAll bool) bool {
	if f.busy {
		return false
	}
	if !f.choosingKind && f.formKey() != f.initialForm {
		f.discardAsk, f.discardClose = true, closeAll
		return false
	}
	f.leaveForm()
	return true
}

func (f *sourcesDialogState) leaveForm() {
	f.editingForm, f.choosingKind = false, false
	f.discardAsk, f.discardClose = false, false
	f.problem = ""
}

func (f *sourcesDialogState) startEdit(src service.ProjectSource) {
	f.editingForm = true
	f.deleteAsk = false
	f.deleteTarget = service.ProjectSource{}
	f.sourceID = src.ID
	f.expectedRevision = src.Revision
	f.kind = src.Kind
	f.accountKey = ""
	if src.Account != (protocol.ConnectorAccountID{}) {
		f.accountKey = src.Account.String()
	}
	f.enabled = src.Enabled
	f.target, f.packageID, f.feishuApp, f.feishuOwner, f.channelName = src.Target, src.PackageID, src.FeishuAppID, src.FeishuOwner, src.Name
	f.targetRecipient = src.TargetRecipient
	f.allowOwnerCommands = src.AllowOwnerCommands
	f.ownerExternalID = src.OwnerExternalID
	f.pluginConfig = maps.Clone(src.Config)
	if f.pluginConfig == nil {
		f.pluginConfig = map[string]string{}
	}
	f.gitlabPath, f.linearTeam, f.linearStates = src.GitLabProjectPath, src.LinearTeamKey, strings.Join(src.LinearStates, ", ")
	f.jiraKey, f.jiraJQL, f.feedURL = src.JiraProjectKey, src.JiraJQL, src.FeedURL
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
	f.advanced = f.branch != "" || f.labelsText != "" || f.linearStates != "" || f.jiraJQL != "" || f.sentryQuery != "" ||
		f.commentOnDone || f.closeIssueOnDone || f.commentOnDelivered
	f.problem = ""
	f.choosingKind, f.discardAsk, f.discardClose = false, false, false
	f.initialForm = f.formKey()
}

func accountMatchesSourceKind(acct protocol.ConnectorAccountSummary, kind service.SourceKind) bool {
	if kind.ConnectorKind() == "" || !strings.EqualFold(string(acct.Kind), string(kind.ConnectorKind())) {
		return false
	}
	return true
}

func preferredSourceDisplayHost(hosts []string, kind service.SourceKind) string {
	if len(hosts) == 0 {
		return ""
	}
	if kind == service.SourceKindGitHubRepo {
		var fallback string
		for _, raw := range hosts {
			h := strings.TrimSpace(raw)
			if strings.EqualFold(h, "api.github.com") {
				return h
			}
			lower := strings.ToLower(h)
			if fallback == "" && h != "" && lower != "api.githubcopilot.com" && !strings.HasSuffix(lower, ".githubcopilot.com") {
				fallback = h
			}
		}
		if fallback != "" {
			return fallback
		}
	}
	return strings.TrimSpace(hosts[0])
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
		if host := preferredSourceDisplayHost(acct.AllowedHosts, kind); host != "" {
			label += " — " + host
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
	case service.SourceKindGitLabProject:
		return src.GitLabProjectPath
	case service.SourceKindLinearTeam:
		return src.LinearTeamKey
	case service.SourceKindJiraProject:
		return src.JiraProjectKey
	case service.SourceKindRSSFeed:
		return src.FeedURL
	case service.SourceKindGitHubRepo, service.SourceKindGiteeRepo, service.SourceKindGiteaRepo, service.SourceKindBitbucketRepo:
		target := src.Owner + "/" + src.Repo
		if src.Branch != "" {
			target += " (" + src.Branch + ")"
		}
		return target
	case service.SourceKindSentryProject:
		return src.SentryOrg + "/" + src.SentryProject
	case service.SourceKindPlugin:
		if name := strings.TrimSpace(src.Name); name != "" {
			return name
		}
		if src.Target != "" {
			return src.PackageID + " / " + src.Target
		}
		return src.PackageID
	case service.SourceKindFeishu, service.SourceKindChannel:
		if name := strings.TrimSpace(src.Name); name != "" {
			return name
		}
		if src.Target != "" {
			return src.Target
		}
		if d, ok := service.BuiltinChannelDriver(src.Driver); ok {
			return d.Label
		}
		return src.ID
	default:
		return src.ID
	}
}

func sourceKindLabel(c *ui.Context, kind service.SourceKind) string {
	switch kind {
	case service.SourceKindGiteeRepo:
		return "Gitee"
	case service.SourceKindGitLabProject:
		return "GitLab"
	case service.SourceKindGiteaRepo:
		return "Gitea / Forgejo"
	case service.SourceKindBitbucketRepo:
		return "Bitbucket"
	case service.SourceKindLinearTeam:
		return "Linear"
	case service.SourceKindJiraProject:
		return "Jira"
	case service.SourceKindRSSFeed:
		return i18n.T(c, "assistant_source_feed")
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

func sourceSwitchRow(c *ui.Context, key, title, hint string, value *bool, locked bool) {
	if locked {
		current := *value
		kit.SwitchRow(c, key, title, hint, &current)
		return
	}
	kit.SwitchRow(c, key, title, hint, value)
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

func projectSourcesFor(s screen, project protocol.ProjectID) []service.ProjectSource {
	var out []service.ProjectSource
	for _, src := range s.Sources {
		if src.Project == project && src.TargetRecipient == "" {
			out = append(out, src)
		}
	}
	return out
}

const pollSyncedCountPlaceholder = "__COUNT__"

func startPollProjectSources(tasks *taskBoardUI, syncedTemplate string, a screenActions, f *sourcesDialogState, locked bool, sourceID string) {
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
			// Per-source sync errors are persisted to each source's Cursor.LastError
			// and rendered inside that source's own card.
			return
		}
		tasks.finish(nil, strings.ReplaceAll(syncedTemplate, pollSyncedCountPlaceholder, fmt.Sprint(newCount)))
	})
}

func pollProjectSources(c *ui.Context, a screenActions, f *sourcesDialogState, locked bool, sourceID string) {
	if locked || a.PollProjectSources == nil {
		return
	}
	tasks := taskUIOf(c)
	syncedTemplate := i18n.T(c, "assistant_source_synced", "count", pollSyncedCountPlaceholder)
	startPollProjectSources(tasks, syncedTemplate, a, f, locked, sourceID)
}

// renderSourcesToolbar renders the sync and add buttons on the right of the
// project settings tab row when the Sources tab is active.
func renderSourcesToolbar(c *ui.Context, s screen, a screenActions, project protocol.ProjectID) {
	f := sourcesUIOf(c)
	f.sync(project, s.PageLifetime)
	locked := f.busy || f.polling || !s.CanWrite
	projectSources := projectSourcesFor(s, f.project)
	if slices.ContainsFunc(projectSources, func(src service.ProjectSource) bool { return src.Kind.Polled() && src.Enabled }) && a.PollProjectSources != nil {
		label := i18n.T(c, "assistant_source_sync_now")
		kit.IconButton(c.Key("sync-all"), icons.RotateCw, label, 28, false).Tooltip(label).
			Disabled(locked).OnClick(func() { pollProjectSources(c, a, f, locked, "") })
	}
	if len(projectSources) < service.MaxProjectSources {
		label := i18n.T(c, "assistant_source_add")
		kit.IconButton(c.Key("add"), icons.Plus, label, 28, false).Tooltip(label).Disabled(locked).OnClick(func() {
			f.startAdd()
			if a.RefreshSourceAccounts != nil {
				a.RefreshSourceAccounts()
			}
		})
	}
}

// renderSourcesPane is project settings' external sources list. Adding or
// editing a source steps into renderSourceDrillIn within the same dialog.
func renderSourcesPane(c *ui.Context, s screen, a screenActions, project protocol.ProjectID) {
	f := sourcesUIOf(c)
	f.sync(project, s.PageLifetime)
	m := metricsOf(c)
	tasks := taskUIOf(c)
	locked := f.busy || f.polling || !s.CanWrite

	projectSources := projectSourcesFor(s, f.project)
	pollNow := func(sourceID string) { pollProjectSources(c, a, f, locked, sourceID) }
	ui.Column(c.Key("sources-pane")).FillWidth().Gap(m.inset).Children(func() {
		renderSourcesList(c, a, f, projectSources, locked, pollNow)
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
			deletedMsg := i18n.T(c, "assistant_source_deleted")
			f.busy, f.problem = true, ""
			f.attempt++
			attempt := f.attempt
			a.DeleteProjectSource(target.Project, target.ID, target.Revision, func(err error) {
				if f.attempt != attempt {
					return
				}
				f.busy = false
				if err != nil {
					tasks.finish(err, "")
					return
				}
				tasks.finish(nil, deletedMsg)
			})
		}
		if choice >= 0 {
			f.deleteTarget = service.ProjectSource{}
		}
	}
}

// sourceKindChoices are the kinds a new source can be, in the picker's order.
var sourceKindChoices = []service.SourceKind{
	service.SourceKindGitHubRepo, service.SourceKindGitLabProject, service.SourceKindGiteeRepo, service.SourceKindGiteaRepo,
	service.SourceKindBitbucketRepo, service.SourceKindSentryProject, service.SourceKindLinearTeam, service.SourceKindJiraProject,
	service.SourceKindRSSFeed, service.SourceKindPlugin,
}

// sourceKindIcon is a kind's brand mark, or a generic glyph for feeds and
// plugin sources.
func sourceKindIcon(kind service.SourceKind) *ui.SVG {
	brands := map[service.SourceKind]string{
		service.SourceKindGitHubRepo: "github", service.SourceKindGitLabProject: "gitlab", service.SourceKindGiteeRepo: "gitee",
		service.SourceKindGiteaRepo: "gitea", service.SourceKindBitbucketRepo: "bitbucket", service.SourceKindSentryProject: "sentry",
		service.SourceKindLinearTeam: "linear", service.SourceKindJiraProject: "jira",
	}
	if mark := icons.Brand(brands[kind]); mark != nil {
		return mark
	}
	if kind == service.SourceKindPlugin {
		return icons.Grid2
	}
	return icons.Network
}

func sourceKindHint(c *ui.Context, kind service.SourceKind) string {
	switch kind {
	case service.SourceKindSentryProject:
		return i18n.T(c, "assistant_source_kind_hint_errors")
	case service.SourceKindLinearTeam, service.SourceKindJiraProject:
		return i18n.T(c, "assistant_source_kind_hint_tracker")
	case service.SourceKindRSSFeed:
		return i18n.T(c, "assistant_source_kind_hint_feed")
	case service.SourceKindPlugin:
		return i18n.T(c, "assistant_source_kind_hint_plugin")
	}
	return i18n.T(c, "assistant_source_kind_hint_repo")
}

// connectedAccountLabel names the first enabled connector account a kind
// can read with, or "" when it has none yet.
func connectedAccountLabel(accounts []protocol.ConnectorAccountSummary, kind service.SourceKind) string {
	if kind.ConnectorKind() == "" {
		return ""
	}
	for _, acct := range accounts {
		if acct.Enabled && accountMatchesSourceKind(acct, kind) {
			return cmp.Or(strings.TrimSpace(acct.AccountName), acct.Label)
		}
	}
	return ""
}

// renderSourceKindPicker is a new source's first step: what it reads from.
func renderSourceKindPicker(c *ui.Context, s screen, f *sourcesDialogState, width float32, locked bool) {
	p, m := theme.Of(c), metricsOf(c)
	tile := max((width-2*m.item)/3, 120)
	ui.Row(c.Key("kinds")).FillWidth().Wrap().Gap(m.item).Children(func() {
		for _, kind := range sourceKindChoices {
			kind := kind
			label := sourceKindLabel(c, kind)
			b := ui.ButtonBase(c.Key(string(kind))).Label(label).Disabled(locked).Cursor(ui.CursorPointer).FocusRingColor(p.Ring).
				Width(tile).Padding(m.item+m.tight, m.item+m.tight).Radius(p.RadiusLg).Border(1, p.Border).Gap(m.item).AlignItems(ui.Center).
				OnClick(func() { f.chooseKind(s, kind) })
			fill := p.Secondary
			if b.Hovered() && !locked {
				fill = p.Hover
			}
			b.Background(fill).Children(func() {
				ui.Icon(c.Key("icon"), sourceKindIcon(kind)).FontSize(20).TextColor(p.Foreground).Shrink(0)
				ui.Column(c.Key("texts")).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c.Key("label"), label).FontSize(kit.RowFont).TextColor(p.Foreground).SingleLine().Ellipsis("…")
					hint := sourceKindHint(c, kind)
					if account := connectedAccountLabel(s.SourceAccounts, kind); account != "" {
						hint = i18n.T(c, "assistant_source_kind_connected", "account", account)
					}
					ui.Text(c.Key("hint"), hint).FontSize(14).TextColor(p.HeadingInk()).SingleLine().Ellipsis("…")
				})
			})
		}
	})
}

// renderSourceDrillIn is project settings stepped into one source: a new
// source's kind, then its form, with a back arrow to the list. Escape steps
// back as well; closeSettings closes project settings altogether.
func renderSourceDrillIn(c *ui.Context, s screen, a screenActions, project protocol.ProjectID, width float32, closeSettings func()) {
	f := sourcesUIOf(c)
	f.sync(project, s.PageLifetime)
	if !f.editingForm {
		return
	}
	p, m := theme.Of(c), metricsOf(c)
	tasks := taskUIOf(c)
	locked := f.busy || f.polling || !s.CanWrite
	if f.accountKey == "" && len(s.SourceAccounts) > 0 && !f.choosingKind {
		pristine := f.formKey() == f.initialForm
		f.accountKey = defaultAccountKeyForKind(s.SourceAccounts, f.kind)
		if pristine {
			f.initialForm = f.formKey()
		}
	}
	submitForm := func() {
		if locked || f.choosingKind || a.SaveProjectSource == nil {
			return
		}
		acctID, err := protocol.ParseConnectorAccountID(strings.TrimSpace(f.accountKey))
		if f.kind.ConnectorKind() != "" && (err != nil || acctID == (protocol.ConnectorAccountID{})) {
			f.problem = i18n.T(c, "assistant_source_account_required")
			return
		}
		if f.kind == service.SourceKindPlugin {
			if f.problem = missingPluginField(c, s, f); f.problem != "" {
				return
			}
		}
		var cleanCfg map[string]string
		if f.kind == service.SourceKindPlugin && len(f.pluginConfig) > 0 {
			cleanCfg = map[string]string{}
			for k, v := range f.pluginConfig {
				if kt, vt := strings.TrimSpace(k), strings.TrimSpace(v); kt != "" && vt != "" {
					cleanCfg[kt] = vt
				}
			}
			if len(cleanCfg) == 0 {
				cleanCfg = nil
			}
		}
		draft := service.ProjectSource{
			ID: f.sourceID, Project: f.project, Kind: f.kind, Account: acctID, Enabled: f.enabled,
			Target: strings.TrimSpace(f.target), PackageID: f.packageID,
			TargetRecipient: strings.TrimSpace(f.targetRecipient), AllowOwnerCommands: f.allowOwnerCommands,
			OwnerExternalID: strings.TrimSpace(f.ownerExternalID), Config: cleanCfg,
			FeishuAppID: strings.TrimSpace(f.feishuApp), FeishuOwner: strings.TrimSpace(f.feishuOwner),
			Owner: strings.TrimSpace(f.owner), Repo: strings.TrimSpace(f.repo), Branch: strings.TrimSpace(f.branch),
			IncludeIssues: f.includeIssues, IncludePRs: f.includePRs, IncludeCI: f.includeCI,
			GitLabProjectPath: strings.TrimSpace(f.gitlabPath), LinearTeamKey: strings.TrimSpace(f.linearTeam), LinearStates: parseLabelsCSV(f.linearStates),
			JiraProjectKey: strings.TrimSpace(f.jiraKey), JiraJQL: strings.TrimSpace(f.jiraJQL), FeedURL: strings.TrimSpace(f.feedURL),
			Labels:    parseLabelsCSV(f.labelsText),
			SentryOrg: strings.TrimSpace(f.sentryOrg), SentryProject: strings.TrimSpace(f.sentryProject), SentryQuery: strings.TrimSpace(f.sentryQuery),
			TwoWay: service.SourceTwoWay{CommentOnDone: f.commentOnDone, CloseIssueOnDone: f.closeIssueOnDone, CommentOnDelivered: f.commentOnDelivered},
		}
		added := f.expectedRevision == 0
		savedMsg := i18n.T(c, "assistant_source_saved")
		syncedTemplate := i18n.T(c, "assistant_source_synced", "count", pollSyncedCountPlaceholder)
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
			f.leaveForm()
			tasks.finish(nil, savedMsg)
			// A new source fills the Inbox right away instead of at the next heartbeat.
			if added && draft.Enabled && draft.Kind.Polled() {
				startPollProjectSources(tasks, syncedTemplate, a, f, false, "")
			}
		})
	}
	heading := i18n.T(c, "assistant_source_add")
	switch {
	case f.choosingKind:
		heading = i18n.T(c, "assistant_source_choose_kind")
	case f.expectedRevision > 0:
		heading = i18n.T(c, "assistant_source_edit")
	}
	view := ui.Column(c.Key("source-drill")).FillWidth().Shrink(1).MinHeight(0).Gap(m.inset)
	view.OnShortcut(0, ui.KeyEscape, func() { f.back(false) })
	if !f.choosingKind {
		view.OnShortcut(ui.Cmd, ui.KeyEnter, submitForm)
	}
	view.Children(func() {
		ui.Row(c.Key("head")).FillWidth().Shrink(0).MinHeight(m.control).AlignItems(ui.Center).Padding(0, 32, 0, 0).Gap(m.tight).Children(func() {
			kit.IconButton(c.Key("back"), iconArrowLeft, i18n.T(c, "assistant_source_back"), m.control, false).Disabled(f.busy).OnClick(func() { f.back(false) })
			ui.Text(c.Key("title"), heading).FontSize(m.heading).FontWeight(600).TextColor(p.PopoverForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			if !f.choosingKind {
				kit.Badge(c.Key("kind"), sourceKindLabel(c, f.kind), kit.Neutral).Shrink(0)
			}
		})
		ui.Scroll(c.Key("body")).FillWidth().Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c.Key("fields")).FillWidth().PaddingEnd(m.item).Gap(m.inset).Children(func() {
				if f.choosingKind {
					renderSourceKindPicker(c, s, f, width-m.item, locked)
					return
				}
				renderSourceEditForm(c, s, a, f, locked, submitForm)
			})
		})
		if f.choosingKind {
			return
		}
		ui.Row(c.Key("actions")).FillWidth().Shrink(0).Gap(m.item).Padding(m.item, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			if f.problem != "" {
				ui.Text(c.Key("problem"), f.problem).FontSize(14).TextColor(p.Danger).Grow(1).Shrink(1).MinWidth(0).MaxLines(2)
			} else {
				ui.Box(c.Key("gap")).Grow(1)
			}
			kit.Secondary(c.Key("source-cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(f.busy).OnClick(func() { f.back(false) })
			kit.PrimaryBusy(c.Key("source-save"), i18n.T(c, "assistant_task_save"), locked, f.busy).OnClick(submitForm)
		})
	})
	if f.discardAsk {
		choice := kit.Confirm(c.Key("source-discard"), &f.discardAsk, kit.Confirmation{
			Title:       i18n.T(c, "assistant_source_discard_title"),
			Message:     i18n.T(c, "assistant_source_discard_message"),
			Buttons:     []string{i18n.T(c, "assistant_source_keep_editing"), i18n.T(c, "assistant_source_discard")},
			Default:     0,
			Cancel:      0,
			Destructive: []int{1},
		})
		if choice == 1 {
			closeAll := f.discardClose
			f.leaveForm()
			if closeAll && closeSettings != nil {
				closeSettings()
			}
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
	m := metricsOf(c)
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
	ui.Column(c.Key("rows")).FillWidth().Gap(2).Children(func() {
		for _, src := range sources {
			renderSourceRow(c, a, f, src, locked, pollNow)
		}
	})
}

// renderSourceRow is one source on the pane: its mark, what it reads over
// what it pulls, and its sync state at the end, with its menu on hover. A
// failed sync shows its error under the row.
func renderSourceRow(c *ui.Context, a screenActions, f *sourcesDialogState, src service.ProjectSource, locked bool, pollNow func(string)) {
	p, m := theme.Of(c), metricsOf(c)
	editable := !locked && src.Kind != service.SourceKindFeishu
	edit := func() {
		if !editable {
			return
		}
		f.startEdit(src)
		if a.RefreshSourceAccounts != nil {
			a.RefreshSourceAccounts()
		}
	}
	var pulls []string
	switch src.Kind {
	case service.SourceKindGitHubRepo, service.SourceKindGitLabProject, service.SourceKindBitbucketRepo, service.SourceKindGiteeRepo, service.SourceKindGiteaRepo:
		if src.IncludeIssues {
			pulls = append(pulls, i18n.T(c, "assistant_source_include_issues"))
		}
		if src.IncludePRs {
			pulls = append(pulls, i18n.T(c, "assistant_source_include_prs"))
		}
		if src.IncludeCI {
			pulls = append(pulls, i18n.T(c, "assistant_source_include_ci"))
		}
		if len(src.Labels) > 0 {
			pulls = append(pulls, strings.Join(src.Labels, ", "))
		}
	case service.SourceKindSentryProject:
		pulls = append(pulls, cmp.Or(src.SentryQuery, "is:unresolved"))
	}
	detail := sourceKindLabel(c, src.Kind)
	if len(pulls) > 0 {
		detail += " · " + strings.Join(pulls, " · ")
	}
	// The row fills on hover; its body opens the source and its menu sits
	// beside the body, not inside it.
	row := ui.Row(c.Key(src.ID)).FillWidth().MinWidth(0).Padding(0, inspectorInset, 0, 0).Radius(8).Gap(8).AlignItems(ui.Center)
	if row.Hovered() && editable {
		row.Background(p.Hover)
	}
	row.Children(func() {
		ui.ButtonBase(c.Key("open")).Label(sourceDisplayTarget(src)).Cursor(ui.CursorPointer).FocusRingColor(p.Ring).
			Disabled(!editable).OnClick(edit).Grow(1).Shrink(1).MinWidth(0).Padding(8, 0, 8, inspectorInset).Radius(8).Gap(12).
			AlignItems(ui.Center).Children(func() { renderSourceRowBody(c, src, detail) })
		sourceMoreMenu(c, "source-"+src.ID, locked, func(menu *kit.Menu) {
			if src.Kind.Polled() && a.PollProjectSources != nil && menu.Item(i18n.T(c, "assistant_source_sync_now")).Disabled(!src.Enabled).Chosen() {
				pollNow(src.ID)
			}
			if src.Kind != service.SourceKindFeishu && menu.Item(i18n.T(c, "assistant_contact_configure")).Chosen() {
				edit()
			}
			if a.DeleteProjectSource != nil {
				menu.Separator()
				if menu.Item(i18n.T(c, "assistant_contact_delete")).Chosen() {
					f.deleteAsk, f.deleteTarget = true, src
				}
			}
		})
	})
	if src.Cursor.LastError != "" {
		ui.Text(c.Key(src.ID+"-error"), src.Cursor.LastError).FillWidth().Padding(0, inspectorInset, 4, inspectorInset+44).
			FontSize(m.title).TextColor(p.Danger).MaxLines(2).Ellipsis("…").Selectable()
	}
	for _, id := range slices.Sorted(maps.Keys(src.UnconfirmedWrites)) {
		detail := i18n.T(c, "assistant_source_inspect_write", "target", src.UnconfirmedWrites[id])
		kit.Alert(c, src.ID+"-unconfirmed-"+id, kit.Caution, detail, nil)
	}
}

// renderSourceRowBody is a source row's mark, what it reads over what it
// pulls, and its sync state.
func renderSourceRowBody(c *ui.Context, src service.ProjectSource, detail string) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Box(c.Key("mark")).Size(32, 32).Radius(8).Background(p.Secondary).Center().Shrink(0).Children(func() {
		ui.Icon(c.Key("icon"), sourceKindIcon(src.Kind)).FontSize(16).TextColor(p.Foreground)
	})
	ui.Column(c.Key("texts")).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
		ui.Text(c.Key("target"), sourceDisplayTarget(src)).FontSize(m.title).TextColor(p.Foreground).SingleLine().Ellipsis("…").FillWidth()
		ui.Text(c.Key("detail"), detail).FontSize(m.title).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").FillWidth()
	})
	renderSourceSyncState(c, src)
}

// renderSourceSyncState is a source's sync at a glance: a dot and when it
// last synced, that it failed, or that it is paused.
func renderSourceSyncState(c *ui.Context, src service.ProjectSource) {
	p, m := theme.Of(c), metricsOf(c)
	tone, text, tip := p.Description(), "", ""
	switch {
	case !src.Enabled:
		text = i18n.T(c, "assistant_source_disabled")
	case src.Cursor.LastError != "":
		tone, text, tip = p.Danger, i18n.T(c, "assistant_source_sync_failed"), src.Cursor.LastError
	case !src.Kind.Polled():
		return
	case src.Cursor.LastPolledAt > 0:
		t := time.UnixMilli(src.Cursor.LastPolledAt).Local()
		tone, text, tip = p.Success, t.Format("01-02 15:04"), t.Format("2006-01-02 15:04:05")
	default:
		text = i18n.T(c, "assistant_source_never_synced")
	}
	state := ui.Row(c.Key("sync")).Shrink(0).Gap(6).AlignItems(ui.Center).Children(func() {
		inspectorDot(c, "dot", 7, tone)
		ui.Text(c.Key("text"), text).FontSize(m.title).TextColor(p.MutedForeground).SingleLine()
	})
	if tip != "" {
		kit.Tooltip(c, state, tip)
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

	if f.kind.ConnectorKind() != "" {
		taskStackField(c, "account", i18n.T(c, "assistant_source_account"), func() {
			options := sourceAccountSelectOptions(s.SourceAccounts, f.kind)
			el, changed := kit.SelectField(c.Key("account-dd"), "assistant-source-account", &f.accountKey, kit.SelectProps{
				Label:       i18n.T(c, "assistant_source_account"),
				Placeholder: i18n.T(c, "assistant_source_choose_account"),
				Options:     options,
				Disabled:    locked,
				Footer: func(menu *kit.Menu) {
					if a.RefreshSourceAccounts == nil {
						return
					}
					if len(options) > 0 {
						menu.Separator()
					}
					if menu.Item(i18n.T(c, "assistant_source_refresh_accounts")).Icon(icons.RotateCw).Disabled(s.SourceAccountsLoading).Chosen() {
						a.RefreshSourceAccounts()
					}
				},
			})
			el.FillWidth()
			if changed {
				f.problem = ""
			}
			if len(options) == 0 {
				hint := i18n.T(c, "assistant_source_no_accounts")
				if s.SourceAccountsError != "" {
					hint = s.SourceAccountsError
				}
				// Accounts are the connectors page's; a source only picks one.
				ui.Row(c.Key("no-acct")).FillWidth().Gap(m.item).AlignItems(ui.Center).Children(func() {
					ui.Text(c.Key("hint"), hint).FontSize(m.title).TextColor(p.HeadingInk()).Grow(1).Shrink(1).MinWidth(0)
					if a.OpenConnectors != nil {
						kit.Secondary(c.Key("connectors"), i18n.T(c, "assistant_source_open_connectors")).Shrink(0).OnClick(a.OpenConnectors)
					}
				})
			}
		})
	}

	field := func(key string, value *string, hint string) {
		label := i18n.T(c, key)
		taskStackField(c, key, label, func() {
			ui.TextInput(c.Key(key+"-input"), value).Label(label).Placeholder(hint).FillWidth().Disabled(locked).OnSubmit(submit)
		})
	}
	switch f.kind {
	case service.SourceKindPlugin:
		renderPluginFields(c, s, a, f, nil, locked, submit)
	case service.SourceKindGitLabProject:
		field("assistant_source_gitlab_path", &f.gitlabPath, "group/subgroup/repo")
	case service.SourceKindGitHubRepo, service.SourceKindGiteaRepo, service.SourceKindGiteeRepo, service.SourceKindBitbucketRepo:
		field("assistant_source_owner", &f.owner, "")
		field("assistant_source_repo", &f.repo, "")
	case service.SourceKindLinearTeam:
		field("assistant_source_team_key", &f.linearTeam, "ENG")
	case service.SourceKindJiraProject:
		field("assistant_source_jira_key", &f.jiraKey, "PROJ")
	case service.SourceKindRSSFeed:
		field("assistant_source_feed_url", &f.feedURL, "https://")
		opts := []kit.SelectOption{{Value: "", Label: i18n.T(c, "assistant_feed_anonymous")}}
		for _, acct := range s.SourceAccounts {
			if acct.Enabled && service.FeedAccountAllowsURL(strings.TrimSpace(f.feedURL), acct.AllowedHosts) {
				opts = append(opts, kit.SelectOption{Value: acct.ID.String(), Label: acct.Label})
			}
		}
		if f.accountKey != "" && !slices.ContainsFunc(opts, func(opt kit.SelectOption) bool { return opt.Value == f.accountKey }) {
			f.accountKey = ""
		}
		label := i18n.T(c, "assistant_source_account")
		taskStackField(c, "feed-account", label, func() {
			el, _ := kit.SelectField(c.Key("rss-acct"), "feed-account", &f.accountKey, kit.SelectProps{Label: label, Options: opts, Disabled: locked})
			el.FillWidth()
		})
	case service.SourceKindSentryProject:
		field("assistant_source_sentry_org", &f.sentryOrg, "")
		field("assistant_source_sentry_project", &f.sentryProject, "")
	}
	repoFeeds := f.kind == service.SourceKindGitHubRepo || f.kind == service.SourceKindGitLabProject || f.kind == service.SourceKindBitbucketRepo || f.kind == service.SourceKindGiteeRepo || f.kind == service.SourceKindGiteaRepo
	ui.Column(c.Key("sync-section")).FillWidth().Gap(m.item).Children(func() {
		title := i18n.T(c, "assistant_source_enabled")
		if repoFeeds {
			title = i18n.T(c, "assistant_source_feeds")
		}
		ui.Text(c.Key("label"), title).FontSize(m.title).TextColor(p.Description())
		kit.Card(c.Key("sync-card"), func() {
			sourceSwitchRow(c, "enabled", i18n.T(c, "assistant_source_enabled"), i18n.T(c, "assistant_source_enabled_hint"), &f.enabled, locked)
			if repoFeeds {
				sourceSwitchRow(c, "issues", i18n.T(c, "assistant_source_include_issues"), i18n.T(c, "assistant_source_include_issues_hint"), &f.includeIssues, locked)
				sourceSwitchRow(c, "prs", i18n.T(c, "assistant_source_include_prs"), i18n.T(c, "assistant_source_include_prs_hint"), &f.includePRs, locked)
				if f.kind != service.SourceKindGiteeRepo && f.kind != service.SourceKindGiteaRepo {
					sourceSwitchRow(c, "ci", i18n.T(c, "assistant_source_include_ci"), i18n.T(c, "assistant_source_include_ci_hint"), &f.includeCI, locked)
				}
			}
		})
	})
	// Filters and write-backs are optional; they fold under one toggle.
	filters := f.kind == service.SourceKindGitHubRepo || f.kind == service.SourceKindLinearTeam ||
		f.kind == service.SourceKindJiraProject || f.kind == service.SourceKindSentryProject
	twoWay := f.kind != service.SourceKindRSSFeed
	if !filters && !twoWay {
		return
	}
	more := ui.ButtonBase(c.Key("advanced")).Label(i18n.T(c, "assistant_source_advanced")).Expanded(f.advanced).Cursor(ui.CursorPointer).
		FocusRingColor(p.Ring).Height(m.control).Gap(m.tight).AlignItems(ui.Center).OnClick(func() { f.advanced = !f.advanced })
	ink := p.MutedForeground
	if more.Hovered() {
		ink = p.Foreground
	}
	more.Children(func() {
		ui.Text(c.Key("label"), i18n.T(c, "assistant_source_advanced")).FontSize(m.title).TextColor(ink).SingleLine()
		chevron := icons.ChevronRight
		if f.advanced {
			chevron = icons.ChevronDown
		}
		ui.Icon(c.Key("chevron"), chevron).FontSize(14).TextColor(ink)
	})
	if !f.advanced {
		return
	}
	switch f.kind {
	case service.SourceKindGitHubRepo:
		field("assistant_source_branch", &f.branch, "main")
		field("assistant_source_labels", &f.labelsText, "bug, p0")
	case service.SourceKindLinearTeam:
		field("assistant_source_linear_states", &f.linearStates, "Triage, Todo")
	case service.SourceKindJiraProject:
		field("assistant_source_jql", &f.jiraJQL, "")
	case service.SourceKindSentryProject:
		field("assistant_source_sentry_query", &f.sentryQuery, "is:unresolved")
	}
	if twoWay {
		ui.Column(c.Key("two-way-section")).FillWidth().Gap(m.item).Children(func() {
			ui.Text(c.Key("label"), i18n.T(c, "assistant_source_two_way")).FontSize(m.title).TextColor(p.Description())
			kit.Card(c.Key("two-way-card"), func() {
				sourceSwitchRow(c, "comment-done", i18n.T(c, "assistant_source_comment_on_done"), i18n.T(c, "assistant_source_comment_on_done_hint"), &f.commentOnDone, locked)
				sourceSwitchRow(c, "comment-delivered", i18n.T(c, "assistant_source_comment_on_delivered"), i18n.T(c, "assistant_source_comment_on_delivered_hint"), &f.commentOnDelivered, locked)
				if f.kind.Polled() {
					key := "assistant_source_close_on_done"
					if f.kind == service.SourceKindSentryProject {
						key = "assistant_source_resolve_on_done"
					}
					sourceSwitchRow(c, "close-done", i18n.T(c, key), i18n.T(c, key+"_hint"), &f.closeIssueOnDone, locked)
				}
			})
		})
	}
}

func localizedPluginText(c *ui.Context, nav pluginLocalizedText) string {
	language := c.Locale()
	if v := strings.TrimSpace(nav.Localized[language]); v != "" {
		return v
	}
	if lang, _, ok := strings.Cut(language, "-"); ok {
		if v := strings.TrimSpace(nav.Localized[lang]); v != "" {
			return v
		}
	}
	return strings.TrimSpace(nav.Default)
}
