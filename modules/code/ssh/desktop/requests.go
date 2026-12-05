package desktop

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"github.com/sailry/sailry-code/internal/codecmd"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type requestDraft struct {
	request protocol.Request
	started bool
}

// requestDrafts tracks prepared SSH requests. Each keeps its exact durable
// identity until forgotten, so checking an uncertain outcome never dispatches
// the command again and cancellation only targets requests owned by this view.
type requestDrafts struct {
	services view.Services
	mu       sync.Mutex
	requests map[string]requestDraft
}

func newRequestDrafts(services view.Services) *requestDrafts {
	return &requestDrafts{services: services, requests: map[string]requestDraft{}}
}

func (d *requestDrafts) create(command protocol.Command) (string, error) {
	request := d.services.Prepare(command)
	if request.ID == (protocol.RequestID{}) {
		return "", sshTransferKey("SSH workspace is closed")
	}
	id := request.ID.String()
	d.mu.Lock()
	d.requests[id] = requestDraft{request: request}
	d.mu.Unlock()
	return id, nil
}

func (d *requestDrafts) canCancel(id protocol.RequestID) bool {
	d.mu.Lock()
	draft, ok := d.requests[id.String()]
	d.mu.Unlock()
	if !ok || !draft.started {
		return false
	}
	_, action, _ := codecmd.ActionOf(draft.request.Command)
	switch action {
	case "run_ssh", "check_ssh", "open_ssh_terminal", "transfer_ssh":
		return true
	default:
		return false
	}
}

func (d *requestDrafts) completeNative(ctx context.Context, id string) (protocol.Output, *protocol.Fault, error) {
	d.mu.Lock()
	draft, ok := d.requests[id]
	if !ok || draft.started {
		d.mu.Unlock()
		return protocol.Output{}, nil, invalid("SSH request draft is not dispatchable")
	}
	draft.started = true
	d.requests[id] = draft
	d.mu.Unlock()
	settle := d.services.Settle
	if settle == nil {
		settle = d.services.Execute
	}
	output, err := settle(ctx, draft.request)
	if err != nil {
		return protocol.Output{}, sshTransferFault(err), nil
	}
	return output, nil, nil
}

func (d *requestDrafts) outcomeNative(ctx context.Context, id string) (protocol.RequestOutcome, error) {
	d.mu.Lock()
	draft, ok := d.requests[id]
	d.mu.Unlock()
	if !ok || !draft.started {
		return protocol.RequestOutcome{}, invalid("SSH request draft is unavailable")
	}
	if d.services.Outcome == nil {
		return protocol.RequestOutcome{}, sshTransferKey("request outcomes are unavailable")
	}
	return d.services.Outcome(ctx, draft.request)
}

func (d *requestDrafts) cancelNative(ctx context.Context, id string) error {
	d.mu.Lock()
	draft, ok := d.requests[id]
	d.mu.Unlock()
	if !ok || !draft.started || !d.canCancel(draft.request.ID) {
		return invalid("SSH operation is not owned by this workspace")
	}
	cancelID, err := d.create(codecmd.MustCommand("ssh", "cancel_ssh", false, protocol.CommandCancelSshPayload{Request: draft.request.ID}))
	if err != nil {
		return err
	}
	defer d.forgetNative(cancelID)
	_, _, err = d.completeNative(ctx, cancelID)
	return err
}

func (d *requestDrafts) forgetNative(id string) {
	d.mu.Lock()
	delete(d.requests, id)
	d.mu.Unlock()
}

func decodeSshOutcome(output protocol.Output) (protocol.SshOutcome, bool) {
	if outcome, ok := codecmd.Decode[protocol.SshOutcome](output); ok {
		return outcome, true
	}
	if output.Kind == "ssh_outcome" {
		return protocol.DataAs[protocol.SshOutcome](output.Data)
	}
	return protocol.SshOutcome{}, false
}

func sshModuleCommand(action string, readOnly bool, data any) (protocol.Command, error) {
	cmd, err := codecmd.Command("ssh", action, readOnly, data)
	if err != nil {
		return protocol.Command{}, invalid("invalid SSH command")
	}
	return cmd, nil
}

func dataCommand(kind string, data any) (protocol.Command, error) {
	envelope := map[string]any{"kind": kind}
	if data != nil {
		envelope["data"] = data
	}
	body, err := json.Marshal(envelope)
	if err != nil {
		return protocol.Command{}, err
	}
	var command protocol.Command
	if err := json.Unmarshal(body, &command); err != nil {
		return command, invalid("invalid SSH command")
	}
	return command, nil
}

func invalid(message string) *protocol.Fault {
	return &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: message}
}

// pendingTask is a single durable SSH command or a batch of SFTP file mutations.
type pendingTask interface {
	commandKind() string
	isRunning() bool
	isUnknown() bool
	isDone() bool
	uncertaintyFault() *protocol.Fault
	resultOutput() *protocol.Output
	resultError() *protocol.Fault
	start(ctx context.Context, notify func())
	check(ctx context.Context, notify func())
	cancel(ctx context.Context)
	dismiss()
	release()
}

type sshRequest struct {
	drafts  *requestDrafts
	command protocol.Command
	id      string

	mu          sync.Mutex
	running     bool
	unknown     bool
	output      *protocol.Output
	fault       *protocol.Fault
	uncertainty *protocol.Fault
}

func newSSHRequest(drafts *requestDrafts, command protocol.Command) (*sshRequest, error) {
	id, err := drafts.create(command)
	if err != nil {
		return nil, err
	}
	return &sshRequest{drafts: drafts, command: command, id: id}, nil
}

func (r *sshRequest) commandKind() string {
	_, action, _ := codecmd.ActionOf(r.command)
	return action
}

func (r *sshRequest) isRunning() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

func (r *sshRequest) isUnknown() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.unknown
}

func (r *sshRequest) isDone() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.output != nil || r.fault != nil
}

func (r *sshRequest) uncertaintyFault() *protocol.Fault {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.uncertainty
}

func (r *sshRequest) resultOutput() *protocol.Output {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.output
}

func (r *sshRequest) resultError() *protocol.Fault {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fault
}

func (r *sshRequest) accept(output *protocol.Output, fault *protocol.Fault) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case output != nil:
		out := *output
		r.output = &out
		r.fault = nil
		r.unknown = false
	case fault != nil && fault.Code == protocol.ErrorCodeOutcomeUnknown:
		f := *fault
		r.uncertainty = &f
		r.unknown = true
	case fault != nil:
		f := *fault
		r.fault = &f
		r.unknown = false
	default:
		r.unknown = true
	}
}

func (r *sshRequest) start(ctx context.Context, notify func()) {
	r.mu.Lock()
	if r.running || r.unknown || r.output != nil || r.fault != nil {
		r.mu.Unlock()
		return
	}
	r.running = true
	r.mu.Unlock()
	notify()

	output, fault, err := r.drafts.completeNative(ctx, r.id)
	if err != nil {
		r.mu.Lock()
		r.unknown = true
		r.uncertainty = &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: err.Error()}
		r.running = false
		r.mu.Unlock()
		notify()
		return
	}
	if fault != nil {
		r.accept(nil, fault)
	} else {
		r.accept(&output, nil)
	}
	r.mu.Lock()
	r.running = false
	r.mu.Unlock()
	notify()
}

func (r *sshRequest) check(ctx context.Context, notify func()) {
	r.mu.Lock()
	if r.running || !r.unknown {
		r.mu.Unlock()
		return
	}
	r.running = true
	r.mu.Unlock()
	notify()

	defer func() {
		r.mu.Lock()
		r.running = false
		r.mu.Unlock()
		notify()
	}()

	outcome, err := r.drafts.outcomeNative(ctx, r.id)
	if err != nil {
		return
	}
	switch outcome.Kind {
	case "completed":
		var result struct {
			Ok  *protocol.Output `json:"Ok"`
			Err *protocol.Fault  `json:"Err"`
		}
		if body, mErr := json.Marshal(outcome.Data); mErr == nil && json.Unmarshal(body, &result) == nil {
			if result.Ok != nil {
				r.accept(result.Ok, nil)
			} else if result.Err != nil {
				// The Node has finalized this request; settle even when the
				// recorded fault code is OutcomeUnknown so checking cannot loop.
				r.mu.Lock()
				f := *result.Err
				r.fault = &f
				r.unknown = false
				r.mu.Unlock()
			}
		}
	case "not_admitted":
		r.accept(nil, &protocol.Fault{Code: protocol.ErrorCodeUnavailable})
	}
}

func (r *sshRequest) cancel(ctx context.Context) {
	switch r.commandKind() {
	case "run_ssh", "check_ssh", "open_ssh_terminal", "transfer_ssh":
		_ = r.drafts.cancelNative(ctx, r.id)
	}
}

func (r *sshRequest) dismiss() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.unknown {
		return
	}
	r.unknown = false
	if r.output == nil && r.fault == nil {
		if r.uncertainty != nil {
			f := *r.uncertainty
			r.fault = &f
		} else {
			r.fault = &protocol.Fault{Code: protocol.ErrorCodeCancelled}
		}
	}
}

func (r *sshRequest) release() {
	if r.isDone() {
		r.drafts.forgetNative(r.id)
	}
}

// fileMutationBatch runs independent SFTP file mutations concurrently while
// retaining input order for overlapping paths.
type fileMutationBatch struct {
	requests     []*sshRequest
	dependencies [][]int
	current      func() bool

	mu      sync.Mutex
	active  bool
	started bool
}

type pathAccess struct {
	read  []string
	write []string
}

func normalizeRemotePath(path string) string {
	var parts []string
	absolute := strings.HasPrefix(path, "/")
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." {
			continue
		}
		if part == ".." && len(parts) > 0 && parts[len(parts)-1] != ".." {
			parts = parts[:len(parts)-1]
		} else if part != ".." || !absolute {
			parts = append(parts, part)
		}
	}
	joined := strings.Join(parts, "/")
	if absolute {
		return "/" + joined
	}
	if joined == "" {
		return "."
	}
	return joined
}

func mutationPathAccess(cmd protocol.Command) pathAccess {
	var payload protocol.CommandModifySshFilePayload
	if call, ok := cmd.Data.(*protocol.NativeModuleCall); ok && call != nil {
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return pathAccess{}
		}
	} else if p, ok := protocol.DataAs[protocol.CommandModifySshFilePayload](cmd.Data); ok {
		payload = p
	} else {
		return pathAccess{}
	}
	switch payload.Action.Kind {
	case "copy":
		dest := ""
		if d, ok := protocol.DataAs[protocol.SshFileActionCopyPayload](payload.Action.Data); ok {
			dest = d.Destination
		}
		return pathAccess{read: []string{normalizeRemotePath(payload.Path)}, write: []string{normalizeRemotePath(dest)}}
	case "move":
		dest := ""
		if d, ok := protocol.DataAs[protocol.SshFileActionMovePayload](payload.Action.Data); ok {
			dest = d.Destination
		}
		return pathAccess{write: []string{normalizeRemotePath(payload.Path), normalizeRemotePath(dest)}}
	default:
		return pathAccess{write: []string{normalizeRemotePath(payload.Path)}}
	}
}

func pathsOverlap(left, right string) bool {
	return left == right || left == "/" || right == "/" ||
		(left == "." && !strings.HasPrefix(right, "/")) ||
		(right == "." && !strings.HasPrefix(left, "/")) ||
		strings.HasPrefix(left, right+"/") ||
		strings.HasPrefix(right, left+"/")
}

func accessConflicts(left, right pathAccess) bool {
	for _, w := range left.write {
		if slices.ContainsFunc(right.read, func(other string) bool { return pathsOverlap(w, other) }) ||
			slices.ContainsFunc(right.write, func(other string) bool { return pathsOverlap(w, other) }) {
			return true
		}
	}
	for _, w := range right.write {
		if slices.ContainsFunc(left.read, func(other string) bool { return pathsOverlap(w, other) }) {
			return true
		}
	}
	return false
}

func requestFilesChanged(r *sshRequest) bool {
	out := r.resultOutput()
	if out == nil {
		return false
	}
	outcome, ok := decodeSshOutcome(*out)
	return ok && outcome.Kind == "files_changed"
}

func newFileMutationBatch(drafts *requestDrafts, commands []protocol.Command, current func() bool) (*fileMutationBatch, error) {
	reqs := make([]*sshRequest, 0, len(commands))
	for _, cmd := range commands {
		req, err := newSSHRequest(drafts, cmd)
		if err != nil {
			for _, created := range reqs {
				drafts.forgetNative(created.id)
			}
			return nil, err
		}
		reqs = append(reqs, req)
	}
	accesses := make([]pathAccess, len(commands))
	for i, cmd := range commands {
		accesses[i] = mutationPathAccess(cmd)
	}
	deps := make([][]int, len(commands))
	for i := range commands {
		for j := 0; j < i; j++ {
			if accessConflicts(accesses[j], accesses[i]) {
				deps[i] = append(deps[i], j)
			}
		}
	}
	return &fileMutationBatch{requests: reqs, dependencies: deps, current: current}, nil
}

func (b *fileMutationBatch) commandKind() string { return "modify_ssh_file" }

func (b *fileMutationBatch) isRunning() bool {
	b.mu.Lock()
	active := b.active
	b.mu.Unlock()
	if active {
		return true
	}
	return slices.ContainsFunc(b.requests, func(r *sshRequest) bool { return r.isRunning() })
}

func (b *fileMutationBatch) isUnknown() bool {
	return slices.ContainsFunc(b.requests, func(r *sshRequest) bool { return r.isUnknown() })
}

func (b *fileMutationBatch) isDone() bool {
	for _, r := range b.requests {
		if !r.isDone() {
			return false
		}
	}
	return true
}

func (b *fileMutationBatch) uncertaintyFault() *protocol.Fault {
	for _, r := range b.requests {
		if r.isUnknown() {
			return r.uncertaintyFault()
		}
	}
	return nil
}

func (b *fileMutationBatch) dismiss() {
	for _, r := range b.requests {
		r.dismiss()
	}
}

func (b *fileMutationBatch) resultError() *protocol.Fault {
	if !b.isDone() {
		return nil
	}
	for _, r := range b.requests {
		if f := r.resultError(); f != nil {
			return f
		}
	}
	return nil
}

func (b *fileMutationBatch) resultOutput() *protocol.Output {
	if !b.isDone() || b.resultError() != nil {
		return nil
	}
	for _, r := range b.requests {
		if !requestFilesChanged(r) {
			return r.resultOutput()
		}
	}
	out := protocol.Output{Kind: "ssh_outcome", Data: protocol.SshOutcome{Kind: "files_changed"}}
	return &out
}

func (b *fileMutationBatch) start(ctx context.Context, notify func()) {
	b.mu.Lock()
	if b.started {
		b.mu.Unlock()
		return
	}
	b.started = true
	b.active = true
	b.mu.Unlock()
	notify()

	doneChs := make([]chan struct{}, len(b.requests))
	for i := range doneChs {
		doneChs[i] = make(chan struct{})
	}
	var wg sync.WaitGroup
	for i, req := range b.requests {
		idx, item := i, req
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(doneChs[idx])
			for _, dep := range b.dependencies[idx] {
				<-doneChs[dep]
			}
			if (b.current != nil && !b.current()) || slices.ContainsFunc(b.dependencies[idx], func(dep int) bool { return !requestFilesChanged(b.requests[dep]) }) {
				item.accept(nil, &protocol.Fault{Code: protocol.ErrorCodeCancelled})
				return
			}
			item.start(ctx, notify)
		}()
	}
	wg.Wait()
	b.mu.Lock()
	b.active = false
	b.mu.Unlock()
	notify()
}

func (b *fileMutationBatch) check(ctx context.Context, notify func()) {
	if b.isRunning() {
		return
	}
	b.mu.Lock()
	b.active = true
	b.mu.Unlock()
	notify()
	var wg sync.WaitGroup
	for _, req := range b.requests {
		if !req.isUnknown() {
			continue
		}
		item := req
		wg.Add(1)
		go func() {
			defer wg.Done()
			item.check(ctx, notify)
		}()
	}
	wg.Wait()
	b.mu.Lock()
	b.active = false
	b.mu.Unlock()
	notify()
}

func (b *fileMutationBatch) cancel(ctx context.Context) {
	var wg sync.WaitGroup
	for _, req := range b.requests {
		if req.isDone() {
			continue
		}
		item := req
		wg.Add(1)
		go func() {
			defer wg.Done()
			item.cancel(ctx)
		}()
	}
	wg.Wait()
}

func (b *fileMutationBatch) release() {
	for _, req := range b.requests {
		req.release()
	}
}

func failureKey(fault *protocol.Fault) string {
	if fault == nil {
		return "ssh_failed"
	}
	switch fault.Code {
	case protocol.ErrorCodeOutcomeUnknown:
		return "ssh_unknown"
	case protocol.ErrorCodeRevisionConflict, protocol.ErrorCodeNotFound:
		return "ssh_conflict"
	case protocol.ErrorCodeCancelled:
		return "ssh_cancelled"
	case protocol.ErrorCodeUnavailable:
		return "ssh_unavailable"
	case protocol.ErrorCodePermissionDenied:
		return "ssh_auth_failed"
	case protocol.ErrorCodeBusy:
		return "ssh_busy"
	default:
		return "ssh_failed"
	}
}
