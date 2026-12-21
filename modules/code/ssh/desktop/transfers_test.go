package desktop

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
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
	cmd, err := dataCommand("run_ssh", map[string]any{
		"profile":           protocol.NewSshID(),
		"expected_revision": uint64(1),
		"command":           "true",
		"timeout_ms":        1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	id, err := drafts.create(cmd)
	if err != nil {
		t.Fatal(err)
	}
	var reqID protocol.RequestID
	if err := reqID.UnmarshalText([]byte(id)); err != nil {
		t.Fatal(err)
	}
	if drafts.canCancel(reqID) {
		t.Fatal("canCancel accepted an unstarted draft")
	}
	if err := drafts.cancelNative(t.Context(), id); err == nil {
		t.Fatal("cancelNative accepted an unstarted draft")
	}
	if _, flt, err := drafts.completeNative(t.Context(), id); err != nil || flt != nil {
		t.Fatalf("completeNative failed: err=%v fault=%v", err, flt)
	}
	if _, _, err := drafts.completeNative(t.Context(), id); err == nil {
		t.Fatal("the same SSH request draft was redispatched")
	}
	if dispatches != 1 {
		t.Fatalf("dispatches = %d, want 1", dispatches)
	}
	if !drafts.canCancel(reqID) {
		t.Fatal("canCancel rejected started workspace request")
	}
	if err := drafts.cancelNative(t.Context(), id); err != nil {
		t.Fatalf("cancelNative rejected started workspace request: %v", err)
	}
	if dispatches != 2 {
		t.Fatalf("dispatches after cancel = %d, want 2", dispatches)
	}
	foreignID := protocol.NewRequestID()
	if drafts.canCancel(foreignID) {
		t.Fatal("canCancel accepted an unrelated request")
	}
	if err := drafts.cancelNative(t.Context(), foreignID.String()); err == nil {
		t.Fatal("cancelNative accepted an unrelated request")
	}
}

func TestTransferClientAvailableWhenConnectedNil(t *testing.T) {
	store := newTransferStore()
	client := newTransferClient(t.Context(), store, view.Services{})
	if !client.available(protocol.SshProfile{}, true) {
		t.Fatal("transferClient.available returned false when services.Connected is nil")
	}
	offline := newTransferClient(t.Context(), store, view.Services{Connected: func() bool { return false }})
	if offline.available(protocol.SshProfile{}, true) {
		t.Fatal("transferClient.available returned true when services.Connected returns false")
	}
}

func TestSFTPBrowserAtomicRevisionAndClosed(t *testing.T) {
	b := newSFTPBrowser(protocol.SshProfile{ID: protocol.NewSshID(), Revision: 1})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				_ = b.isClosed()
				_ = b.currentRevision()
			}
		}()
	}
	for range 100 {
		b.advanceRevision()
	}
	b.close()
	wg.Wait()
	if !b.isClosed() || b.currentRevision() != 100 {
		t.Fatalf("closed=%v revision=%d, want true / 100", b.isClosed(), b.currentRevision())
	}
}

func TestSSHEditorPreservesAgentAuthOnFirstFrame(t *testing.T) {
	profile := protocol.SshProfile{
		ID:             protocol.NewSshID(),
		Revision:       2,
		Name:           "Agent host",
		Host:           "agent.example",
		Port:           22,
		Username:       "deploy",
		Authentication: sshAuthAgent,
	}
	ed := newConnectionEditor(&profile, "")
	p := newSSHPage(t.Context(), view.Services{}, newTransferStore(), newSSHSidebar())
	defer p.close()
	p.editor = ed
	cat := i18n.New(Locales)
	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		p.renderEditorDialog(c, ed)
	}, 800, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	defer tester.Close()
	tester.SetLocale("en")
	tester.Frame()
	if ed.authentication != sshAuthAgent {
		t.Fatalf("editor overwrote agent authentication on frame 1: got %q", ed.authentication)
	}
	if !tester.HasText(cat.In("en", "ssh_agent_short")) {
		t.Fatal("expected legacy agent profile editor to show agent auth option")
	}
	payload, err := ed.buildSavePayload()
	if err != nil {
		t.Fatalf("buildSavePayload rejected existing agent profile: %v", err)
	}
	if payload.Profile.Authentication != sshAuthAgent || payload.Credential != nil {
		t.Fatalf("unexpected save payload for agent profile: auth=%q cred=%v", payload.Profile.Authentication, payload.Credential)
	}
	if err := tester.Click(cat.In("en", "ssh_password")); err != nil {
		t.Fatalf("failed to click Password auth option: %v", err)
	}
	tester.Frame()
	if ed.authentication != sshAuthPassword {
		t.Fatalf("clicking Password on first click did not switch from agent auth: got %q", ed.authentication)
	}

	// New or non-agent profiles must keep the 3-option auth bar without Agent.
	newEd := newConnectionEditor(nil, "")
	p.editor = newEd
	newTester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		p.renderEditorDialog(c, newEd)
	}, 800, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	defer newTester.Close()
	newTester.SetLocale("en")
	newTester.Frame()
	if newTester.HasText(cat.In("en", "ssh_agent_short")) {
		t.Fatal("new profile editor should not include legacy agent auth option")
	}
}

func TestSSHTransferEnablesAfterChoosingWorktree(t *testing.T) {
	p := newSSHPage(t.Context(), view.Services{}, newTransferStore(), newSSHSidebar())
	defer p.close()
	project := protocol.ProjectID{1}
	p.connected = true
	p.worktrees = []protocol.Worktree{{ID: protocol.WorktreeID{1}, Project: &project, Path: "/worktree"}}
	p.transfer = &transferDialogState{}
	p.publish()
	cat := i18n.New(Locales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		p.renderTransferDialog(c, p.transfer)
	}, 900, 700)
	defer tt.Close()
	tt.SetLocale("en")
	frame := func() { tt.Frame(); tt.Advance(time.Second); tt.Frame() }
	frame()
	check := func(disabled bool) {
		t.Helper()
		for _, key := range []string{"ssh_upload", "ssh_download"} {
			if button, ok := tt.AccessByRole(ui.RoleButton, cat.In("en", key)); !ok || button.Disabled != disabled {
				t.Fatalf("%s: want disabled=%t: %+v", key, disabled, button)
			}
		}
	}
	check(true)
	for _, label := range []string{cat.In("en", "ssh_worktree"), "/worktree"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("%v: %v", err, tt.Texts())
		}
		frame()
	}
	check(false)
	if p.transfer.worktree != p.worktrees[0].ID {
		t.Fatal("choice did not reach transfer model")
	}
}

func TestSSHWorkspaceShowsRecoveryBarWithoutModal(t *testing.T) {
	p := newSSHPage(t.Context(), view.Services{}, newTransferStore(), newSSHSidebar())
	defer p.close()
	p.loaded = true
	p.pending = &pendingOp{
		task: &sshRequest{
			command: protocol.Command{Kind: "open_ssh_terminal"},
			unknown: true,
		},
	}
	p.publish()
	cat := i18n.New(Locales)
	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		p.render(c)
	}, 800, 600, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	defer tester.Close()
	tester.SetLocale("en")
	tester.Frame()
	if !tester.HasText(cat.In("en", "ssh_inspect")) {
		t.Fatal("expected workspace-level Check result button when pending outcome is unknown")
	}
	if !tester.HasText(cat.In("en", "ssh_stop")) {
		t.Fatal("expected workspace-level Stop button for cancellable unknown SSH operation")
	}
}
