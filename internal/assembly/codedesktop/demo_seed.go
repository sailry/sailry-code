//go:build !(sailry_no_tasks || sailry_no_bot || sailry_no_projects)

package codedesktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop/internal/demoi18n"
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
	copy, err := demoi18n.Load(w.Locale)
	if err != nil {
		return fmt.Errorf("load demo content: %w", err)
	}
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
		Name:       copy.BeaconName,
		Path:       beaconDir,
		Source:     protocol.ProjectsSource{Kind: "local"},
		Appearance: protocol.ProjectsAppearance{Icon: "book", Color: "teal"},
	})
	if err != nil {
		return fmt.Errorf("create beacon project: %w", err)
	}
	harbor, err := ensureDemoProject(ctx, w, existingProjects, protocol.ProjectsDraft{
		Name:       copy.HarborName,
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
		name:         copy.MayaName,
		description:  copy.MayaDesc,
		instructions: copy.MayaInstructions,
		model:        &protocol.RoleModel{Provider: demoProvider.ID, Model: "deepseek-v4-flash"},
	})
	if err != nil {
		return fmt.Errorf("seed ux_designer role: %w", err)
	}
	liam, err := ensureDemoRole(ctx, w, roleSpec{
		key:          "backend_architect",
		name:         copy.LiamName,
		description:  copy.LiamDesc,
		instructions: copy.LiamInstructions,
		model:        &protocol.RoleModel{Provider: demoProvider.ID, Model: "deepseek-v4-pro"},
	})
	if err != nil {
		return fmt.Errorf("seed backend_architect role: %w", err)
	}
	noah, err := ensureDemoRole(ctx, w, roleSpec{
		key:          "release_qa",
		name:         copy.NoahName,
		description:  copy.NoahDesc,
		instructions: copy.NoahInstructions,
		model:        &protocol.RoleModel{Provider: demoProvider.ID, Model: "deepseek-v4-pro"},
	})
	if err != nil {
		return fmt.Errorf("seed release_qa role: %w", err)
	}

	defaultTeam, err := ensureDemoTeam(ctx, w, teamSpec{
		key:          "default_team",
		name:         copy.DefaultTeamName,
		description:  copy.DefaultTeamDesc,
		instructions: copy.DefaultTeamInstructions,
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
		name:         copy.DesignTeamName,
		description:  copy.DesignTeamDesc,
		instructions: copy.DesignTeamInstructions,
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
		if err := ensureDemoDatabase(ctx, w, copy.DatabaseName, dbPath); err != nil {
			return fmt.Errorf("register demo database: %w", err)
		}
	}
	if demoSSH {
		if err := ensureDemoSSH(ctx, w, copy.SshName, harbor.ID); err != nil {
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
		Title:     copy.BotSourceTitle,
		Execution: protocol.ConversationExecutionModel,
		Association: &protocol.ConversationAssociation{
			Namespace: "sailry-code",
			Kind:      protocol.GroupChatAssociationKind,
			ID:        "sailry",
		},
		Turns: []desktop.DemoTurn{
			{
				User:       copy.BotSourceUser,
				Assistant:  copy.BotSourceAssistant,
				StartedAt:  now.Add(-40 * time.Minute),
				FinishedAt: now.Add(-39*time.Minute - 40*time.Second),
			},
			{
				User:       copy.BotSourceTurn2User,
				Assistant:  copy.BotSourceTurn2Assistant,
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
		Title:   copy.T2Title,
		Role:    &mayaRef,
		Turns: []desktop.DemoTurn{
			{
				User:       copy.T2ExecUser,
				Assistant:  copy.T2ExecAssistant,
				Speaker:    copy.MayaName,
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
		Title:   copy.T5Title,
		Role:    &liamRef,
		Turns: []desktop.DemoTurn{
			{
				User:       copy.T5ExecTurn1User,
				Assistant:  copy.T5ExecTurn1Assistant,
				Speaker:    copy.LiamName,
				StartedAt:  now.Add(-75 * time.Minute),
				FinishedAt: now.Add(-73 * time.Minute),
			},
			{
				User:       copy.T5ExecTurn2User,
				Assistant:  copy.T5ExecTurn2Assistant,
				Speaker:    copy.LiamName,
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
		Title:   copy.ChatTitle,
		Team:    &defaultTeamSel,
		Turns: []desktop.DemoTurn{
			{
				User:       copy.ChatTurn1User,
				Assistant:  copy.ChatTurn1Assistant,
				Speaker:    copy.LiamName,
				StartedAt:  now.Add(-14 * time.Minute),
				FinishedAt: now.Add(-13 * time.Minute),
			},
		},
	}); err != nil {
		return fmt.Errorf("seed harbor project conversation: %w", err)
	}

	// Seed Default Group chat before #T-5 work so #T-5 links directly to its originating group conversation.
	t3ID, t5ID, t6ID := uint64(3), uint64(5), uint64(6)
	if it, ok := findDemoBoardItem(existingItems, harbor.ID, copy.T3Title); ok {
		t3ID = it.ID
	}
	if it, ok := findDemoBoardItem(existingItems, harbor.ID, copy.T5Title); ok {
		t5ID = it.ID
	}
	if it, ok := findDemoBoardItem(existingItems, beacon.ID, copy.T6Title); ok {
		t6ID = it.ID
	}
	squadDeskSession, squadDeskTurn, err := ensureDemoSession(ctx, w, &existingSessions, demoProvider, desktop.DemoSession{
		Title: copy.SquadDeskTitle,
		Team:  &defaultTeamSel,
		Association: &protocol.ConversationAssociation{
			Namespace:          "sailry-code",
			Kind:               workitems.SquadDeskAssociation,
			ID:                 defaultTeam.ID.String(),
			RequestedDirectory: "team",
		},
		Turns: []desktop.DemoTurn{
			{
				User:       copy.SquadDeskTurn1User,
				Assistant:  fmt.Sprintf(copy.SquadDeskTurn1AssistantFmt, t5ID, t5ID, t3ID, t3ID, noah.ID.String(), t6ID, t6ID),
				Speaker:    copy.LiamName,
				StartedAt:  now.Add(-10 * time.Minute),
				FinishedAt: now.Add(-9*time.Minute - 25*time.Second),
			},
			{
				User:       copy.SquadDeskTurn2User,
				Assistant:  fmt.Sprintf(copy.SquadDeskTurn2AssistantFmt, t6ID, t6ID, liam.ID.String(), t5ID, t5ID),
				Speaker:    copy.NoahName,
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
		Title:               copy.T2Title,
		Message:             copy.T2Desc,
		State:               protocol.ProjectTaskWorkNeedsInput,
		Detail:              copy.T2Question,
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
		Title:               copy.T5Title,
		Message:             copy.T5Desc,
		State:               protocol.ProjectTaskWorkSubmitted,
		Detail:              copy.T5Delivery,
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
	t1, ok := findDemoBoardItem(existingItems, beacon.ID, copy.T1Title)
	if !ok {
		t1, err = store.Create(workitems.Draft{
			Title:              copy.T1Title,
			Node:               nodeID,
			Project:            beacon.ID,
			Description:        copy.T1Desc,
			AcceptanceCriteria: copy.T1Criteria,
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
	if t2Item.Owner != t2Owner || t2Item.Description != copy.T2Desc || !slices.Equal(t2Item.AcceptanceCriteria.Items(), copy.T2Criteria) {
		t2Item, err = store.Edit(t2Item.ID, t2Item.Revision, workitems.Draft{
			Title:              copy.T2Title,
			Node:               nodeID,
			Project:            beacon.ID,
			Description:        copy.T2Desc,
			AcceptanceCriteria: copy.T2Criteria,
			Owner:              t2Owner,
			SourceGroup:        t2Owner,
		})
		if err != nil {
			return fmt.Errorf("edit #T-2 owner: %w", err)
		}
	}

	// #T-3: To do · Assigned to Liam · Harbor API · Linked GitHub Issue ExternalRef.
	t3, ok := findDemoBoardItem(existingItems, harbor.ID, copy.T3Title)
	if !ok {
		t3, err = store.Create(workitems.Draft{
			Title:              copy.T3Title,
			Node:               nodeID,
			Project:            harbor.ID,
			Description:        copy.T3Desc,
			AcceptanceCriteria: copy.T3Criteria,
			Owner:              "role:" + liam.ID.String(),
			ExternalRefs:       []protocol.ExternalRef{demoHarborTaskRef()},
		})
		if err != nil {
			return fmt.Errorf("create #T-3: %w", err)
		}
	}

	// #T-4: To do · Self-owned · Projectless.
	if _, ok := findDemoBoardItem(existingItems, protocol.ProjectID{}, copy.T4Title); !ok {
		if _, err := store.Create(workitems.Draft{
			Title:              copy.T4Title,
			Node:               nodeID,
			Description:        copy.T4Desc,
			AcceptanceCriteria: copy.T4Criteria,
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
	if t5Item.Owner != t5Owner || t5Item.Description != copy.T5Desc || !slices.Equal(t5Item.AcceptanceCriteria.Items(), copy.T5Criteria) {
		t5Item, err = store.Edit(t5Item.ID, t5Item.Revision, workitems.Draft{
			Title:              copy.T5Title,
			Node:               nodeID,
			Project:            harbor.ID,
			Description:        copy.T5Desc,
			AcceptanceCriteria: copy.T5Criteria,
			Owner:              t5Owner,
			SourceGroup:        t5Owner,
		})
		if err != nil {
			return fmt.Errorf("edit #T-5 owner: %w", err)
		}
	}
	if t5Item.PreReviewStatus != workitems.PreReviewPassed || t5Item.OwnerAsk != copy.T5OwnerAsk {
		t5Item, err = store.CompletePreReviewWithAsk(t5Item.ID, t5Item.Revision, copy.T5PreReviewNote, copy.T5OwnerAsk)
		if err != nil {
			return fmt.Errorf("complete pre-review #T-5: %w", err)
		}
	}

	// #T-6: Done · Formally accepted · Noah · Beacon Docs.
	t6, ok := findDemoBoardItem(existingItems, beacon.ID, copy.T6Title)
	if !ok {
		t6, err = store.Create(workitems.Draft{
			Title:              copy.T6Title,
			Node:               nodeID,
			Project:            beacon.ID,
			Description:        copy.T6Desc,
			AcceptanceCriteria: copy.T6Criteria,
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
		t6, err = store.Deliver(t6.ID, t6.Revision, copy.T6Delivery)
		if err != nil {
			return fmt.Errorf("deliver #T-6: %w", err)
		}
	}
	if t6.Status == workitems.InReview {
		if _, err := store.Accept(t6.ID, t6.Revision, copy.T6ReviewNote); err != nil {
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
	mayaTaskRefLabel := fmt.Sprintf("#T-%d %s", t2Item.ID, copy.MayaDeskTaskShort)
	if _, _, err := ensureDemoSession(ctx, w, &existingSessions, demoProvider, desktop.DemoSession{
		Title: copy.MayaDeskTitle,
		Role:  &mayaRef,
		Association: &protocol.ConversationAssociation{
			Namespace:          "sailry-code",
			Kind:               workitems.BotDeskAssociation,
			ID:                 maya.ID.String(),
			RequestedDirectory: "role",
		},
		Turns: []desktop.DemoTurn{
			{
				User:       fmt.Sprintf(copy.MayaDeskUserFmt, mayaTaskRefLabel),
				Assistant:  fmt.Sprintf(copy.MayaDeskAssistantFmt, t2Item.ID, t2Item.ID, t1.ID, t1.ID, noah.ID.String()),
				Speaker:    copy.MayaName,
				References: []protocol.ConversationReference{taskEntityRef(t2Item, mayaTaskRefLabel, copy.BeaconName)},
				StartedAt:  now.Add(-22 * time.Minute),
				FinishedAt: now.Add(-21*time.Minute - 20*time.Second),
			},
		},
	}); err != nil {
		return fmt.Errorf("seed maya bot desk session: %w", err)
	}

	liamTaskRefLabel := fmt.Sprintf("#T-%d %s", t5Item.ID, copy.LiamDeskTaskShort)
	plans, summary := demoReportPlans(copy.Plans, liam.ID, maya.ID, harbor.ID, beacon.ID)
	summary = fmt.Sprintf(summary, t5Item.ID, t2Item.ID)
	sentAt := now.Add(-14 * time.Minute)
	desk, reportTurn, err := ensureDemoSession(ctx, w, &existingSessions, demoProvider, desktop.DemoSession{
		Title: copy.LiamDeskTitle,
		Role:  &liamRef,
		Association: &protocol.ConversationAssociation{
			Namespace:          "sailry-code",
			Kind:               workitems.BotDeskAssociation,
			ID:                 liam.ID.String(),
			RequestedDirectory: "role",
		},
		Turns: []desktop.DemoTurn{
			{
				User:       fmt.Sprintf(copy.LiamDeskUserFmt, liamTaskRefLabel),
				Assistant:  fmt.Sprintf(copy.LiamDeskAssistantFmt, t5Item.ID, t5Item.ID, t3.ID, t3.ID, noah.ID.String()),
				Speaker:    copy.LiamName,
				References: []protocol.ConversationReference{taskEntityRef(t5Item, liamTaskRefLabel, copy.HarborName)},
				StartedAt:  now.Add(-16 * time.Minute),
				FinishedAt: now.Add(-15*time.Minute - 10*time.Second),
			},
			{User: plans[0].Name, Assistant: summary, Speaker: copy.LiamName, StartedAt: sentAt.Add(-10 * time.Second), FinishedAt: sentAt},
		},
	})
	if err != nil {
		return fmt.Errorf("seed liam bot desk session: %w", err)
	}
	if err := seedDemoReports(ctx, w, store, plans, workitems.ReportDelivery{Event: "demo-daily", Session: desk.ID, Turn: reportTurn, State: "sent", At: sentAt.UnixMilli(), Body: summary}); err != nil {
		return fmt.Errorf("seed project reports: %w", err)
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
		Title:   copy.NoticeInputTitle,
		Message: copy.T2Question,
		Kind:    protocol.NotificationKindWarning,
		Session: &t2Session.ID,
	}); err != nil {
		return fmt.Errorf("publish needs-input notice: %w", err)
	}
	if err := ensureDemoNotification(ctx, w, &existingNotices, protocol.NotificationDraft{
		Title:   copy.NoticeReviewTitle,
		Message: copy.T5Delivery,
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

func seedDemoSQLite(path string, copy demoi18n.Catalog) error {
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
	for _, row := range copy.DbCheckRows {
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

func seedBeaconDocsRepo(dir string, copy demoi18n.Catalog) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	initial := map[string]string{
		"README.md":                 copy.BeaconReadme,
		"docs/onboarding-narrow.md": copy.BeaconOnboardingBefore,
		"docs/release-checklist.md": copy.BeaconChecklist,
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
		"docs/onboarding-narrow.md": copy.BeaconOnboardingAfter,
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

func seedHarborAPIRepo(dir string, copy demoi18n.Catalog) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	initial := map[string]string{
		"README.md": copy.HarborReadme,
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

var demoApprovalID = protocol.ApprovalID{0, 0, 0, 0, 0, 0, 0x40, 0, 0x80, 0, 0, 0, 0, 0, 0x05, 0x01}

func demoReportPlans(text demoi18n.PlanCopy, liam, maya protocol.RoleID, harbor, beacon protocol.ProjectID) ([]workitems.ReportPlan, string) {
	first, second := "role:"+liam.String(), "role:"+maya.String()
	return []workitems.ReportPlan{
		{Name: text.DailyName, Bot: first, Frequency: "daily", Hour: 9, Timezone: text.Timezone, Instructions: text.DailyInstructions},
		{Name: text.IncidentName, Bot: first, Project: harbor, Frequency: "interval", Hours: 2, Instructions: text.IncidentInstructions},
		{Name: text.WeeklyName, Bot: second, Project: beacon, Frequency: "weekly", Weekday: 5, Hour: 17, Minute: 30, Timezone: text.Timezone, Instructions: text.WeeklyInstructions},
		{Name: text.ReleaseName, Bot: second, Frequency: "daily", Hour: 18, Timezone: text.Timezone, Paused: true, Instructions: text.ReleaseInstructions},
	}, text.Summary
}

func demoReportsCall(ctx context.Context, w desktop.DemoWorkspace, action string, plan workitems.ReportPlan, dest any) error {
	input, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	out, err := w.Do(ctx, protocol.Command{Kind: protocol.CallNativeModule, Data: &protocol.NativeModuleCall{
		Module: "tasks", Scope: protocol.NativeModuleScopeProfile, Action: action, Input: input, ReadOnly: workitems.ReadOnlyAction(action),
	}})
	if err != nil {
		return err
	}
	raw, err := json.Marshal(out.Data)
	if err != nil {
		return err
	}
	var result protocol.NativeModuleResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	return json.Unmarshal(result.Output, dest)
}

func seedDemoReports(ctx context.Context, w desktop.DemoWorkspace, store *workitems.Store, plans []workitems.ReportPlan, delivery workitems.ReportDelivery) error {
	var existing workitems.ProjectReports
	if err := demoReportsCall(ctx, w, "project_reports", workitems.ReportPlan{}, &existing); err != nil {
		return err
	}
	for i, p := range plans {
		if idx := slices.IndexFunc(existing.Plans, func(prev workitems.ReportPlan) bool { return prev.Name == p.Name }); idx >= 0 {
			p = existing.Plans[idx]
		} else if err := demoReportsCall(ctx, w, "project_report_save", p, &p); err != nil {
			return err
		}
		if i == 0 {
			delivery.PlanID, delivery.Name, delivery.Bot = p.ID, p.Name, p.Bot
		}
	}
	return store.RecordReportDelivery(delivery)
}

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

func demoHarborTaskRef() protocol.ExternalRef {
	return protocol.ExternalRef{
		Provider: "github", Kind: "issue", ID: "142", Key: "harbor-api#142",
		URL: "https://example.invalid/harbor-api/issues/142",
	}
}

// Keep sample bindings offline. No connector account or real channel credentials
// are created, and replaying the seed preserves the user's triage decisions.
func seedDemoIntegrations(ctx context.Context, w desktop.DemoWorkspace, store *workitems.Store, copy demoi18n.Catalog, now time.Time, contact string, harbor, beacon protocol.ProjectID) error {
	state, err := demoBotState(ctx, w)
	if err != nil {
		return err
	}
	const target = "oc_demo_release"
	if !slices.ContainsFunc(state.Channels, func(ch bot.ChannelConfig) bool { return ch.Target == target && ch.TargetRecipient == contact }) {
		channel := bot.ChannelConfig{Kind: bot.ChannelKindBuiltin, Driver: "feishu", Name: copy.ReleaseChannel, Target: target, TargetRecipient: contact, Enabled: false,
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
	issue := func(repo, key string) protocol.ExternalRef {
		return protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "sailry-demo/" + repo + key, Key: key, Revision: "demo-v1"}
	}
	for i, sample := range []struct {
		project            protocol.ProjectID
		repo, name         string
		pending, processed workitems.TriageItem
	}{
		{harbor, "harbor-api", copy.HarborName,
			workitems.TriageItem{Ref: issue("harbor-api", "#42"), Title: copy.HarborIssue, Summary: copy.HarborSummary, Author: "kai-chen", Labels: []string{"bug", "api"}},
			workitems.TriageItem{Ref: demoHarborTaskRef(), Title: copy.T3Title, Summary: copy.HarborLinkedSummary, Author: "devon-park", Labels: []string{"feature", "api"}}},
		{beacon, "beacon-docs", copy.BeaconName,
			workitems.TriageItem{Ref: issue("beacon-docs", "#17"), Title: copy.BeaconIssue, Summary: copy.BeaconSummary, Author: "nina-gu", Labels: []string{"documentation"}},
			workitems.TriageItem{Ref: issue("beacon-docs", "#13"), Title: copy.DuplicateTitle, Summary: copy.DuplicateSummary, Author: "rui-qi", Labels: []string{"duplicate", "documentation"}}},
	} {
		id := "demo-" + sample.repo
		sources, err := store.ListProjectSources(sample.project)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(sources, func(s workitems.ProjectSource) bool { return s.ID == id }) {
			if _, err := store.SaveProjectSource(workitems.ProjectSource{
				ID: id, Name: sample.name, Project: sample.project, Kind: workitems.SourceKindGitHubRepo, Account: protocol.NewConnectorAccountID(),
				Owner: "sailry-demo", Repo: sample.repo, IncludeIssues: true, SubscriptionContact: contact, Enabled: false, Mode: workitems.SourceCollect,
			}, 0); err != nil {
				return err
			}
		}
		items, err := store.ListTriageItems(sample.project, true)
		if err != nil {
			return err
		}
		var drafts []workitems.TriageItem
		dismiss := map[string]bool{}
		for j, item := range []workitems.TriageItem{sample.pending, sample.processed} {
			if slices.ContainsFunc(items, func(existing workitems.TriageItem) bool {
				return existing.SourceID == id && existing.Ref.ID == item.Ref.ID
			}) {
				continue
			}
			item.SubscriptionContact = contact
			item.UpdatedAt = now.Add(-time.Duration(i+1+24*j) * time.Hour).UnixMilli()
			drafts = append(drafts, item)
			if sample.project == beacon && j == 1 {
				dismiss[item.Ref.ID] = true
			}
		}
		for j, extra := range copy.InboxSamples {
			ref := issue(sample.repo, extra.Ref)
			if extra.Repo != sample.repo || slices.ContainsFunc(items, func(existing workitems.TriageItem) bool {
				return existing.SourceID == id && existing.Ref.ID == ref.ID
			}) {
				continue
			}
			item := workitems.TriageItem{
				Ref:                 ref,
				Title:               extra.Title,
				Summary:             extra.Summary,
				Author:              extra.Author,
				Labels:              slices.Clone(extra.Labels),
				SubscriptionContact: contact,
				UpdatedAt:           now.Add(-time.Duration(i+2+j) * time.Hour).UnixMilli(),
			}
			drafts = append(drafts, item)
			if extra.Processed {
				dismiss[item.Ref.ID] = true
			}
		}
		// The store matches the Harbor issue to the existing task. Only dismiss
		// the newly inserted duplicate, never a decision made in a prior run.
		added, err := store.UpsertTriageItems(w.Node.ID(), sample.project, id, drafts, now.UnixMilli())
		if err != nil {
			return err
		}
		for _, item := range added {
			if dismiss[item.Ref.ID] {
				if _, err := store.DismissTriageItem(sample.project, item.ID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// seedDemoCommandCenter links both projects' reports, escalations, and pending
// approval records. The review record is created by #T-5's delivery.
func seedDemoCommandCenter(store *workitems.Store, copy demoi18n.Catalog, now time.Time, beacon, harbor protocol.ProjectID, manager protocol.SessionID, designRecipient, defaultRecipient string, approvalItem uint64, approvalSession protocol.SessionID) error {
	_, _, _, _, existingReports, _, err := store.ReadCommandCenter()
	if err != nil {
		return err
	}
	projects := []struct {
		id     protocol.ProjectID
		goal   string
		health workitems.Health
		kind   string
		report demoi18n.Report
		at     time.Time
	}{
		{beacon, copy.BeaconGoal, workitems.HealthAtRisk, workitems.ReportKindBrief, copy.BeaconBrief, now.Add(-45 * time.Minute)},
		{harbor, copy.HarborGoal, workitems.HealthOnTrack, workitems.ReportKindUpdate, copy.HarborUpdate, now.Add(-16 * time.Minute)},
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
			}, 0)
			if err != nil {
				return fmt.Errorf("save charter: %w", err)
			}
		}
		hasReport := false
		for _, report := range existingReports {
			if report.Project == project.id && report.Kind == project.kind && report.Summary == project.report.Summary {
				hasReport = true
				break
			}
		}
		if !hasReport {
			if _, _, _, err := store.PostReport(workitems.Report{
				Project: project.id,
				Kind:    project.kind,
				Health:  project.health,
				Summary: project.report.Summary,
				Done:    project.report.Done,
				Doing:   project.report.Doing,
				Risks:   project.report.Risks,
				Next:    project.report.Next,
				At:      project.at.UnixMilli(),
				Session: manager,
			}, project.kind == workitems.ReportKindBrief); err != nil {
				return fmt.Errorf("post report: %w", err)
			}
		}
	}
	for _, item := range []workitems.InboxItem{
		{Key: "focus-order", Kind: workitems.InboxDecision, Recipient: designRecipient, Project: beacon, Session: manager,
			Title: copy.DecisionTitle, Body: copy.DecisionBody, Options: copy.DecisionOptions},
		{Key: "credentials", Kind: workitems.InboxBlocked, Recipient: defaultRecipient, Project: harbor, Session: manager,
			Title: copy.BlockedTitle, Body: copy.BlockedBody},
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
		Title:     copy.ApprovalTitle,
		Body:      copy.ApprovalBody,
		CreatedAt: now.Add(-11 * time.Minute).UnixMilli(),
	}); err != nil {
		return fmt.Errorf("add inbox approval: %w", err)
	}
	return nil
}
