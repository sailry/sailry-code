package desktop

import (
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const assistantNamespace = "sailry-code"
const assistantAssociation = "assistant"

// A work item can open an exact session even when a recipient has newer history.
type conversationKey struct {
	service.Scope
	Session protocol.SessionID
}

func (p *workbench) conversationKey() conversationKey {
	return conversationKey{Scope: p.scope(), Session: p.opened}
}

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
	if scope.Node != p.services.Node || !inProject(session, scope.Project) {
		return false
	}
	if recipient, ok := p.data.recipient(scope.Target); !ok || !configured(session, recipient) {
		return false
	}
	if target := associatedRecipient(session); target != "" {
		return target == scope.Target
	}
	legacy := p.binding(scope)
	return legacy.Ready && legacy.Session == session.ID
}

func (p *workbench) conversationSession(key conversationKey) (view.Session, bool) {
	id := key.Session
	if id == (protocol.SessionID{}) {
		id = p.data.associated[key.Scope]
		if id == (protocol.SessionID{}) {
			id = p.binding(key.Scope).Session
		}
	}
	session, ok := p.data.sessions[id]
	return session, ok && p.ownsConversation(key.Scope, session)
}

func (p *workbench) focusConversation(scope service.Scope, id protocol.SessionID) {
	p.changeProject(scope.Project)
	p.selected, p.board = scope.Target, false
	p.opened = protocol.SessionID{}
	if current, ok := p.conversationSession(p.conversationKey()); !ok || current.ID != id {
		p.opened = id
	}
	p.invalidate()
}

func (p *workbench) mountConversation(key conversationKey, recipient recipient) view.Conversation {
	if mounted, ok := p.conversations[key]; ok {
		return mounted
	}
	if p.services.MountConversation == nil {
		return view.Conversation{}
	}
	draft := recipient.draft
	draft.Project = key.Project
	// The Node associates the session when it admits the first message. No
	// second client write is needed to discover the session after reconnecting.
	draft.Association = &view.ConversationAssociation{Namespace: assistantNamespace, Kind: assistantAssociation, ID: key.Target}
	mounted := p.services.MountConversation(view.ConversationSpec{
		Match: func(s view.Session) bool {
			if key.Session != (protocol.SessionID{}) && s.ID != key.Session {
				return false
			}
			return p.ownsConversation(key.Scope, s)
		},
		Config: func(config view.SessionConfig) view.SessionConfig { return config },
		Draft:  &draft,
		Identity: func() view.ConversationIdentity {
			current, ok := p.data.recipient(key.Target)
			if !ok {
				return view.ConversationIdentity{}
			}
			row := current.recipientRow
			return view.ConversationIdentity{Name: row.Name, Avatar: func(c *ui.Context, size float32) { renderAvatarAt(c, row, size) }}
		},
		CanSend: func() bool {
			if !p.active || p.board || !p.loaded || !p.data.connected || p.conversationKey() != key {
				return false
			}
			b := p.binding(key.Scope)
			if b.Pending != nil {
				return false
			}
			if key.Session != (protocol.SessionID{}) || b.Ready {
				_, available := p.conversationSession(key)
				return available
			}
			return true
		},
	})
	if mounted.Render != nil && mounted.Close != nil {
		p.conversations[key] = mounted
	}
	return mounted
}

// Switching views releases idle mounts, not the user's draft or unresolved
// native admission. Those stay owned by the window and close with it.
func (p *workbench) pruneConversations(keep conversationKey, hasActiveMount bool) {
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
	}, nil)
}
