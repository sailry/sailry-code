package terminalnode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	terminalservice "github.com/sailry/sailry-code/modules/code/terminal/service"
	"github.com/sailry/sailry-harness/sdk/logging"
	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type module struct{}

var (
	_ node.ModuleServiceProvider = module{}
	_ node.CommandHandler        = module{}
)

func Module() node.Module { return module{} }

func (module) ID() string                { return "terminal" }
func (module) ReplacesPlugins() []string { return []string{"terminal"} }
func (module) Catalog() []node.ToolMeta  { return nil }

func (module) ToolsForTurn(context.Context, node.Host, *node.AgentInvocation) ([]node.Tool, error) {
	return nil, nil
}

var terminalCommandPolicies = map[string]node.CommandPolicy{
	"create_terminal":         {},
	"open_tool_terminal":      {},
	"open_terminal":           {},
	"list_terminal_tools":     {},
	"close_terminal":          {},
	"list_terminals":          {},
	"inspect_terminal":        {},
	"claim_terminal":          {},
	"input_terminal":          {},
	"resize_terminal":         {},
	"set_terminal_appearance": {},
	"read_terminal_settings":  {},
	"save_terminal_settings":  {},
	"list_shells":             {},
	"close_ssh_terminal":      {},
	"list_ssh_terminals":      {},
}

func (module) RegisteredCommands() map[string]node.CommandPolicy {
	return terminalCommandPolicies
}

type serviceHandle struct {
	svc *terminalservice.Service
}

var (
	_ node.ModuleService        = (*serviceHandle)(nil)
	_ node.ProfileModuleService = (*serviceHandle)(nil)
	_ node.TopicHandler         = (*serviceHandle)(nil)
	_ node.ProjectRemovalHook   = (*serviceHandle)(nil)
)

func (module) OpenModuleService(ctx context.Context, _ string) (node.ModuleService, error) {
	host, _, ok := node.ModuleCallEnvironment(ctx)
	if !ok || host == nil {
		return nil, &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "terminal host is unavailable"}
	}
	if err := host.RecoverTerminals(ctx); err != nil {
		return nil, err
	}
	svc := terminalservice.New(ctx, host.LocalNodeID(), func(c context.Context, info protocol.TerminalInfo) {
		if err := publishInventory(ctx, c, info, host.SaveTerminal); err != nil {
			logging.Warn("terminal", "inventory_update_failed", logging.ErrorDetail(err))
		}
	})
	return &serviceHandle{svc: svc}, nil
}

// A terminal outlives its launch request, but inventory notifications must
// stop with the module. The Node no longer admits writes during shutdown.
func publishInventory(lifetime, launch context.Context, info protocol.TerminalInfo, save func(context.Context, protocol.TerminalInfo, bool) error) error {
	if lifetime.Err() != nil {
		return nil
	}
	err := save(launch, info, true)
	var fault *protocol.Fault
	if lifetime.Err() != nil && errors.As(err, &fault) && fault.Code == protocol.ErrorCodeUnavailable {
		return nil
	}
	return err
}

func (*serviceHandle) AllowProfileScope() bool { return true }

func (h *serviceHandle) Call(ctx context.Context, caller protocol.NodeID, requestID protocol.RequestID, call protocol.NativeModuleCall) (json.RawMessage, error) {
	host, _, ok := node.ModuleCallEnvironment(ctx)
	if !ok || host == nil {
		return nil, &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "terminal host is unavailable"}
	}
	var data any
	switch call.Action {
	case "read_terminal_settings", "list_shells":
	case "save_terminal_settings":
		var payload protocol.TerminalSettings
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid terminal settings payload"}
		}
		data = &payload
	case "create_terminal":
		var payload protocol.TerminalLaunch
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid create_terminal payload"}
		}
		data = &payload
	case "open_tool_terminal":
		var payload protocol.CommandOpenToolTerminalPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid open_tool_terminal payload"}
		}
		data = &payload
	case "open_terminal":
		var payload protocol.CommandOpenTerminalPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid open_terminal payload"}
		}
		data = &payload
	case "list_terminal_tools":
		var payload protocol.CommandListTerminalToolsPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid list_terminal_tools payload"}
		}
		data = &payload
	case "list_terminals":
		var payload protocol.CommandListTerminalsPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid list_terminals payload"}
		}
		data = &payload
	case "list_ssh_terminals":
		var payload protocol.CommandListSshTerminalsPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid list_ssh_terminals payload"}
		}
		data = &payload
	case "inspect_terminal":
		var payload protocol.CommandInspectTerminalPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid inspect_terminal payload"}
		}
		data = &payload
	case "claim_terminal":
		var payload protocol.CommandClaimTerminalPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid claim_terminal payload"}
		}
		data = &payload
	case "input_terminal":
		var payload protocol.CommandInputTerminalPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid input_terminal payload"}
		}
		data = &payload
	case "resize_terminal":
		var payload protocol.CommandResizeTerminalPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid resize_terminal payload"}
		}
		data = &payload
	case "set_terminal_appearance":
		var payload protocol.CommandSetTerminalAppearancePayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid set_terminal_appearance payload"}
		}
		data = &payload
	case "close_terminal":
		var payload protocol.CommandCloseTerminalPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid close_terminal payload"}
		}
		data = &payload
	case "close_ssh_terminal":
		var payload protocol.CommandCloseSshTerminalPayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid close_ssh_terminal payload"}
		}
		data = &payload
	default:
		return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "unknown terminal action"}
	}
	req := protocol.Request{
		ID:      requestID,
		Target:  host.LocalNodeID(),
		Command: protocol.Command{Kind: call.Action, Data: data},
	}
	if err := node.AuthorizeCommand(ctx, host, caller, req); err != nil {
		return nil, err
	}
	out, _, err := (module{}).ExecuteCommand(ctx, host, caller, req)
	if err != nil {
		return nil, err
	}
	if out.Data == nil {
		return json.RawMessage(`{}`), nil
	}
	raw, err := json.Marshal(out.Data)
	if err != nil {
		return nil, err
	}
	// Wrap non-object JSON arrays (e.g. list_shells / list_terminals) in an object
	// for uniform CallModule object responses when needed, or return raw JSON directly.
	return raw, nil
}

func (h *serviceHandle) Close() error {
	if h == nil || h.svc == nil {
		return nil
	}
	return h.svc.Close()
}

func (h *serviceHandle) StartLaunch(ctx context.Context, launch terminalservice.Launch) (protocol.TerminalInfo, error) {
	return h.svc.StartLaunch(ctx, launch)
}

func (h *serviceHandle) RegisteredTopics() []string { return []string{"terminal"} }

func (h *serviceHandle) SubscribeTopic(_ context.Context, _ protocol.NodeID, topic protocol.Topic) (node.Subscription, error) {
	id, err := terminalTopicID(topic)
	if err != nil {
		return nil, err
	}
	return h.svc.Subscribe(id)
}

func terminalTopicID(topic protocol.Topic) (protocol.TerminalID, error) {
	switch id := topic.Data.(type) {
	case protocol.TerminalID:
		return id, nil
	case *protocol.TerminalID:
		if id != nil {
			return *id, nil
		}
	}
	return protocol.TerminalID{}, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "terminal subscription requires a terminal"}
}

func (h *serviceHandle) BeforeProjectRemoved(_ context.Context, plan node.ProjectRemoval) (bool, error) {
	closed := false
	for _, terminal := range plan.Terminals {
		_, err := h.svc.CloseTerminal(terminal.Worktree, terminal.ID)
		var failure *protocol.Fault
		if errors.As(err, &failure) && failure.Code == protocol.ErrorCodeNotFound {
			continue
		}
		if err != nil {
			if closed && failure != nil {
				marked := *failure
				marked.Details = &protocol.FaultDetails{Kind: "project_removal", Data: protocol.FaultDetailsProjectRemovalPayload{TerminalsMayBeClosed: true}}
				return closed, &marked
			}
			return closed, err
		}
		closed = true
	}
	return closed, nil
}

func (module) ExecuteCommand(ctx context.Context, host node.Host, caller protocol.NodeID, request protocol.Request) (protocol.Output, []protocol.Event, error) {
	raw, ok := node.ServiceFor(host, "terminal")
	if !ok {
		return protocol.Output{}, nil, &protocol.Fault{Code: protocol.ErrorCodeNotConfigured, Message: "terminal module is unavailable"}
	}
	handle, ok := raw.(*serviceHandle)
	if !ok || handle == nil || handle.svc == nil {
		return protocol.Output{}, nil, &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "terminal service is unavailable"}
	}
	service := handle.svc
	switch request.Command.Kind {
	case "read_terminal_settings":
		settings, err := host.ReadTerminalSettings(ctx)
		return protocol.Output{Kind: "terminal_settings", Data: settings}, nil, err
	case "list_shells":
		var distributions []protocol.WslDistribution
		if runtime.GOOS == "windows" {
			var err error
			if distributions, err = host.ListWSLDistributions(ctx, host.TerminalEnvironment()); err != nil {
				return protocol.Output{}, nil, err
			}
		}
		return protocol.Output{Kind: "shells", Data: service.Shells(host.TerminalEnvironment(), distributions)}, nil, nil
	}
	var info protocol.TerminalInfo
	var err error
	switch input := request.Command.Data.(type) {
	case *protocol.TerminalSettings:
		saved, err := host.SaveTerminalSettings(ctx, *input)
		return protocol.Output{Kind: "terminal_settings", Data: saved}, nil, err
	case *protocol.TerminalLaunch:
		if info, err = startTerminal(ctx, host, service, terminalservice.Launch{ID: protocol.TerminalID(request.ID), Caller: caller, Worktree: input.Worktree, Access: input.Access, Viewport: input.Viewport, Appearance: input.Appearance}); err != nil {
			return protocol.Output{}, nil, err
		}
	case *protocol.CommandListTerminalToolsPayload:
		root, err := host.WorkspaceRoot(ctx, input.Worktree, false)
		if err != nil {
			return protocol.Output{}, nil, err
		}
		settings, err := host.ReadTerminalSettings(ctx)
		if err != nil {
			return protocol.Output{}, nil, err
		}
		return protocol.Output{Kind: "terminal_tools", Data: service.Tools(root, service.Environment(host.TerminalEnvironment(), settings))}, nil, nil
	case *protocol.CommandListSshTerminalsPayload:
		values, err := host.ListSSHTerminals(ctx, input.Profile, caller)
		return protocol.Output{Kind: "terminals", Data: values}, nil, err
	case *protocol.CommandCloseSshTerminalPayload:
		info, err = service.CloseTerminal(nil, input.Terminal)
	case *protocol.CommandListTerminalsPayload:
		values, err := host.ListWorktreeTerminals(ctx, input.Worktree)
		return protocol.Output{Kind: "terminals", Data: values}, nil, err
	case *protocol.CommandOpenToolTerminalPayload:
		if info, err = startTerminal(ctx, host, service, terminalservice.Launch{ID: protocol.TerminalID(request.ID), Caller: caller, Worktree: input.Launch.Worktree, Tool: &input.Tool, Access: input.Launch.Access, Viewport: input.Launch.Viewport, Appearance: input.Launch.Appearance}); err != nil {
			return protocol.Output{}, nil, err
		}
	case *protocol.CommandOpenTerminalPayload:
		info, err = service.Info(input.Terminal)
	case *protocol.CommandInspectTerminalPayload:
		snapshot, err := service.Snapshot(input.Terminal)
		return protocol.Output{Kind: "terminal_snapshot", Data: snapshot}, nil, err
	case *protocol.CommandClaimTerminalPayload:
		info, err = service.Claim(caller, input.Terminal, input.ExpectedRevision)
	case *protocol.CommandInputTerminalPayload:
		info, err = service.Input(caller, *input)
		return protocol.Output{Kind: "terminal_input", Data: protocol.OutputTerminalInputPayload{Terminal: info.ID}}, nil, err
	case *protocol.CommandResizeTerminalPayload:
		info, err = service.Resize(caller, *input)
	case *protocol.CommandSetTerminalAppearancePayload:
		info, err = service.Appearance(caller, *input)
	case *protocol.CommandCloseTerminalPayload:
		info, err = service.CloseTerminal(&input.Worktree, input.Terminal)
	default:
		return protocol.Output{}, nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "terminal command is invalid"}
	}
	if err != nil {
		return protocol.Output{}, nil, err
	}
	if err := host.SaveTerminal(ctx, info, false); err != nil {
		return protocol.Output{Kind: "terminal", Data: info}, nil, err
	}
	return protocol.Output{Kind: "terminal", Data: info}, nil, nil
}

func startTerminal(ctx context.Context, host node.Host, service *terminalservice.Service, launch terminalservice.Launch) (protocol.TerminalInfo, error) {
	var root string
	var err error
	if launch.Worktree == (protocol.WorktreeID{}) {
		if launch.Access == protocol.ProcessAccessWorkspace {
			return protocol.TerminalInfo{}, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "workspace terminal requires a worktree"}
		}
		root, err = os.UserHomeDir()
		if err != nil || !filepath.IsAbs(root) {
			root, err = os.Getwd()
			if err != nil || !filepath.IsAbs(root) {
				root = string(filepath.Separator)
				err = nil
			}
		}
	} else {
		root, err = host.WorkspaceRoot(ctx, launch.Worktree, false)
		if err != nil {
			return protocol.TerminalInfo{}, err
		}
	}
	if launch.Settings, err = host.ReadTerminalSettings(ctx); err != nil {
		return protocol.TerminalInfo{}, err
	}
	launch.Root, launch.Environment, launch.Sandbox = root, host.TerminalEnvironment(), host.SandboxTerminal
	return service.StartLaunch(ctx, launch)
}
