package service

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/jonboulle/clockwork"
	"github.com/pkg/sftp"
	"github.com/sailry/sailry-code/modules/code/ssh/service/transport"
	core "github.com/sailry/sailry-harness/sdk/native/files"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const sshFileTimeout = 300 * time.Second

func sshResourceCommand(kind string) bool {
	switch kind {
	case "browse_ssh_directory", "download_ssh_file", "stage_ssh_upload", "finish_ssh_upload", "modify_ssh_file", "run_ssh", "transfer_ssh", "cancel_ssh":
		return true
	}
	return false
}

// sshResource is one validated operation against a saved profile.
type sshResource struct {
	profile  protocol.SshID
	revision uint64
	timeout  time.Duration
	root     string
}

// dispatchSSHResource executes one SSH resource command to completion. It must
// run outside any store writer transaction: it reads the saved profile, then
// connects and performs remote work. ctx is the operation's lifetime (the Node
// lifetime for durable commands); cancel_ssh from the same caller and plugin
// scope stops it early. Effects that may exist after cancellation, timeout or
// a lost connection are reported as OutcomeUnknown and are never replayed.
func (node *Service) dispatchSSHResource(ctx context.Context, caller protocol.NodeID, request protocol.Request) (handled bool, output protocol.Output, err error) {
	if !sshResourceCommand(request.Command.Kind) {
		return false, protocol.Output{}, nil
	}
	switch input := request.Command.Data.(type) {
	case *protocol.CommandCancelSshPayload:
		err = node.options.Installations.Cancel(caller, input.Request, request.Plugin)
		return true, protocol.Output{Kind: "ssh_cancelled", Data: protocol.OutputSshCancelledPayload{Request: input.Request}}, err
	case *protocol.SshUploadSpec:
		if _, _, err = node.readSSH(ctx, input.Profile, input.ExpectedRevision); err != nil {
			return true, protocol.Output{}, err
		}
		upload, err := node.transfers.StageSSHUpload(ctx, caller, *input)
		return true, protocol.Output{Kind: "ssh_upload", Data: upload}, err
	}
	outcome, err := node.runSSHResource(ctx, caller, request)
	return true, protocol.Output{Kind: "ssh_outcome", Data: outcome}, err
}

func sshTimeout(milliseconds uint64) (time.Duration, bool) {
	if milliseconds == 0 || milliseconds > math.MaxInt64/uint64(time.Millisecond) {
		return 0, false
	}
	return time.Duration(milliseconds) * time.Millisecond, true
}

// prepareSSHResource validates a command before any storage or network use.
func (node *Service) prepareSSHResource(ctx context.Context, command protocol.Command) (sshResource, error) {
	resource := sshResource{timeout: sshFileTimeout}
	var err error
	valid := true
	switch input := command.Data.(type) {
	case *protocol.CommandModifySshFilePayload:
		resource.profile, resource.revision = input.Profile, input.ExpectedRevision
		err = ssh.ValidatePath(input.Path)
		switch action := input.Action.Data.(type) {
		case *protocol.SshFileActionCopyPayload:
			if err == nil {
				err = ssh.ValidatePath(action.Destination)
			}
		case *protocol.SshFileActionMovePayload:
			if err == nil {
				err = ssh.ValidatePath(action.Destination)
			}
		}
	case *protocol.CommandBrowseSshDirectoryPayload:
		resource.profile, resource.revision = input.Profile, input.ExpectedRevision
		err = ssh.ValidatePath(input.Path)
	case *protocol.CommandDownloadSshFilePayload:
		resource.profile, resource.revision = input.Profile, input.ExpectedRevision
		err = ssh.ValidatePath(input.Path)
	case *protocol.CommandFinishSshUploadPayload:
		resource.profile, resource.revision = input.Profile, input.ExpectedRevision
		err = ssh.ValidatePath(input.Path)
	case *protocol.CommandRunSshPayload:
		resource.profile, resource.revision = input.Profile, input.ExpectedRevision
		resource.timeout, valid = sshTimeout(input.TimeoutMs)
		if !valid || strings.TrimSpace(input.Command) == "" {
			err = &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid SSH command or timeout"}
		}
	case *protocol.CommandTransferSshPayload:
		resource.profile, resource.revision = input.Profile, input.ExpectedRevision
		if err = ssh.ValidateRemotePath(input.Transfer.RemotePath); err != nil {
			break
		}
		if resource.timeout, valid = sshTimeout(input.TimeoutMs); !valid {
			err = &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid SSH transfer timeout"}
			break
		}
		resource.root, err = node.options.WorkspaceRoot(ctx, input.Transfer.Worktree, false)
	default:
		err = &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "SSH operation expected"}
	}
	return resource, err
}

func (node *Service) runSSHResource(ctx context.Context, caller protocol.NodeID, request protocol.Request) (protocol.SshOutcome, error) {
	resource, err := node.prepareSSHResource(ctx, request.Command)
	if err != nil {
		return protocol.SshOutcome{}, err
	}
	profile, credential, err := node.readSSH(ctx, resource.profile, resource.revision)
	if err != nil {
		return protocol.SshOutcome{}, err
	}
	scoped, finish, err := node.options.Installations.Begin(ctx, caller, request)
	if err != nil {
		return protocol.SshOutcome{}, err
	}
	defer finish()
	switch input := request.Command.Data.(type) {
	case *protocol.CommandBrowseSshDirectoryPayload:
		return node.runPooledSSHFile(ctx, scoped, resource.timeout, profile, credential, true, func(_ context.Context, client *sftp.Client) (protocol.SshOutcome, error) {
			directory, err := ssh.List(client, input.Path, input.After)
			return protocol.SshOutcome{Kind: "directory", Data: directory}, err
		})
	case *protocol.CommandDownloadSshFilePayload:
		return node.runPooledSSHFile(ctx, scoped, resource.timeout, profile, credential, true, func(timed context.Context, client *sftp.Client) (protocol.SshOutcome, error) {
			download, err := node.transfers.DownloadSSH(timed, caller, client, input.Path)
			return protocol.SshOutcome{Kind: "download", Data: download}, err
		})
	case *protocol.CommandModifySshFilePayload:
		return node.runPooledSSHFile(ctx, scoped, resource.timeout, profile, credential, false, func(_ context.Context, client *sftp.Client) (protocol.SshOutcome, error) {
			return protocol.SshOutcome{Kind: "files_changed"}, ssh.Modify(client, input.Path, input.Action)
		})
	case *protocol.CommandFinishSshUploadPayload:
		return node.runPooledSSHFile(ctx, scoped, resource.timeout, profile, credential, false, func(_ context.Context, client *sftp.Client) (protocol.SshOutcome, error) {
			bytes, err := node.transfers.FinishSSHUpload(caller, client, profile, input.Path, input.Stream)
			return protocol.SshOutcome{Kind: "transferred", Data: protocol.SshOutcomeTransferredPayload{Bytes: bytes}}, err
		})
	}
	connection, err := ssh.ConnectWithRecovery(scoped, clockwork.NewRealClock(), profile, credential)
	if err != nil {
		var required *ssh.HostKeyRequired
		if errors.As(err, &required) {
			return required.Outcome(), nil
		}
		return protocol.SshOutcome{}, sshConnectionFailure(scoped, err)
	}
	defer connection.Close()
	timed, cancel := context.WithTimeout(scoped, resource.timeout)
	defer cancel()
	// The SFTP client has no per-request cancellation; closing the connection
	// releases every blocked remote call.
	stop := context.AfterFunc(timed, func() { _ = connection.Close() })
	defer stop()

	var outcome protocol.SshOutcome
	switch input := request.Command.Data.(type) {
	case *protocol.CommandRunSshPayload:
		outcome, err = ssh.Run(timed, connection, input.Command)
		if err != nil {
			err = sshInterrupted(ctx, timed, err, "SSH command cancelled; inspect the remote process before retrying", "SSH connection closed; inspect the remote process before retrying", "SSH command timed out; inspect the remote process before retrying")
		}
	case *protocol.CommandTransferSshPayload:
		var bytes uint64
		bytes, err = node.transfers.TransferSSH(timed, connection, resource.root, core.FileAccessForRequest(request, false), input.Transfer)
		outcome = protocol.SshOutcome{Kind: "transferred", Data: protocol.SshOutcomeTransferredPayload{Bytes: bytes}}
		if err != nil {
			const unconfirmed = "SSH file transfer could not be confirmed; inspect the destination before retrying"
			err = sshInterrupted(ctx, timed, err, unconfirmed+" (outer cancelled)", unconfirmed+" (outer closed)", unconfirmed+" (outer timeout)")
		}
	default:
		return protocol.SshOutcome{}, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "SSH operation expected"}
	}
	if err != nil {
		return protocol.SshOutcome{}, err
	}
	return outcome, nil
}

func isHealthySSHApplicationFault(err error) bool {
	fault, ok := errors.AsType[*protocol.Fault](err)
	if !ok {
		return false
	}
	switch fault.Code {
	case protocol.ErrorCodeNotFound,
		protocol.ErrorCodePermissionDenied,
		protocol.ErrorCodeInvalidRequest,
		protocol.ErrorCodeConflict,
		protocol.ErrorCodeLimitExceeded:
		return true
	}
	return false
}

// runPooledSSHFile reuses an idle authenticated SFTP session for the same
// profile revision when available. Idempotent reads (retryOnStale=true) retry
// once with a fresh connection if a pooled session went stale; mutations
// (retryOnStale=false) probe liveness before invoking op (so staged uploads are
// never consumed on a dead idle socket), and on any op error close the pooled
// connection without retrying to preserve at-most-once / OutcomeUnknown safety.
func (node *Service) runPooledSSHFile(
	parent, scoped context.Context,
	timeout time.Duration,
	profile protocol.SshProfile,
	credential protocol.SshCredential,
	retryOnStale bool,
	op func(timed context.Context, client *sftp.Client) (protocol.SshOutcome, error),
) (protocol.SshOutcome, error) {
	timed, cancel := context.WithTimeout(scoped, timeout)
	defer cancel()
	const (
		msgCancelled = "SSH file operation cancelled; inspect the remote target before retrying"
		msgClosed    = "SSH file operation interrupted; inspect the remote target before retrying"
		msgTimedOut  = "SSH file operation timed out; inspect the remote target before retrying"
	)
	preOpFailure := func(err error) error {
		if errors.Is(timed.Err(), context.Canceled) {
			return &protocol.Fault{Code: protocol.ErrorCodeCancelled, Message: "SSH file operation cancelled"}
		}
		if errors.Is(timed.Err(), context.DeadlineExceeded) {
			return &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "SSH file operation timed out before starting"}
		}
		return sshConnectionFailure(scoped, err)
	}
	if pooled := node.pool.acquire(profile.ID, profile.Revision); pooled != nil {
		healthy := true
		if !retryOnStale {
			stopProbe := context.AfterFunc(timed, func() { _ = pooled.close() })
			_, probeErr := pooled.sftp.Getwd()
			stopProbe()
			if probeErr != nil {
				healthy = false
				_ = pooled.close()
				if timed.Err() != nil {
					return protocol.SshOutcome{}, preOpFailure(probeErr)
				}
			}
		}
		if healthy && timed.Err() != nil {
			_ = pooled.close()
			return protocol.SshOutcome{}, preOpFailure(timed.Err())
		}
		if healthy {
			stop := context.AfterFunc(timed, func() { _ = pooled.close() })
			outcome, err := op(timed, pooled.sftp)
			stop()
			if err == nil {
				if timed.Err() == nil && node.options.Context.Err() == nil {
					node.pool.release(profile.ID, profile.Revision, pooled)
				} else {
					_ = pooled.close()
				}
				return outcome, nil
			}
			// Application-level server answers over a healthy session should not
			// tear down the pooled connection or trigger a redundant retry.
			if isHealthySSHApplicationFault(err) && timed.Err() == nil && node.options.Context.Err() == nil {
				node.pool.release(profile.ID, profile.Revision, pooled)
				return protocol.SshOutcome{}, err
			}
			_ = pooled.close()
			if !retryOnStale || timed.Err() != nil {
				return protocol.SshOutcome{}, sshInterrupted(parent, timed, err, msgCancelled, msgClosed, msgTimedOut)
			}
		}
	}
	connection, err := ssh.ConnectWithRecovery(timed, clockwork.NewRealClock(), profile, credential)
	if err != nil {
		var required *ssh.HostKeyRequired
		if errors.As(err, &required) {
			return required.Outcome(), nil
		}
		return protocol.SshOutcome{}, preOpFailure(err)
	}
	stopOpen := context.AfterFunc(timed, func() { _ = connection.Close() })
	sftpClient, err := ssh.OpenSFTP(connection)
	stopOpen()
	if err != nil {
		_ = connection.Close()
		return protocol.SshOutcome{}, preOpFailure(err)
	}
	entry := &sshBrowseConn{conn: connection, sftp: sftpClient}
	if timed.Err() != nil {
		_ = entry.close()
		return protocol.SshOutcome{}, preOpFailure(timed.Err())
	}
	stop := context.AfterFunc(timed, func() { _ = entry.close() })
	outcome, err := op(timed, entry.sftp)
	stop()
	if err != nil {
		if isHealthySSHApplicationFault(err) && timed.Err() == nil && node.options.Context.Err() == nil {
			node.pool.release(profile.ID, profile.Revision, entry)
			return protocol.SshOutcome{}, err
		}
		_ = entry.close()
		return protocol.SshOutcome{}, sshInterrupted(parent, timed, err, msgCancelled, msgClosed, msgTimedOut)
	}
	if timed.Err() == nil && node.options.Context.Err() == nil {
		node.pool.release(profile.ID, profile.Revision, entry)
	} else {
		_ = entry.close()
	}
	return outcome, nil
}

// sshConnectionFailure preserves a definite connection failure: no remote
// operation or shell has been requested yet, even when its deadline expires.
func sshConnectionFailure(ctx context.Context, failure error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return &protocol.Fault{Code: protocol.ErrorCodeCancelled, Message: "SSH connection cancelled"}
	}
	return failure
}

// sshInterrupted replaces the failure of an operation whose context ended with
// the matching uncertain outcome; an operation that failed on its own keeps
// its fault. parent is the Node-owned lifetime and timed the operation deadline.
func sshInterrupted(parent, timed context.Context, failure error, cancelled, closed, timedOut string) error {
	message := cancelled
	switch {
	case timed.Err() == nil:
		return failure
	case parent.Err() != nil:
		message = closed
	case errors.Is(timed.Err(), context.DeadlineExceeded):
		message = timedOut
	}
	return &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: message}
}
