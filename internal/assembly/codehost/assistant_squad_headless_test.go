package codehost_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestHeadlessSquadWorkResumesIntoOrdinaryAcceptance(t *testing.T) {
	t.Parallel()
	const rejection = "The boundary case still fails in round two."
	const delivery = "The release checks passed."

	// Hold the final step so the board's running state and resolved decision
	// are observable independently of the new delivery.
	finalStep, releaseFinalStep := context.WithCancel(t.Context())
	defer releaseFinalStep()
	var steps []nodetest.Step
	for _, report := range []struct {
		id     string
		passed bool
		result string
	}{
		{"plan", true, "Implement the fix, then review and test it."},
		{"build-1", true, "Implemented the first version."},
		{"review-1", false, "Add the missing boundary case."},
		{"build-2", true, "Added the boundary case."},
		{"review-2", false, rejection},
		{"verify", true, delivery},
	} {
		arguments := nodetest.Arguments(map[string]any{"passed": report.passed, "result": report.result})
		steps = append(steps, nodetest.Step{ID: report.id, Tool: "report_team_step", Arguments: func() string {
			if report.id == "verify" {
				<-finalStep.Done()
			}
			return arguments()
		}}, nodetest.Step{})
	}
	model := nodetest.NewScript(steps...)
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, model, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	config := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionFull)
	seedP1bNodeDefaults(t, owner, config)
	project := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Release", Path: t.TempDir(), Appearance: protocol.DefaultProjectsAppearance(), Source: protocol.ProjectsSource{Kind: "local"},
	}})
	team := nodetest.Do[nativeprotocol.TeamProfile](t, owner, protocol.Command{
		Kind: "install_team_template", Data: &nativeprotocol.InstallTeamTemplate{Key: "delivery-squad"},
	})
	if team.Flow == nil || len(team.Flow.Steps) != 3 {
		t.Fatalf("delivery template did not install its workflow: %+v", team)
	}
	team.Flow.MaxRounds = 2
	team = nodetest.Do[nativeprotocol.TeamProfile](t, owner, protocol.Command{
		Kind: "put_team", Data: &nativeprotocol.CommandPutTeamPayload{Team: team, ExpectedRevision: team.Revision},
	})
	workID := nativeprotocol.NewRequestID()
	work := nodetest.Do[nativeprotocol.ProjectTaskWork](t, owner, protocol.Command{
		Kind: "start_project_task", Data: &nativeprotocol.StartProjectTaskInput{
			Task: &workID, Project: project.ID, Title: "Verify the release", Message: "Implement the fix and verify it.",
			Team: &nativeprotocol.TeamSelection{ID: team.ID, Revision: &team.Revision},
		},
	})
	if work.Session == nil || work.Turn == nil || work.ID != workID {
		t.Fatalf("task did not start a squad session: %+v", work)
	}

	// This reads the board written by the headless observer. A client import
	// here would mask an observer that missed the workflow transition.
	board := assistant.NewStore(profile)
	await := func(status string) assistant.Item {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), nodetest.Wait)
		defer cancel()
		poll := time.NewTicker(10 * time.Millisecond)
		defer poll.Stop()
		for {
			items, err := board.List()
			if err != nil || len(items) > 1 {
				t.Fatalf("expected one board card for work %s: %+v, %v", workID, items, err)
			}
			if len(items) == 1 && items[0].Flow != nil && items[0].Flow.Status == status {
				return items[0]
			}
			select {
			case <-ctx.Done():
				t.Fatalf("headless board never reached %s: %+v", status, items)
			case <-poll.C:
			}
		}
	}
	inbox := func(closed bool) []assistant.InboxItem {
		t.Helper()
		result, fault := callAssistantBoard[struct {
			Inbox []assistant.InboxItem `json:"inbox"`
		}](t, owner, "inbox_list", project.ID, map[string]any{"project": project.ID, "include_closed": closed})
		if fault != nil {
			t.Fatal(fault)
		}
		return result.Inbox
	}
	paused := await(nativeprotocol.TeamFlowAwaitingDecision)
	flow := paused.Flow
	if paused.Status != assistant.InReview || paused.WorkID != workID || paused.Assignment != *work.Session || flow.Turn != *work.Turn ||
		flow.Round != 2 || flow.Current != 1 || len(flow.Attempts) != 5 || flow.Attempts[2].Status != "rejected" ||
		flow.Attempts[3].Role != team.Flow.Steps[0].Role || flow.Attempts[4].Status != "rejected" || flow.Attempts[4].Result != rejection {
		t.Fatalf("squad did not return to implementation and stop at its limit: %+v, %+v", paused, flow)
	}
	pending := inbox(true)
	if len(pending) != 1 || !pending[0].FlowDecision || pending[0].Kind != assistant.InboxDecision || pending[0].State != assistant.InboxOpen ||
		pending[0].Item != paused.ID || pending[0].Session != *work.Session || pending[0].Body != rejection {
		t.Fatalf("expected one decision for the paused card: %+v", pending)
	}
	decisionID := pending[0].ID
	nodetest.Do[nativeprotocol.TeamFlowRun](t, owner, protocol.Command{
		Kind: nativeprotocol.ControlTeamFlow, Data: &nativeprotocol.CommandControlTeamFlowPayload{
			Session: flow.Session, Turn: flow.Turn, ExpectedRevision: flow.Revision, Step: flow.Current, Action: "skip",
		},
	})
	running := await(nativeprotocol.TeamFlowRunning)
	if running.ID != paused.ID || running.Status != assistant.InProgress || running.Flow.Current != 2 || running.Delivery != "" {
		t.Fatalf("skip did not resume the same card at its test step: %+v", running)
	}
	if rows := inbox(true); len(rows) != 1 || rows[0].ID != decisionID || rows[0].State != assistant.InboxResolved {
		t.Fatalf("resumed work kept its decision open: %+v", rows)
	}
	releaseFinalStep()
	completed := await(nativeprotocol.TeamFlowCompleted)
	attempts := completed.Flow.Attempts
	if completed.ID != paused.ID || completed.Status != assistant.InReview || completed.Delivery != delivery ||
		len(attempts) != 7 || attempts[5].Status != "skipped" || attempts[6].Role != team.Flow.Steps[2].Role || attempts[6].Result != delivery {
		t.Fatalf("final verification did not deliver the same card: %+v, %+v", completed, attempts)
	}
	ready := inbox(false)
	if len(ready) != 1 || ready[0].ID == decisionID || ready[0].Item != completed.ID || ready[0].Kind != assistant.InboxReview ||
		ready[0].FlowDecision || ready[0].Body != delivery {
		t.Fatalf("expected ordinary acceptance for the verified delivery: %+v", ready)
	}
	accepted, fault := callAssistantBoard[assistant.Item](t, owner, "card_accept", project.ID, map[string]any{"item": completed.ID, "revision": completed.Revision})
	if fault != nil || accepted.Status != assistant.Done || len(inbox(false)) != 0 {
		t.Fatalf("normal acceptance did not finish the task: %+v, %+v", accepted, fault)
	}
}
