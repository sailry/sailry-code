package desktop

import (
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const assistantNamespace = "sailry-code"
const assistantAssociation = "assistant"

func isSailryGroupChat(session view.Session) bool {
	a := session.Association
	return a != nil && a.Namespace == assistantNamespace && a.Kind == view.GroupChatAssociationKind &&
		a.ID == sailry && inProject(session, protocol.ProjectID{})
}

func associatedRecipient(session view.Session) string {
	if a := session.Association; a != nil && a.Namespace == assistantNamespace && a.Kind == assistantAssociation {
		return a.ID
	}
	if isSailryGroupChat(session) {
		return sailry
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

func legacyBotScope(scope service.Scope) bool {
	return scope.Target == sailry && scope.Project != (protocol.ProjectID{})
}

func (p *workbench) matchesLegacyBotHistory(session view.Session) bool {
	scope := sessionScope(p.services.Node, session, sailry)
	return legacyBotScope(scope) && p.ownsConversation(scope, session)
}

func (p *workbench) ownsConversation(scope service.Scope, session view.Session) bool {
	recipient, ok := p.data.recipient(scope.Target)
	return ok && p.matchesConversation(scope, session, recipient)
}

func (p *workbench) matchesConversation(scope service.Scope, session view.Session, recipient recipient) bool {
	if scope.Node != p.services.Node || session.ID == (protocol.SessionID{}) || session.Archived || session.Delegation != nil ||
		!inProject(session, scope.Project) || !configured(session, recipient) {
		return false
	}
	if session.Association != nil {
		return associatedRecipient(session) == scope.Target
	}
	legacy := p.binding(scope)
	return legacy.Ready && legacy.Pending == nil && legacy.Session == session.ID
}

func (p *workbench) conversationSession(scope service.Scope) (view.Session, bool) {
	if legacyBotScope(scope) {
		return view.Session{}, false
	}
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
	if scope.Target == sailry {
		// Activity can point to an older snapshot. Keep the current view if the
		// native mount cannot focus this exact session.
		r, ok := p.data.recipient(sailry)
		if !ok || !p.loaded {
			return
		}
		mounted := p.mountConversation(p.scopeFor(sailry), r, protocol.SessionID{})
		if mounted.FocusSession == nil || !mounted.FocusSession(id) {
			p.invalidate()
			return
		}
	} else {
		p.changeProject(scope.Project)
		if focus := p.conversations[scope].FocusSession; focus != nil {
			focus(id)
		}
	}
	p.selected, p.board = scope.Target, false
	p.opened = &id
	p.invalidate()
}

func (p *workbench) mountConversation(scope service.Scope, recipient recipient, initial protocol.SessionID) view.Conversation {
	if legacyBotScope(scope) {
		return view.Conversation{}
	}
	if mounted, ok := p.conversations[scope]; ok {
		return mounted
	}
	if p.services.MountConversation == nil {
		return view.Conversation{}
	}
	draft := recipient.draft
	draft.Project = scope.Project
	// Only a new Sailry conversation opts in. History retains its original
	// association, which also determines how the native mount presents it.
	kind := assistantAssociation
	if scope.Target == sailry {
		kind = view.GroupChatAssociationKind
	}
	draft.Association = &view.ConversationAssociation{Namespace: assistantNamespace, Kind: kind, ID: scope.Target}
	var selectWorkspaceProject func(protocol.ProjectID)
	if recipient.Group == "role" || recipient.Group == "team" {
		selectWorkspaceProject = func(project protocol.ProjectID) {
			if p.active && p.visible() && !p.board && p.scope() == scope {
				p.changeProject(project)
				p.invalidate()
			}
		}
	}
	var renderContext *ui.Context
	spec := view.ConversationSpec{
		Match:                  func(s view.Session) bool { return p.matchesConversation(scope, s, recipient) },
		Config:                 func(config view.SessionConfig) view.SessionConfig { return config },
		Draft:                  &draft,
		SelectWorkspaceProject: selectWorkspaceProject,
		HideWelcomeShortcuts:   true,
		Identity: func() view.ConversationIdentity {
			current, ok := p.data.recipient(scope.Target)
			if !ok {
				return view.ConversationIdentity{}
			}
			row := current.recipientRow
			if scope.Target == sailry {
				if selected := p.conversations[scope].SelectedSession; selected != nil {
					if session, ok := p.data.sessions[selected()]; ok {
						row = row.forSession(&session)
					}
				}
			}
			return view.ConversationIdentity{Name: row.displayName(renderContext), Avatar: func(c *ui.Context, size float32) { renderAvatarAt(c, row, size) }}
		},
		CanSend: func() bool {
			if !p.active || !p.visible() || p.board || !p.loaded || !p.data.connected || p.scope() != scope || p.binding(scope).Pending != nil {
				return false
			}
			if scope.Target == sailry {
				selected := p.conversations[scope].SelectedSession
				if selected == nil {
					return false
				}
				if id := selected(); id != (protocol.SessionID{}) {
					_, ok := p.sessionInScope(scope, id)
					return ok
				}
			}
			return true
		},
	}
	if scope.Target == sailry {
		spec.ReadOnlyHistory = p.matchesLegacyBotHistory
	}
	mounted := p.services.MountConversation(spec)
	if mounted.Render != nil && mounted.Close != nil {
		if scope.Target == sailry {
			render := mounted.Render
			mounted.Render = func(c *ui.Context) {
				// The native renderer reads Identity synchronously in the welcome
				// view; resolve translated copy without retaining the frame.
				renderContext = c
				defer func() { renderContext = nil }()
				render(c)
			}
		}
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
