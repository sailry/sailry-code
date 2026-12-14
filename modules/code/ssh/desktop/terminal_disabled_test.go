package desktop

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestSSHFileInventoryWithoutTerminal(t *testing.T) {
	prof := protocol.SshProfile{ID: protocol.NewSshID(), Revision: 1}
	services := view.Services{
		Async: func(f func()) bool { f(); return true },
		Post:  func(f func(*ui.Context)) bool { f(nil); return true },
		Prepare: func(cmd protocol.Command) protocol.Request {
			return protocol.Request{ID: protocol.NewRequestID(), Command: cmd}
		},
		Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
			switch req.Command.Kind {
			case "list_ssh":
				return protocol.Output{Kind: "ssh_profiles", Data: []protocol.SshProfile{prof}}, nil
			case "read_project_catalog":
				return protocol.Output{Kind: "project_catalog", Data: protocol.ProjectsCatalog{}}, nil
			default:
				t.Fatalf("unexpected SSH inventory request %q", req.Command.Kind)
				return protocol.Output{}, nil
			}
		},
	}
	p := newSSHPage(t.Context(), services, nil, newSSHSidebar())
	defer p.close()
	p.refresh(nil)
	b := newSFTPBrowser(prof)
	p.browsers[prof.ID] = b
	p.focusConnectedProfile(prof.ID)
	p.refresh(nil)
	if p.activeBrowser() != b || b.isClosed() || p.slots().Tabs != nil || p.slots().Header != nil {
		t.Fatal("refresh dropped SSH file state or exposed terminal controls")
	}
	prof.Revision++
	p.refresh(nil)
	if p.activeBrowser() != nil || !b.isClosed() || p.connectedProfileSet()[prof.ID] {
		t.Fatal("stale SSH connection retained after a profile change")
	}
}
