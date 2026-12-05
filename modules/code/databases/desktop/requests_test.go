package desktop

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/codecmd"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestDatabaseReceiptUsesOriginalRequestWithoutReplaying(t *testing.T) {
	var sent protocol.RequestID
	var runs int
	node := protocol.NodeID{1}
	r := newRequestManager(view.Services{
		Prepare: func(command protocol.Command) protocol.Request { return protocol.NewRequest(node, command) },
		Settle: func(_ context.Context, request protocol.Request) (protocol.Output, error) {
			runs++
			sent = request.ID
			mod, act, isMod := codecmd.ActionOf(request.Command)
			if request.Target != node || request.Plugin != nil || !isMod || mod != "databases" || act != "query_database" {
				t.Fatalf("unexpected request: %+v", request)
			}
			return protocol.Output{}, &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: "Fixture lost the reply"}
		},
		Resolve: func(_ context.Context, request protocol.Request) (view.Receipt, error) {
			if request.ID != sent || request.Target != node {
				t.Fatalf("inspection changed request: %+v", request)
			}
			raw, _ := json.Marshal(protocol.DatabaseOutcome{
				Kind: "query", Data: protocol.DatabaseResultSet{Columns: []string{"large"}, Rows: [][]protocol.DatabaseValue{{{Kind: "integer", Data: int64(math.MaxInt64)}}}},
			})
			return view.Receipt{State: "applied", Output: protocol.Output{Kind: "native_module_result", Data: &protocol.NativeModuleResult{Output: raw}}}, nil
		},
	})
	profile := protocol.DatabaseProfile{ID: protocol.NewDatabaseID(), Revision: math.MaxUint64}
	cmd, err := queryCommand(profile, nil, "SELECT 1", true)
	if err != nil {
		t.Fatal(err)
	}
	id, err := r.prepareCommand(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if _, flt, err := r.complete(t.Context(), id); err != nil || flt == nil || flt.Code != protocol.ErrorCodeOutcomeUnknown {
		t.Fatalf("first execution = %+v, %v", flt, err)
	}
	if _, _, err := r.complete(t.Context(), id); err == nil {
		t.Fatal("the same request draft was redispatched")
	}
	kind, output, flt, err := r.outcome(t.Context(), id)
	if err != nil || flt != nil || kind != outcomeCompleted {
		t.Fatalf("inspection failed: kind=%v, fault=%+v, err=%v", kind, flt, err)
	}
	outcome, ok := codecmd.Decode[protocol.DatabaseOutcome](output)
	if !ok || outcome.Kind != "query" {
		t.Fatalf("unexpected outcome: %+v", output)
	}
	rs, ok := protocol.DataAs[protocol.DatabaseResultSet](outcome.Data)
	if !ok || len(rs.Rows) != 1 || formatCell(rs.Rows[0][0]) != "9223372036854775807" {
		t.Fatalf("inspection did not return exact SQLite data: %+v", rs)
	}
	if runs != 1 {
		t.Fatalf("expected one dispatched request, got %d", runs)
	}
	if _, err := r.prepareCommand(cancelCommand(protocol.NewRequestID())); err == nil {
		t.Fatal("the database view prepared cancellation of an unrelated request")
	}
}

func TestDatabasePreparedConnectionUsesNativeSecretHandle(t *testing.T) {
	const password = "sqlite-test-never-printed"
	var captured protocol.Command
	r := newRequestManager(view.Services{
		Node: protocol.NodeID{1},
		Prepare: func(command protocol.Command) protocol.Request {
			captured = command
			return protocol.NewRequest(protocol.NodeID{1}, command)
		},
	})
	profile := protocol.DatabaseProfile{
		ID:       protocol.NewDatabaseID(),
		Revision: math.MaxUint64,
		Name:     "fixture",
		ReadOnly: true,
		Connection: protocol.DatabaseConnection{
			Kind: "network",
			Data: protocol.DatabaseConnectionNetworkPayload{
				Engine:   protocol.DatabaseEngineMysql,
				Host:     "fixture.invalid",
				Port:     3306,
				Database: "fixture",
				Username: "fixture",
				Tls:      protocol.DatabaseTlsRequire,
			},
		},
	}
	id, err := r.prepareDatabase(profile, password, true)
	if err != nil || id == (protocol.RequestID{}) {
		t.Fatalf("prepareDatabase failed: %v", err)
	}
	mod, act, isMod := codecmd.ActionOf(captured)
	var command protocol.CommandTestDatabasePayload
	if isMod && mod == "databases" && act == "test_database" {
		_ = json.Unmarshal(captured.Data.(*protocol.NativeModuleCall).Input, &command)
	}
	if !isMod || mod != "databases" || act != "test_database" || command.ExpectedRevision != math.MaxUint64 || command.Password == nil || command.Password.Expose() != password {
		t.Fatal("protected credential or exact revision did not reach the native test command")
	}
}

func TestDatabaseEditorValidationReturnsInvalidRequestFault(t *testing.T) {
	dupID := protocol.ProjectID{1}
	cases := []struct {
		name  string
		draft *editorDraft
	}{
		{
			name:  "empty projects sharing",
			draft: &editorDraft{engine: string(protocol.DatabaseEngineSqlite), sharingScope: "projects"},
		},
		{
			name:  "duplicate projects sharing",
			draft: &editorDraft{engine: string(protocol.DatabaseEngineSqlite), sharingScope: "projects", projects: []protocol.ProjectID{dupID, dupID}},
		},
		{
			name:  "unknown sharing scope",
			draft: &editorDraft{engine: string(protocol.DatabaseEngineSqlite), sharingScope: "other"},
		},
		{
			name:  "invalid port",
			draft: &editorDraft{engine: string(protocol.DatabaseEnginePostgres), method: "tcp", port: "70000", sharingScope: "private"},
		},
		{
			name:  "missing ssh choice",
			draft: &editorDraft{engine: string(protocol.DatabaseEnginePostgres), method: "ssh", port: "5432", sshID: "missing", sharingScope: "private"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.draft.buildProfile(nil)
			if err == nil {
				t.Fatal("expected validation error")
			}
			flt := requestFault(err)
			if flt.Code != protocol.ErrorCodeInvalidRequest {
				t.Fatalf("expected ErrorCodeInvalidRequest, got %q (%v)", flt.Code, flt)
			}
			if key := failureKey(&flt); key == "db_unknown" {
				t.Fatalf("validation error misclassified as %q", key)
			}
		})
	}
}

func TestDatabaseWorkspacePostSkipsCallbackAfterClose(t *testing.T) {
	var queued func(*ui.Context)
	w := newWorkspace(t.Context(), nil, view.Services{
		Post: func(fn func(*ui.Context)) bool {
			queued = fn
			return true
		},
	})
	called := false
	w.post(func(*ui.Context) {
		called = true
	})
	if queued == nil {
		t.Fatal("expected callback to be posted while workspace is open")
	}
	w.close()
	queued(nil)
	if called {
		t.Fatal("expected queued post callback to be skipped after workspace close")
	}
}
