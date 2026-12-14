//go:build !(sailry_no_tasks || sailry_no_bot || sailry_no_projects)

package codedesktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	workitems "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	_ "modernc.org/sqlite"
)

// DemoSeed populates an isolated --demo Sailry Code workspace with synthetic
// bilingual projects, Git repositories, Bots and groups for task assignment,
// Contact Cards, Task Detail panels, Records entries across all five open kinds
// (including pending approvals), a local SQLite database, a synthetic SSH entry
// and notifications.
//
// It never touches real user profiles, credentials, or external networks, and
// reuses already-created entities if retried after an interrupted attempt.
func DemoSeed(ctx context.Context, w desktop.DemoWorkspace) error {
	if w.Node == nil || w.ProfileDir == "" || w.ProjectRoot == "" {
		return errors.New("demo workspace is incomplete")
	}
	copy := demoCatalogFor(w.Locale)
	now := time.Now().Truncate(time.Second)

	// 1. Synthetic local Git repositories and registered Code projects.
	beaconDir := filepath.Join(w.ProjectRoot, "beacon-docs")
	if err := seedBeaconDocsRepo(beaconDir, copy); err != nil {
		return fmt.Errorf("seed beacon-docs repo: %w", err)
	}
	harborDir := filepath.Join(w.ProjectRoot, "harbor-api")
	if err := seedHarborAPIRepo(harborDir, copy); err != nil {
		return fmt.Errorf("seed harbor-api repo: %w", err)
	}

	existingProjects, err := listDemoProjects(ctx, w)
	if err != nil {
		return err
	}
	beacon, err := ensureDemoProject(ctx, w, existingProjects, protocol.ProjectsDraft{
		Name:       copy.beaconName,
		Path:       beaconDir,
		Source:     protocol.ProjectsSource{Kind: "local"},
		Appearance: protocol.ProjectsAppearance{Icon: "book", Color: "teal"},
	})
	if err != nil {
		return fmt.Errorf("create beacon project: %w", err)
	}
	harbor, err := ensureDemoProject(ctx, w, existingProjects, protocol.ProjectsDraft{
		Name:       copy.harborName,
		Path:       harborDir,
		Source:     protocol.ProjectsSource{Kind: "local"},
		Appearance: protocol.ProjectsAppearance{Icon: "server", Color: "violet"},
	})
	if err != nil {
		return fmt.Errorf("create harbor project: %w", err)
	}

	// 1b. Synthetic enabled demo model provider so demo Bots have assigned models
	// and never display the "no model configured" warning banner.
	demoProvider, err := ensureDemoProvider(ctx, w)
	if err != nil {
		return fmt.Errorf("seed demo provider: %w", err)
	}

	// 2. Bots and squads available for assignment.
	maya, err := ensureDemoRole(ctx, w, roleSpec{
		key:          "ux_designer",
		name:         copy.mayaName,
		description:  copy.mayaDesc,
		instructions: copy.mayaInstructions,
		model:        &protocol.RoleModel{Provider: demoProvider.ID, Model: "deepseek-v4-flash"},
	})
	if err != nil {
		return fmt.Errorf("seed ux_designer role: %w", err)
	}
	liam, err := ensureDemoRole(ctx, w, roleSpec{
		key:          "backend_architect",
		name:         copy.liamName,
		description:  copy.liamDesc,
		instructions: copy.liamInstructions,
		model:        &protocol.RoleModel{Provider: demoProvider.ID, Model: "deepseek-v4-pro"},
	})
	if err != nil {
		return fmt.Errorf("seed backend_architect role: %w", err)
	}
	noah, err := ensureDemoRole(ctx, w, roleSpec{
		key:          "release_qa",
		name:         copy.noahName,
		description:  copy.noahDesc,
		instructions: copy.noahInstructions,
		model:        &protocol.RoleModel{Provider: demoProvider.ID, Model: "deepseek-v4-pro"},
	})
	if err != nil {
		return fmt.Errorf("seed release_qa role: %w", err)
	}

	defaultTeam, err := ensureDemoTeam(ctx, w, teamSpec{
		key:          "default_team",
		name:         copy.defaultTeamName,
		description:  copy.defaultTeamDesc,
		instructions: copy.defaultTeamInstructions,
		icon:         "avatar-defaultteam",
		color:        "blue",
		members:      []protocol.RoleID{liam.ID, noah.ID},
		lead:         liam.ID,
		model:        &protocol.RoleModel{Provider: demoProvider.ID, Model: "deepseek-v4-pro"},
	})
	if err != nil {
		return fmt.Errorf("seed default team: %w", err)
	}
	designTeam, err := ensureDemoTeam(ctx, w, teamSpec{
		key:          "experience_design",
		name:         copy.designTeamName,
		description:  copy.designTeamDesc,
		instructions: copy.designTeamInstructions,
		icon:         "avatar-designgroup",
		color:        "cyan",
		members:      []protocol.RoleID{maya.ID},
		lead:         maya.ID,
		model:        &protocol.RoleModel{Provider: demoProvider.ID, Model: "deepseek-v4-flash"},
	})
	if err != nil {
		return fmt.Errorf("seed design team: %w", err)
	}

	// 3. Synthetic local SQLite database and synthetic SSH profile.
	if demoDatabase {
		dbPath := filepath.Join(w.ProjectRoot, "beacon-metrics.db")
		if err := seedDemoSQLite(dbPath, copy); err != nil {
			return fmt.Errorf("seed demo sqlite: %w", err)
		}
		if err := ensureDemoDatabase(ctx, w, copy.databaseName, dbPath); err != nil {
			return fmt.Errorf("register demo database: %w", err)
		}
	}
	if demoSSH {
		if err := ensureDemoSSH(ctx, w, copy.sshName, harbor.ID); err != nil {
			return fmt.Errorf("register demo ssh: %w", err)
		}

	}
	// 4. Seeded conversations and Boss Mode tasks.
	store := workitems.NewStore(w.ProfileDir)
	existingItems, _, err := store.Read()
	if err != nil {
		return fmt.Errorf("read assistant tasks: %w", err)
	}

	snap, err := readDemoSnapshot(ctx, w)
	if err != nil {
		return err
	}
	existingSessions := snap.Sessions
	existingNotices := snap.Notifications

	// Sailry dispatched the work recorded on #T-2.
	botSource, botSourceTurn, err := ensureDemoSession(ctx, w, &existingSessions, demoProvider, desktop.DemoSession{
		Title:     copy.botSourceTitle,
		Execution: protocol.ConversationExecutionModel,
		Association: &protocol.ConversationAssociation{
			Namespace: "sailry-code",
			Kind:      protocol.GroupChatAssociationKind,
			ID:        "sailry",
		},
		Turns: []desktop.DemoTurn{
			{
				User:       copy.botSourceUser,
				Assistant:  copy.botSourceAssistant,
				StartedAt:  now.Add(-40 * time.Minute),
				FinishedAt: now.Add(-39*time.Minute - 40*time.Second),
			},
			{
				User:       copy.botSourceTurn2User,
				Assistant:  copy.botSourceTurn2Assistant,
				StartedAt:  now.Add(-12 * time.Minute),
				FinishedAt: now.Add(-11*time.Minute - 35*time.Second),
			},
		},
	})
	if err != nil {
		return fmt.Errorf("seed bot source session: %w", err)
	}

	mayaRef := protocol.RoleReference{ID: maya.ID, Revision: maya.Revision}
	liamRef := protocol.RoleReference{ID: liam.ID, Revision: liam.Revision}
	defaultTeamRev := defaultTeam.Revision
	defaultTeamSel := protocol.TeamSelection{ID: defaultTeam.ID, Revision: &defaultTeamRev}

	// Execution session for #T-2 (Waiting for reply / NeedsInput).
	t2Session, t2Turn, err := ensureDemoSession(ctx, w, &existingSessions, demoProvider, desktop.DemoSession{
		Project: &beacon.ID,
		Title:   copy.t2Title,
		Role:    &mayaRef,
		Turns: []desktop.DemoTurn{
			{
				User:       copy.t2ExecUser,
				Assistant:  copy.t2ExecAssistant,
				Speaker:    copy.mayaName,
				StartedAt:  now.Add(-28 * time.Minute),
				FinishedAt: now.Add(-27 * time.Minute),
			},
		},
	})
	if err != nil {
		return fmt.Errorf("seed #T-2 execution session: %w", err)
	}

	// Execution session for #T-5 (In Review / Delivered).
	t5Session, t5Turn, err := ensureDemoSession(ctx, w, &existingSessions, demoProvider, desktop.DemoSession{
		Project: &harbor.ID,
		Title:   copy.t5Title,
		Role:    &liamRef,
		Turns: []desktop.DemoTurn{
			{
				User:       copy.t5ExecTurn1User,
				Assistant:  copy.t5ExecTurn1Assistant,
				Speaker:    copy.liamName,
				StartedAt:  now.Add(-75 * time.Minute),
				FinishedAt: now.Add(-73 * time.Minute),
			},
			{
				User:       copy.t5ExecTurn2User,
				Assistant:  copy.t5ExecTurn2Assistant,
				Speaker:    copy.liamName,
				StartedAt:  now.Add(-20 * time.Minute),
				FinishedAt: now.Add(-18 * time.Minute),
			},
		},
	})
	if err != nil {
		return fmt.Errorf("seed #T-5 execution session: %w", err)
	}

	// Regular project conversation in Harbor API for main Chat screenshots.
	if _, _, err := ensureDemoSession(ctx, w, &existingSessions, demoProvider, desktop.DemoSession{
		Project: &harbor.ID,
		Title:   copy.chatTitle,
		Team:    &defaultTeamSel,
		Turns: []desktop.DemoTurn{
			{
				User:       copy.chatTurn1User,
				Assistant:  copy.chatTurn1Assistant,
				Speaker:    copy.liamName,
				StartedAt:  now.Add(-14 * time.Minute),
				FinishedAt: now.Add(-13 * time.Minute),
			},
		},
	}); err != nil {
		return fmt.Errorf("seed harbor project conversation: %w", err)
	}

	// Seed Default Group chat before #T-5 work so #T-5 links directly to its originating group conversation.
	t3ID, t5ID, t6ID := uint64(3), uint64(5), uint64(6)
	if it, ok := findDemoBoardItem(existingItems, harbor.ID, copy.t3Title); ok {
		t3ID = it.ID
	}
	if it, ok := findDemoBoardItem(existingItems, harbor.ID, copy.t5Title); ok {
		t5ID = it.ID
	}
	if it, ok := findDemoBoardItem(existingItems, beacon.ID, copy.t6Title); ok {
		t6ID = it.ID
	}
	squadDeskSession, squadDeskTurn, err := ensureDemoSession(ctx, w, &existingSessions, demoProvider, desktop.DemoSession{
		Title: copy.squadDeskTitle,
		Team:  &defaultTeamSel,
		Association: &protocol.ConversationAssociation{
			Namespace:          "sailry-code",
			Kind:               workitems.SquadDeskAssociation,
			ID:                 defaultTeam.ID.String(),
			RequestedDirectory: "team",
		},
		Turns: []desktop.DemoTurn{
			{
				User:       copy.squadDeskTurn1User,
				Assistant:  fmt.Sprintf(copy.squadDeskTurn1AssistantFmt, t5ID, t5ID, t3ID, t3ID, noah.ID.String(), t6ID, t6ID),
				Speaker:    copy.liamName,
				StartedAt:  now.Add(-10 * time.Minute),
				FinishedAt: now.Add(-9*time.Minute - 25*time.Second),
			},
			{
				User:       copy.squadDeskTurn2User,
				Assistant:  fmt.Sprintf(copy.squadDeskTurn2AssistantFmt, t6ID, t6ID, liam.ID.String(), t5ID, t5ID),
				Speaker:    copy.noahName,
				StartedAt:  now.Add(-8 * time.Minute),
				FinishedAt: now.Add(-7*time.Minute - 30*time.Second),
			},
		},
	})
	if err != nil {
		return fmt.Errorf("seed default squad desk session: %w", err)
	}

	existingWorks, err := listDemoTaskWorks(ctx, w)
	if err != nil {
		return fmt.Errorf("list project task work: %w", err)
	}

	// Canonical Node ProjectTaskWork rows for #T-2 (NeedsInput) and #T-5 (Submitted).
	t2Work, err := ensureDemoTaskWork(ctx, w, &existingWorks, desktop.DemoTaskWork{
		Project:             beacon.ID,
		Source:              &botSource.ID,
		SourceTurn:          &botSourceTurn,
		Session:             &t2Session.ID,
		Turn:                &t2Turn,
		ReportTurn:          &t2Turn,
		ReportTurnStartedAt: now.Add(-28 * time.Minute).UnixMilli(),
		Role:                &mayaRef,
		Title:               copy.t2Title,
		Message:             copy.t2Desc,
		State:               protocol.ProjectTaskWorkNeedsInput,
		Detail:              copy.t2Question,
		Revision:            2,
		CreatedAt:           now.Add(-39 * time.Minute).UnixMilli(),
		UpdatedAt:           now.Add(-27 * time.Minute).UnixMilli(),
	})
	if err != nil {
		return fmt.Errorf("seed #T-2 task work: %w", err)
	}
	t2Work.SourceGroup = &designTeam.ID
	t5Work, err := ensureDemoTaskWork(ctx, w, &existingWorks, desktop.DemoTaskWork{
		Project:             harbor.ID,
		Source:              &squadDeskSession.ID,
		SourceTurn:          &squadDeskTurn,
		Session:             &t5Session.ID,
		Turn:                &t5Turn,
		ReportTurn:          &t5Turn,
		ReportTurnStartedAt: now.Add(-20 * time.Minute).UnixMilli(),
		Role:                &liamRef,
		Title:               copy.t5Title,
		Message:             copy.t5Desc,
		State:               protocol.ProjectTaskWorkSubmitted,
		Detail:              copy.t5Delivery,
		Revision:            3,
		CreatedAt:           now.Add(-75 * time.Minute).UnixMilli(),
		UpdatedAt:           now.Add(-18 * time.Minute).UnixMilli(),
	})
	if err != nil {
		return fmt.Errorf("seed #T-5 task work: %w", err)
	}
	t5Work.SourceGroup = &defaultTeam.ID

	nodeID := w.Node.ID()

	// #T-1: In progress · Self-owned · Beacon Docs.
	t1, ok := findDemoBoardItem(existingItems, beacon.ID, copy.t1Title)
	if !ok {
		t1, err = store.Create(workitems.Draft{
			Title:              copy.t1Title,
			Node:               nodeID,
			Project:            beacon.ID,
			Description:        copy.t1Desc,
			AcceptanceCriteria: copy.t1Criteria,
			Owner:              "self",
		})
		if err != nil {
			return fmt.Errorf("create #T-1: %w", err)
		}
	}
	if t1.Status == workitems.Todo {
		if _, err := store.Move(t1.ID, t1.Revision, workitems.InProgress); err != nil {
			return fmt.Errorf("move #T-1: %w", err)
		}
	}

	// #T-2: In progress · Needs input · Team owner + Role executor · Source & Execution sessions.
	_, t2Item, _, err := store.ImportNodeWorkDetailed(nodeID, t2Work)
	if err != nil {
		return fmt.Errorf("import #T-2: %w", err)
	}
	t2Owner := "team:" + designTeam.ID.String()
	if t2Item.Owner != t2Owner || t2Item.Description != copy.t2Desc || !slices.Equal(t2Item.AcceptanceCriteria.Items(), copy.t2Criteria) {
		t2Item, err = store.Edit(t2Item.ID, t2Item.Revision, workitems.Draft{
			Title:              copy.t2Title,
			Node:               nodeID,
			Project:            beacon.ID,
			Description:        copy.t2Desc,
			AcceptanceCriteria: copy.t2Criteria,
			Owner:              t2Owner,
			SourceGroup:        t2Owner,
		})
		if err != nil {
			return fmt.Errorf("edit #T-2 owner: %w", err)
		}
	}

	// #T-3: To do · Assigned to Liam · Harbor API · Linked GitHub Issue ExternalRef.
	t3, ok := findDemoBoardItem(existingItems, harbor.ID, copy.t3Title)
	if !ok {
		t3, err = store.Create(workitems.Draft{
			Title:              copy.t3Title,
			Node:               nodeID,
			Project:            harbor.ID,
			Description:        copy.t3Desc,
			AcceptanceCriteria: copy.t3Criteria,
			Owner:              "role:" + liam.ID.String(),
			ExternalRefs: []protocol.ExternalRef{{
				Provider: "github",
				Kind:     "issue",
				ID:       "142",
				Key:      "harbor-api#142",
				URL:      "https://example.invalid/harbor-api/issues/142",
			}},
		})
		if err != nil {
			return fmt.Errorf("create #T-3: %w", err)
		}
	}

	// #T-4: To do · Self-owned · Projectless.
	if _, ok := findDemoBoardItem(existingItems, protocol.ProjectID{}, copy.t4Title); !ok {
		if _, err := store.Create(workitems.Draft{
			Title:              copy.t4Title,
			Node:               nodeID,
			Description:        copy.t4Desc,
			AcceptanceCriteria: copy.t4Criteria,
			Owner:              "self",
		}); err != nil {
			return fmt.Errorf("create #T-4: %w", err)
		}
	}

	// #T-5: In review · Pre-reviewed with ownerAsk · Group owner + Role executor · Boss Mode waiting state.
	_, t5Item, _, err := store.ImportNodeWorkDetailed(nodeID, t5Work)
	if err != nil {
		return fmt.Errorf("import #T-5: %w", err)
	}
	t5Owner := "team:" + defaultTeam.ID.String()
	if t5Item.Owner != t5Owner || t5Item.Description != copy.t5Desc || !slices.Equal(t5Item.AcceptanceCriteria.Items(), copy.t5Criteria) {
		t5Item, err = store.Edit(t5Item.ID, t5Item.Revision, workitems.Draft{
			Title:              copy.t5Title,
			Node:               nodeID,
			Project:            harbor.ID,
			Description:        copy.t5Desc,
			AcceptanceCriteria: copy.t5Criteria,
			Owner:              t5Owner,
			SourceGroup:        t5Owner,
		})
		if err != nil {
			return fmt.Errorf("edit #T-5 owner: %w", err)
		}
	}
	if t5Item.PreReviewStatus != workitems.PreReviewPassed || t5Item.OwnerAsk != copy.t5OwnerAsk {
		t5Item, err = store.CompletePreReviewWithAsk(t5Item.ID, t5Item.Revision, copy.t5PreReviewNote, copy.t5OwnerAsk)
		if err != nil {
			return fmt.Errorf("complete pre-review #T-5: %w", err)
		}
	}

	// #T-6: Done · Formally accepted · Noah · Beacon Docs.
	t6, ok := findDemoBoardItem(existingItems, beacon.ID, copy.t6Title)
	if !ok {
		t6, err = store.Create(workitems.Draft{
			Title:              copy.t6Title,
			Node:               nodeID,
			Project:            beacon.ID,
			Description:        copy.t6Desc,
			AcceptanceCriteria: copy.t6Criteria,
			Owner:              "role:" + noah.ID.String(),
		})
		if err != nil {
			return fmt.Errorf("create #T-6: %w", err)
		}
	}
	if t6.Status == workitems.Todo {
		t6, err = store.Move(t6.ID, t6.Revision, workitems.InProgress)
		if err != nil {
			return fmt.Errorf("move #T-6: %w", err)
		}
	}
	if t6.Status == workitems.InProgress {
		t6, err = store.Deliver(t6.ID, t6.Revision, copy.t6Delivery)
		if err != nil {
			return fmt.Errorf("deliver #T-6: %w", err)
		}
	}
	if t6.Status == workitems.InReview {
		if _, err := store.Accept(t6.ID, t6.Revision, copy.t6ReviewNote); err != nil {
			return fmt.Errorf("accept #T-6: %w", err)
		}
	}

	// 4b. Direct Bot desk conversations (Maya & Liam) and Squad group chat
	// showcasing @ task mention chips, clickable task links, Bot badges, and tables.
	taskEntityRef := func(item workitems.Item, label, projName string) protocol.ConversationReference {
		return protocol.ConversationReference{
			Label: label,
			Target: protocol.ConversationReferenceTarget{
				Kind: "entity",
				Data: protocol.ConversationReferenceTargetEntityPayload{
					Type:    "task",
					ID:      fmt.Sprintf("%d", item.ID),
					Project: item.Project.String(),
					Summary: fmt.Sprintf("task=#T-%d project=%s title=%s", item.ID, projName, item.Title),
				},
			},
		}
	}
	mayaTaskRefLabel := fmt.Sprintf("#T-%d %s", t2Item.ID, copy.mayaDeskTaskShort)
	if _, _, err := ensureDemoSession(ctx, w, &existingSessions, demoProvider, desktop.DemoSession{
		Title: copy.mayaDeskTitle,
		Role:  &mayaRef,
		Association: &protocol.ConversationAssociation{
			Namespace:          "sailry-code",
			Kind:               workitems.BotDeskAssociation,
			ID:                 maya.ID.String(),
			RequestedDirectory: "role",
		},
		Turns: []desktop.DemoTurn{
			{
				User:       fmt.Sprintf(copy.mayaDeskUserFmt, mayaTaskRefLabel),
				Assistant:  fmt.Sprintf(copy.mayaDeskAssistantFmt, t2Item.ID, t2Item.ID, t1.ID, t1.ID, noah.ID.String()),
				Speaker:    copy.mayaName,
				References: []protocol.ConversationReference{taskEntityRef(t2Item, mayaTaskRefLabel, copy.beaconName)},
				StartedAt:  now.Add(-22 * time.Minute),
				FinishedAt: now.Add(-21*time.Minute - 20*time.Second),
			},
		},
	}); err != nil {
		return fmt.Errorf("seed maya bot desk session: %w", err)
	}

	liamTaskRefLabel := fmt.Sprintf("#T-%d %s", t5Item.ID, copy.liamDeskTaskShort)
	if _, _, err := ensureDemoSession(ctx, w, &existingSessions, demoProvider, desktop.DemoSession{
		Title: copy.liamDeskTitle,
		Role:  &liamRef,
		Association: &protocol.ConversationAssociation{
			Namespace:          "sailry-code",
			Kind:               workitems.BotDeskAssociation,
			ID:                 liam.ID.String(),
			RequestedDirectory: "role",
		},
		Turns: []desktop.DemoTurn{
			{
				User:       fmt.Sprintf(copy.liamDeskUserFmt, liamTaskRefLabel),
				Assistant:  fmt.Sprintf(copy.liamDeskAssistantFmt, t5Item.ID, t5Item.ID, t3.ID, t3.ID, noah.ID.String()),
				Speaker:    copy.liamName,
				References: []protocol.ConversationReference{taskEntityRef(t5Item, liamTaskRefLabel, copy.harborName)},
				StartedAt:  now.Add(-16 * time.Minute),
				FinishedAt: now.Add(-15*time.Minute - 10*time.Second),
			},
		},
	}); err != nil {
		return fmt.Errorf("seed liam bot desk session: %w", err)
	}

	// 5. Project reports, escalations, and pending approval records.
	if err := seedDemoCommandCenter(store, copy, now, beacon.ID, harbor.ID, botSource.ID, t2Owner, t5Owner, t5Item.ID, t5Session.ID); err != nil {
		return fmt.Errorf("seed command center: %w", err)
	}

	if err := seedDemoIntegrations(ctx, w, store, copy, now, t5Owner, harbor.ID, beacon.ID); err != nil {
		return fmt.Errorf("seed demo integrations: %w", err)
	}

	// 6. Localized durable notifications for actionable tasks (#T-2 & #T-5).
	if err := ensureDemoNotification(ctx, w, &existingNotices, protocol.NotificationDraft{
		Title:   copy.noticeInputTitle,
		Message: copy.t2Question,
		Kind:    protocol.NotificationKindWarning,
		Session: &t2Session.ID,
	}); err != nil {
		return fmt.Errorf("publish needs-input notice: %w", err)
	}
	if err := ensureDemoNotification(ctx, w, &existingNotices, protocol.NotificationDraft{
		Title:   copy.noticeReviewTitle,
		Message: copy.t5Delivery,
		Kind:    protocol.NotificationKindSuccess,
		Session: &t5Session.ID,
	}); err != nil {
		return fmt.Errorf("publish review notice: %w", err)
	}

	return nil
}

type roleSpec struct {
	key          string
	name         string
	description  string
	instructions string
	model        *protocol.RoleModel
}

type teamSpec struct {
	key          string
	name         string
	description  string
	instructions string
	icon         string
	color        string
	members      []protocol.RoleID
	lead         protocol.RoleID
	model        *protocol.RoleModel
}

func canonicalDemoPath(path string) string {
	clean := filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(resolved)
	}
	return clean
}

type demoSnapshot struct {
	Providers     []protocol.ConversationProvider `json:"providers"`
	Projects      []protocol.Project              `json:"projects"`
	Sessions      []protocol.Session              `json:"sessions"`
	Notifications []protocol.NotificationNotice   `json:"notifications"`
}

func readDemoSnapshot(ctx context.Context, w desktop.DemoWorkspace) (demoSnapshot, error) {
	out, err := w.Do(ctx, protocol.Command{Kind: "snapshot"})
	if err != nil {
		return demoSnapshot{}, fmt.Errorf("snapshot demo node: %w", err)
	}
	raw, err := json.Marshal(out.Data)
	if err != nil {
		return demoSnapshot{}, err
	}
	var snap demoSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return demoSnapshot{}, err
	}
	return snap, nil
}

func listDemoProjects(ctx context.Context, w desktop.DemoWorkspace) (map[string]protocol.Project, error) {
	snap, err := readDemoSnapshot(ctx, w)
	if err != nil {
		return nil, err
	}
	byPath := make(map[string]protocol.Project, len(snap.Projects))
	for _, p := range snap.Projects {
		byPath[canonicalDemoPath(p.Path)] = p
	}
	return byPath, nil
}

func sameDemoProjectPtr(a, b *protocol.ProjectID) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func sameDemoSessionPtr(a, b *protocol.SessionID) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func demoSessionMatches(s protocol.Session, spec desktop.DemoSession) bool {
	if spec.Association != nil {
		return s.Association != nil &&
			s.Association.Namespace == spec.Association.Namespace &&
			s.Association.Kind == spec.Association.Kind &&
			s.Association.ID == spec.Association.ID
	}
	if s.Association != nil || !sameDemoProjectPtr(s.Project, spec.Project) {
		return false
	}
	if spec.Role != nil {
		return len(s.Roles.Profiles) == 1 && s.Roles.Profiles[0].ID == spec.Role.ID
	}
	if spec.Team != nil {
		return s.Roles.Team != nil && s.Roles.Team.ID == spec.Team.ID
	}
	return s.Activity.Title == strings.TrimSpace(spec.Title)
}

func ensureDemoSession(ctx context.Context, w desktop.DemoWorkspace, existing *[]protocol.Session, provider protocol.ConversationProvider, spec desktop.DemoSession) (protocol.Session, protocol.TurnID, error) {
	for i, s := range *existing {
		if !demoSessionMatches(s, spec) {
			continue
		}
		updated, err := ensureDemoSessionModel(ctx, w, s, provider)
		if err != nil {
			return protocol.Session{}, protocol.TurnID{}, err
		}
		(*existing)[i] = updated
		var lastTurn protocol.TurnID
		if updated.Activity.Run != nil {
			lastTurn = updated.Activity.Run.Turn
		}
		return updated, lastTurn, nil
	}
	session, turn, err := w.SeedSession(ctx, spec)
	if err != nil {
		return protocol.Session{}, protocol.TurnID{}, err
	}
	session, err = ensureDemoSessionModel(ctx, w, session, provider)
	if err != nil {
		return protocol.Session{}, protocol.TurnID{}, err
	}
	*existing = append(*existing, session)
	return session, turn, nil
}

func ensureDemoSessionModel(ctx context.Context, w desktop.DemoWorkspace, session protocol.Session, provider protocol.ConversationProvider) (protocol.Session, error) {
	modelID := provider.DefaultModel
	if modelID == "" && len(provider.Models) > 0 {
		modelID = provider.Models[0].ID
	}
	if modelID == "" {
		return session, nil
	}
	if session.Config.Provider == provider.ID && session.Config.Model == modelID {
		return session, nil
	}
	cfg := session.Config
	cfg.Provider = provider.ID
	cfg.Model = modelID
	cfg.Credential = provider.Credential
	out, err := w.DoJSON(ctx, "set_session_config", map[string]any{
		"session":           session.ID,
		"expected_revision": session.Revision,
		"config":            cfg,
	})
	if err != nil {
		return protocol.Session{}, fmt.Errorf("bind demo session model: %w", err)
	}
	updated, ok := out.Data.(protocol.Session)
	if !ok {
		return protocol.Session{}, fmt.Errorf("unexpected set_session_config output %T", out.Data)
	}
	return updated, nil
}

func listDemoTaskWorks(ctx context.Context, w desktop.DemoWorkspace) ([]protocol.ProjectTaskWork, error) {
	var all []protocol.ProjectTaskWork
	var before *string
	for {
		out, err := w.Do(ctx, protocol.Command{
			Kind: "list_project_task_work",
			Data: protocol.ListProjectTaskWorkInput{
				Before: before,
				Limit:  new(uint16(50)),
			},
		})
		if err != nil {
			return nil, err
		}
		page, ok := out.Data.(protocol.ProjectTaskWorkPage)
		if !ok {
			return nil, fmt.Errorf("unexpected list_project_task_work output %T", out.Data)
		}
		all = append(all, page.Tasks...)
		if page.NextBefore == nil || *page.NextBefore == "" {
			return all, nil
		}
		before = page.NextBefore
	}
}

func ensureDemoTaskWork(ctx context.Context, w desktop.DemoWorkspace, existing *[]protocol.ProjectTaskWork, spec desktop.DemoTaskWork) (protocol.ProjectTaskWork, error) {
	for _, item := range *existing {
		if item.Project == spec.Project && sameDemoSessionPtr(item.Session, spec.Session) {
			return item, nil
		}
	}
	work, err := w.SeedProjectTaskWork(ctx, spec)
	if err != nil {
		return protocol.ProjectTaskWork{}, err
	}
	*existing = append(*existing, work)
	return work, nil
}

func findDemoBoardItem(items []workitems.Item, project protocol.ProjectID, title string) (workitems.Item, bool) {
	for _, item := range items {
		if item.Project == project && item.Title == title {
			return item, true
		}
	}
	return workitems.Item{}, false
}

func ensureDemoNotification(ctx context.Context, w desktop.DemoWorkspace, existing *[]protocol.NotificationNotice, draft protocol.NotificationDraft) error {
	for _, n := range *existing {
		if n.Content.Title == draft.Title && n.Content.Kind == draft.Kind && sameDemoSessionPtr(n.Content.Session, draft.Session) {
			return nil
		}
	}
	notice, err := w.PublishNotification(ctx, draft)
	if err != nil {
		return err
	}
	*existing = append(*existing, notice)
	return nil
}

func ensureDemoProject(ctx context.Context, w desktop.DemoWorkspace, existing map[string]protocol.Project, draft protocol.ProjectsDraft) (protocol.Project, error) {
	cleanPath := canonicalDemoPath(draft.Path)
	if proj, ok := existing[cleanPath]; ok {
		return proj, nil
	}
	out, err := w.Do(ctx, protocol.Command{Kind: "create_project", Data: draft})
	if err != nil {
		return protocol.Project{}, err
	}
	proj, ok := out.Data.(protocol.Project)
	if !ok {
		return protocol.Project{}, fmt.Errorf("unexpected create_project output %T", out.Data)
	}
	existing[canonicalDemoPath(proj.Path)] = proj
	return proj, nil
}

func ensureDemoProvider(ctx context.Context, w desktop.DemoWorkspace) (protocol.ConversationProvider, error) {
	snap, err := readDemoSnapshot(ctx, w)
	if err != nil {
		return protocol.ConversationProvider{}, err
	}
	for _, prov := range snap.Providers {
		if prov.Name == "DeepSeek" && prov.Enabled {
			return prov, nil
		}
	}
	provider := protocol.DefaultConversationProvider()
	provider.ID = protocol.NewProviderID()
	provider.Name = "DeepSeek"
	provider.Enabled = true
	provider.Api = protocol.ConversationModelApi("deepseek")
	provider.Authentication = protocol.AuthenticationApiKey
	provider.Endpoint = "https://demo.invalid/v1"
	provider.DefaultModel = "deepseek-v4-pro"
	proName := "DeepSeek V4 Pro"
	pro := protocol.DefaultConversationModel()
	pro.ID = "deepseek-v4-pro"
	pro.DisplayName = &proName
	pro.Context = 1048576
	pro.Output = 393216
	pro.Inputs = []string{"text"}
	pro.Outputs = []string{"text"}
	pro.Tools = true
	pro.Reasoning = true
	flashName := "DeepSeek V4 Flash"
	flash := protocol.DefaultConversationModel()
	flash.ID = "deepseek-v4-flash"
	flash.DisplayName = &flashName
	flash.Context = 1048576
	flash.Output = 393216
	flash.Inputs = []string{"text"}
	flash.Outputs = []string{"text"}
	flash.Tools = true
	flash.Reasoning = true
	provider.Models = []protocol.ConversationModel{pro, flash}
	secret := protocol.NewSecret("demo-placeholder-not-a-secret")
	out, err := w.Do(ctx, protocol.Command{
		Kind: "save_provider",
		Data: protocol.CommandSaveProviderPayload{
			Provider: provider,
			Secret:   &secret,
		},
	})
	if err != nil {
		return protocol.ConversationProvider{}, err
	}
	saved, ok := out.Data.(protocol.ConversationProvider)
	if !ok {
		return protocol.ConversationProvider{}, fmt.Errorf("unexpected save_provider output %T", out.Data)
	}
	return saved, nil
}

func ensureDemoRole(ctx context.Context, w desktop.DemoWorkspace, spec roleSpec) (protocol.RoleProfile, error) {
	listOut, err := w.Do(ctx, protocol.Command{Kind: "list_roles"})
	if err != nil {
		return protocol.RoleProfile{}, err
	}
	if existing, ok := listOut.Data.([]protocol.RoleProfile); ok {
		for _, role := range existing {
			if role.Key == spec.key {
				if role.Model == nil && spec.model != nil {
					role.Model = spec.model
					out, err := w.Do(ctx, protocol.Command{
						Kind: "put_role",
						Data: protocol.CommandPutRolePayload{
							Role:             role,
							ExpectedRevision: role.Revision,
						},
					})
					if err != nil {
						return protocol.RoleProfile{}, err
					}
					if updated, ok := out.Data.(protocol.RoleProfile); ok {
						return updated, nil
					}
				}
				return role, nil
			}
		}
	}
	profile := protocol.DefaultRoleProfile()
	profile.ID = protocol.NewRoleID()
	profile.Key = spec.key
	profile.Name = spec.name
	profile.Description = spec.description
	profile.Instructions = spec.instructions
	profile.Model = spec.model
	profile.Appearance = &protocol.ProjectsAppearance{Icon: protocol.BotAvatarFor(profile.ID.String()), Color: "none"}
	out, err := w.Do(ctx, protocol.Command{
		Kind: "put_role",
		Data: protocol.CommandPutRolePayload{Role: profile},
	})
	if err != nil {
		return protocol.RoleProfile{}, err
	}
	saved, ok := out.Data.(protocol.RoleProfile)
	if !ok {
		return protocol.RoleProfile{}, fmt.Errorf("unexpected put_role output %T", out.Data)
	}
	return saved, nil
}

func ensureDemoTeam(ctx context.Context, w desktop.DemoWorkspace, spec teamSpec) (protocol.TeamProfile, error) {
	listOut, err := w.Do(ctx, protocol.Command{Kind: "list_teams"})
	if err != nil {
		return protocol.TeamProfile{}, err
	}
	if existing, ok := listOut.Data.([]protocol.TeamProfile); ok {
		for _, team := range existing {
			if team.Key == spec.key {
				if team.Model == nil && spec.model != nil {
					team.Model = spec.model
					out, err := w.Do(ctx, protocol.Command{
						Kind: "put_team",
						Data: protocol.CommandPutTeamPayload{
							Team:             team,
							ExpectedRevision: team.Revision,
						},
					})
					if err != nil {
						return protocol.TeamProfile{}, err
					}
					if updated, ok := out.Data.(protocol.TeamProfile); ok {
						return updated, nil
					}
				}
				return team, nil
			}
		}
	}
	profile := protocol.DefaultTeamProfile()
	profile.ID = protocol.NewTeamID()
	profile.Key = spec.key
	profile.Name = spec.name
	profile.Description = spec.description
	profile.Instructions = spec.instructions
	profile.Appearance = &protocol.ProjectsAppearance{Icon: spec.icon, Color: spec.color}
	profile.Members = spec.members
	profile.Lead = &spec.lead
	profile.Model = spec.model
	out, err := w.Do(ctx, protocol.Command{
		Kind: "put_team",
		Data: protocol.CommandPutTeamPayload{Team: profile},
	})
	if err != nil {
		return protocol.TeamProfile{}, err
	}
	saved, ok := out.Data.(protocol.TeamProfile)
	if !ok {
		return protocol.TeamProfile{}, fmt.Errorf("unexpected put_team output %T", out.Data)
	}
	return saved, nil
}

func ensureDemoDatabase(ctx context.Context, w desktop.DemoWorkspace, name, dbPath string) error {
	listOut, err := w.Do(ctx, protocol.Command{Kind: "list_databases"})
	if err != nil {
		return err
	}
	if existing, ok := listOut.Data.([]protocol.DatabaseProfile); ok {
		for _, db := range existing {
			if db.Name == name {
				return nil
			}
		}
	}
	_, err = w.Do(ctx, protocol.Command{
		Kind: "save_database",
		Data: protocol.CommandSaveDatabasePayload{
			Profile: protocol.DatabaseProfile{
				ID:       protocol.NewDatabaseID(),
				Name:     name,
				ReadOnly: true,
				Connection: protocol.DatabaseConnection{
					Kind: "sqlite",
					Data: protocol.DatabaseConnectionSqlitePayload{Path: dbPath},
				},
			},
		},
	})
	return err
}

func ensureDemoSSH(ctx context.Context, w desktop.DemoWorkspace, name string, project protocol.ProjectID) error {
	listOut, err := w.Do(ctx, protocol.Command{Kind: "list_ssh"})
	if err != nil {
		return err
	}
	if existing, ok := listOut.Data.([]protocol.SshProfile); ok {
		for _, profile := range existing {
			if profile.Name == name {
				return nil
			}
		}
	}
	projects := []protocol.ProjectID{project}
	_, err = w.Do(ctx, protocol.Command{
		Kind: "save_ssh",
		Data: protocol.CommandSaveSshPayload{
			Profile: protocol.SshProfile{
				ID:             protocol.NewSshID(),
				Name:           name,
				Host:           "staging-bastion.example.invalid",
				Port:           22,
				Username:       "deploy",
				Authentication: protocol.SshAuthenticationPassword,
				Sharing:        &protocol.ConnectionSharing{Kind: "projects", Data: &projects},
			},
			Credential: &protocol.SshCredential{
				Kind: "password",
				Data: &protocol.SshCredentialPasswordPayload{Password: protocol.NewSecret("demo-placeholder-not-a-secret")},
			},
		},
	})
	return err
}

func seedDemoSQLite(path string, copy demoCatalog) error {
	_ = os.Remove(path)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()

	stmts := []string{
		`CREATE TABLE release_checks (
			id INTEGER PRIMARY KEY,
			surface TEXT NOT NULL,
			owner TEXT NOT NULL,
			status TEXT NOT NULL,
			notes TEXT NOT NULL
		)`,
		`CREATE TABLE endpoint_latency (
			id INTEGER PRIMARY KEY,
			route TEXT NOT NULL,
			p50_ms INTEGER NOT NULL,
			p99_ms INTEGER NOT NULL,
			rate_limit_rpm INTEGER NOT NULL
		)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	for _, row := range copy.dbCheckRows {
		if _, err := db.Exec(
			`INSERT INTO release_checks(surface, owner, status, notes) VALUES(?, ?, ?, ?)`,
			row[0], row[1], row[2], row[3],
		); err != nil {
			return err
		}
	}
	for _, row := range []struct {
		route        string
		p50, p99, rl int
	}{
		{"POST /bookings", 11, 34, 30},
		{"GET /bookings/:id", 4, 14, 120},
		{"POST /seats/reserve", 9, 28, 60},
		{"GET /healthz", 1, 3, 600},
	} {
		if _, err := db.Exec(
			`INSERT INTO endpoint_latency(route, p50_ms, p99_ms, rate_limit_rpm) VALUES(?, ?, ?, ?)`,
			row.route, row.p50, row.p99, row.rl,
		); err != nil {
			return err
		}
	}
	return nil
}

func seedBeaconDocsRepo(dir string, copy demoCatalog) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	initial := map[string]string{
		"README.md":                 copy.beaconReadme,
		"docs/onboarding-narrow.md": copy.beaconOnboardingBefore,
		"docs/release-checklist.md": copy.beaconChecklist,
		"src/focus_order.ts": `export interface FocusStop {
  id: string;
  region: "sidebar" | "contact-card" | "task-detail";
}

export function narrowWindowFocusOrder(hasSelection: boolean): FocusStop[] {
  const stops: FocusStop[] = [
    { id: "contact-list", region: "sidebar" },
    { id: "task-summary", region: "contact-card" },
  ];
  if (hasSelection) {
    stops.push({ id: "detail-reply", region: "task-detail" });
  }
  return stops;
}
`,
	}
	if err := writeFiles(dir, initial); err != nil {
		return err
	}
	if err := writeDemoDocuments(dir); err != nil {
		return err
	}
	if err := initDemoGitRepo(dir, "docs: initialize onboarding guide and release checklist"); err != nil {
		return err
	}
	// Leave realistic unstaged edits for Files & Git diff screenshots.
	return writeFiles(dir, map[string]string{
		"docs/onboarding-narrow.md": copy.beaconOnboardingAfter,
		"src/focus_order.ts": `export interface FocusStop {
  id: string;
  region: "sidebar" | "contact-card" | "task-detail";
  skipWhenCompact?: boolean;
}

export function narrowWindowFocusOrder(hasSelection: boolean, compact: boolean): FocusStop[] {
  const stops: FocusStop[] = [
    { id: "contact-list", region: "sidebar", skipWhenCompact: compact },
    { id: "task-summary", region: "contact-card" },
  ];
  if (hasSelection) {
    stops.push({ id: "detail-reply", region: "task-detail" });
  }
  return stops.filter((stop) => !stop.skipWhenCompact);
}
`,
	})
}

func seedHarborAPIRepo(dir string, copy demoCatalog) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	initial := map[string]string{
		"README.md": copy.harborReadme,
		"cmd/server/main.go": `package main

import (
	"log"
	"net/http"
)

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	log.Println("harbor-api listening on :8080")
	_ = mux
}
`,
		"internal/bookings/reserve.go": `package bookings

import (
	"context"
	"errors"
	"sync"
)

var ErrSeatTaken = errors.New("seat already reserved")

type Store struct {
	mu    sync.Mutex
	seats map[string]string
}

func NewStore() *Store {
	return &Store{seats: map[string]string{}}
}

func (s *Store) Reserve(_ context.Context, seat, clientID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.seats[seat]; exists {
		return ErrSeatTaken
	}
	s.seats[seat] = clientID
	return nil
}
`,
		"internal/bookings/reserve_test.go": `package bookings

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
)

func TestReserveSeat(t *testing.T) {
	store := NewStore()
	var reserved atomic.Int32
	var wg sync.WaitGroup
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := store.Reserve(context.Background(), "14C", "client"); err == nil {
				reserved.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := reserved.Load(); got != 1 {
		t.Fatalf("seat 14C reserved %d times, want 1", got)
	}
}
`,
		"internal/middleware/ratelimit.go": `package middleware

import "net/http"

// RateLimit enforces a request limit keyed by X-Client-ID on write endpoints.
func RateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
	})
}
`,
	}
	if err := writeFiles(dir, initial); err != nil {
		return err
	}
	if err := initDemoGitRepo(dir, "fix: serialize concurrent seat reservation"); err != nil {
		return err
	}
	return writeFiles(dir, map[string]string{
		"internal/middleware/ratelimit.go": `package middleware

import (
	"net/http"
	"strconv"
	"time"
)

// RateLimit enforces a per-client token bucket keyed by X-Client-ID and sets
// Retry-After on HTTP 429 responses.
func RateLimit(retryAfter time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Client-ID") == "" {
			w.Header().Set("Retry-After", strconv.Itoa(int(retryAfter.Seconds())))
			http.Error(w, "missing client identifier", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}
`,
	})
}

func writeFiles(root string, files map[string]string) error {
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func initDemoGitRepo(dir, commitMessage string) error {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return nil
	}
	runGit := func(args ...string) error {
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_NOSYSTEM=1",
			"GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_AUTHOR_NAME=Sailry Demo",
			"GIT_AUTHOR_EMAIL=demo@example.invalid",
			"GIT_COMMITTER_NAME=Sailry Demo",
			"GIT_COMMITTER_EMAIL=demo@example.invalid",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	if err := runGit("init", "--quiet"); err != nil {
		return err
	}
	if err := runGit("symbolic-ref", "HEAD", "refs/heads/main"); err != nil {
		return err
	}
	if err := runGit("add", "."); err != nil {
		return err
	}
	return runGit("-c", "commit.gpgsign=false", "commit", "--quiet", "-m", commitMessage)
}

type demoCatalog struct {
	beaconName             string
	harborName             string
	beaconReadme           string
	beaconOnboardingBefore string
	beaconOnboardingAfter  string
	beaconChecklist        string
	harborReadme           string

	mayaName                string
	mayaDesc                string
	mayaInstructions        string
	liamName                string
	liamDesc                string
	liamInstructions        string
	noahName                string
	noahDesc                string
	noahInstructions        string
	defaultTeamName         string
	defaultTeamDesc         string
	defaultTeamInstructions string
	designTeamName          string
	designTeamDesc          string
	designTeamInstructions  string

	botSourceTitle          string
	botSourceUser           string
	botSourceAssistant      string
	botSourceTurn2User      string
	botSourceTurn2Assistant string

	mayaDeskTitle        string
	mayaDeskTaskShort    string
	mayaDeskUserFmt      string
	mayaDeskAssistantFmt string

	liamDeskTitle        string
	liamDeskTaskShort    string
	liamDeskUserFmt      string
	liamDeskAssistantFmt string

	squadDeskTitle             string
	squadDeskTurn1User         string
	squadDeskTurn1AssistantFmt string
	squadDeskTurn2User         string
	squadDeskTurn2AssistantFmt string

	t1Title    string
	t1Desc     string
	t1Criteria []string

	t2Title         string
	t2Desc          string
	t2Criteria      []string
	t2Question      string
	t2ExecUser      string
	t2ExecAssistant string

	t3Title    string
	t3Desc     string
	t3Criteria []string

	t4Title    string
	t4Desc     string
	t4Criteria []string

	t5Title                    string
	t5Desc                     string
	t5Criteria                 []string
	t5Delivery                 string
	t5PreReviewNote            string
	t5OwnerAsk                 string
	releaseChannel             string
	harborIssue, harborSummary string
	beaconIssue, beaconSummary string
	t5ExecTurn1User            string
	t5ExecTurn1Assistant       string
	t5ExecTurn2User            string
	t5ExecTurn2Assistant       string

	t6Title      string
	t6Desc       string
	t6Criteria   []string
	t6Delivery   string
	t6ReviewNote string

	chatTitle          string
	chatTurn1User      string
	chatTurn1Assistant string

	databaseName string
	sshName      string
	dbCheckRows  [][4]string

	noticeInputTitle  string
	noticeReviewTitle string

	// Project reports and owner-facing Records entries.
	beaconGoal, harborGoal      string
	beaconBrief                 demoReport
	harborUpdate                demoReport
	decisionTitle, decisionBody string
	decisionOptions             []string
	blockedTitle, blockedBody   string
	approvalTitle, approvalBody string
}

type demoReport struct {
	summary                  string
	done, doing, risks, next []string
}

func demoCatalogFor(locale string) demoCatalog {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "zh") {
		return zhDemoCatalog()
	}
	return enDemoCatalog()
}

func zhDemoCatalog() demoCatalog {
	return demoCatalog{
		beaconName: "灯塔文档",
		harborName: "星港接口",
		beaconReadme: `# 灯塔文档

桌面端新手引导、键盘可达性规范与版本发布清单仓库。

- 运行 ` + "`docs/onboarding-narrow.md`" + ` 检查窄窗口首屏流程
- 发布前按 ` + "`docs/release-checklist.md`" + ` 逐项核对
- 演示文档预览：` + "`docs/release-overview.pdf`" + `、` + "`docs/architecture-spec.docx`" + `、` + "`docs/release-metrics.xlsx`" + `、` + "`docs/launch-review.pptx`" + `
`,
		beaconOnboardingBefore: `# 窄窗口新手引导

首次打开工作台时，左侧栏自动折叠为抽屉菜单。

1. 按 ` + "`Tab`" + ` 依次遍历导航区域。
2. 选中联系人后查看联系人名片与待处理任务。
`,
		beaconOnboardingAfter: `# 窄窗口新手引导

首次打开工作台时，左侧栏自动折叠为抽屉菜单，保证正文阅读宽度不低于 640px。

1. 窄窗口下优先聚焦联系人名片中的待办任务，或保留侧边栏联系人列表入口（待确认）。
2. 按 ` + "`Esc`" + ` 关闭任务详情面板并返回联系人名片焦点。
3. 核对深浅色主题下的焦点轮廓对比度（>= 4.5:1）。
`,
		beaconChecklist: `# 桌面版发布清单

- [x] macOS arm64 本地 Turso 运行时校验
- [x] 深浅色主题对比度巡检
- [ ] 窄窗口键盘焦点顺序最终确认
- [ ] 补充中英文演示截图素材
`,
		harborReadme: `# 星港接口 (Harbor API)

高并发订座与预订网关服务，面向桌面端工作台演示项目。

- 核心路由：` + "`POST /bookings`" + `、` + "`POST /seats/reserve`" + `
- 验证命令：` + "`go test -race ./...`" + `
`,

		mayaName:                "许棠",
		mayaDesc:                "负责桌面端交互细化、窄窗口适配与键盘可达性核对",
		mayaInstructions:        "聚焦用户可见的交互细节、窄窗口布局与键盘焦点顺序，遇到产品取舍时直接向用户提出清晰问题。",
		liamName:                "陆沉",
		liamDesc:                "负责服务端并发安全、限流中间件与数据库事务设计",
		liamInstructions:        "优先复现并发问题并补充回归测试，交付时给出清晰的测试指标表与风险说明。",
		noahName:                "林舟",
		noahDesc:                "负责版本发布清单复核、深浅色对比度巡检与回归验证",
		noahInstructions:        "按发布清单逐项验证回归结果，保留可复查的验收依据。",
		defaultTeamName:         "默认群组",
		defaultTeamDesc:         "负责后端研发与发布质量的群组",
		defaultTeamInstructions: "负责服务端稳定性、测试回归与发布验证，确保每次交付附带可复现测试结论。",
		designTeamName:          "体验设计组",
		designTeamDesc:          "聚焦桌面交互细节、帮助文档与无障碍走查",
		designTeamInstructions:  "负责界面细节打磨、新手引导文案和键盘可达性检查。",

		botSourceTitle:     "请核对帮助文档中的键盘步骤和窄窗截图。",
		botSourceUser:      "请核对帮助文档中的键盘步骤和窄窗截图。请把这项工作派发给许棠。",
		botSourceAssistant: "已派发窄窗口的键盘流程核对，并关联至灯塔文档项目，由体验设计组的许棠跟进。",
		botSourceTurn2User: "帮我汇总一下当前所有活跃任务的进度和待处理事项。",
		botSourceTurn2Assistant: "当前共有 **4 项活跃任务**，关键进展如下：\n\n" +
			"- **待你回复**：[#T-2 窄窗口操作说明与焦点审计](sailry-task://2)（灯塔文档）需要确认窄窗口下的 Tab 首焦方案。\n" +
			"- **待你验收**：[#T-5 修复订座并发测试的竞态条件](sailry-task://5)（星港接口）已通过 1,000 次压力回归。\n" +
			"- **推进中**：[#T-1 复核桌面版发布清单](sailry-task://1) 与 [#T-3 POST /bookings 限流中间件](sailry-task://3) 正在按计划排期。",

		mayaDeskTitle:     "窄窗口键盘焦点顺序核对",
		mayaDeskTaskShort: "窄窗口操作说明与焦点审计",
		mayaDeskUserFmt:   "帮我看下 @%s 目前卡在哪个交互决策上，顺便列出你手头相关任务。",
		mayaDeskAssistantFmt: "我已核对完 [#T-%d](sailry-task://%d) 的窄窗引导文档与焦点顺序，目前只剩一个交互取舍需要你拍板：\n\n" +
			"- **方案 A（推荐）**：先聚焦侧栏联系人列表，与宽窗口心智保持一致。\n" +
			"- **方案 B**：直接进入任务标题，少按一次 Tab。\n\n" +
			"另外 [#T-%d](sailry-task://%d) 正在进行中，确认后我会同步给 [林舟](sailry-bot://role/%s) 安排最后一轮回归检查。",

		liamDeskTitle:     "星港接口并发修复与限流排期",
		liamDeskTaskShort: "修复订座并发测试竞态条件",
		liamDeskUserFmt:   "@%s 的回归测试都过了吗？接下来限流中间件怎么安排？",
		liamDeskAssistantFmt: "[#T-%d](sailry-task://%d) 并发竞态修复已提交验收，回归指标全部通过：\n\n" +
			"| 验证项 | 结果 | 备注 |\n" +
			"| --- | --- | --- |\n" +
			"| `TestReserveSeat` × 1,000 | **0 次失败** | 互斥事务边界消除超卖 |\n" +
			"| `go test -race` × 20 | **全部通过** | 64 并发协程回归 |\n" +
			"| P95 订座延迟 | **110ms** | 目标 < 120ms |\n\n" +
			"验收合并后我立即启动 [#T-%d](sailry-task://%d) 按客户端限流中间件，并通知 [林舟](sailry-bot://role/%s) 做发布前冒烟。",

		squadDeskTitle:             "默认群组 · v0.3 后端与发布同步",
		squadDeskTurn1User:         "群组同步一下当前后端稳定性和发布清单的状态。",
		squadDeskTurn1AssistantFmt: "后端这边 [#T-%d](sailry-task://%d) 已完成压测并提交验收，下一步紧接 [#T-%d](sailry-task://%d)。请 [林舟](sailry-bot://role/%s) 同步下 [#T-%d](sailry-task://%d) 的核对进展。",
		squadDeskTurn2User:         "林舟，对比度巡检和发布清单这边还有阻塞项吗？",
		squadDeskTurn2AssistantFmt: "深浅色主题对比度巡检 [#T-%d](sailry-task://%d) 已验收完成，等 [陆沉](sailry-bot://role/%s) 的 [#T-%d](sailry-task://%d) 合并后我来做最后一轮发布冒烟。",

		t1Title:    "复核桌面版的发布清单",
		t1Desc:     "逐项确认 v0.3 桌面端打包、签名与更新通道配置，核对中英文发布说明是否一致。",
		t1Criteria: []string{"清单中所有必选项勾选完成", "确认无阻塞级已知问题残留"},

		t2Title:         "完善第一次打开工作台时的窄窗口操作说明，并逐项核对键盘焦点顺序",
		t2Desc:          "结合 `docs/onboarding-narrow.md` 与 `src/focus_order.ts`，补齐 768px 以下窗口的首次引导步骤，并验证键盘焦点顺序和 `Esc` 返回行为。",
		t2Criteria:      []string{"窄窗口步骤与实际界面一致", "键盘 Tab / Shift+Tab / Esc 焦点回路完整", "补充中英文操作说明截图位"},
		t2Question:      "在窄窗口里，Tab 应该先聚焦侧栏联系人列表，还是直接进入联系人名片？",
		t2ExecUser:      "请核对灯塔文档中的窄窗口引导说明，并检查 `src/focus_order.ts` 的键盘焦点顺序。",
		t2ExecAssistant: "我已核对 `docs/onboarding-narrow.md` 与 `src/focus_order.ts`，并补齐了紧凑模式下的焦点过滤逻辑。\n\n相关参考文档可直接点击预览：[release-overview.pdf](docs/release-overview.pdf)、[architecture-spec.docx](docs/architecture-spec.docx)、[release-metrics.xlsx](docs/release-metrics.xlsx)、[launch-review.pptx](docs/launch-review.pptx)。\n\n在定稿前需要你确认一个交互细节：**在窄窗口里，Tab 应该先聚焦侧栏联系人列表，还是直接进入联系人名片？**",

		t3Title:    "为 POST /bookings 接入按客户端限流中间件",
		t3Desc:     "以 `X-Client-ID` 为维度实现令牌桶限流，仅作用于写接口 `POST /bookings`，超限时返回 HTTP 429 与 `Retry-After` 响应头。",
		t3Criteria: []string{"读接口不受影响", "限流额度支持按套餐配置", "p99 延迟保持在 40ms 以内"},

		t4Title:    "整理 v0.3 发布公告与截图素材",
		t4Desc:     "分别使用中英文演示环境截取联系人名片、任务详情面板、记录页、文件差异与数据库面板的高清截图，配合版本亮点文案整理发布公告。",
		t4Criteria: []string{"覆盖深浅色主题与中英文界面", "文案简洁准确、无测试占位符"},

		t5Title:              "修复订座并发测试的竞态条件",
		t5Desc:               "`TestReserveSeat` 在 CI 中约每五次失败一次，日志显示同一座位 `14C` 被并发写入两次。",
		t5Criteria:           []string{"消除检查与写入之间的竞态窗口", "新增 64 并发协程回归测试", "`go test -race ./...` 连续 20 次全通过"},
		t5Delivery:           "已将座位占用校验与写入收口至同一互斥/串行事务边界，补充 64 并发回归测试，`TestReserveSeat` × 1000 与 `-race` × 20 全部通过。",
		t5PreReviewNote:      "默认群组已完成预审：互斥事务边界与 64 并发回归测试全部复核通过。",
		releaseChannel:       "版本发布群",
		harborIssue:          "高峰时段的限流响应缺少重试时间",
		harborSummary:        "请在 429 响应中返回 Retry-After，方便客户端安排下一次请求。",
		beaconIssue:          "快速入门缺少环境变量示例",
		beaconSummary:        "在首次运行步骤前补充一份可以直接复制的本地配置示例。",
		t5OwnerAsk:           "请确认合并订座并发修复并纳入 v0.3 发布分支",
		t5ExecTurn1User:      "`TestReserveSeat` 在 CI 上大约每五次失败一次，日志提示 `seat 14C reserved 2 times`。",
		t5ExecTurn1Assistant: "已复现：50 次运行中有 3 次失败。根因是 `Reserve` 先读取座位状态再写入预订记录，两条操作未处于同一互斥边界内，导致并发请求同时判断座位空闲。",
		t5ExecTurn2User:      "请修复竞态并跑一遍完整的并发回归测试。",
		t5ExecTurn2Assistant: "已修复并完成验证，详情如下：\n\n| 检查项 | 结果 |\n|---|---|\n| `TestReserveSeat` × 1000 | 0 次失败 |\n| 完整测试加 `-race` × 20 | 全部通过 |\n| 并发冲突错误返回 | `ErrSeatTaken` |\n\n```go\nif got := reserved.Load(); got != 1 {\n    t.Fatalf(\"seat 14C reserved %d times, want 1\", got)\n}\n```",

		t6Title:      "补齐深浅色主题对比度回归检查",
		t6Desc:       "巡检联系人名片、任务详情面板、记录页与待回复提醒条在深浅色主题下的文字对比度。",
		t6Criteria:   []string{"正文与状态标签满足 WCAG AA 对比度", "深色模式下无发灰难辨状态胶囊"},
		t6Delivery:   "已完成深浅色两套主题下联系人名片、任务详情面板与记录页走查，标题、状态胶囊与提醒横幅对比度均达到 >= 4.5:1，相关截图已归档。",
		t6ReviewNote: "对比度检查完整，深浅色视觉层次清晰，验收通过。",

		chatTitle:          "为预订接口设计按客户端限流方案",
		chatTurn1User:      "给 `POST /bookings` 加上按客户端限流，秒杀期间匿名请求峰值很高。",
		chatTurn1Assistant: "建议使用**按客户端 ID 的令牌桶中间件**：\n\n1. 以 `X-Client-ID` 为限流键，额度按套餐动态读取。\n2. 仅挂载至 `POST /bookings`，`GET` 查询接口保持放行。\n3. 触发限流时返回 `429 Too Many Requests` 并附带 `Retry-After` 响应头。\n\n`internal/middleware/ratelimit.go` 已起草基础骨架，你可以直接在 Git 差异面板中查看改动。",

		databaseName: "灯塔发布指标 (SQLite)",
		sshName:      "预发布跳板机（示例）",
		dbCheckRows: [][4]string{
			{"联系人名片焦点回路", "许棠", "进行中", "等待窄窗口焦点顺序确认"},
			{"订座并发事务", "陆沉", "待验收", "1000 次压测零失败"},
			{"深浅色对比度", "林舟", "已通过", "AA 标准全部达标"},
			{"中英文演示数据", "林舟", "已通过", "独立隔离目录互不污染"},
		},

		noticeInputTitle:  "#T-2 等你回复 · 许棠",
		noticeReviewTitle: "#T-5 待你验收 · 陆沉",

		beaconGoal: "12 月 15 日前交付联系人名片与记录页可访问性改版，窄窗口与键盘操作全部可用。",
		harborGoal: "本季度把订座接口的 P95 延迟压到 120ms 以内，零超卖。",

		beaconBrief: demoReport{
			summary: "可访问性改版完成约 60%，焦点方案待确认，可能影响 12 月 15 日交付。",
			done:    []string{"#T-6 深浅色对比度审计通过 AA"},
			doing:   []string{"#T-1 发布清单复核", "#T-2 窄窗口名片焦点顺序"},
			risks:   []string{"焦点方案未定，再拖两天会挤压测试时间"},
			next:    []string{"确认方案后由许棠完成实现", "林舟安排回归测试"},
		},
		harborUpdate: demoReport{
			summary: "订座并发事务已交付待验收，P95 从 180ms 降到 110ms。",
			done:    []string{"#T-5 订座并发事务，1000 次压测零失败"},
			doing:   []string{"#T-3 GitHub #142 限流重试"},
			risks:   []string{"缺生产只读库凭据，无法做真实数据压测"},
			next:    []string{"你验收 #T-5 后合并发布"},
		},
		decisionTitle:   "窄窗口下用哪种键盘焦点顺序？",
		decisionBody:    "A：先侧栏联系人列表再联系人名片，和宽窗口一致；B：直接进入联系人名片，减少一次 Tab。许棠倾向 A。",
		decisionOptions: []string{"方案 A", "方案 B"},
		blockedTitle:    "压测需要生产只读数据库凭据",
		blockedBody:     "真实数据压测要连生产只读副本，请在连接设置里添加凭据，或者决定先用脱敏快照。",
		approvalTitle:   "运行星港接口压测基准脚本",
		approvalBody:    "陆沉请求在星港接口工作区执行 go test -race -count=20 ./internal/booking/... 以验证修复结果。",
	}
}

func enDemoCatalog() demoCatalog {
	return demoCatalog{
		beaconName: "Beacon Docs",
		harborName: "Harbor API",
		beaconReadme: `# Beacon Docs

Desktop onboarding guides, keyboard accessibility specs, and release checklists.

- Inspect ` + "`docs/onboarding-narrow.md`" + ` for compact-window onboarding steps
- Verify ` + "`docs/release-checklist.md`" + ` before tagging a desktop build
- Sample rich documents: ` + "`docs/release-overview.pdf`" + `, ` + "`docs/architecture-spec.docx`" + `, ` + "`docs/release-metrics.xlsx`" + `, ` + "`docs/launch-review.pptx`" + `
`,
		beaconOnboardingBefore: `# Narrow-Window Onboarding

When opening the workspace in a narrow window, the sidebar collapses into a drawer.

1. Press ` + "`Tab`" + ` to step through navigation controls.
2. Select a contact to open its Contact Card and waiting tasks.
`,
		beaconOnboardingAfter: `# Narrow-Window Onboarding

When opening the workspace in a narrow window, the sidebar collapses into a drawer so the main surface stays readable (>= 640px).

1. Decide whether initial ` + "`Tab`" + ` focuses the sidebar contact list or jumps directly to the Contact Card (pending review).
2. Press ` + "`Esc`" + ` to dismiss the Task Detail panel and restore Contact Card focus.
3. Verify focus ring contrast in both light and dark themes (>= 4.5:1).
`,
		beaconChecklist: `# Desktop Release Checklist

- [x] Verify macOS arm64 local Turso runtime loading
- [x] Complete light and dark theme contrast audit
- [ ] Confirm narrow-window keyboard focus order
- [ ] Capture bilingual zh-CN and en demo screenshots
`,
		harborReadme: `# Harbor API

High-concurrency seat reservation and bookings service for desktop demos.

- Key routes: ` + "`POST /bookings`" + `, ` + "`POST /seats/reserve`" + `
- Verify locally: ` + "`go test -race ./...`" + `
`,

		mayaName:                "Maya Chen",
		mayaDesc:                "Refines desktop interaction flows, narrow-window layouts, and keyboard accessibility",
		mayaInstructions:        "Focus on user-visible interaction polish, narrow-window ergonomics, and keyboard focus order. Ask concise clarifying questions when product trade-offs arise.",
		liamName:                "Liam Park",
		liamDesc:                "Owns backend concurrency safety, rate-limiting middleware, and transaction design",
		liamInstructions:        "Reproduce race conditions first, add deterministic regression tests, and deliver concise verification summaries.",
		noahName:                "Noah Brooks",
		noahDesc:                "Verifies release checklists, light/dark contrast regressions, and smoke coverage",
		noahInstructions:        "Check every release criterion methodically and record concrete verification evidence.",
		defaultTeamName:         "Default Group",
		defaultTeamDesc:         "Core backend engineering and release quality group",
		defaultTeamInstructions: "Own backend stability, race-safe delivery, and release verification with reproducible test proof.",
		designTeamName:          "Experience Design",
		designTeamDesc:          "Focuses on desktop UX polish, onboarding guides, and accessibility audits",
		designTeamInstructions:  "Polish desktop workflows, compact layouts, and keyboard accessibility across themes.",

		botSourceTitle:     "Audit onboarding keyboard steps and narrow-window screenshots",
		botSourceUser:      "Please audit the onboarding keyboard flow and narrow-window screenshots. Assign this task to Maya Chen.",
		botSourceAssistant: "Dispatched the narrow-window keyboard audit under Beacon Docs to Maya Chen in Experience Design.",
		botSourceTurn2User: "Give me a quick overview of all active tasks and what needs my attention.",
		botSourceTurn2Assistant: "There are **4 active tasks** right now:\n\n" +
			"- **Waiting for reply**: [#T-2 Narrow-window onboarding & focus audit](sailry-task://2) (Beacon Docs) needs a decision on compact-window Tab focus.\n" +
			"- **Ready for review**: [#T-5 Fix race condition in seat reservation test](sailry-task://5) (Harbor API) passed 1,000 stress runs.\n" +
			"- **In flight**: [#T-1 Desktop release checklist](sailry-task://1) and [#T-3 POST /bookings rate limiting](sailry-task://3) are on track.",

		mayaDeskTitle:     "Narrow-window keyboard focus audit",
		mayaDeskTaskShort: "Narrow-window onboarding & focus audit",
		mayaDeskUserFmt:   "Can you check what @%s is blocked on and summarize your current items?",
		mayaDeskAssistantFmt: "I finished auditing [#T-%d](sailry-task://%d) and updated compact-mode focus filtering. One interaction choice needs your call:\n\n" +
			"- **Option A (recommended)**: Focus the sidebar contact list first, matching wide windows.\n" +
			"- **Option B**: Jump straight to the task title to save one Tab.\n\n" +
			"[#T-%d](sailry-task://%d) is also in progress; once confirmed, I will sync with [Noah Brooks](sailry-bot://role/%s) for final QA.",

		liamDeskTitle:     "Harbor API race fix & rate limiting",
		liamDeskTaskShort: "Fix seat reservation race condition",
		liamDeskUserFmt:   "Did all regression tests pass for @%s? What is next for rate limiting?",
		liamDeskAssistantFmt: "[#T-%d](sailry-task://%d) is delivered for review with all concurrency checks green:\n\n" +
			"| Check | Result | Notes |\n" +
			"| --- | --- | --- |\n" +
			"| `TestReserveSeat` × 1,000 | **0 failures** | Serialized transaction boundary |\n" +
			"| `go test -race` × 20 | **Passed** | 64-goroutine regression suite |\n" +
			"| P95 reservation latency | **110ms** | Target < 120ms |\n\n" +
			"Once merged, I will start [#T-%d](sailry-task://%d) for per-client rate limiting and ping [Noah Brooks](sailry-bot://role/%s) for release smoke checks.",

		squadDeskTitle:             "Default Group · v0.3 backend & release sync",
		squadDeskTurn1User:         "Let's sync on backend stability and release checklist status.",
		squadDeskTurn1AssistantFmt: "Backend side: [#T-%d](sailry-task://%d) passed stress tests and is ready for review, with [#T-%d](sailry-task://%d) queued next. [Noah Brooks](sailry-bot://role/%s), how is [#T-%d](sailry-task://%d) looking?",
		squadDeskTurn2User:         "Noah, any blockers left on contrast checks or the release checklist?",
		squadDeskTurn2AssistantFmt: "Light/dark contrast audit [#T-%d](sailry-task://%d) is accepted. Once [Liam Park](sailry-bot://role/%s)'s [#T-%d](sailry-task://%d) merges, I'll run the final release smoke pass.",

		t1Title:    "Review desktop release checklist",
		t1Desc:     "Walk through the v0.3 desktop packaging, signing, and update-channel checklist and verify bilingual release notes.",
		t1Criteria: []string{"Every release gate checked off", "Zero open P0/P1 regressions"},

		t2Title:         "Refine narrow-window onboarding guide and audit keyboard focus order",
		t2Desc:          "Update `docs/onboarding-narrow.md` and `src/focus_order.ts` for windows under 768px and verify Tab / Shift+Tab / Esc focus restoration.",
		t2Criteria:      []string{"Onboarding steps match current compact-window behavior", "Full keyboard loop verified without focus traps", "Bilingual screenshot notes ready"},
		t2Question:      "In narrow windows, should Tab focus the sidebar contact list first or jump straight to the Contact Card?",
		t2ExecUser:      "Audit Beacon Docs narrow-window onboarding steps and review keyboard focus order in `src/focus_order.ts`.",
		t2ExecAssistant: "I reviewed `docs/onboarding-narrow.md` and updated `src/focus_order.ts` with compact-mode filtering.\n\nPreviewable reference documents: [release-overview.pdf](docs/release-overview.pdf), [architecture-spec.docx](docs/architecture-spec.docx), [release-metrics.xlsx](docs/release-metrics.xlsx), and [launch-review.pptx](docs/launch-review.pptx).\n\nBefore finalizing, please confirm one interaction choice: **In narrow windows, should Tab focus the sidebar contact list first or jump straight to the Contact Card?**",

		t3Title:    "Add per-client rate limiting middleware to POST /bookings",
		t3Desc:     "Implement a token bucket keyed by `X-Client-ID` for `POST /bookings` only, returning HTTP 429 with `Retry-After` when throttled.",
		t3Criteria: []string{"Read routes remain unthrottled", "Plan quotas configurable without redeploys", "Keep p99 latency under 40ms"},

		t4Title:    "Prepare v0.3 release notes and screenshots",
		t4Desc:     "Capture clean zh-CN and en screenshots of the Contact Card, Task Detail panel, Records page, Git diffs, and SQLite browser for the release post.",
		t4Criteria: []string{"Cover light and dark themes in both locales", "Crisp copy with zero placeholder text"},

		t5Title:              "Fix race condition in seat reservation test",
		t5Desc:               "`TestReserveSeat` fails roughly once every five CI runs with `seat 14C reserved 2 times`.",
		t5Criteria:           []string{"Eliminate check-then-insert race window", "Add 64-goroutine concurrent regression test", "Pass `go test -race ./...` 20 consecutive times"},
		t5Delivery:           "Serialized availability check and reservation insert under one critical section and added a 64-goroutine regression test; `TestReserveSeat` x 1,000 and `-race` x 20 all pass.",
		t5PreReviewNote:      "Pre-reviewed by Default Group: critical-section boundary and 64-goroutine stress regression verified cleanly.",
		releaseChannel:       "Release coordination",
		harborIssue:          "Rate limit responses omit the retry interval",
		harborSummary:        "Return Retry-After with HTTP 429 so clients can schedule their next request.",
		beaconIssue:          "Add an environment example to the quickstart",
		beaconSummary:        "Include a local configuration example before the first run instructions.",
		t5OwnerAsk:           "Confirm merging the seat-reservation concurrency fix into the v0.3 release branch",
		t5ExecTurn1User:      "`TestReserveSeat` flakes about 1 in 5 CI runs with `seat 14C reserved 2 times`.",
		t5ExecTurn1Assistant: "Reproduced: 3 failures in 50 runs. `Reserve` checked seat availability and inserted the booking in two separate operations, allowing concurrent callers to both observe an empty seat.",
		t5ExecTurn2User:      "Fix the race and run the full concurrent test suite.",
		t5ExecTurn2Assistant: "Fixed and verified across stress runs:\n\n| Check | Result |\n|---|---|\n| `TestReserveSeat` x 1,000 | 0 failures |\n| Full suite with `-race` x 20 | Passed |\n| Duplicate reservation error | `ErrSeatTaken` |\n\n```go\nif got := reserved.Load(); got != 1 {\n    t.Fatalf(\"seat 14C reserved %d times, want 1\", got)\n}\n```",

		t6Title:      "Complete light and dark theme contrast audit",
		t6Desc:       "Inspect Contact Cards, the Task Detail panel, Records rows, and warning banners across light and dark palettes.",
		t6Criteria:   []string{"Body text and badges meet WCAG AA contrast", "Status pills remain crisp on dark surfaces"},
		t6Delivery:   "Audited Contact Cards, the Task Detail panel, and the Records page across both themes; headers, status pills, and callouts all measure >= 4.5:1 contrast.",
		t6ReviewNote: "Contrast checks look great in both themes. Accepted.",

		chatTitle:          "Design per-client rate limiting for bookings API",
		chatTurn1User:      "Add per-client rate limiting to `POST /bookings` — anonymous traffic spikes hard during flash sales.",
		chatTurn1Assistant: "I recommend a **per-client token bucket middleware**:\n\n1. Key quotas by `X-Client-ID` with plan-level limits.\n2. Attach only to `POST /bookings` so read routes stay fast.\n3. Return `429 Too Many Requests` with a `Retry-After` header.\n\nI drafted the starter middleware in `internal/middleware/ratelimit.go` so you can inspect the diff right away in the Git workbench.",

		databaseName: "Beacon Release Metrics (SQLite)",
		sshName:      "Staging Bastion (Demo)",
		dbCheckRows: [][4]string{
			{"Contact Card Focus Loop", "Maya Chen", "In Progress", "Waiting on narrow-window focus choice"},
			{"Seat Reservation Race", "Liam Park", "In Review", "1,000 stress runs green"},
			{"Theme Contrast Audit", "Noah Brooks", "Accepted", "WCAG AA verified on light & dark"},
			{"Bilingual Demo Seed", "Noah Brooks", "Accepted", "Isolated zh-CN and en workspaces"},
		},

		noticeInputTitle:  "#T-2 Waiting for reply · Maya Chen",
		noticeReviewTitle: "#T-5 Ready for review · Liam Park",

		beaconGoal: "Ship the accessible Contact Card and Records experience by Dec 15, with narrow windows and keyboard use fully working.",
		harborGoal: "Bring reservation P95 latency under 120 ms this quarter with zero overbooking.",

		beaconBrief: demoReport{
			summary: "Accessibility redesign is about 60% done. The open focus decision may put the Dec 15 date at risk.",
			done:    []string{"#T-6 theme contrast audit passed AA"},
			doing:   []string{"#T-1 release checklist review", "#T-2 narrow-window Contact Card focus"},
			risks:   []string{"Two more days without a focus decision will squeeze testing"},
			next:    []string{"Maya implements the chosen option", "Noah schedules regression tests"},
		},
		harborUpdate: demoReport{
			summary: "Reservation concurrency is delivered for review; P95 dropped from 180 ms to 110 ms.",
			done:    []string{"#T-5 reservation transactions, 1,000 stress runs green"},
			doing:   []string{"#T-3 GitHub #142 rate-limit retries"},
			risks:   []string{"No production read-only credentials for real-data stress tests"},
			next:    []string{"Merge and release after you accept #T-5"},
		},
		decisionTitle:   "Which keyboard focus order should narrow windows use?",
		decisionBody:    "A: sidebar contact list first, then the Contact Card, as on wide windows. B: Contact Card first, saving one Tab. Maya prefers A.",
		decisionOptions: []string{"Option A", "Option B"},
		blockedTitle:    "Stress tests need production read-only credentials",
		blockedBody:     "Real-data stress tests need the production read-only replica. Add credentials in Connections, or decide to use an anonymized snapshot first.",
		approvalTitle:   "Run Harbor API race stress benchmark",
		approvalBody:    "Liam Park requested approval to run go test -race -count=20 ./internal/booking/... in the Harbor API workspace.",
	}
}

var demoApprovalID = protocol.ApprovalID{0, 0, 0, 0, 0, 0, 0x40, 0, 0x80, 0, 0, 0, 0, 0, 0x05, 0x01}

func demoBotState(ctx context.Context, w desktop.DemoWorkspace) (bot.StateSnapshot, error) {
	var state bot.StateSnapshot
	out, err := w.Do(ctx, protocol.Command{Kind: protocol.CallNativeModule, Data: &protocol.NativeModuleCall{
		Module: bot.ModuleID, Scope: protocol.NativeModuleScopeProfile, Action: "get_state", ReadOnly: true, Input: json.RawMessage("{}"),
	}})
	if err != nil {
		return state, err
	}
	raw, err := json.Marshal(out.Data)
	if err != nil {
		return state, err
	}
	var result protocol.NativeModuleResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return state, err
	}
	err = json.Unmarshal(result.Output, &state)
	return state, err
}

// Keep sample bindings offline. No connector account or real channel credentials
// are created, and replaying the seed preserves the user's triage decisions.
func seedDemoIntegrations(ctx context.Context, w desktop.DemoWorkspace, store *workitems.Store, copy demoCatalog, now time.Time, contact string, harbor, beacon protocol.ProjectID) error {
	state, err := demoBotState(ctx, w)
	if err != nil {
		return err
	}
	const target = "oc_demo_release"
	if !slices.ContainsFunc(state.Channels, func(ch bot.ChannelConfig) bool { return ch.Target == target && ch.TargetRecipient == contact }) {
		channel := bot.ChannelConfig{Kind: bot.ChannelKindBuiltin, Driver: "feishu", Name: copy.releaseChannel, Target: target, TargetRecipient: contact, Enabled: false,
			Config: map[string]string{"app_id": "demo-only", "app_secret": "demo-only"}}
		input, err := json.Marshal(map[string]bot.ChannelConfig{"channel": channel})
		if err != nil {
			return err
		}
		if _, err := w.Do(ctx, protocol.Command{Kind: protocol.CallNativeModule, Data: &protocol.NativeModuleCall{
			Module: bot.ModuleID, Scope: protocol.NativeModuleScopeProfile, Action: "save_channel", Input: input,
		}}); err != nil {
			return err
		}
	}
	for i, sample := range []struct {
		project                   protocol.ProjectID
		repo, key, title, summary string
	}{
		{harbor, "harbor-api", "#42", copy.harborIssue, copy.harborSummary},
		{beacon, "beacon-docs", "#17", copy.beaconIssue, copy.beaconSummary},
	} {
		id := "demo-" + sample.repo
		sources, err := store.ListProjectSources(sample.project)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(sources, func(s workitems.ProjectSource) bool { return s.ID == id }) {
			if _, err := store.SaveProjectSource(workitems.ProjectSource{
				ID: id, Project: sample.project, Kind: workitems.SourceKindGitHubRepo, Account: protocol.NewConnectorAccountID(),
				Owner: "sailry-demo", Repo: sample.repo, IncludeIssues: true, SubscriptionContact: contact, Enabled: false,
			}, 0); err != nil {
				return err
			}
		}
		items, err := store.ListTriageItems(sample.project, true)
		if err != nil {
			return err
		}
		ref := protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "sailry-demo/" + sample.repo + sample.key, Key: sample.key, Revision: "demo-v1"}
		if slices.ContainsFunc(items, func(item workitems.TriageItem) bool { return item.SourceID == id && item.Ref.ID == ref.ID }) {
			continue
		}
		item := workitems.TriageItem{Ref: ref, Title: sample.title, Summary: sample.summary, SubscriptionContact: contact,
			UpdatedAt: now.Add(-time.Duration(i+1) * time.Hour).UnixMilli()}
		if _, err := store.UpsertTriageItems(w.Node.ID(), sample.project, id, []workitems.TriageItem{item}, now.UnixMilli()); err != nil {
			return err
		}
	}
	return nil
}

// seedDemoCommandCenter links both projects' reports, escalations, and pending
// approval records. The review record is created by #T-5's delivery.
func seedDemoCommandCenter(store *workitems.Store, copy demoCatalog, now time.Time, beacon, harbor protocol.ProjectID, manager protocol.SessionID, designRecipient, defaultRecipient string, approvalItem uint64, approvalSession protocol.SessionID) error {
	_, _, _, _, existingReports, _, err := store.ReadCommandCenter()
	if err != nil {
		return err
	}
	projects := []struct {
		id     protocol.ProjectID
		goal   string
		health workitems.Health
		kind   string
		report demoReport
		at     time.Time
	}{
		{beacon, copy.beaconGoal, workitems.HealthAtRisk, workitems.ReportKindBrief, copy.beaconBrief, now.Add(-45 * time.Minute)},
		{harbor, copy.harborGoal, workitems.HealthOnTrack, workitems.ReportKindUpdate, copy.harborUpdate, now.Add(-16 * time.Minute)},
	}
	for _, project := range projects {
		_, found, err := store.ReadCharter(project.id)
		if err != nil {
			return err
		}
		if !found {
			_, err := store.SaveCharter(workitems.Charter{
				Project:  project.id,
				Lead:     workitems.LeadBot,
				Goal:     project.goal,
				Autonomy: workitems.AutonomyPropose,
				Brief:    workitems.BriefSchedule{Enabled: true, Weekdays: []int{1, 2, 3, 4, 5}, Hour: 9},
			}, 0)
			if err != nil {
				return fmt.Errorf("save charter: %w", err)
			}
		}
		hasReport := false
		for _, report := range existingReports {
			if report.Project == project.id && report.Kind == project.kind && report.Summary == project.report.summary {
				hasReport = true
				break
			}
		}
		if !hasReport {
			if _, _, _, err := store.PostReport(workitems.Report{
				Project: project.id,
				Kind:    project.kind,
				Health:  project.health,
				Summary: project.report.summary,
				Done:    project.report.done,
				Doing:   project.report.doing,
				Risks:   project.report.risks,
				Next:    project.report.next,
				At:      project.at.UnixMilli(),
				Session: manager,
			}, project.kind == workitems.ReportKindBrief); err != nil {
				return fmt.Errorf("post report: %w", err)
			}
		}
	}
	for _, item := range []workitems.InboxItem{
		{Key: "focus-order", Kind: workitems.InboxDecision, Recipient: designRecipient, Project: beacon, Session: manager,
			Title: copy.decisionTitle, Body: copy.decisionBody, Options: copy.decisionOptions},
		{Key: "credentials", Kind: workitems.InboxBlocked, Recipient: defaultRecipient, Project: harbor, Session: manager,
			Title: copy.blockedTitle, Body: copy.blockedBody},
	} {
		if _, _, _, err := store.UpsertEscalation(item); err != nil {
			return fmt.Errorf("add inbox escalation: %w", err)
		}
	}
	if _, _, err := store.UpsertInboxItem(workitems.InboxItem{
		Key:       workitems.TaskApprovalInboxKey(approvalSession, demoApprovalID),
		Kind:      workitems.InboxApproval,
		Recipient: defaultRecipient,
		Project:   harbor,
		Item:      approvalItem,
		Session:   approvalSession,
		Title:     copy.approvalTitle,
		Body:      copy.approvalBody,
		CreatedAt: now.Add(-11 * time.Minute).UnixMilli(),
	}); err != nil {
		return fmt.Errorf("add inbox approval: %w", err)
	}
	return nil
}
