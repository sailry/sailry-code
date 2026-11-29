package assistantnode

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/sailry/sailry-harness/sdk/native/protocol"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
)

// migrateLegacyLeads turns each project still led by a team or role into a
// Bot named after it, on the role's model when one is bound: project leads
// are Bots, while teams and roles execute. A lead whose team or role is gone
// becomes a Bot on the Node's default model. Failures leave the charter as
// it is for the next open.
func migrateLegacyLeads(ctx context.Context, host native.Host, store *assistant.Store) {
	charters, err := store.ListCharters()
	if err != nil {
		return
	}
	var legacy []assistant.Charter
	for _, c := range charters {
		if _, ok := assistant.LeadBotID(c.Lead); !ok && c.Lead != "" {
			legacy = append(legacy, c)
		}
	}
	if len(legacy) == 0 {
		return
	}
	teams, _ := host.ListTeams(ctx)
	roles, _ := host.ListRoles(ctx)
	var watermark uint64
	if w, err := host.SessionCreationWatermark(ctx); err == nil {
		watermark = w
	}
	for _, c := range legacy {
		kind, id, _ := strings.Cut(c.Lead, ":")
		bot := assistant.Bot{Name: "Project lead"}
		switch kind {
		case "team":
			for _, t := range teams {
				if t.ID.String() == id {
					bot.Name = t.Name
				}
			}
		case "role":
			for _, r := range roles {
				if r.ID.String() == id {
					bot.Name = r.Name
					if r.Model != nil {
						m := *r.Model
						bot.Model = &m
					}
				}
			}
		}
		if _, _, err := store.MigrateLegacyLead(c.Project, c.Lead, bot, watermark); err != nil {
			slog.Warn("assistant: migrating a team or role lead to a bot failed", "project", c.Project.String(), "err", err)
		}
	}
}

type botScope struct {
	svc  *BoardService
	lead string
}

// projectScope limits a Bot's command-center tools to the projects it may
// manage; nil allows every project the caller can access (the built-in Bot).
type projectScope = *botScope

func (s *botScope) allows(id protocol.ProjectID) bool {
	if s == nil {
		return true
	}
	if s.svc == nil || s.svc.store == nil {
		return false
	}
	c, ok, err := s.svc.store.ReadCharter(id)
	return err == nil && ok && c.Lead == s.lead
}

func (s *botScope) filter(allowed map[protocol.ProjectID]string) map[protocol.ProjectID]string {
	if s == nil {
		return allowed
	}
	if s.svc == nil || s.svc.store == nil || len(allowed) == 0 {
		return map[protocol.ProjectID]string{}
	}
	charters, err := s.svc.store.ListChartersMap()
	if err != nil {
		return map[protocol.ProjectID]string{}
	}
	out := make(map[protocol.ProjectID]string, len(allowed))
	for id, name := range allowed {
		if c, ok := charters[id]; ok && c.Lead == s.lead {
			out[id] = name
		}
	}
	return out
}

// BotAssociationKind is an owner-created Bot's own chat: association ID
// "bot:<id>". The built-in Bot keeps its historical group_chat/sailry chat.
const BotAssociationKind = protocol.BotAssociationKind

// invocationBot names the Bot whose own chat inv runs in.
func invocationBot(inv *native.AgentInvocation) (string, bool) {
	if inv == nil {
		return "", false
	}
	a := inv.Session.Association
	if isBotAssociation(a) {
		return assistant.DefaultBotID, true
	}
	if a == nil || a.Namespace != "sailry-code" || a.Kind != BotAssociationKind || a.Members != nil {
		return "", false
	}
	id, ok := strings.CutPrefix(a.ID, "bot:")
	if !ok {
		return "", false
	}
	if botID, ok := assistant.LeadBotID("bot:" + id); ok && botID != assistant.DefaultBotID {
		return botID, true
	}
	return "", false
}

// botProjectScope is the projects a Bot manages: every project for the
// built-in Bot, the projects it leads for any other, read per call so a lead
// change applies at once.
func botProjectScope(svc *BoardService, botID string) projectScope {
	if botID == "" || botID == assistant.DefaultBotID {
		return nil
	}
	return &botScope{svc: svc, lead: assistant.BotLead(botID)}
}

// botLedProjects tells a Bot's own chat which projects it leads, with each
// one's last reported health and status, so it can answer for them without a
// tool call.
func botLedProjects(ctx context.Context, host native.Host, svc *BoardService, botID string) string {
	if host == nil || svc == nil || svc.store == nil {
		return ""
	}
	charters, err := svc.store.ListCharters()
	if err != nil {
		return ""
	}
	allowed, err := authorizedProjects(ctx, host)
	if err != nil {
		return ""
	}
	lead := assistant.BotLead(botID)
	var b strings.Builder
	n := 0
	for _, c := range charters {
		name, ok := allowed[c.Project]
		if !ok || c.Lead != lead {
			continue
		}
		if n == 0 {
			b.WriteString("Projects you lead (exact project IDs; health and status as last reported by your lead sessions):\n")
		}
		if n++; n > 20 {
			continue
		}
		fmt.Fprintf(&b, "- %s (%s)", compactLine(name, 80), c.Project)
		if c.Goal != "" {
			fmt.Fprintf(&b, " | goal: %s", compactLine(c.Goal, 120))
		}
		if c.Health != assistant.HealthUnknown {
			fmt.Fprintf(&b, " | health: %s", c.Health)
		}
		if c.Status != "" {
			fmt.Fprintf(&b, " | status: %s", compactLine(c.Status, 120))
		}
		b.WriteByte('\n')
	}
	switch {
	case n == 0 && botID != assistant.DefaultBotID:
		return "You lead no project yet; the owner assigns project leads in project settings."
	case n > 20:
		fmt.Fprintf(&b, "... and %d more.\n", n-20)
	}
	return strings.TrimSpace(b.String())
}

// botOwnedBy reports whether user owns b. A Bot without an owner (the
// built-in Bot and Bots created before ownership) belongs to the local user.
func botOwnedBy(b assistant.Bot, user protocol.User) bool {
	if b.Owner == (protocol.UserID{}) {
		return user.Local
	}
	return b.Owner == user.ID
}

// checkPrivateBotLeads keeps a private Bot to projects its owner can see.
// Only the owner sees a private Bot, so the caller's project catalog is the
// owner's.
func checkPrivateBotLeads(ctx context.Context, host native.Host, store *assistant.Store, bot assistant.Bot) error {
	charters, err := store.ListCharters()
	if err != nil {
		return err
	}
	allowed, err := authorizedProjects(ctx, host)
	if err != nil {
		return err
	}
	lead := assistant.BotLead(bot.ID)
	for _, c := range charters {
		if c.Lead != lead {
			continue
		}
		if _, ok := allowed[c.Project]; !ok {
			return permissionDenied("a private bot can lead only projects its owner can see")
		}
	}
	return nil
}

// checkLeadBotVisible accepts a Bot lead only when the saver can see that
// Bot, and a private Bot only for a project its owner can see.
func checkLeadBotVisible(ctx context.Context, host native.Host, store *assistant.Store, user protocol.User, lead string, project protocol.ProjectID) error {
	botID, ok := assistant.LeadBotID(strings.TrimSpace(lead))
	if !ok || botID == assistant.DefaultBotID {
		return nil
	}
	bot, found, err := store.ReadBot(botID)
	if err != nil {
		return err
	}
	if !found || !bot.VisibleTo(user.ID) {
		return invalidCall("selected project lead bot is unavailable")
	}
	if bot.Visibility != protocol.ProjectVisibilityPrivate {
		return nil
	}
	allowed, err := authorizedProjects(ctx, host)
	if err != nil {
		return err
	}
	if _, ok := allowed[project]; !ok || bot.Owner != user.ID {
		return permissionDenied("a private bot can lead only projects its owner can see")
	}
	return nil
}
