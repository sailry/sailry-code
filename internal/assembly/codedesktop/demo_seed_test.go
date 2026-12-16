package codedesktop

import (
	"context"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop/internal/demoi18n"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sailry/sailry-code/internal/assembly/codehost"
	workitems "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/process"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

func TestDemoSeedBilingualWorkspacesAndRetrySafety(t *testing.T) {
	t.Parallel()
	for _, locale := range []string{"zh-CN", "en"} {
		t.Run(locale, func(t *testing.T) {
			t.Parallel()
			catalog, err := demoi18n.Load(locale)
			if err != nil {
				t.Fatal(err)
			}
			if catalog.BeaconName == "" || catalog.T2Question == "" || (locale == "en") != (catalog.BeaconName == "Beacon Docs") {
				t.Fatal("wrong demo locale")
			}
			root := t.TempDir()
			profileDir := filepath.Join(root, "profile")
			projectRoot := filepath.Join(root, "projects")
			if err := os.MkdirAll(profileDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(projectRoot, 0o700); err != nil {
				t.Fatal(err)
			}

			env := process.NewEnvironment([]string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()})
			n, err := native.StartWithOptions(t.Context(), profileDir, native.Options{
				Assembly:    codehost.Assembly(),
				ProjectRoot: projectRoot,
				Environment: &env,
				MCP:         sdktest.MCPOptions(),
			})
			if err != nil {
				t.Fatalf("start demo node: %v", err)
			}
			t.Cleanup(func() {
				if err := n.Stop(context.Background()); err != nil {
					t.Error(err)
				}
			})

			workspace := desktop.DemoWorkspace{
				Root:        root,
				ProfileDir:  profileDir,
				ProjectRoot: projectRoot,
				Locale:      locale,
				Node:        n,
			}
			if err := DemoSeed(t.Context(), workspace); err != nil {
				t.Fatalf("DemoSeed(%s): %v", locale, err)
			}

			// Calling DemoSeed a second time must be idempotent/retry-safe.
			if err := DemoSeed(t.Context(), workspace); err != nil {
				t.Fatalf("DemoSeed(%s) retry: %v", locale, err)
			}

			var planList workitems.ProjectReports
			if err := demoReportsCall(t.Context(), workspace, "project_reports", workitems.ReportPlan{}, &planList); err != nil {
				t.Fatal(err)
			}
			if len(planList.Plans) != 4 || len(planList.Deliveries) != 1 || !planList.Plans[3].Paused || planList.Plans[0].Next == 0 || planList.Deliveries[0].Session == (protocol.SessionID{}) {
				t.Fatalf("unexpected seeded reports: %+v", planList)
			}
			// Verify projects.
			projects, err := listDemoProjects(t.Context(), workspace)
			if err != nil {
				t.Fatal(err)
			}
			if len(projects) != 2 {
				t.Fatalf("projects = %d, want 2", len(projects))
			}
			beaconPath := canonicalDemoPath(filepath.Join(projectRoot, "beacon-docs"))
			beaconProj, ok := projects[beaconPath]
			if !ok || beaconProj.Name != catalog.BeaconName {
				t.Fatalf("beacon project = %+v, want %q", beaconProj, catalog.BeaconName)
			}
			harborPath := canonicalDemoPath(filepath.Join(projectRoot, "harbor-api"))
			harborProj, ok := projects[harborPath]
			if !ok {
				t.Fatalf("harbor project missing from %+v", projects)
			}

			// The demonstration supplies three Bots and their two squads.
			teamsOut, err := workspace.Do(t.Context(), protocol.Command{Kind: "list_teams"})
			if err != nil {
				t.Fatal(err)
			}
			teams := teamsOut.Data.([]protocol.TeamProfile)
			if len(teams) != 2 {
				t.Fatalf("teams = %d, want 2", len(teams))
			}
			foundDefault, foundDesign := false, false
			for _, team := range teams {
				if len(team.Members) == 0 || team.Lead == nil || *team.Lead != team.Members[0] {
					t.Fatalf("demo group %s has no designated coordinator among its members: %+v", team.Key, team)
				}
				if team.Name == catalog.DefaultTeamName {
					foundDefault = true
				}
				if team.Name == catalog.DesignTeamName {
					foundDesign = true
				}
			}
			if !foundDefault || !foundDesign {
				t.Fatalf("teams = %+v, want %q and %q", teams, catalog.DefaultTeamName, catalog.DesignTeamName)
			}

			rolesOut, err := workspace.Do(t.Context(), protocol.Command{Kind: "list_roles"})
			if err != nil {
				t.Fatal(err)
			}
			roles := rolesOut.Data.([]protocol.RoleProfile)
			if len(roles) != 3 {
				t.Fatalf("demo Bots = %d, want 3", len(roles))
			}
			for _, role := range roles {
				if role.Appearance == nil || !protocol.ValidBotAvatar(role.Appearance.Icon) {
					t.Fatalf("demo Bot %s has invalid portrait: %+v", role.Key, role.Appearance)
				}
				if role.Model == nil || role.Model.Model == "" {
					t.Fatalf("demo Bot %s missing assigned demo model: %+v", role.Key, role)
				}
			}

			store := workitems.NewStore(profileDir)
			state, err := demoBotState(t.Context(), workspace)
			if err != nil || len(state.Channels) != 1 || state.Channels[0].Enabled || state.Channels[0].TargetRecipient == "" {
				t.Fatalf("expected one offline demo channel, got %d: %v", len(state.Channels), err)
			}

			for _, sample := range []struct {
				project                          protocol.ProjectID
				name, pending, processed, status string
			}{
				{harborProj.ID, catalog.HarborName, catalog.HarborIssue, catalog.T3Title, workitems.TriagePromoted},
				{beaconProj.ID, catalog.BeaconName, catalog.BeaconIssue, catalog.DuplicateTitle, workitems.TriageDismissed},
			} {
				sources, err := store.ListProjectSources(sample.project)
				if err != nil || len(sources) != 1 || sources[0].Enabled || !sources[0].TaskSource() ||
					sources[0].SubscriptionContact != state.Channels[0].TargetRecipient ||
					sources[0].Name != sample.name || sources[0].Mode != workitems.SourceCollect {
					t.Fatalf("demo subscription for %v: %v (%v)", sample.project, sources, err)
				}
				feedback, err := store.ListTriageItems(sample.project, true)
				if err != nil || len(feedback) != 7 {
					t.Fatalf("demo feedback for %v: got %d items, want 7: %v (%v)", sample.project, len(feedback), feedback, err)
				}
				seen := map[string]string{}
				statusCounts := map[string]int{}
				labeled := 0
				for _, item := range feedback {
					if item.SourceID != sources[0].ID || item.Title == "" || item.Summary == "" {
						t.Fatalf("incomplete demo feedback: %+v", item)
					}
					statusCounts[item.Status]++
					seen[item.Title] = item.Status
					if item.Author == "" || len(item.Labels) == 0 {
						labeled++
					}
					if item.Status == workitems.TriagePromoted && item.CardID != 3 {
						t.Fatalf("expected a link to #T-3, got %d", item.CardID)
					}
				}
				if seen[sample.pending] != workitems.TriageOpen || seen[sample.processed] != sample.status || statusCounts[workitems.TriageOpen] != 4 || statusCounts[workitems.TriageDismissed] < 2 || labeled != 0 {
					t.Fatalf("unexpected inbox items for %s: statuses=%v titles=%v unlabeled=%d", sample.name, statusCounts, seen, labeled)
				}
			}
			items, _, groups, err := store.ReadWithGroups()
			if err != nil {
				t.Fatal(err)
			}
			if len(groups) != 0 {
				t.Fatalf("unexpected seeded groups: %+v", groups)
			}
			if len(items) != 6 {
				t.Fatalf("board items = %d, want 6", len(items))
			}

			// Both projects report through Sailry and have independent charters.
			_, _, _, charters, reports, inbox, err := store.ReadCommandCenter()
			if err != nil {
				t.Fatal(err)
			}
			if len(charters) != 2 || len(reports) != 2 {
				t.Fatalf("charters = %d, reports = %d, want 2 and 2", len(charters), len(reports))
			}
			for _, charter := range charters {
				if charter.Lead != workitems.LeadBot || charter.Session != (protocol.SessionID{}) || charter.Health == "" || charter.Status == "" {
					t.Fatalf("unexpected project charter: %+v", charter)
				}
			}
			var briefReport workitems.Report
			for _, rep := range reports {
				if rep.Kind == workitems.ReportKindBrief {
					briefReport = rep
				}
			}
			if briefReport.ID == 0 || briefReport.Project != beaconProj.ID || briefReport.Session == (protocol.SessionID{}) {
				t.Fatalf("missing beacon brief report: %+v", reports)
			}
			for _, report := range reports {
				if report.Session != briefReport.Session {
					t.Fatalf("project reports target different conversations: %+v", reports)
				}
			}
			counts := map[workitems.Status]int{}
			var needsInputItem, reviewItem workitems.Item
			for _, item := range items {
				counts[item.Status]++
				if item.NeedsInput != "" {
					needsInputItem = item
				}
				if item.Status == workitems.InReview {
					reviewItem = item
				}
			}
			if counts[workitems.Todo] != 2 || counts[workitems.InProgress] != 2 || counts[workitems.InReview] != 1 || counts[workitems.Done] != 1 {
				t.Fatalf("board lane counts = %+v, want todo=2 in_progress=2 in_review=1 done=1", counts)
			}
			kinds := map[workitems.InboxKind]int{}
			openByKind := map[workitems.InboxKind]workitems.InboxItem{}
			for _, entry := range inbox {
				if entry.State == workitems.InboxOpen {
					kinds[entry.Kind]++
					openByKind[entry.Kind] = entry
				}
			}
			for _, kind := range []workitems.InboxKind{workitems.InboxBrief, workitems.InboxDecision, workitems.InboxBlocked, workitems.InboxReview, workitems.InboxApproval} {
				if kinds[kind] != 1 {
					t.Fatalf("open inbox kinds = %v, want one %s", kinds, kind)
				}
			}
			wantKeys := map[workitems.InboxKind]string{
				workitems.InboxBrief:    workitems.BriefInboxKey(beaconProj.ID, briefReport.ID),
				workitems.InboxReview:   workitems.ReviewInboxKey(harborProj.ID, reviewItem.ID, reviewItem.DeliveryVersion),
				workitems.InboxDecision: workitems.EscalationInboxKey(beaconProj.ID, briefReport.Session, "focus-order"),
				workitems.InboxBlocked:  workitems.EscalationInboxKey(harborProj.ID, briefReport.Session, "credentials"),
				workitems.InboxApproval: workitems.TaskApprovalInboxKey(reviewItem.Assignment, demoApprovalID),
			}
			for kind, wantKey := range wantKeys {
				if got := openByKind[kind].Key; got != wantKey {
					t.Fatalf("open %s inbox key = %q, want service-owned key %q", kind, got, wantKey)
				}
			}
			for _, kind := range []workitems.InboxKind{workitems.InboxDecision, workitems.InboxBlocked, workitems.InboxApproval} {
				if openByKind[kind].Recipient == "" {
					t.Fatalf("open %s record missing recipient: %+v", kind, openByKind[kind])
				}
			}

			snap, err := readDemoSnapshot(t.Context(), workspace)
			if err != nil {
				t.Fatal(err)
			}
			if len(snap.Providers) != 1 {
				t.Fatalf("demo providers = %d, want 1", len(snap.Providers))
			}
			prov := snap.Providers[0]
			if prov.Name != "DeepSeek" || !prov.Enabled || prov.Api != protocol.ConversationModelApi("deepseek") || prov.DefaultModel != "deepseek-v4-pro" {
				t.Fatalf("unexpected demo provider: %+v", prov)
			}
			if len(prov.Models) != 2 || prov.Models[0].ID != "deepseek-v4-pro" || prov.Models[1].ID != "deepseek-v4-flash" {
				t.Fatalf("unexpected demo provider models: %+v", prov.Models)
			}
			for _, role := range roles {
				if role.Model.Provider != prov.ID || (role.Model.Model != "deepseek-v4-pro" && role.Model.Model != "deepseek-v4-flash") {
					t.Fatalf("demo Bot %s has unexpected model binding: %+v", role.Key, role.Model)
				}
			}
			for _, team := range teams {
				if team.Model == nil || team.Model.Provider != prov.ID || (team.Model.Model != "deepseek-v4-pro" && team.Model.Model != "deepseek-v4-flash") {
					t.Fatalf("demo group %s has unexpected model binding: %+v", team.Key, team.Model)
				}
			}
			for _, session := range snap.Sessions {
				if session.Config.Provider != prov.ID || session.Config.Model != prov.DefaultModel {
					t.Fatalf("demo session %q has unexpected model config: provider=%s model=%q (want %s/%q)",
						session.Activity.Title, session.Config.Provider, session.Config.Model, prov.ID, prov.DefaultModel)
				}
			}
			managers, botDesks, groupDesks := 0, 0, 0
			var firstBotDesk protocol.SessionID
			for _, session := range snap.Sessions {
				if a := session.Association; a != nil {
					if a.Namespace != "sailry-code" {
						t.Fatalf("unexpected seeded conversation namespace: %+v", a)
					}
					switch a.Kind {
					case protocol.GroupChatAssociationKind:
						if a.ID != "sailry" || session.ID != briefReport.Session {
							t.Fatalf("unexpected Sailry conversation association: %+v", a)
						}
						managers++
					case workitems.BotDeskAssociation:
						if firstBotDesk == (protocol.SessionID{}) {
							firstBotDesk = session.ID
						}
						botDesks++
					case workitems.SquadDeskAssociation:
						groupDesks++
					default:
						t.Fatalf("unexpected seeded conversation association: %+v", a)
					}
				}
			}
			if managers != 1 || botDesks != 2 || groupDesks != 1 || len(snap.Sessions) != 7 {
				t.Fatalf("seeded conversations: sailry=%d botDesks=%d groupDesks=%d total=%d, want 1/2/1/7",
					managers, botDesks, groupDesks, len(snap.Sessions))
			}
			// Verify Bot desk session retains @ entity task reference, clickable task links,
			// Bot avatar badges, and no obsolete ```tasks / ```card blocks.
			deskHistOut, err := workspace.Do(t.Context(), protocol.Command{
				Kind: "read_conversation",
				Data: protocol.CommandReadConversationPayload{Session: firstBotDesk, Limit: 20},
			})
			if err != nil {
				t.Fatalf("read seeded bot desk conversation: %v", err)
			}
			deskHistory := deskHistOut.Data.(protocol.ConversationHistory)
			var sawEntityRef, sawTaskLink, sawBotBadge, sawObsoleteCard bool
			for _, run := range deskHistory.Page.Runs {
				if run.Input != nil {
					for _, ref := range run.Input.Message.References {
						if ref.Target.Kind == "entity" {
							sawEntityRef = true
						}
					}
				}
			}
			for _, entry := range deskHistory.Page.Entries {
				for _, part := range entry.Parts {
					if part.Kind == "reference" {
						if ref, ok := protocol.DataAs[protocol.ConversationReference](part.Data); ok && ref.Target.Kind == "entity" {
							sawEntityRef = true
						}
					}
					if text, ok := part.Data.(string); ok {
						if strings.Contains(text, "sailry-task://") {
							sawTaskLink = true
						}
						if strings.Contains(text, "sailry-bot://") {
							sawBotBadge = true
						}
						if strings.Contains(text, "```tasks") || strings.Contains(text, "```card") {
							sawObsoleteCard = true
						}
					}
				}
			}
			if !sawEntityRef || !sawTaskLink || !sawBotBadge || sawObsoleteCard {
				t.Fatalf("bot desk demo features: entityRef=%v taskLink=%v botBadge=%v obsoleteCard=%v", sawEntityRef, sawTaskLink, sawBotBadge, sawObsoleteCard)
			}
			if needsInputItem.ID == 0 || needsInputItem.Session == (protocol.SessionID{}) || needsInputItem.Assignment == (protocol.SessionID{}) || needsInputItem.WorkExecutor == "" {
				t.Fatalf("#T-2 needs-input card missing links: %+v", needsInputItem)
			}
			if !strings.HasPrefix(needsInputItem.NeedsInput, catalog.T2Question) {
				t.Fatalf("#T-2 needs_input = %q, want prefix %q", needsInputItem.NeedsInput, catalog.T2Question)
			}
			if reviewItem.ID == 0 || reviewItem.Delivery == "" || reviewItem.Session == (protocol.SessionID{}) || reviewItem.Assignment == (protocol.SessionID{}) ||
				reviewItem.SourceGroup == "" || !reviewItem.BelongsToGroup(reviewItem.Owner) ||
				reviewItem.PreReviewStatus != workitems.PreReviewPassed || reviewItem.OwnerAsk == "" {
				t.Fatalf("#T-5 review card missing Boss Mode waiting state or group link: %+v", reviewItem)
			}

			// Verify linked execution session history reads cleanly.
			histOut, err := workspace.Do(t.Context(), protocol.Command{
				Kind: "read_conversation",
				Data: protocol.CommandReadConversationPayload{Session: reviewItem.Assignment, Limit: 20},
			})
			if err != nil {
				t.Fatalf("read #T-5 execution conversation: %v", err)
			}
			history := histOut.Data.(protocol.ConversationHistory)
			if len(history.Page.Entries) < 4 {
				t.Fatalf("#T-5 conversation entries = %d, want >= 4", len(history.Page.Entries))
			}

			// Re-importing the Node's work preserves the board's review state.
			workOut, err := workspace.Do(t.Context(), protocol.Command{
				Kind: "list_project_task_work",
				Data: protocol.ListProjectTaskWorkInput{Limit: new(uint16(20))},
			})
			if err != nil {
				t.Fatalf("list_project_task_work: %v", err)
			}
			workPage := workOut.Data.(protocol.ProjectTaskWorkPage)
			if len(workPage.Tasks) != 2 {
				t.Fatalf("project task work rows = %d, want 2", len(workPage.Tasks))
			}
			if err := store.ImportNodeWork(n.ID(), workPage.Tasks); err != nil {
				t.Fatalf("re-import node work: %v", err)
			}
			reloaded, found, err := store.Item(needsInputItem.ID)
			if err != nil || !found || reloaded.Owner != needsInputItem.Owner || reloaded.WorkExecutor != needsInputItem.WorkExecutor || reloaded.NeedsInput != needsInputItem.NeedsInput {
				t.Fatalf("re-import mutated #T-2: before=%+v after=%+v err=%v", needsInputItem, reloaded, err)
			}
			reloadedReview, found, err := store.Item(reviewItem.ID)
			if err != nil || !found || reloadedReview.PreReviewStatus != workitems.PreReviewPassed || reloadedReview.OwnerAsk != reviewItem.OwnerAsk || reloadedReview.SourceGroup != reviewItem.SourceGroup {
				t.Fatalf("re-import mutated #T-5 waiting state: before=%+v after=%+v err=%v", reviewItem, reloadedReview, err)
			}

			// Verify SQLite DB & SSH profile registered.
			dbOut, err := workspace.Do(t.Context(), protocol.Command{Kind: "list_databases"})
			if err != nil {
				t.Fatal(err)
			}
			if dbs := dbOut.Data.([]protocol.DatabaseProfile); len(dbs) != 1 {
				t.Fatalf("databases = %d, want 1", len(dbs))
			}
			sshOut, err := workspace.Do(t.Context(), protocol.Command{Kind: "list_ssh"})
			if err != nil {
				t.Fatal(err)
			}
			if hosts := sshOut.Data.([]protocol.SshProfile); len(hosts) != 1 || hosts[0].Host != "staging-bastion.example.invalid" {
				t.Fatalf("ssh profiles = %+v", hosts)
			}
		})
	}
}

func TestDemoSeedPartialRetryIdempotency(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	profileDir := filepath.Join(root, "profile")
	projectRoot := filepath.Join(root, "projects")
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(projectRoot, 0o700); err != nil {
		t.Fatal(err)
	}

	env := process.NewEnvironment([]string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()})
	n, err := native.StartWithOptions(t.Context(), profileDir, native.Options{
		Assembly:    codehost.Assembly(),
		ProjectRoot: projectRoot,
		Environment: &env,
		MCP:         sdktest.MCPOptions(),
	})
	if err != nil {
		t.Fatalf("start demo node: %v", err)
	}
	t.Cleanup(func() {
		if err := n.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})

	workspace := desktop.DemoWorkspace{
		Root:        root,
		ProfileDir:  profileDir,
		ProjectRoot: projectRoot,
		Locale:      "en",
		Node:        n,
	}

	// Simulate interruption after creating Beacon Docs, one Bot and the first card.
	copy, err := demoi18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	beaconDir := filepath.Join(projectRoot, "beacon-docs")
	if err := seedBeaconDocsRepo(beaconDir, copy); err != nil {
		t.Fatal(err)
	}
	existingProjects, err := listDemoProjects(t.Context(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	beacon, err := ensureDemoProject(t.Context(), workspace, existingProjects, protocol.ProjectsDraft{
		Name:       copy.BeaconName,
		Path:       beaconDir,
		Source:     protocol.ProjectsSource{Kind: "local"},
		Appearance: protocol.ProjectsAppearance{Icon: "book", Color: "teal"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ensureDemoRole(t.Context(), workspace, roleSpec{
		key:          "ux_designer",
		name:         copy.MayaName,
		description:  copy.MayaDesc,
		instructions: copy.MayaInstructions,
	})
	if err != nil {
		t.Fatal(err)
	}
	store := workitems.NewStore(profileDir)
	t1, err := store.Create(workitems.Draft{
		Title:              copy.T1Title,
		Node:               n.ID(),
		Project:            beacon.ID,
		Description:        copy.T1Desc,
		AcceptanceCriteria: copy.T1Criteria,
		Owner:              "self",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Move(t1.ID, t1.Revision, workitems.InProgress); err != nil {
		t.Fatal(err)
	}

	if err := DemoSeed(t.Context(), workspace); err != nil {
		t.Fatalf("first retry DemoSeed: %v", err)
	}
	if err := DemoSeed(t.Context(), workspace); err != nil {
		t.Fatalf("second retry DemoSeed: %v", err)
	}

	items, _, groups, charters, reports, inbox, err := store.ReadCommandCenter()
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 0 || len(items) != 6 || len(charters) != 2 || len(reports) != 2 {
		t.Fatalf("unexpected counts after retries: groups=%d items=%d charters=%d reports=%d", len(groups), len(items), len(charters), len(reports))
	}
	openCount := 0
	for _, entry := range inbox {
		if entry.State == workitems.InboxOpen {
			openCount++
		}
	}
	if openCount != 5 {
		t.Fatalf("open inbox = %d, want 5", openCount)
	}
	snap, err := readDemoSnapshot(t.Context(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Sessions) != 7 || len(snap.Notifications) != 2 {
		t.Fatalf("sessions=%d (want 7), notifications=%d (want 2)", len(snap.Sessions), len(snap.Notifications))
	}
	workOut, err := workspace.Do(t.Context(), protocol.Command{
		Kind: "list_project_task_work",
		Data: protocol.ListProjectTaskWorkInput{Limit: new(uint16(20))},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(workOut.Data.(protocol.ProjectTaskWorkPage).Tasks); got != 2 {
		t.Fatalf("project task works = %d, want 2", got)
	}
}
