package desktop

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/codecmd"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/settings"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type terminalSettingsState struct {
	model     settings.Stored[settings.TerminalHost]
	choices   []settings.Shell
	shells    []protocol.TerminalShell
	saved     protocol.TerminalSettings
	uncertain *protocol.Request
	released  *releasedTerminalSave
	observed  uint64
	known     bool
	reading   bool
	failed    bool
	stale     bool
}

type releasedTerminalSave struct {
	proposal protocol.TerminalSettings
	draft    protocol.TerminalSettings
	unknown  bool
}

func (rt *terminalRuntime) settingsState(id protocol.NodeID) *terminalSettingsState {
	if rt.settingsByNode == nil {
		rt.settingsByNode = map[protocol.NodeID]*terminalSettingsState{}
	}
	s := rt.settingsByNode[id]
	if s == nil {
		s = &terminalSettingsState{}
		rt.settingsByNode[id] = s
	}
	return s
}

func (rt *terminalRuntime) settingsFrame() {
	m := rt.host.App.Settings
	if !m.HasSection(settings.Terminal) {
		return
	}
	owner := rt.host.ManagedSettingsNode()
	var ownerID protocol.NodeID
	if owner != nil {
		ownerID = owner.ID
	}
	if rt.settingsShown != (protocol.NodeID{}) {
		rt.settingsState(rt.settingsShown).model = m.Host
	}
	if ownerID != rt.settingsShown {
		m.CloseTerminalEditor()
	}
	visible := rt.host.App.Page == native.SettingsPageKind && m.Section == settings.Terminal
	entered := visible && (!rt.settingsVisible || ownerID != rt.settingsShown)
	rt.settingsShown, rt.settingsVisible = ownerID, visible
	if owner == nil {
		m.Host, m.Shells, m.SaveTerminal = settings.Stored[settings.TerminalHost]{}, nil, nil
		return
	}
	s := rt.settingsState(ownerID)
	if entered {
		s.failed = false
	}
	if visible && !s.reading && !s.model.Pending {
		revision := owner.TerminalSettingsRevision()
		if (!s.known || s.stale) && !s.failed || s.known && revision > max(s.observed, s.saved.Revision) {
			rt.readSettings(owner)
		}
	}
	m.Host, m.Shells, m.SaveTerminal = s.model, s.choices, nil
	if s.known {
		m.SaveTerminal = func() { rt.saveSettings(owner) }
	}
}

func (rt *terminalRuntime) settingsModel(id protocol.NodeID) *settings.Stored[settings.TerminalHost] {
	if rt.settingsShown == id {
		return &rt.host.App.Settings.Host
	}
	return &rt.settingsState(id).model
}

func (rt *terminalRuntime) readSettings(owner *native.TerminalNodeHost) {
	state := rt.settingsState(owner.ID)
	if state.reading || owner.Context != nil && owner.Context.Err() != nil {
		return
	}
	state.reading, state.stale = true, false
	state.observed = owner.TerminalSettingsRevision()
	state.reading = owner.Async(func() {
		output, err := owner.Do(owner.Context, codecmd.MustCommand("terminal", "read_terminal_settings", true, nil))
		value, ok := codecmd.Decode[protocol.TerminalSettings](output)
		if err == nil && !ok {
			err = fmt.Errorf("unexpected terminal settings response")
		}
		var shells []protocol.TerminalShell
		if err == nil {
			output, err = owner.Do(owner.Context, codecmd.MustCommand("terminal", "list_shells", true, nil))
			shells, ok = codecmd.Decode[[]protocol.TerminalShell](output)
			if err == nil && !ok {
				err = fmt.Errorf("unexpected shells response")
			}
		}
		owner.Enqueue(func(c *ui.Context) {
			state.reading = false
			if err != nil {
				state.failed = true
				if rt.settingsShown == owner.ID && rt.settingsVisible {
					settings.ReportTerminal(c, kit.Failed)
				}
				return
			}
			rt.acceptSettingsRead(owner.ID, value, shells)
		})
	})
}

func (rt *terminalRuntime) acceptSettingsRead(id protocol.NodeID, value protocol.TerminalSettings, shells []protocol.TerminalShell) {
	if state := rt.settingsState(id); state.known && value.Revision < state.saved.Revision {
		value = state.saved
	}
	rt.acceptSettings(id, value, shells)
}

func (rt *terminalRuntime) acceptSettings(id protocol.NodeID, value protocol.TerminalSettings, shells []protocol.TerminalShell) {
	state := rt.settingsState(id)
	model := rt.settingsModel(id)
	dirty := state.known && !sameTerminalHost(model.Draft, model.Saved)
	var keep []settings.Shell
	if dirty {
		keep = []settings.Shell{terminalShell(model.Draft, state.choices, state.saved)}
	}
	choices := terminalShells(shells, append(keep, settings.Shell{Path: value.Shell, Args: value.ShellArguments})...)
	host := terminalHost(value, choices)
	if dirty {
		model.Draft.Shell = shellIndex(choices, keep[0])
	} else {
		model.Draft = host
	}
	model.Saved, model.Revision = host, value.Revision
	state.saved, state.choices, state.known, state.failed = value, choices, true, false
	state.shells = shells
}

func (rt *terminalRuntime) saveSettings(owner *native.TerminalNodeHost) {
	state := rt.settingsState(owner.ID)
	model := rt.settingsModel(owner.ID)
	managed := rt.host.ManagedSettingsNode()
	if !rt.settingsVisible || rt.settingsShown != owner.ID || managed == nil || managed.ID != owner.ID {
		return
	}
	if model.Pending || !state.known || !owner.Connected() || rt.host.Owner(owner.ID) == nil {
		return
	}
	draft := terminalRequest(model.Draft, model.Revision, state.choices, state.saved)
	previous := state.uncertain
	if released := state.released; previous == nil && released != nil && (released.unknown || draft.Revision != released.proposal.Revision) &&
		(sameTerminalValues(draft, released.proposal) || sameTerminalValues(draft, released.draft)) {
		outcome := kit.Conflict
		if released.unknown {
			outcome = kit.Uncertain
		}
		owner.Enqueue(func(c *ui.Context) { settings.ReportTerminal(c, outcome) })
		return
	}
	model.Pending = owner.Async(func() {
		output, request, err := rt.writeSettings(owner, draft, previous)
		owner.Enqueue(func(c *ui.Context) {
			state.uncertain = nil
			if native.MutationRetained(err) {
				state.uncertain = request
			} else if native.MutationReleased(err) {
				var proposal protocol.TerminalSettings
				if request != nil {
					if call, ok := request.Command.Data.(*protocol.NativeModuleCall); ok && call != nil {
						_ = json.Unmarshal(call.Input, &proposal)
					}
				}
				state.released = &releasedTerminalSave{
					proposal: proposal,
					draft:    draft,
					unknown:  rt.host.FaultCode(err) == protocol.ErrorCodeOutcomeUnknown,
				}
			}
			model := rt.settingsModel(owner.ID)
			model.Pending = false
			value, valid := codecmd.Decode[protocol.TerminalSettings](output)
			if err == nil && valid {
				state.released = nil
				state.observed = max(state.observed, value.Revision)
				if sameTerminalValues(terminalRequest(model.Draft, model.Revision, state.choices, state.saved), value) {
					model.Draft = model.Saved
				}
				rt.acceptSettingsRead(owner.ID, value, state.shells)
				settings.ReportTerminal(c, kit.Done)
				return
			}
			state.stale = true
			outcome := kit.Failed
			switch rt.host.FaultCode(err) {
			case protocol.ErrorCodeRevisionConflict, protocol.ErrorCodeConflict:
				outcome = kit.Conflict
			case protocol.ErrorCodeOutcomeUnknown:
				outcome = kit.Uncertain
			}
			settings.ReportTerminal(c, outcome)
		})
	})
}

func (rt *terminalRuntime) writeSettings(owner *native.TerminalNodeHost, draft protocol.TerminalSettings, previous *protocol.Request) (protocol.Output, *protocol.Request, error) {
	if previous != nil {
		receipt, err := owner.Resolve(owner.Context, *previous)
		if err != nil {
			return protocol.Output{}, previous, &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: "terminal settings outcome could not be confirmed"}
		}
		if receipt.State == "unknown" || receipt.State == "admitted" || receipt.State == "replayable" {
			return protocol.Output{}, previous, &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: "terminal settings outcome could not be confirmed"}
		}
		if receipt.State == "absent" {
			return protocol.Output{}, previous, &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "terminal settings request was not admitted"}
		}
		if receipt.Fault != nil {
			return protocol.Output{}, nil, receipt.Fault
		}
		saved, ok := codecmd.Decode[protocol.TerminalSettings](receipt.Output)
		if !ok || sameTerminalValues(draft, saved) {
			return receipt.Output, nil, nil
		}
		if saved.Revision < draft.Revision {
			return protocol.Output{}, nil, &protocol.Fault{Code: protocol.ErrorCodeRevisionConflict, Message: "terminal settings changed"}
		}
		draft.Revision = saved.Revision
	}
	request := owner.Prepare(codecmd.MustCommand("terminal", "save_terminal_settings", false, draft))
	output, err := owner.Settle(owner.Context, request)
	if native.MutationRetained(err) || native.MutationReleased(err) {
		return output, &request, err
	}
	return output, nil, err
}

func sameTerminalValues(a, b protocol.TerminalSettings) bool {
	return a.Shell == b.Shell && slices.Equal(a.ShellArguments, b.ShellArguments) && maps.Equal(a.Environment, b.Environment)
}

func terminalShells(offered []protocol.TerminalShell, used ...settings.Shell) []settings.Shell {
	choices := []settings.Shell{{}}
	add := func(s settings.Shell) {
		if s.Path != "" && shellIndex(choices, s) == 0 {
			choices = append(choices, settings.Shell{Path: s.Path, Args: slices.Clone(s.Args)})
		}
	}
	for _, s := range offered {
		add(settings.Shell{Path: s.Path, Args: s.Arguments})
	}
	for _, s := range used {
		add(s)
	}
	return choices
}

func shellIndex(choices []settings.Shell, s settings.Shell) int {
	return max(slices.IndexFunc(choices, func(o settings.Shell) bool {
		return o.Path == s.Path && slices.Equal(o.Args, s.Args)
	}), 0)
}

func terminalHost(value protocol.TerminalSettings, choices []settings.Shell) settings.TerminalHost {
	host := settings.TerminalHost{Shell: shellIndex(choices, settings.Shell{Path: value.Shell, Args: value.ShellArguments})}
	for key, v := range value.Environment {
		host.Env = append(host.Env, settings.EnvVar{Key: key, Value: v})
	}
	slices.SortFunc(host.Env, func(a, b settings.EnvVar) int { return cmp.Compare(a.Key, b.Key) })
	return host
}

func terminalShell(draft settings.TerminalHost, choices []settings.Shell, saved protocol.TerminalSettings) settings.Shell {
	if draft.Shell < 0 || draft.Shell >= len(choices) {
		return settings.Shell{Path: saved.Shell, Args: saved.ShellArguments}
	}
	return choices[draft.Shell]
}

func terminalRequest(draft settings.TerminalHost, revision uint64, choices []settings.Shell, saved protocol.TerminalSettings) protocol.TerminalSettings {
	chosen := terminalShell(draft, choices, saved)
	request := protocol.TerminalSettings{Revision: revision, Shell: chosen.Path, ShellArguments: slices.Clone(chosen.Args), Environment: map[string]string{}}
	if request.ShellArguments == nil {
		request.ShellArguments = []string{}
	}
	for _, v := range draft.Env {
		request.Environment[v.Key] = v.Value
	}
	return request
}

func sameTerminalHost(a, b settings.TerminalHost) bool {
	return a.Shell == b.Shell && slices.Equal(a.Env, b.Env)
}
