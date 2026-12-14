//go:build !sailry_no_terminal

package sshnode

import (
	"context"

	sshservice "github.com/sailry/sailry-code/modules/code/ssh/service"
	terminalservice "github.com/sailry/sailry-code/modules/code/terminal/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func configureTerminal(options *sshservice.Options, host native.Host) {
	options.OpenTerminal = func(callCtx context.Context, launch terminalservice.Launch) (protocol.TerminalInfo, error) {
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
	}
}

func openTerminal(ctx context.Context, host native.Host, svc *sshservice.Service, caller protocol.NodeID, request protocol.Request, input protocol.CommandOpenSshTerminalPayload) (protocol.Output, []protocol.Event, error) {
	outcome, err := svc.OpenTerminal(ctx, caller, request, input)
	if opened, valid := outcome.Data.(protocol.TerminalInfo); valid && err == nil {
		if saveErr := host.SaveTerminal(ctx, opened, false); saveErr != nil {
			return protocol.Output{Kind: "ssh_outcome", Data: outcome}, nil, saveErr
		}
	}
	return protocol.Output{Kind: "ssh_outcome", Data: outcome}, nil, err
}

func registerTerminalCommands(commands map[string]native.CommandPolicy) {
	commands["open_ssh_terminal"] = native.CommandPolicy{}
}
