package sshnode

import (
	"context"
	"encoding/json"

	sshservice "github.com/sailry/sailry-code/modules/code/ssh/service"
	terminalservice "github.com/sailry/sailry-code/modules/code/terminal/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

var (
	_ native.ModuleServiceProvider = module{}
	_ native.CommandHandler        = module{}
)

var sshCommandPolicies = map[string]native.CommandPolicy{
	"check_ssh":            {},
	"install_host":         {},
	"update_ssh_host":      {},
	"browse_ssh_directory": {},
	"download_ssh_file":    {},
	"stage_ssh_upload":     {},
	"finish_ssh_upload":    {},
	"modify_ssh_file":      {},
	"run_ssh":              {},
	"transfer_ssh":         {},
	"cancel_ssh":           {},
	"open_ssh_terminal":    {},
}

func (module) RegisteredCommands() map[string]native.CommandPolicy {
	return sshCommandPolicies
}

type sshServiceHandle struct {
	svc *sshservice.Service
}

var (
	_ native.ProfileModuleService = (*sshServiceHandle)(nil)
	_ native.CommandObserver      = (*sshServiceHandle)(nil)
)

func (module) OpenModuleService(ctx context.Context, _ string) (native.ModuleService, error) {
	host, _, ok := native.ModuleCallEnvironment(ctx)
	if !ok || host == nil {
		return nil, &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "ssh host is unavailable"}
	}
	svc := sshservice.New(sshservice.Options{
		Context:       ctx,
		ReadSSH:       host.ReadSSHProfile,
		WorkspaceRoot: host.WorkspaceRoot,
		Transfers:     host.Transfers(),
		OpenTerminal: func(callCtx context.Context, launch terminalservice.Launch) (protocol.TerminalInfo, error) {
			raw, ok := native.ServiceFor(host, "terminal")
			if !ok {
				return protocol.TerminalInfo{}, &protocol.Fault{Code: protocol.ErrorCodeNotConfigured, Message: "terminal module is unavailable"}
			}
			starter, ok := raw.(interface {
				StartLaunch(context.Context, terminalservice.Launch) (protocol.TerminalInfo, error)
			})
			if !ok || starter == nil {
				return protocol.TerminalInfo{}, &protocol.Fault{Code: protocol.ErrorCodeNotConfigured, Message: "terminal module is unavailable"}
			}
			return starter.StartLaunch(callCtx, launch)
		},
		Installations: host.HostInstallations(),
		Link:          host.Link,
	})
	return &sshServiceHandle{svc: svc}, nil
}

func (*sshServiceHandle) AllowProfileScope() bool { return true }

func (h *sshServiceHandle) Call(ctx context.Context, caller protocol.NodeID, requestID protocol.RequestID, call protocol.NativeModuleCall) (json.RawMessage, error) {
	host, _, ok := native.ModuleCallEnvironment(ctx)
	if !ok || host == nil {
		return nil, &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "ssh host is unavailable"}
	}
	var data any
	switch call.Action {
	case "check_ssh":
		var payload protocol.CommandCheckSshPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid check_ssh payload"}
		}
		data = &payload
	case "install_host":
		var payload protocol.CommandInstallHostPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid install_host payload"}
		}
		data = &payload
	case "update_ssh_host":
		var payload protocol.CommandUpdateSshHostPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid update_ssh_host payload"}
		}
		data = &payload
	case "browse_ssh_directory":
		var payload protocol.CommandBrowseSshDirectoryPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid browse_ssh_directory payload"}
		}
		data = &payload
	case "download_ssh_file":
		var payload protocol.CommandDownloadSshFilePayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid download_ssh_file payload"}
		}
		data = &payload
	case "stage_ssh_upload":
		var payload protocol.SshUploadSpec
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid stage_ssh_upload payload"}
		}
		data = &payload
	case "finish_ssh_upload":
		var payload protocol.CommandFinishSshUploadPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid finish_ssh_upload payload"}
		}
		data = &payload
	case "modify_ssh_file":
		var payload protocol.CommandModifySshFilePayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid modify_ssh_file payload"}
		}
		data = &payload
	case "run_ssh":
		var payload protocol.CommandRunSshPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid run_ssh payload"}
		}
		data = &payload
	case "transfer_ssh":
		var payload protocol.CommandTransferSshPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid transfer_ssh payload"}
		}
		data = &payload
	case "cancel_ssh":
		var payload protocol.CommandCancelSshPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid cancel_ssh payload"}
		}
		data = &payload
	case "open_ssh_terminal":
		var payload protocol.CommandOpenSshTerminalPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid open_ssh_terminal payload"}
		}
		data = &payload
	default:
		return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "unknown ssh action"}
	}
	req := protocol.Request{
		ID:      requestID,
		Target:  host.LocalNodeID(),
		Command: protocol.Command{Kind: call.Action, Data: data},
	}
	if err := native.AuthorizeCommand(ctx, host, caller, req); err != nil {
		return nil, err
	}
	out, _, err := (module{}).ExecuteCommand(ctx, host, caller, req)
	if err != nil {
		return nil, err
	}
	if out.Data == nil {
		return json.RawMessage(`{}`), nil
	}
	return json.Marshal(out.Data)
}

func (h *sshServiceHandle) Close() error {
	if h == nil || h.svc == nil {
		return nil
	}
	return h.svc.Close()
}

func (h *sshServiceHandle) OnCommandCommitted(command protocol.Command) {
	if h == nil || h.svc == nil {
		return
	}
	if id, ok := sshConfigurationProfileID(command); ok {
		h.svc.Invalidate(id)
	}
}

func sshConfigurationProfileID(command protocol.Command) (protocol.SshID, bool) {
	switch data := command.Data.(type) {
	case *protocol.CommandSaveSshPayload:
		return data.Profile.ID, true
	case protocol.CommandSaveSshPayload:
		return data.Profile.ID, true
	case *protocol.CommandTrustSshPayload:
		return data.Profile, true
	case protocol.CommandTrustSshPayload:
		return data.Profile, true
	case *protocol.CommandRemoveSshPayload:
		return data.Profile, true
	case protocol.CommandRemoveSshPayload:
		return data.Profile, true
	default:
		return protocol.SshID{}, false
	}
}

func (module) ExecuteCommand(ctx context.Context, host native.Host, caller protocol.NodeID, request protocol.Request) (protocol.Output, []protocol.Event, error) {
	raw, ok := native.ServiceFor(host, "ssh")
	if !ok {
		return protocol.Output{}, nil, &protocol.Fault{Code: protocol.ErrorCodeNotConfigured, Message: "ssh module is unavailable"}
	}
	handle, ok := raw.(*sshServiceHandle)
	if !ok || handle == nil || handle.svc == nil {
		return protocol.Output{}, nil, &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "ssh service is unavailable"}
	}
	if input, ok := request.Command.Data.(*protocol.CommandOpenSshTerminalPayload); ok {
		outcome, err := handle.svc.OpenTerminal(ctx, caller, request, *input)
		if opened, valid := outcome.Data.(protocol.TerminalInfo); valid && err == nil {
			if saveErr := host.SaveTerminal(ctx, opened, false); saveErr != nil {
				return protocol.Output{Kind: "ssh_outcome", Data: outcome}, nil, saveErr
			}
		}
		return protocol.Output{Kind: "ssh_outcome", Data: outcome}, nil, err
	}
	output, err := handle.svc.Execute(ctx, caller, request)
	return output, nil, err
}
