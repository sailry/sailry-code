package service

import (
	"context"

	terminalservice "github.com/sailry/sailry-code/modules/code/terminal/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type Options struct {
	Context       context.Context
	ReadSSH       func(context.Context, protocol.SshID, uint64) (protocol.SshProfile, protocol.SshCredential, error)
	WorkspaceRoot func(context.Context, protocol.WorktreeID, bool) (string, error)
	Transfers     *node.Transfers
	OpenTerminal  func(context.Context, terminalservice.Launch) (protocol.TerminalInfo, error)
	Installations *node.HostInstallations
	Link          func() *node.Link
}

type Service struct {
	options   Options
	pool      *sshBrowsePool
	transfers Transfers
}

func New(options Options) *Service {
	return &Service{options: options, pool: newSSHBrowsePool(nil), transfers: Transfers{options.Transfers}}
}

func (service *Service) Execute(ctx context.Context, caller protocol.NodeID, request protocol.Request) (protocol.Output, error) {
	if handled, output, err := service.dispatchSSHResource(ctx, caller, request); handled {
		return output, err
	}
	return service.runHost(ctx, caller, request)
}

func (service *Service) Invalidate(id protocol.SshID) { service.pool.invalidate(id) }

func (service *Service) Close() error { return service.pool.close() }

func (service *Service) readSSH(ctx context.Context, id protocol.SshID, revision uint64) (protocol.SshProfile, protocol.SshCredential, error) {
	return service.options.ReadSSH(ctx, id, revision)
}
