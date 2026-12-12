package desktop

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestSSHCheckSettlesCompletedOutcomeUnknownFault(t *testing.T) {
	reqID := protocol.NewRequestID()
	services := view.Services{
		Prepare: func(cmd protocol.Command) protocol.Request {
			return protocol.Request{ID: reqID, Command: cmd}
		},
		Outcome: func(context.Context, protocol.Request) (protocol.RequestOutcome, error) {
			return protocol.RequestOutcome{
				Kind: "completed",
				Data: map[string]any{
					"Err": protocol.Fault{
						Code:    protocol.ErrorCodeOutcomeUnknown,
						Message: "SSH terminal request was interrupted",
					},
				},
			}, nil
		},
	}
	drafts := newRequestDrafts(services)
	req, err := newSSHRequest(drafts, protocol.Command{Kind: "open_ssh_terminal"})
	if err != nil {
		t.Fatal(err)
	}
	drafts.mu.Lock()
	d := drafts.requests[req.id]
	d.started = true
	drafts.requests[req.id] = d
	drafts.mu.Unlock()
	req.unknown = true

	req.check(t.Context(), func() {})
	if req.isUnknown() {
		t.Fatal("completed OutcomeUnknown fault from Node ledger must settle instead of looping as unknown")
	}
	if !req.isDone() || req.resultError() == nil || req.resultError().Message != "SSH terminal request was interrupted" {
		t.Fatalf("expected settled fault, got done=%v err=%+v", req.isDone(), req.resultError())
	}
}

func TestSSHCloseTerminalWorksWhilePendingUnknown(t *testing.T) {
	var closed atomic.Int32
	var work sync.WaitGroup
	services := view.Services{
		Async: func(fn func()) bool { work.Go(fn); return true },
		Post: func(fn func(*ui.Context)) bool {
			fn(nil)
			return true
		},
		Prepare: func(cmd protocol.Command) protocol.Request {
			return protocol.Request{ID: protocol.NewRequestID(), Command: cmd}
		},
		Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
			if req.Command.Kind == "close_ssh_terminal" {
				closed.Add(1)
			}
			return protocol.Output{Kind: "ok"}, nil
		},
	}
	// Track the close and its inventory refresh, without a long-lived transfer watcher.
	p := newSSHPage(t.Context(), services, nil, newSSHSidebar())
	defer p.close()
	termID := protocol.TerminalID(protocol.NewRequestID())
	p.terminals = []protocol.TerminalInfo{{ID: termID, Status: protocol.TerminalStatus{Kind: "running"}}}
	p.activeTerminal = termID
	p.pending = &pendingOp{
		task: &sshRequest{
			drafts:  p.drafts,
			command: protocol.Command{Kind: "open_ssh_terminal"},
			unknown: true,
		},
	}
	if !p.locked() {
		t.Fatal("expected page to be locked while pending is unknown")
	}
	p.closeTerminal(nil, termID)
	work.Wait()
	if len(p.terminals) != 0 {
		t.Fatalf("closeTerminal failed to remove terminal while pending unknown: %+v", p.terminals)
	}
	if closed.Load() != 1 {
		t.Fatalf("expected close_ssh_terminal to execute, got %d calls", closed.Load())
	}
}

func TestSSHCancelPendingDismissesStuckUnknown(t *testing.T) {
	settled := make(chan struct{}, 1)
	var p *sshPage
	services := view.Services{
		Async: func(fn func()) bool { go fn(); return true },
		Post: func(fn func(*ui.Context)) bool {
			fn(nil)
			if p != nil && p.pending == nil {
				select {
				case settled <- struct{}{}:
				default:
				}
			}
			return true
		},
		Prepare: func(cmd protocol.Command) protocol.Request {
			return protocol.Request{ID: protocol.NewRequestID(), Command: cmd}
		},
		Execute: func(context.Context, protocol.Request) (protocol.Output, error) {
			return protocol.Output{Kind: "ok"}, nil
		},
		Outcome: func(context.Context, protocol.Request) (protocol.RequestOutcome, error) {
			return protocol.RequestOutcome{Kind: "in_flight"}, nil
		},
	}
	p = newSSHPage(t.Context(), services, newTransferStore(), newSSHSidebar())
	defer p.close()
	req, err := newSSHRequest(p.drafts, protocol.Command{Kind: "open_ssh_terminal"})
	if err != nil {
		t.Fatal(err)
	}
	req.unknown = true
	p.pending = &pendingOp{task: req}

	p.cancelPending()
	<-settled
	if p.pending != nil || p.locked() {
		t.Fatalf("cancelPending did not dismiss stuck unknown op: pending=%+v", p.pending)
	}
}
