package desktop

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	sshTransferReady        = "ready"
	sshTransferPreparing    = "preparing"
	sshTransferTransferring = "transferring"
	sshTransferPublishing   = "publishing"
	sshTransferDone         = "done"
	sshTransferExists       = "exists"
	sshTransferFailed       = "failed"
)

// These operations belong to the window, not to a rendered page. In-flight
// transfers retain the original Node and revision across close and reopen.
type transferHost struct {
	context     context.Context
	async       func(func()) bool
	prepare     func(protocol.Command) protocol.Request
	execute     func(context.Context, protocol.Request) (protocol.Output, error)
	resolve     func(context.Context, protocol.Request) (view.Receipt, error)
	openSource  func(context.Context, string, uint64) (view.SourceFile, error)
	destination func(string) (view.Destination, error)
	upload      func(context.Context, protocol.StreamID, uint64, string, io.ReadCloser, func(uint64)) error
	download    func(context.Context, protocol.StreamID, uint64, string, io.WriteCloser, func(uint64)) error
	release     func(protocol.StreamID)
}

func newTransferHost(ctx context.Context, s view.Services) transferHost {
	return transferHost{
		context: ctx, async: s.Async, prepare: s.Prepare, execute: s.Execute, resolve: s.Resolve,
		openSource: s.OpenSource, destination: s.OpenDestination, upload: s.Upload, download: s.Download, release: s.ReleaseStream,
	}
}

type sshTransferAccess struct {
	host    transferHost
	profile protocol.SshProfile
}

func (a sshTransferAccess) request(command protocol.Command) protocol.Request {
	return a.host.prepare(command)
}

func (a sshTransferAccess) execute(ctx context.Context, command protocol.Command) (protocol.Output, error) {
	return a.host.execute(ctx, a.request(command))
}

type sshTransferStatus struct {
	stage        string
	copied, size uint64
	fault        *protocol.Fault
}

const maxFinishedSSHTransfers = 64

type transferJob struct {
	finishedAt uint64
	access     sshTransferAccess
	upload     bool
	local      string
	directory  bool
	remote     string
	status     sshTransferStatus
	plan       sshTransferPlan
	cancel     context.CancelFunc
	busy       bool
}

type transferSnapshot struct {
	ID          protocol.RequestID
	Profile     protocol.SshID
	Kind        string
	Source      string
	Path        string
	Stage       string
	Error       *protocol.Fault
	HasProgress bool
	Copied      uint64
	Size        uint64
	CanStart    bool
	CanReplace  bool
	CanCheck    bool
	CanCancel   bool
}

func (job *transferJob) view(id protocol.RequestID) transferSnapshot {
	stage := job.status.stage
	var failure *protocol.Fault
	hasProgress := false
	unknown := false
	switch stage {
	case sshTransferTransferring:
		hasProgress = true
	case sshTransferFailed:
		if job.status.fault != nil {
			f := *job.status.fault
			failure = &f
		} else {
			failure = sshTransferKey("SSH file transfer is unavailable")
		}
		switch failure.Code {
		case protocol.ErrorCodeOutcomeUnknown:
			stage, unknown = "uncertain", true
		case protocol.ErrorCodeCancelled:
			stage = "cancelled"
		}
	}
	kind, source := "upload", filepath.Base(job.local)
	if !job.upload {
		kind, source = "download", job.remote
		if job.directory {
			kind = "download_directory"
		}
	}
	return transferSnapshot{
		ID:          id,
		Profile:     job.access.profile.ID,
		Kind:        kind,
		Source:      source,
		Path:        job.remote,
		Stage:       stage,
		Error:       failure,
		HasProgress: hasProgress,
		Copied:      job.status.copied,
		Size:        job.status.size,
		CanStart:    !job.busy && (job.status.stage == sshTransferReady || job.status.stage == sshTransferFailed && (!unknown || job.plan.pending == nil)),
		CanReplace:  !job.busy && job.status.stage == sshTransferExists,
		CanCheck:    !job.busy && job.plan.pending != nil && unknown,
		CanCancel:   job.busy && job.status.stage != sshTransferPublishing,
	}
}

func (job *transferJob) snapshot(id protocol.RequestID) map[string]any {
	v := job.view(id)
	var progress any
	if v.HasProgress {
		progress = map[string]any{"copied": v.Copied, "size": v.Size}
	}
	return map[string]any{
		"id": id, "profile": v.Profile, "kind": v.Kind, "source": v.Source, "path": v.Path,
		"stage": v.Stage, "error": v.Error, "progress": progress,
		"can_start":   v.CanStart,
		"can_replace": v.CanReplace,
		"can_check":   v.CanCheck,
		"can_cancel":  v.CanCancel,
	}
}

type transferStore struct {
	mu        sync.Mutex
	jobs      map[protocol.RequestID]*transferJob
	changed   chan struct{}
	uploads   chan struct{}
	downloads chan struct{}
	cursor    uint64
}

func newTransferStore() *transferStore {
	return &transferStore{jobs: map[protocol.RequestID]*transferJob{}, changed: make(chan struct{}), uploads: make(chan struct{}, 2), downloads: make(chan struct{}, 2)}
}

func (s *transferStore) publish() {
	s.cursor++
	close(s.changed)
	s.changed = make(chan struct{})
}

// close stops the window's transfers. A publication that has started keeps
// its durable request and is never cancelled.
func (s *transferStore) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, job := range s.jobs {
		if job.cancel != nil && job.status.stage != sshTransferPublishing {
			job.cancel()
		}
	}
}

// A completion can add one job to the retained results. Keep the most recent
// completions even when an older transfer finishes after newer transfers.
func (s *transferStore) pruneFinished(latest *transferJob) {
	if latest.status.stage != sshTransferDone && (latest.status.stage != sshTransferFailed || latest.plan.pending != nil) {
		return
	}
	latest.finishedAt = s.cursor
	if len(s.jobs) <= maxFinishedSSHTransfers {
		return
	}
	var oldest protocol.RequestID
	oldestAt, count := latest.finishedAt, 0
	for id, job := range s.jobs {
		if job.finishedAt == 0 {
			continue
		}
		count++
		if job.finishedAt < oldestAt {
			oldest, oldestAt = id, job.finishedAt
		}
	}
	if count > maxFinishedSSHTransfers {
		delete(s.jobs, oldest)
	}
}

func (s *transferStore) insert(access sshTransferAccess, upload bool, local string, directory bool, remote string) protocol.RequestID {
	stage := sshTransferReady
	if !upload {
		if _, err := os.Lstat(local); err == nil {
			stage = sshTransferExists
		}
	}
	id := protocol.NewRequestID()
	s.mu.Lock()
	s.jobs[id] = &transferJob{access: access, upload: upload, local: local, directory: directory, remote: remote, status: sshTransferStatus{stage: stage}}
	s.publish()
	s.mu.Unlock()
	return id
}

func (s *transferStore) waitChange(ctx context.Context, seen uint64) (uint64, []transferSnapshot, error) {
	for {
		s.mu.Lock()
		if s.cursor != seen {
			cursor := s.cursor
			ids := make([]protocol.RequestID, 0, len(s.jobs))
			for id := range s.jobs {
				ids = append(ids, id)
			}
			slices.SortFunc(ids, func(a, b protocol.RequestID) int { return bytes.Compare(a[:], b[:]) })
			values := make([]transferSnapshot, 0, len(ids))
			for _, id := range ids {
				values = append(values, s.jobs[id].view(id))
			}
			s.mu.Unlock()
			return cursor, values, nil
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return seen, nil, ctx.Err()
		}
	}
}

func (s *transferStore) action(id string, kind string, available func(protocol.SshProfile, bool) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var identity protocol.RequestID
	var job *transferJob
	for key, value := range s.jobs {
		if key.String() == id {
			identity, job = key, value
			break
		}
	}
	if job == nil || !available(job.access.profile, kind == "start" || kind == "replace") {
		return sshTransferUnavailable()
	}
	switch kind {
	case "cancel":
		if job.cancel != nil {
			job.cancel()
		}
		return nil
	case "dismiss":
		if !job.busy {
			delete(s.jobs, identity)
			s.publish()
		}
		return nil
	}
	check, replace := kind == "check", kind == "replace"
	allowed := false
	switch job.status.stage {
	case sshTransferReady:
		allowed = kind == "start"
	case sshTransferExists:
		allowed = replace
	case sshTransferFailed:
		if job.status.fault != nil && job.status.fault.Code == protocol.ErrorCodeOutcomeUnknown && job.plan.pending != nil {
			allowed = check
		} else {
			allowed = kind == "start"
		}
	}
	if job.busy || !allowed {
		return sshTransferUnavailable()
	}
	host := job.access.host
	ctx, cancel := context.WithCancel(host.context)
	plan := job.plan
	job.finishedAt = 0
	job.cancel, job.busy, job.status, job.plan = cancel, true, sshTransferStatus{stage: sshTransferPreparing}, sshTransferPlan{}
	started := host.async(func() {
		defer cancel()
		update := func(status sshTransferStatus) {
			s.mu.Lock()
			job.status = status
			s.publish()
			s.mu.Unlock()
		}
		var status sshTransferStatus
		if job.upload {
			select {
			case s.uploads <- struct{}{}:
				plan, status = job.access.upload(ctx, job.local, job.remote, replace, plan, check, update)
				<-s.uploads
			case <-ctx.Done():
				status = sshTransferFailure(sshTransferCancelled())
			}
		} else {
			select {
			case s.downloads <- struct{}{}:
				status = job.access.download(ctx, job.remote, job.local, job.directory, update)
				<-s.downloads
			case <-ctx.Done():
				status = sshTransferFailure(sshTransferCancelled())
			}
		}
		if status.stage == sshTransferDone {
			plan = sshTransferPlan{}
		}
		s.mu.Lock()
		job.plan, job.status, job.busy, job.cancel = plan, status, false, nil
		s.pruneFinished(job)
		s.publish()
		s.mu.Unlock()
	})
	if !started {
		cancel()
		job.plan, job.busy, job.cancel = plan, false, nil
		job.status = sshTransferFailure(sshTransferUnavailable())
		s.pruneFinished(job)
	}
	s.publish()
	return nil
}

func sshTransferUnavailable() *protocol.Fault {
	return sshTransferKey("SSH file transfer is unavailable")
}

func sshTransferJoin(directory, name string) string {
	return strings.TrimRight(directory, "/") + "/" + name
}

func sshTransferRemoteName(remote string) string { return remote[strings.LastIndex(remote, "/")+1:] }

type previewBuffer struct{ bytes.Buffer }

func (*previewBuffer) Close() error { return nil }

type downloadTarget struct {
	Path      string
	Directory bool
}

type transferClient struct {
	store     *transferStore
	host      transferHost
	services  view.Services
	available func(protocol.SshProfile, bool) bool
}

func newTransferClient(ctx context.Context, store *transferStore, s view.Services) transferClient {
	return transferClient{
		store:     store,
		host:      newTransferHost(ctx, s),
		services:  s,
		available: func(_ protocol.SshProfile, live bool) bool { return !live || s.Connected == nil || s.Connected() },
	}
}

func (c transferClient) access(profile protocol.SshProfile) (sshTransferAccess, error) {
	if !c.available(profile, true) {
		return sshTransferAccess{}, sshTransferUnavailable()
	}
	return sshTransferAccess{host: c.host, profile: profile}, nil
}

func (c transferClient) enqueueUploads(profile protocol.SshProfile, directory string, paths []string) ([]protocol.RequestID, error) {
	access, err := c.access(profile)
	if err != nil {
		return nil, err
	}
	for _, source := range paths {
		name := filepath.Base(source)
		if !filepath.IsAbs(source) || !utf8.ValidString(name) || !sshTransferLocalName(name) {
			return nil, sshTransferUnavailable()
		}
	}
	ids := make([]protocol.RequestID, 0, len(paths))
	for _, source := range paths {
		ids = append(ids, c.store.insert(access, true, source, false, sshTransferJoin(directory, filepath.Base(source))))
	}
	return ids, nil
}

func (c transferClient) selectUpload(ctx context.Context, profile protocol.SshProfile, directory string) ([]protocol.RequestID, error) {
	if c.services.PickFiles == nil {
		return nil, sshTransferUnavailable()
	}
	if _, err := c.access(profile); err != nil {
		return nil, err
	}
	paths, err := c.services.PickFiles(ctx)
	if err != nil {
		return nil, err
	}
	return c.enqueueUploads(profile, directory, paths)
}

func (c transferClient) selectDownload(ctx context.Context, profile protocol.SshProfile, files []downloadTarget) ([]protocol.RequestID, error) {
	if len(files) == 0 {
		return nil, invalid("SSH download requires at least one file")
	}
	access, err := c.access(profile)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(files))
	for i, file := range files {
		names[i] = sshTransferRemoteName(file.Path)
		if !sshTransferLocalName(names[i]) {
			return nil, sshTransferUnavailable()
		}
	}
	ids := make([]protocol.RequestID, 0, len(files))
	if len(files) == 1 {
		if c.services.PickDestination == nil {
			return nil, sshTransferUnavailable()
		}
		local, err := c.services.PickDestination(ctx, names[0])
		if err != nil {
			return nil, err
		}
		if local != "" {
			ids = append(ids, c.store.insert(access, false, local, files[0].Directory, files[0].Path))
		}
	} else {
		if c.services.PickFolder == nil {
			return nil, sshTransferUnavailable()
		}
		root, err := c.services.PickFolder(ctx)
		if err != nil {
			return nil, err
		}
		if root != "" {
			for i, file := range files {
				ids = append(ids, c.store.insert(access, false, filepath.Join(root, names[i]), file.Directory, file.Path))
			}
		}
	}
	return ids, nil
}

func (c transferClient) previewFile(profile protocol.SshProfile, path string) error {
	if c.services.Preview == nil {
		return sshTransferUnavailable()
	}
	access, err := c.access(profile)
	if err != nil {
		return err
	}
	return c.services.Preview(path, func(ctx context.Context, limit uint64, progress func(uint64, uint64)) ([]byte, error) {
		p := access.profile
		out, err := access.execute(ctx, protocol.Command{Kind: "download_ssh_file", Data: protocol.CommandDownloadSshFilePayload{Profile: p.ID, ExpectedRevision: p.Revision, Path: path}})
		if err != nil {
			return nil, err
		}
		outcome, ok := protocol.DataAs[protocol.SshOutcome](out.Data)
		if !ok || out.Kind != "ssh_outcome" || outcome.Kind != "download" {
			return nil, sshTransferUnavailable()
		}
		file, ok := protocol.DataAs[protocol.SshDownload](outcome.Data)
		if !ok {
			return nil, sshTransferUnavailable()
		}
		if file.Path != path || file.Size > limit {
			access.release(file.Stream)
			return nil, sshTransferUnavailable()
		}
		var buffer previewBuffer
		if err := access.host.download(ctx, file.Stream, file.Size, file.Revision, &buffer, func(copied uint64) { progress(copied, file.Size) }); err != nil {
			return nil, err
		}
		return buffer.Bytes(), nil
	})
}

func (c transferClient) action(id protocol.RequestID, kind string) error {
	return c.store.action(id.String(), kind, c.available)
}
