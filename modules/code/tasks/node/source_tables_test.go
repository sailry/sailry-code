package tasksnode

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestTableSources(t *testing.T) {
	for _, tc := range []struct {
		kind                                                assistant.SourceKind
		table, base, read, write, first, last, receipt, bad string
	}{
		{assistant.SourceKindTencentDocs, "300$abc/tab", "https://docs.qq.com/openapi/smartbook/v2", "/files/300$abc/sheets/tab", "/files/300$abc/sheets/tab",
			`{"ret":0,"data":{"getRecords":{"hasMore":true,"next":100,"records":[{"recordID":"row1","values":{"Title":[{"type":"text","text":"Checkout"}],"Agent":"Luna","Result":%q}}]}}}`,
			`{"ret":0,"data":{"getRecords":{"hasMore":false,"records":[]}}}`,
			`{"ret":0,"data":{"updateRecords":{"records":[{"recordID":"row1"}]}}}`, `{"ret":10303}`},
		{assistant.SourceKindDingTable, "app/tab", "https://api.dingtalk.com/v1.0/notable", "/bases/app/sheets/tab/records/list", "/bases/app/sheets/tab/records",
			`{"hasMore":true,"nextToken":"p+1","records":[{"id":"row1","fields":{"Title":"Checkout","Agent":"Luna","Result":%q}}]}`,
			`{"hasMore":false,"records":[]}`, `{"value":[{"id":"row1"}]}`, `{"code":"Forbidden"}`},
		{assistant.SourceKindWeComTable, "doc/tab", "https://qyapi.weixin.qq.com/cgi-bin/wedoc/smartsheet", "/get_records", "/update_records",
			`{"errcode":0,"has_more":true,"next":100,"records":[{"record_id":"row1","values":{"Title":[{"type":"text","text":"Checkout"}],"Agent":"Luna","Result":%q}}]}`,
			`{"errcode":0,"has_more":false,"records":[]}`, `{"errcode":0,"records":[{"record_id":"row1"}]}`, `{"errcode":40014}`},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			store := assistant.NewStore(t.TempDir())
			draft := bitableDraft()
			draft.Kind, draft.Table = tc.kind, tc.table
			for _, target := range []string{"doc", "doc/..", "a/b/c", "https://example.org/table", "doc/tab?token=x"} {
				bad := draft
				bad.Table = target
				if _, err := store.SaveProjectSource(bad, 0); err == nil {
					t.Fatal("invalid table accepted", target)
				}
			}
			src, err := store.SaveProjectSource(draft, 0)
			if err != nil {
				t.Fatal(err)
			}
			host := &p3FakeHost{accounts: []native.ConnectorAccountSummary{{ID: src.Account, Kind: src.Kind.ConnectorKind(), BaseURL: tc.base, Enabled: true}}}
			host.nodeID = protocol.NodeID{1}
			host.projects = map[protocol.ProjectID]string{src.Project: "Store"}
			host.svc = &BoardService{host: host, store: store}
			response := func(body string) (native.HTTPResponse, error) {
				return native.HTTPResponse{StatusCode: 200, Body: []byte(body)}, nil
			}
			reads := 0
			host.httpFn = func(_ context.Context, id protocol.ConnectorAccountID, r native.HTTPRequest) (native.HTTPResponse, error) {
				if id != src.Account || r.Method != "POST" || r.URL != tc.base+tc.read {
					t.Fatalf("unexpected read %s %s", r.Method, r.URL)
				}
				body := string(r.Body)
				if tc.kind == assistant.SourceKindWeComTable && (!strings.Contains(body, `"docid":"doc"`) || !strings.Contains(body, `"sheet_id":"tab"`)) {
					t.Fatal(body)
				}
				if tc.kind == assistant.SourceKindTencentDocs && !strings.Contains(body, `"getRecords"`) {
					t.Fatal(body)
				}
				reads++
				if reads%2 == 1 {
					return response(fmt.Sprintf(tc.first, fmt.Sprint(reads)))
				}
				if tc.kind == assistant.SourceKindDingTable && !strings.Contains(body, `"nextToken":"p+1"`) || tc.kind != assistant.SourceKindDingTable && !strings.Contains(body, `"offset":100`) {
					t.Fatal(body)
				}
				return response(tc.last)
			}
			now := time.Now()
			poll := func() []assistant.TriageItem {
				res := pollProjectSources(t.Context(), host, host.svc, src.Project, now, src.ID)
				now = now.Add(time.Hour)
				if res.Polled != 1 || len(res.Errors) != 0 {
					t.Fatal(res.Errors)
				}
				return res.NewOrChanged
			}
			rows := poll()
			if len(rows) != 1 || rows[0].Title != "Checkout" || rows[0].Summary != "Agent: Luna" || rows[0].Ref.Key != "row1" || rows[0].Ref.Provider != src.Kind.Provider() || rows[0].Ref.URL != "" {
				t.Fatal(rows)
			}
			if len(poll()) != 0 || reads != 4 {
				t.Fatal("result field generated duplicate feedback")
			}
			other := src
			other.Table = "other/tab"
			if _, ok := engineeringIssueID(other, rows[0].Ref); ok {
				t.Fatal("cross-table write permitted")
			}
			p := sourceSyncBackPayload{Ref: rows[0].Ref, EventKind: "accepted", EventKey: "first", Title: "Checkout"}
			writes := 0
			host.httpFn = func(_ context.Context, _ protocol.ConnectorAccountID, r native.HTTPRequest) (native.HTTPResponse, error) {
				if r.URL != tc.base+tc.write || (tc.kind == assistant.SourceKindDingTable) != (r.Method == http.MethodPut) {
					t.Fatal(r.URL, r.Method)
				}
				id, text := tableWriteTarget(src, r)
				if id != "row1" || text != formatGitHubSyncComment(p) || strings.Contains(string(r.Body), `"Agent"`) {
					t.Fatal(string(r.Body))
				}
				writes++
				if writes == 2 {
					return native.HTTPResponse{}, context.DeadlineExceeded
				}
				return response(tc.receipt)
			}
			write := func() error {
				return writeEngineeringFeedback(t.Context(), host, store, src, tc.base, p, protocol.TaskFeedbackAccepted)
			}
			for range 2 {
				if err := write(); err != nil {
					t.Fatal(err)
				}
			}
			if writes != 1 {
				t.Fatal("duplicate write")
			}
			p.EventKey = "later"
			if write() == nil {
				t.Fatal("missed timeout")
			}
			checks := 0
			host.httpFn = func(_ context.Context, _ protocol.ConnectorAccountID, r native.HTTPRequest) (native.HTTPResponse, error) {
				checks++
				if tc.kind == assistant.SourceKindDingTable {
					if r.Method != "GET" || r.URL != tc.base+tc.write+"/row1" {
						t.Fatal("expected single record lookup")
					}
					return response(fmt.Sprintf(`{"id":"row1","fields":{"Result":%q}}`, formatGitHubSyncComment(p)))
				}
				if r.URL != tc.base+tc.read || !strings.Contains(string(r.Body), `["row1"]`) {
					t.Fatal("expected scoped read-back")
				}
				return response(fmt.Sprintf(tc.first, formatGitHubSyncComment(p)))
			}
			for range 2 {
				if err := write(); err != nil {
					t.Fatal(err)
				}
			}
			if checks != 1 {
				t.Fatal("write not reconciled")
			}
			payload, _ := json.Marshal(tableUpdate(src, tc.base, "row1", "test").body)
			req := native.HTTPRequest{Body: payload}
			for _, bad := range []string{tc.bad, `{}`, strings.ReplaceAll(tc.receipt, "row1", "row2")} {
				if tableReceipt(src, req, []byte(bad)) == "succeeded" {
					t.Fatal("invalid receipt accepted")
				}
			}
			host.httpFn = func(context.Context, protocol.ConnectorAccountID, native.HTTPRequest) (native.HTTPResponse, error) {
				return response(tc.bad)
			}
			if _, _, err := pollTable(t.Context(), host, src, tc.base, now); err == nil {
				t.Fatal("API error ignored")
			}
		})
	}
}
