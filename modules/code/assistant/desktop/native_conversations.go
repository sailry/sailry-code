package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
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

// A desk belongs to a saved contact and has no working directory of its own.
// Check its captured executor as well as the association before opening it.
func deskRecipient(session view.Session) string {
	a := session.Association
	if a == nil || a.Namespace != assistantNamespace || a.Members != nil || session.Project != nil ||
		session.Delegation != nil || session.Config.Resource != nil || session.Config.Assistant != nil {
		return ""
	}
	switch a.Kind {
	case service.BotDeskAssociation:
		if len(session.Roles.Profiles) == 1 && session.Roles.Team == nil && session.Roles.Profiles[0].ID.String() == a.ID {
			return "role:" + a.ID
		}
	case service.SquadDeskAssociation:
		if session.Roles.Team != nil && session.Roles.Team.ID.String() == a.ID {
			return "team:" + a.ID
		}
	}
	return ""
}

func deskAssociation(r recipient) *view.ConversationAssociation {
	a := &view.ConversationAssociation{Namespace: assistantNamespace}
	switch {
	case r.Key == sailry:
		a.Kind, a.ID = view.GroupChatAssociationKind, sailry
	case r.Group == "role" && r.draft.Role != (protocol.RoleID{}):
		a.Kind, a.ID, a.RequestedDirectory = service.BotDeskAssociation, r.draft.Role.String(), "role"
	case r.Group == "team" && r.draft.Team != (protocol.TeamID{}):
		a.Kind, a.ID, a.RequestedDirectory = service.SquadDeskAssociation, r.draft.Team.String(), "team"
	default:
		return nil
	}
	return a
}

func associatedRecipient(session view.Session) string {
	a := session.Association
	if a == nil || a.Namespace != assistantNamespace {
		return ""
	}
	switch a.Kind {
	case service.BotDeskAssociation, service.SquadDeskAssociation:
		return deskRecipient(session)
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

// Archived Work workflows keep their original association and captured roster.
func (p *workbench) matchesProjectHistory(scope service.Scope, session view.Session) bool {
	if scope.Node != p.services.Node || session.ID == (protocol.SessionID{}) || session.Delegation != nil || session.Config.Resource != nil || session.Config.Assistant != nil {
		return false
	}
	if target := deskRecipient(session); target != "" {
		_, exists := p.data.recipient(target)
		if !exists {
			return scope.Target == sailry || scope.Target == target
		}
		return scope.Target == target && session.Archived
	}
	if scope.Target != sailry {
		return false
	}
	if project, ok := session.Association.ProjectLeadID(); ok {
		return isProjectLeadSession(session, project)
	}
	target := associatedRecipient(session)
	if target == "" && session.Association == nil {
		for _, b := range p.bindings {
			if b.Node == scope.Node && b.Session == session.ID && b.Ready && b.Pending == nil && inProject(session, b.Project) {
				target = b.Target
				break
			}
		}
	}
	switch {
	case target == sailry:
		return session.Project != nil
	case service.IsGroupKey(target), isOwnerBotSession(session):
		return true
	case strings.HasPrefix(target, "team:"):
		return session.Roles.Team != nil && "team:"+session.Roles.Team.ID.String() == target
	case strings.HasPrefix(target, "role:"):
		return session.Roles.Team == nil && len(session.Roles.Profiles) == 1 && "role:"+session.Roles.Profiles[0].ID.String() == target
	}
	return false
}

func (p *workbench) ownsConversation(scope service.Scope, session view.Session) bool {
	recipient, ok := p.data.recipient(scope.Target)
	return ok && p.matchesConversation(scope, session, recipient)
}

func (p *workbench) matchesConversation(scope service.Scope, session view.Session, recipient recipient) bool {
	if scope.Node != p.services.Node || session.ID == (protocol.SessionID{}) || session.Archived || session.Delegation != nil || session.Config.Resource != nil || session.Config.Assistant != nil ||
		!inProject(session, scope.Project) || !configured(session, recipient) {
		return false
	}
	if scope.Target != sailry {
		if _, exists := p.data.recipient(scope.Target); !exists || deskRecipient(session) != scope.Target {
			return false
		}
		return true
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

func (p *workbench) focusConversation(id protocol.SessionID) {
	target := sailry
	if key := deskRecipient(p.data.sessions[id]); key != "" {
		if _, exists := p.data.recipient(key); exists {
			target = key
		}
	}
	p.focusContactSession(target, id)
}

func (p *workbench) focusContactSession(target string, id protocol.SessionID) bool {
	r, ok := p.data.recipient(target)
	if !ok {
		return false
	}
	mounted := p.mountConversation(p.scopeFor(target), r, protocol.SessionID{})
	if mounted.FocusSession == nil {
		return false
	}
	focused := mounted.FocusSession(id)
	p.selected, p.view = target, viewRecipient
	if !focused {
		id = protocol.SessionID{}
	}
	p.opened = &id
	if !focused || mounted.SelectedSession != nil && mounted.SelectedSession() == id {
		p.pendingFocus = protocol.SessionID{}
	} else {
		p.pendingFocus = id
	}
	p.invalidate()
	return true
}

// The live manager has a fixed identity. Historical replies use the Bot or
// roster belonging to the selected session, independently of today's settings.
func (p *workbench) speakerRow(session view.Session) (recipientRow, bool) {
	target := associatedRecipient(session)
	project, lead := session.Association.ProjectLeadID()
	if lead && isProjectLeadSession(session, project) {
		switch {
		case p.historyLeads[session.ID] != "":
			target = service.BotLead(p.historyLeads[session.ID])
		case session.Roles.Team != nil:
			target = "team:" + session.Roles.Team.ID.String()
		case len(session.Roles.Profiles) == 1:
			target = "role:" + session.Roles.Profiles[0].ID.String()
		default:
			target = service.LeadBot
		}
	} else if session.Association == nil {
		target = p.data.origins[session.ID].Target
	}
	switch {
	case target == service.LeadBot || service.IsGroupKey(target) || target == sailry && session.Project != nil:
		builtin, _ := p.data.bot(sailry)
		if builtin.Name == "" {
			builtin.Name = "Sailry"
		}
		return botRecipientRow(builtin), true
	case strings.HasPrefix(target, "bot:"):
		if bot, found := p.data.bot(target); found {
			return botRecipientRow(bot), true
		}
		id, _ := service.LeadBotID(target)
		history, found := p.historyBots[id]
		return botRecipientRow(service.Bot{ID: id, Name: history.Name, Avatar: history.Avatar}), found
	case strings.HasPrefix(target, "team:"):
		if team, found := p.data.recipient(target); found {
			return team.recipientRow, true
		}
		row := recipientRow{Key: target, ID: strings.TrimPrefix(target, "team:"), Group: "team", nameKey: "assistant_deleted_squad"}
		for _, member := range session.Roles.Profiles {
			icon := protocol.BotAvatarFor(member.ID.String())
			if member.Appearance != nil && member.Appearance.Icon != "" {
				icon = member.Appearance.Icon
			}
			row.MemberAvatars = append(row.MemberAvatars, icon)
		}
		return row, true
	case strings.HasPrefix(target, "role:"):
		if len(session.Roles.Profiles) == 1 {
			role := session.Roles.Profiles[0]
			row := recipientRow{Group: "role", ID: role.ID.String(), Name: role.Name}
			if role.Appearance != nil {
				row.Icon = role.Appearance.Icon
			}
			return row, true
		}
		return recipientRow{}, false
	default:
		return sailryRow(p.projection), true
	}
}

func (p *workbench) setHistoryBots(bots map[string]service.HistoricalBotIdentity) {
	p.historyBots = bots
	p.historyLeads = nil
	for id, bot := range bots {
		for _, session := range bot.ProjectSessions {
			if p.historyLeads == nil {
				p.historyLeads = make(map[protocol.SessionID]string)
			}
			p.historyLeads[session] = id
		}
	}
}

func (p *workbench) teamHasModel(meta teamMeta) bool {
	if strings.TrimSpace(meta.Model) != "" {
		return true
	}
	var speaker protocol.RoleID
	if meta.Lead != nil {
		speaker = *meta.Lead
	} else if len(meta.Members) == 1 {
		speaker = meta.Members[0]
	}
	if speaker == (protocol.RoleID{}) {
		return false
	}
	if strings.TrimSpace(meta.MemberModels[speaker]) != "" {
		return true
	}
	if role, ok := p.data.roleDetails["role:"+speaker.String()]; ok && strings.TrimSpace(role.Model) != "" {
		return true
	}
	return false
}

func (p *workbench) recipientReadiness(scope service.Scope, recipient recipient) (bool, string, string, string) {
	switch recipient.Group {
	case "role":
		meta, ok := p.data.roleDetails[scope.Target]
		if !ok {
			return true, "", "", ""
		}
		if strings.TrimSpace(meta.Model) == "" {
			return false, "assistant_bot_model_needed", "assistant_choose_model", "bot"
		}
		return true, "", "", ""
	case "team":
		meta, ok := p.data.teamDetails[scope.Target]
		if !ok {
			return true, "", "", ""
		}
		if len(meta.Members) == 0 {
			return false, "assistant_group_members_needed", "assistant_card_group_settings", "group"
		}
		if len(meta.Members) > 1 && meta.Lead == nil {
			return false, "assistant_group_lead_needed", "assistant_group_choose_lead", "group"
		}
		if !p.teamHasModel(meta) {
			return false, "assistant_group_model_needed", "assistant_choose_model", "group"
		}
		return true, "", "", ""
	default:
		return true, "", "", ""
	}
}

func (p *workbench) mountConversation(scope service.Scope, recipient recipient, initial protocol.SessionID) view.Conversation {
	if mounted, ok := p.conversations[scope]; ok {
		return mounted
	}
	association := deskAssociation(recipient)
	if association == nil || p.services.MountConversation == nil {
		return view.Conversation{}
	}
	draft := recipient.draft
	draft.Project = protocol.ProjectID{}
	draft.Association = association
	var renderContext *ui.Context
	panelScope := chatPanelScope(scope)
	spec := view.ConversationSpec{
		ResourcePanelScope:   func() string { return panelScope },
		Match:                func(s view.Session) bool { return p.matchesConversation(scope, s, recipient) },
		ReadOnlyHistory:      func(s view.Session) bool { return p.matchesProjectHistory(scope, s) },
		Config:               func(config view.SessionConfig) view.SessionConfig { return config },
		Draft:                &draft,
		ProjectMentions:      true,
		HideWelcomeShortcuts: true,
		// Bot and Group chats are single continuous IM streams; tasks track their own execution sessions.
		HideNewSession: true,
		HideHistory:    true,
		Prompts:        chatPrompts(func() *ui.Context { return renderContext }, scope.Target),
		// Bot chats discuss; their composer offers no mode or permission choice.
		HideModeControls: true,
		HideTurnMenus:    true,
		Overview: func(c *ui.Context) *view.ConversationOverview {
			current, ok := p.data.recipient(scope.Target)
			if !ok {
				return nil
			}
			return p.contactCardOverview(c, scope, current, p.actions)
		},
		// Mentions in Sailry and Bot DMs stay plain text; group chats route @member mentions.
		ExecutorMentions: association.Kind != service.SquadDeskAssociation,
		Identity: func() view.ConversationIdentity {
			current, ok := p.data.recipient(scope.Target)
			if !ok {
				return view.ConversationIdentity{}
			}
			row := current.recipientRow
			var desc string
			switch row.Group {
			case "team":
				desc = strings.TrimSpace(p.data.teamDetails[row.Key].Description)
			case "role":
				desc = strings.TrimSpace(p.data.roleDetails[row.Key].Description)
			}
			return view.ConversationIdentity{
				Name:        row.displayName(renderContext),
				Description: desc,
				Avatar:      func(c *ui.Context, size float32) { renderAvatarMoving(c, row, size, kit.BotIdle) },
			}
		},
		DefaultSpeaker: func() view.ConversationIdentity {
			var session view.Session
			if selected := p.conversations[scope].SelectedSession; selected != nil {
				session = p.data.sessions[selected()]
			}
			if scope.Target != sailry && session.ID == (protocol.SessionID{}) {
				return view.ConversationIdentity{Name: recipient.displayName(renderContext), Avatar: func(c *ui.Context, size float32) { renderAvatarMoving(c, recipient.recipientRow, size, kit.BotIdle) }}
			}
			row, ok := p.speakerRow(session)
			if !ok {
				return view.ConversationIdentity{}
			}
			return view.ConversationIdentity{Name: row.displayName(renderContext), Avatar: func(c *ui.Context, size float32) { renderAvatarMoving(c, row, size, kit.BotIdle) }}
		},
		CanSend: func() bool {
			if _, exists := p.data.recipient(scope.Target); !exists || !p.active || !p.visible() || p.activeView() != viewRecipient || !p.data.connected || p.scope() != scope || p.binding(scope).Pending != nil {
				return false
			}
			if ready, _, _, _ := p.recipientReadiness(scope, recipient); !ready {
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
			return true
		},
		ComposerNotice: func(c *ui.Context) *view.ComposerNotice {
			ready, key, actionKey, editorKind := p.recipientReadiness(scope, recipient)
			if ready || key == "" {
				return nil
			}
			notice := &view.ComposerNotice{
				Text:    i18n.T(c, key),
				Warning: true,
			}
			if p.services.OpenRosterEditor != nil && recipient.ID != "" && actionKey != "" {
				notice.ActionLabel = i18n.T(c, actionKey)
				notice.OnAction = func() {
					p.services.OpenRosterEditor(p.desktopNode(), editorKind, recipient.ID)
				}
			}
			return notice
		},
		Permission: func() protocol.Permission {
			return p.contactPermission(scope.Target)
		},
		ComposerToolbar: func(c *ui.Context) {
			p.renderDispatchPermissionPicker(c, scope, false)
		},
		ComposerToolbarCompact: func(c *ui.Context) {
			p.renderDispatchPermissionPicker(c, scope, true)
		},
		ComposerPlaceholder: func(c *ui.Context) string {
			current, ok := p.data.recipient(scope.Target)
			if !ok {
				return ""
			}
			name := strings.TrimSpace(current.displayName(c))
			if name == "" {
				return ""
			}
			if current.Group == "team" {
				return i18n.T(c, "assistant_composer_placeholder_group", "name", name)
			}
			return i18n.T(c, "assistant_composer_placeholder_bot", "name", name)
		},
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
		if p.conversations == nil {
			p.conversations = make(map[service.Scope]view.Conversation)
		}
		p.conversations[scope] = mounted
		if initial != (protocol.SessionID{}) && mounted.FocusSession != nil {
			mounted.FocusSession(initial)
		}
	}
	return mounted
}

type dispatchPermissionOption struct {
	value    protocol.Permission
	labelKey string
	descKey  string
	icon     *ui.SVG
	tint     [2]ui.Color
	warning  bool
}

var dispatchPermissionOptions = []dispatchPermissionOption{
	{
		value:    protocol.PermissionAsk,
		labelKey: "composer_permission_ask",
		descKey:  "composer_permission_ask_description",
		icon:     icons.ShieldQuestion,
	},
	{
		value:    protocol.PermissionSmart,
		labelKey: "composer_permission_smart",
		descKey:  "composer_permission_smart_description",
		icon:     icons.ShieldCheck,
		tint:     theme.Tints[0],
	},
	{
		value:    protocol.PermissionFull,
		labelKey: "composer_permission_full",
		descKey:  "composer_permission_full_description",
		icon:     icons.ShieldAlert,
		tint:     theme.Tints[3],
		warning:  true,
	},
}

func (p *workbench) renderDispatchPermissionPicker(c *ui.Context, scope service.Scope, _ bool) {
	target := scope.Target
	current := p.contactPermission(target)
	active := dispatchPermissionOptions[1]
	for _, opt := range dispatchPermissionOptions {
		if opt.value == current {
			active = opt
			break
		}
	}
	pal := theme.Of(c)
	label := i18n.T(c, active.labelKey)
	ink := pal.Foreground
	if active.warning {
		ink = pal.Warning
	}
	disabled := !p.projection.CanWrite || !p.data.connected || p.mutating
	menuID := fmt.Sprintf("assistant-dispatch-permission-%p-%s-%s", p, scope.Node.String(), target)
	if disabled && kit.MenuOpen(c, menuID) {
		kit.OpenMenu(c, menuID, false)
	}
	kit.MenuButton(c.Key("dispatch-permission"), menuID, func(b ui.Element) {
		kit.Tooltip(c, kit.GhostLook(c, b.Disabled(disabled), kit.MenuOpen(c, menuID)).
			Label(label).Size(32, 32).Radius(16).TextColor(ink).Shrink(0).
			Children(func() {
				ui.Icon(c, active.icon).FontSize(16)
			}), label)
	}, func(menu *kit.Menu) {
		for _, opt := range dispatchPermissionOptions {
			item := menu.Item(i18n.T(c, opt.labelKey)).
				Description(i18n.T(c, opt.descKey)).
				Icon(opt.icon).
				Tint(opt.tint).
				Checked(opt.value == current).
				Disabled(disabled)
			if opt.warning {
				item.Warning()
			}
			if item.Chosen() {
				p.setContactPermission(target, opt.value)
			}
		}
	}, kit.MenuOptions{At: ui.AnchorTopStart, Self: ui.AnchorBottomStart, CheckRight: true})
}

// Switching views releases idle mounts, not the user's draft or unresolved
// native admission. Those stay owned by the window and close with it.
func (p *workbench) pruneConversations(keep service.Scope, hasActiveMount bool) {
	for key, mounted := range p.conversations {
		if hasActiveMount && key == keep || mounted.HasDraft != nil && mounted.HasDraft() {
			continue
		}
		if mounted.Close != nil {
			mounted.Close()
		}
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
