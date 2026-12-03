package desktop

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestLateTransferCompletionRetainsRetry(t *testing.T) {
	store := newTransferStore()
	var worker func()
	access := sshTransferAccess{host: transferHost{context: t.Context(), async: func(run func()) bool {
		worker = run
		return true
	}}}
	missing := filepath.Join(t.TempDir(), "missing")
	start := func() (protocol.RequestID, func()) {
		id := store.insert(access, true, missing, false, "/remote")
		if err := store.action(id.String(), "start", func(protocol.SshProfile, bool) bool { return true }); err != nil {
			t.Fatal(err)
		}
		return id, worker
	}
	slow, finish := start()
	oldest, finishFirst := start()
	finishFirst()
	for range maxFinishedSSHTransfers - 1 {
		_, run := start()
		run()
	}
	finish()
	if len(store.jobs) != maxFinishedSSHTransfers || store.jobs[oldest] != nil {
		t.Fatal("the oldest completion was not evicted")
	}
	job := store.jobs[slow]
	if job == nil || job.snapshot(slow)["can_start"] != true {
		t.Fatal("the latest failure disappeared before it could be retried")
	}
}

func TestCancelledDownloadSettlesAsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	access := sshTransferAccess{host: transferHost{
		context: ctx,
		prepare: func(command protocol.Command) protocol.Request {
			return protocol.NewRequest(protocol.NodeID{1}, command)
		},
		destination: func(string) (view.Destination, error) {
			cancel()
			return view.Destination{Close: func() {}}, nil
		},
		execute: func(ctx context.Context, _ protocol.Request) (protocol.Output, error) {
			return protocol.Output{}, ctx.Err()
		},
	}}
	status := access.download(ctx, "/remote/file.txt", filepath.Join(t.TempDir(), "file.txt"), false, func(sshTransferStatus) {})
	if status.fault == nil || status.fault.Code != protocol.ErrorCodeCancelled {
		t.Fatalf("cancelled download fault = %+v, want cancelled", status.fault)
	}
	job := &transferJob{status: status}
	if got := job.snapshot(protocol.NewRequestID())["stage"]; got != "cancelled" {
		t.Fatalf("cancelled download stage = %v, want cancelled", got)
	}
}

func TestSSHRequestDraftsPreventRedispatchAndForeignCancellation(t *testing.T) {
	node := protocol.NodeID{1}
	var dispatches int
	drafts := &requestDrafts{
		requests: map[string]requestDraft{},
		services: view.Services{
			Prepare: func(command protocol.Command) protocol.Request {
				return protocol.NewRequest(node, command)
			},
			Settle: func(_ context.Context, _ protocol.Request) (protocol.Output, error) {
				dispatches++
				return protocol.Output{Kind: "ssh_outcome", Data: protocol.SshOutcome{Kind: "connected"}}, nil
			},
		},
	}
	host := requestHost{drafts: drafts}
	runArgs := []json.RawMessage{json.RawMessage(`{"kind":"run_ssh","data":{"profile":"` + protocol.NewSshID().String() + `","expected_revision":"1","command":"true","timeout_ms":1000}}`)}
	prepared, err := host.prepareRequest(t.Context(), runArgs)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if err := json.Unmarshal(prepared, &id); err != nil {
		t.Fatal(err)
	}
	unstartedCancel := []json.RawMessage{json.RawMessage(`{"kind":"cancel_ssh","data":{"request":"` + id + `"}}`)}
	if _, err := host.prepareRequest(t.Context(), unstartedCancel); err == nil {
		t.Fatal("cancel_ssh prepared for an unstarted draft")
	}
	if _, err := drafts.complete(t.Context(), []json.RawMessage{prepared}); err != nil {
		t.Fatal(err)
	}
	if _, err := drafts.complete(t.Context(), []json.RawMessage{prepared}); err == nil {
		t.Fatal("the same SSH request draft was redispatched")
	}
	if dispatches != 1 {
		t.Fatalf("dispatches = %d, want 1", dispatches)
	}
	if _, err := host.prepareRequest(t.Context(), unstartedCancel); err != nil {
		t.Fatalf("cancel_ssh rejected started workspace request: %v", err)
	}
	foreignCancel := []json.RawMessage{json.RawMessage(`{"kind":"cancel_ssh","data":{"request":"` + protocol.NewRequestID().String() + `"}}`)}
	if _, err := host.prepareRequest(t.Context(), foreignCancel); err == nil {
		t.Fatal("cancel_ssh prepared for an unrelated request")
	}
}
