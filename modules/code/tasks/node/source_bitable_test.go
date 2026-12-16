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

const bitableAPI = "https://open.feishu.cn/open-apis"
const bitableEndpoint = bitableAPI + "/bitable/v1/apps/app1/tables/tblA/records"

func bitableDraft() assistant.ProjectSource {
	return assistant.ProjectSource{Project: protocol.ProjectID{1}, Kind: assistant.SourceKindBitable, Account: protocol.ConnectorAccountID{2}, Enabled: true, Table: "https://acme.feishu.cn/base/app1?table=tblA&view=vew1", ResultField: "Result", TwoWay: assistant.SourceTwoWay{CommentOnDone: true}}
}

func TestBitableConfiguration(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	src, err := store.SaveProjectSource(bitableDraft(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if src.Table != "app1/tblA" || src.ResultField != "Result" || !src.TwoWay.CommentOnDone || src.Kind.ConnectorKind() != "bitable" {
		t.Fatalf("bad binding: %+v", src)
	}
	for _, table := range []string{"https://acme.feishu.cn/base/app1", "https://example.org/base/app1?table=tblA", "app1/tblA/extra", "app1/vew1"} {
		draft := bitableDraft()
		draft.Table = table
		if _, err := store.SaveProjectSource(draft, 0); err == nil {
			t.Fatalf("accepted invalid table %q", table)
		}
	}
	draft := bitableDraft()
	draft.ResultField = ""
	if _, err := store.SaveProjectSource(draft, 0); err == nil {
		t.Fatal("enabled write-back without a result column")
	}
	src.TwoWay = assistant.SourceTwoWay{}
	updated, err := store.SaveProjectSource(src, src.Revision)
	if err != nil || updated.ResultField != "" {
		t.Fatalf("read-only: %+v %v", updated, err)
	}
}

func TestBitablePollAndWriteback(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	src, err := store.SaveProjectSource(bitableDraft(), 0)
	if err != nil {
		t.Fatal(err)
	}
	host := &p3FakeHost{accounts: []native.ConnectorAccountSummary{{ID: src.Account, Kind: src.Kind.ConnectorKind(), Enabled: true, BaseURL: bitableAPI}}}
	host.nodeID = protocol.NodeID{3}
	host.projects = map[protocol.ProjectID]string{src.Project: "Atlas"}
	host.svc = &BoardService{host: host, store: store}
	result := "pending"
	reads := 0
	host.httpFn = func(_ context.Context, id protocol.ConnectorAccountID, r native.HTTPRequest) (native.HTTPResponse, error) {
		if id != src.Account || r.Method != http.MethodGet {
			t.Fatalf("unexpected request %+v", r)
		}
		reads++
		var body string
		switch r.URL {
		case bitableEndpoint + "?page_size=100":
			body = fmt.Sprintf(`{"code":0,"data":{"has_more":true,"page_token":"a+b","items":[{"record_id":"rec1","fields":{"Title":"Checkout","Details":"Coupon","Result":%q}},{"record_id":"rec2","fields":{"Result":"empty row"}}]}}`, result)
		case bitableEndpoint + "?page_size=100&page_token=a%2Bb":
			body = fmt.Sprintf(`{"code":0,"data":{"items":[{"record_id":"rec3","fields":{%q:[{"text":"Order "},{"text":"total"}],"Count":2,"Owners":[{"name":"Bob"},{"name":"Eve"}]}}]}}`, strings.Fields(tableTitleAliases)[0])
		default:
			t.Fatal(r.URL)
		}
		return native.HTTPResponse{StatusCode: 200, Body: []byte(body)}, nil
	}
	now := time.Now()
	poll := func() []assistant.TriageItem {
		res := pollProjectSources(t.Context(), host, host.svc, src.Project, now, src.ID)
		now = now.Add(time.Hour)
		if res.Polled != 1 || len(res.Errors) != 0 {
			t.Fatalf("poll failed: %+v", res)
		}
		return res.NewOrChanged
	}
	rows := poll()
	if len(rows) != 2 || reads != 2 {
		t.Fatalf("unexpected poll result: %+v", rows)
	}
	var ref protocol.ExternalRef
	for _, row := range rows {
		switch row.Title {
		case "Checkout":
			ref = row.Ref
			if row.Summary != "Details: Coupon" || row.Ref.Key != "rec1" {
				t.Fatal(row)
			}
		case "Order total":
			if row.Summary != "Count: 2\nOwners: Bob, Eve" {
				t.Fatal(row.Summary)
			}
		default:
			t.Fatal(row)
		}
	}
	result = "completed"
	if changed := poll(); len(changed) != 0 || reads != 4 {
		t.Fatalf("result column triggered a new task: %+v", changed)
	}
	other := src
	other.Table = "app1/tblB"
	if _, ok := engineeringIssueID(other, ref); ok {
		t.Fatal("record matched a different table")
	}
	writes := 0
	host.httpFn = func(_ context.Context, id protocol.ConnectorAccountID, r native.HTTPRequest) (native.HTTPResponse, error) {
		if id != src.Account || r.Method != http.MethodPut || r.URL != bitableEndpoint+"/rec1" {
			t.Fatalf("unexpected write: %+v", r)
		}
		var payload struct {
			Fields map[string]string `json:"fields"`
		}
		if json.Unmarshal(r.Body, &payload) != nil || len(payload.Fields) != 1 || !strings.Contains(payload.Fields["Result"], "Checkout") {
			t.Fatal(string(r.Body))
		}
		writes++
		if writes > 1 {
			return native.HTTPResponse{StatusCode: 200, Body: []byte(`{"code":1254030}`)}, nil
		}
		return native.HTTPResponse{StatusCode: 200, Body: []byte(`{"code":0}`)}, nil
	}
	p := sourceSyncBackPayload{Ref: ref, EventKey: "finish", EventKind: "accepted", Title: "Checkout"}
	write := func() error {
		return writeEngineeringFeedback(t.Context(), host, store, src, bitableAPI, p, protocol.TaskFeedbackAccepted)
	}
	for range 2 {
		if err := write(); err != nil {
			t.Fatal(err)
		}
	}
	if writes != 1 {
		t.Fatalf("writes: %d", writes)
	}
	p.EventKey = "second"
	if err := write(); err == nil || writes != 2 {
		t.Fatal("ignored API error")
	}
}

func TestBitablePageBoundAndErrors(t *testing.T) {
	src := bitableDraft()
	src.Table = "app1/tblA"
	host := &p3FakeHost{}
	pages := 0
	body := ""
	host.httpFn = func(_ context.Context, _ protocol.ConnectorAccountID, r native.HTTPRequest) (native.HTTPResponse, error) {
		pages++
		if pages <= 5 {
			body = fmt.Sprintf(`{"code":0,"data":{"has_more":true,"page_token":"p%d"}}`, pages)
		}
		if pages == 6 && !strings.HasSuffix(r.URL, "&page_token=p5") {
			t.Fatal(r.URL)
		}
		return native.HTTPResponse{StatusCode: 200, Body: []byte(body)}, nil
	}
	poll := func() error {
		var err error
		_, src.Cursor, err = pollBitable(t.Context(), host, src, bitableAPI, time.Now())
		return err
	}
	if err := poll(); err != nil || pages != 5 || src.Cursor.Page != "p5" {
		t.Fatalf("failed to bound pages: %+v %v", src.Cursor, err)
	}
	for _, response := range []string{`{"code":0,"data":{"has_more":true,"page_token":"p5"}}`, `{"code":0,"data":{"has_more":true}}`, `{"code":1254030,"data":{}}`, `{"data":{}}`, `bad JSON`} {
		body = response
		if err := poll(); err == nil || src.Cursor.Page != "" {
			t.Fatalf("invalid response %q was accepted", response)
		}
	}
}

func TestBitableWorkspaceAndSplitFeedback(t *testing.T) {
	for _, workspace := range []bool{false, true} {
		t.Run(fmt.Sprintf("workspace=%v", workspace), func(t *testing.T) {
			dir := t.TempDir()
			store := assistant.NewStore(dir)
			draft := bitableDraft()
			first, second := draft.Project, protocol.ProjectID{3}
			draft.AdditionalProjects = []protocol.ProjectID{second}
			if workspace {
				draft.Project = protocol.ProjectID{}
				draft.SubscriptionContact = "role:" + protocol.NewRoleID().String()
				draft.AdditionalProjects = nil
			}
			src, err := store.SaveProjectSource(draft, 0)
			if err != nil {
				t.Fatal(err)
			}
			host := &p3FakeHost{accounts: []native.ConnectorAccountSummary{{ID: src.Account, Kind: src.Kind.ConnectorKind(), Enabled: true, BaseURL: bitableAPI}}}
			host.nodeID = protocol.NodeID{3}
			host.projects = map[protocol.ProjectID]string{first: "Atlas", second: "Data"}
			host.svc = &BoardService{host: host, store: store, channels: assistant.NewFeedbackDispatcher()}
			host.svc.RegisterChannelAdapter(&sourceChannelAdapter{provider: src.Kind.Provider(), host: host, store: store})
			now := time.Now()
			row, ok := tableItem(src, "rec1", map[string]any{"Title": "Checkout"}).triage(src, now)
			if !ok {
				t.Fatal("invalid record")
			}
			rows, applied, err := store.ApplyProjectSourcePollResult(host.nodeID, src, src.Cursor, []assistant.TriageItem{row}, now.UnixMilli())
			if err != nil || !applied || len(rows) != 1 {
				t.Fatalf("poll: %+v %v", rows, err)
			}
			_, cards, err := store.PromoteToProjects(src.Project, rows[0].ID, host.nodeID, []protocol.ProjectID{first, second}, "self", "self", "", 0)
			if err != nil || len(cards) != 2 {
				t.Fatalf("split: %+v %v", cards, err)
			}
			done := func(card assistant.Item) assistant.Item {
				item, err := store.Move(card.ID, card.Revision, assistant.Done)
				if err != nil {
					t.Fatal(err)
				}
				return item
			}
			countPending := func(want int) {
				t.Helper()
				pending, err := store.PendingSourceWakes()
				if err != nil || len(pending) != want {
					t.Fatalf("pending: %+v %v", pending, err)
				}
			}
			host.svc.emitFeedback(t.Context(), done(cards[0]), protocol.TaskFeedbackAccepted, "Accepted", "", false)
			countPending(0)
			if len(host.publishedWakes) != 0 {
				t.Fatal("published before the other project finished")
			}
			last := done(cards[1])
			countPending(1)
			if workspace {
				store = assistant.NewStore(dir)
				host.svc = &BoardService{host: host, store: store}
				if err := host.svc.restoreSourceWakes(t.Context()); err != nil {
					t.Fatal(err)
				}
			} else {
				host.svc.emitFeedback(t.Context(), last, protocol.TaskFeedbackAccepted, "Accepted", "", false)
			}
			countPending(0)
			if err := host.svc.restoreSourceWakes(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(host.publishedWakes) != 1 {
				t.Fatalf("expected one wake: %+v", host.publishedWakes)
			}
			host.httpFn = func(_ context.Context, id protocol.ConnectorAccountID, r native.HTTPRequest) (native.HTTPResponse, error) {
				if id != src.Account || r.Method != http.MethodPut || r.URL != bitableEndpoint+"/rec1" {
					t.Fatalf("unexpected write: %+v", r)
				}
				return native.HTTPResponse{StatusCode: 200, Body: []byte(`{"code":0}`)}, nil
			}
			wake := native.WakeEvent{ID: testEventID(), Topic: wakeTopicSourceSyncBack, Payload: host.publishedWakes[0].Payload}
			var bad sourceSyncBackPayload
			if err := json.Unmarshal(wake.Payload, &bad); err != nil {
				t.Fatal(err)
			}
			bad.Project = first.String()
			raw, _ := json.Marshal(bad)
			if err := handleSourceSyncBack(t.Context(), host, native.WakeEvent{Payload: raw}); err != nil || len(host.requests) != 0 {
				t.Fatalf("task did not belong to this project: %v", err)
			}
			for range 2 {
				if err := handleSourceSyncBack(t.Context(), host, wake); err != nil {
					t.Fatal(err)
				}
			}
			if len(host.requests) != 1 {
				t.Fatalf("expected one write, got %d", len(host.requests))
			}
		})
	}
}

func TestBitableConfirmsAmbiguousWrite(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	src, err := store.SaveProjectSource(bitableDraft(), 0)
	if err != nil {
		t.Fatal(err)
	}
	p := sourceSyncBackPayload{Ref: protocol.ExternalRef{Provider: "bitable", Kind: "issue", ID: engineeringRefPrefix(src) + "rec1"}, EventKey: "accept", EventKind: "accepted", Title: "Order"}
	host := &p3FakeHost{}
	host.httpFn = func(_ context.Context, _ protocol.ConnectorAccountID, r native.HTTPRequest) (native.HTTPResponse, error) {
		if r.URL != bitableEndpoint+"/rec1" {
			t.Fatal(r.URL)
		}
		if len(host.requests) == 1 && r.Method == http.MethodPut {
			return native.HTTPResponse{}, context.DeadlineExceeded
		}
		if r.Method != http.MethodGet {
			t.Fatal("retried a write without checking the existing value")
		}
		body := fmt.Sprintf(`{"code":0,"data":{"record":{"record_id":"rec1","fields":{"Result":%q}}}}`, formatGitHubSyncComment(p))
		return native.HTTPResponse{StatusCode: 200, Body: []byte(body)}, nil
	}
	write := func() error {
		return writeEngineeringFeedback(t.Context(), host, store, src, bitableAPI, p, protocol.TaskFeedbackAccepted)
	}
	if err := write(); err == nil {
		t.Fatal("timeout was ignored")
	}
	for range 2 {
		if err := write(); err != nil {
			t.Fatal(err)
		}
	}
	saved, ok, err := store.ReadSourceByID(src.ID)
	if err != nil || !ok || len(saved.UnconfirmedWrites) != 0 || len(host.requests) != 2 {
		t.Fatalf("unexpected receipts: %+v %v", saved.UnconfirmedWrites, err)
	}
}
