package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func executorState(services view.Services, node protocol.NodeID, name string) view.NodeAvailability {
	if node == (protocol.NodeID{}) || node == services.Node || services.NodeAvailability == nil {
		return view.NodeAvailability{Online: true}
	}
	state := services.NodeAvailability(node)
	if name != "" {
		state.Label = name
	}
	if strings.TrimSpace(state.Label) == "" {
		short := node.String()
		if len(short) > 8 {
			short = short[:8]
		}
		state.Label = short
	}
	return state
}

func (p *workbench) canViewProcess(c *ui.Context, node protocol.NodeID, name string) bool {
	state := executorState(p.services, node, name)
	if state.Online {
		return true
	}
	key := "assistant_process_offline"
	if state.Removed {
		key = "assistant_process_removed"
	}
	if c != nil {
		kit.Toast(c, kit.Failed, i18n.T(c, key, "name", state.Label))
	} else if p.services.Post != nil {
		p.services.Post(func(postCtx *ui.Context) {
			if postCtx != nil {
				kit.Toast(postCtx, kit.Failed, i18n.T(postCtx, key, "name", state.Label))
			}
		})
	}
	return false
}

func (p *workbench) dispatchUnavailable(node protocol.NodeID, name string, done func(error)) bool {
	state := executorState(p.services, node, name)
	if state.Online {
		return false
	}
	key := "assistant_dispatch_offline"
	if state.Removed {
		key = "assistant_dispatch_removed"
	}
	fallback := fmt.Sprintf("executor %q is unavailable", state.Label)
	if p.services.Post != nil && p.services.Post(func(c *ui.Context) {
		message := fallback
		if c != nil {
			message = i18n.T(c, key, "name", state.Label)
		}
		if done != nil {
			done(&protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: message})
		} else if c != nil {
			kit.Toast(c, kit.Failed, message)
		}
	}) {
		return true
	}
	if done != nil {
		done(&protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: fallback})
	}
	return true
}
