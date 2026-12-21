package desktop

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/codecmd"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestDatabaseEntryRefreshPreservesStateWithoutSQLExecution(t *testing.T) {
	profile := protocol.DatabaseProfile{
		ID:         protocol.NewDatabaseID(),
		Revision:   4,
		Name:       "Saved fixture",
		ReadOnly:   true,
		Connection: protocol.DatabaseConnection{Kind: "sqlite", Data: protocol.DatabaseConnectionSqlitePayload{Path: "/tmp/fixture.sqlite"}},
	}

	var mu sync.Mutex
	var browsed []string
	posted := make(chan func(*ui.Context), 32)
	drain := func() {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case fn := <-posted:
				fn(nil)
			case <-time.After(30 * time.Millisecond):
				return
			case <-deadline:
				t.Fatal("timed out draining posted callbacks")
			}
		}
	}

	services := view.Services{
		Node: protocol.NodeID{1},
		Post: func(fn func(*ui.Context)) bool {
			posted <- fn
			return true
		},
		Prepare: func(cmd protocol.Command) protocol.Request {
			return protocol.NewRequest(protocol.NodeID{1}, cmd)
		},
		Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
			_, action, _ := codecmd.ActionOf(req.Command)
			switch action {
			case "list_databases":
				return protocol.Output{Kind: "database_profiles", Data: []protocol.DatabaseProfile{profile}}, nil
			case "list_ssh":
				return protocol.Output{Kind: "ssh_profiles", Data: []protocol.SshProfile{}}, nil
			case "read_project_catalog":
				return protocol.Output{Kind: "project_catalog", Data: protocol.ProjectsCatalog{}}, nil
			case "browse_database":
				var payload protocol.CommandBrowseDatabasePayload
				if call, ok := req.Command.Data.(*protocol.NativeModuleCall); ok && call != nil {
					_ = json.Unmarshal(call.Input, &payload)
				}
				key := "<root>"
				if payload.Database != nil {
					key = *payload.Database
				}
				mu.Lock()
				browsed = append(browsed, key)
				mu.Unlock()
				if payload.Database == nil {
					raw, _ := json.Marshal(protocol.DatabaseOutcome{
						Kind: "catalog", Data: protocol.DatabaseCatalog{Kind: "databases", Data: []string{"main"}},
					})
					return protocol.Output{Kind: "native_module_result", Data: &protocol.NativeModuleResult{Output: raw}}, nil
				}
				raw, _ := json.Marshal(protocol.DatabaseOutcome{
					Kind: "catalog", Data: protocol.DatabaseCatalog{Kind: "tables", Data: protocol.DatabaseCatalogTablesPayload{
						Database: *payload.Database,
						Tables:   []protocol.DatabaseTable{{Schema: "main", Name: "items"}},
					}},
				})
				return protocol.Output{Kind: "native_module_result", Data: &protocol.NativeModuleResult{Output: raw}}, nil
			default:
				t.Errorf("entry refresh must not execute SQL or replay request: %s", action)
				return protocol.Output{}, nil
			}
		},
		Settle: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
			t.Errorf("entry refresh must not settle a request: %s", req.Command.Kind)
			return protocol.Output{}, nil
		},
	}

	w := newWorkspace(t.Context(), func() bool { return true }, services)
	defer w.close()

	// Initial entry loads profiles/ssh/projects.
	w.applyChange(view.ChangeEvent{Cursor: "0/7:true", Entry: "0", Connected: true})
	drain()

	// Set up an opened connection with expanded catalog, results, drafts, and selection.
	cat := newDBCatalog(profile)
	cat.names = []string{"main"}
	cat.setExpanded("main", true)
	selected := tableKey("main", protocol.DatabaseTable{Schema: "main", Name: "items"})
	cat.current = selected

	retainedResult := &protocol.DatabaseResultSet{
		Columns: []string{"col"},
		Rows:    [][]protocol.DatabaseValue{{{Kind: "text", Data: "Retained result"}}},
	}
	retainedEditor := newEditorDraft(nil, "")
	retainedEditor.name = "Unsaved connection"

	w.opened = profile.ID
	w.catalog = cat
	w.result = retainedResult
	w.editor = retainedEditor
	w.sqlDraft = "SELECT 'keep unsent SQL draft'"
	w.logs = []*queryLogEntry{{id: "selected", sql: "SELECT 1"}}
	w.historyTable.selected.Set("selected")
	w.historyTable.selection.Replace("selected")
	w.page = 3

	// Re-entry refreshes root + expanded catalog without losing state or running SQL.
	w.applyChange(view.ChangeEvent{Cursor: "1/7:true", Entry: "1", Connected: true})
	drain()

	mu.Lock()
	gotBrowsed := slices.Clone(browsed)
	mu.Unlock()
	if !slices.Contains(gotBrowsed, "<root>") || !slices.Contains(gotBrowsed, "main") || len(gotBrowsed) != 2 {
		t.Fatalf("expected root + main catalog refresh, got %v", gotBrowsed)
	}
	if w.catalog != cat || cat.current != selected || !cat.isExpanded("main") {
		t.Fatalf("catalog state was lost: current=%+v expanded=%v", cat.current, cat.isExpanded("main"))
	}
	if w.result != retainedResult || w.editor != retainedEditor || w.sqlDraft != "SELECT 'keep unsent SQL draft'" {
		t.Fatalf("results or drafts were lost on reentry")
	}
	if w.historyTable.selected.Peek() != "selected" || !w.historyTable.selection.PeekHas("selected") || w.page != 3 {
		t.Fatalf("selection or page was lost: selected=%q page=%d", w.historyTable.selected.Peek(), w.page)
	}

	// Re-entry while an unknown pending request exists must NOT browse or clear pending.
	pending := &pendingOp{id: protocol.NewRequestID(), commandKind: "query_database", unknown: true}
	w.pending = pending
	w.applyChange(view.ChangeEvent{Cursor: "2/7:true", Entry: "2", Connected: true})
	drain()

	mu.Lock()
	afterPending := len(browsed)
	mu.Unlock()
	if afterPending != 2 || w.pending != pending {
		t.Fatalf("reentry with pending request altered catalog/pending: browsed=%d pending=%v", afterPending, w.pending)
	}
}
