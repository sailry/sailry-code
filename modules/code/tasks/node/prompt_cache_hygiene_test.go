package tasksnode

import (
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestPromptCacheHygieneNoStaticDuplicationInModelContext(t *testing.T) {
	project := protocol.ProjectID{42}
	host, svc, store := newWorkHost(t, map[protocol.ProjectID]string{project: "Sailry Code"})
	roleID := protocol.RoleID{7}
	roleKey := "role:" + roleID.String()
	host.roles = []protocol.RoleProfile{{ID: roleID, Revision: 1, Name: "Engineer"}}

	if _, err := store.Create(assistant.Draft{
		Project: project,
		Title:   "Keep cache prefix stable",
		Owner:   roleKey,
	}); err != nil {
		t.Fatal(err)
	}

	inv := &native.AgentInvocation{
		Session: protocol.Session{
			ID: protocol.SessionID{9},
			Association: &protocol.ConversationAssociation{
				Namespace: "sailry-code",
				Kind:      assistant.BotDeskAssociation,
				ID:        roleID.String(),
			},
		},
	}
	inv.Turn.Roles.ReplySpeaker = "Engineer"
	inv.Turn.Roles.Profiles = []protocol.RoleProfile{{ID: roleID, Revision: 1, Name: "Engineer"}}

	// Ephemeral ModelContextForTurn must only carry compact live state (projects + open tasks),
	// never duplicating static coordinatorRules, dispatchModeSelectionRules, or modeCatalog.
	parts, err := taskPromptContributor(t.Context(), host, inv, bot.ContactInfo{Kind: "bot", Key: roleKey})
	if err != nil {
		t.Fatalf("taskPromptContributor: %v", err)
	}
	joined := strings.Join(parts, "\n\n")
	if !strings.Contains(joined, "Sailry Code") || !strings.Contains(joined, "Keep cache prefix stable") {
		t.Fatalf("expected compact live project and open-task context, got %q", joined)
	}
	for _, staticSnippet := range []string{
		"central task dispatcher",
		"Evidence-Pack",
		"Available registered dispatch_project_task modes",
		"Quote the relevant owner request verbatim",
	} {
		if strings.Contains(joined, staticSnippet) {
			t.Fatalf("ephemeral ModelContextForTurn unexpectedly duplicated static prompt %q", staticSnippet)
		}
	}

	// Persisted TurnInstruction on list_project_tasks carries the stable static rules once,
	// without mixing volatile open-task revisions that would bust KV cache.
	tools, err := contactTools(t.Context(), host, inv)
	if err != nil {
		t.Fatalf("contactTools: %v", err)
	}
	var turnInst string
	for _, tl := range tools {
		if tl.TurnInstruction.Key == "contact_discussion" {
			turnInst = tl.TurnInstruction.Text
			break
		}
	}
	if !strings.Contains(turnInst, "central task dispatcher") || !strings.Contains(turnInst, "Quote the relevant owner request verbatim") || !strings.Contains(turnInst, "Evidence-Pack") {
		t.Fatalf("contact_discussion TurnInstruction missing expected static dispatcher/briefing rules: %q", turnInst)
	}
	if strings.Contains(turnInst, "Keep cache prefix stable") {
		t.Fatalf("stable contact_discussion TurnInstruction must not embed volatile open task titles: %q", turnInst)
	}
	_ = svc
}

func TestTurnOriginMemberOpinionsPeerReviewAndStableToolSchemas(t *testing.T) {
	project := protocol.ProjectID{43}
	host, _, _ := newWorkHost(t, map[protocol.ProjectID]string{project: "Sailry Code"})
	roleID := protocol.RoleID{8}
	host.roles = []protocol.RoleProfile{{ID: roleID, Revision: 1, Name: "Engineer"}}

	// 1. Group discussion (request_member_opinions) and tasks Channel origins are admitted.
	opinionsInv := &native.AgentInvocation{}
	opinionsInv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: memberOpinionsOriginLabel}
	if !isTaskTurnOrigin(opinionsInv) {
		t.Fatal("expected isTaskTurnOrigin to admit memberOpinionsOriginLabel")
	}
	channelInv := &native.AgentInvocation{}
	channelInv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: "Channel:feishu"}
	if !isTaskTurnOrigin(channelInv) {
		t.Fatal("expected isTaskTurnOrigin to admit tasks external channel origin")
	}

	// 2. accept_task and cancel_task remain in contactTools on triage_handoff turns (KV-cache stable ToolSchemas).
	handoffInv := &native.AgentInvocation{
		Session: protocol.Session{
			ID: protocol.SessionID{10},
			Association: &protocol.ConversationAssociation{
				Namespace: "sailry-code",
				Kind:      assistant.BotDeskAssociation,
				ID:        roleID.String(),
			},
		},
	}
	handoffInv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: triageHandoffOriginLabel}
	handoffInv.Turn.Roles.ReplySpeaker = "Engineer"
	handoffInv.Turn.Roles.Profiles = []protocol.RoleProfile{{ID: roleID, Revision: 1, Name: "Engineer"}}
	tools, err := contactTools(t.Context(), host, handoffInv)
	if err != nil {
		t.Fatalf("contactTools on handoff: %v", err)
	}
	var hasAccept, hasCancel bool
	for _, tl := range tools {
		switch tl.Definition.Name {
		case "accept_task":
			hasAccept = true
		case "cancel_task":
			hasCancel = true
		}
	}
	if !hasAccept || !hasCancel {
		t.Fatalf("expected accept_task and cancel_task to stay in ToolSchemas for KV cache stability, got accept=%v cancel=%v", hasAccept, hasCancel)
	}

	// 3. Peer-review prompt has peer-reviewer role without contradictory coordinator lines.
	item := assistant.Item{ID: 7, Title: "Audit auth", ManagedWorktree: true, Branch: "task/auth", ReviewCommit: "abc123"}
	peerPrompt := ownerPreReviewPromptWithMode("Sailry Code", item, false, true, ownerPreReviewPayload{Item: 7})
	if !strings.Contains(peerPrompt, "independent peer reviewer") {
		t.Fatalf("expected peer reviewer role in peerPrompt, got %q", peerPrompt)
	}
	if strings.Contains(peerPrompt, "NOT a code reviewer") || strings.Contains(peerPrompt, "automatically merge") {
		t.Fatalf("peerPrompt must not contain contradictory coordinator/auto-merge text: %q", peerPrompt)
	}
}

func TestGroupLeadPromptDocumentsRoleTeamAndBatchRouting(t *testing.T) {
	project := protocol.ProjectID{44}
	host, _, _ := newWorkHost(t, map[protocol.ProjectID]string{project: "Sailry Code"})
	leadID := protocol.RoleID{11}
	memberID := protocol.RoleID{12}
	teamID := protocol.TeamID{21}
	host.roles = []protocol.RoleProfile{
		{ID: leadID, Revision: 1, Name: "Coordinator"},
		{ID: memberID, Revision: 1, Name: "Engineer"},
	}
	host.teams = []protocol.TeamProfile{
		{ID: teamID, Revision: 1, Name: "Dev Group", Lead: &leadID, Members: []protocol.RoleID{leadID, memberID}},
	}
	inv := &native.AgentInvocation{
		Session: protocol.Session{
			ID: protocol.SessionID{11},
			Association: &protocol.ConversationAssociation{
				Namespace: "sailry-code",
				Kind:      assistant.SquadDeskAssociation,
				ID:        teamID.String(),
			},
		},
	}
	inv.Turn.Roles.Team = &protocol.TeamReference{ID: teamID, Revision: 1}
	inv.Turn.Roles.SelectedRole = leadID
	inv.Turn.Roles.ReplySpeaker = "Coordinator"

	tools, err := contactTools(t.Context(), host, inv)
	if err != nil {
		t.Fatalf("contactTools: %v", err)
	}
	var turnInst string
	for _, tl := range tools {
		if tl.TurnInstruction.Key == "contact_discussion:"+leadID.String() {
			turnInst = tl.TurnInstruction.Text
			break
		}
	}
	for _, snippet := range []string{
		`single-specialty or focused single-module work -> pass one member's ` + "`role`" + ` ID/revision with ` + "`mode: \"code\"`",
		`cross-specialty or multi-module cohesive delivery`,
		`current group's ` + "`team`" + ` ID/revision with ` + "`mode: \"flagship\"`",
		`shared ` + "`batch_id`" + ` + ` + "`batch_goal`",
	} {
		if !strings.Contains(turnInst, snippet) {
			t.Fatalf("group lead TurnInstruction missing %q: %q", snippet, turnInst)
		}
	}
	parts, err := taskPromptContributor(t.Context(), host, inv, bot.ContactInfo{
		Kind:        "group",
		Key:         "team:" + teamID.String(),
		Speaker:     "role:" + leadID.String(),
		IsGroupLead: true,
	})
	if err != nil {
		t.Fatalf("taskPromptContributor: %v", err)
	}
	if strings.Contains(strings.Join(parts, "\n"), "cross-specialty") {
		t.Fatalf("ephemeral taskPromptContributor must not duplicate static groupLeadInstructions")
	}
}

func TestLeadlessSquadKeepsSelfDispatchPrompt(t *testing.T) {
	project := protocol.ProjectID{45}
	host, _, _ := newWorkHost(t, map[protocol.ProjectID]string{project: "Sailry Code"})
	memberID := protocol.RoleID{15}
	teamID := protocol.TeamID{25}
	host.roles = []protocol.RoleProfile{{ID: memberID, Revision: 1, Name: "Specialist"}}
	host.teams = []protocol.TeamProfile{{ID: teamID, Revision: 1, Name: "Leadless Squad", Lead: nil, Members: []protocol.RoleID{memberID}}}
	inv := &native.AgentInvocation{
		Session: protocol.Session{
			ID: protocol.SessionID{15},
			Association: &protocol.ConversationAssociation{
				Namespace: "sailry-code",
				Kind:      assistant.SquadDeskAssociation,
				ID:        teamID.String(),
			},
		},
	}
	inv.Turn.Roles.Team = &protocol.TeamReference{ID: teamID, Revision: 1}
	inv.Turn.Roles.ReplySpeaker = "Leadless Squad"

	tools, err := contactTools(t.Context(), host, inv)
	if err != nil {
		t.Fatalf("contactTools: %v", err)
	}
	var turnInst string
	for _, tl := range tools {
		if tl.TurnInstruction.Key == "contact_discussion" {
			turnInst = tl.TurnInstruction.Text
			break
		}
	}
	if !strings.Contains(turnInst, "Assign project work to yourself") {
		t.Fatalf("leadless squad missing self-dispatch contactInstructions: %q", turnInst)
	}
	if !strings.Contains(turnInst, "sailry-bot://team/"+teamID.String()) {
		t.Fatalf("leadless squad missing team link: %q", turnInst)
	}
	if strings.Contains(turnInst, "You coordinate this group chat") {
		t.Fatalf("leadless squad unexpectedly received groupLeadInstructions: %q", turnInst)
	}
}
