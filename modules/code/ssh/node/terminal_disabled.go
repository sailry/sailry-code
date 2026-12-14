//go:build sailry_no_terminal

package sshnode

import (
	"context"

	sshservice "github.com/sailry/sailry-code/modules/code/ssh/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func configureTerminal(*sshservice.Options, native.Host) {}

func openTerminal(context.Context, native.Host, *sshservice.Service, protocol.NodeID, protocol.Request, protocol.CommandOpenSshTerminalPayload) (protocol.Output, []protocol.Event, error) {
	return protocol.Output{}, nil, &protocol.Fault{Code: protocol.ErrorCodeNotConfigured, Message: "terminal module is unavailable"}
}

func registerTerminalCommands(commands map[string]native.CommandPolicy) {

}
