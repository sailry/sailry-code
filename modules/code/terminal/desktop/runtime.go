package desktop

import (
	"context"
	"slices"
	"strings"
	"time"

	myterminal "github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/codecmd"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

var terminalViewport = protocol.TerminalViewport{Columns: 80, Rows: 24}

type terminalPlacement uint8

const (
	terminalPanel terminalPlacement = iota
	terminalWorkspace
)

type terminalPaste struct {
	terminal string
	data     transfer.Data
}

type liveTerminal struct {
	owner        *native.TerminalNodeHost
	conn         *terminalConn
	terminal     *myterminal.Terminal
	cancel       context.CancelFunc
	reading      bool
	failed       bool
	closing      bool
	claiming     bool
	claimed      uint64
	claimRequest *protocol.Request
	query        string
	find         bool
	selected     int
}

type terminalRuntime struct {
	host            native.TerminalRuntimeHost
	live            map[string]*liveTerminal
	pending         map[string]bool
	nodes           map[string]protocol.NodeID
	paned           map[string]bool
	appearance      protocol.TerminalAppearance
	display         native.TerminalDisplay
	focus           string
	paste           *terminalPaste
	settingsByNode  map[protocol.NodeID]*terminalSettingsState
	settingsShown   protocol.NodeID
	settingsVisible bool
}

func mountRuntime(host native.TerminalRuntimeHost) native.TerminalRuntimeBinding {
	rt := &terminalRuntime{
		host:       host,
		live:       map[string]*liveTerminal{},
		pending:    map[string]bool{},
		nodes:      map[string]protocol.NodeID{},
		paned:      map[string]bool{},
		appearance: protocol.TerminalAppearance{ColorScheme: protocol.TerminalColorSchemeLight},
		display:    host.Display(),
	}
	host.App.Panel.TerminalActions = &native.PanelTerminalActions{
		Create: rt.createPanelTerminal,
		View:   rt.terminalView,
		Pane:   rt.terminalPane,
		Close:  rt.closeLiveTerminal,
		Search: rt.searchLiveTerminal,
		Folder: rt.terminalFolder,
		Split:  rt.splitLiveTerminal,
		Beside: rt.terminalBeside,
	}
	actions := host.App.Sidebar.Actions
	actions.NewTerminal = func(project *native.TerminalProject) { rt.newProjectTerminal(project, "") }
	actions.Terminals = rt.sidebarTerminals
	if host.App.HasWorkspacePane(native.TerminalPaneKind) {
		actions.TerminalPane = native.TerminalPaneKind
	}
	actions.OpenTerminal = func(id string) {
		rt.showWorkspaceTerminal(id)
		host.App.KeepWorkspaceTerminal(id)
	}
	actions.CloseTerminal = rt.closeLiveTerminal

	return native.TerminalRuntimeBinding{
		Frame:                 rt.frame,
		Close:                 rt.closeAll,
		DetachNode:            rt.detachNode,
		OpenProjectTerminal:   rt.newProjectTerminal,
		OpenLiveTerminal:      rt.openLiveTerminalByID,
		ShowWorkspaceTerminal: rt.showWorkspaceTerminal,
		CloseTerminal:         rt.closeLiveTerminal,
		ProjectTerminals:      rt.projectTerminals,
		LiveTerminalInfo:      rt.liveTerminalInfoID,
		MountEmbedded:         rt.mountEmbedded,
	}
}

func (rt *terminalRuntime) frame(c *ui.Context) {
	rt.settingsFrame()
	rt.terminalsFrame(c)
}

func (rt *terminalRuntime) closeAll() {
	for id := range rt.live {
		rt.releaseLiveTerminal(id)
	}
}

func (rt *terminalRuntime) terminalOwner(id protocol.TerminalID) (*native.TerminalNodeHost, protocol.TerminalInfo, bool) {
	for _, owner := range rt.host.Owners() {
		for _, info := range owner.Terminals() {
			if info.ID == id {
				return owner, info, true
			}
		}
	}
	return nil, protocol.TerminalInfo{}, false
}

func (rt *terminalRuntime) openLiveTerminalByID(ownerID protocol.NodeID, info protocol.TerminalInfo) {
	owner := rt.host.Owner(ownerID)
	if owner == nil {
		return
	}
	id := info.ID.String()
	if existing := rt.live[id]; existing != nil {
		return
	}
	state := &liveTerminal{owner: owner, reading: true}
	rt.live[id] = state
	rt.pending[id] = true
	rt.attachLiveTerminal(state, info)
}

func (rt *terminalRuntime) attachLiveTerminal(state *liveTerminal, info protocol.TerminalInfo) {
	owner := state.owner
	local := rt.host.Local()
	id := info.ID.String()
	display := rt.display
	ctx, cancel := context.WithCancel(owner.Context)
	state.cancel = cancel
	if !owner.Async(func() {
		stream, err := owner.SubscribeTopic(ctx, protocol.Topic{Kind: "terminal", Data: info.ID})
		var terminal *myterminal.Terminal
		var connection *terminalConn
		if err == nil {
			connection = &terminalConn{
				owner: owner, ctx: ctx, cancel: cancel, stream: stream,
				ready: make(chan struct{}), info: info, self: owner.ControllerID(),
			}
			options := terminalOptions(connection, display)
			options.OnClear = func(myterminal.Clear) bool { connection.clearScreen(); return true }
			options.OnPaste = func(data transfer.Data) bool { return rt.holdTerminalPaste(id, data) }
			terminal, err = myterminal.New(options)
			if err == nil {
				connection.terminal = terminal
				close(connection.ready)
				context.AfterFunc(ctx, func() { _ = terminal.Close() })
			} else {
				_ = connection.Close()
			}
		} else {
			cancel()
		}
		local.Enqueue(func(c *ui.Context) {
			if rt.live[id] != state {
				if connection != nil {
					_ = connection.Close()
				}
				return
			}
			state.reading = false
			if err != nil {
				state.failed = true
				local.ReportKeys(c, err, "workspace_action_failed", "workspace_changed", "workspace_action_unknown")
				return
			}
			state.conn, state.terminal = connection, terminal
			if rt.display != display {
				terminal.SetFont(terminalFont(rt.display))
			}
		})
	}) {
		cancel()
		state.reading, state.failed = false, true
	}
}

func (rt *terminalRuntime) releaseLiveTerminal(id string) {
	state := rt.live[id]
	if state == nil {
		return
	}
	delete(rt.live, id)
	if state.cancel != nil {
		state.cancel()
	}
	if state.conn != nil {
		_ = state.conn.Close()
	}
	if state.terminal != nil {
		_ = state.terminal.Close()
	}
}

func (rt *terminalRuntime) detachNode(nodeID protocol.NodeID) {
	for id, state := range rt.live {
		if state.owner != nil && state.owner.ID == nodeID {
			rt.nodes[id] = nodeID
			delete(rt.pending, id)
			rt.releaseLiveTerminal(id)
		}
	}
}

func (rt *terminalRuntime) terminalView(c *ui.Context, id string) {
	if rt.paned[id] {
		return
	}
	rt.terminalScreen(c, id)
}

func (rt *terminalRuntime) terminalPane(c *ui.Context, id string) {
	rt.paned[id] = true
	rt.terminalScreen(c, id)
}

func (rt *terminalRuntime) terminalScreen(c *ui.Context, id string) {
	state := rt.live[id]
	if state == nil {
		terminalID, err := protocol.ParseTerminalID(id)
		if err == nil {
			if owner, info, exists := rt.terminalOwner(terminalID); exists && info.Status.Kind != "closed" {
				state = &liveTerminal{owner: owner, reading: true}
				rt.live[id] = state
				rt.attachLiveTerminal(state, info)
			}
		}
	}
	if state != nil && state.reading {
		ui.Row(c.Key("attaching")).Fill().Center().Children(func() { kit.Loader(c, 20) })
		return
	}
	if state == nil || state.failed || state.terminal == nil {
		props := kit.ResultProps{Icon: icons.Terminal, Title: i18n.T(c, "unavailable")}
		if state != nil && state.failed {
			props.Extra = func() {
				kit.Secondary(c.Key("terminal-retry"), i18n.T(c, "chat_retry")).OnClick(func() { rt.retryLiveTerminal(id, state) })
			}
		}
		kit.Result(c, props).Grow(1).Justify(ui.Center)
		return
	}
	screen := myterminal.View(c, state.terminal).Grow(1).MinHeight(0).FillWidth()
	if rt.focus == id {
		screen.Focus()
		rt.focus = ""
	}
	rt.terminalControl(c, id, state)
	rt.terminalPasteDialog(c, id, state)
}

func (rt *terminalRuntime) retryLiveTerminal(id string, state *liveTerminal) {
	terminalID, err := protocol.ParseTerminalID(id)
	if err != nil || rt.live[id] != state || !state.failed || state.reading {
		return
	}
	owner, info, exists := rt.terminalOwner(terminalID)
	if !exists || info.Status.Kind == "closed" {
		if local := rt.host.Local(); local != nil && local.Report != nil {
			local.Report(&protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "terminal is unavailable"})
		}
		return
	}
	state.owner, state.failed, state.reading = owner, false, true
	rt.attachLiveTerminal(state, info)
}

func (rt *terminalRuntime) terminalControl(c *ui.Context, id string, state *liveTerminal) {
	info := state.conn.current()
	if state.conn.controlling() || info.Status.Kind != "running" || info.Ssh != nil {
		return
	}
	if info.Owner == nil {
		if !state.claiming && state.claimed != info.Revision {
			rt.claimLiveTerminal(id, state)
		}
		return
	}
	palette := theme.Of(c)
	ui.Column(c.Key("terminal-control")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Center().Background(palette.Background.Alpha(0.9)).Children(func() {
		kit.Result(c, kit.ResultProps{Icon: icons.Terminal, Title: i18n.T(c, "terminal_other_controller"), Extra: func() {
			takeLabel := i18n.T(c, "terminal_take_control")
			kit.Primary(c.Key("terminal-take-control"), takeLabel, state.claiming).OnClick(func() { rt.claimLiveTerminal(id, state) }).Children(func() {
				ui.Text(c, takeLabel).FontSize(kit.RowFont)
			})
		}})
	})
}

func (rt *terminalRuntime) claimLiveTerminal(id string, state *liveTerminal) {
	connection := state.conn
	if connection == nil || state.claiming {
		return
	}
	info := connection.current()
	state.claiming, state.claimed = true, info.Revision
	request := state.claimRequest
	if request == nil {
		claim := state.owner.Prepare(codecmd.MustCommand("terminal", "claim_terminal", false, protocol.CommandClaimTerminalPayload{
			Terminal: info.ID, ExpectedRevision: info.Revision,
		}))
		request = &claim
	}
	local := rt.host.Local()
	if !state.owner.Async(func() {
		output, err := state.owner.Settle(connection.ctx, *request)
		claimed, valid := codecmd.Decode[protocol.TerminalInfo](output)
		if err == nil && valid {
			connection.claimed(claimed)
		}
		local.Enqueue(func(c *ui.Context) {
			state.claiming = false
			if rt.live[id] != state || state.conn != connection || connection.ctx.Err() != nil {
				return
			}
			state.claimRequest = nil
			if native.MutationRetained(err) {
				state.claimRequest = request
			}
			local.ReportKeys(c, err, "workspace_action_failed", "workspace_changed", "workspace_action_unknown")
			if err == nil {
				rt.focus = id
			}
		})
	}) {
		state.claiming = false
	}
}

func (rt *terminalRuntime) closeLiveTerminal(id string) {
	terminalID, err := protocol.ParseTerminalID(id)
	if err != nil {
		rt.dropTerminalTab(id)
		return
	}
	owner, info, exists := rt.terminalOwner(terminalID)
	if state := rt.live[id]; state != nil && state.conn != nil {
		owner, info, exists = state.owner, state.conn.current(), true
	}
	if !exists {
		if state := rt.live[id]; rt.pending[id] && state != nil {
			state.closing = true
		} else if !rt.pending[id] {
			rt.dropTerminalTab(id)
		}
		return
	}
	var command protocol.Command
	switch {
	case info.Ssh != nil:
		command = codecmd.MustCommand("terminal", "close_ssh_terminal", false, protocol.CommandCloseSshTerminalPayload{Terminal: info.ID})
	case info.Worktree != nil:
		command = codecmd.MustCommand("terminal", "close_terminal", false, protocol.CommandCloseTerminalPayload{Worktree: *info.Worktree, Terminal: info.ID})
	default:
		command = codecmd.MustCommand("terminal", "close_terminal", false, protocol.CommandCloseTerminalPayload{Terminal: info.ID})
	}
	rt.closeTerminalCommand(owner, id, command, nil)
}

func (rt *terminalRuntime) closeTerminalCommand(owner *native.TerminalNodeHost, id string, command protocol.Command, onError func()) {
	local := rt.host.Local()
	owner.ExecuteScoped("terminal-close/"+id, command, func(c *ui.Context, _ protocol.Output, err error) {
		if err == nil || rt.host.FaultCode(err) == protocol.ErrorCodeNotFound {
			rt.dropTerminalTab(id)
			return
		}
		rt.host.App.CancelTerminalClose(id)
		local.ReportKeys(c, err, "workspace_action_failed", "workspace_changed", "workspace_action_unknown")
		if onError != nil {
			onError()
		}
	})
}

func (rt *terminalRuntime) searchLiveTerminal(id, query string, find bool, selected int) (int, int) {
	state := rt.live[id]
	if state == nil || state.terminal == nil {
		return 0, 0
	}
	if !find {
		query = ""
	}
	if state.query != query || state.find != find {
		state.terminal.Search(query)
		state.query, state.find = query, find
	} else if total := state.terminal.SearchStatus().Total; total > 0 && selected != state.selected {
		if selected == (state.selected+1)%total {
			state.terminal.SearchNext()
		} else {
			state.terminal.SearchPrevious()
		}
	}
	status := state.terminal.SearchStatus()
	state.selected = max(status.Selected-1, 0)
	return status.Total, state.selected
}

func (rt *terminalRuntime) createPanelTerminal() {
	owner, worktree, _ := rt.host.SelectedWorktree()
	if rt.host.App.Page != native.ConversationPage {
		owner = rt.host.Local()
		worktree = protocol.WorktreeID{}
	}
	rt.createLiveTerminal(owner, worktree, protocol.ProcessAccessUnrestricted, terminalPanel)
}

func (rt *terminalRuntime) createLiveTerminal(owner *native.TerminalNodeHost, worktree protocol.WorktreeID, access protocol.ProcessAccess, placement terminalPlacement) (string, bool) {
	allowUnscoped := placement == terminalPanel && rt.host.App.Page != native.ConversationPage
	if owner == nil || !owner.Connected() || (worktree == (protocol.WorktreeID{}) && !allowUnscoped) {
		rt.terminalUnavailable()
		return "", false
	}
	request := owner.Prepare(codecmd.MustCommand("terminal", "create_terminal", false, protocol.TerminalLaunch{
		Worktree: worktree, Access: access, Viewport: terminalViewport, Appearance: rt.appearance,
	}))
	id := protocol.TerminalID(request.ID).String()
	state := &liveTerminal{owner: owner, reading: true}
	rt.live[id] = state
	rt.pending[id], rt.focus = true, id
	rt.nodes[id] = owner.ID
	if placement == terminalWorkspace && !rt.host.App.HasWorkspacePane(native.TerminalPaneKind) {
		placement = terminalPanel
	}
	if placement == terminalWorkspace {
		rt.host.App.OpenWorkspaceTerminal(id, "")
	} else {
		rt.host.App.RevealPanel()
		rt.host.App.Panel.Show(native.PanelTab{Kind: native.Terminal, ID: id})
	}
	local := rt.host.Local()
	if !owner.Async(func() {
		output, err := owner.Execute(owner.Context, request)
		local.Enqueue(func(c *ui.Context) {
			if rt.live[id] != state {
				return
			}
			info, valid := codecmd.Decode[protocol.TerminalInfo](output)
			if err == nil && !valid {
				err = &protocol.Fault{Code: protocol.ErrorCodeInternal, Message: "terminal creation returned no terminal"}
			}
			if err != nil {
				rt.dropTerminalTab(id)
				local.ReportKeys(c, err, "workspace_action_failed", "workspace_changed", "workspace_action_unknown")
				return
			}
			if state.closing {
				command := codecmd.MustCommand("terminal", "close_terminal", false, protocol.CommandCloseTerminalPayload{Worktree: worktree, Terminal: info.ID})
				rt.closeTerminalCommand(owner, id, command, func() {
					state.closing = false
					if rt.live[id] == state {
						rt.attachLiveTerminal(state, info)
					}
				})
				return
			}
			rt.attachLiveTerminal(state, info)
		})
	}) {
		rt.dropTerminalTab(id)
		return "", false
	}
	return id, true
}

func (rt *terminalRuntime) terminalUnavailable() {
	if local := rt.host.Local(); local != nil {
		local.Enqueue(func(c *ui.Context) { kit.Toast(c, kit.Failed, i18n.T(c, "terminal_unavailable")) })
	}
}

func (rt *terminalRuntime) terminalBeside(session string) func() (string, bool) {
	app := rt.host.App
	if session == "" || app.FocusedConversation() != session || app.Sidebar.Selected != session {
		return nil
	}
	owner, worktree, ok := rt.host.SelectedWorktree()
	if !ok || owner == nil || !owner.Connected() || worktree == (protocol.WorktreeID{}) {
		return nil
	}
	return func() (string, bool) {
		// This is the user-facing New terminal action, just like the project
		// menu. Only the destination differs; it is not an agent shell.
		return rt.createLiveTerminal(owner, worktree, protocol.ProcessAccessUnrestricted, terminalWorkspace)
	}
}

func (rt *terminalRuntime) splitLiveTerminal(id string) (string, bool) {
	if _, err := protocol.ParseTerminalID(id); err != nil {
		return "", false
	}
	owner, info, exists := rt.liveTerminalInfo(id)
	if !exists || info.Worktree == nil {
		rt.terminalUnavailable()
		return "", false
	}
	access := protocol.ProcessAccessWorkspace
	if info.Access != nil {
		access = *info.Access
	}
	return rt.createLiveTerminal(owner, *info.Worktree, access, terminalWorkspace)
}

func (rt *terminalRuntime) liveTerminalInfo(id string) (*native.TerminalNodeHost, protocol.TerminalInfo, bool) {
	state := rt.live[id]
	if state != nil && state.conn != nil {
		return state.owner, state.conn.current(), true
	}
	if terminalID, err := protocol.ParseTerminalID(id); err == nil {
		if owner, info, exists := rt.terminalOwner(terminalID); exists {
			return owner, info, true
		}
	}
	if state != nil {
		return state.owner, protocol.TerminalInfo{}, false
	}
	return nil, protocol.TerminalInfo{}, false
}

func (rt *terminalRuntime) liveTerminalInfoID(id string) (protocol.NodeID, protocol.TerminalInfo, bool) {
	owner, info, ok := rt.liveTerminalInfo(id)
	if !ok || owner == nil {
		return protocol.NodeID{}, protocol.TerminalInfo{}, false
	}
	return owner.ID, info, true
}

func (rt *terminalRuntime) terminalFolder(id string) (string, bool) {
	if state := rt.live[id]; state != nil && state.conn != nil {
		info := state.conn.current()
		return derefString(info.Directory), info.Directory != nil
	}
	terminalID, err := protocol.ParseTerminalID(id)
	if err != nil {
		return "", false
	}
	_, info, exists := rt.terminalOwner(terminalID)
	return derefString(info.Directory), exists && info.Directory != nil
}

func (rt *terminalRuntime) showLiveTerminal(id string) {
	terminalID, err := protocol.ParseTerminalID(id)
	if err != nil {
		return
	}
	if _, info, exists := rt.terminalOwner(terminalID); !exists || info.Status.Kind == "closed" {
		if local := rt.host.Local(); local != nil {
			local.Enqueue(func(c *ui.Context) { kit.Toast(c, kit.Conflict, i18n.T(c, "workspace_changed")) })
		}
		return
	}
	rt.focus = id
	rt.host.App.DropWorkspaceTerminal(id)
	rt.host.App.RevealConversationPanel()
	rt.host.App.Panel.Show(native.PanelTab{Kind: native.Terminal, ID: id})
}

func (rt *terminalRuntime) showWorkspaceTerminal(id string) {
	if !rt.host.App.HasWorkspacePane(native.TerminalPaneKind) {
		rt.showLiveTerminal(id)
		return
	}
	terminalID, err := protocol.ParseTerminalID(id)
	if err != nil {
		return
	}
	_, info, exists := rt.terminalOwner(terminalID)
	if !exists || info.Status.Kind == "closed" {
		if local := rt.host.Local(); local != nil {
			local.Enqueue(func(c *ui.Context) { kit.Toast(c, kit.Conflict, i18n.T(c, "workspace_changed")) })
		}
		return
	}
	rt.focus = id
	rt.host.App.TakePanelTab(native.PanelTab{Kind: native.Terminal, ID: id})
	rt.host.App.OpenWorkspaceTerminal(id, derefString(info.Title))
}

func (rt *terminalRuntime) newProjectTerminal(project *native.TerminalProject, relative string) {
	owner := rt.host.ProjectOverviewOwner(project)
	local := rt.host.Local()
	if owner == nil || !owner.Connected() {
		local.Enqueue(func(c *ui.Context) { kit.Toast(c, kit.Failed, i18n.T(c, "resource_offline_action")) })
		return
	}
	worktree, exists := rt.host.ProjectWorktree(owner, project, relative)
	if !exists {
		local.Enqueue(func(c *ui.Context) { kit.Toast(c, kit.Failed, i18n.T(c, "unavailable")) })
		return
	}
	rt.createLiveTerminal(owner, worktree.ID, protocol.ProcessAccessUnrestricted, terminalWorkspace)
}

func (rt *terminalRuntime) sidebarTerminals(project *native.TerminalProject) []native.ProjectTerminal {
	return slices.DeleteFunc(rt.projectTerminals(project), func(item native.ProjectTerminal) bool {
		return rt.host.App.HasPanelTab(native.PanelTab{Kind: native.Terminal, ID: item.ID})
	})
}

func (rt *terminalRuntime) projectTerminals(project *native.TerminalProject) []native.ProjectTerminal {
	owner := rt.host.ProjectOverviewOwner(project)
	if owner == nil {
		return nil
	}
	paths := map[protocol.WorktreeID]string{}
	for _, tree := range owner.Worktrees() {
		if tree.Project != nil && tree.Project.String() == project.ID {
			paths[tree.ID] = tree.Path
		}
	}
	terminals := []native.ProjectTerminal{}
	for _, info := range owner.Terminals() {
		if info.Worktree == nil || info.Ssh != nil || info.Tool != nil || info.Status.Kind != "running" {
			continue
		}
		path, inProject := paths[*info.Worktree]
		if !inProject {
			continue
		}
		if info.Directory != nil {
			path = *info.Directory
		}
		listed := native.ProjectTerminal{
			ID:      info.ID.String(),
			Title:   derefString(info.Title),
			Path:    path,
			Created: info.CreationOrder,
			Status:  terminalActivityStatus(info.Activity),
		}
		if info.UpdatedMs != 0 {
			listed.Updated = time.UnixMilli(info.UpdatedMs)
		} else {
			listed.Updated, _ = protocol.RequestID(info.ID).CreatedAt()
		}
		terminals = append(terminals, listed)
	}
	return terminals
}

func terminalActivityStatus(activity *protocol.TerminalActivityReport) native.TerminalStatus {
	if activity == nil {
		return native.TerminalIdle
	}
	switch activity.State {
	case protocol.TerminalActivityWorking:
		return native.TerminalRunning
	case protocol.TerminalActivityWaitingForInput:
		return native.TerminalWaiting
	}
	return native.TerminalIdle
}

func (rt *terminalRuntime) dropTerminalTab(id string) {
	rt.releaseLiveTerminal(id)
	delete(rt.pending, id)
	delete(rt.nodes, id)
	if rt.focus == id {
		rt.focus = ""
	}
	tab := native.PanelTab{Kind: native.Terminal, ID: id}
	rt.host.App.DropPanelTab(tab)
	rt.host.App.DropWorkspaceTerminal(id)
}

func (rt *terminalRuntime) terminalsFrame(c *ui.Context) {
	clear(rt.paned)
	if c != nil {
		rt.appearance = uiTerminalAppearance(theme.Of(c))
	}
	if display := rt.host.Display(); display != rt.display {
		rt.display = display
		for _, state := range rt.live {
			if state.terminal != nil {
				state.terminal.SetFont(terminalFont(display))
			}
		}
	}
	owners := rt.host.Owners()
	settled := rt.host.OwnersSettled()
	tabs := map[string]bool{}
	for _, id := range rt.host.App.WorkspaceTerminalIDs() {
		if rt.terminalTabCurrent(owners, settled, id) {
			tabs[id] = true
		} else {
			rt.dropTerminalTab(id)
		}
	}
	for _, tab := range rt.host.App.AllPanelTabs() {
		if tab.Kind != native.Terminal {
			continue
		}
		if rt.terminalTabCurrent(owners, settled, tab.ID) {
			tabs[tab.ID] = true
		} else {
			rt.dropTerminalTab(tab.ID)
		}
	}
	for id := range rt.live {
		if !tabs[id] {
			rt.releaseLiveTerminal(id)
		}
	}
	for id := range rt.nodes {
		if tabs[id] {
			continue
		}
		if !rt.pending[id] && rt.host.App.Panel.HasTerminalChrome(id) {
			if rt.terminalTabCurrent(owners, settled, id) {
				continue
			}
			rt.host.App.Panel.DiscardTabChrome(native.PanelTab{Kind: native.Terminal, ID: id})
		}
		delete(rt.nodes, id)
	}
	for id := range rt.pending {
		if !tabs[id] {
			delete(rt.pending, id)
		}
	}
	if rt.paste != nil && !tabs[rt.paste.terminal] {
		rt.paste = nil
	}
}

func (rt *terminalRuntime) terminalTabCurrent(owners []*native.TerminalNodeHost, settled bool, id string) bool {
	terminalID, err := protocol.ParseTerminalID(id)
	if err != nil {
		return false
	}
	for _, owner := range owners {
		for _, info := range owner.Terminals() {
			if info.ID != terminalID {
				continue
			}
			delete(rt.pending, id)
			rt.nodes[id] = owner.ID
			return info.Status.Kind != "closed"
		}
	}
	if rt.pending[id] {
		return true
	}
	node, known := rt.nodes[id]
	if !known {
		return !settled
	}
	for _, owner := range owners {
		if owner.ID == node {
			return owner.Context.Err() == nil && !owner.Connected()
		}
	}
	return true
}

func (rt *terminalRuntime) holdTerminalPaste(id string, data transfer.Data) bool {
	if !rt.display.PasteProtection {
		return false
	}
	text, err := data.Read(transfer.Text)
	if err != nil || !strings.ContainsAny(string(text), "\n\r") {
		return false
	}
	rt.paste = &terminalPaste{terminal: id, data: data.Snapshot()}
	if rt.host.Wake != nil {
		rt.host.Wake()
	}
	return true
}

func (rt *terminalRuntime) terminalPasteDialog(c *ui.Context, id string, state *liveTerminal) {
	paste := rt.paste
	if paste == nil || paste.terminal != id {
		return
	}
	open := true
	if kit.AlertDialog(c.Key(paste), &open, i18n.T(c, "terminal_paste_confirm"), i18n.T(c, "terminal_paste_warning"),
		i18n.T(c, "settings_cancel"), i18n.T(c, "terminal_paste")) == 1 {
		rt.paste = nil
		state.terminal.PasteData(paste.data)
	}
	if !open {
		rt.paste = nil
	}
}

func derefString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
