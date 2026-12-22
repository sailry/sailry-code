package desktop

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Table sources collect feedback separately from group chat channels.
// Generic external IM channels belong exclusively to Harness modules/bot.
var engineeringSourceKinds = []service.SourceKind{
	service.SourceKindGitHubRepo,
	service.SourceKindBitable,
	service.SourceKindTencentDocs,
	service.SourceKindDingTable,
	service.SourceKindWeComTable,
	service.SourceKindGitLabProject,
	service.SourceKindGiteeRepo,
	service.SourceKindGiteaRepo,
	service.SourceKindBitbucketRepo,
	service.SourceKindLinearTeam,
	service.SourceKindJiraProject,
	service.SourceKindSentryProject,
	service.SourceKindRSSFeed,
	service.SourceKindWebhook,
}

type sourcesDialogState struct {
	fields, routing, options, status     revision
	advanced                             bool
	mode, instructions                   string
	selected                             []protocol.ProjectID
	plugin, name, resultField            string
	contact                              string
	open                                 bool
	project                              protocol.ProjectID
	sourceID                             string
	expectedRev                          uint64
	kind                                 service.SourceKind
	accountKey                           string
	target                               string
	branch                               string
	includeIssues, includePRs, includeCI bool
	commentOnDelivered                   bool
	commentOnDone                        bool
	closeIssueOnDone                     bool
	busy                                 bool
	problem                              string
}

func sourcesDialogOf(c *ui.Context) *sourcesDialogState { return &windowFor(c).sources }

func (b *boardView) editSource(c *ui.Context, src *service.ProjectSource, contact string) {
	d := sourcesDialogOf(c)
	if d.busy {
		return
	}
	*d = sourcesDialogState{open: true, contact: contact, mode: service.SourceCollect}
	if src == nil {
		d.changeKind(service.SourceKindGitHubRepo)
	} else {
		d.project = src.Project
		d.contact = src.SubscriptionContact
		d.startEdit(*src)
	}
	b.connectorAccounts(true)
	windowFor(c).sourceEditor.bump()
}

func (d *sourcesDialogState) changeKind(kind service.SourceKind) {
	d.kind = kind
	d.commentOnDelivered, d.commentOnDone, d.closeIssueOnDone = false, false, false
	d.resultField = ""
	d.includeIssues, d.includePRs, d.includeCI = false, false, false
	switch kind {
	case service.SourceKindGitHubRepo, service.SourceKindGitLabProject, service.SourceKindGiteeRepo, service.SourceKindGiteaRepo:
		d.includeIssues = true
	case service.SourceKindBitbucketRepo:
		d.includePRs = true
	}
	d.fields.bump()
}

func (d *sourcesDialogState) repository() bool {
	switch d.kind {
	case service.SourceKindGitHubRepo, service.SourceKindGitLabProject, service.SourceKindGiteeRepo, service.SourceKindGiteaRepo, service.SourceKindBitbucketRepo:
		return true
	}
	return false
}

func (d *sourcesDialogState) renderFeeds(c *ui.Context, locked bool) {
	if !d.repository() {
		return
	}
	renderStackedField(c, "feeds", i18n.T(c, "tasks_sources_feeds"), true, func() {
		ui.Row().Key("choices").Style(style.Width(style.Fill), style.Gap(14), style.Wrap(true)).Children(func() {
			if d.kind != service.SourceKindBitbucketRepo || d.includeIssues {
				ui.Checkbox(draftField(&d.includeIssues), "Issues").Key("issues").Disabled(locked)
			}
			label := "Pull requests"
			if d.kind == service.SourceKindGitLabProject {
				label = "Merge requests"
			}
			ui.Checkbox(draftField(&d.includePRs), label).Key("prs").Disabled(locked)
			if d.kind != service.SourceKindGiteaRepo && d.kind != service.SourceKindGiteeRepo {
				ui.Checkbox(draftField(&d.includeCI, d.fields.bump), i18n.T(c, "tasks_sources_ci")).Key("ci").Disabled(locked)
			}
		})
	})
}

func (d *sourcesDialogState) startEdit(src service.ProjectSource) {
	d.selected = src.ExecutionProjects()
	d.name, d.plugin = src.Name, src.PackageID
	d.mode, d.instructions, d.advanced = cmp.Or(src.Mode, service.SourceCollect), src.Instructions, false
	d.sourceID = src.ID
	d.expectedRev = src.Revision
	d.kind = src.Kind
	d.resultField = src.ResultField
	d.includeIssues, d.includePRs, d.includeCI = src.IncludeIssues, src.IncludePRs, src.IncludeCI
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
	case service.SourceKindTencentDocs, service.SourceKindDingTable, service.SourceKindWeComTable, service.SourceKindBitable:
		return src.Table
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
	if kind == service.SourceKindRSSFeed {
		return "http"
	}
	return string(kind.ConnectorKind())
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

func renderSourcesDialog(c *ui.Context, b *boardView) {
	w := mountTaskWindow(c)
	projection := b.observe(c)
	lastBinding := b.bindingID()
	ui.Watch(projection.binding.read, func(_, _ uint64) {
		next := b.bindingID()
		if next == lastBinding {
			return
		}
		lastBinding = next
		if w.sources.open || w.sources.busy {
			w.sources.open, w.sources.busy, w.sources.problem = false, false, ""
			w.sourceEditor.bump()
		}
	})
	ui.Dynamic(func() {
		w.sourceEditor.read()
		d := &w.sources
		if !d.open {
			return
		}
		binding := b.bindingID()
		projection.access.read()
		canWrite := b.canWriteTasks()
		pal := theme.Of(c)
		size := c.Size()
		open := ui.NewSignal(true)
		closeDialog := func() {
			if d.busy {
				return
			}
			d.open = false
			d.problem = ""
			w.sourceEditor.bump()
		}

		targetRequiredMsg := i18n.T(c, "tasks_sources_err_target_required")
		ownerRepoErrMsg := i18n.T(c, "tasks_sources_err_owner_repo")
		orgProjErrMsg := i18n.T(c, "tasks_sources_err_org_project")
		noAccErrMsg := i18n.T(c, "tasks_sources_no_account")
		savedMsg := i18n.T(c, "tasks_sources_saved")
		save := func() {
			defer d.status.bump()
			if binding != b.bindingID() || !b.canWriteTasks() || d.busy {
				return
			}
			target := strings.TrimSpace(d.target)
			if target == "" {
				d.problem = targetRequiredMsg
				return
			}
			var src service.ProjectSource
			if d.sourceID != "" {
				for _, existing := range b.snapshot().Sources {
					if existing.ID == d.sourceID {
						src = existing
						break
					}
				}
			}
			src.ID = d.sourceID
			if d.contact == "" {
				d.problem = i18n.T(c, "tasks_queue_choose_owner")
				return
			}
			if len(d.selected) == 0 || d.sourceID != "" && d.project == (protocol.ProjectID{}) {
				src.AdditionalProjects = append([]protocol.ProjectID(nil), d.selected...)
			} else {
				src.Project = d.selected[0]
				src.AdditionalProjects = append([]protocol.ProjectID(nil), d.selected[1:]...)
			}
			src.Name = d.name
			src.Mode = d.mode
			src.Instructions = d.instructions
			if d.kind == service.SourceKindPlugin {
				src.PackageID = d.plugin
			}

			src.Kind = d.kind
			if rawAcc := strings.TrimSpace(d.accountKey); rawAcc != "" {
				if accID, err := protocol.ParseConnectorAccountID(rawAcc); err == nil {
					src.Account = accID
				}
			} else if d.kind == service.SourceKindRSSFeed {
				src.Account = protocol.ConnectorAccountID{}
			}
			if d.kind.ConnectorKind() != "" && src.Account == (protocol.ConnectorAccountID{}) {
				d.problem = noAccErrMsg
				return
			}
			if d.sourceID == "" {
				src.Enabled = true
			}
			src.SubscriptionContact = d.contact
			if d.repository() && !d.includeIssues && !d.includePRs && !d.includeCI {
				d.problem = i18n.T(c, "tasks_sources_pick_feed")
				return
			}
			src.IncludeIssues, src.IncludePRs, src.IncludeCI = d.includeIssues, d.includePRs, d.includeCI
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
			case service.SourceKindTencentDocs, service.SourceKindDingTable, service.SourceKindWeComTable, service.SourceKindBitable:
				src.Table, src.ResultField = target, strings.TrimSpace(d.resultField)
			}
			d.busy = true
			d.problem = ""
			b.saveEngineeringSource(c, src, d.expectedRev, func(saved service.ProjectSource, err error) {
				d.busy = false
				defer d.status.bump()
				if err != nil {
					d.problem = err.Error()
					return
				}
				closeDialog()
				kit.Toast(c, kit.Done, savedMsg)
				// Start collection immediately without advancing automatic dispatch.
				if src.ID == "" && saved.Mode == service.SourceCollect {
					b.syncSource(saved)
				}
			})
		}

		title := i18n.T(c, "tasks_subscription_add")
		if d.sourceID != "" {
			title = i18n.T(c, "tasks_subscription_edit")
		}
		ui.Watch(open.Get, func(show, _ bool) {
			if !show {
				closeDialog()
			}
		})
		kit.Dialog(c, open, func(panel ui.Element) {
			panel.Label(title).Style(style.Width(func() float32 { return min(size.Get().Width-64, 520) }))
			kit.DialogHeader(c, title)

			ui.ScrollView().Key("body").Style(style.Width(style.Fill), style.MaxHeight(func() float32 {
				d.status.read()
				height := size.Get().Height - 220
				if d.problem != "" {
					height -= 50
				}
				return min(max(height, 220), 600)
			})).Children(func() {
				ui.Column().Key("content").Style(style.Width(style.Fill), style.Gap(kit.FormFieldGap)).Children(func() {
					ui.Dynamic(func() {
						d.fields.read()
						d.status.read()

						ui.Row().Key("provider").Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
							// Source packages and matching accounts can change independently.
							packageNames := ui.NewMemoFunc(func() []string {
								projection.accounts.read()
								b.mu.Lock()
								defer b.mu.Unlock()
								return slices.Clone(b.sourcePackages)
							}, slices.Equal)
							ui.Dynamic(func() {
								packages := packageNames.Get()
								ui.Column().Key("type").Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() {
									renderStackedField(c, "kind", i18n.T(c, "tasks_sources_kind"), true, func() {
										opts := make([]kit.SelectOption, 0, len(engineeringSourceKinds))
										for _, k := range engineeringSourceKinds {
											opts = append(opts, kit.SelectOption{Value: string(k), Label: engineeringSourceLabel(c, k)})
										}
										val := string(d.kind)
										if d.kind == service.SourceKindPlugin {
											val = "plugin:" + d.plugin
											if d.plugin != "" && !slices.Contains(packages, d.plugin) {
												packages = append(slices.Clone(packages), d.plugin)
											}
										}
										for _, pkg := range packages {
											opts = append(opts, kit.SelectOption{Value: "plugin:" + pkg, Label: pkg + " (" + engineeringSourceLabel(c, service.SourceKindPlugin) + ")"})
										}
										chosen := ui.NewSignal(val)
										kit.SelectField(c, "tasks-source-kind", chosen, kit.SelectProps{
											Options:  opts,
											Disabled: !canWrite || d.sourceID != "" || d.busy,
										})
										ui.Watch(chosen.Get, func(next, _ string) {
											if next == val {
												return
											}
											val = next
											d.changeKind(service.SourceKind(val))
											d.plugin = ""
											if pkg, ok := strings.CutPrefix(val, "plugin:"); ok {
												d.plugin = pkg
												d.kind = service.SourceKindPlugin
											}
											d.target = ""
											d.branch = ""
											d.accountKey = ""
											d.problem = ""
											d.status.bump()
											b.connectorAccounts(true)
										})
									})
								})
							})
							if d.kind == service.SourceKindWebhook || d.kind == service.SourceKindPlugin {
								return
							}
							options := ui.NewMemoFunc(func() []kit.SelectOption {
								projection.accounts.read()
								accounts := matchingConnectorAccounts(b.connectorAccounts(false), d.kind)
								if len(accounts) == 0 {
									return nil
								}
								accOpts := make([]kit.SelectOption, 0, len(accounts)+1)
								if d.kind == service.SourceKindRSSFeed {
									accOpts = append(accOpts, kit.SelectOption{Value: "", Label: i18n.T(c, "tasks_sources_no_auth")})
								}
								for _, acc := range accounts {
									label := cmp.Or(strings.TrimSpace(acc.Label), strings.TrimSpace(acc.Account), acc.ID.String())
									accOpts = append(accOpts, kit.SelectOption{Value: acc.ID.String(), Label: label})
								}
								return accOpts
							}, slices.Equal)
							type accountField struct{ show, inline bool }
							field := ui.NewMemo(func() accountField {
								projection.accounts.read()
								if d.kind == service.SourceKindRSSFeed {
									return accountField{show: len(options.Get()) > 0}
								}
								return accountField{show: true, inline: b.getServices().OpenConnectorAccount != nil}
							})
							ui.Dynamic(func() {
								control := field.Get()
								if !control.show {
									return
								}
								inline := control.inline
								ui.Column().Key("connection").Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() {
									renderStackedField(c, "account", i18n.T(c, "tasks_sources_account"), d.kind != service.SourceKindRSSFeed, func() {
										ui.Row().Key("account-row").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
											ui.Column().Key("account-field").Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() {
												ui.Dynamic(func() {
													accOpts := options.Get()
													if len(accOpts) == 0 {
														key := "tasks_sources_no_account"
														if inline {
															key = "tasks_queue_no_account"
														}
														ui.Text(i18n.T(c, key)).Key("no-acc").Style(style.FontSize(kit.RowFont), style.TextColor(pal.MutedForeground))
														return
													}
													if d.accountKey == "" && d.kind != service.SourceKindRSSFeed {
														d.accountKey = accOpts[0].Value
													}
													kit.SelectField(c, "tasks-source-account", draftField(&d.accountKey), kit.SelectProps{
														Options:  accOpts,
														Disabled: !canWrite || d.busy,
													})
												})
											})
											if inline {
												kit.IconButton(c, icons.Plus, i18n.T(c, "tasks_queue_add_account"), 32, false).Key("add-account").Disabled(!canWrite || d.busy).OnClick(func() {
													services := b.getServices()
													if services.OpenConnectorAccount != nil && services.OpenConnectorAccount(services.Node, connectorKindForSource(d.kind), func() { b.connectorAccounts(true) }) {
														d.problem = ""
														d.status.bump()
													} else {
														d.problem = noAccErrMsg
														d.status.bump()
													}
												})
											}
										})
									})
								})
							})
						})
						targetLabel, placeholder := i18n.T(c, "tasks_sources_target"), i18n.T(c, "tasks_sources_target_placeholder")
						if d.kind == service.SourceKindWebhook {
							targetLabel, placeholder = i18n.T(c, "tasks_hook_target"), i18n.T(c, "tasks_hook_target_placeholder")
						} else if d.kind.TableSource() {
							targetLabel = i18n.T(c, "tasks_table")
							placeholder = i18n.T(c, "tasks_table_hint_"+d.kind.Provider())
						}
						renderStackedField(c, "target", targetLabel, true, func() {
							ui.TextInput(draftField(&d.target)).Label(targetLabel).Placeholder(placeholder).
								Style(style.Width(style.Fill)).Disabled(!canWrite || d.busy || (d.kind == service.SourceKindWebhook || d.kind == service.SourceKindPlugin) && d.sourceID != "")
						})
						d.renderFeeds(c, !canWrite || d.busy)
						if d.kind == service.SourceKindGitHubRepo && d.includeCI {
							renderStackedField(c, "branch", i18n.T(c, "tasks_sources_branch"), false, func() {
								ui.TextInput(draftField(&d.branch)).Label(i18n.T(c, "tasks_sources_branch")).
									Placeholder("main").Style(style.Width(style.Fill)).Disabled(!canWrite || d.busy)
							})
						}

						fixed := protocol.ProjectID{}
						if d.sourceID != "" {
							fixed = d.project
						}
						projectPicker(c, i18n.T(c, "tasks_queue_scope"), b.availableProjects(), &d.selected, fixed, d.busy || !canWrite, fixed != (protocol.ProjectID{}), d.routing.bump)

						ui.Dynamic(func() {
							d.routing.read()
							ui.Row().Key("routing").Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
								ui.Column().Key("team").Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() { b.contactPicker(c, &d.contact, d.busy || !canWrite || d.sourceID != "" && d.contact != "") })
								ui.Column().Key("mode").Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() { d.renderHandling(c, !canWrite || d.busy) })
							})
							ui.Dynamic(func() {
								d.options.read()
								d.renderMore(c)
								if d.advanced {
									label := i18n.T(c, "tasks_queue_name")
									renderStackedField(c, "name", label, false, func() {
										ui.TextInput(draftField(&d.name)).Label(label).Placeholder(i18n.T(c, "tasks_sources_name_placeholder")).Style(style.Width(style.Fill)).Disabled(!canWrite || d.busy)
									})
									label = i18n.T(c, "tasks_instructions")
									renderStackedField(c, "notes", label, false, func() {
										ui.TextInput(draftField(&d.instructions)).Label(label).Placeholder(i18n.T(c, "tasks_sources_instructions_placeholder")).Style(style.Width(style.Fill)).Disabled(!canWrite || d.busy)
									})
									if d.kind != service.SourceKindWebhook && d.kind != service.SourceKindRSSFeed {
										ui.Column().Key("twoway").Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
											ui.Checkbox(draftField(&d.commentOnDelivered, d.options.bump), i18n.T(c, "tasks_sources_two_way_delivered")).Key("deliv").Disabled(!canWrite || d.busy)
											ui.Checkbox(draftField(&d.commentOnDone, d.options.bump), i18n.T(c, "tasks_sources_two_way_done")).Key("done").Disabled(!canWrite || d.busy)
											if d.kind.TableSource() && (d.commentOnDelivered || d.commentOnDone) {
												label := i18n.T(c, "tasks_table_field")
												renderStackedField(c, "field", label, true, func() {
													ui.TextInput(draftField(&d.resultField)).Label(label).Placeholder(i18n.T(c, "tasks_table_field_placeholder")).Style(style.Width(style.Fill)).Disabled(!canWrite || d.busy)
												})
											}
											if !d.kind.TableSource() && d.kind != service.SourceKindPlugin && d.kind != service.SourceKindBitbucketRepo {
												ui.Checkbox(draftField(&d.closeIssueOnDone), i18n.T(c, "tasks_sources_two_way_close")).Key("close").Disabled(!canWrite || d.busy)
											}
										})
									}
								}
							})
						})
					})
				})
			})

			ui.Dynamic(func() {
				d.status.read()
				if d.problem != "" {
					ui.Text(d.problem).Key("err").Style(style.Width(style.Fill), style.FontSize(kit.RowFont), style.TextColor(pal.Danger))
				}
				kit.DialogFooter(c, func() {
					kit.Secondary(c, i18n.T(c, "tasks_charter_cancel")).Key("cancel").Disabled(d.busy).OnClick(closeDialog)
					saveLabel := i18n.T(c, "tasks_charter_save")
					if d.sourceID == "" {
						saveLabel = i18n.T(c, "tasks_sources_add")
					}
					kit.PrimaryBusy(c, saveLabel, !canWrite || d.busy, d.busy).Key("save").OnClick(save)
				})
			})
		}, kit.DialogOptions{Close: closeDialog})
	})
}

func modeLabel(c *ui.Context, mode string) string {
	switch mode {
	case service.SourceSmart:
		return i18n.T(c, "tasks_smart")
	case service.SourceAuto:
		return i18n.T(c, "tasks_auto")
	default:
		return i18n.T(c, "tasks_collect")
	}
}
func (d *sourcesDialogState) renderHandling(c *ui.Context, locked bool) {
	label := i18n.T(c, "tasks_handling")
	if d.mode == service.SourceAuto && len(d.selected) != 1 {
		d.mode = service.SourceSmart
	}
	renderStackedField(c, "handling", label, true, func() {
		var opts []kit.SelectOption
		for _, m := range []string{service.SourceCollect, service.SourceSmart, service.SourceAuto} {
			opts = append(opts, kit.SelectOption{Value: m, Label: modeLabel(c, m), Disabled: m == service.SourceAuto && len(d.selected) != 1})
		}
		kit.SelectField(c, "intake-mode", draftField(&d.mode, d.options.bump), kit.SelectProps{Label: label, Options: opts, Disabled: locked})
	})
}
func (d *sourcesDialogState) renderMore(c *ui.Context) {
	p := theme.Of(c)
	hint := "tasks_collect_hint"
	switch d.mode {
	case service.SourceAuto:
		hint = "tasks_auto_hint"
	case service.SourceSmart:
		hint = "tasks_smart_hint"
		if len(d.selected) != 1 {
			hint = "tasks_scope_later"
		}
	}
	if hint != "" {
		ui.Text(i18n.T(c, hint)).Style(style.FontSize(kit.RowFont), style.TextColor(p.MutedForeground), style.Width(style.Fill))
	}
	more := i18n.T(c, "tasks_more_settings")
	icon := icons.ChevronRight
	if d.advanced {
		icon = icons.ChevronDown
	}
	ui.ButtonBase().Key("advanced").Label(more).Expanded(d.advanced).Style(style.Width(style.Fill), style.Justify(style.Start), style.Height(32), style.Gap(6), style.Align(style.Center), style.Cursor(style.CursorPointer)).OnClick(func() { d.advanced = !d.advanced; d.options.bump() }).Children(func() {
		ui.Icon(icon).Style(style.FontSize(14), style.TextColor(p.MutedForeground))
		ui.Text(more).Style(style.FontSize(kit.RowFont), style.TextColor(p.Foreground))
	})
}
