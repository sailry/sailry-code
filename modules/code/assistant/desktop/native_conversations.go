package desktop

import (
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const assistantNamespace = "sailry-code"
const assistantAssociation = "assistant"

func isLegacyTeamOrRoleKey(key string) bool {
	return strings.HasPrefix(key, "team:") || strings.HasPrefix(key, "role:")
}

// isLegacyTeamOrRoleChat reports whether an active recipient view represents
// a legacy team or role conversation opened by exact session ID.
func isLegacyTeamOrRoleChat(target string, identity recipientRow, session view.Session) bool {
	if identity.Group == "team" || identity.Group == "role" {
		return true
	}
	if isLegacyTeamOrRoleKey(target) {
		return true
	}
	if rec := associatedRecipient(session); isLegacyTeamOrRoleKey(rec) {
		return true
	}
	return false
}

func isSailryGroupChat(session view.Session) bool {
	a := session.Association
	return a != nil && a.Namespace == assistantNamespace && a.Kind == view.GroupChatAssociationKind &&
		a.ID == sailry && inProject(session, protocol.ProjectID{})
}

func associatedRecipient(session view.Session) string {
	a := session.Association
	if a == nil || a.Namespace != assistantNamespace {
		return ""
	}
	switch a.Kind {
	case assistantAssociation:
		if !service.IsGroupKey(a.ID) {
			return a.ID
		}
	case view.GroupChatAssociationKind:
		if isSailryGroupChat(session) {
			return a.ID
		}
	case botAssociationKind:
		if isOwnerBotSession(session) {
			return a.ID
		}
	case view.NamedGroupChatAssociationKind:
		if a.Members != nil && service.IsGroupKey(a.ID) && session.Project == nil &&
			session.Delegation == nil && session.Config.Resource == nil && session.Config.Assistant == nil {
			return a.ID
		}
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

func (p *workbench) matchesProjectHistory(scope service.Scope, session view.Session) bool {
	history := sessionScope(scope.Node, session, scope.Target)
	return history.Project != (protocol.ProjectID{}) && p.ownsConversation(history, session)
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
	if service.IsGroupKey(scope.Target) {
		return false
	}
	legacy := p.binding(scope)
	return legacy.Ready && legacy.Pending == nil && legacy.Session == session.ID
}

func (p *workbench) conversationSession(scope service.Scope) (view.Session, bool) {
	if scope.Project != (protocol.ProjectID{}) {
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

func (p *workbench) focusConversation(target string, id protocol.SessionID) {
	r, ok := p.data.recipient(target)
	if !ok || !p.loaded {
		return
	}
	// Activity can point to an older snapshot. Keep the current view if the
	// native mount cannot focus this exact session.
	mounted := p.mountConversation(p.scopeFor(target), r, protocol.SessionID{})
	if mounted.FocusSession == nil || !mounted.FocusSession(id) {
		p.invalidate()
		return
	}
	p.selected, p.view, p.board = target, viewRecipient, false
	p.opened = &id
	if mounted.SelectedSession != nil && mounted.SelectedSession() == id {
		p.pendingFocus = protocol.SessionID{}
	} else {
		p.pendingFocus = id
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
	draft.Project = protocol.ProjectID{}
	group, customGroup := p.data.groups[scope.Target]
	// History retains its original association. In particular, ordinary
	// Sailry Bot history does not acquire group chat behavior.
	kind := assistantAssociation
	_, ownerBot := p.data.bots[scope.Target]
	ownerBot = ownerBot && recipient.Group == botRecipientKind
	if scope.Target == sailry {
		kind = view.GroupChatAssociationKind
	} else if customGroup {
		kind = view.NamedGroupChatAssociationKind
	} else if ownerBot {
		kind = botAssociationKind
	}
	draft.Association = &view.ConversationAssociation{Namespace: assistantNamespace, Kind: kind, ID: scope.Target}
	var renderContext *ui.Context
	spec := view.ConversationSpec{
		Match:                func(s view.Session) bool { return p.matchesConversation(scope, s, recipient) },
		ReadOnlyHistory:      func(s view.Session) bool { return p.matchesProjectHistory(scope, s) },
		Config:               func(config view.SessionConfig) view.SessionConfig { return config },
		Draft:                &draft,
		ProjectMentions:      true,
		HideWelcomeShortcuts: true,
		// A Bot's own chat is one continuous office; meetings start afresh.
		HideNewSession: isBotTarget(scope.Target),
		Prompts:        chatPrompts(scope.Target, customGroup, func() *ui.Context { return renderContext }),
		// Bot chats discuss; their composer offers no mode or permission choice.
		HideModeControls: true,
		// Every chat is between the user and the Bot. Teams and roles are
		// executors the Bot assigns, so an @mention never makes them reply.
		ExecutorMentions: true,
		Identity: func() view.ConversationIdentity {
			current, ok := p.data.recipient(scope.Target)
			if !ok {
				return view.ConversationIdentity{}
			}
			row := current.recipientRow
			return view.ConversationIdentity{Name: row.displayName(renderContext), Avatar: func(c *ui.Context, size float32) { renderAvatarMoving(c, row, size, kit.BotIdle) }}
		},
		DefaultSpeaker: func() view.ConversationIdentity {
			if ownerBot {
				current, ok := p.data.recipient(scope.Target)
				if !ok {
					return view.ConversationIdentity{}
				}
				row := current.recipientRow
				return view.ConversationIdentity{Name: row.Name, Avatar: func(c *ui.Context, size float32) { renderAvatarMoving(c, row, size, kit.BotIdle) }}
			}
			if scope.Target == sailry || customGroup {
				builtin, _ := p.data.bot(sailry)
				name := builtin.Name
				if name == "" {
					name = "Sailry"
				}
				return view.ConversationIdentity{Name: name, Avatar: func(c *ui.Context, size float32) {
					kit.BotAvatarMoving(c, botAvatarValue(true, "", builtin.Avatar), size, kit.BotIdle)
				}}
			}
			current, ok := p.data.recipient(scope.Target)
			if !ok {
				return view.ConversationIdentity{}
			}
			row := current.recipientRow
			return view.ConversationIdentity{Name: row.displayName(renderContext), Avatar: func(c *ui.Context, size float32) { renderAvatarMoving(c, row, size, kit.BotIdle) }}
		},
		CanSend: func() bool {
			if !p.active || !p.visible() || p.activeView() != viewRecipient || p.boardItem != 0 || !p.loaded || !p.data.connected || p.scope() != scope || p.binding(scope).Pending != nil {
				return false
			}
			selected := p.conversations[scope].SelectedSession
			if selected == nil {
				return false
			}
			if id := selected(); id != (protocol.SessionID{}) {
				_, ok := p.sessionInScope(scope, id)
				return ok
			}
			// Legacy team and role recipients never start new conversations.
			if recipient.Group == "team" || recipient.Group == "role" || isLegacyTeamOrRoleKey(scope.Target) {
				return false
			}
			return true
		},
	}
	if customGroup {
		draft.Association.Members = &view.GroupChatMembers{}
		for _, member := range group.Members {
			var id view.ConversationDraft
			switch member.Kind {
			case service.GroupMemberTeam:
				if id.Team.UnmarshalText([]byte(member.ID)) == nil {
					draft.Association.Members.Teams = append(draft.Association.Members.Teams, id.Team)
				}
			case service.GroupMemberRole:
				if id.Role.UnmarshalText([]byte(member.ID)) == nil {
					draft.Association.Members.Roles = append(draft.Association.Members.Roles, id.Role)
				}
			}
		}
	}
	mounted := p.services.MountConversation(spec)
	if mounted.Render != nil && mounted.Close != nil {
		render := mounted.Render
		mounted.Render = func(c *ui.Context) {
			// The native renderer reads Identity and Prompts synchronously
			// while drawing; resolve translated copy without retaining the
			// frame.
			renderContext = c
			defer func() { renderContext = nil }()
			render(c)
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
	services, store := p.services, p.store
	if p.activeView() != viewRecipient || !p.loaded || p.reloading || p.mutating || store == nil || !p.data.connected || services.Resolve == nil {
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
		_, _, err := resolveConversation(ctx, services, store, b, r)
		return err
	})
}
