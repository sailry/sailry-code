package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// resourceViews holds the terminal and conversation views mounted by the SSH
// page on the window's UI thread. Releasing a view never closes its remote
// terminal or session on the Node.
type resourceViews struct {
	services      view.Services
	terminals     map[protocol.TerminalID]view.Terminal
	conversations map[protocol.SshID]view.Conversation
}

func newResourceViews(services view.Services) *resourceViews {
	return &resourceViews{
		services:      services,
		terminals:     map[protocol.TerminalID]view.Terminal{},
		conversations: map[protocol.SshID]view.Conversation{},
	}
}

func (v *resourceViews) terminalView(id protocol.TerminalID) (view.Terminal, bool) {
	if v == nil || id == (protocol.TerminalID{}) {
		return view.Terminal{}, false
	}
	if mounted, ok := v.terminals[id]; ok {
		return mounted, true
	}
	if v.terminals == nil || v.services.MountTerminal == nil {
		return view.Terminal{}, false
	}
	mounted := v.services.MountTerminal(id, func(info view.TerminalInfo) bool { return info.Ssh != nil })
	if mounted.Render == nil {
		return view.Terminal{}, false
	}
	v.terminals[id] = mounted
	return mounted, true
}

func (v *resourceViews) focus(id protocol.TerminalID) {
	if mounted, ok := v.terminalView(id); ok && mounted.Focus != nil {
		mounted.Focus()
	}
}

func (v *resourceViews) releaseTerminal(id protocol.TerminalID) {
	if v == nil {
		return
	}
	if mounted, ok := v.terminals[id]; ok {
		delete(v.terminals, id)
		if mounted.Close != nil {
			mounted.Close()
		}
	}
}

func (v *resourceViews) renderTerminal(c *ui.Context, id protocol.TerminalID) {
	mounted, ok := v.terminalView(id)
	if !ok {
		ui.Box(c).Fill()
		return
	}
	ui.Column(c.Key("ssh-terminal-" + id.String())).Fill().MinWidth(0).MinHeight(0).Children(func() {
		mounted.Render(c)
	})
}

func (v *resourceViews) conversationView(profile protocol.SshID) (view.Conversation, bool) {
	if v == nil || profile == (protocol.SshID{}) {
		return view.Conversation{}, false
	}
	if mounted, ok := v.conversations[profile]; ok {
		return mounted, true
	}
	if v.conversations == nil || v.services.MountConversation == nil {
		return view.Conversation{}, false
	}
	mounted := v.services.MountConversation(view.ConversationSpec{
		Match:  func(session view.Session) bool { return SessionMatches(session, profile) },
		Config: func(base view.SessionConfig) view.SessionConfig { return NewSessionConfig(profile, base) },
	})
	if mounted.Render == nil {
		return view.Conversation{}, false
	}
	v.conversations[profile] = mounted
	return mounted, true
}

func (v *resourceViews) releaseConversation(id protocol.SshID) {
	if v == nil {
		return
	}
	if mounted, ok := v.conversations[id]; ok {
		delete(v.conversations, id)
		if mounted.Close != nil {
			mounted.Close()
		}
	}
}

// releaseMounted closes mounted views when the page is hidden while allowing
// them to re-mount automatically when the page becomes visible again.
func (v *resourceViews) releaseMounted() {
	if v == nil {
		return
	}
	terminals, conversations := v.terminals, v.conversations
	if terminals != nil {
		v.terminals = map[protocol.TerminalID]view.Terminal{}
	}
	if conversations != nil {
		v.conversations = map[protocol.SshID]view.Conversation{}
	}
	for _, mounted := range terminals {
		if mounted.Close != nil {
			mounted.Close()
		}
	}
	for _, mounted := range conversations {
		if mounted.Close != nil {
			mounted.Close()
		}
	}
}

func (v *resourceViews) release() {
	if v == nil {
		return
	}
	terminals, conversations := v.terminals, v.conversations
	v.terminals, v.conversations = nil, nil
	for _, mounted := range terminals {
		if mounted.Close != nil {
			mounted.Close()
		}
	}
	for _, mounted := range conversations {
		if mounted.Close != nil {
			mounted.Close()
		}
	}
}
