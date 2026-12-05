package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sailry/sailry-code/internal/codecmd"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	sshUploadMaximum       = 1 << 30
	maxTransferTreeDepth   = 64
	maxTransferTreeEntries = 100_000
)

type sshTransferEntry struct {
	local, remote string
	directory     bool
	size          uint64
}

// sshTransferPlan is the resumable progress of one upload. pending retains the
// original durable publication request while its outcome is unconfirmed.
type sshTransferPlan struct {
	entries   []sshTransferEntry
	index     int
	pending   *protocol.Request
	copied    uint64
	total     uint64
	overwrite bool
}

func sshTransferKey(message string) *protocol.Fault {
	return &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: message}
}

func sshTransferCancelled() *protocol.Fault {
	return &protocol.Fault{Code: protocol.ErrorCodeCancelled, Message: "file transfer was cancelled"}
}

func sshTransferUnknown(message string) *protocol.Fault {
	return &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: message}
}

func sshTransferFailure(fault *protocol.Fault) sshTransferStatus {
	return sshTransferStatus{stage: sshTransferFailed, fault: fault}
}

// sshTransferFault keeps Node faults and reports any other error as unavailable.
func sshTransferFault(err error) *protocol.Fault {
	var pointer *protocol.Fault
	if errors.As(err, &pointer) {
		fault := *pointer
		return &fault
	}
	var value protocol.Fault
	if errors.As(err, &value) {
		return &value
	}
	if errors.Is(err, context.Canceled) {
		return sshTransferCancelled()
	}
	return sshTransferKey(err.Error())
}

func faultCode(err error) protocol.ErrorCode {
	var value protocol.Fault
	if errors.As(err, &value) {
		return value.Code
	}
	var pointer *protocol.Fault
	if errors.As(err, &pointer) {
		return pointer.Code
	}
	return ""
}

func sshTransferLocalName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\x00")
}

func sshTransferPublished(output protocol.Output) bool {
	outcome, ok := decodeSshOutcome(output)
	return ok && (outcome.Kind == "transferred" || outcome.Kind == "files_changed")
}

func sshTransferDirectory(output protocol.Output) (protocol.SshDirectory, bool) {
	outcome, ok := decodeSshOutcome(output)
	if !ok || outcome.Kind != "directory" {
		return protocol.SshDirectory{}, false
	}
	return protocol.DataAs[protocol.SshDirectory](outcome.Data)
}

func (access sshTransferAccess) release(stream protocol.StreamID) {
	access.host.release(stream)
}

// sshTransferProgress limits progress publications to one per 75 ms.
func sshTransferProgress(update func(sshTransferStatus)) func(copied, size uint64, final bool) {
	last := time.Time{}
	return func(copied, size uint64, final bool) {
		now := time.Now()
		if !final && !last.IsZero() && now.Sub(last) < 75*time.Millisecond {
			return
		}
		last = now
		update(sshTransferStatus{stage: sshTransferTransferring, copied: copied, size: size})
	}
}

func (access sshTransferAccess) upload(ctx context.Context, source, remote string, overwrite bool, plan sshTransferPlan, check bool, update func(sshTransferStatus)) (sshTransferPlan, sshTransferStatus) {
	plan.overwrite = plan.overwrite || overwrite
	fault := access.uploadEntries(ctx, source, remote, &plan, check, update)
	switch {
	case fault == nil:
		return plan, sshTransferStatus{stage: sshTransferDone}
	case plan.pending != nil:
		return plan, sshTransferFailure(sshTransferUnknown(fault.Message))
	case fault.Code == protocol.ErrorCodeConflict:
		return plan, sshTransferStatus{stage: sshTransferExists}
	}
	return plan, sshTransferFailure(fault)
}

func (access sshTransferAccess) uploadEntries(ctx context.Context, source, remote string, plan *sshTransferPlan, check bool, update func(sshTransferStatus)) *protocol.Fault {
	host := access.host
	if check && plan.pending == nil {
		return sshTransferUnknown("original upload receipt is unavailable")
	}
	if plan.pending != nil {
		if !check {
			return sshTransferUnknown("upload publication is unconfirmed")
		}
		resolution, err := host.resolve(ctx, *plan.pending)
		if err != nil {
			return sshTransferFault(err)
		}
		switch resolution.State {
		case "failed", "unknown":
			// A stored failure, or an outcome the Node can never tell: the
			// request is over either way. The job reports it once and may
			// be started again, which publishes under a new request.
			plan.pending = nil
			if resolution.Fault != nil {
				return resolution.Fault
			}
			return sshTransferUnknown("upload publication is unconfirmed")
		case "applied":
			plan.pending = nil
			if !sshTransferPublished(resolution.Output) {
				return sshTransferKey("files_upload_failed")
			}
			plan.copied += plan.entries[plan.index].size
			plan.index++
		case "absent":
			if _, action, _ := codecmd.ActionOf(plan.pending.Command); action == "finish_ssh_upload" {
				if call, ok := plan.pending.Command.Data.(*protocol.NativeModuleCall); ok && call != nil {
					var finish protocol.CommandFinishSshUploadPayload
					if json.Unmarshal(call.Input, &finish) == nil {
						access.release(finish.Stream)
					}
				} else if finish, ok := protocol.DataAs[protocol.CommandFinishSshUploadPayload](plan.pending.Command.Data); ok {
					access.release(finish.Stream)
				}
			}
			plan.pending = nil
			return sshTransferKey("upload publication was not admitted")
		default:
			return sshTransferUnknown("upload publication is unconfirmed")
		}
	}
	if len(plan.entries) == 0 {
		entries, fault := sshTransferScan(ctx, source, remote)
		if fault != nil {
			return fault
		}
		plan.entries, plan.total = entries, 0
		for _, entry := range entries {
			plan.total += entry.size
		}
	}
	profile := access.profile
	progress := sshTransferProgress(update)
	for plan.index < len(plan.entries) {
		entry := plan.entries[plan.index]
		if ctx.Err() != nil {
			return sshTransferCancelled()
		}
		var request protocol.Request
		if entry.directory {
			request = access.request(codecmd.MustCommand("ssh", "modify_ssh_file", false, protocol.CommandModifySshFilePayload{
				Profile: profile.ID, ExpectedRevision: profile.Revision, Path: entry.remote,
				Action: protocol.SshFileAction{Kind: "create", Data: protocol.SshFileActionCreatePayload{Directory: true}},
			}))
		} else {
			local, err := host.openSource(ctx, entry.local, sshUploadMaximum)
			if err != nil {
				return sshUploadSourceFault(ctx, err)
			}
			spec := protocol.SshUploadSpec{Profile: profile.ID, ExpectedRevision: profile.Revision, Path: entry.remote, Size: local.Size, Revision: local.Revision, Overwrite: plan.overwrite}
			output, err := access.execute(ctx, codecmd.MustCommand("ssh", "stage_ssh_upload", false, spec))
			if err != nil {
				local.Reader.Close()
				return sshTransferFault(err)
			}
			staged, ok := codecmd.Decode[protocol.SshUpload](output)
			if !ok {
				local.Reader.Close()
				return sshTransferKey("files_upload_failed")
			}
			if staged.Spec != spec {
				local.Reader.Close()
				access.release(staged.Stream)
				return sshTransferKey("files_upload_failed")
			}
			copied, total := plan.copied, plan.total
			err = host.upload(ctx, staged.Stream, local.Size, local.Revision, local.Reader, func(sent uint64) {
				progress(copied+sent, total, sent == 0 || sent == local.Size)
			})
			local.Reader.Close()
			if err != nil {
				access.release(staged.Stream)
				if ctx.Err() != nil {
					return sshTransferCancelled()
				}
				return sshTransferFault(err)
			}
			if ctx.Err() != nil {
				access.release(staged.Stream)
				return sshTransferCancelled()
			}
			request = access.request(codecmd.MustCommand("ssh", "finish_ssh_upload", false, protocol.CommandFinishSshUploadPayload{
				Profile: profile.ID, ExpectedRevision: profile.Revision, Path: spec.Path, Stream: staged.Stream,
			}))
		}
		update(sshTransferStatus{stage: sshTransferPublishing})
		plan.pending = &request
		// Publication is durable and not cancellable: its outcome is always observed.
		output, err := host.execute(host.context, request)
		outcome, outcomeOK := decodeSshOutcome(output)
		switch {
		case err == nil && sshTransferPublished(output):
		case err == nil && outcomeOK && outcome.Kind == "host_key_required":
			plan.pending = nil
			return sshTransferKey("ssh_key_changed")
		case err == nil:
			plan.pending = nil
			return sshTransferKey("files_upload_failed")
		case faultCode(err) == protocol.ErrorCodeConflict && entry.directory && plan.overwrite:
			plan.pending = nil
			listed, err := access.execute(ctx, codecmd.MustCommand("ssh", "browse_ssh_directory", true, protocol.CommandBrowseSshDirectoryPayload{Profile: profile.ID, ExpectedRevision: profile.Revision, Path: entry.remote}))
			if err != nil {
				return sshTransferFault(err)
			}
			if _, ok := sshTransferDirectory(listed); !ok {
				return sshTransferKey("files_upload_failed")
			}
		case faultCode(err) == protocol.ErrorCodeOutcomeUnknown || faultCode(err) == protocol.ErrorCodeUnavailable || faultCode(err) == "":
			return sshTransferUnknown(sshTransferFault(err).Message)
		default:
			plan.pending = nil
			return sshTransferFault(err)
		}
		plan.pending = nil
		plan.copied += entry.size
		plan.index++
	}
	return nil
}

func sshUploadSourceFault(ctx context.Context, err error) *protocol.Fault {
	if ctx.Err() != nil {
		return sshTransferCancelled()
	}
	if faultCode(err) == protocol.ErrorCodeRevisionConflict {
		return sshTransferKey("files_upload_changed")
	}
	var source *protocol.Fault
	if errors.As(err, &source) && strings.HasPrefix(source.Message, "files_upload_") {
		return sshTransferKey(source.Message)
	}
	return sshTransferKey("files_upload_source")
}

// sshTransferScan lists a chosen file or directory tree with every directory
// before its content. Only ordinary files and directories are transferable.
func sshTransferScan(ctx context.Context, source, remote string) ([]sshTransferEntry, *protocol.Fault) {
	type item struct {
		local, remote string
		depth         int
	}
	pending := []item{{source, remote, 0}}
	var result []sshTransferEntry
	for len(pending) > 0 {
		current := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if ctx.Err() != nil {
			return nil, sshTransferCancelled()
		}
		info, err := os.Lstat(current.local)
		if err != nil {
			return nil, sshTransferKey("files_upload_source")
		}
		entry := sshTransferEntry{local: current.local, remote: current.remote, directory: info.IsDir()}
		switch {
		case info.IsDir():
			if current.depth >= maxTransferTreeDepth {
				return nil, sshTransferKey("files_upload_source")
			}
			remaining := maxTransferTreeEntries - len(result) - len(pending) - 1
			dir, err := os.Open(current.local)
			if err != nil {
				return nil, sshTransferKey("files_upload_source")
			}
			children, err := dir.Readdirnames(remaining + 1)
			dir.Close()
			if len(children) > remaining {
				return nil, sshTransferKey("files_upload_source")
			}
			if err != nil && err != io.EOF {
				return nil, sshTransferKey("files_upload_source")
			}
			slices.Sort(children)
			for _, child := range children {
				if !utf8.ValidString(child) {
					return nil, sshTransferKey("files_upload_name")
				}
				pending = append(pending, item{filepath.Join(current.local, child), sshTransferJoin(current.remote, child), current.depth + 1})
			}
		case info.Mode().IsRegular():
			entry.size = uint64(info.Size())
		default:
			return nil, sshTransferKey("files_upload_source")
		}
		result = append(result, entry)
	}
	return result, nil
}

func (access sshTransferAccess) download(ctx context.Context, remote, local string, directory bool, update func(sshTransferStatus)) sshTransferStatus {
	if fault := access.downloadEntries(ctx, remote, local, directory, update); fault != nil {
		return sshTransferFailure(fault)
	}
	return sshTransferStatus{stage: sshTransferDone}
}

func (access sshTransferAccess) downloadEntries(ctx context.Context, remote, local string, directory bool, update func(sshTransferStatus)) *protocol.Fault {
	type item struct {
		remote, local string
		directory     bool
		depth         int
	}
	profile := access.profile
	pending := []item{{remote, local, directory, 0}}
	var files []item
	remaining := maxTransferTreeEntries - 1
	for len(pending) > 0 {
		current := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if ctx.Err() != nil {
			return sshTransferCancelled()
		}
		if !current.directory {
			files = append(files, current)
			continue
		}
		if current.depth >= maxTransferTreeDepth {
			return sshTransferKey("files_download_failed")
		}
		info, err := os.Lstat(current.local)
		switch {
		case err == nil && info.IsDir():
		case errors.Is(err, fs.ErrNotExist):
			if os.Mkdir(current.local, 0o755) != nil {
				return sshTransferKey("files_download_destination")
			}
		default:
			return sshTransferKey("files_download_destination")
		}
		var after *protocol.SshCursor
		for {
			output, err := access.execute(ctx, codecmd.MustCommand("ssh", "browse_ssh_directory", true, protocol.CommandBrowseSshDirectoryPayload{Profile: profile.ID, ExpectedRevision: profile.Revision, Path: current.remote, After: after}))
			if err != nil {
				if ctx.Err() != nil {
					return sshTransferCancelled()
				}
				return sshTransferFault(err)
			}
			list, ok := sshTransferDirectory(output)
			if !ok {
				return sshTransferKey("files_download_failed")
			}
			remaining -= len(list.Entries)
			if remaining < 0 || remaining == 0 && list.Next != nil {
				return sshTransferKey("files_download_failed")
			}
			for _, entry := range list.Entries {
				if !sshTransferLocalName(entry.Name) {
					return sshTransferKey("files_download_failed")
				}
				pending = append(pending, item{sshTransferJoin(current.remote, entry.Name), filepath.Join(current.local, entry.Name), entry.Kind == protocol.EntryKindDirectory, current.depth + 1})
			}
			if after = list.Next; after == nil {
				break
			}
		}
	}
	count := uint64(max(len(files), 1))
	progress := sshTransferProgress(update)
	for index, file := range files {
		key := access.downloadFile(ctx, file.remote, file.local, func(copied, size uint64) {
			permille := uint64(1000)
			if size != 0 {
				high, low := bits.Mul64(min(copied, size), 1000)
				permille, _ = bits.Div64(high, low, size)
			}
			progress(uint64(index)*1000+permille, count*1000, copied == 0 || copied == size)
		}, update)
		if key == "files_download_cancelled" {
			return sshTransferCancelled()
		}
		if key != "" {
			return sshTransferKey(key)
		}
	}
	return nil
}

// downloadFile receives one remote file into staging and publishes it
// atomically. It returns the failure's message key, or "" when published.
func (access sshTransferAccess) downloadFile(ctx context.Context, remote, local string, progress func(copied, size uint64), update func(sshTransferStatus)) string {
	cancelled := func(err error) bool {
		return ctx.Err() != nil || errors.Is(err, context.Canceled) || faultCode(err) == protocol.ErrorCodeCancelled
	}
	if ctx.Err() != nil {
		return "files_download_cancelled"
	}
	target, err := access.host.destination(local)
	if err != nil {
		return "files_download_destination"
	}
	defer target.Close()
	profile := access.profile
	output, err := access.execute(ctx, codecmd.MustCommand("ssh", "download_ssh_file", true, protocol.CommandDownloadSshFilePayload{Profile: profile.ID, ExpectedRevision: profile.Revision, Path: remote}))
	if err != nil {
		if cancelled(err) {
			return "files_download_cancelled"
		}
		return "files_download_failed"
	}
	outcome, ok := decodeSshOutcome(output)
	if !ok || outcome.Kind != "download" {
		return "files_download_failed"
	}
	download, ok := protocol.DataAs[protocol.SshDownload](outcome.Data)
	if !ok {
		return "files_download_failed"
	}
	if download.Path != remote {
		access.release(download.Stream)
		return "files_download_failed"
	}
	err = access.host.download(ctx, download.Stream, download.Size, download.Revision, target.Writer, func(copied uint64) {
		progress(copied, download.Size)
	})
	if err != nil {
		switch {
		case cancelled(err):
			return "files_download_cancelled"
		case faultCode(err) == protocol.ErrorCodeRevisionConflict:
			return "files_download_changed"
		}
		return "files_download_failed"
	}
	update(sshTransferStatus{stage: sshTransferPublishing})
	if err := target.Publish(ctx); err != nil {
		switch {
		case cancelled(err):
			return "files_download_cancelled"
		case faultCode(err) == protocol.ErrorCodeRevisionConflict || faultCode(err) == protocol.ErrorCodeConflict:
			return "files_download_conflict"
		}
		return "files_download_destination"
	}
	return ""
}
