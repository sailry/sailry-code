package desktop

import (
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const assistantNamespace = "sailry-code"
const assistantAssociation = "assistant"

func associatedRecipient(session view.Session) string {
	if a := session.Association; a != nil && a.Namespace == assistantNamespace && a.Kind == assistantAssociation {
		return a.ID
	}
	return ""
}

func sessionScope(node protocol.NodeID, session view.Session, target string) service.Scope {
	scope := service.Scope{Node: node, Target: target}
	if session.Project != nil {
		scope.Project = *session.Project
	}
	return scope
}

func (p *workbench) ownsConversation(scope service.Scope, session view.Session) bool {
	recipient, ok := p.data.recipient(scope.Target)
	return ok && p.matchesConversation(scope, session, recipient)
}

func (p *workbench) matchesConversation(scope service.Scope, session view.Session, recipient recipient) bool {
	if scope.Node != p.services.Node || !inProject(session, scope.Project) || !configured(session, recipient) {
		return false
	}
	if session.Association != nil {
		return associatedRecipient(session) == scope.Target
	}
	legacy := p.binding(scope)
	return legacy.Ready && legacy.Session == session.ID
}

func (p *workbench) conversationSession(scope service.Scope) (view.Session, bool) {
	id := p.data.associated[scope]
	if id == (protocol.SessionID{}) {
		id = p.binding(scope).Session
	}
	return p.sessionInScope(scope, id)
}

func (p *workbench) sessionInScope(scope service.Scope, id protocol.SessionID) (view.Session, bool) {
	session, ok := p.data.sessions[id]
	return session, ok && p.ownsConversation(scope, session)
}

func (p *workbench) focusConversation(scope service.Scope, id protocol.SessionID) {
	p.changeProject(scope.Project)
	p.selected, p.board = scope.Target, false
	p.opened = &id
	if focus := p.conversations[scope].FocusSession; focus != nil {
		focus(id)
	}
	p.invalidate()
}

func (p *workbench) mountConversation(scope service.Scope, recipient recipient, initial protocol.SessionID) view.Conversation {
	if mounted, ok := p.conversations[scope]; ok {
		return mounted
	}
	if p.services.MountConversation == nil {
		return view.Conversation{}
	}
	draft := recipient.draft
	draft.Project = scope.Project
	// The Node associates the session on admission. Match uses the mounted
	// recipient so that completion can also adopt it while the page is hidden.
	draft.Association = &view.ConversationAssociation{Namespace: assistantNamespace, Kind: assistantAssociation, ID: scope.Target}
	mounted := p.services.MountConversation(view.ConversationSpec{
		Match:                func(s view.Session) bool { return p.matchesConversation(scope, s, recipient) },
		Config:               func(config view.SessionConfig) view.SessionConfig { return config },
		Draft:                &draft,
		HideWelcomeShortcuts: true,
		Identity: func() view.ConversationIdentity {
			current, ok := p.data.recipient(scope.Target)
			if !ok {
				return view.ConversationIdentity{}
			}
			row := current.recipientRow
			return view.ConversationIdentity{Name: row.Name, Avatar: func(c *ui.Context, size float32) { renderAvatarAt(c, row, size) }}
		},
		CanSend: func() bool {
			return p.active && p.visible() && !p.board && p.loaded && p.data.connected && p.scope() == scope &&
				p.binding(scope).Pending == nil
		},
	})
	if mounted.Render != nil && mounted.Close != nil {
		p.conversations[scope] = mounted
		if initial != (protocol.SessionID{}) && mounted.FocusSession != nil {
			mounted.FocusSession(initial)
		}
	}
	return mounted
}

// Switching views releases idle mounts, not the user's draft or unresolved
// native admission. Those stay owned by the window and close with it.
func (p *workbench) pruneConversations(keep service.Scope, hasActiveMount bool) {
	for key, mounted := range p.conversations {
		if hasActiveMount && key == keep || mounted.HasDraft != nil && mounted.HasDraft() {
			continue
		}
		mounted.Close()
		delete(p.conversations, key)
	}
}

// Existing installations may have a pending request from the old explicit
// creation flow. Only inspect that request; never reissue it on selection.
func (p *workbench) recoverLegacyBinding() {
	if p.board || !p.loaded || p.working || !p.data.connected || p.services.Resolve == nil {
		return
	}
	b := p.binding(p.scope())
	r, exists := p.data.recipient(b.Target)
	if !exists || b.Pending == nil || b.Pending.ID == p.checkedLegacy {
		return
	}
	p.checkedLegacy = b.Pending.ID
	ctx := p.readContext
	p.run(func() error {
		_, _, err := resolveConversation(ctx, p.services, p.store, b, r)
		return err
	})
}
