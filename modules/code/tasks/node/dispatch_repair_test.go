package tasksnode

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestDispatchRepairDoesNotRedispatch(t *testing.T) {
	dir := t.TempDir()
	store := assistant.NewStore(dir)
	host := &preReviewTestHost{}
	svc := &BoardService{host: host, store: store}
	host.svc = svc
	project, otherProject := protocol.ProjectID{1}, protocol.ProjectID{2}
	team, otherTeam := protocol.TeamID{3}, protocol.TeamID{4}
	lead, reviewer, stranger := protocol.RoleID{5}, protocol.RoleID{6}, protocol.RoleID{7}
	owner := "team:" + team.String()
	host.projects = map[protocol.ProjectID]string{project: "Original", otherProject: "Other"}
	host.roles = []protocol.RoleProfile{{ID: lead, Revision: 1, Key: "lead", Name: "Lead"}, {ID: reviewer, Revision: 1, Key: "reviewer", Name: "Reviewer"}, {ID: stranger, Revision: 1, Key: "outside", Name: "Outside Reviewer"}}
	host.teams = []protocol.TeamProfile{{ID: team, Revision: 1, Key: "team", Name: "Team", Lead: &lead, Members: []protocol.RoleID{lead, reviewer}}, {ID: otherTeam, Revision: 1, Key: "other", Name: "Other team", Lead: &stranger, Members: []protocol.RoleID{stranger}}}
	invFor := func(team protocol.TeamID, selected protocol.RoleID, session protocol.SessionID) *native.AgentInvocation {
		s := protocol.Session{ID: session, Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.SquadDeskAssociation, ID: team.String()}}
		s.Roles.Team = &protocol.TeamReference{ID: team, Revision: 1}
		s.Roles.SelectedRole = selected
		if host.sessionsByID == nil {
			host.sessionsByID = map[protocol.SessionID]protocol.Session{}
		}
		host.sessionsByID[s.ID] = s
		inv := &native.AgentInvocation{Session: s}
		inv.Turn.Roles.Team = s.Roles.Team
		inv.Turn.Roles.SelectedRole = selected
		inv.Turn.Roles.Profiles = host.roles
		return inv
	}
	inv := invFor(team, lead, protocol.SessionID{8})
	unauthorized := invFor(otherTeam, stranger, protocol.SessionID{9})
	workID, child := protocol.RequestID{10}, protocol.SessionID{11}
	node := host.LocalNodeID()
	target, err := store.Create(assistant.Draft{Node: node, Project: project, Title: "Earlier work", Owner: owner})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	var id uint64
	inner := native.Tool{SchemaJSON: json.RawMessage(`{"type":"object","properties":{"project":{"type":"string"},"title":{"type":"string"},"message":{"type":"string"}},"required":["project","title","message"],"additionalProperties":false}`), Execute: func(_ context.Context, req native.ToolRequest) native.ToolResult {
		calls++
		if calls != 1 {
			t.Errorf("inner dispatch called %d times", calls)
			return native.ToolResult{Error: true}
		}
		var args map[string]any
		if err := json.Unmarshal(req.Arguments, &args); err != nil || len(args) != 3 {
			t.Fatalf("orchestration leaked into dispatch: %s, %v", req.Arguments, err)
		}
		_, it, _, err := store.ImportNodeWorkDetailedWithOwner(node, protocol.ProjectTaskWork{ID: workID, Revision: 1, Project: project, Title: "Follow up", State: protocol.ProjectTaskWorkInProgress, Session: &child, SourceGroup: &team, Team: &protocol.TeamSelection{ID: team, Revision: new(uint64(1))}, CreatedAt: 100, UpdatedAt: 100}, owner)
		if err != nil {
			t.Fatal(err)
		}
		id = it.ID
		// After validation, the target's owner changes. The batch attaches to the
		// real dispatched card but the subsequent linkage must fail at Store commit.
		target, err = store.Reassign(target.ID, target.Revision, "self")
		if err != nil {
			t.Fatal(err)
		}
		return native.ToolResult{Value: map[string]any{"item": id, "work": map[string]any{"id": workID}}}
	}}
	args := map[string]any{"project": project.String(), "title": "Follow up", "message": "Inspect the result", "batch_id": "repair-batch", "batch_goal": assistant.BatchGoalReview, "reviewer_role": "reviewer", "resolves": []uint64{target.ID}}
	// Model the scoped dispatcher's per-call state: both approval callbacks
	// and execution require the entry created by the inner Prepare.
	states := map[string]string{}
	var innerSteps []string
	step := func(req native.ToolRequest, from, to string) {
		t.Helper()
		if states[req.ID] != from {
			t.Fatalf("inner %s called before %s (call %s): %v", to, from, req.ID, states)
		}
		states[req.ID] = to
		innerSteps = append(innerSteps, to)
	}
	inner.Approval = true
	inner.Prepare = func(_ context.Context, req native.ToolRequest) error {
		step(req, "", "prepared")
		var a map[string]any
		if err := json.Unmarshal(req.Arguments, &a); err != nil || len(a) != 3 {
			t.Fatal("unclean dispatch prepare", string(req.Arguments))
		}
		return nil
	}
	inner.ConfigureApproval = func(_ context.Context, _ *sql.Conn, req native.ToolRequest, v protocol.ConversationApproval) (protocol.ConversationApproval, error) {
		step(req, "prepared", "configured")
		return v, nil
	}
	inner.Approved = func(req native.ToolRequest, _ protocol.ApprovalID, _ protocol.RequestID) {
		step(req, "configured", "claimed")
	}
	dispatch := inner.Execute
	inner.Execute = func(ctx context.Context, req native.ToolRequest) native.ToolResult {
		step(req, "claimed", "executed")
		return dispatch(ctx, req)
	}
	inner.ReleasePrepared = func(req native.ToolRequest) {
		if states[req.ID] != "" {
			step(req, "executed", "released")
			delete(states, req.ID)
		}
	}
	wrapped := wrapOrchestratedDispatchTool(inner, host, svc, inv, true)
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("dispatch.json", wrapped.Definition.InputSchema); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile("dispatch.json")
	if err != nil {
		t.Fatal(err)
	}
	if schema.Validate(map[string]any{"project": project.String()}) == nil {
		t.Fatal("ordinary dispatch lost required execution brief")
	}
	seq := byte(0)
	// Simulate schema admission, Prepare, BeginApproval input, ConfigureApproval,
	// claim notification, Execute and deferred release in SDK order.
	call := func(tool native.Tool, args map[string]any) native.ToolResult {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		var input any
		if err = json.Unmarshal(raw, &input); err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(input); err != nil {
			t.Fatalf("formal schema rejected request: %v", err)
		}
		seq++
		req := native.ToolRequest{ID: fmt.Sprintf("dispatch-%d", seq), Name: "dispatch_project_task", Arguments: raw}
		defer tool.ReleasePrepared(req)
		if err := tool.Prepare(t.Context(), req); err != nil {
			return toolFaultResult(err)
		}
		if !tool.Approval && (tool.Confirm == nil || !tool.Confirm(req)) {
			t.Fatal("missing fresh approval request")
		}
		v := protocol.ConversationApproval{ID: protocol.ApprovalID{seq}, State: protocol.ConversationApprovalStatePending, Source: protocol.ConversationApprovalSourceUser}
		v, err = tool.ConfigureApproval(t.Context(), nil, req, v)
		if err != nil {
			t.Fatal(err)
		}
		if v.State != protocol.ConversationApprovalStatePending {
			t.Fatal("reused dispatch authorization")
		}
		tool.Approved(req, v.ID, protocol.RequestID{seq})
		return tool.Execute(t.Context(), req)
	}
	get := func() assistant.Item {
		t.Helper()
		it, ok, err := assistant.NewStore(dir).Item(id)
		if !ok || err != nil {
			t.Fatalf("card %d: %v", id, err)
		}
		return it
	}
	res := call(wrapped, args)
	receipt := struct {
		Status string `json:"binding_status"`
		Repair uint64 `json:"repair_item"`
		Work   struct {
			ID protocol.RequestID `json:"id"`
		} `json:"work"`
	}{}
	raw, err := json.Marshal(res.Value)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &receipt); err != nil || res.Error || res.Failure != nil || receipt.Status != "incomplete" || receipt.Repair != id || receipt.Work.ID != workID || calls != 1 {
		t.Fatalf("missing partial-success receipt: %+v, %v", res, err)
	}
	partial := get()
	if partial.WorkID != workID || partial.BatchID != "repair-batch" || partial.ReviewerRole != "role:"+reviewer.String() || partial.Resolves.Len() != 0 {
		t.Fatalf("partial store state=%+v", partial)
	}
	target, err = store.Reassign(target.ID, target.Revision, owner)
	if err != nil {
		t.Fatal(err)
	}
	args["repair_item"] = receipt.Repair
	delete(args, "title")
	delete(args, "message")
	t.Run("owner authority revoked during approval", func(t *testing.T) {
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		r := native.ToolRequest{ID: "repair-revoked", Name: "dispatch_project_task", Arguments: raw}
		if err := wrapped.Prepare(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		defer wrapped.ReleasePrepared(r)
		v := protocol.ConversationApproval{ID: protocol.ApprovalID{89}, State: protocol.ConversationApprovalStatePending, Source: protocol.ConversationApprovalSourceUser}
		if _, err = wrapped.ConfigureApproval(t.Context(), nil, r, v); err != nil {
			t.Fatal(err)
		}
		target, err = store.Reassign(target.ID, target.Revision, "self")
		if err != nil {
			t.Fatal(err)
		}
		wrapped.Approved(r, v.ID, protocol.RequestID{89})
		res := wrapped.Execute(t.Context(), r)
		if !res.Error && res.Failure == nil || get() != partial || calls != 1 {
			t.Fatal("owner change did not revoke repair", res)
		}
		target, err = store.Reassign(target.ID, target.Revision, owner)
		if err != nil {
			t.Fatal(err)
		}
	})
	t.Run("fresh one-time approval", func(t *testing.T) {
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		r := native.ToolRequest{ID: "repair-denied", Name: "dispatch_project_task", Arguments: raw}
		if err := wrapped.Prepare(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		defer wrapped.ReleasePrepared(r)
		v := protocol.ConversationApproval{ID: protocol.ApprovalID{90}, State: protocol.ConversationApprovalStateApproved, Source: protocol.ConversationApprovalSourceStandingGrant}
		if _, err := wrapped.ConfigureApproval(t.Context(), nil, r, v); err == nil {
			t.Fatal("accepted previous grant")
		}
		v.State, v.Source = protocol.ConversationApprovalStatePending, protocol.ConversationApprovalSourceUser
		if _, err := wrapped.ConfigureApproval(t.Context(), nil, r, v); err != nil {
			t.Fatal(err)
		}
		wrapped.Approved(r, protocol.ApprovalID{1}, protocol.RequestID{1})
		res := wrapped.Execute(t.Context(), r)
		if !res.Error && res.Failure == nil || get() != partial || calls != 1 {
			t.Fatal("unrelated approval authorized repair", res)
		}
	})
	reject := func(t *testing.T, actor *native.AgentInvocation, bad map[string]any) {
		t.Helper()
		before := get()
		res := call(wrapOrchestratedDispatchTool(inner, host, svc, actor, true), bad)
		if !res.Error && res.Failure == nil {
			t.Errorf("expected explicit rejection, got %+v", res)
		}
		if calls != 1 || get() != before {
			t.Errorf("rejected invocation dispatched or changed card")
		}
	}
	t.Run("wrong project", func(t *testing.T) {
		bad := maps.Clone(args)
		bad["project"] = otherProject.String()
		delete(bad, "resolves")
		reject(t, inv, bad)
	})
	t.Run("wrong owner", func(t *testing.T) {
		bad := map[string]any{"project": project.String(), "repair_item": id}
		reject(t, unauthorized, bad)
	})
	t.Run("idempotent repair", func(t *testing.T) {
		var repaired assistant.Item
		for attempt := range 2 {
			res = call(wrapped, args)
			var fields struct {
				Status string `json:"binding_status"`
				Item   uint64 `json:"item"`
			}
			raw, _ = json.Marshal(res.Value)
			err = json.Unmarshal(raw, &fields)
			if err != nil || res.Error || res.Failure != nil || fields.Status == "incomplete" || fields.Item != id {
				t.Fatalf("repair %d: %+v, %v", attempt, res, err)
			}
			after := get()
			if calls != 1 || after.WorkID != workID || after.ID != id || !slices.Equal(after.Resolves.Slice(), []uint64{target.ID}) || after.BatchID != partial.BatchID || after.ReviewerRole != partial.ReviewerRole || attempt == 1 && after != repaired {
				t.Fatalf("repair %d calls=%d after=%+v", attempt, calls, after)
			}
			repaired = after
		}
	})
	for _, alias := range []string{stranger.String(), "role:" + stranger.String(), "outside", "Outside Reviewer"} {
		t.Run("nonmember/"+alias, func(t *testing.T) {
			// The turn includes this role profile but the authoritative team does not.
			bad := maps.Clone(args)
			bad["reviewer_role"] = alias
			delete(bad, "repair_item")
			bad["title"], bad["message"] = "unauthorized", "should not dispatch"
			probe := inner
			attempts := 0
			probe.Execute = func(context.Context, native.ToolRequest) native.ToolResult {
				attempts++
				return native.ToolResult{Error: true}
			}
			before := get()
			res := call(wrapOrchestratedDispatchTool(probe, host, svc, inv, true), bad)
			if attempts != 0 || !res.Error && res.Failure == nil || get() != before {
				t.Fatalf("nonmember %q reached dispatch (calls=%d): %+v", alias, attempts, res)
			}
		})
	}
	if !slices.Equal(innerSteps, []string{"prepared", "configured", "claimed", "executed", "released"}) {
		t.Fatalf("unexpected inner dispatch lifecycle: %v", innerSteps)
	}
}
