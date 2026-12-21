package desktop

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/features"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestSSHInventoryCannotCancelOpeningAnotherProfile(t *testing.T) {
	for _, active := range []bool{false, true} {
		name := "landing"
		if active {
			name = "active terminal"
		}
		t.Run(name, func(t *testing.T) {
			var jobs []func()
			services := view.Services{
				Async: func(fn func()) bool { jobs = append(jobs, fn); return true },
				Post:  func(fn func(*ui.Context)) bool { fn(nil); return true },
				Prepare: func(cmd protocol.Command) protocol.Request {
					return protocol.Request{ID: protocol.NewRequestID(), Command: cmd}
				},
				Execute: func(context.Context, protocol.Request) (protocol.Output, error) {
					return protocol.Output{Kind: "terminals", Data: []protocol.TerminalInfo{}}, nil
				},
			}
			if features.Terminal {
				services.MountTerminal = func(protocol.TerminalID, func(view.TerminalInfo) bool) view.Terminal { return view.Terminal{} }
			}
			p := newSSHPage(t.Context(), services, nil, newSSHSidebar())
			defer p.close()
			first, second := protocol.SshID{1}, protocol.SshID{2}
			p.profiles = []protocol.SshProfile{{ID: first}, {ID: second}}
			p.selected = first
			inventory := map[protocol.TerminalID]protocol.TerminalInfo{}
			if active {
				p.activeTerminal = protocol.TerminalID{1}
				inventory[p.activeTerminal] = protocol.TerminalInfo{ID: p.activeTerminal, Ssh: &first, Status: protocol.TerminalStatus{Kind: "running"}}
			}
			// An earlier inventory lands between the double-click and the
			// asynchronous search for an existing terminal on the new profile.
			p.openProfile(nil, second)
			p.applyInventory(nil, nil, -1, p.profiles, first, inventory, nil, nil)
			kind := "check_ssh"
			if features.Terminal {
				jobs[0]()
				kind = "open_ssh_terminal"
			}
			if p.pending == nil || p.pending.target == nil || p.pending.target.id != second || p.pending.task.commandKind() != kind {
				t.Fatalf("inventory dropped or redirected the open request: selected %v, pending %v", p.selected, p.pending)
			}
		})
	}
}

func TestSSHCloseCannotCancelNewerOpen(t *testing.T) {
	if !features.Terminal {
		t.Skip("requires terminal support")
	}
	var jobs []func()
	services := view.Services{
		Async: func(fn func()) bool { jobs = append(jobs, fn); return true },
		Post:  func(fn func(*ui.Context)) bool { fn(nil); return true },
		Prepare: func(cmd protocol.Command) protocol.Request {
			return protocol.Request{ID: protocol.NewRequestID(), Command: cmd}
		},
		Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
			if req.Command.Kind == "close_ssh_terminal" {
				return protocol.Output{Kind: "ok"}, nil
			}
			return protocol.Output{Kind: "terminals", Data: []protocol.TerminalInfo{}}, nil
		},
		MountTerminal: func(protocol.TerminalID, func(view.TerminalInfo) bool) view.Terminal { return view.Terminal{} },
	}
	p := newSSHPage(t.Context(), services, nil, newSSHSidebar())
	defer p.close()
	a, b, c := protocol.SshID{1}, protocol.SshID{2}, protocol.SshID{3}
	p.profiles = []protocol.SshProfile{{ID: a}, {ID: b}, {ID: c}}
	p.terminals = []protocol.TerminalInfo{{ID: protocol.TerminalID{1}, Ssh: &a}, {ID: protocol.TerminalID{3}, Ssh: &c}}
	p.activeTerminal, p.selected, p.loaded = p.terminals[0].ID, a, true
	p.closeTerminal(nil, p.activeTerminal)
	closeA := jobs[len(jobs)-1]
	p.openProfile(nil, b)
	lookupB := jobs[len(jobs)-1]
	closeA()
	lookupB()
	if p.selected != b || p.pending == nil || p.pending.target == nil || p.pending.target.id != b {
		t.Fatalf("close displaced newer open: selected=%v pending=%v", p.selected, p.pending)
	}
}

func TestSSHCloseLastTerminalFailureCannotOverrideNewerOpen(t *testing.T) {
	if !features.Terminal {
		t.Skip("requires terminal support")
	}
	var window *ui.Context
	tester := ui.NewTester(func() {
		window = ui.Current()
		i18n.Bind(window, i18n.New(Locales))
		theme.Apply(window, "", theme.Light)
	}, 800, 600)
	defer tester.Close()
	tester.Frame()
	var jobs []func()
	services := view.Services{
		Async: func(fn func()) bool { jobs = append(jobs, fn); return true },
		Post:  func(fn func(*ui.Context)) bool { fn(window); return true },
		Prepare: func(cmd protocol.Command) protocol.Request {
			return protocol.Request{ID: protocol.NewRequestID(), Command: cmd}
		},
		Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
			if req.Command.Kind == "close_ssh_terminal" {
				return protocol.Output{}, protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "unavailable"}
			}
			return protocol.Output{Kind: "terminals", Data: []protocol.TerminalInfo{}}, nil
		},
		MountTerminal: func(protocol.TerminalID, func(view.TerminalInfo) bool) view.Terminal { return view.Terminal{} },
	}
	p := newSSHPage(t.Context(), services, nil, newSSHSidebar())
	defer p.close()
	a, b := protocol.SshID{1}, protocol.SshID{2}
	termA := protocol.TerminalID{1}
	p.profiles = []protocol.SshProfile{{ID: a}, {ID: b}}
	p.terminals = []protocol.TerminalInfo{{ID: termA, Ssh: &a}}
	p.activeTerminal, p.selected, p.loaded = termA, a, true
	p.closeTerminal(window, termA)
	closeA := jobs[len(jobs)-1]
	p.openProfile(window, b)
	closeA()
	if p.activeTerminal != (protocol.TerminalID{}) || p.selected != b {
		t.Fatalf("old close rollback overrode newer open: active=%v selected=%v", p.activeTerminal, p.selected)
	}
}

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

func TestSSHCloseFailurePreservesLaterActions(t *testing.T) {
	for _, action := range []string{"unchanged", "switch", "close another", "partial inventory", "rejected"} {
		t.Run(action, func(t *testing.T) {
			var jobs []func()
			var window *ui.Context
			tester := ui.NewTester(func() {
				window = ui.Current()
				i18n.Bind(window, i18n.New(Locales))
				theme.Apply(window, "", theme.Light)
			}, 800, 600)
			defer tester.Close()
			tester.Frame()
			fail := false
			p := newSSHPage(t.Context(), view.Services{
				Async: func(fn func()) bool {
					if action == "rejected" {
						return false
					}
					jobs = append(jobs, fn)
					return true
				},
				Post: func(fn func(*ui.Context)) bool { fn(window); return true },
				Prepare: func(cmd protocol.Command) protocol.Request {
					return protocol.Request{ID: protocol.NewRequestID(), Command: cmd}
				},
				Execute: func(context.Context, protocol.Request) (protocol.Output, error) {
					if fail {
						return protocol.Output{}, protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "unavailable"}
					}
					return protocol.Output{Kind: "ok"}, nil
				},
			}, nil, newSSHSidebar())
			defer p.close()
			a, b, c := protocol.TerminalID{1}, protocol.TerminalID{2}, protocol.TerminalID{3}
			p.terminals = []protocol.TerminalInfo{{ID: a}, {ID: b}, {ID: c}}
			p.selectTerminal(a, true)
			p.closeTerminal(window, a)
			want, count := a, 3
			switch action {
			case "switch":
				p.selectTerminal(c, true)
				want = c
			case "close another":
				p.closeTerminal(window, b)
				jobs[1]()
				want, count = c, 2
			case "partial inventory":
				p.services.MountTerminal = func(protocol.TerminalID, func(view.TerminalInfo) bool) view.Terminal { return view.Terminal{} }
				inventory := map[protocol.TerminalID]protocol.TerminalInfo{b: {ID: b}, c: {ID: c}}
				p.applyInventory(window, p.terminals, 0, nil, protocol.SshID{}, inventory, nil, nil)
			}
			if action != "rejected" {
				fail = true
				jobs[0]()
			}
			if p.activeTerminal != want || len(p.terminals) != count || p.terminals[0].ID != a || p.terminals[count-1].ID != c ||
				(count == 3 && p.terminals[1].ID != b) || len(p.closingTerminals) != 0 || len(p.drafts.requests) != 0 {
				t.Fatalf("close rollback: active %v, tabs %+v, pending %v", p.activeTerminal, p.terminals, p.closingTerminals)
			}
		})
	}
}

func TestSSHRejectedRefreshCanRetry(t *testing.T) {
	accept := false
	p := newSSHPage(t.Context(), view.Services{Async: func(func()) bool { return accept }}, nil, newSSHSidebar())
	defer p.close()
	p.refresh(nil)
	if p.refreshing {
		t.Fatal("rejected inventory still in progress")
	}
	accept = true
	p.refresh(nil)
	if !p.refreshing || p.refreshAgain {
		t.Fatal("new inventory request did not start")
	}
}

func TestSFTPRejectedReadCanRetry(t *testing.T) {
	var retry func()
	attempts := 0
	p := newSSHPage(t.Context(), view.Services{
		Async: func(fn func()) bool {
			attempts++
			if attempts == 1 {
				return false
			}
			retry = fn
			return true
		},
		Post: func(fn func(*ui.Context)) bool { fn(nil); return true },
		Prepare: func(cmd protocol.Command) protocol.Request {
			return protocol.Request{ID: protocol.NewRequestID(), Command: cmd}
		},
		Execute: func(context.Context, protocol.Request) (protocol.Output, error) {
			dir := protocol.SshDirectory{Path: "/next"}
			return protocol.Output{Kind: "ssh_outcome", Data: protocol.SshOutcome{Kind: "directory", Data: dir}}, nil
		},
	}, nil, newSSHSidebar())
	defer p.close()
	b := newSFTPBrowser(protocol.SshProfile{ID: protocol.SshID{1}})
	p.profiles = []protocol.SshProfile{b.profile}
	p.fileProfile, p.browsers[b.profile.ID] = b.profile.ID, b
	b.path = "/previous"
	bindings := p.bindings()
	p.loadBrowser(b, "/next", false)
	if files := bindings.files.Get(); files.busy || files.err != "ssh_files_failed" || files.path != "/previous" {
		t.Fatalf("rejected read: pending %v, error %q, path %q", b.pending, b.errorKey, b.path)
	}
	p.loadBrowser(b, "/next", false)
	if !b.pending || b.errorKey != "" || attempts != 2 || retry == nil {
		t.Fatal("could not retry the directory read")
	}
	retry()
	if files := bindings.files.Get(); files.busy || files.path != "/next" || files.err != "" {
		t.Fatal("retried directory did not load")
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
