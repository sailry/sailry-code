package desktop

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestTaskDetailRelease(t *testing.T) {
	b := newBoardView()
	b.fetchedAt, b.pollInterval = time.Now(), time.Hour
	r := newTaskLinkRouter(b)
	var tab view.PanelTabSpec
	var posts []func(*ui.Context)
	var reads []context.Context
	b.attachSlotContext(view.Services{
		OpenPanelTab: func(spec view.PanelTabSpec) bool { tab = spec; return true },
		Async:        func(f func()) bool { f(); return true },
		Post:         func(f func(*ui.Context)) bool { posts = append(posts, f); return true },
		Prepare:      func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(protocol.NodeID{1}, cmd) },
		PrepareOn: func(n protocol.NodeID, cmd protocol.Command) (protocol.Request, error) {
			return protocol.NewRequest(n, cmd), nil
		},
		Execute: func(ctx context.Context, _ protocol.Request) (protocol.Output, error) {
			reads = append(reads, ctx)
			return protocol.Output{Data: protocol.NativeModuleResult{Output: json.RawMessage(`{"records":[{"text":"history"}]}`)}}, nil
		},
		ExecuteOn: func(ctx context.Context, _ protocol.NodeID, _ protocol.Request) (protocol.Output, error) {
			reads = append(reads, ctx)
			return protocol.Output{Data: protocol.ArtifactPage{Items: []protocol.ArtifactSummary{{Title: "report"}}}}, nil
		},
	}, nil)
	flush := func() {
		for _, f := range posts {
			f(nil)
		}
		posts = nil
	}
	for i := range 200 {
		item := service.Item{ID: uint64(i + 1), Assignment: protocol.SessionID{byte(i + 1)}}
		r.openTask(item.ID)
		b.taskRecords(item.ID)
		b.taskArtifacts(item)
		if i%2 == 0 {
			flush()
		}
		tab.OnClose()
		flush()
	}
	if len(reads) != 400 || len(b.records) != 0 || len(b.artifacts) != 0 || len(r.tabs) != 0 {
		t.Fatalf("after 200 closes: reads=%d records=%d artifacts=%d tabs=%d", len(reads), len(b.records), len(b.artifacts), len(r.tabs))
	}
	for _, ctx := range reads {
		if ctx.Err() == nil {
			t.Fatal("closed task still has a live read context")
		}
	}
}

func TestTaskDetailCancelsPendingReads(t *testing.T) {
	b := newBoardView()
	started := make(chan struct{}, 2)
	stopped := make(chan struct{}, 2)
	timeout := time.After(5 * time.Second)
	execute := func(ctx context.Context, _ protocol.Request) (protocol.Output, error) {
		started <- struct{}{}
		select {
		case <-ctx.Done():
		case <-t.Context().Done():
		}
		return protocol.Output{}, ctx.Err()
	}
	b.attachSlotContext(view.Services{
		Async: func(f func()) bool {
			go func() { f(); stopped <- struct{}{} }()
			return true
		},
		Post:    func(func(*ui.Context)) bool { t.Error("canceled read posted to UI"); return false },
		Prepare: func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(protocol.NodeID{1}, cmd) },
		PrepareOn: func(n protocol.NodeID, cmd protocol.Command) (protocol.Request, error) {
			return protocol.NewRequest(n, cmd), nil
		},
		Execute: execute,
		ExecuteOn: func(ctx context.Context, _ protocol.NodeID, req protocol.Request) (protocol.Output, error) {
			return execute(ctx, req)
		},
	}, nil)
	wait := func(ch chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-timeout:
			t.Fatal("timed out waiting for detail read")
		}
	}
	item := service.Item{ID: 1, Assignment: protocol.SessionID{1}}
	b.taskRecords(item.ID)
	b.taskArtifacts(item)
	wait(started)
	wait(started)
	item.ID = 2
	b.taskArtifacts(item)
	b.releaseTaskDetail(1)
	wait(stopped)
	if len(b.artifacts) != 1 {
		t.Fatal("closing one task discarded a shared session")
	}
	item.Assignment = protocol.SessionID{2}
	b.taskArtifacts(item)
	wait(stopped)
	wait(started)
	b.releaseTaskDetail(2)
	wait(stopped)
	if len(b.artifacts) != 0 || len(b.artifactSessions) != 0 || len(b.records) != 0 {
		t.Fatal("closed tasks retained pending reads")
	}
}
