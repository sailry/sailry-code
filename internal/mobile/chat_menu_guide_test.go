package mobile

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Hold the network call until teardown. The headless tester has no native
// window dispatcher, so each test delivers the receipt on its UI thread.
type guideClient struct {
	wire.Client
	calls chan wire.Object
}

func (c guideClient) Command(ctx context.Context, command wire.Object) (wire.Object, error) {
	c.calls <- command
	<-ctx.Done()
	return nil, ctx.Err()
}

func (c guideClient) Resolve(ctx context.Context, request string) (wire.Object, error) {
	return c.Command(ctx, wire.Object{"resolve": request})
}

func (c guideClient) expect(t *testing.T, want wire.Object) {
	t.Helper()
	select {
	case got := <-c.calls:
		if !reflect.DeepEqual(got, want) {
			t.Fatal("unexpected queue command or status lookup")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing queue command or status lookup")
	}
}

func tapQueuedGuide(t *testing.T, connected bool) (*app, *ui.Tester, guideClient) {
	t.Helper()
	a, v := threadTester(t, 1)
	client := guideClient{calls: make(chan wire.Object, 4)}
	a.demo, a.client, a.overview.Connected = nil, client, connected
	th := a.thread
	th.draft = "untouched"
	th.items = append(th.items, inbox.Message{ID: "queued", User: true, Turn: "later", Text: "More context", Queued: true, QueueItem: wire.Object{"revision": 7}})
	th.menu, th.queueTurn = "queue", "later"
	active := th.active()
	a.changed()
	v.Frame()
	tap(t, v, "Guide current task")
	if th.menu != "" || th.queueTurn != "" || th.confirmSend || th.sending != connected || th.active() != active || th.draft != "untouched" {
		t.Fatal("guide did not close the drawer immediately and preserve the running task and draft")
	}
	checkGuideNoDrawer(t, v)
	if connected {
		client.expect(t, wire.Object{"kind": "guide_queued_turn", "data": wire.Object{"turn": "later", "expected_revision": 7, "recipient": active}})
	}
	return a, v, client
}

func checkGuideNoDrawer(t *testing.T, v *ui.Tester) {
	t.Helper()
	for _, text := range []string{"Queued message", "Guide current task", "Action", "Saving"} {
		if v.HasText(text) {
			t.Fatalf("unexpected %q in chat", text)
		}
	}
}

func TestQueuedGuideBackgroundSuccess(t *testing.T) {
	a, v, _ := tapQueuedGuide(t, true)
	th := a.thread
	if !th.locked() || th.pending != nil || th.issue != "" {
		t.Fatal("in-flight guidance must block duplicate mutations without a prompt")
	}
	a.finishChatAction(th, "guide_queued_turn", nil, wire.Object{}, nil)
	a.changed()
	v.Frame()
	checkGuideNoDrawer(t, v)
	if th.locked() || th.pending != nil || th.issue != "" || th.menu != "" || a.alerts.toast != "" || th.draft != "untouched" {
		t.Fatal("successful guide should unlock silently")
	}
}

func TestQueuedGuideFailureInChat(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"offline", nil, "Waiting for connection"},
		{"failure", context.DeadlineExceeded, "Check the connection and chat status"},
		{"conflict", &wire.CommandError{Fault: protocol.Fault{Code: "conflict"}}, "Queue changed. Check the latest messages"},
		{"revision", &wire.CommandError{Fault: protocol.Fault{Code: "revision_conflict"}}, "Queue changed. Check the latest messages"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, v, _ := tapQueuedGuide(t, tc.err != nil)
			if tc.err != nil {
				a.finishChatAction(a.thread, "guide_queued_turn", nil, nil, tc.err)
				a.changed()
			}
			v.Frame()
			checkGuideNoDrawer(t, v)
			if !v.HasText(tc.want) || a.thread.locked() || a.thread.pending != nil {
				t.Fatal("missing recoverable queue failure", v.Texts())
			}
		})
	}
}

func TestQueuedGuideUnknownOnlyChecksOriginalRequest(t *testing.T) {
	a, v, client := tapQueuedGuide(t, true)
	th := a.thread
	unknown := &wire.CommandError{Fault: protocol.Fault{Code: "outcome_unknown"}, Request: "original"}
	a.finishChatAction(th, "guide_queued_turn", nil, nil, unknown)
	a.changed()
	v.Frame()
	if !v.HasText("Result pending. Check status first") || th.pending == nil || th.pending.done != nil {
		t.Fatal("unknown guide must provide status lookup without a stale drawer callback")
	}
	a.chatAction("guide_queued_turn", nil, nil)
	a.submit("")
	if th.sending {
		t.Fatal("unknown guide allowed another mutation")
	}
	tap(t, v, "Check status")
	client.expect(t, wire.Object{"resolve": "original"})
	checkGuideNoDrawer(t, v)
	unknown.Released = true
	a.finishChatAction(th, "", nil, nil, unknown)
	a.changed()
	v.Frame()
	if !v.HasText("Result unknown. Check on the computer") || th.pending == nil || th.pending.request != "" {
		t.Fatal("released request must require manual verification")
	}
	tap(t, v, "I’ve checked")
	if th.pending != nil || th.issue != "" || th.locked() || th.draft != "untouched" {
		t.Fatal("manual verification should only unlock the draft")
	}
}
